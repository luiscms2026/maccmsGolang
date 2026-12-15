package themedisplay

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestD06 is the domain-06 builder entry. G07 covers the theme-display cache
// invalidation acceptance (v11 tests/Feature/Template/ThemeDisplayMergeDefaultsTest.php
// and ThemeDisplayConfigService): PUT a group, then GET /api/theme-display
// immediately returns the new value; bumpSeq invalidates the request memo so a
// stale value is never read; the public route returns all 34 groups; and the
// singleton row's id=1 point upsert has no multi-row gap-lock conflict under
// concurrency. All data is synthetic; the HTTP routes (admin PUT / public GET)
// are the integrator's wiring and are exercised here at the service level.
func TestD06(t *testing.T) {
	t.Run("G07", func(t *testing.T) {
		t.Run("put_then_get_returns_new_value", testG07PutThenGet)
		t.Run("bumpseq_memo_invalidated_no_stale", testG07BumpSeqNoStale)
		t.Run("public_returns_34_groups", testG07Public34Groups)
		t.Run("singleton_upsert_concurrent_no_conflict", testG07SingletonConcurrent)
		t.Run("unknown_group_rejected_no_write", testG07UnknownGroupRejected)
	})
}

// testG07PutThenGet verifies: Update writes a group, and the same request's
// GetPublic immediately reflects it (the bumpDomain after Update invalidates the
// request memo so the next get() re-reads instead of returning the pre-update
// value).
func testG07PutThenGet(t *testing.T) {
	svc := New(NewMemoryStore(), NewMemoryCache())
	ctx := context.Background()

	before, err := svc.GetPublic(ctx)
	if err != nil {
		t.Fatalf("GetPublic before: %v", err)
	}
	if got := groupNum(before, "vod", "hnum"); got != 6 {
		t.Fatalf("default vod.hnum = %v, want 6", got)
	}

	after, err := svc.Update(ctx, map[string]any{"vod": map[string]any{"hnum": float64(8)}})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := groupNum(after, "vod", "hnum"); got != 8 {
		t.Fatalf("Update returned vod.hnum = %v, want 8", got)
	}

	got, err := svc.GetPublic(ctx)
	if err != nil {
		t.Fatalf("GetPublic after: %v", err)
	}
	if got := groupNum(got, "vod", "hnum"); got != 8 {
		t.Fatalf("GetPublic after Update vod.hnum = %v, want 8", got)
	}
}

// testG07BumpSeqNoStale verifies cross-request invalidation: reader A memoises
// the default config, writer B updates the row and bumps the domain sequence,
// and A's next GetPublic must re-read (not return the stale memoised value).
func testG07BumpSeqNoStale(t *testing.T) {
	store := NewMemoryStore()
	cache := NewMemoryCache()
	ctx := context.Background()

	svcA := New(store, cache)
	before, err := svcA.GetPublic(ctx)
	if err != nil {
		t.Fatalf("svcA GetPublic: %v", err)
	}
	if got := groupNum(before, "vod", "hnum"); got != 6 {
		t.Fatalf("svcA vod.hnum = %v, want 6", got)
	}

	svcB := New(store, cache)
	if _, err := svcB.Update(ctx, map[string]any{"vod": map[string]any{"hnum": float64(9)}}); err != nil {
		t.Fatalf("svcB Update: %v", err)
	}

	after, err := svcA.GetPublic(ctx)
	if err != nil {
		t.Fatalf("svcA GetPublic after bump: %v", err)
	}
	if got := groupNum(after, "vod", "hnum"); got != 9 {
		t.Fatalf("svcA vod.hnum after bump = %v, want 9 (stale memo must not be read)", got)
	}
}

// testG07Public34Groups verifies the public config carries exactly the 34
// groups with the v11 scalar-wrapping shapes ({text}/{url}/{hnum}).
func testG07Public34Groups(t *testing.T) {
	svc := New(NewMemoryStore(), NewMemoryCache())

	got, err := svc.GetPublic(context.Background())
	if err != nil {
		t.Fatalf("GetPublic: %v", err)
	}
	if len(got) != 34 {
		t.Fatalf("GetPublic returned %d groups, want 34", len(got))
	}
	for _, group := range Groups {
		if _, ok := got[group]; !ok {
			t.Errorf("GetPublic missing group %q", group)
		}
	}

	if v, ok := got["head"].(map[string]any); !ok || v["text"] != "" {
		t.Errorf("head = %v, want {text: \"\"}", got["head"])
	}
	if v, ok := got["contact"].(map[string]any); !ok || v["url"] != "" {
		t.Errorf("contact = %v, want {url: \"\"}", got["contact"])
	}
	if v, ok := got["vod"].(map[string]any); !ok || v["hnum"] != 6.0 {
		t.Errorf("vod = %v, want {hnum: 6}", got["vod"])
	}
}

// testG07SingletonConcurrent verifies the singleton-row upsert contract: many
// concurrent first-writes to id=1 all succeed (no duplicate-key error) and
// leave exactly one row, mirroring v11's INSERT ... ON DUPLICATE KEY UPDATE
// point operation. The real MySQL InnoDB gap-lock verification is 待联调
// (needs the isolated MySQL 8.4 stack); SQLite here exercises the same GORM
// clause.OnConflict upsert path.
func testG07SingletonConcurrent(t *testing.T) {
	db := newTestDB(t)
	store := NewStore(db)
	ctx := context.Background()

	const writers = 24
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			now := time.Now()
			errs[i] = store.Upsert(ctx, Row{
				"id":         RowID,
				"created_at": now,
				"updated_at": now,
				"vod_hnum":   i + 1,
			})
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Upsert %d failed: %v (want no duplicate-key / gap-lock conflict)", i, err)
		}
	}

	var count int64
	if err := db.Table("theme_display_config").Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("row count = %d, want exactly 1", count)
	}
}

