// Package contract1003 is the Q1003 cross-package contract regression for the
// D17 open-app domain: 开放应用权限撤回与脱敏联调 (credential revocation +
// desensitization across the package boundary). It composes the REAL admin-side
// credential service (service/openapp/credentials.Service — the revocation
// writes + precise cache invalidation, 取舍 7) with the REAL OpenAPI signature
// middleware (service/openapi/auth.OpenApiAuthMiddleware — the five-step HMAC
// gate) over ONE shared isolated SQLite open_app table, exactly as an
// integrator would mount the /admin/open-apps write path beside the
// /openapi/v1 auth path.
//
// Scope audit (why these tests and not others):
//
//   - 权限撤回 (revocation) was previously proven only in isolation. The
//     credentials unit tests (TestUpdateStatusValidatesAndInvalidates,
//     TestResetSecretRotatesAndInvalidates, TestGetEffectivePreciseInvalidationPerApp)
//     prove the cache Forget is called, and the auth unit tests
//     (TestHandleDisabled, TestHandleScopeDenied) prove the five-step checks
//     against a STATIC in-memory store. No test ever composed the two: nobody
//     proved that a disable/reset/delete/scope-removal executed through the
//     real credentials.Service immediately changes what the real auth
//     middleware accepts. This package is that first closed loop.
//   - 脱敏 (desensitization) at the admin HTTP + log boundary is owned by
//     integration/openapp G04 (响应与日志脱敏) and is NOT re-modelled here.
//     The remaining cross-package angle is the auth boundary: the
//     FindByAppKey adapter must hand the middleware only the protected
//     (reversible) secret, never the plaintext, and every revocation error
//     surfaces a fixed machine code (never the secret).
//   - NOT re-modelled here (already owned): the admin CRUD HTTP mapping,
//     masking, permission-rejection and MySQL migration live in
//     integration/openapp (G01–G03) and api/v1/openapp; the five-step order,
//     signature vectors, timestamp/nonce counter-examples live in
//     service/openapi/auth and service/openapi/nonce unit tests.
//
// 未接线项 (recorded, not silently claimed):
//
//  1. service/openapi/auth has NO production Store adapter: auth.Store
//     (FindByAppKey) is interface-only; the GORM adapter reading open_app by
//     app_key is supplied here in-package as a faithful bridge, but production
//     wiring (and its route mounting for /openapi/v1) is the integrator's
//     serial work.
//  2. The auth middleware reads the row DIRECTLY via FindByAppKey (fresh DB
//     read, no cache), while credentials.GetEffective is a separate
//     cache-backed status/scope view. Both are asserted here to reflect a
//     revocation immediately, but they are not yet connected in Go.
//
// Everything runs with synthetic data only (isolated SQLite in t.TempDir(),
// pinned clock, synthetic AES key): no network, no MySQL/Valkey, no real
// credentials, so the whole suite runs under `--network none`.
package contract1003

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/nonce"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/signature"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// nowSec is the pinned wall clock (Unix seconds) both the auth middleware and
// the signing helper use, so the timestamp window is deterministic.
const nowSec int64 = 1758300000

// testKey is a synthetic 32-byte AES key for tests only (never a real secret).
func testKey() []byte { return bytes.Repeat([]byte{0x2a}, 32) }

func mustProtector(t *testing.T) *credentials.AESProtector {
	t.Helper()
	p, err := credentials.NewAESProtector(testKey())
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	return p
}

// openAppDDL is the synthetic SQLite shape of open_app, structurally identical
// to service/schema/openapp's MySQL DDL (PK id, UK app_key, idx_status, no
// soft-delete column), so the REAL credentials.GormStore and the REAL auth
// middleware share one table.
var openAppDDL = []string{
	`CREATE TABLE open_app (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		app_key TEXT NOT NULL UNIQUE,
		app_secret TEXT NOT NULL,
		status INTEGER NOT NULL DEFAULT 1,
		scope TEXT NOT NULL DEFAULT '[]',
		daily_quota INTEGER NOT NULL DEFAULT 10000,
		remark TEXT NOT NULL DEFAULT '',
		last_called_at TEXT,
		created_at TEXT,
		updated_at TEXT
	)`,
}

