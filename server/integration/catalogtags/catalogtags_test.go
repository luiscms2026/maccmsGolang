// Package catalogtags_test holds the D03 integration slice for tag reference
// and use_count recomputation (标签引用及重算联测). It wires the real
// service/catalog/tags.Service to a real SQL store over isolated SQLite, then
// drives the same operations a content slice would perform:
//
//   - create tags through tags.Service (slug conflict resolution,
//     uk_name/uk_slug uniqueness backed by the database);
//   - write content_tag reference rows (mid,rid,tag_id,sort) directly, which
//     is the shape the out-of-scope v11 TagService::sync()/attachIds() would
//     produce — this slice owns only the reference/recount wiring, not sync;
//   - delete-protection (ErrTagInUse) and recount (use_count from the
//     content_tag GROUP BY) both run against the real tables, not the
//     in-memory store.
//
// The business rules themselves are not re-modeled here; they live in
// service/catalog/tags. The SQL store below is the integration adapter for the
// tags.Store persistence boundary (production wiring maps it to MySQL
// tag/content_tag; here it is SQLite so the slice runs with no external
// service). Values are synthetic only: no database, no network, no real data.
package catalogtags_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tags"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// tagRow maps the v11 `tag` table (20260910000003_create_taxonomy_tables.php:55).
// created_at is intentionally omitted from the model: the service slice never
// reads/writes it, and the column is nullable in the schema.
type tagRow struct {
	ID       int32  `gorm:"column:id;primaryKey"`
	Name     string `gorm:"column:name"`
	Slug     string `gorm:"column:slug"`
	UseCount int32  `gorm:"column:use_count"`
}

func (tagRow) TableName() string { return "tag" }

// contentTagRow maps the v11 `content_tag` table (PK mid,rid,tag_id).
type contentTagRow struct {
	Mid   int8  `gorm:"column:mid;primaryKey"`
	Rid   int32 `gorm:"column:rid;primaryKey"`
	TagID int32 `gorm:"column:tag_id;primaryKey"`
	Sort  int16 `gorm:"column:sort"`
}

func (contentTagRow) TableName() string { return "content_tag" }

// sqlStore is the integration adapter for tags.Store over a real SQL database.
// It enforces uk_name/uk_slug through the database unique constraints and
// classifies a duplicate-key failure by which column collided (mirroring the
// distinction v11 TagService makes between uk_name and uk_slug conflicts).
type sqlStore struct {
	db *gorm.DB
}

func (s *sqlStore) FindByName(ctx context.Context, name string) (*tags.Tag, bool, error) {
	var row tagRow
	if err := s.db.WithContext(ctx).Where("name = ?", name).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return row.toTag(), true, nil
}

func (s *sqlStore) FindByID(ctx context.Context, id int32) (*tags.Tag, bool, error) {
	var row tagRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return row.toTag(), true, nil
}

func (s *sqlStore) Insert(ctx context.Context, name, slug string) (*tags.Tag, error) {
	row := &tagRow{Name: name, Slug: slug, UseCount: 0}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			// The insert was rejected by a unique constraint; classify which
			// column collided. name first: the service maps uk_name conflicts
			// to tag_name_duplicate, while uk_slug conflicts trigger the slug
			// retry loop.
			var n int64
			if cErr := s.db.WithContext(ctx).Model(&tagRow{}).Where("name = ?", name).Count(&n).Error; cErr != nil {
				return nil, cErr
			}
			if n > 0 {
				return nil, tags.ErrNameConflict
			}
			return nil, tags.ErrSlugConflict
		}
		return nil, err
	}
	return row.toTag(), nil
}

func (s *sqlStore) Referenced(ctx context.Context, ids []int32) (bool, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&contentTagRow{}).Where("tag_id IN ?", ids).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *sqlStore) CountReferences(ctx context.Context) (map[int32]int32, error) {
	type row struct {
		TagID int32 `gorm:"column:tag_id"`
		Cnt   int64 `gorm:"column:cnt"`
	}
	var rows []row
	if err := s.db.WithContext(ctx).
		Raw(`SELECT tag_id, count(*) AS cnt FROM content_tag GROUP BY tag_id`).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int32]int32, len(rows))
	for _, r := range rows {
		out[r.TagID] = int32(r.Cnt)
	}
	return out, nil
}

