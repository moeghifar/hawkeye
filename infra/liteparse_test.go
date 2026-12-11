package infra

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Every fixture below is hand-written from upstream's actual responses. Do not
// build them from this package's own structs: a shared struct makes the test
// pass even when the field names are wrong, which is exactly the bug these
// tests exist to catch. Note the three spellings of one concept:
// "pageNumber" (/is-complex), "pageNum" (/parse), "page_number" (/screenshots).

const isComplexBody = `{"pages":[
  {"pageNumber":1,"textLength":0,"textCoverage":0,"hasSubstantialImages":false,
   "imageBlockCount":0,"imageCoverage":0,"largestImageCoverage":0,"fullPageImage":true,
   "isGarbled":false,"pageArea":63564.13,"needsOcr":true,"reasons":["scanned"]},
  {"pageNumber":2,"textLength":3516,"textCoverage":0.2039,"hasSubstantialImages":false,
   "imageBlockCount":0,"imageCoverage":0,"largestImageCoverage":0,"fullPageImage":false,
   "isGarbled":false,"pageArea":484704,"needsOcr":false,"reasons":[]}
]}`

const parseBody = `{"pages":[
  {"pageNum":1,"width":612,"height":792,"text":"first page text","markdown":"first page text",
   "textItems":[{"text":"first page text","x":5.76,"y":11.04,"width":136.32,"height":8.64,
                 "fontName":"OCR","fontSize":8.64,"confidence":0.977,"rotation":0,"words":[]}]}
]}`

// Two NDJSON lines; "data" is base64 for "png-1" and "png-2".
const screenshotBody = `{"index":0,"mimetype":"image/png","data":"cG5nLTE=","page_number":1,"height":426,"width":648}
{"index":1,"mimetype":"image/png","data":"cG5nLTI=","page_number":2,"height":426,"width":648}`

func newTestClient(t *testing.T, h http.HandlerFunc) *LiteparseClient {
	t.Helper()

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	// No retries by default: every other test asserts what one call sends, and
	// a retry would double the assertions rather than the coverage.
	return NewLiteparse(LiteparseOptions{URL: srv.URL, Timeout: 5 * time.Second})
}

// formFields reads the multipart request back so a test can assert what the
// client actually sent.
func formFields(t *testing.T, r *http.Request) (filename string, config string) {
	t.Helper()

	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("parse content type: %v", err)
	}

	mr := multipart.NewReader(r.Body, params["boundary"])
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("next part: %v", err)
		}

		body, _ := io.ReadAll(part)
		switch part.FormName() {
		case "file":
			filename = part.FileName()
		case "config":
			config = string(body)
		}
	}
	return filename, config
}

func TestIsComplex(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/is-complex" {
			t.Errorf("path = %q, want /is-complex", r.URL.Path)
		}
		io.WriteString(w, isComplexBody)
	})

	pages, err := c.IsComplex(context.Background(), "doc.pdf", strings.NewReader("pdf"), PageRange{From: 1, To: 1000})
	if err != nil {
		t.Fatalf("IsComplex: %v", err)
	}
	if len(pages) != 2 {
		t.Fatalf("got %d pages, want 2", len(pages))
	}

	if pages[0].PageNumber != 1 || !pages[0].NeedsOCR || pages[0].Reasons[0] != "scanned" {
		t.Errorf("page 1 = %+v, want page 1 needing OCR because it is scanned", pages[0])
	}
	if pages[1].PageNumber != 2 || pages[1].NeedsOCR {
		t.Errorf("page 2 = %+v, want page 2 not needing OCR", pages[1])
	}
}

func TestParseSendsConfigAndReadsPages(t *testing.T) {
	var gotConfig, gotFilename string

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotFilename, gotConfig = formFields(t, r)
		io.WriteString(w, parseBody)
	})

	pages, err := c.Parse(context.Background(), "scan.pdf", strings.NewReader("pdf"), ParseOptions{
		OCR:          true,
		OCRServerURL: "http://ocr:8829/ocr",
		OCRLanguage:  "en",
		NumWorkers:   4,
		DPI:          100,
		Pages:        []int{1, 3, 5},
	})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if gotFilename != "scan.pdf" {
		t.Errorf("filename = %q, want scan.pdf", gotFilename)
	}

	var sent map[string]any
	if err := json.Unmarshal([]byte(gotConfig), &sent); err != nil {
		t.Fatalf("config is not json: %v (%q)", err, gotConfig)
	}
	if sent["ocrEnabled"] != true {
		t.Errorf("ocrEnabled = %v, want true", sent["ocrEnabled"])
	}
	if sent["ocrServerUrl"] != "http://ocr:8829/ocr" {
		t.Errorf("ocrServerUrl = %v", sent["ocrServerUrl"])
	}
	if sent["targetPages"] != "1,3,5" {
		t.Errorf("targetPages = %v, want 1,3,5", sent["targetPages"])
	}
	if sent["dpi"] != float64(100) {
		t.Errorf("dpi = %v, want 100", sent["dpi"])
	}

	if len(pages) != 1 || pages[0].PageNum != 1 || pages[0].Text != "first page text" {
		t.Fatalf("pages = %+v, want one page 1 with its text", pages)
	}
}

