// liteparse.go is the HTTP client for the liteparse parser service.
//
// Response shapes are checked against upstream source, not guessed. Note that
// the same concept is spelled three ways across the three endpoints:
// /parse returns "pageNum", /is-complex returns "pageNumber", and /screenshots
// returns "page_number".
package infra

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/moeghifar/hawkeye/config"
)

type LiteparseClient struct {
	baseURL string
	http    *http.Client
	retries int
	backoff time.Duration
}

// LiteparseOptions configures the client. Retries matter here because a parse is
// expensive: one refused request costs the whole document, which then has to be
// resubmitted by hand.
type LiteparseOptions struct {
	URL     string
	Timeout time.Duration
	// Retries is how many times a *transient* failure is retried. Zero means
	// one attempt and no retry.
	Retries int
	// Backoff is the first wait between attempts; it doubles each time, with
	// jitter. Jitter is not decoration: several runners hitting an overloaded
	// gateway together would otherwise retry together and overload it again.
	Backoff time.Duration
}

// setupLiteparse builds the parser client. Like the embedding client it holds
// no connection — an HTTP client is configuration until the first call — so
// there is nothing to ping and nothing to close, and an unreachable parser
// surfaces on the request that needs it rather than at boot.
func setupLiteparse(ctx context.Context, c config.Liteparse) *LiteparseClient {
	slog.InfoContext(ctx, "liteparse client configured",
		"url", c.URL, "timeout_seconds", c.TimeoutSeconds,
		"retries", c.Retries, "backoff_ms", c.RetryBackoffMS)

	return NewLiteparse(LiteparseOptions{
		URL:     c.URL,
		Timeout: time.Duration(c.TimeoutSeconds) * time.Second,
		Retries: c.Retries,
		Backoff: time.Duration(c.RetryBackoffMS) * time.Millisecond,
	})
}

// NewLiteparse builds a client from explicit options. Init goes through
// setupLiteparse; this is what a test — or anything holding its own options —
// uses instead.
func NewLiteparse(opts LiteparseOptions) *LiteparseClient {
	if opts.Retries < 0 {
		opts.Retries = 0
	}
	if opts.Backoff <= 0 {
		opts.Backoff = time.Second
	}
	return &LiteparseClient{
		baseURL: strings.TrimRight(opts.URL, "/"),
		http:    &http.Client{Timeout: opts.Timeout},
		retries: opts.Retries,
		backoff: opts.Backoff,
	}
}

// PageComplexity is one page's triage verdict from /is-complex, with the
// measurements behind it.
//
// Only NeedsOCR routes a batch. The rest are kept because they are the only
// record of *why* a page extracted the way it did, and they cost nothing —
// /is-complex already computes and returns them. TextCoverage near zero with
// FullPageImage set is a scan; IsGarbled is encoding damage, which no amount of
// DPI will fix. Reading those apart after the fact is otherwise guesswork.
type PageComplexity struct {
	PageNumber int      `json:"pageNumber"`
	NeedsOCR   bool     `json:"needsOcr"`
	Reasons    []string `json:"reasons"`

	// TextLength is the extracted character count; TextCoverage is the
	// fraction of PageArea that text occupies.
	TextLength   int     `json:"textLength"`
	TextCoverage float64 `json:"textCoverage"`

	HasSubstantialImages bool    `json:"hasSubstantialImages"`
	ImageBlockCount      int     `json:"imageBlockCount"`
	ImageCoverage        float64 `json:"imageCoverage"`
	LargestImageCoverage float64 `json:"largestImageCoverage"`
	// FullPageImage means a single image covers the page — the signature of a
	// scanned document.
	FullPageImage bool `json:"fullPageImage"`
	// IsGarbled means text was extracted but is nonsense, usually a broken
	// font encoding. It looks like a successful parse and is not one.
	IsGarbled bool `json:"isGarbled"`
	// PageArea is in the same square units the coverage fractions are taken
	// against, so a coverage number is meaningless without it.
	PageArea float64 `json:"pageArea"`
}

// Page is one parsed page from /parse.
//
// Text and Markdown are both populated by upstream; Markdown keeps headings,
// tables and lists, which flat text collapses. Width and Height are the PDF
// viewport, not the rendered raster — see PageImage for that.
type Page struct {
	PageNum  int     `json:"pageNum"`
	Text     string  `json:"text"`
	Markdown string  `json:"markdown"`
	Width    float64 `json:"width"`
	Height   float64 `json:"height"`
}

// PageImage is one rendered page from /screenshots, already base64-decoded.
//
// Width and Height are the raster's pixel dimensions at the requested DPI, so
// they describe the PNG actually stored — which is what any later bounding-box
// work has to map onto.
type PageImage struct {
	PageNumber int
	PNG        []byte
	MIMEType   string
	Width      int
	Height     int
}

