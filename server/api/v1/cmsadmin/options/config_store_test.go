// Config-store adapter tests. They exercise the production ConfigStore (the
// config-table replacement for MemoryStore, scope='options') against an
// isolated temp-file SQLite database whose `config` table is created by GORM
// AutoMigrate from the shared settings.ConfigRow model — so the (scope,name)
// unique key and the absence of created_at/deleted_at are proven from the model
// itself. All data is synthetic; the file lives in t.TempDir().
package options

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	optionssvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/options"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openConfigDB opens a temp-file SQLite DB and creates the v11-shaped config
// table by AutoMigrating the shared settings.ConfigRow model.
func openConfigDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "options.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	sqlDB.SetMaxOpenConns(8)
	if err := db.AutoMigrate(&settings.ConfigRow{}); err != nil {
		t.Fatalf("automigrate config table: %v", err)
	}
	return db
}

// rawRow is a raw projection of one config row for byte-level assertions.
type rawRow struct {
	Scope string
	Name  string
	Value string
}

// loadRawRows returns every config row keyed by (scope, name) as raw strings.
func loadRawRows(t *testing.T, db *gorm.DB) map[string]rawRow {
	t.Helper()
	var rows []rawRow
	if err := db.Table("config").Select("scope, name, value").Order("scope, name").Scan(&rows).Error; err != nil {
		t.Fatalf("load config rows: %v", err)
	}
	out := make(map[string]rawRow, len(rows))
	for _, r := range rows {
		out[r.Scope+"\x00"+r.Name] = r
	}
	return out
}

// TestConfigStoreSaveLoadRoundTrip proves the adapter persists an option value
// as exactly one config row (scope='options', name=key) whose value is a JSON
// string array, and Load reads it back byte-identically.
func TestConfigStoreSaveLoadRoundTrip(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	if err := store.Save(ctx, "vod_year", []string{"2025", "2024"}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	rows := loadRawRows(t, db)
	row, ok := rows["options\x00vod_year"]
	if !ok {
		t.Fatalf("expected options.vod_year row, got %#v", rows)
	}
	if row.Value != `["2025","2024"]` {
		t.Fatalf("stored JSON = %q, want %q", row.Value, `["2025","2024"]`)
	}

	got, err := store.Load(ctx, "vod_year")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"2025", "2024"}) {
		t.Fatalf("Load = %v, want [2025 2024]", got)
	}
}

// TestConfigStoreAbsentKeyLoadsNil proves a never-written key loads as nil so
// the service falls back to factory defaults.
func TestConfigStoreAbsentKeyLoadsNil(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)

	got, err := store.Load(context.Background(), "vod_year")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != nil {
		t.Fatalf("absent key must load as nil, got %v", got)
	}
}

// TestConfigStoreReplayIdempotent proves replaying the same Save leaves the
// stored bytes identical and never touches another scope's rows.
func TestConfigStoreReplayIdempotent(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	// Seed another scope so isolation is observable.
	if err := settings.NewConfigStore(db).Save(ctx, "other", map[string]any{"k": "keep-me"}); err != nil {
		t.Fatalf("seed other scope: %v", err)
	}

	if err := store.Save(ctx, "vod_year", []string{"2025"}); err != nil {
		t.Fatalf("first Save: %v", err)
	}
	first := loadRawRows(t, db)

	if err := store.Save(ctx, "vod_year", []string{"2025"}); err != nil {
		t.Fatalf("replayed Save: %v", err)
	}
	second := loadRawRows(t, db)

	if !reflect.DeepEqual(first, second) {
		t.Fatalf("replay must not change stored values:\nfirst =%#v\nsecond=%#v", first, second)
	}
	if v, ok := second["other\x00k"]; !ok || v.Value != `"keep-me"` {
		t.Fatalf("other scope row changed after replay: %#v", second["other\x00k"])
	}
}

// TestConfigStoreWholeValueReplace proves Save replaces the whole array: a
// second Save with a different array overwrites (no append, no merge).
func TestConfigStoreWholeValueReplace(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	if err := store.Save(ctx, "vod_year", []string{"2025", "2024"}); err != nil {
		t.Fatalf("first Save: %v", err)
	}
	if err := store.Save(ctx, "vod_year", []string{"2026"}); err != nil {
		t.Fatalf("second Save: %v", err)
	}

	got, err := store.Load(ctx, "vod_year")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"2026"}) {
		t.Fatalf("Load after replace = %v, want [2026]", got)
	}
}

