package presenter

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	taxrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/taxonomy"
	taxsvc "github.com/moeghifar/hawkeye/module/hawkeye/docs/service/taxonomy"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase/taxonomy"
)

type taxonomyAPI struct {
	taxonomies taxonomy.TaxonomyUsecase
}

// registerTaxonomyAPI mounts the /taxonomy routes. One vocabulary, one surface:
// tags and categories are the same table, told apart by `type`.
func registerTaxonomyAPI(router fiber.Router, taxonomies taxonomy.TaxonomyUsecase) {
	h := &taxonomyAPI{taxonomies: taxonomies}

	group := router.Group("/taxonomy")
	group.Post("", h.create)
	group.Get("", h.list)
	group.Get("/:id", h.getByID)
	group.Patch("/:id", h.update)
	group.Delete("/:id", h.delete)
}

func (h *taxonomyAPI) create(c fiber.Ctx) error {
	var body taxonomyRequest
	if err := c.Bind().Body(&body); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid_body", "request body is not valid JSON")
	}

	if strings.TrimSpace(body.Name) == "" {
		return fail(c, fiber.StatusBadRequest, "missing_name", "field \"name\" is required")
	}

	created, err := h.taxonomies.Create(c.Context(), taxsvc.CreateInput{
		Type:       body.Type,
		Name:       body.Name,
		Slug:       body.Slug,
		Parent:     body.Parent,
		Visibility: body.Visibility,
	})
	if err != nil {
		return h.failTaxonomy(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(toTaxonomyResponse(created))
}

// list serves GET /taxonomy. Hidden entries are excluded unless asked for by
// name: visibility=HIDDEN, or visibility=ALL for the whole vocabulary.
func (h *taxonomyAPI) list(c fiber.Ctx) error {
	visibility := strings.ToUpper(strings.TrimSpace(c.Query("visibility")))
	switch visibility {
	case "":
		visibility = string(entity.VisibilityPublic)
	case "ALL":
		visibility = ""
	}

	entries, err := h.taxonomies.List(c.Context(), taxrepo.ListFilter{
		Type:       strings.ToLower(strings.TrimSpace(c.Query("type"))),
		Visibility: visibility,
		Name:       strings.TrimSpace(c.Query("name")),
		Under:      taxsvc.NormalizePath(c.Query("under")),
	})
	if err != nil {
		return h.failTaxonomy(c, err)
	}
	return c.JSON(taxonomyListResponse{Data: toTaxonomyResponses(entries)})
}

func (h *taxonomyAPI) getByID(c fiber.Ctx) error {
	found, err := h.taxonomies.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return h.failTaxonomy(c, err)
	}
	return c.JSON(toTaxonomyResponse(found))
}

func (h *taxonomyAPI) update(c fiber.Ctx) error {
	var body taxonomyRequest
	if err := c.Bind().Body(&body); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid_body", "request body is not valid JSON")
	}

	updated, err := h.taxonomies.Update(c.Context(), c.Params("id"), taxsvc.UpdateInput{
		Name:       body.Name,
		Slug:       body.Slug,
		Visibility: body.Visibility,
	})
	if err != nil {
		return h.failTaxonomy(c, err)
	}
	return c.JSON(toTaxonomyResponse(updated))
}

func (h *taxonomyAPI) delete(c fiber.Ctx) error {
	if err := h.taxonomies.Delete(c.Context(), c.Params("id")); err != nil {
		return h.failTaxonomy(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *taxonomyAPI) failTaxonomy(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, entity.ErrTaxonomyNotFound):
		return fail(c, fiber.StatusNotFound, "taxonomy_not_found", err.Error())
	case errors.Is(err, entity.ErrTaxonomyDuplicate):
		return fail(c, fiber.StatusConflict, "taxonomy_exists", err.Error())
	case errors.Is(err, entity.ErrTaxonomyHasChildren):
		return fail(c, fiber.StatusConflict, "taxonomy_has_children", err.Error())
	case errors.Is(err, entity.ErrInvalidTaxonomyType):
		return fail(c, fiber.StatusUnprocessableEntity, "invalid_type", err.Error())
	case errors.Is(err, entity.ErrInvalidVisibility):
		return fail(c, fiber.StatusUnprocessableEntity, "invalid_visibility", err.Error())
	case errors.Is(err, entity.ErrInvalidSlug):
		return fail(c, fiber.StatusUnprocessableEntity, "invalid_slug", err.Error())
	default:
		return err
	}
}
