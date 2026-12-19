package update

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// These tests lock the rework fixes from the S11602 review (P1/P2): the
// exported UpdateTaskService contract, the always-queued create path, the
// cancel_requested→cancelled acknowledgment, per-admin manual quota, stable
// 21600 s freshness, and the strict trust/manifest type checks.

// TestCreateTaskAlwaysQueued locks P1-2: the Web side only creates a task row,
// and its status is always queued — never accepted from the caller.
func TestCreateTaskAlwaysQueued(t *testing.T) {
	svc, store, now := newTaskSvc(t)
	ctx := context.Background()

	task, err := svc.CreateTask(ctx, validTaskCreate(*now))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if task.Status != statusQueued {
		t.Fatalf("expected created task status queued, got %q", task.Status)
	}
	got, err := store.GetTask(ctx, task.TaskID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if got.Status != statusQueued {
		t.Fatalf("expected persisted status queued, got %q", got.Status)
	}
}

// TestUpdateTaskServiceSymbolExported locks P1-1: the required exported type
// UpdateTaskService and constructor NewUpdateTaskService exist and are usable.
func TestUpdateTaskServiceSymbolExported(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	audit := NewAuditService(store)
	state := NewStateService(store, audit)

	var svc *UpdateTaskService = NewUpdateTaskService(store, state, audit)
	if svc == nil {
		t.Fatalf("NewUpdateTaskService returned nil")
	}
	// The fixed action set is reachable through the exported type.
	if _, err := svc.State(context.Background()); err != nil {
		t.Fatalf("State: %v", err)
	}
}

// TestTaskAcknowledgeCancel locks the cancel_requested→cancelled transition.
func TestTaskAcknowledgeCancel(t *testing.T) {
	svc, store, now := newTaskSvc(t)
	ctx := context.Background()

	q := validTaskCreate(*now)
	task, err := svc.CreateTask(ctx, q)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.ClaimNext(ctx, "host-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}
	status, err := svc.Cancel(ctx, task.TaskID, "admin:1")
	if err != nil || status != statusCancelRequested {
		t.Fatalf("cancel: status=%q err=%v", status, err)
	}
	if err := svc.AcknowledgeCancel(ctx, task.TaskID, "host-1"); err != nil {
		t.Fatalf("acknowledge cancel: %v", err)
	}
	got, _ := store.GetTask(ctx, task.TaskID)
	if got.Status != statusCancelled {
		t.Fatalf("expected cancelled, got %q", got.Status)
	}
	if got.ErrorCode != CodeCancelled {
		t.Fatalf("expected error_code update_cancelled, got %q", got.ErrorCode)
	}
}

// TestCheckFreshnessStableTTL locks the stable-channel 21600 s freshness with a
// real fetch counter (previously only the TTL constant was asserted).
func TestCheckFreshnessStableTTL(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var calls int
	m := material(t)
	db := openTestDB(t)
	store := NewGormStore(db)
	audit := NewAuditService(store)
	state := NewStateService(store, audit)

	envelope := buildManifestEnvelope(t, m, defaultManifest("stable", 5, "1.1.0", now))
	trustEnv := buildTrustEnvelope(t, m, now, "updates.example.test")
	loader := NewTrustRootLoader(func() ([]byte, error) { return trustEnv, nil }, []string{m.rootID})

	clock := now
	svc := NewCheckService(store, state, CheckServiceConfig{
		Fetcher:        fixedFetcher{envelope: envelope, calls: &calls},
		Trust:          loader,
		Cache:          newMemCache(),
		Config:         CheckConfig{CheckURL: "https://updates.example.test/manifest", Channel: "stable", CheckIntervalMinutes: 360},
		CurrentVersion: "1.0.0",
		RuntimeFacts:   SiteState{PHPVersion: "8.3.0", DB: "mysql", Web: "go"},
		Now:            func() time.Time { return clock },
	})

	if _, err := svc.Check(context.Background(), false); err != nil {
		t.Fatalf("first check: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 fetch, got %d", calls)
	}

	// Within the 21600 s stable TTL: cache hit, no new fetch.
	clock = now.Add(21599 * time.Second)
	if _, err := svc.Check(context.Background(), false); err != nil {
		t.Fatalf("cached check: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected cache hit within stable TTL, got %d fetches", calls)
	}

	// Just past 21600 s: a fresh fetch happens.
	clock = now.Add(21601 * time.Second)
	if _, err := svc.Check(context.Background(), false); err != nil {
		t.Fatalf("third check: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected fresh fetch past stable TTL, got %d fetches", calls)
	}
}

// TestCheckManualPerAdminQuota locks the per-admin manual quota key (previously
// a fixed admin:0 key made every admin share one 3-refresh budget).
func TestCheckManualPerAdminQuota(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	m := material(t)
	db := openTestDB(t)
	store := NewGormStore(db)
	audit := NewAuditService(store)
	state := NewStateService(store, audit)

	envelope := buildManifestEnvelope(t, m, defaultManifest("security", 5, "1.1.0", now))
	trustEnv := buildTrustEnvelope(t, m, now, "updates.example.test")
	loader := NewTrustRootLoader(func() ([]byte, error) { return trustEnv, nil }, []string{m.rootID})

	cache := newMemCache()
	svc := NewCheckService(store, state, CheckServiceConfig{
		Fetcher:        fixedFetcher{envelope: envelope},
		Trust:          loader,
		Cache:          cache,
		Config:         CheckConfig{CheckURL: "https://updates.example.test/manifest", Channel: "security"},
		CurrentVersion: "1.0.0",
		RuntimeFacts:   SiteState{PHPVersion: "8.3.0", DB: "mysql", Web: "go"},
		Now:            func() time.Time { return now },
	})

	// Admin 7 exhausts its own 3-refresh budget.
	for i := 0; i < 3; i++ {
		if _, err := svc.CheckManual(context.Background(), 7); err != nil {
			t.Fatalf("admin 7 manual check %d: %v", i, err)
		}
	}
	if _, err := svc.CheckManual(context.Background(), 7); Code(err) != CodeRateLimited {
		t.Fatalf("expected admin 7 rate_limited, got %v", err)
	}
	// Admin 8 has an independent budget.
	if _, err := svc.CheckManual(context.Background(), 8); err != nil {
		t.Fatalf("admin 8 manual check should not share admin 7 quota: %v", err)
	}
}

// TestTrustRootLoaderRejectsNonBoolEnabled locks the strict `enabled` type.
func TestTrustRootLoaderRejectsNonBoolEnabled(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	env := buildTrustEnvelope(t, m, now, "updates.example.test")

	// Rewrite the envelope with a non-boolean enabled value.
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(env, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	obj["enabled"] = json.RawMessage(`"yes"`)
	rewritten, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	loader := NewTrustRootLoader(func() ([]byte, error) { return rewritten, nil }, []string{m.rootID})
	_, err = loader.Load(t.Context(), now, nil)
	if Code(err) != CodeTrustInvalid {
		t.Fatalf("expected trust_invalid for non-bool enabled, got %v", err)
	}
}

// TestManifestVerifyNotesTypeRejected locks the strict `notes` type.
func TestManifestVerifyNotesTypeRejected(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)

	manifest := defaultManifest("security", 1, "1.1.0", now)
	manifest["notes"] = 123 // non-string / non-null
	env := buildManifestEnvelope(t, m, manifest)

	_, err := NewManifestVerifier(root).Verify(env, "security", testSiteState(), now)
	if Code(err) != CodeManifestInvalid {
		t.Fatalf("expected manifest_invalid for non-string notes, got %v", err)
	}
}

// TestManifestVerifyIllegalPHPConstraintRejected locks the distinction between
// an illegal PHP constraint (update_manifest_invalid) and a legal constraint the
// runtime fails (update_runtime_incompatible).
func TestManifestVerifyIllegalPHPConstraintRejected(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)

	manifest := defaultManifest("security", 1, "1.1.0", now)
	manifest["runtime"] = map[string]any{
		"php": "banana", "db": []any{"mysql"}, "web": []any{"go"},
	}
	env := buildManifestEnvelope(t, m, manifest)

	_, err := NewManifestVerifier(root).Verify(env, "security", testSiteState(), now)
	if Code(err) != CodeManifestInvalid {
		t.Fatalf("expected manifest_invalid for illegal php constraint, got %v", err)
	}
}