// ParseOptions are the LiteParseConfig fields this client sets. OCR is a
// per-request flag, so a single call is either fully OCR or fully not.
type ParseOptions struct {
	OCR          bool
	OCRServerURL string
	OCRLanguage  string
	NumWorkers   int
	DPI          int
	Pages        []int

	// Markdown asks upstream for markdown-formatted page bodies. It is sent as
	// the outputFormat config field rather than the ?markdown=true query
	// parameter: the query parameter switches the whole response to text/plain
	// for the entire document, which would lose the per-page split this client
	// is built around.
	Markdown bool

	// MaxPages caps how many pages are parsed at all. Zero means every page.
	MaxPages int
	// Password decrypts a protected document. Per-request, never configuration:
	// it belongs to one document, not to the deployment.
	Password string
	// PreserveVerySmallText keeps text upstream would filter as noise. Some
	// documents carry real content at that size — footnotes, table footers.
	PreserveVerySmallText bool
	// ContinueOnPageError returns the pages that did parse instead of failing
	// the call. Without it, one damaged page costs the whole document.
	ContinueOnPageError bool
}

// liteparseConfig is the JSON sent in the multipart "config" field. Upstream's keys are
// camelCase; ocrEnabled carries no omitempty on purpose, because upstream
// defaults it to true, so "false" must go on the wire to disable OCR.
type liteparseConfig struct {
	OCREnabled   bool   `json:"ocrEnabled"`
	OCRServerURL string `json:"ocrServerUrl,omitempty"`
	OCRLanguage  string `json:"ocrLanguage,omitempty"`
	NumWorkers   int    `json:"numWorkers,omitempty"`
	DPI          int    `json:"dpi,omitempty"`
	TargetPages  string `json:"targetPages,omitempty"`

	OutputFormat string `json:"outputFormat,omitempty"`
	MaxPages     int    `json:"maxPages,omitempty"`
	Password     string `json:"password,omitempty"`
	// Both default to false upstream, so omitempty is safe: omitting them and
	// sending false mean the same thing.
	PreserveVerySmallText bool `json:"preserveVerySmallText,omitempty"`
	ContinueOnPageError   bool `json:"continueOnPageError,omitempty"`
}

// PageRange is one contiguous window of pages, both ends inclusive and
// 1-based. The zero value asks for upstream's default window.
type PageRange struct {
	From int
	To   int
}

func (r PageRange) String() string { return fmt.Sprintf("%d-%d", r.From, r.To) }

// IsComplex triages one window of a document.
//
// The window is not optional in practice: upstream defaults maxPages to 1000
// and applies it to triage, so a call without targetPages silently describes
// only the first 1000 pages of a longer document and reports no error. A
// window past the last page comes back empty rather than failing, which is
// what lets a caller page until the response runs short.
func (c *LiteparseClient) IsComplex(ctx context.Context, filename string, body io.Reader, window PageRange) ([]PageComplexity, error) {
	var cfg *liteparseConfig
	if window.To > 0 {
		cfg = &liteparseConfig{TargetPages: window.String()}
	}

	res, err := c.post(ctx, "/is-complex", filename, body, cfg)
	if err != nil {
		return nil, fmt.Errorf("liteparse.IsComplex: %w", err)
	}
	defer res.Body.Close()

	var out struct {
		Pages []PageComplexity `json:"pages"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("liteparse.IsComplex: decode: %w", err)
	}
	return out.Pages, nil
}

func (c *LiteparseClient) Parse(ctx context.Context, filename string, body io.Reader, opt ParseOptions) ([]Page, error) {
	cfg := &liteparseConfig{
		OCREnabled:            opt.OCR,
		OCRServerURL:          opt.OCRServerURL,
		OCRLanguage:           opt.OCRLanguage,
		NumWorkers:            opt.NumWorkers,
		DPI:                   opt.DPI,
		TargetPages:           pageList(opt.Pages),
		MaxPages:              opt.MaxPages,
		Password:              opt.Password,
		PreserveVerySmallText: opt.PreserveVerySmallText,
		ContinueOnPageError:   opt.ContinueOnPageError,
	}
	if opt.Markdown {
		cfg.OutputFormat = "markdown"
	}

	res, err := c.post(ctx, "/parse", filename, body, cfg)
	if err != nil {
		return nil, fmt.Errorf("liteparse.Parse: %w", err)
	}
	defer res.Body.Close()

	var out struct {
		Pages []Page `json:"pages"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("liteparse.Parse: decode: %w", err)
	}
	return out.Pages, nil
}

