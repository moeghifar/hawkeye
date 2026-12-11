package parse

import (
	"context"
	"testing"
)

// The queue has two halves and they have to agree: the row says a document was
// asked for, the channel says where to start, and exactly one runner parses it.

// fullQueue refuses everything, standing in for a triage channel with no room.
type fullQueue struct{}

func (fullQueue) Enqueue(TriageJob) bool { return false }

// TestStartQueuesRatherThanParses: Start returns to an HTTP handler in
// milliseconds, so all it may do is record the ask and hand the id over.
func TestStartQueuesRatherThanParses(t *testing.T) {
	p := newPipeline(t, 20, nil, 250, 50)
	q := &docQueue{}
	p.uc.queue = q

	results := p.uc.Start(context.Background(), []string{"doc-1"})

	if len(results) != 1 || !results[0].Accepted {
		t.Fatalf("Start returned %+v, want the document accepted", results)
	}
	if len(q.ids) != 1 || q.ids[0] != "doc-1" {
		t.Errorf("channel got %v, want the document", q.ids)
	}
	if !p.docs.queued["doc-1"] {
		t.Error("the document was not recorded as waiting: a restart would lose it")
	}
	if len(p.parser.textCalls) != 0 {
		t.Errorf("Start made %d parse calls, want 0", len(p.parser.textCalls))
	}
}

// TestStartRefusesADocumentAlreadyAskedFor: a second request for a document
// already queued or parsing is accepted-but-not-restarted, not a duplicate job.
func TestStartRefusesADocumentAlreadyAskedFor(t *testing.T) {
	p := newPipeline(t, 20, nil, 250, 50)
	p.uc.queue = &docQueue{}

	p.uc.Start(context.Background(), []string{"doc-1"})
	again := p.uc.Start(context.Background(), []string{"doc-1"})

	if len(again) != 1 || again[0].Accepted {
		t.Fatalf("second Start returned %+v, want it refused", again)
	}
	if again[0].Reason != ReasonAlreadyParsing {
		t.Errorf("reason = %q, want %q", again[0].Reason, ReasonAlreadyParsing)
	}
}

// TestStartSurvivesAFullChannel is why the row exists. The channel is the fast
// path; losing a place in it costs latency, not the work.
func TestStartSurvivesAFullChannel(t *testing.T) {
	p := newPipeline(t, 20, nil, 250, 50)
	p.uc.queue = fullQueue{}

	results := p.uc.Start(context.Background(), []string{"doc-1"})

	if len(results) != 1 || !results[0].Accepted {
		t.Fatalf("Start returned %+v, want the document accepted anyway", results)
	}
	if !p.docs.queued["doc-1"] {
		t.Fatal("a document that missed the channel was not left waiting in the database")
	}

	// And an idle runner finds it.
	job, ok := p.uc.NextQueued(context.Background())
	if !ok || job.DocID != "doc-1" {
		t.Fatalf("NextQueued returned (%+v, %v), want the waiting document", job, ok)
	}
	if !job.Claimed {
		t.Error("NextQueued returned an unclaimed job: the caller would try to claim a document it already owns and lose")
	}
}

// TestNextQueuedIsEmptyWithNothingWaiting: an idle pool ticks once a minute
// forever, and a fallback that invented work would parse documents twice.
func TestNextQueuedIsEmptyWithNothingWaiting(t *testing.T) {
	p := newPipeline(t, 20, nil, 250, 50)

	if job, ok := p.uc.NextQueued(context.Background()); ok {
		t.Fatalf("NextQueued returned %q with nothing waiting", job.DocID)
	}
}

// TestOnlyOneRunnerParsesADocument is the race the claim exists for: a document
// can reach a runner down the channel and be found in the database by another
// at the same time.
func TestOnlyOneRunnerParsesADocument(t *testing.T) {
	p := newPipeline(t, 20, nil, 250, 50)
	p.uc.queue = &docQueue{}

	p.uc.Start(context.Background(), []string{"doc-1"})

	// The database fallback wins it first.
	job, ok := p.uc.NextQueued(context.Background())
	if !ok {
		t.Fatal("the fallback found nothing waiting")
	}

	// The channel's runner arrives with the same id and finds it taken.
	if err := p.uc.Run(context.Background(), job.DocID, false); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if p.docs.claims != 1 {
		t.Errorf("the document was claimed %d times, want 1", p.docs.claims)
	}
	if p.plain.queued() != 0 {
		t.Errorf("the losing runner triaged %d pages, want 0", p.plain.queued())
	}
}

// TestTheClaimingRunnerParses: the other side of the race — a runner that wins
// the claim does the work.
func TestTheClaimingRunnerParses(t *testing.T) {
	p := newPipeline(t, 20, []int{1, 2}, 250, 50)
	p.uc.queue = &docQueue{}

	p.uc.Start(context.Background(), []string{"doc-1"})

	if err := p.uc.Run(context.Background(), "doc-1", false); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if p.docs.claims != 1 {
		t.Errorf("the document was claimed %d times, want 1", p.docs.claims)
	}
	if p.plain.queued() != 18 || p.ocr.queued() != 2 {
		t.Errorf("queued plain=%d ocr=%d pages, want 18 and 2", p.plain.queued(), p.ocr.queued())
	}
}

// TestResumedDocumentIsParsedNotSkipped is the restart the whole queue exists
// for, wired the way the triage pool wires it.
//
// A process that dies mid-parse leaves its document in PARSING. The next boot
// releases it to QUEUED, an idle runner's fallback claims it — moving it back to
// PARSING as it reads — and hands the job to the handler. The handler used to
// discard what the fallback knew and tell Run the document was unclaimed, so Run
// tried to claim a row no longer in QUEUED, lost, and returned having parsed
// nothing. The document sat in PARSING with no runner behind it, and the next
// restart repeated the whole sequence.
//
// Carrying Claimed on the job is what fixes it, so this asserts the job the
// fallback produces is the job Run is given.
func TestResumedDocumentIsParsedNotSkipped(t *testing.T) {
	p := newPipeline(t, 20, []int{1, 2}, 250, 50)
	p.uc.queue = &docQueue{}
	ctx := context.Background()

	// A previous process was parsing this document when it died; the boot
	// releases it back to QUEUED, which is a row waiting with no channel entry.
	if _, err := p.docs.QueueForParsing(ctx, "doc-1"); err != nil {
		t.Fatalf("QueueForParsing: %v", err)
	}

	// The idle runner's fallback finds and claims it.
	job, ok := p.uc.NextQueued(ctx)
	if !ok {
		t.Fatal("the fallback found nothing waiting: a released document would never be picked up")
	}

	// The handler passes the job through exactly as the pool does.
	if err := p.uc.Run(ctx, job.DocID, job.Claimed); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if p.plain.queued() != 18 || p.ocr.queued() != 2 {
		t.Fatalf("the resumed document queued plain=%d ocr=%d pages, want 18 and 2: it was skipped, not parsed",
			p.plain.queued(), p.ocr.queued())
	}
	if p.docs.claims != 1 {
		t.Errorf("the document was claimed %d times, want 1", p.docs.claims)
	}
}
