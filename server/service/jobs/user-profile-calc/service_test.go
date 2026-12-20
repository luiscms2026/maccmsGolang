package userprofilecalc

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
// against (UTC). With the default 30-day window, windowStart is
// 2026-11-15 12:00:00.
var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// schemaDDL is the minimal synthetic schema for the command regression tests,
// mirroring the v11 column shapes the processor reads/writes. prefer_types /
// prefer_tags / avg_completion_rate / pay_amount_window are carried as TEXT so
// the exact JSON / decimal strings round-trip without SQLite numeric coercion
// (the same convention trade/order uses for decimal price). Synthetic data
// only; no network, no real data.
var schemaDDL = []string{
	`CREATE TABLE config (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		scope TEXT NOT NULL,
		name TEXT NOT NULL,
		value TEXT NULL,
		remark TEXT NOT NULL DEFAULT '',
		updated_at TEXT NULL
	)`,
	`CREATE UNIQUE INDEX uk_scope_name ON config (scope, name)`,
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY
	)`,
	`CREATE TABLE user_record (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		mid INTEGER NOT NULL DEFAULT 0,
		type INTEGER NOT NULL DEFAULT 1,
		rid INTEGER NOT NULL DEFAULT 0,
		sid INTEGER NOT NULL DEFAULT 0,
		nid INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		position INTEGER NOT NULL DEFAULT 0,
		duration INTEGER NOT NULL DEFAULT 0,
		touch INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NULL
	)`,
	`CREATE UNIQUE INDEX uk_user_obj ON user_record (user_id, mid, type, rid, sid, nid)`,
	`CREATE TABLE user_profile (
		user_id INTEGER PRIMARY KEY,
		prefer_types TEXT NULL,
		prefer_tags TEXT NULL,
		avg_completion_rate TEXT NOT NULL DEFAULT '0.0000',
		watch_cnt_window INTEGER NOT NULL DEFAULT 0,
		pay_amount_window TEXT NOT NULL DEFAULT '0.00',
		activity_level INTEGER NOT NULL DEFAULT 0,
		last_active_at TEXT NULL,
		calc_date TEXT NULL,
		created_at TEXT NULL,
		updated_at TEXT NULL
	)`,
	`CREATE TABLE payment_order (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		price TEXT NOT NULL DEFAULT '0.00',
		created_at TEXT NULL
	)`,
	`CREATE TABLE vod (
		id INTEGER PRIMARY KEY,
		type_id INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE art (
		id INTEGER PRIMARY KEY,
		type_id INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE content_tag (
		mid INTEGER NOT NULL,
		rid INTEGER NOT NULL,
		tag_id INTEGER NOT NULL,
		sort INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (mid, rid, tag_id)
	)`,
	`CREATE TABLE tag (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT ''
	)`,
}

// fixture wires the command Service to a real GORM store over a temp SQLite
// database.
type fixture struct {
	db  *gorm.DB
	svc *Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "userprofilecalc.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, stmt := range schemaDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	svc := New(db)
	svc.now = func() time.Time { return fixedNow }
	return &fixture{db: db, svc: svc}
}

func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if err := f.db.Exec(query, args...).Error; err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func (f *fixture) seedUser(t *testing.T, id uint32) {
	t.Helper()
	f.exec(t, `INSERT INTO user (id) VALUES (?)`, id)
}

func (f *fixture) seedRecord(t *testing.T, userID uint32, mid, typ int, rid, nid, position, duration int, createdAt string) {
	t.Helper()
	f.exec(t,
		`INSERT INTO user_record (user_id, mid, type, rid, sid, nid, position, duration, created_at) VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?)`,
		userID, mid, typ, rid, nid, position, duration, createdAt)
}

func (f *fixture) seedVod(t *testing.T, id, typeID uint32) {
	t.Helper()
	f.exec(t, `INSERT INTO vod (id, type_id) VALUES (?, ?)`, id, typeID)
}

func (f *fixture) seedArt(t *testing.T, id, typeID uint32) {
	t.Helper()
	f.exec(t, `INSERT INTO art (id, type_id) VALUES (?, ?)`, id, typeID)
}

func (f *fixture) seedTag(t *testing.T, id uint32, name string) {
	t.Helper()
	f.exec(t, `INSERT INTO tag (id, name) VALUES (?, ?)`, id, name)
}

func (f *fixture) seedContentTag(t *testing.T, rid, tagID uint32, sort int) {
	t.Helper()
	f.exec(t, `INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (1, ?, ?, ?)`, rid, tagID, sort)
}

func (f *fixture) seedOrder(t *testing.T, userID uint32, status int, price, createdAt string) {
	t.Helper()
	f.exec(t, `INSERT INTO payment_order (user_id, status, price, created_at) VALUES (?, ?, ?, ?)`, userID, status, price, createdAt)
}

func (f *fixture) setConfig(t *testing.T, scope, name, value string) {
	t.Helper()
	f.exec(t, `INSERT INTO config (scope, name, value) VALUES (?, ?, ?)`, scope, name, value)
}

// profileRow is the read-back shape for user_profile assertions.
type profileRow struct {
	UserID        uint32  `gorm:"column:user_id"`
	PreferTypes   *string `gorm:"column:prefer_types"`
	PreferTags    *string `gorm:"column:prefer_tags"`
	AvgCompletion string  `gorm:"column:avg_completion_rate"`
	WatchCnt      int     `gorm:"column:watch_cnt_window"`
	PayAmount     string  `gorm:"column:pay_amount_window"`
	Activity      int     `gorm:"column:activity_level"`
	LastActive    *string `gorm:"column:last_active_at"`
	CalcDate      *string `gorm:"column:calc_date"`
	CreatedAt     *string `gorm:"column:created_at"`
	UpdatedAt     *string `gorm:"column:updated_at"`
}

func (f *fixture) readProfile(t *testing.T, userID uint32) profileRow {
	t.Helper()
	var rows []profileRow
	if err := f.db.Raw(
		`SELECT user_id, prefer_types, prefer_tags, avg_completion_rate,
		        watch_cnt_window, pay_amount_window, activity_level,
		        last_active_at, calc_date, created_at, updated_at
		 FROM user_profile WHERE user_id = ?`, userID).Scan(&rows).Error; err != nil {
		t.Fatalf("read profile %d: %v", userID, err)
	}
	if len(rows) == 0 {
		t.Fatalf("profile %d not found", userID)
	}
	return rows[0]
}

func (f *fixture) profileCount(t *testing.T, userID uint32) int64 {
	t.Helper()
	var n int64
	if err := f.db.Raw(`SELECT COUNT(*) FROM user_profile WHERE user_id = ?`, userID).Row().Scan(&n); err != nil {
		t.Fatalf("count profile %d: %v", userID, err)
	}
	return n
}

// seedEndToEnd builds the full three-member scenario exercised by
// testFullRecalcEndToEnd (and reused by the idempotency test).
func seedEndToEnd(t *testing.T, f *fixture) {
	t.Helper()

	// content types: vod 101 -> type 11, vod 102 -> type 22, art 201 -> type 33.
	f.seedVod(t, 101, 11)
	f.seedVod(t, 102, 22)
	f.seedArt(t, 201, 33)
	// tags: 1 动作, 2 冒险, 3 喜剧; vod 101 has [动作, 冒险], vod 102 has [动作, 喜剧].
	f.seedTag(t, 1, "动作")
	f.seedTag(t, 2, "冒险")
	f.seedTag(t, 3, "喜剧")
	f.seedContentTag(t, 101, 1, 0)
	f.seedContentTag(t, 101, 2, 1)
	f.seedContentTag(t, 102, 1, 0)
	f.seedContentTag(t, 102, 3, 1)

	// user 1: full scenario (window type=4 plays + a non-play record for
	// last_active + an out-of-window play that must be excluded).
	f.seedUser(t, 1)
	f.seedRecord(t, 1, 1, 4, 101, 0, 100, 100, "2026-12-01 10:00:00") // type 11
	f.seedRecord(t, 1, 1, 4, 101, 1, 50, 100, "2026-12-02 10:00:00")  // type 11 (distinct nid)
	f.seedRecord(t, 1, 1, 4, 102, 0, 25, 100, "2026-12-03 10:00:00")  // type 22
	f.seedRecord(t, 1, 2, 4, 201, 0, 100, 100, "2026-12-04 10:00:00") // type 33 (art)
	f.seedRecord(t, 1, 12, 4, 301, 0, 50, 100, "2026-12-05 10:00:00") // manga, type 0
	f.seedRecord(t, 1, 1, 4, 999, 0, 100, 100, "2026-11-01 10:00:00") // out of window -> excluded
	f.seedRecord(t, 1, 1, 1, 101, 0, 0, 0, "2026-12-14 08:00:00")     // non-play -> last_active only
	f.seedOrder(t, 1, 1, "10.50", "2026-12-06 00:00:00")
	f.seedOrder(t, 1, 1, "20.00", "2026-12-07 00:00:00")
	f.seedOrder(t, 1, 0, "99.99", "2026-12-08 00:00:00") // status 0 -> excluded
	f.seedOrder(t, 1, 1, "5.00", "2026-11-01 00:00:00")  // out of window -> excluded

	// user 2: manga-only (nil preferences, nonzero completion/activity).
	f.seedUser(t, 2)
	f.seedRecord(t, 2, 12, 4, 301, 0, 50, 100, "2026-12-06 10:00:00")
	f.seedRecord(t, 2, 12, 4, 301, 1, 100, 100, "2026-12-07 10:00:00")
	f.seedRecord(t, 2, 12, 4, 302, 0, 25, 100, "2026-12-08 10:00:00")

	// user 3: no records at all.
	f.seedUser(t, 3)
}

// TestD08 is the domain-08 acceptance entry for the `user:profile-calc` command
// handler. It drives the real command Service through the real member/profile
// normalization over synthetic SQLite rows, plus the fail-closed negatives, so
// an empty or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("full_recalc_end_to_end", testFullRecalcEndToEnd)
	t.Run("idempotent_and_upsert_preserves_created_at", testIdempotentAndUpsertPreservesCreatedAt)
	t.Run("window_days_from_config", testWindowDaysFromConfig)
	t.Run("fail_closed_nil_db", testFailClosedNilDB)
	t.Run("fail_closed_storage_error", testFailClosedStorageError)
	t.Run("summary_renders_v11_output", testSummaryRendersV11Output)
}

func testFullRecalcEndToEnd(t *testing.T) {
	f := newFixture(t)
	seedEndToEnd(t, f)

	res, err := f.svc.Run(context.Background())
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if res.Processed != 3 {
		t.Fatalf("Processed = %d, want 3", res.Processed)
	}

	// user 1: full scenario.
	p1 := f.readProfile(t, 1)
	if p1.PreferTypes == nil || *p1.PreferTypes != `[{"type_id":11,"w":0.5},{"type_id":22,"w":0.25},{"type_id":33,"w":0.25}]` {
		t.Fatalf("user 1 prefer_types = %v", p1.PreferTypes)
	}
	if p1.PreferTags == nil || *p1.PreferTags != `["动作","冒险","喜剧"]` {
		t.Fatalf("user 1 prefer_tags = %v", p1.PreferTags)
	}
	if p1.AvgCompletion != "0.6500" {
		t.Fatalf("user 1 avg_completion_rate = %q, want %q", p1.AvgCompletion, "0.6500")
	}
	if p1.WatchCnt != 5 {
		t.Fatalf("user 1 watch_cnt_window = %d, want 5", p1.WatchCnt)
	}
	if p1.PayAmount != "30.50" {
		t.Fatalf("user 1 pay_amount_window = %q, want %q", p1.PayAmount, "30.50")
	}
	if p1.Activity != 2 {
		t.Fatalf("user 1 activity_level = %d, want 2", p1.Activity)
	}
	if p1.LastActive == nil || *p1.LastActive != "2026-12-14 08:00:00" {
		t.Fatalf("user 1 last_active_at = %v, want 2026-12-14 08:00:00", p1.LastActive)
	}
	if p1.CalcDate == nil || *p1.CalcDate != "2026-12-15" {
		t.Fatalf("user 1 calc_date = %v, want 2026-12-15", p1.CalcDate)
	}

	// user 2: manga-only -> nil preferences, computed completion + activity.
	p2 := f.readProfile(t, 2)
	if p2.PreferTypes != nil {
		t.Fatalf("user 2 prefer_types = %v, want nil", p2.PreferTypes)
	}
	if p2.PreferTags != nil {
		t.Fatalf("user 2 prefer_tags = %v, want nil", p2.PreferTags)
	}
	if p2.AvgCompletion != "0.5833" {
		t.Fatalf("user 2 avg_completion_rate = %q, want %q", p2.AvgCompletion, "0.5833")
	}
	if p2.WatchCnt != 3 || p2.Activity != 1 {
		t.Fatalf("user 2 watch=%d activity=%d, want watch=3 activity=1", p2.WatchCnt, p2.Activity)
	}
	if p2.PayAmount != "0.00" {
		t.Fatalf("user 2 pay_amount_window = %q, want %q", p2.PayAmount, "0.00")
	}
	if p2.LastActive == nil || *p2.LastActive != "2026-12-08 10:00:00" {
		t.Fatalf("user 2 last_active_at = %v, want 2026-12-08 10:00:00", p2.LastActive)
	}

	// user 3: no records -> all-defaults row, NULL last_active.
	p3 := f.readProfile(t, 3)
	if p3.PreferTypes != nil || p3.PreferTags != nil {
		t.Fatalf("user 3 preferences = (%v, %v), want nil", p3.PreferTypes, p3.PreferTags)
	}
	if p3.AvgCompletion != "0.0000" || p3.WatchCnt != 0 || p3.PayAmount != "0.00" || p3.Activity != 0 {
		t.Fatalf("user 3 = avg=%q watch=%d pay=%q activity=%d, want all-zero", p3.AvgCompletion, p3.WatchCnt, p3.PayAmount, p3.Activity)
	}
	if p3.LastActive != nil {
		t.Fatalf("user 3 last_active_at = %v, want nil", p3.LastActive)
	}
}

func testIdempotentAndUpsertPreservesCreatedAt(t *testing.T) {
	f := newFixture(t)
	seedEndToEnd(t, f)

	if _, err := f.svc.Run(context.Background()); err != nil {
		t.Fatalf("Run (1st) = %v", err)
	}
	before := f.readProfile(t, 1)
	if before.CreatedAt == nil || *before.CreatedAt != "2026-12-15 12:00:00" {
		t.Fatalf("user 1 created_at = %v, want 2026-12-15 12:00:00", before.CreatedAt)
	}

	// Add one more in-window play for user 1, then re-run: the row must be
	// updated in place (still one row, created_at preserved) with the new count.
	f.seedRecord(t, 1, 1, 4, 103, 0, 100, 100, "2026-12-09 10:00:00")
	f.seedVod(t, 103, 11)
	if _, err := f.svc.Run(context.Background()); err != nil {
		t.Fatalf("Run (2nd) = %v", err)
	}

	if got := f.profileCount(t, 1); got != 1 {
		t.Fatalf("user 1 profile rows = %d, want 1", got)
	}
	after := f.readProfile(t, 1)
	if after.CreatedAt == nil || *after.CreatedAt != *before.CreatedAt {
		t.Fatalf("user 1 created_at changed: %v -> %v", before.CreatedAt, after.CreatedAt)
	}
	if after.WatchCnt != 6 {
		t.Fatalf("user 1 watch_cnt_window after re-run = %d, want 6", after.WatchCnt)
	}
}

func testWindowDaysFromConfig(t *testing.T) {
	f := newFixture(t)
	// Only user 1 with two plays: one 8 days old, one 1 day old. With a 7-day
	// window the older one must be excluded.
	f.seedUser(t, 1)
	f.seedVod(t, 101, 11)
	f.seedRecord(t, 1, 1, 4, 101, 0, 100, 100, "2026-12-07 00:00:00") // 8 days before fixedNow -> excluded
	f.seedRecord(t, 1, 1, 4, 101, 1, 50, 100, "2026-12-14 00:00:00")  // 1 day before -> included
	f.setConfig(t, "analytics", "profile_window_days", "7")

	if _, err := f.svc.Run(context.Background()); err != nil {
		t.Fatalf("Run = %v", err)
	}
	p := f.readProfile(t, 1)
	if p.WatchCnt != 1 {
		t.Fatalf("watch_cnt_window = %d, want 1 (7-day window excludes the 8-day-old play)", p.WatchCnt)
	}
	if p.AvgCompletion != "0.5000" {
		t.Fatalf("avg_completion_rate = %q, want %q", p.AvgCompletion, "0.5000")
	}
}

func testFailClosedNilDB(t *testing.T) {
	svc := New(nil)
	if _, err := svc.Run(context.Background()); err == nil {
		t.Fatal("Run with nil db = nil error, want non-nil (fail-closed)")
	}
}

func testFailClosedStorageError(t *testing.T) {
	f := newFixture(t)
	f.seedUser(t, 1)
	f.exec(t, `DROP TABLE user_record`)
	if _, err := f.svc.Run(context.Background()); err == nil {
		t.Fatal("Run after drop = nil error, want non-nil (storage error propagates)")
	}
}

func testSummaryRendersV11Output(t *testing.T) {
	cases := []struct {
		processed int64
		want      string
	}{
		{0, "已重算 0 个会员的画像"},
		{1, "已重算 1 个会员的画像"},
		{12345, "已重算 12345 个会员的画像"},
	}
	for _, c := range cases {
		if got := (Result{Processed: c.processed}).Summary(); got != c.want {
			t.Errorf("Summary(%d) = %q, want %q", c.processed, got, c.want)
		}
	}
}

// TestSumPricesExactNoFloat pins the A04/B exact-decimal behaviour of the
// payment-amount aggregation: sums are integer cents, never float.
func TestSumPricesExactNoFloat(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{nil, "0.00"},
		{[]string{"10.50"}, "10.50"},
		{[]string{"10.50", "20.00"}, "30.50"},
		{[]string{"0.10", "0.20"}, "0.30"}, // float 0.1+0.2 would be 0.3000...04
		{[]string{"1.00", "2.99"}, "3.99"},
	}
	for _, c := range cases {
		got, err := sumPrices(c.in)
		if err != nil {
			t.Fatalf("sumPrices(%v) = err %v", c.in, err)
		}
		if got != c.want {
			t.Errorf("sumPrices(%v) = %q, want %q", c.in, got, c.want)
		}
	}

	if _, err := sumPrices([]string{"not-a-number"}); err == nil {
		t.Error("sumPrices(invalid) = nil error, want non-nil")
	}
}

// TestCoerceProfileWindowDays pins the v11 `(int)` cast semantics of the
// window-days config value.
func TestCoerceProfileWindowDays(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"30", 30},
		{"7", 7},
		{"30.9", 30},
		{"0", 0},
		{`"abc"`, 0},
		{`"45"`, 45},
		{"{bad json", 0},
		{"null", 0},
	}
	for _, c := range cases {
		if got := coerceProfileWindowDays(c.raw); got != c.want {
			t.Errorf("coerceProfileWindowDays(%q) = %d, want %d", c.raw, got, c.want)
		}
	}
}
