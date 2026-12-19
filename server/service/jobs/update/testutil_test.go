package update

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Synthetic RSA material shared by all tests (no network, no real keys).
// A single 3072-bit root + 3072-bit manifest key is generated once per test
// binary; the key ids are the protocol key_id = hex(SHA-256(SPKI DER)).
type testMaterial struct {
	rootKey     *rsa.PrivateKey
	manifestKey *rsa.PrivateKey
	rootID      string
	manifestID  string
	rootPEM     string
	manifestPEM string
}

var (
	matOnce sync.Once
	mat     testMaterial
)

func material(t *testing.T) testMaterial {
	t.Helper()
	matOnce.Do(func() {
		rootKey, err := rsa.GenerateKey(rand.Reader, 3072)
		if err != nil {
			t.Fatalf("generate root key: %v", err)
		}
		manifestKey, err := rsa.GenerateKey(rand.Reader, 3072)
		if err != nil {
			t.Fatalf("generate manifest key: %v", err)
		}
		rootPEM := publicKeyPEM(&rootKey.PublicKey)
		manifestPEM := publicKeyPEM(&manifestKey.PublicKey)
		rootID, _ := KeyIDFromPublicKeyPEM(rootPEM)
		manifestID, _ := KeyIDFromPublicKeyPEM(manifestPEM)
		mat = testMaterial{
			rootKey:     rootKey,
			manifestKey: manifestKey,
			rootID:      rootID,
			manifestID:  manifestID,
			rootPEM:     rootPEM,
			manifestPEM: manifestPEM,
		}
	})
	return mat
}

func publicKeyPEM(pub *rsa.PublicKey) string {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func signRS256(t *testing.T, key *rsa.PrivateKey, msg []byte) []byte {
	t.Helper()
	digest := sha256.Sum256(msg)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return sig
}

// buildTrustEnvelope builds a synthetic trust envelope signed by the root key.
func buildTrustEnvelope(t *testing.T, m testMaterial, now time.Time, hosts ...string) []byte {
	t.Helper()
	doc := map[string]any{
		"schema":    "cmsai.update.trust-root/1",
		"issued_at": FormatTimestamp(now),
		"keys": []any{
			map[string]any{
				"key_id": m.rootID, "alg": "RS256", "role": "root",
				"public_key_pem": m.rootPEM,
				"not_before":     FormatTimestamp(now.Add(-24 * time.Hour)),
				"not_after":      FormatTimestamp(now.Add(24 * time.Hour)),
				"revoked_at":     nil,
			},
			map[string]any{
				"key_id": m.manifestID, "alg": "RS256", "role": "manifest",
				"public_key_pem": m.manifestPEM,
				"not_before":     FormatTimestamp(now.Add(-24 * time.Hour)),
				"not_after":      FormatTimestamp(now.Add(24 * time.Hour)),
				"revoked_at":     nil,
			},
		},
		"official_hosts": hosts,
	}
	docBytes, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal trust doc: %v", err)
	}
	env := map[string]any{
		"schema":   "cmsai.update.trust-envelope/1",
		"enabled":  true,
		"document": Base64URLEncode(docBytes),
		"signatures": []any{
			map[string]any{
				"key_id":    m.rootID,
				"alg":       "RS256",
				"signature": Base64URLEncode(signRS256(t, m.rootKey, docBytes)),
			},
		},
	}
	out, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal trust envelope: %v", err)
	}
	return out
}

// buildManifestEnvelope signs a manifest with the manifest key.
func buildManifestEnvelope(t *testing.T, m testMaterial, manifest map[string]any) []byte {
	t.Helper()
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	env := map[string]any{
		"schema":    "cmsai.update.envelope/1",
		"key_id":    m.manifestID,
		"alg":       "RS256",
		"manifest":  Base64URLEncode(manifestBytes),
		"signature": Base64URLEncode(signRS256(t, m.manifestKey, manifestBytes)),
	}
	out, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal manifest envelope: %v", err)
	}
	return out
}

// defaultManifest returns a valid synthetic manifest for the given channel,
// sequence and version.
func defaultManifest(channel string, sequence int64, version string, now time.Time) map[string]any {
	return map[string]any{
		"schema":                "cmsai.update.manifest/1",
		"channel":               channel,
		"sequence":              sequence,
		"version":               version,
		"published_at":          FormatTimestamp(now.Add(-2 * time.Hour)),
		"expires_at":            FormatTimestamp(now.Add(24 * time.Hour)),
		"severity":              "security",
		"patch_kind":            "security",
		"min_supported_version": "1.0.0",
		"runtime": map[string]any{
			"php": ">=8.0", "db": []any{"mysql"}, "web": []any{"go"},
		},
		"compat": map[string]any{
			"schema_version_max": int64(1000000), "min_client": "1.0.0",
		},
		"artifact": map[string]any{
			"kind": "release-bundle",
			"url":  "https://updates.example.test/release.tar.gz",
			// 64 hex chars (real sha256 of "artifact")
			"sha256": sha256Hex([]byte("artifact")),
			"size":   int64(123),
			"format": "tar.gz",
		},
		"release_url": "https://updates.example.test/releases/" + version,
		"notes":       "synthetic",
	}
}

