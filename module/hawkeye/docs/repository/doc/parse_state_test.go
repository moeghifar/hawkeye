package doc

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/moeghifar/hawkeye/migrations"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// The parse queue is two states and three statements, and every interesting
// thing about it is in the WHERE clause: who wins a claim, what a poll skips,
// what a restart leaves behind. Fakes cannot check any of that, so these run
// against a real migrated Postgres and skip without one.
//
//	TEST_DB_DSN=postgres://… go test ./module/hawkeye/docs/...
//
// They truncate the documents table — not the taxonomies, whose seeded default
// row other tests rely on — so point them at a scratch database.

func newTestDB(t *testing.T) *bun.DB {
	t.Helper()

	dsn := os.Getenv("TEST_DB_DSN")
	if dsn == "" {
		t.Skip("TEST_DB_DSN is not set; skipping the database-backed tests")
	}

	sqldb := sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(dsn)))
	db := bun.NewDB(sqldb, pgdialect.New())
	t.Cleanup(func() { db.Close() })

	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("connect TEST_DB_DSN: %v", err)
	}
	if err := migrations.Up(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.NewRaw(
		`TRUNCATE hawkeye_document_taxonomies, hawkeye_pages, hawkeye_documents CASCADE`).Exec(ctx); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return db
}

// seed inserts documents in IDLE, oldest first, and returns the repository.
func seed(t *testing.T, db *bun.DB, ids ...string) *Repository {
	t.Helper()

	ctx := context.Background()
	repo := &Repository{db: db}

	// Staggered updated_at, because that is the order the poll promises.
	base := time.Now().UTC().Add(-time.Hour)
	for i, id := range ids {
		if _, err := db.NewRaw(`
			INSERT INTO hawkeye_documents (id, filename, name, ext, mime_type, hashed, object_key, parse_state, created_at, updated_at)
			VALUES (?, ?, ?, 'pdf', 'application/pdf', 'h-'||?, 'k-'||?, ?, ?, ?)`,
			id, id+".pdf", id, id, id, entity.ParseStateIdle, base, base.Add(time.Duration(i)*time.Minute),
		).Exec(ctx); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	return repo
}

func stateOf(t *testing.T, db *bun.DB, id string) entity.ParseState {
	t.Helper()
	var state entity.ParseState
	if err := db.NewRaw(`SELECT parse_state FROM hawkeye_documents WHERE id = ?`, id).
		Scan(context.Background(), &state); err != nil {
		t.Fatalf("read state of %s: %v", id, err)
	}
	return state
}

func attemptOf(t *testing.T, db *bun.DB, id string) int {
	t.Helper()
	var n int
	if err := db.NewRaw(`SELECT parse_attempt FROM hawkeye_documents WHERE id = ?`, id).
		Scan(context.Background(), &n); err != nil {
		t.Fatalf("read attempt of %s: %v", id, err)
	}
	return n
}

// TestQueueForParsingIsIdempotent: two requests for the same document must not
// become two jobs, and the WHERE clause is what enforces it.
func TestQueueForParsingIsIdempotent(t *testing.T) {
	db := newTestDB(t)
	repo := seed(t, db, "doc-1")
	ctx := context.Background()

	first, err := repo.QueueForParsing(ctx, "doc-1")
	if err != nil {
		t.Fatalf("QueueForParsing: %v", err)
	}
	if !first {
		t.Fatal("an idle document was not queued")
	}
	if got := stateOf(t, db, "doc-1"); got != entity.ParseStateQueued {
		t.Fatalf("state = %q, want QUEUED", got)
	}

	again, err := repo.QueueForParsing(ctx, "doc-1")
	if err != nil {
		t.Fatalf("QueueForParsing again: %v", err)
	}
	if again {
		t.Error("a document already waiting was queued a second time")
	}
}

// TestQueueForParsingLeavesAParsingDocumentAlone: re-queueing a document that
// is mid-parse would have a second runner claim it out from under the first.
func TestQueueForParsingLeavesAParsingDocumentAlone(t *testing.T) {
	db := newTestDB(t)
	repo := seed(t, db, "doc-1")
	ctx := context.Background()

	_, _ = repo.QueueForParsing(ctx, "doc-1")
	if _, err := repo.ClaimQueued(ctx, "doc-1"); err != nil {
		t.Fatalf("ClaimQueued: %v", err)
	}

	queued, err := repo.QueueForParsing(ctx, "doc-1")
	if err != nil {
		t.Fatalf("QueueForParsing: %v", err)
	}
	if queued {
		t.Error("a document being parsed was queued again")
	}
	if got := stateOf(t, db, "doc-1"); got != entity.ParseStateParsing {
		t.Errorf("state = %q, want it left PARSING", got)
	}
}

// TestOnlyOneClaimWins is the race the whole design turns on: a document can
// reach one runner down the channel and another through the poll.
func TestOnlyOneClaimWins(t *testing.T) {
	db := newTestDB(t)
	repo := seed(t, db, "doc-1")
	ctx := context.Background()

	_, _ = repo.QueueForParsing(ctx, "doc-1")

	var wins int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			won, err := repo.ClaimQueued(ctx, "doc-1")
			if err != nil {
				return
			}
			if won {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if wins != 1 {
		t.Fatalf("%d runners claimed the same document, want 1", wins)
	}
	if got := attemptOf(t, db, "doc-1"); got != 1 {
		t.Errorf("parse_attempt = %d, want 1", got)
	}
}

// TestClaimNextQueuedTakesTheOldest: the poll is the only ordering the queue
// has, so a document must not be able to starve behind newer ones.
func TestClaimNextQueuedTakesTheOldest(t *testing.T) {
	db := newTestDB(t)
	repo := seed(t, db, "doc-1", "doc-2", "doc-3")
	ctx := context.Background()

	// Queued newest-first, so only updated_at can produce the right order.
	for _, id := range []string{"doc-3", "doc-2", "doc-1"} {
		if _, err := repo.QueueForParsing(ctx, id); err != nil {
			t.Fatalf("QueueForParsing %s: %v", id, err)
		}
	}

	// QueueForParsing moves updated_at, so the order is the order they were
	// asked for: doc-3, then doc-2, then doc-1.
	for _, want := range []string{"doc-3", "doc-2", "doc-1"} {
		got, ok, err := repo.ClaimNextQueued(ctx)
		if err != nil {
			t.Fatalf("ClaimNextQueued: %v", err)
		}
		if !ok || got != want {
			t.Fatalf("ClaimNextQueued = (%q, %v), want %q", got, ok, want)
		}
		if state := stateOf(t, db, got); state != entity.ParseStateParsing {
			t.Errorf("%s is %q after being claimed, want PARSING", got, state)
		}
	}
}

// TestClaimNextQueuedIsEmptyWithNothingWaiting: an idle pool polls forever, and
// a poll that invented work would parse documents twice.
func TestClaimNextQueuedIsEmptyWithNothingWaiting(t *testing.T) {
	db := newTestDB(t)
	repo := seed(t, db, "doc-1")

	id, ok, err := repo.ClaimNextQueued(context.Background())
	if err != nil {
		t.Fatalf("ClaimNextQueued: %v", err)
	}
	if ok {
		t.Fatalf("claimed %q with nothing queued", id)
	}
}

// TestConcurrentPollsTakeDifferentDocuments is what SKIP LOCKED is for: two
// runners polling at the same instant must not block on the same row, nor both
// take it.
func TestConcurrentPollsTakeDifferentDocuments(t *testing.T) {
	db := newTestDB(t)
	repo := seed(t, db, "doc-1", "doc-2")
	ctx := context.Background()

	_, _ = repo.QueueForParsing(ctx, "doc-1")
	_, _ = repo.QueueForParsing(ctx, "doc-2")

	var mu sync.Mutex
	taken := map[string]int{}

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, ok, err := repo.ClaimNextQueued(ctx)
			if err != nil || !ok {
				return
			}
			mu.Lock()
			taken[id]++
			mu.Unlock()
		}()
	}
	wg.Wait()

	if len(taken) != 2 {
		t.Fatalf("two polls took %v, want one document each", taken)
	}
	for id, n := range taken {
		if n != 1 {
			t.Errorf("%s was taken %d times", id, n)
		}
	}
}