// openAppAuthStore is the in-package bridge between auth.Store (FindByAppKey)
// and the SAME open_app table the credentials.GormStore writes. It returns only
// the protected secret (never the plaintext); the auth middleware Reveals it
// internally for the HMAC call. This is the adapter the integrator must
// eventually supply (未接线项 1).
type openAppAuthStore struct {
	db *gorm.DB
}

func (s *openAppAuthStore) FindByAppKey(ctx context.Context, appKey string) (*auth.Credential, error) {
	var row struct {
		ID        uint64
		AppSecret string
		Status    int8
		Scope     string
	}
	err := s.db.WithContext(ctx).Table("open_app").
		Select("id, app_secret, status, scope").
		Where("app_key = ?", appKey).
		Take(&row).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil, auth.ErrNotFound
	case err != nil:
		return nil, err
	}
	scope, err := decodeScope(row.Scope)
	if err != nil {
		return nil, err
	}
	return &auth.Credential{
		ID:              row.ID,
		ProtectedSecret: row.AppSecret,
		Status:          row.Status,
		Scope:           scope,
	}, nil
}

// decodeScope mirrors credentials unmarshalScope: empty/null yields an empty
// slice, otherwise the JSON array of scope strings.
func decodeScope(raw string) ([]string, error) {
	if raw == "" || raw == "null" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// memNonceStore is a concurrency-safe in-memory nonce.Store backing the REAL
// nonce.Guard (SET NX EX semantics), so replay protection is the real guard,
// only the storage is in-memory.
type memNonceStore struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (n *memNonceStore) SetNXEX(_ context.Context, key, _ string, _ time.Duration) (bool, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seen[key] {
		return false, nil
	}
	n.seen[key] = true
	return true, nil
}

// fixture aggregates the shared SQLite DB, the REAL credentials service
// (revocation writes + precise cache invalidation) and the REAL auth middleware
// (five-step HMAC gate), all wired to the same table and protector.
type fixture struct {
	db         *gorm.DB
	svc        *credentials.Service
	cache      *credentials.MemoryCache
	protector  credentials.SecretProtector
	middleware *auth.OpenApiAuthMiddleware
	authStore  *openAppAuthStore
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "contract1003.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range openAppDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}

	protector := mustProtector(t)
	cache := credentials.NewMemoryCache()
	svc := credentials.New(credentials.NewGormStore(db), cache, nil, protector)
	authStore := &openAppAuthStore{db: db}
	guard := nonce.New(&memNonceStore{seen: make(map[string]bool)})
	mw := auth.New(authStore, protector, nil, guard, auth.WithClock(func() time.Time {
		return time.Unix(nowSec, 0)
	}))
	return &fixture{db: db, svc: svc, cache: cache, protector: protector, middleware: mw, authStore: authStore}
}

// createApp creates one synthetic app through the REAL service and returns its
// app_key and the one-shot plaintext secret (the only place the plaintext ever
// exists outside the protector).
func createApp(t *testing.T, f *fixture, scope []string) (string, string, uint64) {
	t.Helper()
	app, err := f.svc.Create(context.Background(), credentials.CreateInput{Name: "synthetic-app", Scope: scope})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if app.AppKey == "" || app.AppSecret == "" || app.AppSecret == credentials.SecretMask {
		t.Fatalf("Create returned empty/masked key/secret: %+v", app)
	}
	return app.AppKey, app.AppSecret, app.ID
}

// hashBody is the v11 SHA-256-of-body (lowercase hex); empty body hashes to the
// well-known empty-string digest, matching auth.hashBody exactly.
func hashBody(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// signRequest computes a valid HMAC-SHA256 signature over the six fields and
// returns the fully-populated auth.Request, mirroring the client side of the
// contract (docs/contracts/open-api.md「签名算法」).
func signRequest(method, path, rawQuery string, body []byte, appKey, ts, nonceVal, secret string) auth.Request {
	svc := signature.New()
	canonical := svc.CanonicalizeQuery(rawQuery)
	sts := svc.BuildStringToSign(strings.ToUpper(method), path, canonical, hashBody(body), ts, nonceVal)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(sts))
	return auth.Request{
		Method:    method,
		Path:      path,
		RawQuery:  rawQuery,
		Body:      body,
		AppKey:    appKey,
		Timestamp: ts,
		Nonce:     nonceVal,
		Signature: hex.EncodeToString(mac.Sum(nil)),
	}
}

// authOutcome captures the middleware result for one signed request.
type authOutcome struct {
	err    error
	called bool
}

// runAuth drives one signed request through the REAL auth middleware with a
// fresh nonce, returning the error and whether the downstream handler ran.
func runAuth(f *fixture, method, path, rawQuery string, body []byte, appKey, secret, nonceVal, scope string) authOutcome {
	req := signRequest(method, path, rawQuery, body, appKey, strconv.FormatInt(nowSec, 10), nonceVal, secret)
	out := authOutcome{}
	out.err = f.middleware.Handle(context.Background(), req, scope, func(context.Context) error {
		out.called = true
		return nil
	})
	return out
}

// requireAllowed asserts a signed request passes the auth middleware (next ran).
func requireAllowed(t *testing.T, f *fixture, method, path string, body []byte, appKey, secret, nonceVal, scope string) {
	t.Helper()
	out := runAuth(f, method, path, "", body, appKey, secret, nonceVal, scope)
	if out.err != nil {
		t.Fatalf("%s %s (scope %s): auth error = %v, want nil", method, path, scope, out.err)
	}
	if !out.called {
		t.Fatalf("%s %s (scope %s): next not called on an allowed request", method, path, scope)
	}
}

// requireAuthError asserts a signed request is rejected with exactly the given
// machine code and HTTP status, and that next never ran.
func requireAuthError(t *testing.T, f *fixture, method, path string, body []byte, appKey, secret, nonceVal, scope, wantCode string, wantStatus int) {
	t.Helper()
	out := runAuth(f, method, path, "", body, appKey, secret, nonceVal, scope)
	if !errors.Is(out.err, errForCode(wantCode)) {
		t.Fatalf("%s %s (scope %s): auth error = %v, want %s", method, path, scope, out.err, wantCode)
	}
	if got := auth.Code(out.err); got != wantCode {
		t.Fatalf("%s %s: Code = %q, want %q", method, path, got, wantCode)
	}
	if got := auth.HTTPStatus(out.err); got != wantStatus {
		t.Fatalf("%s %s: HTTPStatus = %d, want %d", method, path, got, wantStatus)
	}
	if out.called {
		t.Fatalf("%s %s (scope %s): next ran on a rejected request", method, path, scope)
	}
}

// errForCode maps a machine code to the auth sentinel it corresponds to.
func errForCode(code string) error {
	switch code {
	case auth.CodeSignatureInvalid:
		return auth.ErrSignatureInvalid
	case auth.CodeDisabled:
		return auth.ErrDisabled
	case auth.CodeScopeDenied:
		return auth.ErrScopeDenied
	case auth.CodeNonceReplayed:
		return nonce.ErrNonceReplayed
	case auth.CodeTimestampExpired:
		return auth.ErrTimestampExpired
	default:
		return errors.New("unknown code " + code)
	}
}

// TestD17 is the D17 domain entry for this contract (the same convention as
// integration/openapp, api/v1/openapp and service/openapp/logging), so
// `go test ./... -run '^TestD17$'` runs the revocation + desensitization loop.
func TestD17(t *testing.T) {
	t.Run("revocation", func(t *testing.T) {
		t.Run("disable_immediately_revokes_then_reenable", testDisableImmediatelyRevokes)
		t.Run("reset_secret_old_immediately_invalid", testResetSecretOldImmediatelyInvalid)
		t.Run("delete_immediately_revokes_no_existence_leak", testDeleteImmediatelyRevokes)
		t.Run("scope_revocation_denies_ingest_keeps_read", testScopeRevocation)
	})
	t.Run("desensitization", func(t *testing.T) {
		t.Run("auth_adapter_never_exposes_plaintext", testAuthAdapterNeverExposesPlaintext)
	})
}

// testDisableImmediatelyRevokes is the V43174 (启用/禁用应用凭据) + §C 状态机
// + 取舍 7 acceptance at the cross-package boundary: a synthetic app is created
// enabled, a signed request passes, GetEffective warms the credential cache, and
// then UpdateStatus(disabled) must (a) precisely invalidate that cache entry and
// (b) make the VERY NEXT signed request fail open_app_disabled (403) — no TTL
// wait. Re-enabling restores access through the same loop.
func testDisableImmediatelyRevokes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	appKey, secret, id := createApp(t, f, nil)

	// Enabled: a signed content:read request passes.
	requireAllowed(t, f, http.MethodGet, "/openapi/v1/content", nil, appKey, secret, "n-enabled", credentials.ScopeContentRead)

	// Warm the credential cache via the real GetEffective (cache-backed view).
	eff, err := f.svc.GetEffective(ctx, id)
	if err != nil {
		t.Fatalf("GetEffective: %v", err)
	}
	if eff.Status != credentials.StatusEnabled {
		t.Fatalf("GetEffective status = %d, want enabled", eff.Status)
	}
	if !f.cache.Has(id) {
		t.Fatal("credential cache did not populate after GetEffective")
	}

	// 禁用 (revoke).
	if _, err := f.svc.UpdateStatus(ctx, id, credentials.StatusDisabled); err != nil {
		t.Fatalf("UpdateStatus(disabled): %v", err)
	}

	// Precise invalidation: the cache entry for THIS app is gone, and a fresh
	// GetEffective reads the disabled status from the DB.
	if f.cache.Has(id) {
		t.Fatal("credential cache still holds the app after UpdateStatus; precise invalidation violated")
	}
	eff, err = f.svc.GetEffective(ctx, id)
	if err != nil {
		t.Fatalf("GetEffective after disable: %v", err)
	}
	if eff.Status != credentials.StatusDisabled {
		t.Fatalf("GetEffective status after disable = %d, want disabled", eff.Status)
	}

	// The very next signed request (fresh nonce) is refused 403 disabled.
	requireAuthError(t, f, http.MethodGet, "/openapi/v1/content", nil, appKey, secret, "n-disabled", credentials.ScopeContentRead, auth.CodeDisabled, http.StatusForbidden)

	// 启用 (re-enable) restores access through the same loop.
	if _, err := f.svc.UpdateStatus(ctx, id, credentials.StatusEnabled); err != nil {
		t.Fatalf("UpdateStatus(enabled): %v", err)
	}
	requireAllowed(t, f, http.MethodGet, "/openapi/v1/content", nil, appKey, secret, "n-reenabled", credentials.ScopeContentRead)
}

