package presenter

import (
	"errors"
	"io"
	"mime/multipart"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/moeghifar/hawkeye/lib/httpsrv"
	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/doc"
	docsvc "github.com/moeghifar/hawkeye/module/hawkeye/docs/service/doc"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase/document"
)

type api struct {
	docs       document.DocumentUsecase
	startParse ParseStarter
	pageStats  PageStatsReader
}

// registerAPI mounts the /doc routes onto the shared Fiber app.
func registerAPI(
	router fiber.Router,
	docs document.DocumentUsecase,
	startParse ParseStarter,
	pageStats PageStatsReader,
) {
	h := &api{docs: docs, startParse: startParse, pageStats: pageStats}

	group := router.Group("/doc")
	group.Post("", h.upload)
	group.Get("", h.list)
	group.Get("/:id", h.getByID)
	group.Put("/:id/tags", h.setTags)
	group.Put("/:id/category", h.setCategory)
	group.Delete("/:id", h.delete)
}

// upload handles POST /doc — multipart upload of a single document.
func (h *api) upload(c fiber.Ctx) error {
	header, err := c.FormFile("file")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "missing_file", "form field \"file\" is required")
	}

	doc, err := h.docs.Upload(c.Context(), docsvc.UploadInput{
		Filename: header.Filename,
		Name:     c.FormValue("name"),
		Size:     header.Size,
		// Client-declared, so it is recorded but never trusted for validation —
		// the extension allow-list is what gates the upload.
		MimeType: header.Header.Get("Content-Type"),
		Tags:     splitTags(c.FormValue("tags")),
		Category: c.FormValue("category"),
		Open:     openerFor(header),
	})

	autoParse := isTrue(c.FormValue("auto_parse"))

	switch {
	case err == nil:
		return c.Status(fiber.StatusCreated).JSON(h.withParse(c, doc, autoParse))

	case errors.Is(err, entity.ErrDuplicate):
		// Idempotent: hand back the document that already holds this content.
		// auto_parse still applies — the caller asked for a parsed document,
		// and a re-upload of one that failed earlier is how it gets retried.
		return c.Status(fiber.StatusConflict).JSON(h.withParse(c, doc, autoParse))

	case errors.Is(err, entity.ErrUnsupportedExt):
		return fail(c, fiber.StatusUnprocessableEntity, "unsupported_extension", err.Error())

	case errors.Is(err, entity.ErrTaxonomyNotFound):
		return fail(c, fiber.StatusUnprocessableEntity, "unknown_taxonomy", err.Error())

	case errors.Is(err, entity.ErrEmptyFile):
		return fail(c, fiber.StatusUnprocessableEntity, "empty_file", err.Error())

	default:
		return err
	}
}

// withParse builds the upload response, queueing the document first when
// `auto_parse` asked for it. The outcome is reported rather than assumed: a
// full queue or a document already parsing leaves the upload successful and
// says why no parse started.
func (h *api) withParse(c fiber.Ctx, doc entity.Doc, auto bool) uploadResponse {
	res := uploadResponse{docResponse: toDocResponse(doc)}
	if !auto {
		return res
	}

	switch {
	case h.startParse == nil:
		res.Parse = &parseOutcome{Reason: "parse_unavailable"}

	case doc.ParseState != entity.ParseStateIdle:
		// Already parsing, or finished. Re-queueing would be a second claim on
		// work that is done or under way.
		res.Parse = &parseOutcome{Reason: "not_idle"}

	default:
		accepted, reason := h.startParse(c.Context(), doc.ID)
		res.Parse = &parseOutcome{Accepted: accepted, Reason: reason}
		if accepted {
			// The row now says PARSING; the copy in hand predates the claim.
			res.ParseState = string(entity.ParseStateParsing)
		}
	}
	return res
}

// isTrue reads a boolean form field. Absent means false, so auto_parse has to
// be asked for explicitly.
func isTrue(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes":
		return true
	default:
		return false
	}
}

// list handles GET /doc, serving either pagination mode. Passing `cursor` (or
// `paginate=cursor`) selects keyset mode, which accepts no filters.
func (h *api) list(c fiber.Ctx) error {
	if isCursorMode(c) {
		return h.listCursor(c)
	}
	return h.listOffset(c)
}

func (h *api) listOffset(c fiber.Ctx) error {
	page := paginate.Offset{
		Limit:  fiber.Query(c, "limit", paginate.DefaultLimit),
		Offset: fiber.Query(c, "offset", 0),
	}

	if page.Limit > paginate.MaxLimit {
		return fail(c, fiber.StatusBadRequest, "limit_too_large",
			"limit exceeds the maximum page size")
	}

	filter := docrepo.ListFilter{
		Name:       strings.TrimSpace(c.Query("name")),
		Ext:        strings.ToLower(strings.TrimSpace(c.Query("ext"))),
		Tag:        strings.ToLower(strings.TrimSpace(c.Query("tag"))),
		Category:   strings.ToLower(strings.TrimSpace(c.Query("category"))),
		ParseState: strings.ToUpper(strings.TrimSpace(c.Query("parse_state"))),
	}

	page.Normalize()

	res, err := h.docs.ListOffset(c.Context(), filter, page)
	if err != nil {
		return err
	}

	return c.JSON(listResponse{
		Data: toDocResponses(res.Docs),
		Meta: offsetMeta{Limit: page.Limit, Offset: page.Offset, Total: res.Total},
	})
}

