package presenter

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/moeghifar/hawkeye/lib/httpsrv"
	"github.com/moeghifar/hawkeye/lib/paginate"
	document "github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
	parseuc "github.com/moeghifar/hawkeye/module/hawkeye/parses/usecase/parse"
	"github.com/gofiber/fiber/v3"
)

// maxDocIDs bounds one batch. An unbounded list is an unbounded enqueue.
const maxDocIDs = 50

type api struct {
	parses parseuc.ParseUsecase
	docs   document.DocumentUsecase
}

// registerAPI mounts the parse routes. A parse and a page belong to exactly one
// document and are meaningless without it, so both hang off /doc/:id. The one
// exception is the batch start, which is about many documents at once and
// therefore cannot live under any single one of them.
func registerAPI(router fiber.Router, parses parseuc.ParseUsecase, docs document.DocumentUsecase) {
	h := &api{parses: parses, docs: docs}

	doc := router.Group("/doc/:id")
	// No per-document POST: POST /parse takes a list, and a list of one is the
	// same request. One way to start a parse, one set of result codes.
	doc.Get("/parse", h.status)

	// Two addressing modes, deliberately separated by a segment rather than
	// guessed at from the shape of the value: /page/no/3 is the page's position
	// in the document, /page/id/<uuid> is the stored row.
	doc.Get("/page", h.list)
	doc.Get("/page/no/:number", h.getByNumber)
	doc.Get("/page/no/:number/image", h.imageByNumber)
	doc.Get("/page/id/:pageId", h.getByID)
	doc.Get("/page/id/:pageId/image", h.imageByID)

	// Starting a parse is an operation on documents, so it sits under /doc with
	// the rest of them. It cannot go under /doc/:id — it takes a list — and the
	// static segment is unambiguous against the id routes.
	router.Post("/doc/parse", h.startBatch)
}

// startBatch handles POST /parse with a body of document ids. It is the only
// route left outside /doc: queueing many documents is not an operation on any
// one of them.
func (h *api) startBatch(c fiber.Ctx) error {
	var body startBatchRequest
	if err := c.Bind().Body(&body); err != nil {
		return httpsrv.Fail(c, fiber.StatusBadRequest, "invalid_body", "request body is not valid JSON")
	}

	ids, err := normalizeIDs(body.DocID)
	if err != nil {
		return httpsrv.Fail(c, fiber.StatusBadRequest, "invalid_doc_ids", err.Error())
	}

	results, accepted := toStartResponses(h.parses.Start(c.Context(), ids))

	// 202 even when some ids failed: a batch is partially acceptable, and each
	// entry carries its own reason.
	return c.Status(fiber.StatusAccepted).JSON(dataResponse[[]startResponse]{
		Data: results,
		Meta: fiber.Map{"requested": len(ids), "accepted": accepted},
	})
}

// status handles GET /doc/:id/parse — the document's parse progress.
//
// The lifecycle comes off the docs row; the counts are read from the stored
// pages. Two reads rather than one, and worth it: the row's page_parsed counts
// writes, so a re-queued page or a batch outliving a failed run pushes it past
// the page count and the percentage past 100%.
func (h *api) status(c fiber.Ctx) error {
	docID := c.Params("id")

	doc, err := h.docs.GetByID(c.Context(), docID)
	if err != nil {
		return httpsrv.Fail(c, fiber.StatusNotFound, "not_found", "document not found")
	}

	stats, err := h.parses.PageStats(c.Context(), docID)
	if err != nil {
		return httpsrv.Fail(c, fiber.StatusInternalServerError, "page_stats_failed", "could not read page progress")
	}

	return c.JSON(toStatusResponse(doc, stats))
}

// list handles GET /doc/:id/page in either pagination mode.
func (h *api) list(c fiber.Ctx) error {
	docID := c.Params("id")

	if c.Query("cursor") != "" || strings.EqualFold(c.Query("paginate"), "cursor") {
		return h.listCursor(c, docID)
	}
	return h.listOffset(c, docID)
}

func (h *api) listOffset(c fiber.Ctx, docID string) error {
	page := paginate.Offset{
		Limit:  fiber.Query(c, "limit", paginate.DefaultLimit),
		Offset: fiber.Query(c, "offset", 0),
	}
	if page.Limit > paginate.MaxLimit {
		return httpsrv.Fail(c, fiber.StatusBadRequest, "limit_too_large", "limit exceeds the maximum page size")
	}

	res, err := h.parses.ListOffset(c.Context(), docID, page)
	if err != nil {
		return h.mapError(c, err)
	}

	page.Normalize()
	return c.JSON(listResponse{
		Data: toParseResponses(res.Parses),
		Meta: offsetMeta{Limit: page.Limit, Offset: page.Offset, Total: res.Total},
	})
}

