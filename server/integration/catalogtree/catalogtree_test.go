package catalogtree

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newFixture opens a temp-file SQLite database and wires the real taxonomy
// service over GormStore. `_txlock=immediate` acquires the write lock at BEGIN
// and busy_timeout makes concurrent transactions wait, the closest SQLite
// analogue to MySQL row-level locking. All data is synthetic; the file lives in
// t.TempDir() and is removed automatically.
func newFixture(t *testing.T) (*taxonomy.Service, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "catalogtree.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	// The five content tables mapped by a type mid (TypeService::CONTENT_TABLES).
	// Each is modeled with only the columns the delete slice touches: type_id and
	// the derived parent type_id_1.
	for _, table := range []string{"vod", "art", "actor", "website", "manga"} {
		if err := db.Exec(
			`CREATE TABLE ` + table + ` (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				type_id INTEGER NOT NULL,
				type_id_1 INTEGER NOT NULL DEFAULT 0
			)`,
		).Error; err != nil {
			t.Fatalf("create content table %s: %v", table, err)
		}
	}

	return taxonomy.New(NewGormStore(db), nil), db
}

// mustCreate drives a real taxonomy Create through the GORM adapter and fails
// the test on error, returning the persisted row (id populated).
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
		t.Fatalf("seed vod(type_id=%d,type_id_1=%d): %v", typeID, typeID1, err)
	}
	var id int32
	if err := db.Raw(`SELECT id FROM vod WHERE type_id = ? AND type_id_1 = ?`, typeID, typeID1).Scan(&id).Error; err != nil {
		t.Fatalf("read vod id: %v", err)
	}
	return id
}

// seedContent inserts a synthetic content row into one of the five content
// tables (vod/art/actor/website/manga) and returns its id.
func seedContent(t *testing.T, db *gorm.DB, table string, typeID, typeID1 int32) int32 {
	t.Helper()
	if err := db.Exec(`INSERT INTO `+table+` (type_id, type_id_1) VALUES (?, ?)`, typeID, typeID1).Error; err != nil {
		t.Fatalf("seed %s(type_id=%d,type_id_1=%d): %v", table, typeID, typeID1, err)
	}
	var id int32
	if err := db.Raw(`SELECT id FROM `+table+` WHERE type_id = ? AND type_id_1 = ?`, typeID, typeID1).Scan(&id).Error; err != nil {
		t.Fatalf("read %s id: %v", table, err)
	}
	return id
}

// removeContentByType deletes every content row of table whose type_id equals
// typeID, standing in for "moving content away" in the delete acceptance.
func removeContentByType(t *testing.T, db *gorm.DB, table string, typeID int32) {
	t.Helper()
	if err := db.Exec(`DELETE FROM `+table+` WHERE type_id = ?`, typeID).Error; err != nil {
		t.Fatalf("remove %s(type_id=%d): %v", table, typeID, err)
	}
}

// contentTypeID1 reads the derived parent of the first content row of table
// whose type_id equals contentID.
func contentTypeID1(t *testing.T, db *gorm.DB, table string, contentID int32) int32 {
	t.Helper()
	var v int32
	if err := db.Raw(`SELECT type_id_1 FROM `+table+` WHERE id = ?`, contentID).Scan(&v).Error; err != nil {
		t.Fatalf("read %s type_id_1: %v", table, err)
	}
	return v
}

// typeExists reports whether a type row with the given id is still present.
func typeExists(t *testing.T, db *gorm.DB, id int32) bool {
	t.Helper()
	var n int64
	if err := db.Model(&typeRow{}).Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count type id=%d: %v", id, err)
	}
	return n > 0
}

// typePid reads the persisted pid of a type.
func typePid(t *testing.T, db *gorm.DB, id int32) int32 {
	t.Helper()
	var pid int32
	if err := db.Raw(`SELECT pid FROM type WHERE id = ?`, id).Scan(&pid).Error; err != nil {
		t.Fatalf("read type pid: %v", err)
	}
	return pid
}

// vodTypeID1 reads the persisted derived parent of a vod row.
func vodTypeID1(t *testing.T, db *gorm.DB, vodID int32) int32 {
	t.Helper()
	var v int32
	if err := db.Raw(`SELECT type_id_1 FROM vod WHERE id = ?`, vodID).Scan(&v).Error; err != nil {
		t.Fatalf("read vod type_id_1: %v", err)
	}
	return v
}

