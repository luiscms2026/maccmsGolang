package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/nonce"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/signature"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
)

const (
	testAppKey = "0123456789abcdef0123456789abcdef" // 32 hex chars (16 bytes)
	testSecret = "test-secret-0123456789abcdef"     // synthetic, never a real credential
)

// nowSec is the pinned wall clock used throughout (Unix seconds).
const nowSec int64 = 1758300000

func testKey() []byte { return bytes.Repeat([]byte{0x2a}, 32) }

func mustProtector(t *testing.T) *credentials.AESProtector {
	t.Helper()
	p, err := credentials.NewAESProtector(testKey())
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	return p
}

func protect(t *testing.T, p credentials.SecretProtector, plain string) string {
	t.Helper()
	out, err := p.Protect(context.Background(), plain)
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}
	return out
}

// memStore is an in-memory Store keyed by app_key, recording whether a lookup
// happened so tests can assert ordering (lookup before/after nonce).
type memStore struct {
	byKey   map[string]*Credential
	err     error
	lookups int
}

func newMemStore() *memStore { return &memStore{byKey: make(map[string]*Credential)} }

func (s *memStore) put(appKey string, c *Credential) {
	s.byKey[appKey] = &Credential{
		ID:              c.ID,
		ProtectedSecret: c.ProtectedSecret,
		Status:          c.Status,
		Scope:           append([]string(nil), c.Scope...),
	}
}

func (s *memStore) FindByAppKey(_ context.Context, appKey string) (*Credential, error) {
	s.lookups++
	if s.err != nil {
		return nil, s.err
	}
	c, ok := s.byKey[appKey]
	if !ok {
		return nil, ErrNotFound
	}
	return &Credential{
		ID:              c.ID,
		ProtectedSecret: c.ProtectedSecret,
		Status:          c.Status,
		Scope:           append([]string(nil), c.Scope...),
	}, nil
}

// memNonce is an in-memory NonceConsumer: first consume passes, a repeat of the
// same (appKey, nonce) returns nonce.ErrNonceReplayed, and a configured error
// propagates. calls counts every Consume so tests can prove ordering (a
// signature/timestamp failure must not consume a nonce).
type memNonce struct {
	seen  map[string]bool
	err   error
	calls int
}

func newMemNonce() *memNonce { return &memNonce{seen: make(map[string]bool)} }

func (n *memNonce) Consume(_ context.Context, appKey, nonceVal string) error {
	n.calls++
	if n.err != nil {
		return n.err
	}
	key := appKey + "\x00" + nonceVal
	if n.seen[key] {
		return nonce.ErrNonceReplayed
	}
	n.seen[key] = true
	return nil
}

// signRequest computes a valid HMAC-SHA256 signature over the given inputs and
// returns the fully-populated Request. It mirrors the client side of the
// contract (docs/contracts/open-api.md「签名算法」).
func signRequest(method, path, rawQuery string, body []byte, appKey, ts, nonce, secret string) Request {
	svc := signature.New()
	canonical := svc.CanonicalizeQuery(rawQuery)
	sts := svc.BuildStringToSign(strings.ToUpper(method), path, canonical, hashBody(body), ts, nonce)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(sts))
	return Request{
		Method:    method,
		Path:      path,
		RawQuery:  rawQuery,
		Body:      body,
		AppKey:    appKey,
		Timestamp: ts,
		Nonce:     nonce,
		Signature: hex.EncodeToString(mac.Sum(nil)),
	}
}

// newMiddleware wires a store with one enabled app (app key testAppKey, scope
// content:read by default), a real AES protector, and returns the middleware
// plus the nonce/store for assertions. A nil scope means [content:read].
func newMiddleware(t *testing.T, status int8, scope []string) (*OpenApiAuthMiddleware, *memStore, *memNonce, credentials.SecretProtector) {
	t.Helper()
	prot := mustProtector(t)
	store := newMemStore()
	if scope == nil {
		scope = []string{credentials.ScopeContentRead}
	}
	store.put(testAppKey, &Credential{
		ID:              1,
		ProtectedSecret: protect(t, prot, testSecret),
		Status:          status,
		Scope:           scope,
	})
	nonceGuard := newMemNonce()
	m := New(store, prot, nil, nonceGuard, WithClock(func() time.Time { return time.Unix(nowSec, 0) }))
	return m, store, nonceGuard, prot
}

