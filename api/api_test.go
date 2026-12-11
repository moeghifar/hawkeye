package api_test

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"gopkg.in/yaml.v3"

	"github.com/moeghifar/hawkeye/api"
	docspresenter "github.com/moeghifar/hawkeye/module/hawkeye/docs/presenter"
	docsusecase "github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase"
	parsespresenter "github.com/moeghifar/hawkeye/module/hawkeye/parses/presenter"
	parsesusecase "github.com/moeghifar/hawkeye/module/hawkeye/parses/usecase"
	"github.com/moeghifar/hawkeye/module/hawkeye/stats"
)

// mountEverything registers what cmd/serve.go registers, at the same paths, so
// a check against the spec is a check against the real surface.
//
// Registering with zero usecases is fine — mounting a route never calls a
// handler, and these tests never send a request to one.
func mountEverything(t *testing.T) *fiber.App {
	t.Helper()

	app := fiber.New()
	api.Register(app, api.Options{})

	// The host's own: liveness and build info.
	app.Get("/health", func(c fiber.Ctx) error { return nil })
	app.Get("/status", func(c fiber.Ctx) error { return nil })

	hawk := app.Group("/api").Group("/hawkeye")
	docspresenter.Register(hawk, docsusecase.Usecases{}, docspresenter.Options{})
	parsespresenter.Register(hawk, parsesusecase.Usecases{}, nil)
	stats.Register(hawk, nil)

	return app
}

// TestSpecCoversRoutes is why one hand-written document is safe: it fails the
// build when a route exists that openapi.yaml does not describe, when the spec
// describes a path nothing serves, and when a path is documented for the wrong
// method.
//
// It reads the document back from /openapi.yaml rather than from the embedded
// bytes, so what is checked is what a caller is actually handed.
func TestSpecCoversRoutes(t *testing.T) {
	app := mountEverything(t)

	res, err := app.Test(httptest.NewRequest(fiber.MethodGet, "/openapi.yaml", nil))
	if err != nil {
		t.Fatalf("fetch /openapi.yaml: %v", err)
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read /openapi.yaml: %v", err)
	}

	var served struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(body, &served); err != nil {
		t.Fatalf("served spec does not parse: %v", err)
	}

	documented := make(map[string]map[string]bool, len(served.Paths))
	for path, ops := range served.Paths {
		methods := make(map[string]bool, len(ops))
		for method := range ops {
			methods[strings.ToUpper(method)] = true
		}
		documented[path] = methods
	}

	mounted := map[string]bool{}
	for _, route := range app.GetRoutes() {
		if route.Method == fiber.MethodHead || route.Method == fiber.MethodOptions {
			continue
		}
		path := specPath(route.Path)
		if strings.HasPrefix(path, "/docs") || path == "/openapi.yaml" {
			continue // tooling, not contract
		}
		mounted[path] = true

		methods, ok := documented[path]
		if !ok {
			t.Errorf("route %s %s is mounted but openapi.yaml does not describe it", route.Method, path)
			continue
		}
		if !methods[route.Method] {
			t.Errorf("route %s %s is mounted but openapi.yaml documents only %v", route.Method, path, keys(methods))
		}
	}

	for path := range documented {
		if !mounted[path] {
			t.Errorf("openapi.yaml documents %s, which no route serves", path)
		}
	}

	// The convention itself: every API route sits under /api, and hawkeye's
	// under /api/hawkeye.
	for path := range mounted {
		if path == "/health" || path == "/status" {
			continue
		}
		if !strings.HasPrefix(path, "/api/") {
			t.Errorf("%s is outside the /api group", path)
		}
	}
	for _, want := range []string{"/api/hawkeye/doc", "/api/hawkeye/taxonomy", "/api/hawkeye/doc/parse"} {
		if !mounted[want] {
			t.Errorf("%s is not mounted", want)
		}
	}
}

// TestDisabledWithholdsTheReference covers the flag a production deployment
// turns on: the contract must not be published, and "not published" has to mean
// the routes are absent — a 404 says nothing about what is behind it.
func TestDisabledWithholdsTheReference(t *testing.T) {
	app := fiber.New()
	api.Register(app, api.Options{Disabled: true})

	for _, route := range app.GetRoutes() {
		if route.Method == fiber.MethodHead || route.Method == fiber.MethodOptions {
			continue
		}
		t.Errorf("docs are disabled but %s %s is mounted", route.Method, route.Path)
	}
}

// TestEnabledMountsEveryViewer is the other half: the flag defaults to off, and
// off means the whole reference is there.
func TestEnabledMountsEveryViewer(t *testing.T) {
	app := fiber.New()
	api.Register(app, api.Options{})

	mounted := map[string]bool{}
	for _, route := range app.GetRoutes() {
		mounted[route.Path] = true
	}

	for _, want := range []string{
		"/openapi.yaml",
		"/docs", "/docs/elements", "/docs/scalar", "/docs/redoc",
	} {
		if !mounted[want] {
			t.Errorf("%s is not mounted", want)
		}
	}
}

// TestSpecIsValidYAML catches the failure a single hand-written document
// invites: an edit that breaks the file is otherwise found by a reader, in a
// browser, after deploy.
func TestSpecIsValidYAML(t *testing.T) {
	var doc struct {
		OpenAPI string                            `yaml:"openapi"`
		Info    map[string]any                    `yaml:"info"`
		Paths   map[string]map[string]any         `yaml:"paths"`
		Comps   map[string]map[string]interface{} `yaml:"components"`
	}
	if err := yaml.Unmarshal(api.Spec, &doc); err != nil {
		t.Fatalf("openapi.yaml does not parse: %v", err)
	}
	if doc.OpenAPI == "" {
		t.Error("openapi.yaml has no openapi version")
	}
	if len(doc.Paths) == 0 {
		t.Error("openapi.yaml describes no paths")
	}
	if doc.Info["title"] == nil {
		t.Error("openapi.yaml has no info.title")
	}
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// specPath rewrites a fiber route pattern (:id) into an OpenAPI one ({id}).
func specPath(route string) string {
	parts := strings.Split(route, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.HasPrefix(part, ":") {
			part = "{" + strings.TrimPrefix(part, ":") + "}"
		}
		out = append(out, part)
	}

	joined := strings.Join(out, "/")
	if len(joined) > 1 {
		joined = strings.TrimSuffix(joined, "/")
	}
	return joined
}
