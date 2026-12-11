package parse

import (
	"testing"

	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository/parser"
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

// jobsFor turns triage verdicts into the page jobs a pool would have received.
func jobsFor(pages []parser.PageTriage) []PageJob {
	out := make([]PageJob, 0, len(pages))
	for _, p := range pages {
		out = append(out, PageJob{
			DocID: "doc-1", Filename: "doc.pdf", ObjectKey: "dev/docs-doc-1/original.pdf",
			OCR: p.NeedsOCR, Triage: p,
		})
	}
	return out
}

func TestAssembleEmptyBatch(t *testing.T) {
	if _, ok := assemble(nil); ok {
		t.Fatal("an empty batch assembled into a parser call")
	}
}

// TestAssembleCarriesTheDocument: a parser call names one file, and the pages
// alone do not say which.
func TestAssembleCarriesTheDocument(t *testing.T) {
	job, ok := assemble(jobsFor(triage(3)))
	if !ok {
		t.Fatal("assemble refused a non-empty batch")
	}
	if job.DocID != "doc-1" || job.Filename != "doc.pdf" || job.ObjectKey != "dev/docs-doc-1/original.pdf" {
		t.Fatalf("assembled job lost the document: %+v", job)
	}
}

// TestAssembleSortsAndDeduplicates: pages arrive in triage order, but a window
// retried after a partial failure can queue a page twice, and asking liteparse
// for the same page twice in one call is at best waste.
func TestAssembleSortsAndDeduplicates(t *testing.T) {
	pages := []parser.PageTriage{{Page: 13}, {Page: 1}, {Page: 5}, {Page: 1}, {Page: 6}}

	job, _ := assemble(jobsFor(pages))

	want := []int{1, 5, 6, 13}
	if len(job.Batch.Pages) != len(want) {
		t.Fatalf("pages = %v, want %v", job.Batch.Pages, want)
	}
	for i, p := range want {
		if job.Batch.Pages[i] != p {
			t.Fatalf("pages = %v, want %v", job.Batch.Pages, want)
		}
	}
}

// TestAssembleKeepsEveryPagesVerdict: the verdict is what each stored row
// records, so a batch that drops one stores a page claiming it needed no OCR.
func TestAssembleKeepsEveryPagesVerdict(t *testing.T) {
	pages := triage(20, 1, 5, 6, 10, 13)
	job, _ := assemble(jobsFor(pages))

	if len(job.Batch.Triage) != 20 {
		t.Fatalf("batch carries %d verdicts for 20 pages", len(job.Batch.Triage))
	}
	for _, p := range pages {
		if got := job.Batch.Triage[p.Page]; got.NeedsOCR != p.NeedsOCR {
			t.Errorf("page %d verdict NeedsOCR=%v, want %v", p.Page, got.NeedsOCR, p.NeedsOCR)
		}
	}
}

// TestAssembleTakesItsKindFromThePages: the pools never mix kinds, so the
// batch's OCR flag — which becomes liteparse's ocrEnabled — is the pages' own.
func TestAssembleTakesItsKindFromThePages(t *testing.T) {
	plain, _ := assemble(jobsFor(triage(3)))
	if plain.Batch.OCR {
		t.Error("a batch of plain pages assembled as an OCR call")
	}

	scanned, _ := assemble(jobsFor(triage(3, 1, 2, 3)))
	if !scanned.Batch.OCR {
		t.Error("a batch of scanned pages assembled as a plain call")
	}
}

// TestAssembleKeepsNonAdjacentPagesInOneCall: the scanned pages of a document
// are rarely contiguous, and targetPages takes a list, so one call covers
// [1 5 6 10 13] rather than five.
func TestAssembleKeepsNonAdjacentPagesInOneCall(t *testing.T) {
	var scanned []parser.PageTriage
	for _, p := range triage(20, 1, 5, 6, 10, 13) {
		if p.NeedsOCR {
			scanned = append(scanned, p)
		}
	}

	job, _ := assemble(jobsFor(scanned))

	want := []int{1, 5, 6, 10, 13}
	if len(job.Batch.Pages) != len(want) {
		t.Fatalf("pages = %v, want %v in one call", job.Batch.Pages, want)
	}
	for i, p := range want {
		if job.Batch.Pages[i] != p {
			t.Fatalf("pages = %v, want %v", job.Batch.Pages, want)
		}
	}
}