func TestHandleSuccessCallsNext(t *testing.T) {
	m, _, nonceGuard, _ := newMiddleware(t, credentials.StatusEnabled, nil)
	req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)

	called := false
	err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatalf("Handle = %v, want nil", err)
	}
	if !called {
		t.Fatal("next not called on success")
	}
	if nonceGuard.calls != 1 {
		t.Fatalf("nonce calls = %d, want 1", nonceGuard.calls)
	}
}

func TestHandleSuccessReturnsNextResult(t *testing.T) {
	m, _, _, _ := newMiddleware(t, credentials.StatusEnabled, nil)
	req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)
	sentinel := errors.New("downstream")
	if err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error {
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("Handle = %v, want the next handler's error", err)
	}
}

// TestHandleMethodUppercase verifies the middleware uppercases a lowercase
// method before building the string-to-sign (v11 strtoupper): a client that
// signs "GET" but sends "get" must still pass because the middleware
// normalizes to "GET" and the path/query/body match.
func TestHandleMethodUppercase(t *testing.T) {
	m, _, _, _ := newMiddleware(t, credentials.StatusEnabled, nil)
	// Sign the canonical uppercase form; the request carries the lowercase
	// spelling on the wire.
	req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)
	req.Method = "get"

	if err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("Handle(lowercase method) = %v, want nil", err)
	}
}

func TestHandleMissingHeaderSignatureInvalid(t *testing.T) {
	m, _, nonceGuard, _ := newMiddleware(t, credentials.StatusEnabled, nil)
	base := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)

	blanks := map[string]func(*Request){
		"app_key":   func(r *Request) { r.AppKey = "" },
		"timestamp": func(r *Request) { r.Timestamp = "" },
		"nonce":     func(r *Request) { r.Nonce = "" },
		"signature": func(r *Request) { r.Signature = "" },
	}
	for name, blank := range blanks {
		t.Run(name, func(t *testing.T) {
			req := base
			blank(&req)
			called := false
			err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error {
				called = true
				return nil
			})
			if !errors.Is(err, ErrSignatureInvalid) {
				t.Fatalf("Handle = %v, want ErrSignatureInvalid", err)
			}
			if Code(err) != CodeSignatureInvalid || HTTPStatus(err) != http.StatusUnauthorized {
				t.Fatalf("code/status = %q/%d, want %q/401", Code(err), HTTPStatus(err), CodeSignatureInvalid)
			}
			if called {
				t.Fatal("next called on a missing-header rejection")
			}
			if nonceGuard.calls != 0 {
				t.Fatalf("nonce consumed %d times on missing header, want 0", nonceGuard.calls)
			}
		})
	}
}

// TestUnknownAppKeySameCodeAsBadSignature locks the no-existence-leak contract
// (v11 OpenApiAuthMiddleware.php:88-93): an unregistered app_key and a
// mis-computed signature return the same machine code and HTTP status.
func TestUnknownAppKeySameCodeAsBadSignature(t *testing.T) {
	m, store, nonceGuard, _ := newMiddleware(t, credentials.StatusEnabled, nil)

	// Unknown app_key (signed against an arbitrary secret).
	unknown := signRequest("GET", "/openapi/v1/ping", "", nil, "ffffffffffffffffffffffffffffffff", "1758300000", "n-1", "other-secret")
	// Known app_key, wrong signature.
	bad := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-2", testSecret)
	bad.Signature = strings.Repeat("0", 64)

	for name, req := range map[string]Request{"unknown_app_key": unknown, "bad_signature": bad} {
		t.Run(name, func(t *testing.T) {
			err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil })
			if !errors.Is(err, ErrSignatureInvalid) {
				t.Fatalf("Handle = %v, want ErrSignatureInvalid", err)
			}
			if Code(err) != CodeSignatureInvalid || HTTPStatus(err) != http.StatusUnauthorized {
				t.Fatalf("code/status = %q/%d, want %q/401", Code(err), HTTPStatus(err), CodeSignatureInvalid)
			}
		})
	}
	if store.lookups != 2 {
		t.Fatalf("store lookups = %d, want 2 (both cases reached the lookup)", store.lookups)
	}
	if nonceGuard.calls != 0 {
		t.Fatalf("nonce consumed %d times on signature failure, want 0", nonceGuard.calls)
	}
}

