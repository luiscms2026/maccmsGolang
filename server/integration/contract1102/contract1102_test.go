// Package contract1102 is the Q1102 cross-package contract regression for the
// D03 catalog domain: 分类转移 (category content transfer) and 内容可见性
// (content visibility). It composes the REAL service slices — taxonomy
// (T25, move/delete) and content (T27, six-entity recycle bin) — over a shared
// isolated SQLite database, exactly as an integrator would wire them to the
// `type` and content tables. The taxonomy side runs through the REAL GORM
// adapter (integration/catalogtree.GormStore), so this is a genuine
// cross-package persistence regression, not a re-model of the service rules.
//
// Scope audit (why these tests and not others):
//
//   - The core cross-package invariant is 「回收内容仍阻断分类删除」: recycling a
//     content row (content.Service, T27) only soft-deletes it for the front end
//     (recycled_at set → content.Visible == false); it does NOT physically
//     remove the row, so taxonomy.Service.Delete (T25) must still report
//     type_has_content. No existing test composes these two packages: taxonomy's
//     own tests model content without a recycled_at column, content's own tests
//     never touch taxonomy, and integration/catalogtree's G02 "moves content
//     away" with raw SQL instead of driving the real recycle → purge lifecycle.
//     This package is the first to run recycle → restore → purge through the
//     real content.Service against the same art table that
//     catalogtree.GormStore.Delete counts.
//   - The delete guard runs through the REAL GORM adapter
//     (integration/catalogtree.GormStore.Delete), so a regression in its
//     type_has_content count (e.g. someone adding `AND recycled_at IS NULL` to
//     "let recycled content be deleted") fails here.
//   - 分类转移 wiring gap (未接线项): taxonomy.Service.MoveContent over the real
//     catalogtree.GormStore reports ErrMoveUnsupported because the adapter
//     implements taxonomy.Deleter but not taxonomy.Mover. The
//     transaction/row-lock move slice is still pending (待联调). It is
//     intentionally NOT fabricated here; the tripwire test fails once the
//     integrator wires the Mover, forcing this package to be updated with the
//     real move assertion (including 「move preserves recycled_at」, which today
//     has no persistence adapter to run against).
//   - NOT re-modelled here (already owned elsewhere): taxonomy MoveContent/
//     Delete rules (service/catalog/taxonomy/*_test.go), the GORM delete
//     transaction / orphan promotion / concurrency (integration/catalogtree/
//     catalogtree_test.go), the typevisibility web-page 404 / language fallback
//     (service/catalog/typevisibility/typevisibility_test.go), and the content
//     recycle/restore idempotency (service/catalog/content/recyclebin_test.go).
//
// Everything runs with synthetic data only: no network, no real credentials.
package contract1102

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/catalogtree"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the synthetic schema. The `type` table mirrors the columns
// catalogtree.GormStore touches (id/name/en/mid/pid); the `art` table adds the
// two columns the content recycle slice touches (status, recycled_at) on top of
// the type_id/type_id_1 columns the taxonomy delete guard reads. All data is
// synthetic.
var schemaDDL = []string{
	`CREATE TABLE type (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		en TEXT NOT NULL,
		mid INTEGER NOT NULL,
		pid INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE art (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		type_id INTEGER NOT NULL,
		type_id_1 INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 1,
		recycled_at DATETIME
	)`,
}

// sqliteContentStore adapts content.Store to the same SQLite content tables the
// catalogtree.GormStore reads, so the two services share one content table — the
// same arrangement production has (one DB, two adapters). It is a test-side
// persistence double for the still-unwired content GORM adapter (待联调): it
// performs only the SQL for Recycle/Restore/PurgeRecycled and re-models NO rule.
// content.Service owns the idempotency, all-or-nothing and visibility
// semantics. The adapter is table-generic (the `table` parameter from
// content.Entity.Name), mirroring integration/cataloglinks' websiteStore SQL
// for the content.Store interface shape.
type sqliteContentStore struct{ db *gorm.DB }