// assertDerivedParentConsistent checks the cross-table invariant behind
// 关联一致性: every vod row's derived parent (type_id_1) must equal the pid of
// its type_id's row.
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

// TestParentMoveSyncsVodDerivedParent is the core parent-migration acceptance:
// moving a mid=1 leaf type under a new parent must update both type.pid and the
// derived parent of every vod row whose type_id equals the moved type
// (v11 TypeService::update, `vod.type_id_1 = 新的 pid`).
func TestParentMoveSyncsVodDerivedParent(t *testing.T) {
	svc, db := newFixture(t)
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

// TestParentMoveRollsBackTypeWhenVodSyncFails verifies the adapter keeps
// type.pid and vod.type_id_1 consistent atomically: if the vod update fails,
// the type row update in the same transaction must roll back (v11 wraps both
// in Db::transaction). The trigger is synthetic and removed before retrying.
func TestParentMoveRollsBackTypeWhenVodSyncFails(t *testing.T) {
	svc, db := newFixture(t)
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

// TestParentMoveToTopZeroesVodDerivedParent: moving a vod type back to
// top-level (pid=0) zeroes its vod rows' derived parent (v11 sets
// type_id_1 = 0 = 新 pid).
func TestParentMoveToTopZeroesVodDerivedParent(t *testing.T) {
	svc, db := newFixture(t)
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

// TestParentMoveNonVodSkipsVodSync: the derived-parent sync only applies to
// mid=1 (vod); a mid=2 type move must not touch vod rows (v11 guards on
// oldMid===1 && mid===1).
func TestParentMoveNonVodSkipsVodSync(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	parent := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "文章分类", En: "artparent", Mid: 2})
	child := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "子文章分类", En: "artchild", Mid: 2})
	vod := seedVod(t, db, child.ID, 0)

	if _, err := svc.Update(ctx, child.ID, taxonomy.TypeUpdateInput{Name: "子文章分类", En: "artchild", Mid: 2, Pid: parent.ID}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	// 非 vod 分类移动不得改写 vod 派生父级。
	if v := vodTypeID1(t, db, vod); v != 0 {
		t.Fatalf("non-vod move must not sync vod, type_id_1 = %d, want 0", v)
	}
}

// TestParentMovePidUnchangedSkipsVodSync: renaming (same pid) must not fire the
// derived-parent sync.
func TestParentMovePidUnchangedSkipsVodSync(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	child := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1})
	vod := seedVod(t, db, child.ID, 0)

	if _, err := svc.Update(ctx, child.ID, taxonomy.TypeUpdateInput{Name: "动作新", En: "dongzuo", Mid: 1, Pid: 0}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if v := vodTypeID1(t, db, vod); v != 0 {
		t.Fatalf("pid-unchanged rename must not sync vod, type_id_1 = %d, want 0", v)
	}
}

// TestParentMoveMidChangeSkipsVodSync: changing mid (1 -> 2) without children
// must not sync the vod table (v11 only syncs when old and new mid are both 1).
func TestParentMoveMidChangeSkipsVodSync(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	child := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	vod := seedVod(t, db, child.ID, 0)

	if _, err := svc.Update(ctx, child.ID, taxonomy.TypeUpdateInput{Name: "电影", En: "dianying", Mid: 2, Pid: 0}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if v := vodTypeID1(t, db, vod); v != 0 {
		t.Fatalf("mid change must not sync vod, type_id_1 = %d, want 0", v)
	}
}

// TestMoveTypeWithChildrenRejected: a type that already has children cannot be
// moved under a new parent — its children's mid must stay consistent with the
// parent (v11 assertParentValid rule, TypeParentInvalid).
func TestMoveTypeWithChildrenRejected(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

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
	// 拒绝后 pid 保持原值（父级未被移动）。
	if pid := typePid(t, db, parent.ID); pid != 0 {
		t.Fatalf("rejected move must leave pid unchanged, got %d", pid)
	}
}

// TestUpdateParentNotFoundRejected is the update-side parent-migration boundary:
// moving a type under a non-existent parent must fail with ErrParentInvalid
// (v11 assertParentValid — parent find() === null → type_parent_invalid), and
// the GORM adapter's Find must report the missing parent as (nil, nil) so the
// service maps it to ErrParentInvalid — not ErrNotFound. The wave-7 not_found
// regression covers Find(id) for the target row mapping to ErrNotFound; this
// covers the same (nil, nil) contract when the *parent* id is missing, which the
// integration layer had not exercised for the update path.
func TestUpdateParentNotFoundRejected(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	child := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1})

	_, err := svc.Update(ctx, child.ID, taxonomy.TypeUpdateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: 999999})
	if !errors.Is(err, taxonomy.ErrParentInvalid) {
		t.Fatalf("Update err = %v, want ErrParentInvalid", err)
	}
	if code := taxonomy.Code(err); code != taxonomy.CodeTypeParentInvalid {
		t.Fatalf("code = %q, want %q", code, taxonomy.CodeTypeParentInvalid)
	}
	// 拒绝后 pid 保持原值（父级未被迁移）。
	if pid := typePid(t, db, child.ID); pid != 0 {
		t.Fatalf("rejected move under missing parent must leave pid unchanged, got %d", pid)
	}
}

