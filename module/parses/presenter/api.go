package presenter

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/moeghifar/hawkeye/lib/httpsrv"
	"github.com/moeghifar/hawkeye/lib/paginate"
	document "github.com/moeghifar/hawkeye/module/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/parses/entity"
	parseuc "github.com/moeghifar/hawkeye/module/parses/usecase/parse"
)

// maxDocIDs bounds one request. An unbounded list is an unbounded enqueue.
const maxDocIDs = 50

type api struct {
	parses parseuc.ParseUsecase
	docs   document.DocumentUsecase
}

// registerAPI mounts the /parse routes onto the shared Fiber app. /parse is a
// top-level resource, so the document arrives as a parameter rather than a path
// segment.
func registerAPI(app *fiber.App, parses parseuc.ParseUsecase, docs document.DocumentUsecase) {
	h := &api{parses: parses, docs: docs}

	group := app.Group("/parse")
	group.Post("", h.start)
	group.Get("/status", h.status)
	group.Get("", h.list)
	group.Get("/:id", h.getByID)
	group.Get("/:id/image", h.image)
}

// start handles POST /parse?docIds=a,b,c — queues each document and returns
// immediately. Parsing runs in the background and takes minutes.
func (h *api) start(c fiber.Ctx) error {
	ids, err := idList(c.Query("docIds"))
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

// status handles GET /parse/status?docsId=a,b,c — progress for one or many
// documents, so a list view polls once instead of per row.
func (h *api) status(c fiber.Ctx) error {
	ids, err := idList(c.Query("docsId"))
	if err != nil {
		return httpsrv.Fail(c, fiber.StatusBadRequest, "invalid_doc_ids", err.Error())
	}

	out := make([]statusResponse, 0, len(ids))
	for _, id := range ids {
		doc, err := h.docs.GetByID(c.Context(), id)
		if err != nil {
			// A UI polling a deleted document needs to learn that, so unknown
			// ids are reported rather than dropped.
			out = append(out, statusResponse{DocID: id, Error: "not_found"})
			continue
		}
		out = append(out, toStatusResponse(doc))
	}

	return c.JSON(dataResponse[[]statusResponse]{Data: out})
}

// list handles GET /parse?doc_id=… in either pagination mode.
func (h *api) list(c fiber.Ctx) error {
	docID := strings.TrimSpace(c.Query("doc_id"))
	if docID == "" {
		return httpsrv.Fail(c, fiber.StatusBadRequest, "missing_doc_id", "query parameter \"doc_id\" is required")
	}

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

func (h *api) getByID(c fiber.Ctx) error {
	parse, err := h.parses.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return h.mapError(c, err)
	}
	return c.JSON(toParseResponse(parse))
}

// image handles GET /parse/:id/image — returns the page render from storage.
//
// The bytes are read here rather than handed to SendStream: the response body
// is written after the handler returns, so closing the reader on the way out
// would truncate it. A page render is a few hundred KB, so buffering is cheap.
func (h *api) image(c fiber.Ctx) error {
	rc, err := h.parses.OpenImage(c.Context(), c.Params("id"))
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

// idList parses a comma-separated id parameter, trimming blanks and duplicates.
func idList(raw string) ([]string, error) {
	seen := make(map[string]bool)
	var ids []string

	for _, part := range strings.Split(raw, ",") {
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