// TestTamperDetected locks the G02 "改动任意一个值签名失败" property: a query
// value, body byte, path or timestamp tamper after signing must fail
// signature-invalid before the nonce is consumed.
func TestTamperDetected(t *testing.T) {
	m, _, nonceGuard, _ := newMiddleware(t, credentials.StatusEnabled, nil)

	// A reordering of the query (same tuples) must still pass.
	req := signRequest("GET", "/openapi/v1/content", "type=vod&page=2", nil, testAppKey, "1758300000", "n-1", testSecret)
	req.RawQuery = "page=2&type=vod"
	if err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("reordered query (same tuples) = %v, want nil", err)
	}

	// Any value change must fail signature-invalid.
	tampered := []struct {
		name string
		req  Request
	}{
		{"query_value", signRequest("GET", "/openapi/v1/content", "type=vod&page=2", nil, testAppKey, "1758300000", "n-1", testSecret)},
		{"body_byte", signRequest("POST", "/openapi/v1/ingest", "", []byte(`{"a":1}`), testAppKey, "1758300000", "n-1", testSecret)},
		{"path", signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)},
		{"timestamp", signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)},
		{"nonce", signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)},
	}
	apply := map[string]func(*Request){
		"query_value": func(r *Request) { r.RawQuery = "type=art&page=2" },
		"body_byte":   func(r *Request) { r.Body = []byte(`{"a":2}`) },
		"path":        func(r *Request) { r.Path = "/openapi/v1/other" },
		"timestamp":   func(r *Request) { r.Timestamp = "1758300001" },
		"nonce":       func(r *Request) { r.Nonce = "n-2" },
	}
	for _, tc := range tampered {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.req
			apply[tc.name](&req)
			before := nonceGuard.calls
			err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil })
			if !errors.Is(err, ErrSignatureInvalid) {
				t.Fatalf("tampered %s = %v, want ErrSignatureInvalid", tc.name, err)
			}
			if nonceGuard.calls != before {
				t.Fatalf("tampered %s consumed a nonce (%d -> %d)", tc.name, before, nonceGuard.calls)
			}
		})
	}
}

// TestHandleTimestampExpired covers G03's first counter-example plus the v11
// ctype_digit strictness: any non-decimal-integer timestamp and any |now-ts|>300
// must be open_app_timestamp_expired (401) before the nonce is consumed.
func TestHandleTimestampExpired(t *testing.T) {
	m, _, nonceGuard, _ := newMiddleware(t, credentials.StatusEnabled, nil)

	cases := map[string]string{
		"past_301s":        "1758299699", // now - 301
		"future_301s":      "1758300301", // now + 301
		"decimal":          "1758300000.5",
		"scientific":       "1.7583e9",
		"sign_prefix":      "+1758300000",
		"trailing_garbage": "1758300000abc",
		"negative":         "-1758300000",
	}
	for name, ts := range cases {
		t.Run(name, func(t *testing.T) {
			req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, ts, "n-1", testSecret)
			before := nonceGuard.calls
			err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil })
			if !errors.Is(err, ErrTimestampExpired) {
				t.Fatalf("ts %q = %v, want ErrTimestampExpired", ts, err)
			}
			if Code(err) != CodeTimestampExpired || HTTPStatus(err) != http.StatusUnauthorized {
				t.Fatalf("code/status = %q/%d, want %q/401", Code(err), HTTPStatus(err), CodeTimestampExpired)
			}
			if nonceGuard.calls != before {
				t.Fatalf("ts %q consumed a nonce (%d -> %d)", ts, before, nonceGuard.calls)
			}
		})
	}

	// Boundary: exactly ±300s is still inside the window and must pass.
	for i, ts := range []string{"1758299700", "1758300300"} {
		req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, ts, "n-boundary-"+strconv.Itoa(i), testSecret)
		if err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil }); err != nil {
			t.Fatalf("boundary ts %q = %v, want nil", ts, err)
		}
	}
}

