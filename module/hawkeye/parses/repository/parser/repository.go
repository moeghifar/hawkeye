package parser

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/moeghifar/hawkeye/infra"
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

	// Markdown asks upstream for markdown-formatted page bodies.
	Markdown bool
	// MaxPages caps how many pages of a document are parsed. Zero means all.
	MaxPages int
	// PreserveVerySmallText keeps text upstream would filter as noise.
	PreserveVerySmallText bool
	// ContinueOnPageError returns the pages that did parse rather than failing
	// the call, so one damaged page does not cost a whole document.
	ContinueOnPageError bool

	// TriageMaxPages caps one /is-complex window. Zero falls back to
	// maxTriageWindow, which is also its ceiling — upstream truncates a larger
	// request and reports the truncation as success.
	TriageMaxPages int
}

type Repository struct {
	client *infra.LiteparseClient
	opts   Options
}

func Init(client *infra.LiteparseClient, opts Options) *Repository {
	return &Repository{client: client, opts: opts}
}

// maxTriageWindow is the largest /is-complex call that can be trusted. It
// matches upstream's own maxPages default: asking for more in a single call is
// silently truncated to this anyway.
const maxTriageWindow = 1000

// triageWindowSize is how many pages one /is-complex call asks for.
//
// Smaller windows are not cheaper. Measured against an 11MB 2121-page
// document, /is-complex costs ~90s for 1000 pages and is dominated by
// re-uploading the file, so 18 windows of 120 take ~15min where 3 of 1000 take
// ~4.5min. The knob exists because the trade is a deployment's to make — small
// windows fail smaller and report progress sooner — and it is clamped to what
// upstream will honour.
func triageWindowSize(configured int) int {
	if configured < 1 {
		return maxTriageWindow
	}
	return min(configured, maxTriageWindow)
}

// Triage walks the document and returns every verdict at once. TriageStream is
// what the pipeline uses; this is the convenient form for a caller that wants
// the whole list and is not waiting on it.
func (r *Repository) Triage(ctx context.Context, filename string, open func() (io.ReadCloser, error)) ([]PageTriage, error) {
	var all []PageTriage
	err := r.TriageStream(ctx, filename, open, func(pages []PageTriage) error {
		all = append(all, pages...)
		return nil
	})
	return all, err
}

// TriageStream walks the document, one window at a time, handing each window's
// verdicts to onWindow as it arrives.
//
// Windowing is what makes the page count right. Upstream caps a single
// /is-complex call at 1000 pages and reports the truncation as success, so a
// 1790-page document used to come back as a complete-looking 1000 — and since
// this count is what the document's total_page is set from, and what the
// completeness check compares against, everything downstream agreed with it.
// Paging until a window comes back short is the only way to tell a document
// that ends at 1000 from one that was cut there.
//
// liteparse is stateless, so every window re-uploads the document; open is
// called once per window for that reason.
func (r *Repository) TriageStream(
	ctx context.Context,
	filename string,
	open func() (io.ReadCloser, error),
	onWindow func(pages []PageTriage) error,
) error {
	size := triageWindowSize(r.opts.TriageMaxPages)

	for from := 1; ; from += size {
		window := infra.PageRange{From: from, To: from + size - 1}
		// A cap from config wins over the natural end of the document.
		if r.opts.MaxPages > 0 && window.To > r.opts.MaxPages {
			window.To = r.opts.MaxPages
		}
		if window.To < window.From {
			break
		}

		got, err := r.triageWindow(ctx, filename, open, window)
		if err != nil {
			return err
		}

		// Handed over before the next window is asked for: that is the whole
		// point of streaming, and an error here ends the walk.
		if len(got) > 0 {
			if err := onWindow(toPageTriage(got)); err != nil {
				return err
			}
		}

		// Short window: the document ended inside it. An empty one ends the
		// walk too — it is what a window entirely past the last page returns.
		if len(got) < window.To-window.From+1 {
			break
		}
	}

	return nil
}

// toPageTriage converts one window's verdicts into the domain's shape.
func toPageTriage(pages []infra.PageComplexity) []PageTriage {
	out := make([]PageTriage, 0, len(pages))
	for _, p := range pages {
		out = append(out, PageTriage{
			Page:                 p.PageNumber,
			NeedsOCR:             p.NeedsOCR,
			Reasons:              p.Reasons,
			TextLength:           p.TextLength,
			TextCoverage:         p.TextCoverage,
			HasSubstantialImages: p.HasSubstantialImages,
			ImageBlockCount:      p.ImageBlockCount,
			ImageCoverage:        p.ImageCoverage,
			LargestImageCoverage: p.LargestImageCoverage,
			FullPageImage:        p.FullPageImage,
			IsGarbled:            p.IsGarbled,
			PageArea:             p.PageArea,
		})
	}
	return out
}

// triageWindow is one /is-complex call, with its own upload of the document.
func (r *Repository) triageWindow(
	ctx context.Context,
	filename string,
	open func() (io.ReadCloser, error),
	window infra.PageRange,
) ([]infra.PageComplexity, error) {
	body, err := open()
	if err != nil {
		return nil, fmt.Errorf("parser.Triage: open %s: %w", window, err)
	}
	defer body.Close()

	// One window per line: triage walks a long document in 1000-page steps,
	// and only this side knows which step it is on — upstream sees each call
	// as an unrelated request.
	started := time.Now()
	slog.DebugContext(ctx, "triage window started", "filename", filename, "window", window.String())

	pages, err := r.client.IsComplex(ctx, filename, body, window)
	if err != nil {
		slog.ErrorContext(ctx, "triage window failed", "filename", filename, "window", window.String(),
			"duration_ms", time.Since(started).Milliseconds(), "error", err)
		return nil, fmt.Errorf("parser.Triage: %s: %w", window, err)
	}

	slog.DebugContext(ctx, "triage window finished", "filename", filename, "window", window.String(),
		"pages", len(pages), "duration_ms", time.Since(started).Milliseconds())
	return pages, nil
}

// Text parses the given pages. Every page in one call shares the ocr flag —
// mixing them would either OCR pages that do not need it, or skip pages that do.
func (r *Repository) Text(ctx context.Context, filename string, body io.Reader, pages []int, ocr bool) ([]PageText, error) {
	opt := infra.ParseOptions{
		OCR:                   ocr,
		NumWorkers:            r.opts.NumWorkers,
		DPI:                   r.opts.ParseDPI,
		Pages:                 pages,
		Markdown:              r.opts.Markdown,
		MaxPages:              r.opts.MaxPages,
		PreserveVerySmallText: r.opts.PreserveVerySmallText,
		ContinueOnPageError:   r.opts.ContinueOnPageError,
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
		// Upstream populates both renderings, but outputFormat decides which one
		// it actually fills. Neither field is worth losing over that, so an
		// empty one falls back to the other: a page always has a body, and
		// whether it is markdown is recorded by the request, not guessed here.
		text, markdown := p.Text, p.Markdown
		if text == "" {
			text = markdown
		}
		if markdown == "" {
			markdown = text
		}
		out = append(out, PageText{Page: p.PageNum, Text: text, Markdown: markdown})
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
		out = append(out, PageImage{
			Page:     img.PageNumber,
			PNG:      img.PNG,
			MIMEType: img.MIMEType,
			Width:    img.Width,
			Height:   img.Height,
		})
	}
	return out, nil
}
