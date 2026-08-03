package parse

import "github.com/moeghifar/hawkeye/module/parses/repository/parser"

// Batch is a group of pages sent to the parser in one call. Every page in a
// batch shares OCR: liteparse takes ocrEnabled per request, so a mixed batch
// would either OCR pages that do not need it, or skip pages that do.
type Batch struct {
	Pages []int
	OCR   bool
}

// planBatches splits triaged pages into non-OCR batches followed by OCR ones.
//
// Order matters: non-OCR pages return in milliseconds, so putting them first
// makes progress visible almost immediately, while OCR pages take ~1.7 min each.
func planBatches(pages []parser.PageTriage, size int) []Batch {
	if size < 1 {
		size = 1
	}

	var plain, ocr []int
	for _, p := range pages {
		if p.NeedsOCR {
			ocr = append(ocr, p.Page)
		} else {
			plain = append(plain, p.Page)
		}
	}

	batches := chunk(plain, size, false)
	return append(batches, chunk(ocr, size, true)...)
}

func chunk(pages []int, size int, ocr bool) []Batch {
	var out []Batch
	for start := 0; start < len(pages); start += size {
		end := start + size
		if end > len(pages) {
			end = len(pages)
		}
		out = append(out, Batch{Pages: pages[start:end], OCR: ocr})
	}
	return out
}
