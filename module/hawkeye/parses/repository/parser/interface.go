package parser

import (
	"context"
	"io"
)

// PageTriage is one page's OCR verdict and the measurements behind it.
//
// NeedsOCR is what routes a batch. Everything else is provenance: it is the
// only record of why a page extracted the way it did, and it costs nothing
// because /is-complex already returns it. TextCoverage near zero with
// FullPageImage set is a scan; IsGarbled is a broken font encoding, which looks
// like a successful parse and is not one. Those two failures need opposite
// fixes, and without these numbers they are indistinguishable after the fact.
type PageTriage struct {
	Page     int
	NeedsOCR bool
	Reasons  []string

	TextLength           int
	TextCoverage         float64
	HasSubstantialImages bool
	ImageBlockCount      int
	ImageCoverage        float64
	LargestImageCoverage float64
	FullPageImage        bool
	IsGarbled            bool
	PageArea             float64
}

// PageText is one page's extracted body, in both renderings upstream produces.
//
// Markdown keeps the headings, tables and lists that Text collapses. Both are
// stored: markdown is what anything reasoning over the page should read, and
// text stays the cheap thing to search and count.
type PageText struct {
	Page     int
	Text     string
	Markdown string
}

// PageImage is one rendered page. Width and Height are the raster's pixel
// dimensions, so they describe the PNG that actually gets stored.
type PageImage struct {
	Page     int
	PNG      []byte
	MIMEType string
	Width    int
	Height   int
}

// ParserRepository is the parser sidecar as the domain sees it: pages in,
// text and images out. It hides liteparse's wire shapes, so swapping the
// transport (REST today, gRPC later) changes nothing above this line.
type ParserRepository interface {
	// TriageStream walks the document in windows and hands each window's
	// verdicts over as it arrives, rather than accumulating them.
	//
	// Streaming is what lets the pages of window 1 reach the parse pools while
	// window 2 is still being triaged. On a long document that is the
	// difference between the pools idling through the whole walk and starting
	// within one window of it.
	//
	// onWindow is called from the walking goroutine, in window order, and its
	// error ends the walk.
	TriageStream(
		ctx context.Context,
		filename string,
		open func() (io.ReadCloser, error),
		onWindow func(pages []PageTriage) error,
	) error
	Text(ctx context.Context, filename string, body io.Reader, pages []int, ocr bool) ([]PageText, error)
	Images(ctx context.Context, filename string, body io.Reader, pages []int) ([]PageImage, error)
}