// TestHandleNonceReplay locks G02's HTTP replay 401: the same X-Nonce under the
// same X-App-Key passes once and is rejected on the second request with
// open_app_nonce_replayed (401), even though the signature and timestamp are
// still valid.
func TestHandleNonceReplay(t *testing.T) {
	m, _, _, _ := newMiddleware(t, credentials.StatusEnabled, nil)

	req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "replay-nonce", testSecret)
	if err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("first request = %v, want nil", err)
	}

	called := false
	err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error {
		called = true
		return nil
	})
	if !errors.Is(err, nonce.ErrNonceReplayed) {
		t.Fatalf("replay = %v, want nonce.ErrNonceReplayed", err)
	}
	if Code(err) != CodeNonceReplayed || HTTPStatus(err) != http.StatusUnauthorized {
		t.Fatalf("code/status = %q/%d, want %q/401", Code(err), HTTPStatus(err), CodeNonceReplayed)
	}
	if called {
		t.Fatal("next called on a replayed nonce")
	}
}

// TestHandleDisabled covers G03's second counter-example: a correct signature
// but status=0 must be open_app_disabled (403).
func TestHandleDisabled(t *testing.T) {
	m, _, _, _ := newMiddleware(t, credentials.StatusDisabled, nil)
	req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)

	called := false
	err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error {
		called = true
		return nil
	})
	if !errors.Is(err, ErrDisabled) {
		t.Fatalf("Handle = %v, want ErrDisabled", err)
	}
	if Code(err) != CodeDisabled || HTTPStatus(err) != http.StatusForbidden {
		t.Fatalf("code/status = %q/%d, want %q/403", Code(err), HTTPStatus(err), CodeDisabled)
	}
	if called {
		t.Fatal("next called on a disabled app")
	}
}

// TestHandleScopeDenied covers G03's third counter-example: a correct signature
// but the app only holds content:read when content:ingest is required must be
// open_app_scope_denied (403).
func TestHandleScopeDenied(t *testing.T) {
	m, _, _, _ := newMiddleware(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead})
	req := signRequest("POST", "/openapi/v1/ingest/vod", "", []byte(`{"items":[]}`), testAppKey, "1758300000", "n-1", testSecret)

	called := false
	err := m.Handle(context.Background(), req, credentials.ScopeContentIngest, func(context.Context) error {
		called = true
		return nil
	})
	if !errors.Is(err, ErrScopeDenied) {
		t.Fatalf("Handle = %v, want ErrScopeDenied", err)
	}
	if Code(err) != CodeScopeDenied || HTTPStatus(err) != http.StatusForbidden {
		t.Fatalf("code/status = %q/%d, want %q/403", Code(err), HTTPStatus(err), CodeScopeDenied)
	}
	if called {
		t.Fatal("next called on a scope-denied app")
	}
}

// TestHandleScopeGranted verifies an app holding content:ingest (plus read)
// passes an ingest request.
func TestHandleScopeGranted(t *testing.T) {
	m, _, _, _ := newMiddleware(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead, credentials.ScopeContentIngest})
	req := signRequest("POST", "/openapi/v1/ingest/vod", "", []byte(`{"items":[]}`), testAppKey, "1758300000", "n-1", testSecret)

	called := false
	if err := m.Handle(context.Background(), req, credentials.ScopeContentIngest, func(context.Context) error {
		called = true
		return nil
	}); err != nil {
		t.Fatalf("Handle = %v, want nil", err)
	}
	if !called {
		t.Fatal("next not called on a scope-granted app")
	}
}

