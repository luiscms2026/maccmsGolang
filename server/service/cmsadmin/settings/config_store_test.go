// Config-store adapter tests. They exercise the production ConfigStore (the
// config-table replacement for MemoryStore) against an isolated temp-file
// SQLite database whose `config` table is created by GORM AutoMigrate from the
// ConfigRow model — so the unique (scope,name) key and the absence of
// created_at/deleted_at are proven from the model itself, not from a hand-built
// DDL. `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout
// makes concurrent transactions wait — the closest SQLite analogue to MySQL's
// `SELECT ... FOR UPDATE` scope lock. All data is synthetic; the file lives in
// t.TempDir().
package settings

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openConfigDB opens a temp-file SQLite DB and creates the v11-shaped config
// table by AutoMigrating the ConfigRow model. AutoMigrate proves the model
// schema is the source of truth: the unique (scope,name) index and the
// updated_at-only time column come from the struct tags.
func openConfigDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "config.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	if err := db.AutoMigrate(&ConfigRow{}); err != nil {
		t.Fatalf("automigrate config table: %v", err)
	}
	return db
}

// dbRow is a raw projection of one config row for byte-level assertions.
type dbRow struct {
	Scope string
	Name  string
	Value string
}

// loadRows returns every config row keyed by (scope, name) as raw strings.
func loadRows(t *testing.T, db *gorm.DB) map[string]dbRow {
	t.Helper()
	var rows []dbRow
	if err := db.Table("config").Select("scope, name, value").Order("scope, name").Scan(&rows).Error; err != nil {
		t.Fatalf("load config rows: %v", err)
	}
	out := make(map[string]dbRow, len(rows))
	for _, r := range rows {
		out[r.Scope+"\x00"+r.Name] = r
	}
	return out
}

// newConfigSvc builds a settings.Service over the ConfigStore using the mail
// scope definition (synthetic; exercises string/int/bool/enum/secret shapes).
func newConfigSvc(t *testing.T, db *gorm.DB) *Service {
	t.Helper()
	return New(NewDefinition(mailScope()), NewConfigStore(db))
}

// TestD01 is the D01 domain entry owned by this package: the config-table Store
// adapter that replaces MemoryStore. It runs the two acceptance slices the task
// requires — G05 (partial update persists, unsubmitted keys keep their value;
// mask/empty write-back never overwrites) and G07 (replaying the same PUT keeps
// the stored value identical and never affects another scope's rows).
func TestD01(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("partial_update_preserves_unsubmitted_keys", testD01G05PartialUpdate)
		t.Run("mask_empty_write_back_preserves_secret", testD01G05MaskWriteBack)
	})
	t.Run("G07", func(t *testing.T) {
		t.Run("replay_idempotent_scope_isolated", testD01G07Replay)
	})
}

