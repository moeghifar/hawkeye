package parser

import (
	"context"
	"fmt"
	"io"

	"github.com/moeghifar/hawkeye/integrations/liteparse"
)

// Options are the parser knobs that come from config.
type Options struct {
	OCRServerURL string
	OCRLanguage  string
	NumWorkers   int

	// ParseDPI and ScreenshotDPI are separate on purpose: OCR needs a
	// high-enough raster to read at all, while the stored page image only
	// needs to be legible to a human.
	ParseDPI      int
	ScreenshotDPI int
}

type Repository struct {
	client *liteparse.Client
	opts   Options
}

func Init(client *liteparse.Client, opts Options) *Repository {
	return &Repository{client: client, opts: opts}
}

func (r *Repository) Triage(ctx context.Context, filename string, body io.Reader) ([]PageTriage, error) {
	pages, err := r.client.IsComplex(ctx, filename, body)
	if err != nil {
		return nil, fmt.Errorf("parser.Triage: %w", err)
	}

	out := make([]PageTriage, 0, len(pages))
	for _, p := range pages {
		out = append(out, PageTriage{Page: p.PageNumber, NeedsOCR: p.NeedsOCR})
	}
	return out, nil
}

// Text parses the given pages. Every page in one call shares the ocr flag —
// mixing them would either OCR pages that do not need it, or skip pages that do.
func (r *Repository) Text(ctx context.Context, filename string, body io.Reader, pages []int, ocr bool) ([]PageText, error) {
	opt := liteparse.ParseOptions{
		OCR:        ocr,
		NumWorkers: r.opts.NumWorkers,
		DPI:        r.opts.ParseDPI,
		Pages:      pages,
	}
	if ocr {
		opt.OCRServerURL = r.opts.OCRServerURL
		opt.OCRLanguage = r.opts.OCRLanguage
	}

	parsed, err := r.client.Parse(ctx, filename, body, opt)
	if err != nil {
		return nil, fmt.Errorf("parser.Text: %w", err)
	}

	out := make([]PageText, 0, len(parsed))
	for _, p := range parsed {
		out = append(out, PageText{Page: p.PageNum, Text: p.Text})
	}
	return out, nil
}

func (r *Repository) Images(ctx context.Context, filename string, body io.Reader, pages []int) ([]PageImage, error) {
	images, err := r.client.Screenshots(ctx, filename, body, pages, r.opts.ScreenshotDPI)
	if err != nil {
		return nil, fmt.Errorf("parser.Images: %w", err)
	}

	out := make([]PageImage, 0, len(images))
	for _, img := range images {
		out = append(out, PageImage{Page: img.PageNumber, PNG: img.PNG})
	}
	return out, nil
}