// TestConfigStoreEmptyArrayLoadsEmpty proves an empty stored array loads as an
// empty (non-nil) slice, not as the absent-row nil fallback.
func TestConfigStoreEmptyArrayLoadsEmpty(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	if err := store.Save(ctx, "vod_year", []string{}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Load(ctx, "vod_year")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty array must load as empty non-nil slice, got %#v", got)
	}
}

// TestConfigStoreConcurrentSameKeySerializes drives concurrent Saves of the
// same key. The row lock + upsert serialise them: the final value is exactly one
// of the submitted arrays and no write errors under contention.
func TestConfigStoreConcurrentSameKeySerializes(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	if err := store.Save(ctx, "vod_year", []string{"seed"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = store.Save(ctx, "vod_year", []string{string(rune('a' + i))})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d Save: %v", i, err)
		}
	}

	row := loadRawRows(t, db)["options\x00vod_year"].Value
	var final []string
	if err := json.Unmarshal([]byte(row), &final); err != nil {
		t.Fatalf("final value %q is not a valid JSON array: %v", row, err)
	}
	if len(final) != 1 || len(final[0]) != 1 {
		t.Fatalf("final value must be one single-element JSON array, got %v", final)
	}
}

// TestConfigStoreCorruptValueFailsLoudly is the read-side negative: a value that
// is not a JSON string array (or is malformed JSON) fails Load loudly instead of
// silently returning defaults.
func TestConfigStoreCorruptValueFailsLoudly(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	for _, seed := range []string{
		`INSERT INTO config (scope, name, value) VALUES ('options', 'vod_year', '{"not":"array"}')`,
		`INSERT INTO config (scope, name, value) VALUES ('options', 'vod_area', '[1,2,3]')`,
		`INSERT INTO config (scope, name, value) VALUES ('options', 'vod_lang', '{not-json')`,
	} {
		if err := db.Exec(seed).Error; err != nil {
			t.Fatalf("seed corrupt row %q: %v", seed, err)
		}
	}

	for _, key := range []string{"vod_year", "vod_area", "vod_lang"} {
		if _, err := store.Load(ctx, key); err == nil {
			t.Fatalf("Load(%q) with corrupt value must error", key)
		}
	}
}

// TestConfigStoreHTTPRoundTrip proves the full HTTP path over the real config
// table: PUT replaces the whole value, GET reads it back consistently, and the
// persisted row is a single options-scope config row.
func TestConfigStoreHTTPRoundTrip(t *testing.T) {
	db := openConfigDB(t)
	api := NewOptionsApi(optionssvc.New(NewConfigStore(db)), NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/options/vod_year", `["2025","2024"]`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d (body %s)", w.Code, w.Body.String())
	}
	if got := strArray(t, env); !reflect.DeepEqual(got, []string{"2025", "2024"}) {
		t.Fatalf("PUT response = %v, want [2025 2024]", got)
	}

	// Whole-value replace over the adapter (single row, value replaced).
	w2, env2 := do(t, r, http.MethodPut, "/admin/options/vod_year", `["2026"]`)
	if w2.Code != http.StatusOK {
		t.Fatalf("PUT status = %d (body %s)", w2.Code, w2.Body.String())
	}
	if got := strArray(t, env2); !reflect.DeepEqual(got, []string{"2026"}) {
		t.Fatalf("PUT response = %v, want [2026]", got)
	}

	w3, env3 := do(t, r, http.MethodGet, "/admin/options/vod_year", "")
	if w3.Code != http.StatusOK {
		t.Fatalf("GET status = %d (body %s)", w3.Code, w3.Body.String())
	}
	if got := strArray(t, env3); !reflect.DeepEqual(got, []string{"2026"}) {
		t.Fatalf("GET after replace = %v, want [2026]", got)
	}

	// The table holds exactly one row for this key.
	rows := loadRawRows(t, db)
	if _, ok := rows["options\x00vod_year"]; !ok {
		t.Fatalf("expected options.vod_year row, got %#v", rows)
	}
	var count int64
	if err := db.Table("config").Where("scope = ? AND name = ?", "options", "vod_year").Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("row count = %d, want exactly 1", count)
	}

	// The stored JSON is a plain string array (no Unicode-escaping divergence
	// beyond standard encoding/json).
	var stored string
	if err := db.Table("config").Where("scope = ? AND name = ?", "options", "vod_year").Select("value").Scan(&stored).Error; err != nil {
		t.Fatalf("scan value: %v", err)
	}
	var decoded []string
	if err := json.Unmarshal([]byte(stored), &decoded); err != nil {
		t.Fatalf("stored value %q is not valid JSON array: %v", stored, err)
	}
	if !reflect.DeepEqual(decoded, []string{"2026"}) {
		t.Fatalf("stored array = %v, want [2026]", decoded)
	}
}