// TestChangeMidWithChildrenRejected: a parent with children cannot change its
// own mid, because the children's mid must stay consistent (v11 P2.11,
// TypeParentInvalid).
func TestChangeMidWithChildrenRejected(t *testing.T) {
	svc, _ := newFixture(t)
	ctx := context.Background()

	parent := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: parent.ID})

	_, err := svc.Update(ctx, parent.ID, taxonomy.TypeUpdateInput{Name: "电影", En: "dianying", Mid: 2, Pid: 0})
	if !errors.Is(err, taxonomy.ErrParentInvalid) {
		t.Fatalf("Update err = %v, want ErrParentInvalid", err)
	}
}

// TestThreeLevelNestingRejected: creating a type under a parent that is itself
// a child is rejected (v11 forbids three-level nesting).
func TestThreeLevelNestingRejected(t *testing.T) {
	svc, _ := newFixture(t)
	ctx := context.Background()

	top := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	child := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: top.ID})

	_, err := svc.Create(ctx, taxonomy.TypeCreateInput{Name: "科幻", En: "kehuan", Mid: 1, Pid: child.ID})
	if !errors.Is(err, taxonomy.ErrParentInvalid) {
		t.Fatalf("Create err = %v, want ErrParentInvalid", err)
	}
}

// TestParentMidMismatchRejected: a child's mid must equal its parent's mid
// (v11 assertParentValid rule 4).
func TestParentMidMismatchRejected(t *testing.T) {
	svc, _ := newFixture(t)
	ctx := context.Background()

	vodParent := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})

	_, err := svc.Create(ctx, taxonomy.TypeCreateInput{Name: "文章分类", En: "artcat", Mid: 2, Pid: vodParent.ID})
	if !errors.Is(err, taxonomy.ErrParentInvalid) {
		t.Fatalf("Create err = %v, want ErrParentInvalid", err)
	}
}

// TestSelfReferenceRejected: moving a type under itself is rejected (v11
// assertParentValid self-reference rule).
func TestSelfReferenceRejected(t *testing.T) {
	svc, _ := newFixture(t)
	ctx := context.Background()

	child := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})

	_, err := svc.Update(ctx, child.ID, taxonomy.TypeUpdateInput{Name: "电影", En: "dianying", Mid: 1, Pid: child.ID})
	if !errors.Is(err, taxonomy.ErrParentInvalid) {
		t.Fatalf("Update err = %v, want ErrParentInvalid", err)
	}
}

