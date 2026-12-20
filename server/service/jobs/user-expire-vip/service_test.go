package userexpirevip

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixedNow is the deterministic whole-second instant every boundary is measured
// against (UTC, matching the member/groups adapter's UTC normalization of
// vip_end_at).
var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// fixture wires the command Service to a real GormStore over a temp SQLite
// database whose inline DDL mirrors the v11 `user` / `user_group_map` columns
// the expire-vip selection reads. Synthetic data only; no network, no real
// data.
type fixture struct {
	db  *gorm.DB
	svc *Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "userexpirevip.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE user (
			id INTEGER PRIMARY KEY,
			vip_end_at TEXT
		)`,
		`CREATE TABLE user_group_map (
			user_id INTEGER NOT NULL,
			group_id INTEGER NOT NULL,
			sort INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (user_id, group_id)
		)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	svc := New(db)
	svc.now = func() time.Time { return fixedNow }
	return &fixture{db: db, svc: svc}
}

func (f *fixture) seedUser(t *testing.T, id uint32, vipEndAt string) {
	t.Helper()
	var v any
	if vipEndAt != "" {
		v = vipEndAt
	}
	if err := f.db.Exec(`INSERT INTO user (id, vip_end_at) VALUES (?, ?)`, id, v).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

func (f *fixture) seedMap(t *testing.T, userID uint32, groupID uint16, sort int) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (?, ?, ?)`,
		userID, groupID, sort,
	).Error; err != nil {
		t.Fatalf("seed map %d/%d: %v", userID, groupID, err)
	}
}

func (f *fixture) mapIDs(t *testing.T, userID uint32) []uint16 {
	t.Helper()
	var raw []int64
	if err := f.db.Raw(
		`SELECT group_id FROM user_group_map WHERE user_id = ? ORDER BY sort ASC, group_id ASC`,
		userID,
	).Scan(&raw).Error; err != nil {
		t.Fatalf("read map %d: %v", userID, err)
	}
	ids := make([]uint16, len(raw))
	for i, v := range raw {
		ids[i] = uint16(v)
	}
	return ids
}

func wantGroupIDs(t *testing.T, got, want []uint16) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("mappings = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mappings = %v, want %v", got, want)
		}
	}
}

// TestD08 is the domain-08 acceptance entry for the `user:expire-vip` command
// handler. It drives the real command Service through the real member/groups
// GormStore over synthetic SQLite rows, plus the fail-closed negatives, so an
// empty or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("command_deletes_expired_keeps_free_and_future_idempotent", testCommandDeletesExpiredKeepsFreeAndFutureIdempotent)
	t.Run("command_orphan_mapping_skipped", testCommandOrphanMappingSkipped)
	t.Run("command_nothing_expired_returns_zero", testCommandNothingExpiredReturnsZero)
	t.Run("command_fail_closed_nil_db", testCommandFailClosedNilDB)
	t.Run("command_fail_closed_storage_error", testCommandFailClosedStorageError)
	t.Run("summary_renders_v11_output", testSummaryRendersV11Output)
}

// testCommandDeletesExpiredKeepsFreeAndFutureIdempotent verifies the real
// end-to-end pass over SQL rows: expired paid mappings (NULL / exactly-now /
// past vip_end_at) are deleted, free mappings and unexpired paid mappings are
// kept, the deleted count matches, and a second run deletes nothing.
func testCommandDeletesExpiredKeepsFreeAndFutureIdempotent(t *testing.T) {
	f := newFixture(t)

	f.seedUser(t, 1, "") // free only, untouched
	f.seedMap(t, 1, 2, 0)
	f.seedUser(t, 2, "") // free + two paid, NULL vip -> paid deleted, free kept
	f.seedMap(t, 2, 2, 0)
	f.seedMap(t, 2, 3, 1)
	f.seedMap(t, 2, 4, 2)
	f.seedUser(t, 3, "2026-12-15 12:00:00") // paid exactly at now -> expired
	f.seedMap(t, 3, 5, 0)
	f.seedUser(t, 4, "2026-12-15 11:00:00") // paid before now -> expired
	f.seedMap(t, 4, 6, 0)
	f.seedUser(t, 5, "2026-12-16 00:00:00") // paid future -> kept
	f.seedMap(t, 5, 7, 0)

	res, err := f.svc.Run(context.Background())
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	// user 2 loses paid rows 3,4; user 3 loses 5; user 4 loses 6 = 4 rows.
	if res.Deleted != 4 {
		t.Fatalf("Run deleted %d rows, want 4", res.Deleted)
	}

	wantGroupIDs(t, f.mapIDs(t, 1), []uint16{2})
	wantGroupIDs(t, f.mapIDs(t, 2), []uint16{2})
	if got := f.mapIDs(t, 3); len(got) != 0 {
		t.Fatalf("user 3 mappings = %v, want empty", got)
	}
	if got := f.mapIDs(t, 4); len(got) != 0 {
		t.Fatalf("user 4 mappings = %v, want empty", got)
	}
	wantGroupIDs(t, f.mapIDs(t, 5), []uint16{7})

	// Idempotent: a second pass deletes nothing and is still a legitimate
	// success (0), not an error.
	res, err = f.svc.Run(context.Background())
	if err != nil {
		t.Fatalf("Run (2nd) = %v", err)
	}
	if res.Deleted != 0 {
		t.Fatalf("Run (2nd) deleted %d rows, want 0", res.Deleted)
	}
}

// testCommandOrphanMappingSkipped verifies the orphan guard: a paid mapping
// whose owning user row is absent (an orphan user_group_map row) is skipped,
// not deleted, while an existing user's NULL-vip paid mapping is deleted.
func testCommandOrphanMappingSkipped(t *testing.T) {
	f := newFixture(t)

	// user 9: paid mappings with NO user row (orphan) — must survive.
	f.seedMap(t, 9, 3, 0)
	f.seedMap(t, 9, 4, 1)
	// user 10: paid mapping with an existing user whose vip is NULL -> expired.
	f.seedUser(t, 10, "")
	f.seedMap(t, 10, 5, 0)

	res, err := f.svc.Run(context.Background())
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Run deleted %d rows, want 1", res.Deleted)
	}
	wantGroupIDs(t, f.mapIDs(t, 9), []uint16{3, 4})
	if got := f.mapIDs(t, 10); len(got) != 0 {
		t.Fatalf("user 10 mappings = %v, want empty", got)
	}
}

// testCommandNothingExpiredReturnsZero verifies the no-op success: when no
// mapping is expired the command returns 0 without error (and the output text
// still distinguishes it from a failure).
func testCommandNothingExpiredReturnsZero(t *testing.T) {
	f := newFixture(t)
	f.seedUser(t, 5, "2026-12-16 00:00:00")
	f.seedMap(t, 5, 7, 0)

	res, err := f.svc.Run(context.Background())
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if res.Deleted != 0 {
		t.Fatalf("Run deleted %d rows, want 0", res.Deleted)
	}
	if res.Summary() != "已清理 0 条过期映射" {
		t.Fatalf("Summary() = %q, want %q", res.Summary(), "已清理 0 条过期映射")
	}
}

// testCommandFailClosedNilDB verifies the fail-closed precondition: a handler
// built without a database returns an error, never a false (zero) success and
// never a panic.
func testCommandFailClosedNilDB(t *testing.T) {
	svc := New(nil)
	if _, err := svc.Run(context.Background()); err == nil {
		t.Fatal("Run with nil db = nil error, want non-nil (fail-closed)")
	}
}

// testCommandFailClosedStorageError verifies the SQL-level fault injection: a
// table dropped out from under the store surfaces the real storage error, never
// a zero-delete success.
func testCommandFailClosedStorageError(t *testing.T) {
	f := newFixture(t)
	f.seedMap(t, 9, 3, 0)
	if err := f.db.Exec(`DROP TABLE user`).Error; err != nil {
		t.Fatalf("drop user: %v", err)
	}
	if _, err := f.svc.Run(context.Background()); err == nil {
		t.Fatal("Run after drop = nil error, want non-nil (storage error propagates)")
	}
}

// testSummaryRendersV11Output verifies the command output text matches v11
// UserExpireVip::execute's "已清理 N 条过期映射".
func testSummaryRendersV11Output(t *testing.T) {
	cases := []struct {
		deleted int64
		want    string
	}{
		{0, "已清理 0 条过期映射"},
		{1, "已清理 1 条过期映射"},
		{12345, "已清理 12345 条过期映射"},
	}
	for _, c := range cases {
		if got := (Result{Deleted: c.deleted}).Summary(); got != c.want {
			t.Errorf("Summary(%d) = %q, want %q", c.deleted, got, c.want)
		}
	}
}
