package parse

import (
	"testing"

	"github.com/moeghifar/hawkeye/module/parses/repository/parser"
)

// triage builds a page list where the given page numbers need OCR.
func triage(total int, ocrPages ...int) []parser.PageTriage {
	needs := make(map[int]bool, len(ocrPages))
	for _, p := range ocrPages {
		needs[p] = true
	}

	pages := make([]parser.PageTriage, 0, total)
	for p := 1; p <= total; p++ {
		pages = append(pages, parser.PageTriage{Page: p, NeedsOCR: needs[p]})
	}
	return pages
}

func TestPlanBatches(t *testing.T) {
	tests := []struct {
		name      string
		pages     []parser.PageTriage
		size      int
		wantOCR   int
		wantPlain int
	}{
		{name: "empty", pages: nil, size: 5},
		{name: "all plain", pages: triage(12), size: 5, wantPlain: 3},
		{name: "all ocr", pages: triage(3, 1, 2, 3), size: 5, wantOCR: 1},
		{name: "exact multiple", pages: triage(10, 1, 2, 3, 4, 5), size: 5, wantOCR: 1, wantPlain: 1},
		{name: "mixed remainder", pages: triage(7, 1, 2, 3), size: 5, wantOCR: 1, wantPlain: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			batches := planBatches(tt.pages, tt.size)

			var ocr, plain, covered int
			for _, b := range batches {
				if len(b.Pages) == 0 || len(b.Pages) > tt.size {
					t.Fatalf("batch size %d out of range 1..%d", len(b.Pages), tt.size)
				}
				covered += len(b.Pages)
				if b.OCR {
					ocr++
				} else {
					plain++
				}
			}

			if ocr != tt.wantOCR || plain != tt.wantPlain {
				t.Fatalf("batches: ocr=%d plain=%d, want ocr=%d plain=%d", ocr, plain, tt.wantOCR, tt.wantPlain)
			}
			if covered != len(tt.pages) {
				t.Fatalf("covered %d pages, want %d", covered, len(tt.pages))
			}
		})
	}
}

// The measured document: 121 pages, 27 of which need OCR.
func TestPlanBatchesMeasuredDocument(t *testing.T) {
	ocrPages := []int{1, 3, 22, 23, 25, 26, 27, 31, 32, 33, 34, 35, 50, 52, 59, 60,
		75, 82, 91, 98, 99, 108, 110, 114, 115, 118, 119}

	batches := planBatches(triage(121, ocrPages...), 5)

	var ocr, plain int
	seen := map[int]bool{}
	for _, b := range batches {
		if b.OCR {
			ocr++
		} else {
			plain++
		}
		for _, p := range b.Pages {
			if seen[p] {
				t.Fatalf("page %d appears in more than one batch", p)
			}
			seen[p] = true
		}
	}

	if ocr != 6 || plain != 19 {
		t.Fatalf("got ocr=%d plain=%d batches, want 6 and 19", ocr, plain)
	}
	if len(seen) != 121 {
		t.Fatalf("covered %d pages, want 121", len(seen))
	}
}

func TestPlanBatchesRunsPlainPagesFirst(t *testing.T) {
	batches := planBatches(triage(4, 1, 2), 5)

	if len(batches) != 2 || batches[0].OCR || !batches[1].OCR {
		t.Fatalf("want a non-OCR batch before the OCR batch, got %+v", batches)
	}
}
