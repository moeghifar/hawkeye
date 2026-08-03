package parser

import (
	"context"
	"io"
)

// PageTriage is one page's OCR verdict.
type PageTriage struct {
	Page     int
	NeedsOCR bool
}

// PageText is one page's extracted text.
type PageText struct {
	Page int
	Text string
}

// PageImage is one rendered page.
type PageImage struct {
	Page int
	PNG  []byte
}

// ParserRepository is the parser sidecar as the domain sees it: pages in,
// text and images out. It hides liteparse's wire shapes, so swapping the
// transport (REST today, gRPC later) changes nothing above this line.
type ParserRepository interface {
	Triage(ctx context.Context, filename string, body io.Reader) ([]PageTriage, error)
	Text(ctx context.Context, filename string, body io.Reader, pages []int, ocr bool) ([]PageText, error)
	Images(ctx context.Context, filename string, body io.Reader, pages []int) ([]PageImage, error)
}
