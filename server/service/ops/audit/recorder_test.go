package audit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func newTestRecorder(t *testing.T) (*Recorder, *MemoryStore, *MemoryConfigStore) {
	t.Helper()
	store := NewMemoryStore()
	config := NewMemoryConfigStore()
	rec := NewRecorder(config, store, WithRecorderClock(func() time.Time {
		return time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	}))
	return rec, store, config
}

func enableAudit(config *MemoryConfigStore) {
	config.Seed(SecurityScope, KeyAdminAuditEnabled, true)
}

func adminReq() RecordRequest {
	return RecordRequest{
		Admin:      &AdminIdentity{ID: 7, Username: "alice"},
		Method:     "POST",
		Controller: "Vod",
		Action:     "update",
		Body:       map[string]any{"name": "x"},
		ClientIP:   "203.0.113.77",
		UserAgent:  "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
		HTTPStatus: 200,
	}
}

func TestRecordSkipsUnidentifiedAdmin(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	ctx := context.Background()

	req := adminReq()
	req.Admin = nil
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest(nil admin): %v", err)
	}
	if rows, _, _ := store.List(ctx, ListFilter{}, 1, 100); len(rows) != 0 {
		t.Fatalf("rows = %d, want 0 (unidentified admin never recorded)", len(rows))
	}
}

func TestRecordSuccess(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	ctx := context.Background()

	req := adminReq()
	req.HTTPStatus = 200
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	rows, _, _ := store.List(ctx, ListFilter{}, 1, 100)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.AdminID != 7 || row.AdminUsername != "alice" {
		t.Errorf("admin snapshot = (%d, %q), want (7, alice)", row.AdminID, row.AdminUsername)
	}
	if row.Action != "Vod/update" {
		t.Errorf("action = %q, want Vod/update", row.Action)
	}
	if row.Success != 1 {
		t.Errorf("success = %d, want 1", row.Success)
	}
	if row.ErrorCode != nil {
		t.Errorf("error_code = %v, want nil", row.ErrorCode)
	}
	if row.CreatedAt != "2026-06-01 10:00:00" {
		t.Errorf("created_at = %q", row.CreatedAt)
	}
}

func TestRecordFailureErrorCode(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	ctx := context.Background()

	req := adminReq()
	req.HTTPStatus = 422
	req.ResponseBody = []byte(`{"status":"error","error":"validation_failed","message":"x"}`)
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	rows, _, _ := store.List(ctx, ListFilter{}, 1, 100)
	if rows[0].Success != 0 {
		t.Errorf("success = %d, want 0", rows[0].Success)
	}
	if rows[0].ErrorCode == nil || *rows[0].ErrorCode != "validation_failed" {
		t.Errorf("error_code = %v, want validation_failed", rows[0].ErrorCode)
	}
}

func TestRecordFailureWithoutErrorField(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	ctx := context.Background()

	req := adminReq()
	req.HTTPStatus = 500
	req.ResponseBody = []byte(`{"status":"error"}`) // no `error` field
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	rows, _, _ := store.List(ctx, ListFilter{}, 1, 100)
	if rows[0].ErrorCode != nil {
		t.Errorf("error_code = %v, want nil", rows[0].ErrorCode)
	}
}

func TestRecordTargetMidRidPriority(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	ctx := context.Background()

	req := adminReq()
	req.Body = map[string]any{"mid": float64(2), "rid": float64(15)}
	route := int64(999)
	req.RouteID = &route
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	rows, _, _ := store.List(ctx, ListFilter{}, 1, 100)
	row := rows[0]
	if row.TargetMID == nil || *row.TargetMID != 2 || row.TargetRID == nil || *row.TargetRID != 15 {
		t.Errorf("target = (mid=%v, rid=%v), want (2, 15)", row.TargetMID, row.TargetRID)
	}
	if row.TargetResource != nil || row.TargetID != nil {
		t.Errorf("resource/id must be nil when mid/rid present: (%v, %v)", row.TargetResource, row.TargetID)
	}
}

