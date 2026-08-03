// Package liteparse is the HTTP client for the liteparse parser service.
//
// Response shapes are checked against upstream source, not guessed. Note that
// the same concept is spelled three ways across the three endpoints:
// /parse returns "pageNum", /is-complex returns "pageNumber", and /screenshots
// returns "page_number".
package liteparse

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	baseURL string
	http    *http.Client
}

func New(baseURL string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: timeout},
	}
}

// PageComplexity is one page's triage verdict from /is-complex.
type PageComplexity struct {
	PageNumber int      `json:"pageNumber"`
	NeedsOCR   bool     `json:"needsOcr"`
	Reasons    []string `json:"reasons"`
}

// Page is one parsed page from /parse.
type Page struct {
	PageNum int    `json:"pageNum"`
	Text    string `json:"text"`
}

// PageImage is one rendered page from /screenshots, already base64-decoded.
type PageImage struct {
	PageNumber int
	PNG        []byte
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
}

// config is the JSON sent in the multipart "config" field. ocrEnabled carries
// no omitempty on purpose: upstream defaults it to true, so "false" must go on
// the wire to disable OCR.
type config struct {
	OCREnabled   bool   `json:"ocrEnabled"`
	OCRServerURL string `json:"ocrServerUrl,omitempty"`
	OCRLanguage  string `json:"ocrLanguage,omitempty"`
	NumWorkers   int    `json:"numWorkers,omitempty"`
	DPI          int    `json:"dpi,omitempty"`
	TargetPages  string `json:"targetPages,omitempty"`
}

func (c *Client) IsComplex(ctx context.Context, filename string, body io.Reader) ([]PageComplexity, error) {
	res, err := c.post(ctx, "/is-complex", filename, body, nil)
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

func (c *Client) Parse(ctx context.Context, filename string, body io.Reader, opt ParseOptions) ([]Page, error) {
	res, err := c.post(ctx, "/parse", filename, body, &config{
		OCREnabled:   opt.OCR,
		OCRServerURL: opt.OCRServerURL,
		OCRLanguage:  opt.OCRLanguage,
		NumWorkers:   opt.NumWorkers,
		DPI:          opt.DPI,
		TargetPages:  pageList(opt.Pages),
	})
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
func (c *Client) Screenshots(ctx context.Context, filename string, body io.Reader, pages []int, dpi int) ([]PageImage, error) {
	res, err := c.post(ctx, "/screenshots?pages="+pageList(pages), filename, body, &config{DPI: dpi})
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
		images = append(images, PageImage{PageNumber: line.PageNumber, PNG: png})
	}
	return images, nil
}

// post sends one multipart request. The body is buffered because liteparse is
// stateless and every call re-uploads the document; uploads are already capped
// by UPLOAD_MAX_SIZE_MB.
func (c *Client) post(ctx context.Context, path, filename string, body io.Reader, cfg *config) (*http.Response, error) {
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

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, &buf)
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())

	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call %s: %w", path, err)
	}
	if res.StatusCode != http.StatusOK {
		// Failures return an HTML error page, never JSON, so quote a snippet
		// rather than trying to decode it.
		snippet, _ := io.ReadAll(io.LimitReader(res.Body, 256))
		res.Body.Close()
		return nil, fmt.Errorf("call %s: status %d: %s", path, res.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return res, nil
}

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