// testResetSecretOldImmediatelyInvalid is the V43131 (重置应用密钥) + G01
// 「旧 secret 签出的请求随后立即 401」 acceptance: after ResetSecret rotates the
// secret, a request signed with the OLD secret must fail open_app_signature_invalid
// (401) immediately, while the NEW secret passes. The at-rest row must hold only
// the new protected representation.
func testResetSecretOldImmediatelyInvalid(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	appKey, oldSecret, id := createApp(t, f, nil)

	requireAllowed(t, f, http.MethodGet, "/openapi/v1/content", nil, appKey, oldSecret, "n-old-ok", credentials.ScopeContentRead)

	rotated, err := f.svc.ResetSecret(ctx, id)
	if err != nil {
		t.Fatalf("ResetSecret: %v", err)
	}
	newSecret := rotated.AppSecret
	if newSecret == "" || newSecret == credentials.SecretMask || newSecret == oldSecret {
		t.Fatalf("ResetSecret returned %q, want a fresh one-shot plaintext", newSecret)
	}

	// Old secret is immediately invalid (取舍 7).
	requireAuthError(t, f, http.MethodGet, "/openapi/v1/content", nil, appKey, oldSecret, "n-old-invalid", credentials.ScopeContentRead, auth.CodeSignatureInvalid, http.StatusUnauthorized)

	// New secret works.
	requireAllowed(t, f, http.MethodGet, "/openapi/v1/content", nil, appKey, newSecret, "n-new-ok", credentials.ScopeContentRead)

	// At rest: the stored row protects the NEW secret, and Reveal round-trips it.
	row, err := credentials.NewGormStore(f.db).Find(ctx, id)
	if err != nil {
		t.Fatalf("Find after reset: %v", err)
	}
	if row.AppSecret == newSecret {
		t.Fatal("store holds the plaintext new secret; protected storage violated")
	}
	revealed, err := f.protector.Reveal(ctx, row.AppSecret)
	if err != nil {
		t.Fatalf("Reveal after reset: %v", err)
	}
	if revealed != newSecret {
		t.Fatalf("Reveal(stored) = %q, want %q", revealed, newSecret)
	}
}