func (s *sqlStore) SetUseCounts(ctx context.Context, counts map[int32]int32) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Mirror v11 recount: zero every tag, then apply the GROUP BY counts.
		if err := tx.Exec(`UPDATE tag SET use_count = 0 WHERE id > 0`).Error; err != nil {
			return err
		}
		for id, n := range counts {
			if err := tx.Model(&tagRow{}).Where("id = ?", id).Update("use_count", n).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *sqlStore) Delete(ctx context.Context, ids []int32) error {
	return s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&tagRow{}).Error
}

func (r *tagRow) toTag() *tags.Tag {
	return &tags.Tag{ID: r.ID, Name: r.Name, Slug: r.Slug, UseCount: r.UseCount}
}

// fixture aggregates the real tags.Service and the shared isolated SQLite
// database, plus the raw *gorm.DB so tests can write content_tag rows directly
// (the content-side reference write that sync()/attachIds() owns and that is
// out of scope for this slice).
type fixture struct {
	db  *gorm.DB
	svc *tags.Service
}

// newFixture opens a temp-file SQLite database and creates only the two tables
// this slice touches (`tag`, `content_tag`) with the v11 unique constraints.
// `_txlock=immediate` + busy_timeout let transactions serialize like MySQL row
// locks for this single-threaded test scope. All data is synthetic and lives
// in t.TempDir (auto-recycled).
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "catalogtags.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		TranslateError: true,
		Logger:         logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	stmts := []string{
		`CREATE TABLE tag (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL DEFAULT '' UNIQUE,
			slug TEXT NOT NULL DEFAULT '' UNIQUE,
			use_count INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NULL
		)`,
		`CREATE TABLE content_tag (
			mid INTEGER NOT NULL,
			rid INTEGER NOT NULL,
			tag_id INTEGER NOT NULL,
			sort INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (mid, rid, tag_id)
		)`,
		`CREATE INDEX idx_tag ON content_tag (tag_id, mid)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	store := &sqlStore{db: db}
	return &fixture{db: db, svc: tags.New(store, slugFunc)}
}

// slugFunc is a deterministic stand-in for v11 Pinyin::slug: it maps the few
// inputs this slice needs and returns "" (→ hash fallback) otherwise, exactly
// like the service-level unit tests. Real pinyin/transliteration is an
// integrator wiring concern, not re-modeled here.
func slugFunc(name string) string {
	switch name {
	case "café":
		return "cafe"
	case "cafe":
		return "cafe"
	case "热血":
		return "re-xue"
	case "好":
		return "hao"
	case "hao":
		return "hao"
	default:
		return ""
	}
}

// attach writes one content_tag reference row (the shape sync()/attachIds()
// produces), simulating a content write that references a tag.
func (f *fixture) attach(t *testing.T, mid int8, rid, tagID int32, sort int16) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, ?)`,
		mid, rid, tagID, sort,
	).Error; err != nil {
		t.Fatalf("attach content_tag(%d,%d,%d): %v", mid, rid, tagID, err)
	}
}

// detachAll removes every content_tag row for a tag, simulating the content
// side deleting its references before the tag can be deleted.
func (f *fixture) detachAll(t *testing.T, tagID int32) {
	t.Helper()
	if err := f.db.Exec(`DELETE FROM content_tag WHERE tag_id = ?`, tagID).Error; err != nil {
		t.Fatalf("detach content_tag for tag %d: %v", tagID, err)
	}
}

// setUseCount overwrites use_count directly in the database (simulating a stale
// value written by an earlier out-of-band path).
func (f *fixture) setUseCount(t *testing.T, id, n int32) {
	t.Helper()
	if err := f.db.Exec(`UPDATE tag SET use_count = ? WHERE id = ?`, n, id).Error; err != nil {
		t.Fatalf("set use_count %d for tag %d: %v", id, n, err)
	}
}

