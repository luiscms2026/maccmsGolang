// Package t05 is the wave-6 cross-package verification of the read-only
// integration module server/integration/catalogtree (wave-5 T05), domain 03
// 父级迁移及关联一致性. It deliberately lives in a *different* package from the
// module under test and can only use that module's exported surface:
//
//   - catalogtree.NewGormStore(db) and the exported GormStore methods,
//   - taxonomy.New(store, nil), taxonomy.TypeCreateInput/TypeUpdateInput and
//     the exported error sentinels / taxonomy.Code.
//
// The wave-5 tests inside package catalogtree are white-box (they reach
// unexported fixtures and helpers). This package verifies the opposite half of
// the contract: that a real integrator in another package, holding only the
// exported API and a synthetic SQLite database, can reproduce the v11
// TypeService::update parent migration and the derived-parent consistency
// invariant (vod.type_id_1 == type.pid) without poking any internals.
//
// All data is synthetic and lives in t.TempDir(); no real DB, network or
// credentials are involved.
package t05

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/catalogtree"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Compile-time contract: the exported adapter must still satisfy the service's
// Store interface from an external package. If catalogtree ever drops or
// renames a method, this line fails the build.
var _ taxonomy.Store = (*catalogtree.GormStore)(nil)

// openFixture opens a temp-file SQLite database with the minimal `type` and
// `vod` schema the adapter reads/writes, and wires the real taxonomy service
// over the exported catalogtree.NewGormStore. It is the black-box counterpart
// of the white-box newFixture in package catalogtree.
func openFixture(t *testing.T) (*taxonomy.Service, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cross.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	for _, stmt := range []string{
		`CREATE TABLE type (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			en TEXT NOT NULL,
			mid INTEGER NOT NULL,
			pid INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE vod (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			type_id INTEGER NOT NULL,
			type_id_1 INTEGER NOT NULL DEFAULT 0
		)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	return taxonomy.New(catalogtree.NewGormStore(db), nil), db
}

func mustCreate(t *testing.T, svc *taxonomy.Service, in taxonomy.TypeCreateInput) *taxonomy.Type {
	t.Helper()
	got, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create(%+v): %v", in, err)
	}
	return got
}

// seedVod inserts a synthetic vod row (type_id, type_id_1) and returns its id.
func seedVod(t *testing.T, db *gorm.DB, typeID, typeID1 int32) int32 {
	t.Helper()
	if err := db.Exec(`INSERT INTO vod (type_id, type_id_1) VALUES (?, ?)`, typeID, typeID1).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	var id int32
	if err := db.Raw(`SELECT id FROM vod WHERE type_id = ? AND type_id_1 = ?`, typeID, typeID1).Scan(&id).Error; err != nil {
		t.Fatalf("read vod id: %v", err)
	}
	return id
}

func typePid(t *testing.T, db *gorm.DB, id int32) int32 {
	t.Helper()
	var pid int32
	if err := db.Raw(`SELECT pid FROM type WHERE id = ?`, id).Scan(&pid).Error; err != nil {
		t.Fatalf("read type pid: %v", err)
	}
	return pid
}

func vodTypeID1(t *testing.T, db *gorm.DB, vodID int32) int32 {
	t.Helper()
	var v int32
	if err := db.Raw(`SELECT type_id_1 FROM vod WHERE id = ?`, vodID).Scan(&v).Error; err != nil {
		t.Fatalf("read vod type_id_1: %v", err)
	}
	return v
}

// assertDerivedParentConsistent checks the 关联一致性 invariant across the
// whole `type`/`vod` tables, exactly as an external integrator would assert it
// with a JOIN: every vod row's derived parent must equal its type's pid.
func assertDerivedParentConsistent(t *testing.T, db *gorm.DB) {
	t.Helper()
	type row struct {
		TypeID  int32 `gorm:"column:type_id"`
		TypeID1 int32 `gorm:"column:type_id_1"`
		Pid     int32 `gorm:"column:pid"`
	}
	var rows []row
	if err := db.Raw(`
		SELECT v.type_id, v.type_id_1, t.pid
		FROM vod v JOIN type t ON t.id = v.type_id
	`).Scan(&rows).Error; err != nil {
		t.Fatalf("join invariant query: %v", err)
	}
	for _, r := range rows {
		if r.TypeID1 != r.Pid {
			t.Fatalf("关联不一致: vod(type_id=%d).type_id_1=%d 但 type.pid=%d", r.TypeID, r.TypeID1, r.Pid)
		}
	}
}

// TestCrossPackageParentMoveSyncsVodDerivedParent verifies, from an external
// package using only exported symbols, the core 03 acceptance: moving a mid=1
// leaf type under a new parent updates both type.pid and every vod row's
// derived parent (type_id_1), mirroring v11 TypeService::update.
func TestCrossPackageParentMoveSyncsVodDerivedParent(t *testing.T) {
	svc, db := openFixture(t)
	ctx := context.Background()

	parent := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	child := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1})
	vod := seedVod(t, db, child.ID, 0)

	got, err := svc.Update(ctx, child.ID, taxonomy.TypeUpdateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: parent.ID})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Pid != parent.ID {
		t.Fatalf("type.pid = %d, want %d", got.Pid, parent.ID)
	}
	if v := vodTypeID1(t, db, vod); v != parent.ID {
		t.Fatalf("vod.type_id_1 = %d, want %d", v, parent.ID)
	}
	assertDerivedParentConsistent(t, db)
}

// TestCrossPackageMoveToTopZeroesDerivedParent: moving a vod type back to
// top-level (pid=0) zeroes its vod rows' derived parent (v11 sets
// type_id_1 = 0 = 新 pid), verified through the exported surface.
func TestCrossPackageMoveToTopZeroesDerivedParent(t *testing.T) {
	svc, db := openFixture(t)
	ctx := context.Background()

	parent := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	child := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: parent.ID})
	vod := seedVod(t, db, child.ID, parent.ID)

	got, err := svc.Update(ctx, child.ID, taxonomy.TypeUpdateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: 0})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Pid != 0 {
		t.Fatalf("type.pid = %d, want 0", got.Pid)
	}
	if v := vodTypeID1(t, db, vod); v != 0 {
		t.Fatalf("vod.type_id_1 = %d, want 0", v)
	}
	assertDerivedParentConsistent(t, db)
}

// TestCrossPackageRollsBackTypeWhenVodSyncFails verifies the atomicity of the
// exported adapter from outside: if the vod derived-parent update fails, the
// type.pid update in the same transaction must roll back (v11 wraps both in
// Db::transaction). The fault is injected with a synthetic trigger and removed
// before retry.
func TestCrossPackageRollsBackTypeWhenVodSyncFails(t *testing.T) {
	svc, db := openFixture(t)
	ctx := context.Background()

	parent := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	child := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1})
	vod := seedVod(t, db, child.ID, 0)

	if err := db.Exec(`CREATE TRIGGER fail_vod_parent BEFORE UPDATE OF type_id_1 ON vod BEGIN SELECT RAISE(ABORT, 'injected vod sync failure'); END`).Error; err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	if _, err := svc.Update(ctx, child.ID, taxonomy.TypeUpdateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: parent.ID}); err == nil {
		t.Fatalf("Update succeeded despite injected vod sync failure")
	}
	if pid := typePid(t, db, child.ID); pid != 0 {
		t.Fatalf("type.pid = %d after failed transaction, want rolled back to 0", pid)
	}
	if v := vodTypeID1(t, db, vod); v != 0 {
		t.Fatalf("vod.type_id_1 = %d after failed transaction, want 0", v)
	}
	assertDerivedParentConsistent(t, db)

	if err := db.Exec(`DROP TRIGGER fail_vod_parent`).Error; err != nil {
		t.Fatalf("drop failure trigger: %v", err)
	}
	got, err := svc.Update(ctx, child.ID, taxonomy.TypeUpdateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: parent.ID})
	if err != nil {
		t.Fatalf("Update after trigger drop: %v", err)
	}
	if got.Pid != parent.ID || vodTypeID1(t, db, vod) != parent.ID {
		t.Fatalf("retry did not move type/vod to parent %d", parent.ID)
	}
	assertDerivedParentConsistent(t, db)
}

// TestCrossPackageErrorCodesAreReachable verifies that the exported sentinels
// and taxonomy.Code map correctly when the service is driven through the
// adapter from another package — the integrator's only way to translate rule
// violations to v11 machine codes without duplicating them.
func TestCrossPackageErrorCodesAreReachable(t *testing.T) {
	svc, _ := openFixture(t)
	ctx := context.Background()

	// A parent with children cannot be moved under a new parent
	// (type_parent_invalid), reachable cross-package via errors.Is + Code.
	parent := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: parent.ID})
	other := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})

	_, err := svc.Update(ctx, parent.ID, taxonomy.TypeUpdateInput{Name: "电影", En: "dianying", Mid: 1, Pid: other.ID})
	if !errors.Is(err, taxonomy.ErrParentInvalid) {
		t.Fatalf("Update err = %v, want ErrParentInvalid", err)
	}
	if code := taxonomy.Code(err); code != taxonomy.CodeTypeParentInvalid {
		t.Fatalf("code = %q, want %q", code, taxonomy.CodeTypeParentInvalid)
	}

	// Case-insensitive en uniqueness collision (type_en_duplicate).
	mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "NBA篮球", En: "NBAlanqiu", Mid: 1, EnAsGenerated: true})
	_, err = svc.Create(ctx, taxonomy.TypeCreateInput{Name: "nba", En: "nbalanqiu", Mid: 1})
	if !errors.Is(err, taxonomy.ErrEnDuplicate) {
		t.Fatalf("Create err = %v, want ErrEnDuplicate", err)
	}
	if code := taxonomy.Code(err); code != taxonomy.CodeTypeEnDuplicate {
		t.Fatalf("code = %q, want %q", code, taxonomy.CodeTypeEnDuplicate)
	}
}

// TestCrossPackageExportedAdapterMethods exercises each exported GormStore
// method directly (Find, FindByEn, HasChildren, SyncVodParent, Create, Update)
// so an external caller can trust the adapter contract itself, not just the
// service's end-to-end behavior.
func TestCrossPackageExportedAdapterMethods(t *testing.T) {
	store := catalogtree.NewGormStore(mustRawDB(t))
	ctx := context.Background()

	// Create + FindByEn + Find round-trip.
	created, err := store.Create(ctx, &taxonomy.Type{Name: "电影", En: "DianYing", Mid: 1, Pid: 0})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID == 0 {
		t.Fatalf("Create returned id 0")
	}
	got, err := store.FindByEn(ctx, "dianying")
	if err != nil {
		t.Fatalf("FindByEn: %v", err)
	}
	if got == nil || got.ID != created.ID {
		t.Fatalf("FindByEn('dianying') = %+v, want id %d (case-insensitive)", got, created.ID)
	}
	got, err = store.Find(ctx, created.ID)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if got == nil || got.Name != "电影" {
		t.Fatalf("Find(%d) = %+v", created.ID, got)
	}

	// HasChildren false initially, true after a child is created.
	ok, err := store.HasChildren(ctx, created.ID)
	if err != nil {
		t.Fatalf("HasChildren: %v", err)
	}
	if ok {
		t.Fatalf("HasChildren true before any child")
	}
	child, err := store.Create(ctx, &taxonomy.Type{Name: "动作", En: "dongzuo", Mid: 1, Pid: created.ID})
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}
	ok, err = store.HasChildren(ctx, created.ID)
	if err != nil {
		t.Fatalf("HasChildren after child: %v", err)
	}
	if !ok {
		t.Fatalf("HasChildren false after child created")
	}

	// Update rewrites the row and returns the persisted copy.
	updated, err := store.Update(ctx, &taxonomy.Type{ID: created.ID, Name: "电影改", En: "dianying", Mid: 1, Pid: 0})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated == nil || updated.Name != "电影改" {
		t.Fatalf("Update returned %+v", updated)
	}

	// SyncVodParent is exported and idempotent on an empty table.
	if err := store.SyncVodParent(ctx, child.ID, 0); err != nil {
		t.Fatalf("SyncVodParent: %v", err)
	}
}

// mustRawDB opens a bare fixture DB for direct adapter-method tests.
func mustRawDB(t *testing.T) *gorm.DB {
	t.Helper()
	_, db := openFixture(t)
	return db
}