func (h *api) listCursor(c fiber.Ctx) error {
	page := paginate.Cursor{Limit: fiber.Query(c, "limit", paginate.DefaultLimit)}

	if page.Limit > paginate.MaxLimit {
		return fail(c, fiber.StatusBadRequest, "limit_too_large",
			"limit exceeds the maximum page size")
	}

	if token := c.Query("cursor"); token != "" {
		pos, err := paginate.Decode(token)
		if err != nil {
			return fail(c, fiber.StatusBadRequest, "invalid_cursor", "cursor is malformed")
		}
		page.After = &pos
	}

	page.Normalize()

	res, err := h.docs.ListCursor(c.Context(), page)
	if err != nil {
		return err
	}

	return c.JSON(listResponse{
		Data: toDocResponses(res.Docs),
		Meta: cursorMeta{
			Limit:      page.Limit,
			NextCursor: res.NextCursor,
			HasMore:    res.NextCursor != "",
		},
	})
}

// getByID handles GET /doc/:id — the document with its parse progress.
//
// The progress numbers are counted from the stored pages rather than read off
// the document's own counter, which counts writes: a page re-queued by a
// retried triage window, or a batch outliving a failed run, pushes that counter
// past the page count. The list endpoint does not do this — it would be one
// count per row — so the detail response is where the exact numbers live.
func (h *api) getByID(c fiber.Ctx) error {
	docID := c.Params("id")

	doc, err := h.docs.GetByID(c.Context(), docID)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return fail(c, fiber.StatusNotFound, "not_found", "document not found")
		}
		return err
	}

	if h.pageStats == nil {
		return c.JSON(toDocResponse(doc))
	}

	stats, err := h.pageStats(c.Context(), docID)
	if err != nil {
		return err
	}
	return c.JSON(toDocDetailResponse(doc, stats))
}

func (h *api) delete(c fiber.Ctx) error {
	if err := h.docs.Delete(c.Context(), c.Params("id")); err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return fail(c, fiber.StatusNotFound, "not_found", "document not found")
		}
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// isCursorMode reports whether the caller asked for keyset pagination.
func isCursorMode(c fiber.Ctx) bool {
	return c.Query("cursor") != "" || strings.EqualFold(c.Query("paginate"), "cursor")
}

// openerFor lets the service read an upload more than once — once to hash,
// once to store — without buffering it in memory.
func openerFor(header *multipart.FileHeader) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) {
		return header.Open()
	}
}

func fail(c fiber.Ctx, status int, code, message string) error {
	return httpsrv.Fail(c, status, code, message)
}

// setTags handles PUT /doc/:id/tags — the tag set becomes exactly what is sent.
func (h *api) setTags(c fiber.Ctx) error {
	var body setTagsRequest
	if err := c.Bind().Body(&body); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid_body", "request body is not valid JSON")
	}

	doc, err := h.docs.SetTags(c.Context(), c.Params("id"), body.Tags)
	switch {
	case err == nil:
		return c.JSON(toDocResponse(doc))

	case errors.Is(err, entity.ErrNotFound):
		return fail(c, fiber.StatusNotFound, "not_found", "document not found")

	case errors.Is(err, entity.ErrTaxonomyNotFound):
		return fail(c, fiber.StatusUnprocessableEntity, "unknown_taxonomy", err.Error())

	default:
		return err
	}
}

// splitTags reads the comma-separated `tags` form field. Multipart has no list
// type, and one field is easier to send than repeated ones.
func splitTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	tags := make([]string, 0, len(parts))
	for _, part := range parts {
		if name := strings.TrimSpace(part); name != "" {
			tags = append(tags, name)
		}
	}
	return tags
}

// setCategory handles PUT /doc/:id/category — files the document, or unfiles
// it when the path is empty. A document is in at most one category, so this
// replaces rather than adds.
func (h *api) setCategory(c fiber.Ctx) error {
	var body setCategoryRequest
	if err := c.Bind().Body(&body); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid_body", "request body is not valid JSON")
	}

	doc, err := h.docs.SetCategory(c.Context(), c.Params("id"), body.Category)
	switch {
	case err == nil:
		return c.JSON(toDocResponse(doc))

	case errors.Is(err, entity.ErrNotFound):
		return fail(c, fiber.StatusNotFound, "not_found", "document not found")

	case errors.Is(err, entity.ErrTaxonomyNotFound):
		return fail(c, fiber.StatusUnprocessableEntity, "unknown_taxonomy", err.Error())

	default:
		return err
	}
}