// Recycle implements content.Store: set recycled_at on the non-recycled rows
// among ids and report how many rows actually changed (v11 whereNull guard).
func (s *sqliteContentStore) Recycle(ctx context.Context, table string, ids []int32, at time.Time) (int64, error) {
	res := s.db.WithContext(ctx).Table(table).
		Where("id IN ? AND recycled_at IS NULL", ids).
		Update("recycled_at", at)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// Restore implements content.Store: clear recycled_at on the recycled rows
// among ids and report how many rows actually changed.
func (s *sqliteContentStore) Restore(ctx context.Context, table string, ids []int32) (int64, error) {
	res := s.db.WithContext(ctx).Table(table).
		Where("id IN ? AND recycled_at IS NOT NULL", ids).
		Updates(map[string]any{"recycled_at": nil})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// PurgeRecycled implements content.Store. The all-or-nothing check runs before
// any deletion inside one transaction: if any id refers to an existing
// non-recycled row the whole batch is rejected (hasLive=true) and nothing is
// deleted; otherwise the recycled rows are physically deleted and their ids
// returned in ascending order. Ids that do not exist are ignored.
func (s *sqliteContentStore) PurgeRecycled(ctx context.Context, table string, ids []int32) ([]content.Purged, bool, error) {
	var deleted []content.Purged
	hasLive := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var live int64
		if err := tx.Table(table).
			Where("id IN ? AND recycled_at IS NULL", ids).
			Count(&live).Error; err != nil {
			return err
		}
		if live > 0 {
			hasLive = true
			return nil
		}
		type row struct {
			ID     int32
			TypeID int32 `gorm:"column:type_id"`
		}
		var rows []row
		if err := tx.Table(table).Select("id", "type_id").
			Where("id IN ? AND recycled_at IS NOT NULL", ids).
			Order("id ASC").
			Scan(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			deleted = append(deleted, content.Purged{ID: r.ID, TypeID: r.TypeID})
		}
		return tx.Table(table).
			Where("id IN ? AND recycled_at IS NOT NULL", ids).
			Delete(nil).Error
	})
	if err != nil {
		return nil, false, err
	}
	return deleted, hasLive, nil
}

// fixture wires the real taxonomy service over the real catalogtree.GormStore
// and the real content service over the shared SQLite content table.
type fixture struct {
	db       *gorm.DB
	taxonomy *taxonomy.Service
	content  *content.Service
}

// newFixture opens a temp-file SQLite database and returns the composed
// services. `_txlock=immediate` + busy_timeout gives SQLite the closest
// analogue to MySQL row-level locking (same as catalogtree's fixture).
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "contract1102.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return &fixture{
		db:       db,
		taxonomy: taxonomy.New(catalogtree.NewGormStore(db), nil),
		content:  content.New(&sqliteContentStore{db: db}),
	}
}

// mustCreateType drives a real taxonomy Create through the GORM adapter.
func mustCreateType(t *testing.T, f *fixture, in taxonomy.TypeCreateInput) *taxonomy.Type {
	t.Helper()
	got, err := f.taxonomy.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create(%+v): %v", in, err)
	}
	return got
}

