package ipblock

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 `ip_block` shape (20260921000402_create_ip_block_table.php):
// a persistent audit record with revoked_at/revoked_by soft-delete and an
// expires_at datetime, no unique index on ip_or_cidr (multiple historical rows
// are allowed).
var schemaDDL = []string{
	`CREATE TABLE ip_block (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		ip_or_cidr TEXT NOT NULL,
		reason TEXT NOT NULL,
		source TEXT NOT NULL,
		created_by TEXT NOT NULL DEFAULT 'system',
		expires_at TEXT NOT NULL,
		revoked_at TEXT,
		revoked_by TEXT,
		created_at TEXT NOT NULL
	)`,
	`CREATE INDEX idx_ip_or_cidr ON ip_block (ip_or_cidr)`,
	`CREATE INDEX idx_expires_at ON ip_block (expires_at)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ipblock.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func TestGormStoreInsertAndFind(t *testing.T) {
	db := openTestDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	row := &BlockRow{
		IPOrCIDR: "203.0.113.5", Reason: "r", Source: SourceManual, CreatedBy: "t",
		ExpiresAt: "2026-09-21 11:00:00", CreatedAt: "2026-09-21 10:00:00",
	}
	if err := s.Insert(ctx, row); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if row.ID == 0 {
		t.Fatal("Insert did not set ID")
	}

	got, err := s.FindByID(ctx, row.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got.IPOrCIDR != "203.0.113.5" || got.Source != SourceManual {
		t.Fatalf("FindByID = %+v", got)
	}

	if _, err := s.FindByID(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindByID(unknown) err = %v, want ErrNotFound", err)
	}
}

func TestGormStoreFindActiveByTarget(t *testing.T) {
	db := openTestDB(t)
	s := NewGormStore(db)
	ctx := context.Background()
	now := "2026-09-21 10:00:00"

	active := &BlockRow{
		IPOrCIDR: "203.0.113.5", Reason: "a", Source: SourceManual, CreatedBy: "t",
		ExpiresAt: "2026-09-21 11:00:00", CreatedAt: now,
	}
	expired := &BlockRow{
		IPOrCIDR: "203.0.113.5", Reason: "e", Source: SourceManual, CreatedBy: "t",
		ExpiresAt: "2026-09-21 09:00:00", CreatedAt: now,
	}
	revokedAt := "2026-09-21 10:30:00"
	revoked := &BlockRow{
		IPOrCIDR: "203.0.113.5", Reason: "rv", Source: SourceManual, CreatedBy: "t",
		ExpiresAt: "2026-09-21 11:00:00", CreatedAt: now, RevokedAt: &revokedAt,
	}
	for _, r := range []*BlockRow{expired, revoked, active} {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}

	got, err := s.FindActiveByTarget(ctx, "203.0.113.5", SourceManual, now)
	if err != nil {
		t.Fatalf("FindActiveByTarget: %v", err)
	}
	if got == nil || got.ID != active.ID {
		t.Fatalf("FindActiveByTarget = %+v, want active id %d", got, active.ID)
	}

	// Different source → no match.
	got, err = s.FindActiveByTarget(ctx, "203.0.113.5", SourceAuto, now)
	if err != nil {
		t.Fatalf("FindActiveByTarget(auto): %v", err)
	}
	if got != nil {
		t.Fatalf("FindActiveByTarget(auto) = %+v, want nil", got)
	}
}

func TestGormStoreMarkRevokedAndActiveTargetIDs(t *testing.T) {
	db := openTestDB(t)
	s := NewGormStore(db)
	ctx := context.Background()
	now := "2026-09-21 10:00:00"

	m1 := &BlockRow{
		IPOrCIDR: "203.0.113.5", Reason: "a", Source: SourceManual, CreatedBy: "t",
		ExpiresAt: "2026-09-21 11:00:00", CreatedAt: now,
	}
	auto := &BlockRow{
		IPOrCIDR: "203.0.113.5", Reason: "auto", Source: SourceAuto, CreatedBy: "system",
		ExpiresAt: "2026-09-21 11:00:00", CreatedAt: now,
	}
	for _, r := range []*BlockRow{m1, auto} {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}

	// ActiveTargetIDs only returns manual rows.
	ids, err := s.ActiveTargetIDs(ctx, "203.0.113.5", now)
	if err != nil {
		t.Fatalf("ActiveTargetIDs: %v", err)
	}
	if len(ids) != 1 || ids[0] != m1.ID {
		t.Fatalf("ActiveTargetIDs = %v, want [%d]", ids, m1.ID)
	}

	if err := s.MarkRevoked(ctx, m1.ID, "2026-09-21 10:30:00", "reviewer"); err != nil {
		t.Fatalf("MarkRevoked: %v", err)
	}
	ids, err = s.ActiveTargetIDs(ctx, "203.0.113.5", now)
	if err != nil {
		t.Fatalf("ActiveTargetIDs after revoke: %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("ActiveTargetIDs after revoke = %v, want empty", ids)
	}
}

func TestGormStoreList(t *testing.T) {
	db := openTestDB(t)
	s := NewGormStore(db)
	ctx := context.Background()
	now := "2026-09-21 10:00:00"

	seed := []*BlockRow{
		{IPOrCIDR: "198.51.100.1", Reason: "a", Source: SourceManual, CreatedBy: "t", ExpiresAt: "2026-09-21 11:00:00", CreatedAt: now},
		{IPOrCIDR: "198.51.100.2", Reason: "b", Source: SourceManual, CreatedBy: "t", ExpiresAt: "2026-09-21 11:00:00", CreatedAt: now},
		{IPOrCIDR: "198.51.100.3", Reason: "c", Source: SourceAuto, CreatedBy: "system", ExpiresAt: "2026-09-21 09:00:00", CreatedAt: now},
	}
	for _, r := range seed {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}

	// No filter.
	rows, total, err := s.List(ctx, ListFilter{}, now, 1, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 3 || len(rows) != 3 {
		t.Fatalf("List total=%d len=%d, want 3/3", total, len(rows))
	}
	for i := 1; i < len(rows); i++ {
		if rows[i-1].ID <= rows[i].ID {
			t.Fatalf("not ordered id desc")
		}
	}

	// Active filter.
	active := true
	rows, total, err = s.List(ctx, ListFilter{Active: &active}, now, 1, 100)
	if err != nil {
		t.Fatalf("List(active): %v", err)
	}
	if total != 2 {
		t.Fatalf("List(active) total = %d, want 2", total)
	}

	// Inactive filter (expired).
	inactive := false
	rows, total, err = s.List(ctx, ListFilter{Active: &inactive}, now, 1, 100)
	if err != nil {
		t.Fatalf("List(inactive): %v", err)
	}
	if total != 1 || rows[0].IPOrCIDR != "198.51.100.3" {
		t.Fatalf("List(inactive) = %+v total=%d, want the expired row", rows, total)
	}

	// Pagination page 2 size 1.
	rows, total, err = s.List(ctx, ListFilter{}, now, 2, 1)
	if err != nil {
		t.Fatalf("List(page2): %v", err)
	}
	if total != 3 || len(rows) != 1 {
		t.Fatalf("List(page2) total=%d len=%d, want 3/1", total, len(rows))
	}
}
