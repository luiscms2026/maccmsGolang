package update

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// newCheckSvc builds a check service over a SQLite store with a synthetic
// trust root, fetcher and cache.
func newCheckSvc(t *testing.T, now time.Time, checkURL string, manifest map[string]any, cfg CheckConfig) (*UpdateCheckService, *GormStore, *memCache) {
	t.Helper()
	m := material(t)
	db := openTestDB(t)
	store := NewGormStore(db)
	audit := NewAuditService(store)
	state := NewStateService(store, audit)

	envelope := buildManifestEnvelope(t, m, manifest)
	trustEnv := buildTrustEnvelope(t, m, now, "updates.example.test")
	loader := NewTrustRootLoader(func() ([]byte, error) { return trustEnv, nil }, []string{m.rootID})
	cache := newMemCache()

	svc := NewCheckService(store, state, CheckServiceConfig{
		Fetcher:        fixedFetcher{envelope: envelope},
		Trust:          loader,
		Cache:          cache,
		Config:         cfg,
		CurrentVersion: "1.0.0",
		SchemaVersion:  0,
		RuntimeFacts:   SiteState{PHPVersion: "8.3.0", DB: "mysql", Web: "go"},
		Now:            func() time.Time { return now },
	})
	return svc, store, cache
}

func TestCheckVerifiesAndWritesSiteState(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	svc, store, _ := newCheckSvc(t, now, "https://updates.example.test/manifest",
		defaultManifest("security", 5, "1.1.0", now),
		CheckConfig{CheckURL: "https://updates.example.test/manifest", Channel: "security"})

	status, err := svc.Check(context.Background(), false)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if status.State != "available" || status.LatestVersion != "1.1.0" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if !status.SignatureVerified {
		t.Fatalf("expected signature verified")
	}

	row, err := store.GetState(context.Background(), "security")
	if err != nil {
		t.Fatalf("get state: %v", err)
	}
	if row.HighestSequence != 5 || row.LatestVersion != "1.1.0" || row.ManifestSHA256 == "" {
		t.Fatalf("unexpected state row: %+v", row)
	}
	// update:check never creates a task or installs an artifact.
	if n := countTasks(t, store.db); n != 0 {
		t.Fatalf("expected no update_task rows, got %d", n)
	}
}

func TestCheckSignatureFailureRejectsWithoutInstall(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	m := material(t)
	db := openTestDB(t)
	store := NewGormStore(db)
	audit := NewAuditService(store)
	state := NewStateService(store, audit)

	// A manifest whose signature is invalid (signed with the wrong key).
	manifest := defaultManifest("security", 5, "1.1.0", now)
	manifestBytes, _ := json.Marshal(manifest)
	env := map[string]any{
		"schema":    "cmsai.update.envelope/1",
		"key_id":    m.manifestID,
		"alg":       "RS256",
		"manifest":  Base64URLEncode(manifestBytes),
		"signature": Base64URLEncode(signRS256(t, m.rootKey, manifestBytes)),
	}
	envBytes, _ := json.Marshal(env)

	trustEnv := buildTrustEnvelope(t, m, now, "updates.example.test")
	loader := NewTrustRootLoader(func() ([]byte, error) { return trustEnv, nil }, []string{m.rootID})

	svc := NewCheckService(store, state, CheckServiceConfig{
		Fetcher:        fixedFetcher{envelope: envBytes},
		Trust:          loader,
		Cache:          newMemCache(),
		Config:         CheckConfig{CheckURL: "https://updates.example.test/manifest", Channel: "security"},
		CurrentVersion: "1.0.0",
		RuntimeFacts:   SiteState{PHPVersion: "8.3.0", DB: "mysql", Web: "go"},
		Now:            func() time.Time { return now },
	})

	status, err := svc.Check(context.Background(), false)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if status.State != "check_failed" || status.Error != CodeSignatureInvalid {
		t.Fatalf("expected check_failed/signature_invalid, got %+v", status)
	}
	// Rejection must not write any task row nor install any artifact.
	if n := countTasks(t, db); n != 0 {
		t.Fatalf("expected no update_task rows on verification failure, got %d", n)
	}
	row, _ := store.GetState(context.Background(), "security")
	if row.LatestVersion != "" || row.HighestSequence != 0 {
		t.Fatalf("verification failure must not record a manifest: %+v", row)
	}
}

func TestCheckFreshnessSecurityTTL(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	// Fetcher call counter.
	var calls int
	m := material(t)
	db := openTestDB(t)
	store := NewGormStore(db)
	audit := NewAuditService(store)
	state := NewStateService(store, audit)

	envelope := buildManifestEnvelope(t, m, defaultManifest("security", 5, "1.1.0", now))
	trustEnv := buildTrustEnvelope(t, m, now, "updates.example.test")
	loader := NewTrustRootLoader(func() ([]byte, error) { return trustEnv, nil }, []string{m.rootID})

	clock := now
	svc := NewCheckService(store, state, CheckServiceConfig{
		Fetcher:        fixedFetcher{envelope: envelope, calls: &calls},
		Trust:          loader,
		Cache:          newMemCache(),
		Config:         CheckConfig{CheckURL: "https://updates.example.test/manifest", Channel: "security"},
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

	// 900s later (within the security TTL): cached, no new fetch.
	clock = now.Add(899 * time.Second)
	if _, err := svc.Check(context.Background(), false); err != nil {
		t.Fatalf("second check: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected cache hit within TTL, got %d fetches", calls)
	}

	// Just past the 900s TTL: fresh fetch happens.
	clock = now.Add(901 * time.Second)
	if _, err := svc.Check(context.Background(), false); err != nil {
		t.Fatalf("third check: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected fresh fetch past TTL, got %d fetches", calls)
	}
}

func TestCheckStableTTLDefault21600(t *testing.T) {
	svc := &UpdateCheckService{config: CheckConfig{Channel: "stable"}}
	if got := svc.scheduledTTL("stable"); got != StableTTL {
		t.Fatalf("expected stable TTL %v, got %v", StableTTL, got)
	}
	if got := svc.scheduledTTL("security"); got != SecurityTTL {
		t.Fatalf("expected security TTL %v, got %v", SecurityTTL, got)
	}
}

func TestCheckManualConsumesQuota(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	m := material(t)
	db := openTestDB(t)
	store := NewGormStore(db)
	audit := NewAuditService(store)
	state := NewStateService(store, audit)

	envelope := buildManifestEnvelope(t, m, defaultManifest("security", 5, "1.1.0", now))
	trustEnv := buildTrustEnvelope(t, m, now, "updates.example.test")
	loader := NewTrustRootLoader(func() ([]byte, error) { return trustEnv, nil }, []string{m.rootID})

	svc := NewCheckService(store, state, CheckServiceConfig{
		Fetcher:        fixedFetcher{envelope: envelope},
		Trust:          loader,
		Cache:          newMemCache(),
		Config:         CheckConfig{CheckURL: "https://updates.example.test/manifest", Channel: "security"},
		CurrentVersion: "1.0.0",
		RuntimeFacts:   SiteState{PHPVersion: "8.3.0", DB: "mysql", Web: "go"},
		Now:            func() time.Time { return now },
	})

	// 3 manual refreshes allowed; the 4th is rate limited.
	for i := 0; i < 3; i++ {
		if _, err := svc.Check(context.Background(), true); err != nil {
			t.Fatalf("manual check %d: %v", i, err)
		}
	}
	if _, err := svc.Check(context.Background(), true); Code(err) != CodeRateLimited {
		t.Fatalf("expected rate_limited, got %v", err)
	}
}
