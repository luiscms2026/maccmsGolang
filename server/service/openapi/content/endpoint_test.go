package content

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/nonce"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/signature"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	vodpublic "github.com/flipped-aurora/gin-vue-admin/server/service/vod/public"
)

const (
	epAppKey = "0123456789abcdef0123456789abcdef" // 32 hex chars
	epSecret = "test-secret-0123456789abcdef"     // synthetic, never a real credential
	epNowSec = int64(1758300000)
)

// hashBody mirrors auth's unexported hashBody (SHA-256 lowercase hex).
func hashBody(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// signReq computes a valid HMAC-SHA256 signature and returns the Request.
func signReq(method, path, rawQuery string, body []byte, appKey, ts, nonceVal, secret string) auth.Request {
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

// fakeAuthStore is an in-memory auth.Store keyed by app_key.
type fakeAuthStore struct{ byKey map[string]*auth.Credential }

func (s *fakeAuthStore) FindByAppKey(_ context.Context, appKey string) (*auth.Credential, error) {
	c, ok := s.byKey[appKey]
	if !ok {
		return nil, auth.ErrNotFound
	}
	cp := *c
	cp.Scope = append([]string(nil), c.Scope...)
	return &cp, nil
}

// fakeNonce is an in-memory nonce consumer.
type fakeNonce struct{ seen map[string]bool }

func (n *fakeNonce) Consume(_ context.Context, appKey, nonceVal string) error {
	k := appKey + "\x00" + nonceVal
	if n.seen[k] {
		return nonce.ErrNonceReplayed
	}
	n.seen[k] = true
	return nil
}

// fakeQuota is an in-memory quota.Store recording every INCR key (to prove the
// quota stage runs only after auth).
type fakeQuota struct {
	mu       sync.Mutex
	counts   map[string]int64
	incrKeys []string
}

func newFakeQuota() *fakeQuota { return &fakeQuota{counts: make(map[string]int64)} }

func (q *fakeQuota) IncrementFixedWindow(_ context.Context, key string, _ time.Duration) (int64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.incrKeys = append(q.incrKeys, key)
	q.counts[key]++
	return q.counts[key], nil
}

func (q *fakeQuota) Peek(_ context.Context, key string) (int64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.counts[key], nil
}

func (q *fakeQuota) TTL(context.Context, string) (time.Duration, error) { return 0, nil }

func (q *fakeQuota) incrCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.incrKeys)
}

// fakeResolver maps app_key -> AppIdentity for the quota stage.
type fakeResolver struct{ m map[string]AppIdentity }

func (r *fakeResolver) Resolve(_ context.Context, appKey string) (AppIdentity, error) {
	return r.m[appKey], nil
}

// fakeVod / fakeCatalog record dispatch calls so the tests can prove the
// pipeline stops before the read models on auth/quota rejection.
type fakeVod struct{ listCalls, detailCalls int }

func (f *fakeVod) List(context.Context, map[string]any, string, string) (*vodpublic.ListResult, error) {
	f.listCalls++
	return &vodpublic.ListResult{Items: []vodpublic.ListItem{{ID: 1}}, Total: 1, Page: 1, PerPage: 20}, nil
}
func (f *fakeVod) Detail(_ context.Context, id uint32, _, _ string) (*vodpublic.Detail, error) {
	f.detailCalls++
	return &vodpublic.Detail{ID: id}, nil
}

type fakeCatalog struct{ listCalls, detailCalls int }

func (f *fakeCatalog) List(_ context.Context, _ publicapi.Kind, _ publicapi.ListFilter, q publicapi.ListQuery) (publicapi.ListResult, error) {
	f.listCalls++
	return publicapi.ListResult{Items: []publicapi.Item{{ID: 10}}, Total: 1, Page: q.Page, PerPage: q.PerPage}, nil
}
func (f *fakeCatalog) Detail(_ context.Context, _ publicapi.Kind, id int32, _ string) (*publicapi.Detail, error) {
	f.detailCalls++
	return &publicapi.Detail{Item: publicapi.Item{ID: id}}, nil
}