// OCR defaults to true upstream, so disabling it must put an explicit false on
// the wire rather than omitting the field.
func TestParseSendsExplicitOCRDisabled(t *testing.T) {
	var gotConfig string

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, gotConfig = formFields(t, r)
		io.WriteString(w, parseBody)
	})

	if _, err := c.Parse(context.Background(), "d.pdf", strings.NewReader("pdf"), ParseOptions{
		OCR:   false,
		Pages: []int{2},
	}); err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if !strings.Contains(gotConfig, `"ocrEnabled":false`) {
		t.Fatalf("config = %q, want an explicit ocrEnabled:false", gotConfig)
	}
	if strings.Contains(gotConfig, "ocrServerUrl") {
		t.Errorf("config = %q, want no OCR server when OCR is off", gotConfig)
	}
}

func TestScreenshotsDecodesNDJSON(t *testing.T) {
	var gotQuery string

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		io.WriteString(w, screenshotBody)
	})

	images, err := c.Screenshots(context.Background(), "d.pdf", strings.NewReader("pdf"), []int{1, 2}, 100)
	if err != nil {
		t.Fatalf("Screenshots: %v", err)
	}

	if gotQuery != "pages=1,2" {
		t.Errorf("query = %q, want pages=1,2", gotQuery)
	}
	if len(images) != 2 {
		t.Fatalf("got %d images, want 2", len(images))
	}
	if images[0].PageNumber != 1 || string(images[0].PNG) != "png-1" {
		t.Errorf("image 0 = %+v, want page 1 with decoded bytes", images[0])
	}
	if images[1].PageNumber != 2 || string(images[1].PNG) != "png-2" {
		t.Errorf("image 1 = %+v, want page 2 with decoded bytes", images[1])
	}
}

// Failures return an HTML error page, not JSON.
func TestErrorCarriesStatusAndSnippet(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, "<!DOCTYPE html><html><body><pre>Internal Server Error</pre></body></html>")
	})

	_, err := c.Parse(context.Background(), "d.pdf", strings.NewReader("pdf"), ParseOptions{})
	if err == nil {
		t.Fatal("Parse: want an error for a 500 response")
	}
	if !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "Internal Server Error") {
		t.Fatalf("error = %q, want the status and a body snippet", err)
	}
}

// TestIsComplexReadsFullStats pins the measurements that explain a bad
// extraction. The triage verdict alone cannot tell a scan (no text under a
// full-page image) from encoding damage (plenty of text, all of it nonsense),
// and those need opposite fixes.
func TestIsComplexReadsFullStats(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, isComplexBody)
	})

	pages, err := c.IsComplex(context.Background(), "doc.pdf", strings.NewReader("pdf"), PageRange{From: 1, To: 1000})
	if err != nil {
		t.Fatalf("IsComplex: %v", err)
	}

	scanned := pages[0]
	if scanned.TextLength != 0 || scanned.TextCoverage != 0 {
		t.Errorf("page 1 text = %d chars / %v coverage, want an empty page",
			scanned.TextLength, scanned.TextCoverage)
	}
	if !scanned.FullPageImage {
		t.Error("page 1 fullPageImage = false, want true — it is the scan signature")
	}
	if scanned.PageArea != 63564.13 {
		t.Errorf("page 1 pageArea = %v, want 63564.13", scanned.PageArea)
	}

	native := pages[1]
	if native.TextLength != 3516 || native.TextCoverage != 0.2039 {
		t.Errorf("page 2 text = %d chars / %v coverage, want 3516 / 0.2039",
			native.TextLength, native.TextCoverage)
	}
	if native.IsGarbled || native.HasSubstantialImages || native.ImageBlockCount != 0 {
		t.Errorf("page 2 = %+v, want clean native text", native)
	}
}