// TestParentMovesKeepDerivedParentConsistent chains several parent moves across
// mid=1 types and asserts, after every move, that vod.type_id_1 equals the pid
// of its type_id — the 关联一致性 invariant as a whole-table join check.
// Targets must stay top-level (v11 forbids nesting under a non-top parent) and
// sources must stay leaf, so the chain alternates between two top-level parents.
func TestParentMovesKeepDerivedParentConsistent(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	a := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	b := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})
	c := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1})
	d := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动画", En: "donghua", Mid: 1})

	vodA := seedVod(t, db, a.ID, 0)
	vodB := seedVod(t, db, b.ID, 0)
	vodC := seedVod(t, db, c.ID, 0)
	vodD := seedVod(t, db, d.ID, 0)

	move := func(id int32, pid int32, name, en string) {
		t.Helper()
		if _, err := svc.Update(ctx, id, taxonomy.TypeUpdateInput{Name: name, En: en, Mid: 1, Pid: pid}); err != nil {
			t.Fatalf("Update(%d -> %d): %v", id, pid, err)
		}
	}

	// 一轮父级迁移：A→B、C→B、A→D、C→D，逐步校验跨表不变量。
	move(a.ID, b.ID, "电影", "dianying")
	assertDerivedParentConsistent(t, db)
	if v := vodTypeID1(t, db, vodA); v != b.ID {
		t.Fatalf("after A->B, vodA.type_id_1 = %d, want %d", v, b.ID)
	}

	move(c.ID, b.ID, "动作", "dongzuo")
	assertDerivedParentConsistent(t, db)
	if v := vodTypeID1(t, db, vodC); v != b.ID {
		t.Fatalf("after C->B, vodC.type_id_1 = %d, want %d", v, b.ID)
	}

	move(a.ID, d.ID, "电影", "dianying")
	assertDerivedParentConsistent(t, db)
	if v := vodTypeID1(t, db, vodA); v != d.ID {
		t.Fatalf("after A->D, vodA.type_id_1 = %d, want %d", v, d.ID)
	}

	move(c.ID, d.ID, "动作", "dongzuo")
	assertDerivedParentConsistent(t, db)
	if v := vodTypeID1(t, db, vodC); v != d.ID {
		t.Fatalf("after C->D, vodC.type_id_1 = %d, want %d", v, d.ID)
	}
	// B、D 自始至终是顶级分类，其派生父级保持 0。
	if v := vodTypeID1(t, db, vodB); v != 0 {
		t.Fatalf("vodB.type_id_1 = %d, want 0", v)
	}
	if v := vodTypeID1(t, db, vodD); v != 0 {
		t.Fatalf("vodD.type_id_1 = %d, want 0", v)
	}
}

// TestUpdateMissingTypeReturnsNotFound verifies the integration wiring of the
// v11 update not_found branch (TypeService.php:383 — Type::where('id',$id)
// ->find() === null throws ErrorCode::NotFound): GormStore.Find must report a
// missing row as (nil, nil) so the real service maps it to ErrNotFound through
// the GORM adapter, not only through the in-memory store.
func TestUpdateMissingTypeReturnsNotFound(t *testing.T) {
	svc, _ := newFixture(t)
	ctx := context.Background()

	_, err := svc.Update(ctx, 999999, taxonomy.TypeUpdateInput{Name: "不存在", En: "bucunzai", Mid: 1, Pid: 0})
	if !errors.Is(err, taxonomy.ErrNotFound) {
		t.Fatalf("Update err = %v, want ErrNotFound", err)
	}
	if code := taxonomy.Code(err); code != taxonomy.CodeNotFound {
		t.Fatalf("code = %q, want %q", code, taxonomy.CodeNotFound)
	}
}

// TestGormStoreFindByEnCaseInsensitive verifies the adapter's en lookup mirrors
// the case-insensitive `type.en` collation the service relies on for the global
// uniqueness pre-check (a generated value preserving v10 casing still collides
// with a lower-cased row).
func TestGormStoreFindByEnCaseInsensitive(t *testing.T) {
	svc, _ := newFixture(t)
	ctx := context.Background()

	mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "NBA篮球", En: "NBAlanqiu", Mid: 1, EnAsGenerated: true})

	_, err := svc.Create(ctx, taxonomy.TypeCreateInput{Name: "nba", En: "nbalanqiu", Mid: 1})
	if !errors.Is(err, taxonomy.ErrEnDuplicate) {
		t.Fatalf("Create err = %v, want ErrEnDuplicate (case-insensitive collision)", err)
	}
}

// TestD03 is the delete-slice integration acceptance over the real GORM
// adapter (the same G02 scenario as the taxonomy memory store, but running
// through SQLite-backed GormStore.Delete: one transaction + SELECT ... FOR
// UPDATE row locks). It is the domain entry so `-run '^TestD03$'` reports real
// run/pass events instead of an empty match.
func TestD03(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("delete_type_has_content_then_move_and_promote_orphan", testGormDeleteG02)
		t.Run("cross_table_delete_failure_rolls_back_group", testGormDeleteRollback)
		t.Run("concurrent_delete_only_one_succeeds", testGormDeleteConcurrent)
	})
}