func testD01G05PartialUpdate(t *testing.T) {
	db := openConfigDB(t)
	svc := newConfigSvc(t, db)
	ctx := context.Background()

	if _, err := svc.Update(ctx, "mail", map[string]any{
		"host":     "smtp.example.test",
		"from":     "noreply@example.test",
		"port":     int64(465),
		"password": "real-password",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before := loadRows(t, db)

	got, err := svc.Update(ctx, "mail", map[string]any{"host": "smtp2.example.test"})
	if err != nil {
		t.Fatalf("partial update: %v", err)
	}
	if got["host"] != "smtp2.example.test" {
		t.Fatalf("response host must be updated, got %#v", got["host"])
	}

	after := loadRows(t, db)
	if after["mail\x00host"].Value != `"smtp2.example.test"` {
		t.Fatalf("host must persist, got %#v", after["mail\x00host"].Value)
	}
	for _, name := range []string{"from", "port", "password"} {
		key := "mail\x00" + name
		if after[key].Value != before[key].Value {
			t.Fatalf("unsubmitted key %s changed: before=%q after=%q", name, before[key].Value, after[key].Value)
		}
	}

	// The service read path re-types JSON-decoded numbers per the field schema:
	// port is TypeInt, so it must read back as int64 (not float64).
	real, err := svc.Get(ctx, "mail")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if real["port"] != int64(465) {
		t.Fatalf("TypeInt field must re-type to int64, got %#v (type %T)", real["port"], real["port"])
	}
}

func testD01G05MaskWriteBack(t *testing.T) {
	db := openConfigDB(t)
	svc := newConfigSvc(t, db)
	ctx := context.Background()

	if _, err := svc.Update(ctx, "mail", map[string]any{
		"host":     "smtp.example.test",
		"password": "real-password",
		"secret":   "real-secret",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	for _, patch := range []map[string]any{
		{"password": SecretMask, "secret": SecretMask},
		{"password": "", "secret": ""},
	} {
		if _, err := svc.Update(ctx, "mail", patch); err != nil {
			t.Fatalf("mask/empty write %#v: %v", patch, err)
		}
		rows := loadRows(t, db)
		if rows["mail\x00password"].Value != `"real-password"` {
			t.Fatalf("mask/empty write overwrote password: %q", rows["mail\x00password"].Value)
		}
		if rows["mail\x00secret"].Value != `"real-secret"` {
			t.Fatalf("mask/empty write overwrote secret: %q", rows["mail\x00secret"].Value)
		}
	}
}

func testD01G07Replay(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	// Seed a second scope so isolation is observable.
	if err := store.Save(ctx, "other", map[string]any{"k": "keep-me"}); err != nil {
		t.Fatalf("seed other scope: %v", err)
	}

	patch := map[string]any{"host": "smtp.example.test", "port": int64(465)}
	if err := store.Save(ctx, "mail", patch); err != nil {
		t.Fatalf("first Save: %v", err)
	}
	first := loadRows(t, db)

	if err := store.Save(ctx, "mail", patch); err != nil {
		t.Fatalf("replayed Save: %v", err)
	}
	second := loadRows(t, db)

	// Value bytes must be identical after replay (updated_at may advance).
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("replay must not change stored values:\nfirst =%#v\nsecond=%#v", first, second)
	}
	// The other scope's rows are untouched.
	if v, ok := second["other\x00k"]; !ok || v.Value != `"keep-me"` {
		t.Fatalf("other scope row changed after mail replay: %#v", second["other\x00k"])
	}
}

func TestConfigStoreLoadEmptyScope(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)

	got, err := store.Load(context.Background(), "mail")
	if err != nil {
		t.Fatalf("Load empty scope: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("empty scope must load as empty map, got %#v", got)
	}
}

func TestConfigStoreSaveLoadRoundTrip(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	in := map[string]any{
		"host":    "smtp.example.test",
		"port":    int64(465),
		"tls":     true,
		"nested":  map[string]any{"a": int64(1), "b": "x"},
		"list":    []any{"p", "q"},
		"decimal": float64(10.5),
	}
	if err := store.Save(ctx, "mail", in); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := store.Load(ctx, "mail")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// Store-level round-trip shapes: JSON numbers decode as float64, bool/string
	// as-is (the service layer re-types per the field schema on read).
	want := map[string]any{
		"host":    "smtp.example.test",
		"port":    float64(465),
		"tls":     true,
		"nested":  map[string]any{"a": float64(1), "b": "x"},
		"list":    []any{"p", "q"},
		"decimal": float64(10.5),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip mismatch:\n got = %#v\nwant = %#v", got, want)
	}
}

// TestConfigStoreConcurrentPartialUpdateNoLostKeys is the P1-2 regression for
// "scope 行锁覆盖读-改-写": two concurrent partial updates to DIFFERENT keys of
// the same scope must both survive. With the read performed outside the write
// lock (the previous read-merge-write via Load+Save), one key would be lost;
// UpdateScope reads and writes inside the same locked transaction, so neither
// key is ever clobbered.
func TestConfigStoreConcurrentPartialUpdateNoLostKeys(t *testing.T) {
	db := openConfigDB(t)
	svc := newConfigSvc(t, db)
	ctx := context.Background()

	const rounds = 40
	for r := 0; r < rounds; r++ {
		if _, err := svc.Update(ctx, "mail", map[string]any{"host": "h0", "from": "f0"}); err != nil {
			t.Fatalf("reset: %v", err)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			if _, err := svc.Update(ctx, "mail", map[string]any{"host": "h1"}); err != nil {
				t.Errorf("host update: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			if _, err := svc.Update(ctx, "mail", map[string]any{"from": "f1"}); err != nil {
				t.Errorf("from update: %v", err)
			}
		}()
		close(start)
		wg.Wait()

		real, err := svc.Get(ctx, "mail")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if real["host"] != "h1" {
			t.Fatalf("round %d: host lost (concurrent partial update), got %#v", r, real["host"])
		}
		if real["from"] != "f1" {
			t.Fatalf("round %d: from lost (concurrent partial update), got %#v", r, real["from"])
		}
	}
}

// TestConfigStoreConcurrentSameKeySerializes drives concurrent updates of the
// SAME key. The row lock + upsert serialise them: the final value is exactly one
// of the submitted values and no write errors under contention.
func TestConfigStoreConcurrentSameKeySerializes(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	if err := store.Save(ctx, "mail", map[string]any{"k": "seed"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = store.Save(ctx, "mail", map[string]any{"k": string(rune('a' + i))})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d Save: %v", i, err)
		}
	}

	rows := loadRows(t, db)
	got := rows["mail\x00k"].Value
	if len(got) != 3 || got[0] != '"' || got[2] != '"' {
		t.Fatalf("final value must be one single submitted JSON string, got %q", got)
	}
}

// TestConfigStoreNoCreatedAtNoDeletedAt proves the ConfigRow model declares
// neither created_at nor deleted_at — the v11 config table has only updated_at
// (01-admin.md B). The table is created by AutoMigrate from the model, so the
// column check proves the model schema, not a hand-built DDL.
func TestConfigStoreNoCreatedAtNoDeletedAt(t *testing.T) {
	db := openConfigDB(t)

	cols, err := db.Migrator().ColumnTypes(&ConfigRow{})
	if err != nil {
		t.Fatalf("ColumnTypes: %v", err)
	}
	names := map[string]bool{}
	for _, c := range cols {
		names[c.Name()] = true
	}
	for _, forbidden := range []string{"created_at", "deleted_at"} {
		if names[forbidden] {
			t.Fatalf("config model must not expose %s, got columns %v", forbidden, names)
		}
	}
	for _, required := range []string{"id", "scope", "name", "value", "remark", "updated_at"} {
		if !names[required] {
			t.Fatalf("config model must expose %s, got columns %v", required, names)
		}
	}
	if !db.Migrator().HasIndex(&ConfigRow{}, "uk_scope_name") {
		t.Fatalf("config model must create the uk_scope_name unique index")
	}
}

// TestConfigStoreSaveUnmarshalableValueFailsWithoutWrite is the fault-injection
// negative: a value that cannot be JSON-marshaled fails Save before any row is
// written (no partial write), and the store stays empty.
func TestConfigStoreSaveUnmarshalableValueFailsWithoutWrite(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)
	ctx := context.Background()

	err := store.Save(ctx, "mail", map[string]any{"good": "value", "bad": make(chan int)})
	if err == nil {
		t.Fatalf("Save with unmarshalable value must error")
	}
	rows := loadRows(t, db)
	if len(rows) != 0 {
		t.Fatalf("failed Save must write nothing, got %#v", rows)
	}
}

// TestConfigStoreLoadInvalidJSONFails is the read-side negative: a corrupt JSON
// value column makes Load fail loudly instead of silently dropping the key.
func TestConfigStoreLoadInvalidJSONFails(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)

	if err := db.Exec(`INSERT INTO config (scope, name, value) VALUES ('mail', 'bad', '{not-json')`).Error; err != nil {
		t.Fatalf("seed corrupt row: %v", err)
	}
	if _, err := store.Load(context.Background(), "mail"); err == nil {
		t.Fatalf("Load with corrupt JSON must error")
	}
}

// TestConfigStoreNilValueLoadsAsAbsent verifies a SQL NULL value column is
// skipped, not surfaced as a "null" entry — the caller applies the field default.
func TestConfigStoreNilValueLoadsAsAbsent(t *testing.T) {
	db := openConfigDB(t)
	store := NewConfigStore(db)

	if err := db.Exec(`INSERT INTO config (scope, name, value) VALUES ('mail', 'host', NULL)`).Error; err != nil {
		t.Fatalf("seed null row: %v", err)
	}
	got, err := store.Load(context.Background(), "mail")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, ok := got["host"]; ok {
		t.Fatalf("NULL value row must be absent, got %#v", got)
	}
}

// TestConfigStoreLockScopeEmitsForUpdate proves the scope row lock (v11
// `SELECT ... FOR UPDATE`) is actually emitted by the real lockScope helper. It
// uses GORM's MySQL DryRun session (no live connection) so the generated SQL is
// observable; SkipInitializeWithVersion avoids the VERSION() probe that would
// otherwise require a reachable server.
func TestConfigStoreLockScopeEmitsForUpdate(t *testing.T) {
	dsn := "u:p@tcp(127.0.0.1:3306)/db?charset=utf8mb4&parseTime=True&loc=Local"
	dry, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       dsn,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open dry-run mysql: %v", err)
	}

	var captured strings.Builder
	_ = dry.Callback().Query().After("gorm:query").Register("config_store:capture_lock_query", func(tx *gorm.DB) {
		captured.WriteString(tx.Statement.SQL.String())
		captured.WriteString(";")
	})

	tx := dry.Session(&gorm.Session{DryRun: true})
	if err := lockScope(tx, "mail"); err != nil {
		t.Fatalf("lockScope: %v", err)
	}
	if !strings.Contains(strings.ToUpper(captured.String()), "FOR UPDATE") {
		t.Fatalf("scope lock must emit FOR UPDATE, got: %q", captured.String())
	}
}
