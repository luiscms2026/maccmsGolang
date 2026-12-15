// Package t06 is the wave-6 cross-package verification of the read-only
// integration module server/integration/catalogtags (wave-5 T06), domain 03
// 标签引用及重算联测 (D03 tag reference & use_count recount).
//
// Unlike catalogtree/cataloglinks, the read-only module here is a test-only
// package (`package catalogtags_test`) with no importable exported surface:
// its SQLite adapter (sqlStore) lives inside its own _test.go. There is no
// production GORM adapter for tags.Store yet (the wave-5 log lists that as
// 待联调). Cross-package verification therefore cannot import that module; it
// must re-derive the same D03 acceptance contract from a *different* package,
// holding only the exported surface of service/catalog/tags (Service, Store,
// MemoryStore, sentinel errors) plus a fresh, independently written SQL Store
// adapter and a synthetic SQLite fixture.
//
// The point is independence: if the wave-5 sqlStore adapter had a bug that its
// own tests compensated for, this package — a second, differently-implemented
// adapter built only from the Store interface and the v11 schema — would
// surface it. The cross-store parity test also proves the service's rules are
// store-agnostic (in-memory reference vs SQL) and that both implementations
// satisfy the same Store contract.
//
// All data is synthetic and lives in t.TempDir(); no real DB, network or
// credentials are involved.
package t06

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

// Compile-time contract: the independently-written adapter must satisfy the
// production tags.Store interface from an external package.
var _ tags.Store = (*sqlStore)(nil)

// tagRow is the GORM model for the v11 `tag` table
// (20260910000003_create_taxonomy_tables.php:55) plus the uk_slug unique index
// added later (20260911000001_add_tag_uk_slug.php:57). uk_name / uk_slug are
// declared as named unique indexes so AutoMigrate reproduces both constraints.
type tagRow struct {
	ID       int32  `gorm:"column:id;primaryKey;autoIncrement"`
	Name     string `gorm:"column:name;uniqueIndex:uk_name"`
	Slug     string `gorm:"column:slug;uniqueIndex:uk_slug"`
	UseCount int32  `gorm:"column:use_count;not null;default:0"`
}

// TableName pins the `tag` table name.
func (tagRow) TableName() string { return "tag" }

// contentTagRow is the GORM model for the v11 `content_tag` table (PK mid,rid,
// tag_id). The composite primary key mirrors the v11 schema.
type contentTagRow struct {
	Mid   int8  `gorm:"column:mid;primaryKey"`
	Rid   int32 `gorm:"column:rid;primaryKey"`
	TagID int32 `gorm:"column:tag_id;primaryKey"`
	Sort  int16 `gorm:"column:sort;not null;default:0"`
}

// TableName pins the `content_tag` table name.
func (contentTagRow) TableName() string { return "content_tag" }

// sqlStore is an independent GORM/SQLite implementation of tags.Store. It
// deliberately uses declarative AutoMigrate + model-based queries rather than
// the read-only module's raw-SQL adapter, so the two implementations are not
// copies: only the Store interface and the v11 schema constrain them.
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
	row := &tagRow{Name: name, Slug: slug}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			// A unique constraint rejected the insert; classify which column
			// collided (name first), mirroring v11 TagService's distinction
			// between uk_name and uk_slug conflicts.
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
	type cnt struct {
		TagID int32 `gorm:"column:tag_id"`
		Cnt   int32 `gorm:"column:cnt"`
	}
	var rows []cnt
	if err := s.db.WithContext(ctx).
		Model(&contentTagRow{}).
		Select("tag_id, count(*) AS cnt").
		Group("tag_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int32]int32, len(rows))
	for _, r := range rows {
		out[r.TagID] = r.Cnt
	}
	return out, nil
}