// testGormDeleteG02 mirrors spec G2 (reference/domains/03-catalog.md): build
// category A with an art content → delete rejected type_has_content; move the
// content away and delete again → success, the surviving child promoted to
// top-level (pid=0) and its content's derived parent (type_id_1) reset to 0.
func testGormDeleteG02(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	a := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "文章分类A", En: "arta", Mid: 2})
	b := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "子分类B", En: "artb", Mid: 2, Pid: a.ID})

	// A 挂一条 art 内容 → 删除被拒 type_has_content。
	seedContent(t, db, "art", a.ID, 0)
	err := svc.Delete(ctx, []int32{a.ID})
	if !errors.Is(err, taxonomy.ErrTypeHasContent) {
		t.Fatalf("Delete(A with content) err = %v, want ErrTypeHasContent", err)
	}
	if code := taxonomy.Code(err); code != taxonomy.CodeTypeHasContent {
		t.Fatalf("code = %q, want %q", code, taxonomy.CodeTypeHasContent)
	}
	if !typeExists(t, db, a.ID) {
		t.Fatalf("rejected delete must leave A in place")
	}
	if pid := typePid(t, db, b.ID); pid != a.ID {
		t.Fatalf("rejected delete must leave B under A, pid = %d want %d", pid, a.ID)
	}

	// 移内容；B 带一条脏数据内容（type_id_1 指向别处），A 可删。
	removeContentByType(t, db, "art", a.ID)
	bContent := seedContent(t, db, "art", b.ID, 65000)

	if err := svc.Delete(ctx, []int32{a.ID}); err != nil {
		t.Fatalf("Delete(A after moving content) err = %v, want nil", err)
	}
	if typeExists(t, db, a.ID) {
		t.Fatalf("A must be gone after successful delete")
	}
	if !typeExists(t, db, b.ID) {
		t.Fatalf("surviving child B must still exist")
	}
	if pid := typePid(t, db, b.ID); pid != 0 {
		t.Fatalf("orphan B pid = %d, want 0", pid)
	}
	if v := contentTypeID1(t, db, "art", bContent); v != 0 {
		t.Fatalf("orphan B content type_id_1 = %d, want 0", v)
	}
}

// testGormDeleteRollback injects a failure on the final `type` row DELETE — the
// last write of the slice, *after* the orphan's content derived-parent reset
// (UPDATE vod.type_id_1) and the orphan promotion (UPDATE type.pid) have already
// succeeded inside the transaction. Without the enclosing transaction those two
// earlier writes would be committed, leaving B's content type_id_1 reset and B
// promoted while A still exists; with the transaction the whole batch must roll
// back, so A survives, B keeps its pid and its content keeps the old type_id_1.
// After removing the injected trigger the same delete succeeds.
func testGormDeleteRollback(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	a := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	b := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "action", Mid: 1, Pid: a.ID})
	bContent := seedContent(t, db, "vod", b.ID, 65000)

	if err := db.Exec(`CREATE TRIGGER fail_type_delete BEFORE DELETE ON type BEGIN SELECT RAISE(ABORT, 'injected type delete failure'); END`).Error; err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	if err := svc.Delete(ctx, []int32{a.ID}); err == nil {
		t.Fatalf("Delete succeeded despite injected cross-table failure")
	}
	// 整组回滚：A 仍在、B 仍挂在 A 下、B 的内容 type_id_1 保持旧值（说明此前
	// 已成功的孤儿内容重置与 pid 提级两笔写入也一并回滚）。
	if !typeExists(t, db, a.ID) {
		t.Fatalf("failed delete must leave A in place")
	}
	if pid := typePid(t, db, b.ID); pid != a.ID {
		t.Fatalf("failed delete must leave B under A, pid = %d want %d", pid, a.ID)
	}
	if v := contentTypeID1(t, db, "vod", bContent); v != 65000 {
		t.Fatalf("failed delete must leave B content type_id_1 = %d, want 65000", v)
	}

	if err := db.Exec(`DROP TRIGGER fail_type_delete`).Error; err != nil {
		t.Fatalf("drop failure trigger: %v", err)
	}
	if err := svc.Delete(ctx, []int32{a.ID}); err != nil {
		t.Fatalf("Delete after trigger drop: %v", err)
	}
	if typeExists(t, db, a.ID) {
		t.Fatalf("A must be gone after retry")
	}
	if pid := typePid(t, db, b.ID); pid != 0 {
		t.Fatalf("orphan B pid = %d, want 0", pid)
	}
	if v := contentTypeID1(t, db, "vod", bContent); v != 0 {
		t.Fatalf("orphan B content type_id_1 = %d, want 0", v)
	}
}