// Screenshots renders pages as PNGs. The response is NDJSON, one object per
// page, so it is decoded as a stream rather than read whole.
func (c *LiteparseClient) Screenshots(ctx context.Context, filename string, body io.Reader, pages []int, dpi int) ([]PageImage, error) {
	res, err := c.post(ctx, "/screenshots?pages="+pageList(pages), filename, body, &liteparseConfig{DPI: dpi})
	if err != nil {
		return nil, fmt.Errorf("liteparse.Screenshots: %w", err)
	}
	defer res.Body.Close()

	var images []PageImage
	dec := json.NewDecoder(res.Body)
	for {
		var line struct {
			PageNumber int    `json:"page_number"`
			Data       string `json:"data"`
			MIMEType   string `json:"mimetype"`
			Width      int    `json:"width"`
			Height     int    `json:"height"`
		}
		if err := dec.Decode(&line); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("liteparse.Screenshots: decode: %w", err)
		}

		png, err := base64.StdEncoding.DecodeString(line.Data)
		if err != nil {
			return nil, fmt.Errorf("liteparse.Screenshots: page %d: decode png: %w", line.PageNumber, err)
		}
		images = append(images, PageImage{
			PageNumber: line.PageNumber,
			PNG:        png,
			MIMEType:   line.MIMEType,
			Width:      line.Width,
			Height:     line.Height,
		})
	}
	return images, nil
}

// post sends one multipart request. The body is buffered because liteparse is
// stateless and every call re-uploads the document; uploads are already capped
// by UPLOAD_MAX_SIZE_MB.
func (c *LiteparseClient) post(ctx context.Context, path, filename string, body io.Reader, cfg *liteparseConfig) (*http.Response, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if _, err := io.Copy(part, body); err != nil {
		return nil, fmt.Errorf("copy file: %w", err)
	}
	if cfg != nil {
		raw, err := json.Marshal(cfg)
		if err != nil {
			return nil, fmt.Errorf("marshal config: %w", err)
		}
		if err := w.WriteField("config", string(raw)); err != nil {
			return nil, fmt.Errorf("write config: %w", err)
		}
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("close request: %w", err)
	}

	// The multipart body is already buffered, so an attempt can replay it.
	return c.send(ctx, path, buf.Bytes(), w.FormDataContentType())
}

// send posts the built body, retrying while the failure looks transient.
func (c *LiteparseClient) send(ctx context.Context, path string, body []byte, contentType string) (*http.Response, error) {
	var lastErr error

	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("new request: %w", err)
		}
		req.Header.Set("Content-Type", contentType)

		res, err := c.http.Do(req)
		switch {
		case err != nil:
			// A dead connection or a refused dial: worth another attempt, and
			// a cancelled context is not.
			lastErr = fmt.Errorf("call %s: %w", path, err)
			if ctx.Err() != nil {
				return nil, lastErr
			}

		case res.StatusCode == http.StatusOK:
			return res, nil

		default:
			// Failures return an HTML error page, never JSON, so quote a
			// snippet rather than trying to decode it.
			snippet, _ := io.ReadAll(io.LimitReader(res.Body, 256))
			res.Body.Close()
			lastErr = fmt.Errorf("call %s: status %d: %s",
				path, res.StatusCode, strings.TrimSpace(string(snippet)))

			if !retryableStatus(res.StatusCode) {
				return nil, lastErr
			}
		}

		if attempt >= c.retries {
			return nil, lastErr
		}

		slog.WarnContext(ctx, "liteparse call failed; retrying",
			"path", path, "attempt", attempt+1, "of", c.retries, "error", lastErr)

		select {
		case <-time.After(backoffFor(c.backoff, attempt)):
		case <-ctx.Done():
			return nil, lastErr
		}
	}
}

// retryableStatus tells a parser that is momentarily unavailable from one that
// has looked at the document and refused it.
//
// 502/503/504 come from the gateway when liteparse is overloaded or restarting,
// and 429 is it asking for less — all worth another attempt. A 500 is liteparse
// itself failing on this input, which is deterministic: retrying it multiplies
// the cost of a document that was never going to parse.
func retryableStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// backoffFor doubles the wait per attempt and spreads it over ±25%, so runners
// that failed together do not retry together.
func backoffFor(base time.Duration, attempt int) time.Duration {
	wait := base
	for range attempt {
		wait *= 2
		if wait >= maxBackoff {
			wait = maxBackoff
			break
		}
	}

	// Jitter is applied inside the cap, not on top of it: a capped wait that
	// can still drift 25% past the cap is not a cap.
	if spread := int64(wait / 2); spread > 0 {
		wait += time.Duration(rand.Int64N(spread)) - wait/4
	}
	if wait > maxBackoff {
		wait = maxBackoff
	}
	return wait
}

// maxBackoff caps the wait: past this the queue is better served by failing the
// document and letting it be resubmitted than by holding a runner idle.
const maxBackoff = 30 * time.Second

// pageList renders 1-based page numbers as liteparse's comma-separated form.
func pageList(pages []int) string {
	if len(pages) == 0 {
		return ""
	}
	out := make([]string, len(pages))
	for i, p := range pages {
		out[i] = strconv.Itoa(p)
	}
	return strings.Join(out, ",")
}
