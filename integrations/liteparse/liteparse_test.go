package liteparse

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

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL, 5*time.Second)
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

	pages, err := c.IsComplex(context.Background(), "doc.pdf", strings.NewReader("pdf"))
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