// newEndpoint builds a fully-wired Endpoint over fakes. rate-limit is disabled
// (rateMax=0) so only the daily-quota gate and the auth scope are exercised.
func newEndpoint(t *testing.T, status int8, scope []string, dailyQuota int) (*Endpoint, *fakeQuota, *fakeVod, *fakeCatalog) {
	t.Helper()
	prot, err := credentials.NewAESProtector(bytes.Repeat([]byte{0x2a}, 32))
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	protected, err := prot.Protect(ctx(), epSecret)
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}

	store := &fakeAuthStore{byKey: map[string]*auth.Credential{
		epAppKey: {ID: 1, ProtectedSecret: protected, Status: status, Scope: scope},
	}}
	am := auth.New(store, prot, nil, &fakeNonce{seen: map[string]bool{}}, auth.WithClock(func() time.Time {
		return time.Unix(epNowSec, 0)
	}))

	qs := newFakeQuota()
	qm := quota.NewMiddleware(quota.New(qs), 0, 0) // no rate limit

	vod := &fakeVod{}
	cat := &fakeCatalog{}
	ctrl := New(vod, cat)

	resolver := &fakeResolver{m: map[string]AppIdentity{epAppKey: {ID: 1, DailyQuota: dailyQuota}}}
	return NewEndpoint(am, qm, ctrl, resolver), qs, vod, cat
}

func TestEndpointIndexSuccess(t *testing.T) {
	ep, _, vod, _ := newEndpoint(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota)
	req := signReq("GET", "/openapi/v1/content/vod", "page=1&per_page=20", nil, epAppKey, "1758300000", "n-1", epSecret)

	res, err := ep.Index(ctx(), req, "vod", "zh-Hans", "en", map[string]any{"page": "1", "per_page": "20"})
	if err != nil {
		t.Fatalf("Index err = %v, want nil", err)
	}
	if res.Language != "zh-Hans" {
		t.Fatalf("Language = %q, want zh-Hans", res.Language)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(res.Items))
	}
	if vod.listCalls != 1 {
		t.Fatalf("vod list calls = %d, want 1", vod.listCalls)
	}
}

func TestEndpointShowSuccess(t *testing.T) {
	ep, _, _, cat := newEndpoint(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota)
	req := signReq("GET", "/openapi/v1/content/art/10", "", nil, epAppKey, "1758300000", "n-1", epSecret)

	res, err := ep.Show(ctx(), req, "art", 10, "ja", "ja", "client-1")
	if err != nil {
		t.Fatalf("Show err = %v, want nil", err)
	}
	if res.Language != "ja" {
		t.Fatalf("Language = %q, want ja", res.Language)
	}
	if cat.detailCalls != 1 {
		t.Fatalf("catalog detail calls = %d, want 1", cat.detailCalls)
	}
}

// TestEndpointScopeDenied locks the scope content:read gate: an app granted only
// content:ingest is rejected 403 open_app_scope_denied and the quota + dispatch
// stages never run.
func TestEndpointScopeDenied(t *testing.T) {
	ep, qs, vod, cat := newEndpoint(t, credentials.StatusEnabled, []string{credentials.ScopeContentIngest}, credentials.DefaultDailyQuota)
	req := signReq("GET", "/openapi/v1/content/vod", "", nil, epAppKey, "1758300000", "n-1", epSecret)

	_, err := ep.Index(ctx(), req, "vod", "zh-Hans", "en", nil)
	if !errors.Is(err, auth.ErrScopeDenied) {
		t.Fatalf("Index err = %v, want auth.ErrScopeDenied", err)
	}
	if Code(err) != auth.CodeScopeDenied || HTTPStatus(err) != http.StatusForbidden {
		t.Fatalf("code/status = %q/%d, want %q/403", Code(err), HTTPStatus(err), auth.CodeScopeDenied)
	}
	if qs.incrCount() != 0 {
		t.Fatalf("quota INCR count = %d, want 0 (quota must be mounted after auth)", qs.incrCount())
	}
	if vod.listCalls != 0 || cat.listCalls != 0 {
		t.Fatal("dispatch ran on a scope-denied request")
	}
}

// TestEndpointBadSignatureNotReachQuota locks the ordering contract: a bad
// signature fails 401 open_app_signature_invalid before the quota stage, so the
// quota counter is never incremented and the dispatch never runs.
func TestEndpointBadSignatureNotReachQuota(t *testing.T) {
	ep, qs, vod, cat := newEndpoint(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota)
	req := signReq("GET", "/openapi/v1/content/vod", "", nil, epAppKey, "1758300000", "n-1", epSecret)
	req.Signature = strings.Repeat("0", 64)

	_, err := ep.Index(ctx(), req, "vod", "zh-Hans", "en", nil)
	if !errors.Is(err, auth.ErrSignatureInvalid) {
		t.Fatalf("Index err = %v, want auth.ErrSignatureInvalid", err)
	}
	if HTTPStatus(err) != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", HTTPStatus(err))
	}
	if qs.incrCount() != 0 {
		t.Fatalf("quota INCR count = %d, want 0", qs.incrCount())
	}
	if vod.listCalls != 0 || cat.listCalls != 0 {
		t.Fatal("dispatch ran on a bad-signature request")
	}
}

