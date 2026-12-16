package audit

import (
	"context"
	"testing"
)

// TestD15 is the domain-15 entry for this slice. It groups the v11 audit
// acceptance (cases.tsv TestD15/G06, 15-ops.md:108) under a stable sub-test name
// so `go test -run '^TestD15$'` selects the cases instead of silently matching
// zero tests. The G06 sub-cases cover the observable write path — an admin POST
// to a write endpoint appears in the audit list with action=<controller>/<action>,
// success by http status, truncated IP and masked sensitive params — plus the
// two negative gates: GET is not recorded by default and an unidentified admin
// (401) is never recorded.
func TestD15(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("admin_post_write_endpoint_recorded", testG06AdminWriteObservable)
		t.Run("get_request_not_recorded_by_default", testG06GetNotRecorded)
		t.Run("unidentified_admin_401_not_recorded", testG06UnidentifiedAdminNotRecorded)
	})
}

// testG06AdminWriteObservable is the G06 positive acceptance: an identified
// admin POSTing a write endpoint (here the recorder is driven directly, the
// HTTP route wiring is out of scope) produces exactly one audit row whose
// action is <controller>/<action>, success reflects http status < 400, the IP
// is truncated and sensitive request params are masked in request_summary.
func testG06AdminWriteObservable(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)
	svc := NewService(config, store)

	req := RecordRequest{
		Admin:      &AdminIdentity{ID: 7, Username: "alice"},
		Method:     "POST",
		Controller: "Vod",
		Action:     "update",
		Body:       map[string]any{"name": "ok", "password": "super-secret"},
		ClientIP:   "203.0.113.199",
		UserAgent:  "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
		HTTPStatus: 200,
	}
	if err := rec.RecordFromRequest(context.Background(), req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	list, err := svc.List(context.Background(), ListFilter{}, 1, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Total != 1 || len(list.Items) != 1 {
		t.Fatalf("audit list = %d rows, want exactly 1", list.Total)
	}
	entry := list.Items[0]
	if entry.Action != "Vod/update" {
		t.Errorf("action = %q, want Vod/update", entry.Action)
	}
	if !entry.Success {
		t.Errorf("success = %v, want true (http 200 < 400)", entry.Success)
	}
	if entry.IPTruncated != "203.0.113.0" {
		t.Errorf("ip_truncated = %q, want 203.0.113.0", entry.IPTruncated)
	}
	m, ok := entry.RequestSummary.(map[string]any)
	if !ok {
		t.Fatalf("request_summary not an object: %v", entry.RequestSummary)
	}
	if m["name"] != "ok" {
		t.Errorf("summary[name] = %v, want ok", m["name"])
	}
	if m["password"] != SecretMask {
		t.Errorf("summary[password] = %v, want %q", m["password"], SecretMask)
	}
}

// testG06GetNotRecorded is the negative gate: with the master switch on but
// admin_audit_get off (factory default), a GET request is not recorded.
func testG06GetNotRecorded(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)

	ok, err := rec.ShouldRecord(context.Background(), "GET", "Vod")
	if err != nil {
		t.Fatalf("ShouldRecord: %v", err)
	}
	if ok {
		t.Fatal("ShouldRecord(GET) without admin_audit_get = true")
	}

	// The middleware only records when ShouldRecord approves; a GET that is not
	// approved must never reach RecordFromRequest, so zero rows are written.
	if ok {
		req := RecordRequest{
			Admin:      &AdminIdentity{ID: 7, Username: "alice"},
			Method:     "GET",
			Controller: "Vod",
			Action:     "index",
			Query:      map[string]any{"page": float64(1)},
			HTTPStatus: 200,
		}
		if err := rec.RecordFromRequest(context.Background(), req); err != nil {
			t.Fatalf("RecordFromRequest(GET): %v", err)
		}
	}
	if rows, _, _ := store.List(context.Background(), ListFilter{}, 1, 100); len(rows) != 0 {
		t.Fatalf("GET recorded %d rows, want 0 (default: GET not logged)", len(rows))
	}
}

// testG06UnidentifiedAdminNotRecorded is the negative gate: an unidentified
// admin (the 401 path) is never recorded, even for a logged method.
func testG06UnidentifiedAdminNotRecorded(t *testing.T) {
	rec, store, config := newTestRecorder(t)
	enableAudit(config)

	req := RecordRequest{
		Admin:      nil,
		Method:     "POST",
		Controller: "Vod",
		Action:     "update",
		Body:       map[string]any{"name": "x"},
		HTTPStatus: 401,
	}
	if err := rec.RecordFromRequest(context.Background(), req); err != nil {
		t.Fatalf("RecordFromRequest(nil admin): %v", err)
	}
	if rows, _, _ := store.List(context.Background(), ListFilter{}, 1, 100); len(rows) != 0 {
		t.Fatalf("unidentified admin recorded %d rows, want 0", len(rows))
	}
}
