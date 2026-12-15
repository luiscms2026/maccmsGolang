package versionledger

import (
	"context"
	"io"
	"log"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// testMigrations are synthetic, reentrant DDL steps (SQLite-compatible). They
// stand in for the business DDL the integrator wires serially; this package
// does not own their ordering.
var testMigrations = []Migration{
	{
		Version: 1,
		Name:    "core_tables",
		Up: []string{
			`CREATE TABLE IF NOT EXISTS accounts (
				id      INTEGER PRIMARY KEY,
				name    TEXT    NOT NULL UNIQUE,
				balance INTEGER NOT NULL DEFAULT 0
			)`,
			`CREATE TABLE IF NOT EXISTS tasks (
				id      INTEGER PRIMARY KEY,
				subject TEXT NOT NULL
			)`,
		},
		Down: []string{
			`DROP TABLE IF EXISTS tasks`,
			`DROP TABLE IF EXISTS accounts`,
		},
	},
	{
		Version: 2,
		Name:    "audit_log",
		Up: []string{
			`CREATE TABLE IF NOT EXISTS audit_log (
				id    INTEGER PRIMARY KEY,
				event TEXT NOT NULL
			)`,
		},
		Down: []string{
			`DROP TABLE IF EXISTS audit_log`,
		},
	},
}

// discardLogger silences GORM (the SQLite migrator's GetIndexes calls Debug(),
// which would otherwise write to stdout).
func discardLogger() logger.Interface {
	return logger.New(log.New(io.Discard, "", 0), logger.Config{LogLevel: logger.Silent})
}

// openTestDB opens a temp-file SQLite database.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "schema.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}

func openTestDBAt(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("open sqlite %s: %v", path, err)
	}
	return db
}

func closeTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close sqlite: %v", err)
	}
}

func tableCount(t *testing.T, db *gorm.DB) int {
	t.Helper()
	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatalf("GetTables: %v", err)
	}
	return len(tables)
}

// TestUpUpIdempotentFingerprintUnchanged covers M0 「新库 up 两次」: the first
// Up applies every version; the second Up applies nothing and the schema
// fingerprint is unchanged.
func TestUpUpIdempotentFingerprintUnchanged(t *testing.T) {
	ctx := context.Background()
	svc := New(NewGormStore(openTestDB(t)))

	if tableCount(t, svc.store.(*GormStore).db) != 0 {
		t.Fatal("expected an empty database")
	}

	n1, err := svc.Up(ctx, testMigrations)
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 2 {
		t.Fatalf("first Up applied = %d, want 2", n1)
	}

	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first up: %v", err)
	}

	n2, err := svc.Up(ctx, testMigrations)
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second Up applied = %d, want 0", n2)
	}

	fp2, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after second up: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}

	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 2 {
		t.Fatalf("recorded versions = %v, want exactly [1 2]", applied)
	}
}

// TestRollbackThenReplayConsistent covers M0 「隔离回退后重放」: rolling back the
// head removes its objects and version record, and a subsequent Up replays
// them to the identical fingerprint.
func TestRollbackThenReplayConsistent(t *testing.T) {
	ctx := context.Background()
	svc := New(NewGormStore(openTestDB(t)))

	if _, err := svc.Up(ctx, testMigrations); err != nil {
		t.Fatalf("Up: %v", err)
	}
	full, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint before rollback: %v", err)
	}

	rolled, err := svc.RollbackLast(ctx, testMigrations)
	if err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if rolled.Version != 2 {
		t.Fatalf("rolled back version = %d, want 2", rolled.Version)
	}

	afterRollback, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback: %v", err)
	}
	if afterRollback == full {
		t.Fatal("fingerprint unchanged after rollback; expected the audit_log table to be gone")
	}

	// Replay: the rolled-back version is re-applied and the schema converges.
	n, err := svc.Up(ctx, testMigrations)
	if err != nil {
		t.Fatalf("replay Up: %v", err)
	}
	if n != 1 {
		t.Fatalf("replay applied = %d, want 1", n)
	}

	replayed, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after replay: %v", err)
	}
	if replayed != full {
		t.Fatalf("replay did not converge:\n--- full ---\n%s\n--- replay ---\n%s", full, replayed)
	}
}