func (s *sqlStore) SetUseCounts(ctx context.Context, counts map[int32]int32) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&tagRow{}).Where("id > 0").Update("use_count", 0).Error; err != nil {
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

// slugFunc is a deterministic stand-in for v11 Pinyin::slug, mapping the few
// inputs this verification needs and returning "" (→ hash fallback) otherwise,
// matching the service-level tests. Real pinyin/transliteration is integrator
// wiring, not re-modeled here.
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

// newFixture opens a temp-file SQLite database, AutoMigrates the two tables
// with their v11 unique constraints, and returns the real tags.Service wired
// over the independent adapter plus the raw *gorm.DB for reference rows.
func newFixture(t *testing.T) (*tags.Service, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t06.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	if err := db.AutoMigrate(&tagRow{}, &contentTagRow{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	return tags.New(&sqlStore{db: db}, slugFunc), db
}

// attach inserts one content_tag reference row, simulating the content-side
// write (v11 sync()/attachIds() shape: mid,rid,tag_id,sort).
func attach(t *testing.T, db *gorm.DB, mid int8, rid, tagID int32, sort int16) {
	t.Helper()
	if err := db.Create(&contentTagRow{Mid: mid, Rid: rid, TagID: tagID, Sort: sort}).Error; err != nil {
		t.Fatalf("attach content_tag(%d,%d,%d): %v", mid, rid, tagID, err)
	}
}

func useCountInDB(t *testing.T, db *gorm.DB, id int32) int32 {
	t.Helper()
	var n int32
	if err := db.Raw(`SELECT use_count FROM tag WHERE id = ?`, id).Scan(&n).Error; err != nil {
		t.Fatalf("read use_count for tag %d: %v", id, err)
	}
	return n
}

func slugInDB(t *testing.T, db *gorm.DB, id int32) string {
	t.Helper()
	var slug string
	if err := db.Raw(`SELECT slug FROM tag WHERE id = ?`, id).Scan(&slug).Error; err != nil {
		t.Fatalf("read slug for tag %d: %v", id, err)
	}
	return slug
}

func tagExistsInDB(t *testing.T, db *gorm.DB, id int32) bool {
	t.Helper()
	var n int64
	if err := db.Model(&tagRow{}).Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count tag %d: %v", id, err)
	}
	return n > 0
}

// TestCrossPackageSlugConflictSuffix verifies, from an external package, the
// D03 slug-conflict retry over a real database: "café" and "cafe" are distinct
// names but transliterate to the same slug, so the second gets a numeric
// suffix rather than failing (uk_slug backed by the real unique index).
func TestCrossPackageSlugConflictSuffix(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	first, err := svc.Create(ctx, "café")
	if err != nil {
		t.Fatalf("Create(café): %v", err)
	}
	if first.Slug != "cafe" {
		t.Fatalf("first slug = %q, want %q", first.Slug, "cafe")
	}

	second, err := svc.Create(ctx, "cafe")
	if err != nil {
		t.Fatalf("Create(cafe): %v", err)
	}
	if second.Slug != "cafe-2" {
		t.Fatalf("second slug = %q, want %q", second.Slug, "cafe-2")
	}
	if got := slugInDB(t, db, second.ID); got != "cafe-2" {
		t.Fatalf("second persisted slug = %q, want %q", got, "cafe-2")
	}
}

// TestCrossPackageDuplicateNameRejected verifies uk_name over the real
// database: creating the same normalized name twice is rejected as
// tag_name_duplicate (ErrNameDuplicate).
func TestCrossPackageDuplicateNameRejected(t *testing.T) {
	svc, _ := newFixture(t)
	ctx := context.Background()

	if _, err := svc.Create(ctx, "热血"); err != nil {
		t.Fatalf("first Create(热血): %v", err)
	}
	if _, err := svc.Create(ctx, "热血"); !errors.Is(err, tags.ErrNameDuplicate) {
		t.Fatalf("second Create error = %v, want ErrNameDuplicate", err)
	}
}

// TestCrossPackageDeleteInUseRejected verifies the reference half end-to-end
// from another package: a tag still referenced by content_tag cannot be
// deleted (ErrTagInUse); after references are removed the same delete succeeds.
func TestCrossPackageDeleteInUseRejected(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	tag, err := svc.Create(ctx, "被引用")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	attach(t, db, 1, 100, tag.ID, 1)
	attach(t, db, 2, 200, tag.ID, 1)

	if err := svc.Delete(ctx, []int32{tag.ID}); !errors.Is(err, tags.ErrTagInUse) {
		t.Fatalf("Delete(referenced) error = %v, want ErrTagInUse", err)
	}
	if !tagExistsInDB(t, db, tag.ID) {
		t.Fatalf("referenced tag must not be deleted")
	}

	if err := db.Where("tag_id = ?", tag.ID).Delete(&contentTagRow{}).Error; err != nil {
		t.Fatalf("detach: %v", err)
	}
	if err := svc.Delete(ctx, []int32{tag.ID}); err != nil {
		t.Fatalf("Delete(after detach) error = %v, want nil", err)
	}
	if tagExistsInDB(t, db, tag.ID) {
		t.Fatalf("unreferenced tag must be deleted")
	}
}

// TestCrossPackageRecountRebuildsUseCount verifies recount against the real
// tables: use_count is zeroed then rebuilt from content_tag GROUP BY tag_id,
// so referenced tags get their real count, unreferenced tags are zeroed, and
// an orphan reference (tag_id that no longer exists) is ignored without
// creating a phantom tag.
func TestCrossPackageRecountRebuildsUseCount(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	a, err := svc.Create(ctx, "好")
	if err != nil {
		t.Fatalf("Create(好): %v", err)
	}
	b, err := svc.Create(ctx, "hao")
	if err != nil {
		t.Fatalf("Create(hao): %v", err)
	}
	c, err := svc.Create(ctx, "热血")
	if err != nil {
		t.Fatalf("Create(热血): %v", err)
	}

	// Stale use_counts: A and B wrong, C already 0.
	if err := db.Model(&tagRow{}).Where("id = ?", a.ID).Update("use_count", 999).Error; err != nil {
		t.Fatalf("set stale A: %v", err)
	}
	if err := db.Model(&tagRow{}).Where("id = ?", b.ID).Update("use_count", 7).Error; err != nil {
		t.Fatalf("set stale B: %v", err)
	}

	attach(t, db, 1, 1, a.ID, 1)
	attach(t, db, 1, 2, a.ID, 1)
	attach(t, db, 2, 3, a.ID, 1)
	attach(t, db, 1, 4, b.ID, 1)
	attach(t, db, 1, 5, b.ID, 2)
	attach(t, db, 1, 1, 9999, 1) // orphan reference

	if err := svc.Recount(ctx); err != nil {
		t.Fatalf("Recount: %v", err)
	}

	if got := useCountInDB(t, db, a.ID); got != 3 {
		t.Fatalf("A use_count = %d, want 3", got)
	}
	if got := useCountInDB(t, db, b.ID); got != 2 {
		t.Fatalf("B use_count = %d, want 2", got)
	}
	if got := useCountInDB(t, db, c.ID); got != 0 {
		t.Fatalf("C use_count = %d, want 0", got)
	}
	if tagExistsInDB(t, db, 9999) {
		t.Fatalf("orphan reference must not create a tag")
	}
}

// TestCrossPackageStaleUseCountDoesNotBlockDelete ties the two halves together
// cross-package: delete protection keys off actual content_tag rows, never
// use_count, so a stale non-zero use_count with no reference is still
// deletable.
func TestCrossPackageStaleUseCountDoesNotBlockDelete(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	tag, err := svc.Create(ctx, "过期计数")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := db.Model(&tagRow{}).Where("id = ?", tag.ID).Update("use_count", 42).Error; err != nil {
		t.Fatalf("set stale use_count: %v", err)
	}

	if err := svc.Delete(ctx, []int32{tag.ID}); err != nil {
		t.Fatalf("Delete(stale use_count, no reference) = %v, want nil (not ErrTagInUse)", err)
	}
	if tagExistsInDB(t, db, tag.ID) {
		t.Fatalf("tag with stale use_count but no reference must be deleted")
	}
}

// TestCrossPackageStoreParity is the genuinely cross-module check: the same
// D03 operation sequence driven through the production in-memory MemoryStore
// and this package's independent SQL adapter must produce identical slugs,
// error sentinels and recount results. This proves the tags.Service rules are
// store-agnostic and that both Store implementations satisfy the same
// contract — the core claim the read-only module's own single-adapter tests
// could not establish.
func TestCrossPackageStoreParity(t *testing.T) {
	ctx := context.Background()

	mem := tags.NewMemoryStore()
	memSvc := tags.New(mem, slugFunc)
	sqlSvc, db := newFixture(t)

	// Create slug-conflict sequence in both stores.
	m1, err := memSvc.Create(ctx, "café")
	if err != nil {
		t.Fatalf("mem Create(café): %v", err)
	}
	s1, err := sqlSvc.Create(ctx, "café")
	if err != nil {
		t.Fatalf("sql Create(café): %v", err)
	}
	if m1.Slug != s1.Slug || m1.Name != s1.Name {
		t.Fatalf("parity mismatch on first create: mem={%q,%q} sql={%q,%q}", m1.Name, m1.Slug, s1.Name, s1.Slug)
	}

	m2, err := memSvc.Create(ctx, "cafe")
	if err != nil {
		t.Fatalf("mem Create(cafe): %v", err)
	}
	s2, err := sqlSvc.Create(ctx, "cafe")
	if err != nil {
		t.Fatalf("sql Create(cafe): %v", err)
	}
	if m2.Slug != s2.Slug || m2.Slug != "cafe-2" || s2.Slug != "cafe-2" {
		t.Fatalf("parity mismatch on slug-conflict create: mem=%q sql=%q", m2.Slug, s2.Slug)
	}

	// Duplicate name maps to the same sentinel in both.
	_, errM := memSvc.Create(ctx, "café")
	_, errS := sqlSvc.Create(ctx, "café")
	if !errors.Is(errM, tags.ErrNameDuplicate) || !errors.Is(errS, tags.ErrNameDuplicate) {
		t.Fatalf("parity mismatch on duplicate name: mem=%v sql=%v", errM, errS)
	}

	// Reference + in-use delete protection parity.
	mt, err := memSvc.Create(ctx, "好")
	if err != nil {
		t.Fatalf("mem Create(好): %v", err)
	}
	st, err := sqlSvc.Create(ctx, "好")
	if err != nil {
		t.Fatalf("sql Create(好): %v", err)
	}
	mem.AttachN(mt.ID, 3)
	attach(t, db, 1, 1, st.ID, 1)
	attach(t, db, 1, 2, st.ID, 1)
	attach(t, db, 1, 3, st.ID, 1)

	if err := memSvc.Delete(ctx, []int32{mt.ID}); !errors.Is(err, tags.ErrTagInUse) {
		t.Fatalf("mem Delete(referenced) = %v, want ErrTagInUse", err)
	}
	if err := sqlSvc.Delete(ctx, []int32{st.ID}); !errors.Is(err, tags.ErrTagInUse) {
		t.Fatalf("sql Delete(referenced) = %v, want ErrTagInUse", err)
	}

	// Recount parity: both report use_count 3 for the referenced tag.
	if err := memSvc.Recount(ctx); err != nil {
		t.Fatalf("mem Recount: %v", err)
	}
	if err := sqlSvc.Recount(ctx); err != nil {
		t.Fatalf("sql Recount: %v", err)
	}
	if gm, _, _ := mem.FindByID(ctx, mt.ID); gm == nil || gm.UseCount != 3 {
		t.Fatalf("mem use_count after recount = %v, want 3", gm)
	}
	if gs := useCountInDB(t, db, st.ID); gs != 3 {
		t.Fatalf("sql use_count after recount = %d, want 3", gs)
	}
}
