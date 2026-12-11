// Package api holds this service's OpenAPI document and serves it — both as the
// raw document and as browsable reference docs.
//
// One hand-written file describes every route the service serves, host and
// modules alike, at the paths they are actually mounted at. It is embedded, so
// /openapi.yaml cannot drift from the deployed binary or go missing because a
// file was not copied into the image, and TestSpecCoversRoutes checks it
// against the routes the app registers, so a new endpoint cannot ship
// undocumented and a documented route cannot quietly disappear.
//
// The contract lives here rather than inside each module because it is what the
// service publishes as a whole: one file is one place for a reader — and for a
// reviewer — to look.
package api

import (
	_ "embed"

	"github.com/gofiber/fiber/v3"

	"github.com/moeghifar/hawkeye/lib/httpsrv"
)

//go:embed openapi.yaml
var Spec []byte

// Options configures the reference.
type Options struct {
	// Disabled withholds the reference entirely — no viewers, no /openapi.yaml.
	// The routes are absent rather than refused: a 404 says nothing about what
	// is behind it.
	Disabled bool
}

// Register mounts the API reference: the spec for machines, and the viewers for
// humans at /docs (Elements), /docs/elements, /docs/scalar and /docs/redoc.
func Register(app *fiber.App, opt Options) {
	if opt.Disabled {
		return
	}

	app.Get("/openapi.yaml", func(c fiber.Ctx) error {
		c.Set(fiber.HeaderContentType, "application/yaml")
		return c.Send(Spec)
	})

	httpsrv.RegisterDocs(app, "/docs", httpsrv.DocsOptions{
		Title:   "inagov-ai API",
		SpecURL: "/openapi.yaml",
	})
}