// seedArt inserts a synthetic, visible art content row under typeID.
func seedArt(t *testing.T, f *fixture, typeID int32) int32 {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO art (type_id, type_id_1, status, recycled_at) VALUES (?, 0, 1, NULL)`,
		typeID,
	).Error; err != nil {
		t.Fatalf("seed art(type_id=%d): %v", typeID, err)
	}
	var id int32
	if err := f.db.Raw(`SELECT id FROM art WHERE type_id = ?`, typeID).Scan(&id).Error; err != nil {
		t.Fatalf("read art id: %v", err)
	}
	return id
}

// artState reads the visibility-relevant columns of an art row.
func artState(t *testing.T, f *fixture, id int32) (status int8, recycledAt *time.Time) {
	t.Helper()
	var row struct {
		Status     int8       `gorm:"column:status"`
		RecycledAt *time.Time `gorm:"column:recycled_at"`
	}
	if err := f.db.Table("art").Select("status, recycled_at").Where("id = ?", id).Scan(&row).Error; err != nil {
		t.Fatalf("read art %d: %v", id, err)
	}
	return row.Status, row.RecycledAt
}

// artExists reports whether an art row with the given id is still present.
func artExists(t *testing.T, f *fixture, id int32) bool {
	t.Helper()
	var n int64
	if err := f.db.Table("art").Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count art %d: %v", id, err)
	}
	return n > 0
}

// typeExists reports whether a type row with the given id is still present.
func typeExists(t *testing.T, f *fixture, id int32) bool {
	t.Helper()
	var n int64
	if err := f.db.Table("type").Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count type %d: %v", id, err)
	}
	return n > 0
}

// TestD03 is the D03 domain entry for this contract (the same convention as
// integration/catalogtree), so `go test ./... -run '^TestD03$'` runs real
// cases.
func TestD03(t *testing.T) {
	t.Run("content_visibility", func(t *testing.T) {
		t.Run("recycle_hides_but_still_blocks_type_delete", testRecycleHidesButStillBlocksDelete)
		t.Run("restore_reveals_but_still_blocks_type_delete", testRestoreRevealsButStillBlocksDelete)
		t.Run("purge_recycled_releases_type_delete_guard", testPurgeRecycledReleasesGuard)
		t.Run("purge_live_content_rejected_no_side_effect", testPurgeLiveContentRejected)
	})
	t.Run("move_content", func(t *testing.T) {
		t.Run("gorm_store_lacks_mover_pending_wiring", testMoveContentMoverAbsent)
	})
}

// testRecycleHidesButStillBlocksDelete is the core cross-package invariant:
// recycling content (T27) makes it front-end invisible (content.Visible=false)
// but does NOT physically remove the row, so the type delete guard (T25,
// type_has_content via the real GORM adapter) still fires.
func testRecycleHidesButStillBlocksDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	a := mustCreateType(t, f, taxonomy.TypeCreateInput{Name: "文章分类", En: "arta", Mid: content.MidArt})
	artID := seedArt(t, f, a.ID)

	changed, err := f.content.Recycle(ctx, content.Art, []int32{artID})
	if err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	if changed != 1 {
		t.Fatalf("Recycle changed = %d, want 1", changed)
	}

	status, recycledAt := artState(t, f, artID)
	if recycledAt == nil {
		t.Fatal("recycled_at must be set after Recycle")
	}
	if content.Visible(status, recycledAt) {
		t.Fatal("recycled content must be front-end invisible (content.Visible=false)")
	}

	// 回收只软删，未物理移除 → 分类删除守卫仍然命中。
	err = f.taxonomy.Delete(ctx, []int32{a.ID})
	if !errors.Is(err, taxonomy.ErrTypeHasContent) {
		t.Fatalf("Delete(recycled content still present) err = %v, want ErrTypeHasContent", err)
	}
	if taxonomy.Code(err) != taxonomy.CodeTypeHasContent {
		t.Fatalf("code = %q, want %q", taxonomy.Code(err), taxonomy.CodeTypeHasContent)
	}
	if !typeExists(t, f, a.ID) {
		t.Fatal("rejected delete must leave the type in place")
	}
}

// testRestoreRevealsButStillBlocksDelete verifies the reverse transition:
// restoring the row makes it visible again, but the row is still present, so
// the delete guard still fires.
func testRestoreRevealsButStillBlocksDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	a := mustCreateType(t, f, taxonomy.TypeCreateInput{Name: "文章分类", En: "arta", Mid: content.MidArt})
	artID := seedArt(t, f, a.ID)

	if _, err := f.content.Recycle(ctx, content.Art, []int32{artID}); err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	changed, err := f.content.Restore(ctx, content.Art, []int32{artID})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if changed != 1 {
		t.Fatalf("Restore changed = %d, want 1", changed)
	}

	status, recycledAt := artState(t, f, artID)
	if recycledAt != nil {
		t.Fatal("recycled_at must be cleared after Restore")
	}
	if !content.Visible(status, recycledAt) {
		t.Fatal("restored content must be front-end visible again (content.Visible=true)")
	}

	// 恢复后行仍在 → 删除守卫依旧命中。
	if err := f.taxonomy.Delete(ctx, []int32{a.ID}); !errors.Is(err, taxonomy.ErrTypeHasContent) {
		t.Fatalf("Delete(restored content still present) err = %v, want ErrTypeHasContent", err)
	}
}

// testPurgeRecycledReleasesGuard is the positive contrast: only a physical
// purge (content.Service.Delete on a recycled row) removes the row and releases
// the taxonomy delete guard.
func testPurgeRecycledReleasesGuard(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	a := mustCreateType(t, f, taxonomy.TypeCreateInput{Name: "文章分类", En: "arta", Mid: content.MidArt})
	artID := seedArt(t, f, a.ID)

	if _, err := f.content.Recycle(ctx, content.Art, []int32{artID}); err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	deleted, err := f.content.Delete(ctx, content.Art, []int32{artID})
	if err != nil {
		t.Fatalf("Delete(recycled): %v", err)
	}
	if deleted != 1 {
		t.Fatalf("Delete(recycled) deleted = %d, want 1", deleted)
	}
	if artExists(t, f, artID) {
		t.Fatal("purged art row must be physically gone")
	}

	// 行已物理删除 → 分类可删。
	if err := f.taxonomy.Delete(ctx, []int32{a.ID}); err != nil {
		t.Fatalf("Delete(empty category) err = %v, want nil", err)
	}
	if typeExists(t, f, a.ID) {
		t.Fatal("type must be gone after successful delete")
	}
}

// testPurgeLiveContentRejected is the failure counter-example for the purge
// gate: physically deleting a live (non-recycled) row is rejected with the
// entity's not_in_recycle code, nothing is deleted, and the type stays guarded.
func testPurgeLiveContentRejected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	a := mustCreateType(t, f, taxonomy.TypeCreateInput{Name: "文章分类", En: "arta", Mid: content.MidArt})
	artID := seedArt(t, f, a.ID)

	_, err := f.content.Delete(ctx, content.Art, []int32{artID})
	if code := content.NotInRecycleCode(err); code != content.CodeArtNotInRecycle {
		t.Fatalf("Delete(live) NotInRecycleCode = %q, want %q (err=%v)", code, content.CodeArtNotInRecycle, err)
	}
	if !artExists(t, f, artID) {
		t.Fatal("rejected purge must leave the live row in place")
	}

	// 反例无副作用：分类仍然因内容存在而被删除守卫拦截。
	if err := f.taxonomy.Delete(ctx, []int32{a.ID}); !errors.Is(err, taxonomy.ErrTypeHasContent) {
		t.Fatalf("Delete(live content still present) err = %v, want ErrTypeHasContent", err)
	}
	if !typeExists(t, f, a.ID) {
		t.Fatal("type must survive the rejected purge")
	}
}

// testMoveContentMoverAbsent pins the 分类转移 wiring gap (未接线项):
// catalogtree.GormStore implements taxonomy.Deleter (so Delete runs the real
// transaction/row-lock slice) but not taxonomy.Mover, so Service.MoveContent
// reports ErrMoveUnsupported instead of fabricating behavior. This tripwire
// fails loudly once the integrator wires the Mover, forcing this package to add
// the real move assertion (including 「move preserves recycled_at」).
func testMoveContentMoverAbsent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	src := mustCreateType(t, f, taxonomy.TypeCreateInput{Name: "文章分类A", En: "arta", Mid: content.MidArt})
	tgt := mustCreateType(t, f, taxonomy.TypeCreateInput{Name: "文章分类B", En: "artb", Mid: content.MidArt})

	// 正向对照：同一适配器确实实现了 Deleter（Delete 走真实事务路径），证明
	// 缺的只是 Mover，不是整个写能力。
	if _, ok := interface{}(catalogtree.NewGormStore(f.db)).(taxonomy.Deleter); !ok {
		t.Fatal("catalogtree.GormStore must implement taxonomy.Deleter")
	}
	if _, ok := interface{}(catalogtree.NewGormStore(f.db)).(taxonomy.Mover); ok {
		t.Fatal("catalogtree.GormStore unexpectedly implements taxonomy.Mover — the integrator has wired the move slice; update this tripwire and add the real move assertion")
	}

	_, err := f.taxonomy.MoveContent(ctx, []int32{src.ID}, tgt.ID)
	if !errors.Is(err, taxonomy.ErrMoveUnsupported) {
		t.Fatalf("MoveContent over GormStore err = %v, want ErrMoveUnsupported (move slice 待联调)", err)
	}
}