// TestEndpointQuotaExceeded locks the daily-quota gate (after auth): with
// daily_quota=1 the first request passes (used=1) and the second (a fresh
// nonce) is rejected 429 open_app_quota_exceeded, leaving the dispatch called
// exactly once.
func TestEndpointQuotaExceeded(t *testing.T) {
	ep, _, vod, _ := newEndpoint(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, 1)

	first := signReq("GET", "/openapi/v1/content/vod", "", nil, epAppKey, "1758300000", "n-1", epSecret)
	if _, err := ep.Index(ctx(), first, "vod", "zh-Hans", "en", nil); err != nil {
		t.Fatalf("first Index err = %v, want nil", err)
	}
	if vod.listCalls != 1 {
		t.Fatalf("vod list calls after first = %d, want 1", vod.listCalls)
	}

	second := signReq("GET", "/openapi/v1/content/vod", "", nil, epAppKey, "1758300000", "n-2", epSecret)
	_, err := ep.Index(ctx(), second, "vod", "zh-Hans", "en", nil)
	if !errors.Is(err, quota.ErrQuotaExceeded) {
		t.Fatalf("second Index err = %v, want quota.ErrQuotaExceeded", err)
	}
	if Code(err) != quota.CodeQuotaExceeded || HTTPStatus(err) != http.StatusTooManyRequests {
		t.Fatalf("code/status = %q/%d, want %q/429", Code(err), HTTPStatus(err), quota.CodeQuotaExceeded)
	}
	if vod.listCalls != 1 {
		t.Fatalf("vod list calls after second = %d, want 1 (dispatch must not run past quota)", vod.listCalls)
	}
}

// TestEndpointQueryBoundary locks the query-boundary path end to end: a validly
// signed request with an unknown art query key passes auth + quota (quota INCR
// ran) and then fails 422 validation_failed at the dispatch — the 422 comes
// from the content adapter after the application-level gate, not before it.
func TestEndpointQueryBoundary(t *testing.T) {
	ep, qs, vod, cat := newEndpoint(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota)
	req := signReq("GET", "/openapi/v1/content/art", "unknown_key=x", nil, epAppKey, "1758300000", "n-1", epSecret)

	_, err := ep.Index(ctx(), req, "art", "en", "en", map[string]any{"unknown_key": "x"})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Index err = %v, want ErrValidationFailed", err)
	}
	if HTTPStatus(err) != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", HTTPStatus(err))
	}
	if qs.incrCount() == 0 {
		t.Fatal("quota INCR count = 0, want >0 (quota ran after auth, before dispatch 422)")
	}
	if vod.listCalls != 0 || cat.listCalls != 0 {
		t.Fatal("read models ran on a 422 query-bound request")
	}
}

func TestEndpointRejectsNilDeps(t *testing.T) {
	prot, _ := credentials.NewAESProtector(bytes.Repeat([]byte{0x2a}, 32))
	am := auth.New(&fakeAuthStore{byKey: map[string]*auth.Credential{}}, prot, nil, &fakeNonce{seen: map[string]bool{}})
	qm := quota.NewMiddleware(quota.New(newFakeQuota()), 0, 0)
	ctrl := New(&fakeVod{}, &fakeCatalog{})
	resolver := &fakeResolver{m: map[string]AppIdentity{}}

	panics := []struct {
		name string
		fn   func()
	}{
		{"nil auth", func() { NewEndpoint(nil, qm, ctrl, resolver) }},
		{"nil quota", func() { NewEndpoint(am, nil, ctrl, resolver) }},
		{"nil controller", func() { NewEndpoint(am, qm, nil, resolver) }},
		{"nil resolver", func() { NewEndpoint(am, qm, ctrl, nil) }},
	}
	for _, tc := range panics {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("%s: NewEndpoint did not panic", tc.name)
				}
			}()
			tc.fn()
		})
	}
}
