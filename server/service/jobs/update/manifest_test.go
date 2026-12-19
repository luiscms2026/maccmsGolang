package update

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"
)

// testRoot builds a TrustRoot directly from the shared synthetic material.
func testRoot(t *testing.T, m testMaterial, now time.Time) TrustRoot {
	t.Helper()
	rootPub, _ := ParseRSAPublicKeyPEM(m.rootPEM)
	manifestPub, _ := ParseRSAPublicKeyPEM(m.manifestPEM)
	return TrustRoot{
		IssuedAt: now,
		Keys: map[string]*TrustKey{
			m.rootID: {
				KeyID: m.rootID, Role: "root", PublicKey: rootPub,
				NotBefore: now.Add(-24 * time.Hour), NotAfter: now.Add(24 * time.Hour),
			},
			m.manifestID: {
				KeyID: m.manifestID, Role: "manifest", PublicKey: manifestPub,
				NotBefore: now.Add(-24 * time.Hour), NotAfter: now.Add(24 * time.Hour),
			},
		},
		OfficialHosts:  []string{"updates.example.test"},
		DocumentSHA256: "x",
	}
}

func testSiteState() SiteState {
	return SiteState{
		CurrentVersion:  "1.0.0",
		HighestSequence: 0,
		SchemaVersion:   0,
		PHPVersion:      "8.3.0",
		DB:              "mysql",
		Web:             "go",
	}
}

func TestManifestVerifyValid(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)
	env := buildManifestEnvelope(t, m, defaultManifest("security", 1, "1.1.0", now))

	v := NewManifestVerifier(root)
	mf, err := v.Verify(env, "security", testSiteState(), now)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if mf.Version != "1.1.0" || !mf.IsUpdate {
		t.Fatalf("unexpected manifest: %+v", mf)
	}
	if mf.ManifestSHA256 == "" {
		t.Fatalf("expected manifest sha256")
	}
}

func TestManifestVerifySignatureInvalid(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)

	manifest := defaultManifest("security", 1, "1.1.0", now)
	manifestBytes, _ := json.Marshal(manifest)
	// Sign with a wrong key (the root key, not the manifest key).
	env := map[string]any{
		"schema":    "cmsai.update.envelope/1",
		"key_id":    m.manifestID,
		"alg":       "RS256",
		"manifest":  Base64URLEncode(manifestBytes),
		"signature": Base64URLEncode(signRS256(t, m.rootKey, manifestBytes)),
	}
	envBytes, _ := json.Marshal(env)

	_, err := NewManifestVerifier(root).Verify(envBytes, "security", testSiteState(), now)
	if Code(err) != CodeSignatureInvalid {
		t.Fatalf("expected signature_invalid, got %v", err)
	}
}

func TestManifestVerifyUnknownKey(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)

	manifest := defaultManifest("security", 1, "1.1.0", now)
	manifestBytes, _ := json.Marshal(manifest)
	// Use an unknown key id.
	env := map[string]any{
		"schema":    "cmsai.update.envelope/1",
		"key_id":    "0000000000000000000000000000000000000000000000000000000000000000",
		"alg":       "RS256",
		"manifest":  Base64URLEncode(manifestBytes),
		"signature": Base64URLEncode(signRS256(t, m.rootKey, manifestBytes)),
	}
	envBytes, _ := json.Marshal(env)

	_, err := NewManifestVerifier(root).Verify(envBytes, "security", testSiteState(), now)
	if Code(err) != CodeSignatureUnknownKey {
		t.Fatalf("expected signature_unknown_key, got %v", err)
	}
}

func TestManifestVerifyChannelMismatch(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)
	env := buildManifestEnvelope(t, m, defaultManifest("stable", 1, "1.1.0", now))

	_, err := NewManifestVerifier(root).Verify(env, "security", testSiteState(), now)
	if Code(err) != CodeChannelMismatch {
		t.Fatalf("expected channel_mismatch, got %v", err)
	}
}