// schemaDDL is the minimal synthetic SQLite schema for the GormStore tests.
var schemaDDL = []string{
	`CREATE TABLE update_site_state (
		channel TEXT PRIMARY KEY,
		highest_sequence INTEGER NOT NULL DEFAULT 0,
		latest_version TEXT,
		latest_severity TEXT,
		latest_published_at TEXT,
		latest_expires_at TEXT,
		manifest_sha256 TEXT,
		trust_doc_sha256 TEXT,
		trust_issued_at TEXT,
		state TEXT NOT NULL DEFAULT 'idle',
		staged_version TEXT,
		staged_sha256 TEXT,
		staged_at TEXT,
		install_task_id TEXT,
		last_checked_at TEXT,
		last_error TEXT,
		auto_install_security INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT
	)`,
	`CREATE TABLE update_task (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id TEXT NOT NULL UNIQUE,
		action TEXT NOT NULL,
		channel TEXT NOT NULL,
		version TEXT NOT NULL,
		sequence INTEGER NOT NULL DEFAULT 0,
		artifact_sha256 TEXT NOT NULL,
		manifest_sha256 TEXT NOT NULL,
		manifest_envelope TEXT NOT NULL,
		requested_by INTEGER NOT NULL DEFAULT 0,
		deadline TEXT NOT NULL,
		nonce TEXT NOT NULL UNIQUE,
		status TEXT NOT NULL DEFAULT 'queued',
		attempts INTEGER NOT NULL DEFAULT 0,
		claimed_by TEXT,
		claimed_at TEXT,
		heartbeat_at TEXT,
		error_code TEXT,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		finished_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_action_channel_version ON update_task (action, channel, version)`,
	`CREATE INDEX idx_status_id ON update_task (status, id)`,
	`CREATE TABLE update_audit (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		event TEXT NOT NULL,
		actor TEXT NOT NULL,
		task_id TEXT,
		version TEXT,
		manifest_sha256 TEXT,
		result TEXT NOT NULL,
		error_code TEXT,
		created_at TEXT NOT NULL
	)`,
	`CREATE INDEX idx_task_id ON update_audit (task_id)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN (closest SQLite analogue
// to MySQL row-level FOR UPDATE) so concurrent claim tests genuinely overlap.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "update.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

// fixedFetcher returns the envelope bytes for any url.
type fixedFetcher struct {
	envelope []byte
	calls    *int
}

func (f fixedFetcher) Fetch(_ context.Context, _ string, _ TrustRoot) ([]byte, error) {
	if f.calls != nil {
		*f.calls++
	}
	return f.envelope, nil
}

// staticTrustLoader returns a fixed trust root.
type staticTrustLoader struct {
	root TrustRoot
}

func (l staticTrustLoader) Load(_ context.Context, _ time.Time, _ *time.Time) (TrustRoot, error) {
	return l.root, nil
}

// memCache is an in-memory Cache for tests.
type memCache struct {
	mu    sync.Mutex
	items map[string]memCacheItem
}

type memCacheItem struct {
	value []byte
	exp   time.Time
}

func newMemCache() *memCache {
	return &memCache{items: map[string]memCacheItem{}}
}

func (c *memCache) Get(_ context.Context, key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	it, ok := c.items[key]
	if !ok {
		return nil, false
	}
	if !it.exp.IsZero() && time.Now().After(it.exp) {
		return nil, false
	}
	return it.value, true
}

func (c *memCache) Put(_ context.Context, key string, value []byte, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[key] = memCacheItem{value: value, exp: time.Now().Add(ttl)}
	return nil
}

// countTasks returns the number of update_task rows (test helper).
func countTasks(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&updateTaskRow{}).Count(&n).Error; err != nil {
		t.Fatalf("count update_task: %v", err)
	}
	return n
}

// countAudits returns the number of update_audit rows (test helper).
func countAudits(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&updateAuditRow{}).Count(&n).Error; err != nil {
		t.Fatalf("count update_audit: %v", err)
	}
	return n
}