// TestRestartDoesNotChangeBusinessTables covers M0 「应用重启不改业务表」: a fresh
// Service over the same database (a simulated process restart) applies nothing
// and leaves business tables and their data untouched.
func TestRestartDoesNotChangeBusinessTables(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "schema.db")

	db1 := openTestDBAt(t, path)
	svc1 := New(NewGormStore(db1))
	if _, err := svc1.Up(ctx, testMigrations); err != nil {
		t.Fatalf("first Up: %v", err)
	}
	// Seed one business row that must survive the restart.
	if err := db1.Exec(`INSERT INTO accounts (name, balance) VALUES ('seed', 42)`).Error; err != nil {
		t.Fatalf("seed business row: %v", err)
	}
	fp1, err := svc1.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint before restart: %v", err)
	}
	tables1 := tableCount(t, db1)
	closeTestDB(t, db1)

	// Simulated restart: a brand-new connection and Service.
	db2 := openTestDBAt(t, path)
	defer closeTestDB(t, db2)
	svc2 := New(NewGormStore(db2))

	n, err := svc2.Up(ctx, testMigrations)
	if err != nil {
		t.Fatalf("post-restart Up: %v", err)
	}
	if n != 0 {
		t.Fatalf("post-restart Up applied = %d, want 0", n)
	}

	fp2, err := svc2.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after restart: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("restart changed the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}
	if tableCount(t, db2) != tables1 {
		t.Fatalf("table count after restart = %d, want %d", tableCount(t, db2), tables1)
	}

	var balance int
	if err := db2.Raw(`SELECT balance FROM accounts WHERE name = 'seed'`).Scan(&balance).Error; err != nil {
		t.Fatalf("read seed balance: %v", err)
	}
	if balance != 42 {
		t.Fatalf("seed balance after restart = %d, want 42", balance)
	}
}

// TestRollbackEmptyLedgerReturnsNotApplied covers the empty-ledger
// counter-example: RollbackLast on a fresh database (before any Up created the
// schema_migrations table) must return ErrNotApplied rather than surfacing a
// raw "no such table" storage error.
func TestRollbackEmptyLedgerReturnsNotApplied(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(NewGormStore(db))

	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions(empty) err = %v, want nil empty", err)
	}
	if len(applied) != 0 {
		t.Fatalf("AppliedVersions(empty) = %v, want empty", applied)
	}

	rolled, err := svc.RollbackLast(ctx, testMigrations)
	if Code(err) != Code(ErrNotApplied) {
		t.Fatalf("RollbackLast(empty) code = %q, want %q (err=%v)", Code(err), Code(ErrNotApplied), err)
	}
	if rolled.Version != 0 {
		t.Fatalf("RollbackLast(empty) returned %+v, want zero Migration", rolled)
	}
	if tableCount(t, db) != 0 {
		t.Fatalf("RollbackLast(empty) created tables: %d, want 0", tableCount(t, db))
	}
}

// TestDuplicateVersionRejected verifies a list with a duplicate version is
// rejected before any write.
func TestDuplicateVersionRejected(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(NewGormStore(db))

	_, err := svc.Up(ctx, []Migration{
		{Version: 1, Name: "a", Up: []string{`CREATE TABLE IF NOT EXISTS a (id INTEGER PRIMARY KEY)`}},
		{Version: 1, Name: "b", Up: []string{`CREATE TABLE IF NOT EXISTS b (id INTEGER PRIMARY KEY)`}},
	})
	if Code(err) != Code(ErrDuplicateVersion) {
		t.Fatalf("Up(duplicate) code = %q, want %q (err=%v)", Code(err), Code(ErrDuplicateVersion), err)
	}
	if tableCount(t, db) != 0 {
		t.Fatalf("duplicate list touched storage: tables = %d, want 0", tableCount(t, db))
	}
}

// TestOutOfOrderGapFillRejected verifies a pending version below the applied
// head is rejected (never gap-filled backwards).
func TestOutOfOrderGapFillRejected(t *testing.T) {
	ctx := context.Background()
	svc := New(NewGormStore(openTestDB(t)))

	// Apply versions 1 and 3, deliberately leaving version 2 out.
	if _, err := svc.Up(ctx, []Migration{
		{Version: 1, Name: "one", Up: []string{`CREATE TABLE IF NOT EXISTS one (id INTEGER PRIMARY KEY)`}},
		{Version: 3, Name: "three", Up: []string{`CREATE TABLE IF NOT EXISTS three (id INTEGER PRIMARY KEY)`}},
	}); err != nil {
		t.Fatalf("Up([1 3]): %v", err)
	}

	// Now try to back-fill version 2 below the applied head 3.
	n, err := svc.Up(ctx, []Migration{
		{Version: 1, Name: "one", Up: []string{`CREATE TABLE IF NOT EXISTS one (id INTEGER PRIMARY KEY)`}},
		{Version: 2, Name: "two", Up: []string{`CREATE TABLE IF NOT EXISTS two (id INTEGER PRIMARY KEY)`}},
		{Version: 3, Name: "three", Up: []string{`CREATE TABLE IF NOT EXISTS three (id INTEGER PRIMARY KEY)`}},
	})
	if Code(err) != Code(ErrOutOfOrder) {
		t.Fatalf("Up(back-fill) code = %q, want %q (err=%v)", Code(err), Code(ErrOutOfOrder), err)
	}
	if n != 0 {
		t.Fatalf("out-of-order Up applied = %d, want 0", n)
	}

	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 2 || applied[0] != 1 || applied[1] != 3 {
		t.Fatalf("applied versions after rejection = %v, want [1 3]", applied)
	}
}