func TestManifestVerifyReplayed(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)
	env := buildManifestEnvelope(t, m, defaultManifest("security", 2, "1.1.0", now))

	site := testSiteState()
	site.HighestSequence = 5
	_, err := NewManifestVerifier(root).Verify(env, "security", site, now)
	if Code(err) != CodeManifestReplayed {
		t.Fatalf("expected manifest_replayed, got %v", err)
	}
}

func TestManifestVerifyExpired(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	root := testRoot(t, m, now)

	manifest := defaultManifest("security", 1, "1.1.0", now)
	manifest["published_at"] = FormatTimestamp(now.Add(-48 * time.Hour))
	manifest["expires_at"] = FormatTimestamp(now.Add(-24 * time.Hour))
	env := buildManifestEnvelope(t, m, manifest)

	_, err := NewManifestVerifier(root).Verify(env, "security", testSiteState(), now)
	if Code(err) != CodeManifestExpired {
		t.Fatalf("expected manifest_expired, got %v", err)
	}
}

func TestManifestVerifySchemaUnsupported(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)

	manifestBytes, _ := json.Marshal(defaultManifest("security", 1, "1.1.0", now))
	env := map[string]any{
		"schema":    "cmsai.update.envelope/99",
		"key_id":    m.manifestID,
		"alg":       "RS256",
		"manifest":  Base64URLEncode(manifestBytes),
		"signature": Base64URLEncode(signRS256(t, m.manifestKey, manifestBytes)),
	}
	envBytes, _ := json.Marshal(env)

	_, err := NewManifestVerifier(root).Verify(envBytes, "security", testSiteState(), now)
	if Code(err) != CodeSchemaUnsupported {
		t.Fatalf("expected schema_unsupported, got %v", err)
	}
}

func TestTrustRootLoaderVerifiesAndPins(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	env := buildTrustEnvelope(t, m, now, "updates.example.test")

	loader := NewTrustRootLoader(func() ([]byte, error) { return env, nil }, []string{m.rootID})
	root, err := loader.Load(t.Context(), now, nil)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !root.AllowsHost("updates.example.test", nil) {
		t.Fatalf("expected official host allowed")
	}
	if root.AllowsHost("evil.example.test", nil) {
		t.Fatalf("expected non-official host rejected")
	}
}

func TestTrustRootLoaderEmptyPinsUnavailable(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	env := buildTrustEnvelope(t, m, now, "updates.example.test")

	// No pinned fingerprints → update_trust_unavailable, never falls back.
	loader := NewTrustRootLoader(func() ([]byte, error) { return env, nil }, nil)
	_, err := loader.Load(t.Context(), now, nil)
	if Code(err) != CodeTrustUnavailable {
		t.Fatalf("expected trust_unavailable, got %v", err)
	}
}

func TestFetcherRejectsNonOfficialHost(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)
	f := NewOfficialManifestFetcher()
	_, err := f.Fetch(t.Context(), "https://evil.example.test/manifest", root)
	if Code(err) != CodeSourceNotOfficial {
		t.Fatalf("expected source_not_official, got %v", err)
	}
	_, err = f.Fetch(t.Context(), "http://updates.example.test/manifest", root)
	if Code(err) != CodeSourceNotOfficial {
		t.Fatalf("expected source_not_official for http, got %v", err)
	}
}

func TestFetcherRejectsPrivateAddress(t *testing.T) {
	m := material(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	root := testRoot(t, m, now)
	root.OfficialHosts = []string{"127.0.0.1"} // force a private official host to hit the SSRF block

	f := &OfficialManifestFetcher{
		lookupIP: func(_ context.Context, host string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		},
	}
	_, err := f.Fetch(t.Context(), "https://127.0.0.1/manifest", root)
	if Code(err) != CodeBlocked {
		t.Fatalf("expected blocked, got %v", err)
	}
}