// testGormDeleteConcurrent drives several concurrent deletes of the same type
// through the row lock: exactly one wins, the rest report not_found (the row is
// gone by the time their transaction acquires the lock), and no orphan rows are
// left behind.
func testGormDeleteConcurrent(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	a := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})

	const n = 2
	var wg sync.WaitGroup
	errs := make([]error, n)
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			errs[i] = svc.Delete(ctx, []int32{a.ID})
		}(i)
	}
	wg.Wait()

	var ok, notFound int
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, taxonomy.ErrNotFound):
			notFound++
		default:
			t.Fatalf("并发删除返回意外错误: %v", err)
		}
	}
	if ok != 1 || notFound != n-1 {
		t.Fatalf("并发删除期望 1 成功 + %d not_found，实际成功 %d、not_found %d（errs=%v）", n-1, ok, notFound, errs)
	}
	if typeExists(t, db, a.ID) {
		t.Fatalf("A must be gone after concurrent delete")
	}
	var orphan int64
	if err := db.Model(&typeRow{}).Where("pid = ?", a.ID).Count(&orphan).Error; err != nil {
		t.Fatalf("count orphans: %v", err)
	}
	if orphan != 0 {
		t.Fatalf("并发删除后仍有 %d 行 pid 指向已删分类，存在孤儿", orphan)
	}
}

// TestGormDeleteMissingTypeReturnsNotFound mirrors the v11 not_found branch over
// the GORM adapter: a non-existent id reports ErrNotFound and writes nothing.
func TestGormDeleteMissingTypeReturnsNotFound(t *testing.T) {
	svc, _ := newFixture(t)
	err := svc.Delete(context.Background(), []int32{999999})
	if !errors.Is(err, taxonomy.ErrNotFound) {
		t.Fatalf("Delete err = %v, want ErrNotFound", err)
	}
	if code := taxonomy.Code(err); code != taxonomy.CodeNotFound {
		t.Fatalf("code = %q, want %q", code, taxonomy.CodeNotFound)
	}
}

// TestGormDeleteParentAndChildSameBatchRemovesBoth: deleting a parent and its
// child in one call removes both (the child is not promoted because it is itself
// in the delete set), matching v11's count-mismatch not_found guard on
// de-duplicated ids.
func TestGormDeleteParentAndChildSameBatchRemovesBoth(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	a := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	b := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "action", Mid: 1, Pid: a.ID})

	if err := svc.Delete(ctx, []int32{a.ID, b.ID}); err != nil {
		t.Fatalf("Delete(parent+child): %v", err)
	}
	if typeExists(t, db, a.ID) {
		t.Fatalf("A must be gone")
	}
	if typeExists(t, db, b.ID) {
		t.Fatalf("B must be gone")
	}
}

// TestGormDeleteRejectsChildContentBlockingParent mirrors the v11 E1 case: a
// child's content whose type_id_1 equals the parent blocks the parent's deletion
// (the child content's derived parent references the parent).
func TestGormDeleteRejectsChildContentBlockingParent(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	a := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	b := mustCreate(t, svc, taxonomy.TypeCreateInput{Name: "动作", En: "action", Mid: 1, Pid: a.ID})
	seedContent(t, db, "vod", b.ID, a.ID)

	err := svc.Delete(ctx, []int32{a.ID})
	if !errors.Is(err, taxonomy.ErrTypeHasContent) {
		t.Fatalf("Delete(parent with content-bearing child) err = %v, want ErrTypeHasContent", err)
	}
	if !typeExists(t, db, a.ID) {
		t.Fatalf("parent must survive rejected delete")
	}
	if !typeExists(t, db, b.ID) {
		t.Fatalf("child must survive rejected delete")
	}
}