func TestRecordTargetFallbackToControllerAndRoute(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	ctx := context.Background()

	req := adminReq()
	route := int64(42)
	req.RouteID = &route
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	rows, _, _ := store.List(ctx, ListFilter{}, 1, 100)
	row := rows[0]
	if row.TargetMID != nil || row.TargetRID != nil {
		t.Errorf("mid/rid must be nil: (%v, %v)", row.TargetMID, row.TargetRID)
	}
	if row.TargetResource == nil || *row.TargetResource != "Vod" {
		t.Errorf("target_resource = %v, want Vod", row.TargetResource)
	}
	if row.TargetID == nil || *row.TargetID != 42 {
		t.Errorf("target_id = %v, want 42", row.TargetID)
	}
}

func TestRecordTargetEmptyStringsFallback(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	ctx := context.Background()

	req := adminReq()
	req.Body = map[string]any{"mid": "", "rid": ""}
	route := int64(7)
	req.RouteID = &route
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	rows, _, _ := store.List(ctx, ListFilter{}, 1, 100)
	row := rows[0]
	if row.TargetMID != nil || row.TargetRID != nil {
		t.Errorf("empty-string mid/rid must not be treated as valid: (%v, %v)", row.TargetMID, row.TargetRID)
	}
	if row.TargetID == nil || *row.TargetID != 7 {
		t.Errorf("target_id = %v, want 7", row.TargetID)
	}
}

func TestRecordIPTruncatedAndUACategory(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	ctx := context.Background()

	req := adminReq()
	req.ClientIP = "203.0.113.199"
	req.UserAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0) Mobile"
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	rows, _, _ := store.List(ctx, ListFilter{}, 1, 100)
	if rows[0].IPTruncated != "203.0.113.0" {
		t.Errorf("ip_truncated = %q, want 203.0.113.0", rows[0].IPTruncated)
	}
	if rows[0].UACategory != "mobile" {
		t.Errorf("ua_category = %q, want mobile", rows[0].UACategory)
	}
}

func TestShouldRecordSwitches(t *testing.T) {
	rec, _, config := newTestRecorder(t)
	ctx := context.Background()

	// Factory default: master switch off.
	if ok, _ := rec.ShouldRecord(ctx, "POST", "Vod"); ok {
		t.Fatal("ShouldRecord(POST) with switch off = true")
	}

	enableAudit(config)
	if ok, _ := rec.ShouldRecord(ctx, "POST", "Vod"); !ok {
		t.Fatal("ShouldRecord(POST) with switch on = false")
	}
	if ok, _ := rec.ShouldRecord(ctx, "GET", "Vod"); ok {
		t.Fatal("ShouldRecord(GET) without admin_audit_get = true")
	}

	config.Seed(SecurityScope, KeyAdminAuditGet, true)
	if ok, _ := rec.ShouldRecord(ctx, "GET", "Vod"); !ok {
		t.Fatal("ShouldRecord(GET) with admin_audit_get = false")
	}
	if ok, _ := rec.ShouldRecord(ctx, "GET", "Audit"); ok {
		t.Fatal("ShouldRecord(GET, Audit controller) must skip the audit page itself")
	}
}

func TestRecordEncryptStoresMACENC1AndPersistsSecret(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	config.Seed(SecurityScope, KeyAdminAuditEncrypt, true)
	ctx := context.Background()

	req := adminReq()
	req.Body = map[string]any{"lang": "zh-Hant"}
	if err := rec.RecordFromRequest(ctx, req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	rows, _, _ := store.List(ctx, ListFilter{}, 1, 100)
	raw := rows[0].RequestSummary
	if !json.Valid([]byte(raw)) {
		t.Fatalf("request_summary is not valid JSON: %q", raw)
	}
	var decoded string
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("request_summary is not a JSON string: %v", err)
	}
	if !IsEncrypted(decoded) {
		t.Fatalf("request_summary not encrypted: %q", decoded)
	}
	if strings.Contains(raw, "zh-Hant") {
		t.Fatalf("request_summary leaked plaintext: %q", raw)
	}

	secret, ok := config.Get(SecurityScope, KeyAdminAuditCryptoSecret)
	if !ok || secret == "" {
		t.Fatal("auto-generated crypto secret was not persisted")
	}
}
