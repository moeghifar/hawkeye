package taxonomy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

func newRepo(t *testing.T) (*Repository, *bun.DB) {
	t.Helper()

	db := newTestDB(t)
	return &Repository{db: db}, db
}

func seedDoc(t *testing.T, db *bun.DB, id string) {
	t.Helper()

	now := time.Now().UTC()
	_, err := db.NewRaw(`INSERT INTO hawkeye_documents (id, filename, name, ext, hashed, object_key, created_at, updated_at)
		VALUES (?, 'a.pdf', 'a', 'pdf', ?, ?, ?, ?)`,
		id, "hash-"+id, "dev/docs-"+id+"/original.pdf", now, now).Exec(context.Background())
	if err != nil {
		t.Fatalf("seed doc: %v", err)
	}
}

// node creates one entry, deriving its path from the parent's, the way the
// service does.
func node(t *testing.T, repo *Repository, kind entity.TaxonomyType, slug string, parent *entity.Taxonomy) entity.Taxonomy {
	t.Helper()

	now := time.Now().UTC().Truncate(time.Second)
	entry := entity.Taxonomy{
		ID:         string(kind) + "-" + slug,
		Type:       kind,
		Name:       slug,
		Slug:       slug,
		Path:       slug,
		Visibility: entity.VisibilityPublic,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if parent != nil {
		entry.ParentID = &parent.ID
		entry.Path = parent.Path + "/" + slug
	}

	if err := repo.Create(context.Background(), entry); err != nil {
		t.Fatalf("create %s: %v", entry.Path, err)
	}
	return entry
}

// TestCreateRoundTrips is the check the column list needs: `columns`, the
// placeholder count, the Model tags and the migration DDL are four lists that
// must agree, edited at different times.
func TestCreateRoundTrips(t *testing.T) {
	ctx := context.Background()
	repo, _ := newRepo(t)

	root := node(t, repo, entity.TaxonomyTypeCategory, "kepegawaian", nil)
	child := node(t, repo, entity.TaxonomyTypeCategory, "mutasi", &root)

	got, err := repo.GetByID(ctx, child.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Path != "kepegawaian/mutasi" || got.Slug != "mutasi" {
		t.Fatalf("round trip: got path %q slug %q", got.Path, got.Slug)
	}
	if got.ParentID == nil || *got.ParentID != root.ID {
		t.Fatalf("parent link lost: %+v", got.ParentID)
	}
	if got.Type != entity.TaxonomyTypeCategory {
		t.Fatalf("type: got %q", got.Type)
	}
}

// TestPathIsUniquePerType is the reason type is part of the index: the same word
// is a reasonable name for both a tag and a folder, and one must not block the
// other.
func TestPathIsUniquePerType(t *testing.T) {
	ctx := context.Background()
	repo, _ := newRepo(t)

	node(t, repo, entity.TaxonomyTypeTag, "kepegawaian", nil)
	node(t, repo, entity.TaxonomyTypeCategory, "kepegawaian", nil)

	duplicate := entity.Taxonomy{
		ID: "tag-kepegawaian-2", Type: entity.TaxonomyTypeTag,
		Name: "kepegawaian", Slug: "kepegawaian", Path: "kepegawaian",
		Visibility: entity.VisibilityPublic,
		CreatedAt:  time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := repo.Create(ctx, duplicate); !errors.Is(err, entity.ErrTaxonomyDuplicate) {
		t.Fatalf("duplicate path within a type: got %v, want ErrTaxonomyDuplicate", err)
	}
}

// TestOneCategoryPerDocument covers the cardinality rule the whole design rests
// on. It is a partial unique index, not a service check, so it holds even if a
// caller reaches the table another way.
func TestOneCategoryPerDocument(t *testing.T) {
	ctx := context.Background()
	repo, db := newRepo(t)

	seedDoc(t, db, "doc-1")
	first := node(t, repo, entity.TaxonomyTypeCategory, "kepegawaian", nil)
	second := node(t, repo, entity.TaxonomyTypeCategory, "keuangan", nil)

	if err := repo.Attach(ctx, "doc-1", []entity.Taxonomy{first}); err != nil {
		t.Fatalf("attach first category: %v", err)
	}
	if err := repo.Attach(ctx, "doc-1", []entity.Taxonomy{second}); !errors.Is(err, entity.ErrTaxonomyDuplicate) {
		t.Fatalf("second category: got %v, want ErrTaxonomyDuplicate", err)
	}

	// Tags are the opposite: as many as you like.
	tagA := node(t, repo, entity.TaxonomyTypeTag, "regulasi", nil)
	tagB := node(t, repo, entity.TaxonomyTypeTag, "internal", nil)
	if err := repo.Attach(ctx, "doc-1", []entity.Taxonomy{tagA, tagB}); err != nil {
		t.Fatalf("attach two tags: %v", err)
	}

	found, err := repo.ForDocs(ctx, []string{"doc-1"})
	if err != nil {
		t.Fatalf("for docs: %v", err)
	}
	if len(found["doc-1"].Tags) != 2 {
		t.Errorf("tags: got %d, want 2", len(found["doc-1"].Tags))
	}
	if found["doc-1"].Category == nil || found["doc-1"].Category.Path != "kepegawaian" {
		t.Errorf("category: got %+v", found["doc-1"].Category)
	}
}

// TestRepathDescendants is what keeps the stored path honest: parent_id is the
// truth, path is derived from it, so renaming a node has to rewrite everything
// beneath it or a subtree drops out of its own listing.
func TestRepathDescendants(t *testing.T) {
	ctx := context.Background()
	repo, _ := newRepo(t)

	root := node(t, repo, entity.TaxonomyTypeCategory, "kepegawaian", nil)
	child := node(t, repo, entity.TaxonomyTypeCategory, "mutasi", &root)
	grandchild := node(t, repo, entity.TaxonomyTypeCategory, "pensiun", &child)

	// A sibling whose path merely starts with the same letters must not move.
	sibling := node(t, repo, entity.TaxonomyTypeCategory, "kepegawaian-lama", nil)

	root.Path = "sdm"
	root.Slug = "sdm"
	root.UpdatedAt = time.Now().UTC()
	if err := repo.Update(ctx, root); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := repo.RepathDescendants(ctx, "kepegawaian", "sdm"); err != nil {
		t.Fatalf("repath: %v", err)
	}

	for id, want := range map[string]string{
		child.ID:      "sdm/mutasi",
		grandchild.ID: "sdm/mutasi/pensiun",
		sibling.ID:    "kepegawaian-lama",
	} {
		got, err := repo.GetByID(ctx, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got.Path != want {
			t.Errorf("path of %s: got %q, want %q", id, got.Path, want)
		}
	}
}

// TestListUnderReturnsTheSubtree covers the read the stored path exists for.
func TestListUnderReturnsTheSubtree(t *testing.T) {
	ctx := context.Background()
	repo, _ := newRepo(t)

	root := node(t, repo, entity.TaxonomyTypeCategory, "kepegawaian", nil)
	node(t, repo, entity.TaxonomyTypeCategory, "mutasi", &root)
	node(t, repo, entity.TaxonomyTypeCategory, "kepegawaian-lama", nil)

	found, err := repo.List(ctx, ListFilter{
		Type:  string(entity.TaxonomyTypeCategory),
		Under: "kepegawaian",
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	got := paths(found)
	if len(got) != 2 || got[0] != "kepegawaian" || got[1] != "kepegawaian/mutasi" {
		t.Fatalf("subtree: got %v, want [kepegawaian kepegawaian/mutasi]", got)
	}
}

// TestListFiltersByTypeAndVisibility: one table serves two vocabularies, so a
// listing that ignored type would show folders in the tag picker.
func TestListFiltersByTypeAndVisibility(t *testing.T) {
	ctx := context.Background()
	repo, _ := newRepo(t)

	node(t, repo, entity.TaxonomyTypeTag, "regulasi", nil)
	node(t, repo, entity.TaxonomyTypeCategory, "kepegawaian", nil)

	hidden := node(t, repo, entity.TaxonomyTypeTag, "rahasia", nil)
	hidden.Visibility = entity.VisibilityHidden
	hidden.UpdatedAt = time.Now().UTC()
	if err := repo.Update(ctx, hidden); err != nil {
		t.Fatalf("hide: %v", err)
	}

	tags, err := repo.List(ctx, ListFilter{
		Type:       string(entity.TaxonomyTypeTag),
		Visibility: string(entity.VisibilityPublic),
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	got := paths(tags)
	// "default" is seeded in every database, so the public tags are it plus
	// regulasi — and neither the category nor the hidden tag.
	if !contains(got, "regulasi") || !contains(got, "default") {
		t.Errorf("public tags: got %v", got)
	}
	if contains(got, "kepegawaian") || contains(got, "rahasia") {
		t.Errorf("listing leaked another type or a hidden entry: %v", got)
	}
}

// TestMigrationSeedsTheDefaultTag: an upload that names no tags resolves
// "default", so a database without it would leave every such upload untagged.
func TestMigrationSeedsTheDefaultTag(t *testing.T) {
	ctx := context.Background()
	repo, _ := newRepo(t)

	found, err := repo.ByPaths(ctx, string(entity.TaxonomyTypeTag), []string{"default"})
	if err != nil {
		t.Fatalf("by paths: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf(`the migration did not seed a "default" tag: got %v`, paths(found))
	}
	if found[0].Visibility != entity.VisibilityPublic {
		t.Errorf("default tag is %s, want PUBLIC", found[0].Visibility)
	}
	// Seeded timestamps come from the database, not from Go, so they have to
	// survive the scan back into time.Time.
	if found[0].CreatedAt.IsZero() {
		t.Error("default tag has no created_at")
	}
}

// TestForDocsOmitsDeletedEntries is the drift check the join table exists to
// make unnecessary: a retired entry disappears from its documents, no backfill.
func TestForDocsOmitsDeletedEntries(t *testing.T) {
	ctx := context.Background()
	repo, db := newRepo(t)

	seedDoc(t, db, "doc-1")
	retired := node(t, repo, entity.TaxonomyTypeTag, "retired", nil)
	if err := repo.Attach(ctx, "doc-1", []entity.Taxonomy{retired}); err != nil {
		t.Fatalf("attach: %v", err)
	}
	if err := repo.SoftDelete(ctx, retired.ID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	found, err := repo.ForDocs(ctx, []string{"doc-1"})
	if err != nil {
		t.Fatalf("for docs: %v", err)
	}
	if len(found["doc-1"].Tags) != 0 {
		t.Fatalf("deleted entry still attached: %v", paths(found["doc-1"].Tags))
	}
}

// TestHasChildrenGuardsDeletion: deleting a node with children would leave their
// parent_id pointing at a deleted row.
func TestHasChildren(t *testing.T) {
	ctx := context.Background()
	repo, _ := newRepo(t)

	root := node(t, repo, entity.TaxonomyTypeCategory, "kepegawaian", nil)
	child := node(t, repo, entity.TaxonomyTypeCategory, "mutasi", &root)

	if has, err := repo.HasChildren(ctx, root.ID); err != nil || !has {
		t.Fatalf("root: got has=%v err=%v, want true", has, err)
	}
	if has, err := repo.HasChildren(ctx, child.ID); err != nil || has {
		t.Fatalf("leaf: got has=%v err=%v, want false", has, err)
	}
}

func paths(entries []entity.Taxonomy) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.Path)
	}
	return out
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
