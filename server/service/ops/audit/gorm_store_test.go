package audit

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the Go admin_audit DDL (service/schema/adminbootstrap, structurally
// identical to v11 20260921000101_create_admin_audit_table.php). SQLite has no
// JSON type, so request_summary is TEXT here — the raw-SQL Insert/Scan path is
// what is under test; the real MySQL JSON column coerces the same string to a
// JSON object or JSON string.
var schemaDDL = []string{
	`CREATE TABLE admin_audit (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		admin_id INTEGER NOT NULL DEFAULT 0,
		admin_username TEXT NOT NULL DEFAULT '',
		action TEXT NOT NULL DEFAULT '',
		target_mid INTEGER,
		target_rid INTEGER,
		target_resource TEXT,
		target_id INTEGER,
		request_summary TEXT,
		success INTEGER NOT NULL DEFAULT 1,
		error_code TEXT,
		ip_truncated TEXT NOT NULL DEFAULT '',
		ua_category TEXT NOT NULL DEFAULT 'unknown',
		created_at TEXT NOT NULL
	)`,
	`CREATE INDEX idx_created_at ON admin_audit (created_at)`,
	`CREATE INDEX idx_admin_id ON admin_audit (admin_id)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "audit.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	row := &Row{
		AdminID: 5, AdminUsername: "alice", Action: "Vod/update", Success: 1,
		RequestSummary: `{"name":"x"}`, IPTruncated: "203.0.113.0",
		UACategory: "desktop", CreatedAt: "2026-06-01 10:00:00",
	}
	if err := s.Insert(ctx, row); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	// Insert does not set ID (the DB owns it); FindByID round-trips.
	got, err := s.FindByID(ctx, 1)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got.Action != "Vod/update" || got.Success != 1 {
		t.Fatalf("FindByID = %+v", got)
	}
	if got.RequestSummary != `{"name":"x"}` {
		t.Fatalf("request_summary = %q, want `{\"name\":\"x\"}`", got.RequestSummary)
	}

	if _, err := s.FindByID(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindByID(unknown) err = %v, want ErrNotFound", err)
	}
}

func TestGormStoreListFiltersAndPagination(t *testing.T) {
	db := openTestDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	seed := []*Row{
		{AdminID: 501, AdminUsername: "a501", Action: "Vod/update", Success: 1, TargetResource: strPtr("Vod"), RequestSummary: `{}`, CreatedAt: "2026-06-01 10:00:00"},
		{AdminID: 502, AdminUsername: "a502", Action: "Type/store", Success: 0, ErrorCode: strPtr("forbidden"), TargetResource: strPtr("Type"), RequestSummary: `{}`, CreatedAt: "2026-06-02 10:00:00"},
		{AdminID: 0, AdminUsername: "system", Action: "audit:prune", Success: 1, RequestSummary: `{}`, CreatedAt: "2026-06-03 10:00:00"},
	}
	for _, r := range seed {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}

	// No filter: 3 rows, id desc.
	rows, total, err := s.List(ctx, ListFilter{}, 1, 100)
	if err != nil || total != 3 || len(rows) != 3 {
		t.Fatalf("List all = (%d, %d) err=%v", total, len(rows), err)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i-1].ID <= rows[i].ID {
			t.Fatalf("not ordered id desc: %+v", rows)
		}
	}

	fail := false
	rows, total, err = s.List(ctx, ListFilter{Success: &fail}, 1, 100)
	if err != nil || total != 1 || rows[0].AdminID != 502 {
		t.Fatalf("List(success=0) = (%d, %+v) err=%v", total, rows, err)
	}

	rows, total, err = s.List(ctx, ListFilter{AdminID: ptrUint(0)}, 1, 100)
	if err != nil || total != 1 || rows[0].Action != "audit:prune" {
		t.Fatalf("List(admin_id=0) = (%d, %+v) err=%v", total, rows, err)
	}

	rows, total, err = s.List(ctx, ListFilter{From: strPtr("2026-06-02")}, 1, 100)
	if err != nil || total != 2 {
		t.Fatalf("List(from) = (%d, %+v) err=%v", total, rows, err)
	}

	// Pagination: page 2, size 1 → the middle id.
	rows, total, err = s.List(ctx, ListFilter{}, 2, 1)
	if err != nil || total != 3 || len(rows) != 1 {
		t.Fatalf("List(page2) = (%d, %d) err=%v", total, len(rows), err)
	}
	if rows[0].AdminID != 502 {
		t.Fatalf("List(page2) first = %+v, want admin 502", rows[0])
	}
}

func TestGormStoreKeywordLiteralMatch(t *testing.T) {
	db := openTestDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	seed := []*Row{
		{AdminID: 1, AdminUsername: "foo100", Action: "Vod/update", Success: 1, RequestSummary: `{}`, CreatedAt: "2026-06-01 10:00:00"},
		{AdminID: 2, AdminUsername: "foo1%bar", Action: "Vod/update", Success: 1, RequestSummary: `{}`, CreatedAt: "2026-06-01 10:00:00"},
	}
	for _, r := range seed {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}

	// Keyword "1%" must match only the literal "1%" username, not "100".
	rows, total, err := s.List(ctx, ListFilter{Keyword: strPtr("1%")}, 1, 100)
	if err != nil || total != 1 {
		t.Fatalf("List(keyword=1%%) = (%d, %+v) err=%v", total, rows, err)
	}
	if rows[0].AdminUsername != "foo1%bar" {
		t.Fatalf("keyword literal match = %+v, want foo1%%bar", rows[0])
	}
}

func TestGormStoreEndToEndRecordListShow(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	config := NewMemoryConfigStore()
	config.Seed(SecurityScope, KeyAdminAuditEnabled, true)
	config.Seed(SecurityScope, KeyAdminAuditEncrypt, true)

	rec := NewRecorder(config, store, WithRecorderClock(func() time.Time {
		return time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	}))
	svc := NewService(config, store)
	ctx := context.Background()

	req := RecordRequest{
		Admin:      &AdminIdentity{ID: 7, Username: "alice"},
		Method:     "POST",
		Controller: "Vod",
		Action:     "update",
		Body:       map[string]any{"name": "x", "password": "plain"},
		ClientIP:   "203.0.113.77",
		UserAgent:  "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0) Mobile",
		HTTPStatus: 200,
	}
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	list, err := svc.List(ctx, ListFilter{}, 1, 100)
	if err != nil || list.Total != 1 {
		t.Fatalf("List = (%d, %+v) err=%v", list.Total, list, err)
	}
	entry := list.Items[0]
	if entry.Action != "Vod/update" || !entry.Success {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.IPTruncated != "203.0.113.0" || entry.UACategory != "mobile" {
		t.Fatalf("ip/ua = (%q, %q)", entry.IPTruncated, entry.UACategory)
	}
	m, ok := entry.RequestSummary.(map[string]any)
	if !ok || m["name"] != "x" || m["password"] != SecretMask {
		t.Fatalf("decrypted summary = %v", entry.RequestSummary)
	}
	if entry.RequestSummaryEncrypted {
		t.Fatal("request_summary_encrypted = true, want false")
	}

	if _, err := svc.Show(ctx, int64(entry.ID)); err != nil {
		t.Fatalf("Show: %v", err)
	}
}