// TestResetStuckParsingRequeues: a parse can outlive a deploy, and a document
// left PARSING by a dead process must come back as work rather than as a row
// someone has to notice.
func TestResetStuckParsingRequeues(t *testing.T) {
	db := newTestDB(t)
	repo := seed(t, db, "doc-1", "doc-2")
	ctx := context.Background()

	_, _ = repo.QueueForParsing(ctx, "doc-1")
	_, _ = repo.ClaimQueued(ctx, "doc-1")

	n, err := repo.ResetStuckParsing(ctx)
	if err != nil {
		t.Fatalf("ResetStuckParsing: %v", err)
	}
	if n != 1 {
		t.Fatalf("reset %d documents, want 1", n)
	}
	if got := stateOf(t, db, "doc-1"); got != entity.ParseStateQueued {
		t.Errorf("the stranded document is %q, want QUEUED so it is picked up again", got)
	}
	// And it is: the poll finds it.
	if id, ok, _ := repo.ClaimNextQueued(ctx); !ok || id != "doc-1" {
		t.Errorf("the poll returned (%q, %v), want the requeued document", id, ok)
	}
	// An untouched document stays untouched.
	if got := stateOf(t, db, "doc-2"); got != entity.ParseStateIdle {
		t.Errorf("an idle document became %q", got)
	}
}