// testDeleteImmediatelyRevokes is the V43102 (删除应用凭据) acceptance: after
// Delete, the very next signed request fails open_app_signature_invalid (401) —
// the unknown app_key collapses to the same code as a bad signature (no
// existence leak, v11 OpenApiAuthMiddleware.php:88-93).
func testDeleteImmediatelyRevokes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	appKey, secret, id := createApp(t, f, nil)

	requireAllowed(t, f, http.MethodGet, "/openapi/v1/content", nil, appKey, secret, "n-before-delete", credentials.ScopeContentRead)

	if err := f.svc.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	requireAuthError(t, f, http.MethodGet, "/openapi/v1/content", nil, appKey, secret, "n-after-delete", credentials.ScopeContentRead, auth.CodeSignatureInvalid, http.StatusUnauthorized)
}

// testScopeRevocation is the V43060 (更新应用凭据) + §C scope revocation
// acceptance: an app created with [content:read, content:ingest] can ingest;
// after the operator removes content:ingest, the very next ingest request is
// refused open_app_scope_denied (403) while content:read still passes — the
// scope change takes effect immediately through the shared store.
func testScopeRevocation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	appKey, secret, id := createApp(t, f, []string{credentials.ScopeContentRead, credentials.ScopeContentIngest})

	ingestBody := []byte(`{"items":[]}`)
	requireAllowed(t, f, http.MethodPost, "/openapi/v1/ingest/vod", ingestBody, appKey, secret, "n-ingest-ok", credentials.ScopeContentIngest)

	// Remove content:ingest (keep only content:read).
	readOnly := []string{credentials.ScopeContentRead}
	if _, err := f.svc.Update(ctx, id, credentials.UpdateInput{Scope: &readOnly}); err != nil {
		t.Fatalf("Update(scope): %v", err)
	}

	requireAuthError(t, f, http.MethodPost, "/openapi/v1/ingest/vod", ingestBody, appKey, secret, "n-ingest-denied", credentials.ScopeContentIngest, auth.CodeScopeDenied, http.StatusForbidden)

	// content:read is unaffected.
	requireAllowed(t, f, http.MethodGet, "/openapi/v1/content", nil, appKey, secret, "n-read-ok", credentials.ScopeContentRead)
}