// TestParseReadsMarkdownAndGeometry: upstream returns both renderings and the
// viewport size on every page. Dropping the markdown is what flattens tables.
func TestParseReadsMarkdownAndGeometry(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, parseBody)
	})

	pages, err := c.Parse(context.Background(), "d.pdf", strings.NewReader("pdf"), ParseOptions{Pages: []int{1}})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if pages[0].Markdown != "first page text" {
		t.Errorf("markdown = %q, want the page's markdown body", pages[0].Markdown)
	}
	if pages[0].Width != 612 || pages[0].Height != 792 {
		t.Errorf("page size = %vx%v, want 612x792", pages[0].Width, pages[0].Height)
	}
}

// TestParseSendsExtractionConfig checks the four LiteParseConfig fields hawkeye
// did not previously set reach the wire under upstream's camelCase names.
//
// Markdown is deliberately not the ?markdown=true query parameter: that returns
// text/plain for the whole document and destroys the per-page split.
func TestParseSendsExtractionConfig(t *testing.T) {
	var gotConfig, gotQuery string

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, gotConfig = formFields(t, r)
		io.WriteString(w, parseBody)
	})

	if _, err := c.Parse(context.Background(), "d.pdf", strings.NewReader("pdf"), ParseOptions{
		Pages:                 []int{1},
		Markdown:              true,
		MaxPages:              10,
		Password:              "s3cret",
		PreserveVerySmallText: true,
		ContinueOnPageError:   true,
	}); err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if gotQuery != "" {
		t.Errorf("query = %q, want none — markdown travels in the config", gotQuery)
	}

	var sent map[string]any
	if err := json.Unmarshal([]byte(gotConfig), &sent); err != nil {
		t.Fatalf("config is not json: %v (%q)", err, gotConfig)
	}

	want := map[string]any{
		"outputFormat":          "markdown",
		"maxPages":              float64(10),
		"password":              "s3cret",
		"preserveVerySmallText": true,
		"continueOnPageError":   true,
	}
	for key, value := range want {
		if sent[key] != value {
			t.Errorf("config[%q] = %v, want %v", key, sent[key], value)
		}
	}
}

// Omitted when unset: upstream defaults all four to off, so an empty config
// must stay empty rather than pinning defaults hawkeye does not mean to pin.
func TestParseOmitsUnsetExtractionConfig(t *testing.T) {
	var gotConfig string

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, gotConfig = formFields(t, r)
		io.WriteString(w, parseBody)
	})

	if _, err := c.Parse(context.Background(), "d.pdf", strings.NewReader("pdf"), ParseOptions{Pages: []int{1}}); err != nil {
		t.Fatalf("Parse: %v", err)
	}

	for _, key := range []string{"outputFormat", "maxPages", "password", "preserveVerySmallText", "continueOnPageError"} {
		if strings.Contains(gotConfig, key) {
			t.Errorf("config = %q, want no %s when it is unset", gotConfig, key)
		}
	}
}

// TestScreenshotsReadsGeometry: the NDJSON already carries the raster's size
// and type. Stored, they describe the PNG hawkeye actually keeps.
func TestScreenshotsReadsGeometry(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, screenshotBody)
	})

	images, err := c.Screenshots(context.Background(), "d.pdf", strings.NewReader("pdf"), []int{1, 2}, 100)
	if err != nil {
		t.Fatalf("Screenshots: %v", err)
	}

	if images[0].Width != 648 || images[0].Height != 426 {
		t.Errorf("image 0 = %dx%d, want 648x426", images[0].Width, images[0].Height)
	}
	if images[0].MIMEType != "image/png" {
		t.Errorf("image 0 mimetype = %q, want image/png", images[0].MIMEType)
	}
}

// TestIsComplexSendsWindow pins the config that keeps triage honest. Upstream
// defaults maxPages to 1000 and applies it to /is-complex, so a call without
// targetPages describes only the first 1000 pages of a longer document and
// still answers 200.
func TestIsComplexSendsWindow(t *testing.T) {
	var config string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, config = formFields(t, r)
		io.WriteString(w, isComplexBody)
	})

	if _, err := c.IsComplex(context.Background(), "doc.pdf", strings.NewReader("pdf"),
		PageRange{From: 1001, To: 2000}); err != nil {
		t.Fatalf("IsComplex: %v", err)
	}

	var got struct {
		TargetPages string `json:"targetPages"`
	}
	if err := json.Unmarshal([]byte(config), &got); err != nil {
		t.Fatalf("unmarshal config %q: %v", config, err)
	}
	if got.TargetPages != "1001-2000" {
		t.Errorf("targetPages = %q, want %q", got.TargetPages, "1001-2000")
	}
}
