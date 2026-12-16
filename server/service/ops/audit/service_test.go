package audit

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func newTestService(t *testing.T) (*Service, *MemoryStore, *MemoryConfigStore) {
	t.Helper()
	store := NewMemoryStore()
	config := NewMemoryConfigStore()
	return NewService(config, store), store, config
}

func seedAuditRow(store *MemoryStore, row Row) {
	_ = store.Insert(context.Background(), &row)
}

func strPtr(s string) *string { return &s }

func TestListFilters(t *testing.T) {
	svc, store, _ := newTestService(t)
	ctx := context.Background()

	seedAuditRow(store, Row{
		AdminID: 501, AdminUsername: "a501", Action: "Vod/update", Success: 1,
		TargetResource: strPtr("Vod"), RequestSummary: `{"name":"x"}`, CreatedAt: "2026-06-01 10:00:00",
	})
	seedAuditRow(store, Row{
		AdminID: 502, AdminUsername: "a502", Action: "Type/store", Success: 0,
		ErrorCode: strPtr("forbidden"), TargetResource: strPtr("Type"),
		RequestSummary: `{"name":"y"}`, CreatedAt: "2026-06-02 10:00:00",
	})

	byAdmin, err := svc.List(ctx, ListFilter{AdminID: ptrUint(501)}, 1, 100)
	if err != nil || len(byAdmin.Items) != 1 || byAdmin.Items[0].AdminID != 501 {
		t.Fatalf("filter admin_id: %+v err=%v", byAdmin, err)
	}

	byAction, err := svc.List(ctx, ListFilter{Action: strPtr("Type/store")}, 1, 100)
	if err != nil || len(byAction.Items) != 1 || byAction.Items[0].AdminID != 502 {
		t.Fatalf("filter action: %+v err=%v", byAction, err)
	}

	fail := false
	bySuccess, err := svc.List(ctx, ListFilter{Success: &fail}, 1, 100)
	if err != nil || len(bySuccess.Items) != 1 || bySuccess.Items[0].Success {
		t.Fatalf("filter success=0: %+v err=%v", bySuccess, err)
	}

	byResource, err := svc.List(ctx, ListFilter{TargetResource: strPtr("Vod")}, 1, 100)
	if err != nil || len(byResource.Items) != 1 || byResource.Items[0].Action != "Vod/update" {
		t.Fatalf("filter target_resource: %+v err=%v", byResource, err)
	}

	byRange, err := svc.List(ctx, ListFilter{From: strPtr("2026-06-02"), To: strPtr("2026-06-03")}, 1, 100)
	if err != nil || len(byRange.Items) != 1 || byRange.Items[0].AdminID != 502 {
		t.Fatalf("filter from/to: %+v err=%v", byRange, err)
	}

	// keyword matches admin_username (case-insensitive).
	byKeyword, err := svc.List(ctx, ListFilter{Keyword: strPtr("A501")}, 1, 100)
	if err != nil || len(byKeyword.Items) != 1 || byKeyword.Items[0].AdminID != 501 {
		t.Fatalf("filter keyword: %+v err=%v", byKeyword, err)
	}
}

func TestListAdminIDZeroSystem(t *testing.T) {
	svc, store, _ := newTestService(t)
	ctx := context.Background()

	seedAuditRow(store, Row{AdminID: 0, AdminUsername: "system", Action: "audit:prune", Success: 1, CreatedAt: "2026-06-01 00:00:00"})
	seedAuditRow(store, Row{AdminID: 9, AdminUsername: "human", Action: "Vod/update", Success: 1, CreatedAt: "2026-06-01 00:00:00"})

	res, err := svc.List(ctx, ListFilter{AdminID: ptrUint(0)}, 1, 100)
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("admin_id=0 filter: %+v err=%v", res, err)
	}
	if res.Items[0].AdminUsername != "system" || res.Items[0].Action != "audit:prune" {
		t.Fatalf("admin_id=0 row = %+v", res.Items[0])
	}
}

func TestShowFoundAndNotFound(t *testing.T) {
	svc, store, _ := newTestService(t)
	ctx := context.Background()

	seedAuditRow(store, Row{
		AdminID: 1, AdminUsername: "a", Action: "Vod/update", Success: 1,
		RequestSummary: `{"password":"********"}`, CreatedAt: "2026-06-01 00:00:00",
	})

	got, err := svc.Show(ctx, 1)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if got.Action != "Vod/update" || !got.Success {
		t.Fatalf("Show = %+v", got)
	}
	m, ok := got.RequestSummary.(map[string]any)
	if !ok || m["password"] != SecretMask {
		t.Fatalf("request_summary = %v", got.RequestSummary)
	}

	if _, err := svc.Show(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Show(unknown) err = %v, want ErrNotFound", err)
	}
}

func TestShowDecryptsEncryptedSummary(t *testing.T) {
	svc, store, config := newTestService(t)
	ctx := context.Background()
	config.Seed(SecurityScope, KeyAdminAuditCryptoSecret, "k123")

	plain, _ := json.Marshal(map[string]string{"lang": "zh-Hant"})
	encrypted := Encrypt(string(plain), "k123")
	stored, _ := json.Marshal(encrypted)

	seedAuditRow(store, Row{
		AdminID: 1, AdminUsername: "a", Action: "Vod/update", Success: 1,
		RequestSummary: string(stored), CreatedAt: "2026-06-01 00:00:00",
	})

	got, err := svc.Show(ctx, 1)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if got.RequestSummaryEncrypted {
		t.Fatal("request_summary_encrypted = true, want false")
	}
	m, ok := got.RequestSummary.(map[string]any)
	if !ok || m["lang"] != "zh-Hant" {
		t.Fatalf("decrypted summary = %v", got.RequestSummary)
	}

	// Rotate the secret: the old ciphertext no longer decrypts.
	config.Seed(SecurityScope, KeyAdminAuditCryptoSecret, "rotated")
	got, err = svc.Show(ctx, 1)
	if err != nil {
		t.Fatalf("Show after rotation: %v", err)
	}
	if !got.RequestSummaryEncrypted {
		t.Fatal("request_summary_encrypted = false, want true after rotation")
	}
	if got.RequestSummary != nil {
		t.Fatalf("request_summary after rotation = %v, want nil", got.RequestSummary)
	}
}

func ptrUint(v uint64) *uint64 { return &v }