// testAuthAdapterNeverExposesPlaintext is the auth-boundary 脱敏 acceptance:
// the FindByAppKey adapter (and the underlying open_app row) hand the auth
// middleware only the protected representation — never the one-shot plaintext —
// and the middleware Reveals it internally. The plaintext appears nowhere in
// the returned credential, the stored row, or any rejection machine code.
func testAuthAdapterNeverExposesPlaintext(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	appKey, secret, id := createApp(t, f, nil)

	// The adapter returns the protected secret (v1: prefix), not the plaintext.
	cred, err := f.authStore.FindByAppKey(ctx, appKey)
	if err != nil {
		t.Fatalf("FindByAppKey: %v", err)
	}
	if cred.ProtectedSecret == secret {
		t.Fatal("FindByAppKey returned the plaintext secret; auth boundary leaked it")
	}
	if !strings.HasPrefix(cred.ProtectedSecret, "v1:") {
		t.Fatalf("FindByAppKey protected secret = %q, want v1: prefix", cred.ProtectedSecret)
	}
	revealed, err := f.protector.Reveal(ctx, cred.ProtectedSecret)
	if err != nil {
		t.Fatalf("Reveal(adapter protected): %v", err)
	}
	if revealed != secret {
		t.Fatalf("Reveal(adapter protected) = %q, want %q", revealed, secret)
	}

	// The stored row likewise holds only the protected representation.
	row, err := credentials.NewGormStore(f.db).Find(ctx, id)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if row.AppSecret == secret {
		t.Fatal("open_app row holds the plaintext secret; protected storage violated")
	}

	// A bad-signature rejection surfaces a fixed machine code, never the secret.
	out := runAuth(f, http.MethodGet, "/openapi/v1/content", "", nil, appKey, "wrong-secret", "n-bad-sig", credentials.ScopeContentRead)
	if !errors.Is(out.err, auth.ErrSignatureInvalid) {
		t.Fatalf("bad signature err = %v, want ErrSignatureInvalid", out.err)
	}
	if strings.Contains(auth.Code(out.err), secret) || strings.Contains(out.err.Error(), secret) {
		t.Fatal("auth rejection leaked the plaintext secret")
	}
}
