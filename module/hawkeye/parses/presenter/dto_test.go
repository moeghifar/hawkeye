package presenter

import (
	"testing"

	docentity "github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
)

// TestPercentOfIsCapped: the counts and the total come from different moments —
// pages are stored while triage is still walking and total_page is 0, and a
// total revised down leaves rows behind it. Neither may be reported as more
// than complete.
func TestPercentOfIsCapped(t *testing.T) {
	cases := []struct {
		name  string
		count int
		total int
		want  float64
	}{
		{"half", 10, 20, 50},
		{"complete", 20, 20, 100},
		{"more rows than the total", 25, 20, 100},
		{"no total yet", 7, 0, 0},
		{"nothing stored", 0, 20, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := percentOf(tc.count, tc.total); got != tc.want {
				t.Errorf("percentOf(%d, %d) = %v, want %v", tc.count, tc.total, got, tc.want)
			}
		})
	}
}

// TestStatusReportsCountedPagesNotTheRowCounter: the document row's own
// page_parsed counts writes and can overshoot. The response must carry the
// counted rows instead, and say separately how far the renders have got.
func TestStatusReportsCountedPagesNotTheRowCounter(t *testing.T) {
	doc := docentity.Doc{
		ID:        "doc-1",
		TotalPage: 20,
		// What a re-queued page did to the counter, and the percentage the row
		// derived from it.
		PageParsed:           26,
		PageParsedPercentage: 130,
		OCRPageCount:         5,
	}
	stats := entity.PageStats{Parsed: 20, Screenshot: 8, OCR: 4}

	got := toStatusResponse(doc, stats)

	if got.PageParsed != 20 || got.PageParsedPercentage != 100 {
		t.Errorf("parsed = %d (%v%%), want 20 (100%%) from the counted rows",
			got.PageParsed, got.PageParsedPercentage)
	}
	if got.PageScreenshot != 8 || got.PageScreenshotPercentage != 40 {
		t.Errorf("screenshots = %d (%v%%), want 8 (40%%)",
			got.PageScreenshot, got.PageScreenshotPercentage)
	}
	// The plan and the outcome are both reported, and they are allowed to
	// differ: triage judged five pages to need OCR, four of them are stored.
	if got.OCRPageCount != 5 || got.OCRPageParsed != 4 {
		t.Errorf("ocr planned/parsed = %d/%d, want 5/4", got.OCRPageCount, got.OCRPageParsed)
	}
}