// TestFixedOrderShortCircuits asserts the fixed-order contract: a failure at an
// earlier check never runs a later check. The observable later side effects are
// the nonce consumption (check 5) and the next invocation; a signature or
// timestamp failure must consume zero nonces, and a nonce replay must not reach
// status/scope/next.
func TestFixedOrderShortCircuits(t *testing.T) {
	// signature failure → no nonce, no next
	m, _, nonceGuard, _ := newMiddleware(t, credentials.StatusEnabled, nil)
	bad := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)
	bad.Signature = strings.Repeat("0", 64)
	if err := m.Handle(context.Background(), bad, credentials.ScopeContentRead, func(context.Context) error { return nil }); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("bad signature = %v", err)
	}
	if nonceGuard.calls != 0 {
		t.Fatalf("signature failure consumed %d nonces, want 0", nonceGuard.calls)
	}

	// timestamp failure → no nonce, no next
	expired := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758299699", "n-1", testSecret)
	if err := m.Handle(context.Background(), expired, credentials.ScopeContentRead, func(context.Context) error { return nil }); !errors.Is(err, ErrTimestampExpired) {
		t.Fatalf("expired ts = %v", err)
	}
	if nonceGuard.calls != 0 {
		t.Fatalf("timestamp failure consumed %d nonces, want 0", nonceGuard.calls)
	}

	// nonce replay → nonce consumed (one more SET to learn it exists) but next
	// never called, so status/scope are never consulted.
	replay := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-2", testSecret)
	if err := m.Handle(context.Background(), replay, credentials.ScopeContentRead, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("first n-2 = %v", err)
	}
	called := false
	if err := m.Handle(context.Background(), replay, credentials.ScopeContentRead, func(context.Context) error {
		called = true
		return nil
	}); !errors.Is(err, nonce.ErrNonceReplayed) {
		t.Fatalf("replay n-2 = %v", err)
	}
	if called {
		t.Fatal("next called on replay")
	}
}

// TestHandleRevealFailurePropagates asserts a protected secret that cannot be
// Revealed (bad key / tampered ciphertext) surfaces as an infrastructure error
// (Code "" → 500), never as a signature-invalid (which would misclassify a
// deployment key mismatch as a client error).
func TestHandleRevealFailurePropagates(t *testing.T) {
	prot := mustProtector(t)
	store := newMemStore()
	store.put(testAppKey, &Credential{ID: 1, ProtectedSecret: "v1:not-a-valid-base64!!", Status: credentials.StatusEnabled, Scope: []string{credentials.ScopeContentRead}})
	nonceGuard := newMemNonce()
	m := New(store, prot, nil, nonceGuard, WithClock(func() time.Time { return time.Unix(nowSec, 0) }))

	req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)
	err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil })
	if err == nil {
		t.Fatal("Handle = nil, want a reveal error")
	}
	if errors.Is(err, ErrSignatureInvalid) {
		t.Fatal("reveal failure must not be misclassified as signature-invalid")
	}
	if Code(err) != "" || HTTPStatus(err) != http.StatusInternalServerError {
		t.Fatalf("code/status = %q/%d, want \"\"/500", Code(err), HTTPStatus(err))
	}
	if nonceGuard.calls != 0 {
		t.Fatalf("reveal failure consumed %d nonces, want 0", nonceGuard.calls)
	}
}