// testG07UnknownGroupRejected verifies the counter-example: an unknown group is
// rejected with ErrValidationFailed and nothing is written.
func testG07UnknownGroupRejected(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store, NewMemoryCache())

	_, err := svc.Update(context.Background(), map[string]any{"nope": map[string]any{}})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Update(unknown group) err = %v, want ErrValidationFailed", err)
	}
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("Code = %q, want %q", got, CodeValidationFailed)
	}
	if row := store.Snapshot(); len(row) != 0 {
		t.Fatalf("store written = %v, want empty (no write on reject)", row)
	}
}

// TestStoreRoundTrip verifies the GORM adapter against SQLite: first upsert
// inserts the singleton row, a partial upsert updates in place without
// clobbering untouched columns, and buildFromRow reflects the stored values.
func TestStoreRoundTrip(t *testing.T) {
	db := newTestDB(t)
	store := NewStore(db)
	ctx := context.Background()

	first := Row{
		"id":         RowID,
		"created_at": time.Now(),
		"updated_at": time.Now(),
		"vod_hnum":   8,
		"head_text":  "hello",
		"logo_json":  json.RawMessage(`{"bpic":"x"}`),
		"lazy":       "/img.png",
	}
	if err := store.Upsert(ctx, first); err != nil {
		t.Fatalf("first Upsert: %v", err)
	}

	got, err := store.GetRow(ctx)
	if err != nil {
		t.Fatalf("GetRow: %v", err)
	}
	if got["vod_hnum"] != 8 {
		t.Fatalf("vod_hnum = %v, want 8", got["vod_hnum"])
	}

	cfg := buildFromRow(got)
	if v := groupNum(cfg, "vod", "hnum"); v != 8 {
		t.Fatalf("buildFromRow vod.hnum = %v, want 8", v)
	}
	if v := cfg["head"].(map[string]any)["text"]; v != "hello" {
		t.Fatalf("head.text = %v, want hello", v)
	}
	if v := cfg["logo"].(map[string]any)["bpic"]; v != "x" {
		t.Fatalf("logo.bpic = %v, want x", v)
	}
	if v := cfg["lazy"]; v != "/img.png" {
		t.Fatalf("lazy = %v, want /img.png", v)
	}

	// Partial second upsert updates vod_hnum only; head_text survives.
	second := Row{"id": RowID, "updated_at": time.Now(), "vod_hnum": 9}
	if err := store.Upsert(ctx, second); err != nil {
		t.Fatalf("second Upsert: %v", err)
	}
	got2, err := store.GetRow(ctx)
	if err != nil {
		t.Fatalf("GetRow 2: %v", err)
	}
	if got2["vod_hnum"] != 9 {
		t.Fatalf("vod_hnum after 2nd = %v, want 9", got2["vod_hnum"])
	}
	if got2["head_text"] != "hello" {
		t.Fatalf("head_text after 2nd = %v, want hello (untouched column preserved)", got2["head_text"])
	}
}

// groupNum reads a nested numeric field from the public config.
func groupNum(cfg map[string]any, group, key string) float64 {
	m, ok := cfg[group].(map[string]any)
	if !ok {
		return -1
	}
	v, ok := m[key]
	if !ok {
		return -1
	}
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	default:
		return -1
	}
}

// newTestDB opens a temp-file SQLite database and creates the
// theme_display_config table with the v11 column shape. _txlock=immediate
// acquires the write lock at BEGIN and busy_timeout makes concurrent writers
// wait instead of failing (the same convention as the other integration
// stores). All data is synthetic and the file lives in t.TempDir().
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "themedisplay.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	stmts := []string{
		`CREATE TABLE theme_display_config (
			id INTEGER PRIMARY KEY,
			logo_json TEXT,
			lazy TEXT NOT NULL DEFAULT '',
			head_text TEXT,
			foot_text TEXT,
			contact_url TEXT NOT NULL DEFAULT '',
			site_card_json TEXT,
			app_dl_json TEXT,
			home_types_json TEXT,
			vod_hnum INTEGER NOT NULL DEFAULT 6,
			hotvod_json TEXT,
			manga_json TEXT,
			art_json TEXT,
			topic_json TEXT,
			actor_json TEXT,
			rank_json TEXT,
			links_json TEXT,
			banner_json TEXT,
			theme_play_json TEXT,
			show_filter TEXT NOT NULL DEFAULT 'a|b|c|d|e',
			playlink_btn INTEGER NOT NULL DEFAULT 0,
			nav_json TEXT,
			allmenu_json TEXT,
			bnav_json TEXT,
			list_cover_json TEXT,
			color_json TEXT,
			gbook_title TEXT NOT NULL DEFAULT '留言',
			user_title TEXT NOT NULL DEFAULT '会员',
			seos_json TEXT,
			ads_json TEXT,
			cover_ratio_json TEXT,
			badge_json TEXT,
			ad_slots_json TEXT,
			homemenu_json TEXT,
			live_json TEXT,
			created_at DATETIME,
			updated_at DATETIME
		)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	return db
}