func (h *api) listCursor(c fiber.Ctx, docID string) error {
	page := paginate.Cursor{Limit: fiber.Query(c, "limit", paginate.DefaultLimit)}
	if page.Limit > paginate.MaxLimit {
		return httpsrv.Fail(c, fiber.StatusBadRequest, "limit_too_large", "limit exceeds the maximum page size")
	}

	if token := c.Query("cursor"); token != "" {
		pos, err := paginate.Decode(token)
		if err != nil {
			return httpsrv.Fail(c, fiber.StatusBadRequest, "invalid_cursor", "cursor is malformed")
		}
		page.After = &pos
	}

	res, err := h.parses.ListCursor(c.Context(), docID, page)
	if err != nil {
		return h.mapError(c, err)
	}

	page.Normalize()
	return c.JSON(listResponse{
		Data: toParseResponses(res.Parses),
		Meta: cursorMeta{Limit: page.Limit, NextCursor: res.NextCursor, HasMore: res.NextCursor != ""},
	})
}

// getByID handles GET /doc/:id/page/id/:pageId.
func (h *api) getByID(c fiber.Ctx) error {
	parse, err := h.parses.GetByID(c.Context(), c.Params("pageId"))
	if err != nil {
		return h.mapError(c, err)
	}
	if parse.DocumentID != c.Params("id") {
		// The page exists, but not in the document that was asked for. Saying
		// "not found" keeps the two addressing modes from disagreeing.
		return httpsrv.Fail(c, fiber.StatusNotFound, "not_found", "parse not found")
	}
	return c.JSON(toParseResponse(parse))
}

// getByNumber handles GET /doc/:id/page/no/:number.
func (h *api) getByNumber(c fiber.Ctx) error {
	number, err := pageNumber(c)
	if err != nil {
		return httpsrv.Fail(c, fiber.StatusBadRequest, "invalid_page", err.Error())
	}

	parse, err := h.parses.GetByDocPage(c.Context(), c.Params("id"), number)
	if err != nil {
		return h.mapError(c, err)
	}
	return c.JSON(toParseResponse(parse))
}

// imageByID handles GET /doc/:id/page/id/:pageId/image.
func (h *api) imageByID(c fiber.Ctx) error {
	parse, err := h.parses.GetByID(c.Context(), c.Params("pageId"))
	if err != nil {
		return h.mapError(c, err)
	}
	if parse.DocumentID != c.Params("id") {
		return httpsrv.Fail(c, fiber.StatusNotFound, "not_found", "parse not found")
	}
	return h.sendImage(c, parse.ID)
}

// imageByNumber handles GET /doc/:id/page/no/:number/image.
func (h *api) imageByNumber(c fiber.Ctx) error {
	number, err := pageNumber(c)
	if err != nil {
		return httpsrv.Fail(c, fiber.StatusBadRequest, "invalid_page", err.Error())
	}

	parse, err := h.parses.GetByDocPage(c.Context(), c.Params("id"), number)
	if err != nil {
		return h.mapError(c, err)
	}
	return h.sendImage(c, parse.ID)
}

// sendImage returns the page render from storage.
//
// The bytes are read here rather than handed to SendStream: the response body
// is written after the handler returns, so closing the reader on the way out
// would truncate it. A page render is a few hundred KB, so buffering is cheap.
func (h *api) sendImage(c fiber.Ctx, parseID string) error {
	rc, err := h.parses.OpenImage(c.Context(), parseID)
	if err != nil {
		return h.mapError(c, err)
	}
	defer rc.Close()

	png, err := io.ReadAll(rc)
	if err != nil {
		return fmt.Errorf("read page image: %w", err)
	}

	c.Set(fiber.HeaderContentType, "image/png")
	return c.Send(png)
}

func (h *api) mapError(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, entity.ErrNotFound):
		return httpsrv.Fail(c, fiber.StatusNotFound, "not_found", "parse not found")
	case errors.Is(err, entity.ErrDocNotFound):
		return httpsrv.Fail(c, fiber.StatusNotFound, "not_found", "document not found")
	default:
		return err
	}
}

// pageNumber reads the :number path parameter. Pages are 1-based, so 0 and
// negatives are rejected rather than looked up and reported as missing.
func pageNumber(c fiber.Ctx) (int, error) {
	number, err := strconv.Atoi(c.Params("number"))
	if err != nil || number < 1 {
		return 0, errors.New("page number must be a positive integer")
	}
	return number, nil
}

// normalizeIDs trims blanks and duplicates from a batch request.
func normalizeIDs(raw []string) ([]string, error) {
	seen := make(map[string]bool)
	var ids []string

	for _, part := range raw {
		id := strings.TrimSpace(part)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}

	if len(ids) == 0 {
		return nil, errors.New("at least one document id is required")
	}
	if len(ids) > maxDocIDs {
		return nil, errors.New("too many document ids in one request")
	}
	return ids, nil
}