// useCountInDB reads use_count straight from the table, bypassing the adapter,
// to prove the recount actually persisted to the database.
func (f *fixture) useCountInDB(t *testing.T, id int32) int32 {
	t.Helper()
	var n int32
	if err := f.db.Raw(`SELECT use_count FROM tag WHERE id = ?`, id).Scan(&n).Error; err != nil {
		t.Fatalf("read use_count for tag %d: %v", id, err)
	}
	return n
}

// slugInDB reads the slug straight from the table for a tag id.
func (f *fixture) slugInDB(t *testing.T, id int32) string {
	t.Helper()
	var slug string
	if err := f.db.Raw(`SELECT slug FROM tag WHERE id = ?`, id).Scan(&slug).Error; err != nil {
		t.Fatalf("read slug for tag %d: %v", id, err)
	}
	return slug
}

// tagExistsInDB reports whether a tag row exists in the table.
func (f *fixture) tagExistsInDB(t *testing.T, id int32) bool {
	t.Helper()
	var n int64
	if err := f.db.Model(&tagRow{}).Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count tag %d: %v", id, err)
	}
	return n > 0
}

// TestD03 is the D03 domain entry for this integration slice. It runs the two
// acceptance halves this package owns: tag reference (in-use delete protection)
// and use_count recount.
func TestD03(t *testing.T) {
	t.Run("G3", func(t *testing.T) {
		t.Run("create_slug_conflict_suffix", testCreateSlugConflictSuffix)
		t.Run("create_duplicate_name_rejected", testCreateDuplicateNameRejected)
		t.Run("store_insert_classifies_duplicate_key", testStoreInsertClassifiesDuplicateKey)
		t.Run("delete_in_use_rejected", testDeleteInUseRejected)
		t.Run("delete_batch_all_or_nothing", testDeleteBatchAllOrNothing)
	})
	t.Run("recount", func(t *testing.T) {
		t.Run("use_count_from_references", testRecountUseCountFromReferences)
		t.Run("orphan_reference_ignored", testRecountOrphanReferenceIgnored)
		t.Run("stale_use_count_does_not_block_delete", testStaleUseCountDoesNotBlockDelete)
		t.Run("recount_after_detach_zeroes", testRecountAfterDetachZeroes)
	})
}

// testCreateSlugConflictSuffix verifies the uk_slug-conflict retry against the
// real database: "café" and "cafe" are distinct names but transliterate to the
// same slug, so the second gets a numeric suffix instead of failing.
func testCreateSlugConflictSuffix(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	first, err := f.svc.Create(ctx, "café")
	if err != nil {
		t.Fatalf("Create(café): %v", err)
	}
	if first.Slug != "cafe" {
		t.Fatalf("first slug = %q, want %q", first.Slug, "cafe")
	}

	second, err := f.svc.Create(ctx, "cafe")
	if err != nil {
		t.Fatalf("Create(cafe): %v", err)
	}
	if second.Slug != "cafe-2" {
		t.Fatalf("second slug = %q, want %q", second.Slug, "cafe-2")
	}

	// Both rows persisted under distinct slugs, straight from the table.
	if !f.tagExistsInDB(t, first.ID) || !f.tagExistsInDB(t, second.ID) {
		t.Fatalf("both tags must be persisted, ids %d/%d", first.ID, second.ID)
	}
	if got := f.slugInDB(t, second.ID); got != "cafe-2" {
		t.Fatalf("second persisted slug = %q, want %q", got, "cafe-2")
	}
}

// testCreateDuplicateNameRejected verifies uk_name against the real database:
// creating the same normalized name twice is rejected as tag_name_duplicate.
func testCreateDuplicateNameRejected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	if _, err := f.svc.Create(ctx, "热血"); err != nil {
		t.Fatalf("first Create(热血): %v", err)
	}
	if _, err := f.svc.Create(ctx, "热血"); !errors.Is(err, tags.ErrNameDuplicate) {
		t.Fatalf("second Create error = %v, want ErrNameDuplicate", err)
	}
}