// TestHandleStoreFailurePropagates asserts a store error (DB down) is not
// collapsed into signature-invalid.
func TestHandleStoreFailurePropagates(t *testing.T) {
	prot := mustProtector(t)
	store := newMemStore()
	sentinel := errors.New("mysql unavailable")
	store.err = sentinel
	nonceGuard := newMemNonce()
	m := New(store, prot, nil, nonceGuard, WithClock(func() time.Time { return time.Unix(nowSec, 0) }))

	req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)
	err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil })
	if !errors.Is(err, sentinel) {
		t.Fatalf("Handle = %v, want the store error", err)
	}
	if Code(err) != "" {
		t.Fatalf("Code(store error) = %q, want empty", Code(err))
	}
}

// TestHandleNonceStoreFailurePropagates asserts a nonce-store failure (Valkey
// unavailable) surfaces as an infrastructure error after signature+timestamp
// pass (17-open.md §E: nonce Valkey 异常抛 dependency_unavailable/503 语义).
func TestHandleNonceStoreFailurePropagates(t *testing.T) {
	m, _, nonceGuard, _ := newMiddleware(t, credentials.StatusEnabled, nil)
	sentinel := errors.New("valkey unavailable")
	nonceGuard.err = sentinel

	req := signRequest("GET", "/openapi/v1/ping", "", nil, testAppKey, "1758300000", "n-1", testSecret)
	err := m.Handle(context.Background(), req, credentials.ScopeContentRead, func(context.Context) error { return nil })
	if !errors.Is(err, sentinel) {
		t.Fatalf("Handle = %v, want the nonce store error", err)
	}
	if Code(err) != "" || HTTPStatus(err) != http.StatusInternalServerError {
		t.Fatalf("code/status = %q/%d, want \"\"/500", Code(err), HTTPStatus(err))
	}
}

// TestNonceTTLInvariantHolds locks the replay-gap invariant (v11
// OpenApiAuthMiddleware.php:52-78, spec §D): the nonce TTL must be ≥ 2× the
// ±timestamp window, otherwise a nonce consumed near one edge could expire
// before a replay near the opposite edge is checked. The middleware's timestamp
// check reads nonce.TimeWindow (not a hard-coded 300), so this invariant is
// exactly what closes the (window, 2×window] replay gap.
func TestNonceTTLInvariantHolds(t *testing.T) {
	if nonce.TTL < 2*nonce.TimeWindow {
		t.Fatalf("nonce TTL invariant broken: TTL=%v < 2×TimeWindow=%v", nonce.TTL, 2*nonce.TimeWindow)
	}
	if nonce.TTL != 600*time.Second {
		t.Fatalf("nonce.TTL = %v, want 600s", nonce.TTL)
	}
	if nonce.TimeWindow != 300*time.Second {
		t.Fatalf("nonce.TimeWindow = %v, want 300s", nonce.TimeWindow)
	}
}

func TestCodeAndHTTPStatus(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		code   string
		status int
	}{
		{"signature_invalid", ErrSignatureInvalid, CodeSignatureInvalid, http.StatusUnauthorized},
		{"timestamp_expired", ErrTimestampExpired, CodeTimestampExpired, http.StatusUnauthorized},
		{"nonce_replayed", nonce.ErrNonceReplayed, CodeNonceReplayed, http.StatusUnauthorized},
		{"disabled", ErrDisabled, CodeDisabled, http.StatusForbidden},
		{"scope_denied", ErrScopeDenied, CodeScopeDenied, http.StatusForbidden},
		{"wrapped_signature", errors.New("auth: " + CodeSignatureInvalid), "", http.StatusInternalServerError}, // non-sentinel → unknown
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Code(tc.err); got != tc.code {
				t.Fatalf("Code = %q, want %q", got, tc.code)
			}
			if got := HTTPStatus(tc.err); got != tc.status {
				t.Fatalf("HTTPStatus = %d, want %d", got, tc.status)
			}
		})
	}
}

func TestCodeUnknownEmpty(t *testing.T) {
	if got := Code(errors.New("random")); got != "" {
		t.Fatalf("Code(random) = %q, want empty", got)
	}
	if got := HTTPStatus(errors.New("random")); got != http.StatusInternalServerError {
		t.Fatalf("HTTPStatus(random) = %d, want 500", got)
	}
}
