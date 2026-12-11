package parser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/moeghifar/hawkeye/infra"
	"time"
)

// fakeTriage serves /is-complex for a document of totalPages pages, honouring
// targetPages the way upstream does: a window past the last page comes back
// empty, and a partial window comes back short. It records every window it was
// asked for.
func fakeTriage(t *testing.T, totalPages int) (*Repository, *[]string) {
	t.Helper()

	var windows []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Errorf("parse content type: %v", err)
			return
		}

		var config string
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("next part: %v", err)
				return
			}
			body, _ := io.ReadAll(part)
			if part.FormName() == "config" {
				config = string(body)
			}
		}

		var cfg struct {
			TargetPages string `json:"targetPages"`
		}
		if err := json.Unmarshal([]byte(config), &cfg); err != nil {
			t.Errorf("unmarshal config %q: %v", config, err)
			return
		}
		windows = append(windows, cfg.TargetPages)

		from, to := parseRange(t, cfg.TargetPages)
		if to > totalPages {
			to = totalPages
		}

		var pages []string
		for p := from; p <= to; p++ {
			pages = append(pages, fmt.Sprintf(`{"pageNumber":%d,"needsOcr":false,"reasons":[]}`, p))
		}
		io.WriteString(w, `{"pages":[`+strings.Join(pages, ",")+`]}`)
	}))
	t.Cleanup(srv.Close)

	client := infra.NewLiteparse(infra.LiteparseOptions{URL: srv.URL, Timeout: 5 * time.Second})
	return Init(client, Options{}), &windows
}

func parseRange(t *testing.T, s string) (int, int) {
	t.Helper()

	from, to, ok := strings.Cut(s, "-")
	if !ok {
		t.Fatalf("targetPages = %q, want a range", s)
	}
	f, err := strconv.Atoi(from)
	if err != nil {
		t.Fatalf("targetPages = %q: %v", s, err)
	}
	l, err := strconv.Atoi(to)
	if err != nil {
		t.Fatalf("targetPages = %q: %v", s, err)
	}
	return f, l
}

func opener(t *testing.T) func() (io.ReadCloser, error) {
	t.Helper()
	return func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("pdf")), nil }
}

// A document longer than one window is the whole point: before windowing it
// came back as a complete-looking 1000, which is what total_page was set from.
func TestTriageWalksPastOneWindow(t *testing.T) {
	repo, windows := fakeTriage(t, 1790)

	pages, err := repo.Triage(context.Background(), "doc.pdf", opener(t))
	if err != nil {
		t.Fatalf("Triage: %v", err)
	}

	if len(pages) != 1790 {
		t.Fatalf("got %d pages, want 1790", len(pages))
	}
	if pages[0].Page != 1 || pages[len(pages)-1].Page != 1790 {
		t.Errorf("pages run %d..%d, want 1..1790", pages[0].Page, pages[len(pages)-1].Page)
	}
	if want := []string{"1-1000", "1001-2000"}; !equal(*windows, want) {
		t.Errorf("windows = %v, want %v", *windows, want)
	}
}

// A document that really does end on a window boundary must not be reported
// short — and costs one extra, empty call to prove it ended.
func TestTriageStopsOnEmptyWindow(t *testing.T) {
	repo, windows := fakeTriage(t, 1000)

	pages, err := repo.Triage(context.Background(), "doc.pdf", opener(t))
	if err != nil {
		t.Fatalf("Triage: %v", err)
	}

	if len(pages) != 1000 {
		t.Fatalf("got %d pages, want 1000", len(pages))
	}
	if want := []string{"1-1000", "1001-2000"}; !equal(*windows, want) {
		t.Errorf("windows = %v, want %v", *windows, want)
	}
}

// A shorter-than-a-window document is one call, as it always was.
func TestTriageShortDocumentIsOneCall(t *testing.T) {
	repo, windows := fakeTriage(t, 12)

	pages, err := repo.Triage(context.Background(), "doc.pdf", opener(t))
	if err != nil {
		t.Fatalf("Triage: %v", err)
	}

	if len(pages) != 12 {
		t.Fatalf("got %d pages, want 12", len(pages))
	}
	if want := []string{"1-1000"}; !equal(*windows, want) {
		t.Errorf("windows = %v, want %v", *windows, want)
	}
}

// MaxPages from config is a deliberate cap, so it ends the walk early and
// trims the last window rather than being rounded up to one.
func TestTriageHonoursMaxPages(t *testing.T) {
	repo, windows := fakeTriage(t, 1790)
	repo.opts.MaxPages = 1200

	pages, err := repo.Triage(context.Background(), "doc.pdf", opener(t))
	if err != nil {
		t.Fatalf("Triage: %v", err)
	}

	if len(pages) != 1200 {
		t.Fatalf("got %d pages, want 1200", len(pages))
	}
	if want := []string{"1-1000", "1001-1200"}; !equal(*windows, want) {
		t.Errorf("windows = %v, want %v", *windows, want)
	}
}

func equal(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// TestTriageWindowSize: the setting decides the window, clamped to what
// upstream will honour. A larger request is silently truncated there and would
// make the walk think the document ended.
func TestTriageWindowSize(t *testing.T) {
	cases := []struct{ configured, want int }{
		{configured: 0, want: maxTriageWindow},    // unset
		{configured: -5, want: maxTriageWindow},   // nonsense
		{configured: 120, want: 120},              // the default deployment
		{configured: 1000, want: maxTriageWindow}, // exactly upstream's cap
		{configured: 5000, want: maxTriageWindow}, // clamped
	}
	for _, c := range cases {
		if got := triageWindowSize(c.configured); got != c.want {
			t.Errorf("triageWindowSize(%d) = %d, want %d", c.configured, got, c.want)
		}
	}
}

// A configured window changes how the document is walked, not what comes back.
func TestTriageWalksInConfiguredWindows(t *testing.T) {
	repo, windows := fakeTriage(t, 250)
	repo.opts.TriageMaxPages = 120

	pages, err := repo.Triage(context.Background(), "doc.pdf", opener(t))
	if err != nil {
		t.Fatalf("Triage: %v", err)
	}

	if len(pages) != 250 {
		t.Fatalf("got %d pages, want 250", len(pages))
	}
	if want := []string{"1-120", "121-240", "241-360"}; !equal(*windows, want) {
		t.Errorf("windows = %v, want %v", *windows, want)
	}
}
