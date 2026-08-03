package presenter

import (
	"errors"
	"io"
	"mime/multipart"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/moeghifar/hawkeye/lib/httpsrv"
	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/docs/repository/doc"
	docsvc "github.com/moeghifar/hawkeye/module/docs/service/doc"
	"github.com/moeghifar/hawkeye/module/docs/usecase/document"
)

type api struct {
	docs document.DocumentUsecase
}

// registerAPI mounts the /doc routes onto the shared Fiber app.
func registerAPI(app *fiber.App, docs document.DocumentUsecase) {
	h := &api{docs: docs}

	group := app.Group("/doc")
	group.Post("", h.upload)
	group.Get("", h.list)
	group.Get("/:id", h.getByID)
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
		Open:     openerFor(header),
	})

	switch {
	case err == nil:
		return c.Status(fiber.StatusCreated).JSON(toDocResponse(doc))

	case errors.Is(err, entity.ErrDuplicate):
		// Idempotent: hand back the document that already holds this content.
		return c.Status(fiber.StatusConflict).JSON(toDocResponse(doc))

	case errors.Is(err, entity.ErrUnsupportedExt):
		return fail(c, fiber.StatusUnprocessableEntity, "unsupported_extension", err.Error())

	case errors.Is(err, entity.ErrEmptyFile):
		return fail(c, fiber.StatusUnprocessableEntity, "empty_file", err.Error())

	default:
		return err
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

func (h *api) getByID(c fiber.Ctx) error {
	doc, err := h.docs.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return fail(c, fiber.StatusNotFound, "not_found", "document not found")
		}
		return err
	}
	return c.JSON(toDocResponse(doc))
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