// testStoreInsertClassifiesDuplicateKey exercises the sqlStore.Insert duplicate-
// key classification against the real database: a name collision (uk_name) must
// surface as tags.ErrNameConflict and a slug collision (uk_slug) as
// tags.ErrSlugConflict. This is the branch the service relies on to tell
// "retry with another slug suffix" apart from "name already taken"; the
// create() pre-check normally hides the name branch, so it is exercised here
// directly (mirroring v11's reliance on MySQL duplicate-key error codes at
// TagService.php:405-455).
func testStoreInsertClassifiesDuplicateKey(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	first, err := f.svc.Create(ctx, "café")
	if err != nil {
		t.Fatalf("Create(café): %v", err)
	}
	if first.Slug != "cafe" {
		t.Fatalf("first slug = %q, want %q", first.Slug, "cafe")
	}

	store := &sqlStore{db: f.db}

	// Name collision (uk_name): "café" already exists, slug "cafe-2" is free.
	if _, err := store.Insert(ctx, "café", "cafe-2"); !errors.Is(err, tags.ErrNameConflict) {
		t.Fatalf("Insert(name conflict) error = %v, want ErrNameConflict", err)
	}

	// Slug collision (uk_slug): "espresso" is a new name, slug "cafe" is taken.
	if _, err := store.Insert(ctx, "espresso", "cafe"); !errors.Is(err, tags.ErrSlugConflict) {
		t.Fatalf("Insert(slug conflict) error = %v, want ErrSlugConflict", err)
	}
}

// testDeleteInUseRejected verifies the reference half end-to-end: a tag that
// content_tag still references cannot be deleted (ErrTagInUse); after the
// references are removed the same delete succeeds and the row is gone.
func testDeleteInUseRejected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	tag, err := f.svc.Create(ctx, "被引用")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// A content write references the tag (two rows across mid 1 and mid 2).
	f.attach(t, 1, 100, tag.ID, 1)
	f.attach(t, 2, 200, tag.ID, 1)

	if err := f.svc.Delete(ctx, []int32{tag.ID}); !errors.Is(err, tags.ErrTagInUse) {
		t.Fatalf("Delete(referenced) error = %v, want ErrTagInUse", err)
	}
	if !f.tagExistsInDB(t, tag.ID) {
		t.Fatalf("referenced tag must not be deleted")
	}

	// Remove the references; delete must now succeed.
	f.detachAll(t, tag.ID)
	if err := f.svc.Delete(ctx, []int32{tag.ID}); err != nil {
		t.Fatalf("Delete(after detach) error = %v, want nil", err)
	}
	if f.tagExistsInDB(t, tag.ID) {
		t.Fatalf("unreferenced tag must be deleted")
	}
}

// testDeleteBatchAllOrNothing verifies a batch containing one referenced tag
// rejects the whole batch (no sibling is deleted), and a batch containing an
// unknown id fails with not_found before deleting anything.
func testDeleteBatchAllOrNothing(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	free, err := f.svc.Create(ctx, "自由")
	if err != nil {
		t.Fatalf("Create(free): %v", err)
	}
	used, err := f.svc.Create(ctx, "占用")
	if err != nil {
		t.Fatalf("Create(used): %v", err)
	}
	f.attach(t, 1, 300, used.ID, 1)

	if err := f.svc.Delete(ctx, []int32{free.ID, used.ID}); !errors.Is(err, tags.ErrTagInUse) {
		t.Fatalf("Delete([free,used]) err = %v, want ErrTagInUse", err)
	}
	if !f.tagExistsInDB(t, free.ID) || !f.tagExistsInDB(t, used.ID) {
		t.Fatalf("rejected batch must leave both tags intact")
	}

	if err := f.svc.Delete(ctx, []int32{free.ID, 9999}); !errors.Is(err, tags.ErrNotFound) {
		t.Fatalf("Delete([free,unknown]) err = %v, want ErrNotFound", err)
	}
	if !f.tagExistsInDB(t, free.ID) {
		t.Fatalf("unknown-id batch must not delete the known tag")
	}
}

