package parse

import (
	"context"
	"testing"
	"time"

	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
)

// TestSaveImageTouchesOnlyTheImageColumns: the screenshot pool writes behind
// the parse pool, so its write must land on the row without disturbing the
// text the other writer put there.
func TestSaveImageTouchesOnlyTheImageColumns(t *testing.T) {
	ctx := context.Background()

	db := newTestDB(t)
	if _, err := db.NewRaw(`INSERT INTO hawkeye_documents (id, filename, name, ext, hashed, object_key, created_at, updated_at)
		VALUES ('doc-1', 'a.pdf', 'a', 'pdf', 'h', 'k', ?, ?)`,
		time.Now(), time.Now()).Exec(ctx); err != nil {
		t.Fatalf("seed doc: %v", err)
	}

	repo := &Repository{db: db}
	now := time.Now().UTC().Truncate(time.Second)

	stored := entity.Parse{
		ID: "parse-1", DocumentID: "doc-1", Page: 7,
		RawTxt: "flat text", RawMd: "# heading", OCRReasons: "[]",
		CharCount: 9, ParseDPI: 150,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.Save(ctx, stored); err != nil {
		t.Fatalf("save page: %v", err)
	}

	if err := repo.SaveImage(ctx, entity.PageImage{
		DocumentID: "doc-1", Page: 7,
		RawImg: "parses/doc-1/7.png", ImgBytes: 4096,
		ImgWidth: 648, ImgHeight: 426, ImgMime: "image/png",
	}); err != nil {
		t.Fatalf("save image: %v", err)
	}

	got, err := repo.GetByID(ctx, "parse-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.RawImg != "parses/doc-1/7.png" || got.ImgBytes != 4096 ||
		got.ImgWidth != 648 || got.ImgHeight != 426 || got.ImgMime != "image/png" {
		t.Errorf("image columns not written: %+v", got)
	}
	if got.RawTxt != stored.RawTxt || got.RawMd != stored.RawMd {
		t.Errorf("the render overwrote the text: raw_txt=%q raw_md=%q", got.RawTxt, got.RawMd)
	}

	// A page that was never stored has nothing to attach to, and that is not
	// an error — the row is the parse pool's to create.
	if err := repo.SaveImage(ctx, entity.PageImage{DocumentID: "doc-1", Page: 99}); err != nil {
		t.Errorf("SaveImage for an unstored page: %v", err)
	}
}

// TestSaveRoundTripsEveryColumn is the check the column list needs: `columns`,
// the placeholder count, the Model tags and the migration DDL are four lists
// that must agree, edited at different times. A real migrated database is the
// only thing that notices when one of them drifts.
func TestSaveRoundTripsEveryColumn(t *testing.T) {
	ctx := context.Background()

	db := newTestDB(t)

	// document_id is a foreign key, so the parent has to exist.
	if _, err := db.NewRaw(`INSERT INTO hawkeye_documents (id, filename, name, ext, hashed, object_key, created_at, updated_at)
		VALUES ('doc-1', 'a.pdf', 'a', 'pdf', 'h', 'k', ?, ?)`,
		time.Now(), time.Now()).Exec(ctx); err != nil {
		t.Fatalf("seed doc: %v", err)
	}

	repo := &Repository{db: db}
	now := time.Now().UTC().Truncate(time.Second)

	want := entity.Parse{
		ID: "parse-1", DocumentID: "doc-1", Page: 7,
		RawImg: "parses/doc-1/7.png", RawTxt: "flat text", RawMd: "# heading\n\n| a | b |",
		NeedsOCR: true, OCRReasons: `["scanned"]`,
		TextLength: 3516, TextCoverage: 0.2039,
		HasSubstantialImages: true, ImageBlockCount: 2,
		ImageCoverage: 0.51, LargestImageCoverage: 0.42,
		FullPageImage: true, IsGarbled: true, PageArea: 63564.13,
		CharCount: 9, ImgBytes: 4096, ParseDPI: 150, DurationMS: 1234,
		ImgWidth: 648, ImgHeight: 426, ImgMime: "image/png",
		CreatedAt: now, UpdatedAt: now,
	}

	if err := repo.Save(ctx, want); err != nil {
		t.Fatalf("insert: %v", err)
	}

	got, err := repo.GetByID(ctx, "parse-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	got.CreatedAt, got.UpdatedAt = want.CreatedAt, want.UpdatedAt // driver time fidelity is not what this tests

	if got != want {
		t.Errorf("round trip lost data:\n got %+v\nwant %+v", got, want)
	}

	// Save is an upsert, so the update arm has to carry every column it owns —
	// a re-parse that silently drops the new ones would otherwise pass
	// unnoticed. The image columns are not among them: they belong to
	// SaveImage, and a re-parse must leave the render it wrote alone.
	want.RawMd = "# updated"
	want.IsGarbled = false
	if err := repo.Save(ctx, want); err != nil {
		t.Fatalf("update: %v", err)
	}

	got, err = repo.GetByID(ctx, "parse-1")
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if got.RawMd != "# updated" || got.IsGarbled {
		t.Errorf("update did not carry the new columns: raw_md=%q is_garbled=%v",
			got.RawMd, got.IsGarbled)
	}
	if got.ImgWidth != want.ImgWidth || got.RawImg != want.RawImg {
		t.Errorf("re-parse clobbered the render: raw_img=%q img_width=%d",
			got.RawImg, got.ImgWidth)
	}
}

// TestStatsCountsRowsNotWrites is the >100% case. A page written twice — a
// retried triage window re-queues it, or a batch outlives a failed run — moves
// a counter twice but is still one row, and the progress numbers have to say
// one.
func TestStatsCountsRowsNotWrites(t *testing.T) {
	ctx := context.Background()

	db := newTestDB(t)
	if _, err := db.NewRaw(`INSERT INTO hawkeye_documents (id, filename, name, ext, hashed, object_key, created_at, updated_at)
		VALUES ('doc-1', 'a.pdf', 'a', 'pdf', 'h', 'k', ?, ?)`,
		time.Now(), time.Now()).Exec(ctx); err != nil {
		t.Fatalf("seed doc: %v", err)
	}

	repo := &Repository{db: db}
	now := time.Now().UTC()

	// Three pages, one of them OCR, and page 1 stored twice.
	for _, p := range []struct {
		id   string
		page int
		ocr  bool
	}{{"p1", 1, false}, {"p2", 2, true}, {"p3", 3, false}, {"p1-again", 1, false}} {
		if err := repo.Save(ctx, entity.Parse{
			ID: p.id, DocumentID: "doc-1", Page: p.page, NeedsOCR: p.ocr,
			OCRReasons: "[]", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("save page %d: %v", p.page, err)
		}
	}

	// Only two of the three have a render yet.
	for _, page := range []int{1, 2} {
		if err := repo.SaveImage(ctx, entity.PageImage{
			DocumentID: "doc-1", Page: page, RawImg: "k/page.png", ImgBytes: 1,
		}); err != nil {
			t.Fatalf("save image %d: %v", page, err)
		}
	}

	got, err := repo.Stats(ctx, "doc-1")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	want := entity.PageStats{Parsed: 3, Screenshot: 2, OCR: 1}
	if got != want {
		t.Errorf("stats = %+v, want %+v", got, want)
	}
}

// TestStatsOfADocumentWithNoPages: a document queued but not yet parsed has no
// rows, and the aggregate must answer zero rather than fail on a NULL sum.
func TestStatsOfADocumentWithNoPages(t *testing.T) {
	ctx := context.Background()

	repo := &Repository{db: newTestDB(t)}
	got, err := repo.Stats(ctx, "doc-nothing")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if (got != entity.PageStats{}) {
		t.Errorf("stats = %+v, want zeroes", got)
	}
}
