package parse

import (
	"sort"

	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository/parser"
)

// Batch is a group of pages sent to the parser in one call. Every page in a
// batch shares OCR: liteparse takes ocrEnabled per request, so a mixed batch
// would either OCR pages that do not need it, or skip pages that do.
//
// Pages need not be adjacent. The scanned pages of a document rarely are, and
// targetPages takes a list, so [1 5 6 10 13] is one call.
//
// Triage travels with the batch so every stored page can record the verdict
// that routed it, keyed by page number.
type Batch struct {
	Pages  []int
	OCR    bool
	Triage map[int]parser.PageTriage
}

// PageJob is one triaged page on its way to a parse pool: the verdict, plus
// enough about the document to ask the parser for that page.
//
// One page rather than a planned batch is what makes the pipeline stream. A
// verdict is queued the instant /is-complex produces it, so pages start moving
// while their document is still being walked; the batching that a parser call
// needs happens in the pool, out of triage's way. It is self-contained because
// it crosses into another pool's runner, which never sees the window it came
// from.
type PageJob struct {
	DocID     string
	Filename  string
	DocDir    string
	ObjectKey string

	// OCR is the page's routing verdict, repeated here so a batch built from
	// these jobs knows which kind of call it is without re-reading Triage.
	OCR    bool
	Triage parser.PageTriage
}

// ScreenshotJob is one already-stored page on its way to the screenshot pool.
// It carries no triage: the verdict routed the page to a parse pool and is
// already on the row, and this pool only fills in the render.
type ScreenshotJob struct {
	DocID     string
	Filename  string
	DocDir    string
	ObjectKey string
	Page      int
}

// assemble turns one pool's batch of pages back into a parser call. Every job
// in it shares a document — the batcher groups by document id — and a kind, as
// the two parse pools never mix.
//
// Pages are sorted and deduplicated: they arrive in triage order, which is
// already ascending, but a page re-queued by a retried window would otherwise
// be asked for twice in one call.
func assemble(jobs []PageJob) (BatchJob, bool) {
	if len(jobs) == 0 {
		return BatchJob{}, false
	}

	first := jobs[0]
	triage := make(map[int]parser.PageTriage, len(jobs))
	for _, j := range jobs {
		triage[j.Triage.Page] = j.Triage
	}

	pages := make([]int, 0, len(triage))
	for page := range triage {
		pages = append(pages, page)
	}
	sort.Ints(pages)

	return BatchJob{
		DocID:     first.DocID,
		Filename:  first.Filename,
		DocDir:    first.DocDir,
		ObjectKey: first.ObjectKey,
		Batch:     Batch{Pages: pages, OCR: first.OCR, Triage: triage},
	}, true
}