// testRecountAfterDetachZeroes verifies a second recount after references are
// removed zeros the previously counted tag.
func testRecountAfterDetachZeroes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	tag, err := f.svc.Create(ctx, "好")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	f.attach(t, 1, 400, tag.ID, 1)
	if err := f.svc.Recount(ctx); err != nil {
		t.Fatalf("first Recount: %v", err)
	}
	if got := f.useCountInDB(t, tag.ID); got != 1 {
		t.Fatalf("after first Recount use_count = %d, want 1", got)
	}
	f.detachAll(t, tag.ID)
	if err := f.svc.Recount(ctx); err != nil {
		t.Fatalf("second Recount: %v", err)
	}
	if got := f.useCountInDB(t, tag.ID); got != 0 {
		t.Fatalf("after detach Recount use_count = %d, want 0", got)
	}
}

// testRecountUseCountFromReferences verifies recount against the real tables:
// use_count is zeroed then rebuilt from the content_tag GROUP BY tag_id, so
// referenced tags get their real count and unreferenced tags get zeroed — even
// when their stale value was non-zero.
func testRecountUseCountFromReferences(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	a, err := f.svc.Create(ctx, "好")
	if err != nil {
		t.Fatalf("Create(好): %v", err)
	}
	b, err := f.svc.Create(ctx, "hao")
	if err != nil {
		t.Fatalf("Create(hao): %v", err)
	}
	c, err := f.svc.Create(ctx, "热血")
	if err != nil {
		t.Fatalf("Create(热血): %v", err)
	}

	// Shape stale use_counts: A and B are wrong, C already 0.
	f.setUseCount(t, a.ID, 999)
	f.setUseCount(t, b.ID, 7)

	// A referenced 3 times (across mid/rid), B referenced twice, C none.
	f.attach(t, 1, 1, a.ID, 1)
	f.attach(t, 1, 2, a.ID, 1)
	f.attach(t, 2, 3, a.ID, 1)
	f.attach(t, 1, 4, b.ID, 1)
	f.attach(t, 1, 5, b.ID, 2)

	if err := f.svc.Recount(ctx); err != nil {
		t.Fatalf("Recount: %v", err)
	}

	if got := f.useCountInDB(t, a.ID); got != 3 {
		t.Fatalf("A use_count = %d, want 3", got)
	}
	if got := f.useCountInDB(t, b.ID); got != 2 {
		t.Fatalf("B use_count = %d, want 2", got)
	}
	if got := f.useCountInDB(t, c.ID); got != 0 {
		t.Fatalf("C use_count = %d, want 0 (unreferenced must be zeroed)", got)
	}
}

// testRecountOrphanReferenceIgnored verifies recount does not fail on a
// content_tag row whose tag_id no longer exists, and does not create a phantom
// tag for it.
func testRecountOrphanReferenceIgnored(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	a, err := f.svc.Create(ctx, "好")
	if err != nil {
		t.Fatalf("Create(好): %v", err)
	}
	// Reference a non-existent tag id.
	f.attach(t, 1, 1, 9999, 1)

	if err := f.svc.Recount(ctx); err != nil {
		t.Fatalf("Recount: %v", err)
	}
	if f.tagExistsInDB(t, 9999) {
		t.Fatalf("orphan reference must not create a tag")
	}
	if got := f.useCountInDB(t, a.ID); got != 0 {
		t.Fatalf("A use_count = %d, want 0", got)
	}
}

// testStaleUseCountDoesNotBlockDelete ties the two halves together: delete
// protection keys off actual content_tag rows, never use_count. A tag with a
// stale non-zero use_count but no content_tag reference is still deletable.
func testStaleUseCountDoesNotBlockDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	tag, err := f.svc.Create(ctx, "过期计数")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	f.setUseCount(t, tag.ID, 42)

	if err := f.svc.Delete(ctx, []int32{tag.ID}); err != nil {
		t.Fatalf("Delete(stale use_count, no reference) error = %v, want nil (not ErrTagInUse)", err)
	}
	if f.tagExistsInDB(t, tag.ID) {
		t.Fatalf("tag with stale use_count but no reference must be deleted")
	}
}
