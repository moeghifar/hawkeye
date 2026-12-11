package httpsrv

import (
	"fmt"

	"github.com/gofiber/fiber/v3"
)

// This file serves one OpenAPI document through three viewers. They disagree
// about layout, about "try it" and about how much of a 3.1 spec they render, so
// the useful thing is to have all of them over the same bytes rather than to
// pick a winner.
//
// Each is a single web component or script from a CDN, pinned: an unpinned
// viewer changes under a deployment that never redeployed. The pages need egress
// to render; the spec itself is served locally and stays readable either way.
const (
	elementsJS  = "https://unpkg.com/@stoplight/elements@8.5.2/web-components.min.js"
	elementsCSS = "https://unpkg.com/@stoplight/elements@8.5.2/styles.min.css"
	scalarJS    = "https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.25.122/dist/browser/standalone.min.js"
	redocJS     = "https://cdn.jsdelivr.net/npm/redoc@2.5.0/bundles/redoc.standalone.js"
)

// DocsOptions describes one API reference: which document to render, and what
// to call it in the browser tab.
type DocsOptions struct {
	Title string
	// SpecURL is where the viewer fetches the document from, as the browser
	// sees it — an absolute path on this server.
	SpecURL string
}

// RegisterDocs mounts the viewers under basePath: basePath itself and
// basePath+"/elements" render Stoplight Elements, +"/scalar" renders Scalar and
// +"/redoc" renders Redoc. basePath is the default so an existing link to /docs
// keeps working.
//
// Serving the spec itself is left to the caller: each service embeds its own
// document and decides where it lives.
func RegisterDocs(app *fiber.App, basePath string, opt DocsOptions) {
	pages := map[string]string{
		basePath:               elementsPage(opt),
		basePath + "/elements": elementsPage(opt),
		basePath + "/scalar":   scalarPage(opt),
		basePath + "/redoc":    redocPage(opt),
	}

	for path, html := range pages {
		app.Get(path, func(c fiber.Ctx) error {
			c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
			return c.SendString(html)
		})
	}
}

func elementsPage(opt DocsOptions) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>%s — Elements</title>
    <script src="%s"></script>
    <link rel="stylesheet" href="%s" />
  </head>
  <body style="height: 100vh; margin: 0">
    <elements-api
      apiDescriptionUrl="%s"
      router="hash"
      layout="sidebar"
      tryItCredentialsPolicy="same-origin"
    ></elements-api>
  </body>
</html>`, opt.Title, elementsJS, elementsCSS, opt.SpecURL)
}

// scalarPage uses the standalone build, which reads its configuration from the
// script tag's own attributes — there is no initialisation call to get wrong.
func scalarPage(opt DocsOptions) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>%s — Scalar</title>
  </head>
  <body style="margin: 0">
    <script id="api-reference" data-url="%s"></script>
    <script src="%s"></script>
  </body>
</html>`, opt.Title, opt.SpecURL, scalarJS)
}

// redocPage is the three-column reference: the custom element takes the spec
// URL and everything else is defaults.
func redocPage(opt DocsOptions) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>%s — Redoc</title>
  </head>
  <body style="margin: 0">
    <redoc spec-url="%s"></redoc>
    <script src="%s"></script>
  </body>
</html>`, opt.Title, opt.SpecURL, redocJS)
}
