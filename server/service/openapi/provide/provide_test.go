package provide

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/nonce"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/signature"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	vodpublic "github.com/flipped-aurora/gin-vue-admin/server/service/vod/public"
)

// --- synthetic fakes (config / lister / cache / limiter) ---

type fakeConfig struct {
	enabled      map[string]bool
	authRequired map[string]bool
	token        map[string]string
	// cacheMinutes presence == "the key is explicitly set" (v11 config array).
	// An absent key → CacheMinutes returns ok=false → DefaultCacheMinutes.
	cacheMinutes map[string]int
}

func (c *fakeConfig) Enabled(t string) bool      { return c.enabled[t] }
func (c *fakeConfig) AuthRequired(t string) bool { return c.authRequired[t] }
func (c *fakeConfig) Token(t string) string      { return c.token[t] }
func (c *fakeConfig) CacheMinutes(t string) (int, bool) {
	m, ok := c.cacheMinutes[t]
	return m, ok
}

type fakeLister struct {
	mu    sync.Mutex
	calls int
	typ   string
	lang  string
	query map[string]any
	res   content.ListResult
	err   error
}

func (l *fakeLister) Index(_ context.Context, typ, lang, defaultLang string, query map[string]any) (content.ListResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	l.typ = typ
	l.lang = lang
	l.query = query
	if l.err != nil {
		return content.ListResult{}, l.err
	}
	return l.res, nil
}

func (l *fakeLister) callCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls
}

// fakeCache is a domain→key→payload in-memory cache with optional read/write
// error injection for the degradation-branch regression tests.
type fakeCache struct {
	mu     sync.Mutex
	data   map[string]map[string][]byte
	ttls   map[string]map[string]time.Duration
	getErr error
	setErr error
}

func newFakeCache() *fakeCache {
	return &fakeCache{
		data: map[string]map[string][]byte{},
		ttls: map[string]map[string]time.Duration{},
	}
}

func (c *fakeCache) Get(_ context.Context, domain, key string) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.getErr != nil {
		return nil, false, c.getErr
	}
	byKey, ok := c.data[domain]
	if !ok {
		return nil, false, nil
	}
	payload, ok := byKey[key]
	if !ok {
		return nil, false, nil
	}
	cp := make([]byte, len(payload))
	copy(cp, payload)
	return cp, true, nil
}

func (c *fakeCache) Set(_ context.Context, domain, key string, payload []byte, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.setErr != nil {
		return c.setErr
	}
	if c.data[domain] == nil {
		c.data[domain] = map[string][]byte{}
		c.ttls[domain] = map[string]time.Duration{}
	}
	cp := make([]byte, len(payload))
	copy(cp, payload)
	c.data[domain][key] = cp
	c.ttls[domain][key] = ttl
	return nil
}

// putRaw seeds a raw (possibly corrupt) payload at (domain, key).
func (c *fakeCache) putRaw(domain, key string, payload []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data[domain] == nil {
		c.data[domain] = map[string][]byte{}
		c.ttls[domain] = map[string]time.Duration{}
	}
	cp := make([]byte, len(payload))
	copy(cp, payload)
	c.data[domain][key] = cp
	c.ttls[domain][key] = 5 * time.Minute
}

func (c *fakeCache) storedTTL(domain, key string) (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	byKey, ok := c.ttls[domain]
	if !ok {
		return 0, false
	}
	ttl, ok := byKey[key]
	return ttl, ok
}

type fakeLimiter struct {
	mu       sync.Mutex
	calls    int
	typ      string
	clientIP string
	err      error
}

func (l *fakeLimiter) Assert(_ context.Context, typ, clientIP string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	l.typ = typ
	l.clientIP = clientIP
	return l.err
}

// --- read-model fakes for the content.Controller dispatch proof ---

type fakeVod struct{ listCalls int }

func (f *fakeVod) List(_ context.Context, _ map[string]any, _, _ string) (*vodpublic.ListResult, error) {
	f.listCalls++
	return &vodpublic.ListResult{Items: []vodpublic.ListItem{{ID: 1}}, Total: 1, Page: 1, PerPage: 20}, nil
}
func (f *fakeVod) Detail(_ context.Context, id uint32, _, _ string) (*vodpublic.Detail, error) {
	return &vodpublic.Detail{ID: id}, nil
}

type fakeCatalog struct {
	listCalls int
	kind      publicapi.Kind
}

func (f *fakeCatalog) List(_ context.Context, kind publicapi.Kind, _ publicapi.ListFilter, q publicapi.ListQuery) (publicapi.ListResult, error) {
	f.listCalls++
	f.kind = kind
	return publicapi.ListResult{Items: []publicapi.Item{{ID: 10}}, Total: 1, Page: q.Page, PerPage: q.PerPage}, nil
}
func (f *fakeCatalog) Detail(_ context.Context, _ publicapi.Kind, id int32, _ string) (*publicapi.Detail, error) {
	return &publicapi.Detail{Item: publicapi.Item{ID: id}}, nil
}

// --- auth/quota fakes for the openapi path ---

type fakeAuthStore struct {
	cred *auth.Credential
	err  error
}

func (s *fakeAuthStore) FindByAppKey(_ context.Context, appKey string) (*auth.Credential, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.cred == nil {
		return nil, auth.ErrNotFound
	}
	return s.cred, nil
}

type fakeNonceStore struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (s *fakeNonceStore) SetNXEX(_ context.Context, key, _ string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if s.seen[key] {
		return false, nil
	}
	s.seen[key] = true
	return true, nil
}

type fakeQuotaStore struct {
	mu    sync.Mutex
	count int64
}

func (s *fakeQuotaStore) IncrementFixedWindow(_ context.Context, _ string, _ time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count++
	return s.count, nil
}
func (s *fakeQuotaStore) Peek(_ context.Context, _ string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count, nil
}
func (s *fakeQuotaStore) TTL(_ context.Context, _ string) (time.Duration, error) {
	return 60 * time.Second, nil
}
func (s *fakeQuotaStore) setCount(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count = n
}

type fakeResolver struct {
	appID      uint64
	dailyQuota int
	err        error
}

func (r *fakeResolver) Resolve(_ context.Context, _ string) (uint64, int, error) {
	if r.err != nil {
		return 0, 0, r.err
	}
	return r.appID, r.dailyQuota, nil
}

// --- helpers ---

var testNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func sha256hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSign(t *testing.T, secret, method, path, rawQuery string, body []byte, timestamp, nonceVal string) string {
	t.Helper()
	sig := signature.New()
	sts := sig.BuildStringToSign(method, path, sig.CanonicalizeQuery(rawQuery), sha256hex(body), timestamp, nonceVal)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(sts))
	return hex.EncodeToString(mac.Sum(nil))
}

func mustProtect(t *testing.T, plaintext string) (credentials.SecretProtector, string) {
	t.Helper()
	p, err := credentials.NewAESProtector(bytes.Repeat([]byte{0x2a}, 32))
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	out, err := p.Protect(context.Background(), plaintext)
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}
	return p, out
}

func sampleList() content.ListResult {
	return content.ListResult{
		Items: []any{vodpublic.ListItem{ID: 1, Name: "合成样本"}},
		Pagination: content.Pagination{
			Page:       1,
			PerPage:    20,
			Total:      1,
			TotalPages: 1,
		},
		Language: "zh-Hans",
	}
}

func newCore(cfg Config, lister Lister, cache Cache, lim RateLimiter) *Service {
	if lister == nil {
		lister = &fakeLister{res: sampleList()}
	}
	return New(Deps{Config: cfg, Lister: lister, Cache: cache, Limiter: lim})
}

// --- core orchestration tests ---

func TestProvideUnknownTypeIsNotFound(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
	svc := newCore(cfg, nil, nil, nil)

	_, err := svc.Query(context.Background(), Request{Type: "series"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown type = %v, want ErrNotFound", err)
	}
	if got := HTTPStatus(err); got != 404 {
		t.Fatalf("HTTPStatus = %d, want 404", got)
	}
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("Code = %q, want %q", got, CodeNotFound)
	}
}

func TestProvideDisabledGate(t *testing.T) {
	t.Run("explicit_false_403", func(t *testing.T) {
		cfg := &fakeConfig{enabled: map[string]bool{"vod": false}}
		svc := newCore(cfg, nil, nil, nil)
		_, err := svc.Query(context.Background(), Request{Type: "vod"})
		if !errors.Is(err, ErrProvideDisabled) {
			t.Fatalf("disabled = %v, want ErrProvideDisabled", err)
		}
		if got := HTTPStatus(err); got != 403 {
			t.Fatalf("HTTPStatus = %d, want 403", got)
		}
		if got := Code(err); got != CodeProvideDisabled {
			t.Fatalf("Code = %q, want %q", got, CodeProvideDisabled)
		}
	})
	t.Run("nil_config_is_disabled", func(t *testing.T) {
		svc := newCore(nil, nil, nil, nil)
		_, err := svc.Query(context.Background(), Request{Type: "vod"})
		if !errors.Is(err, ErrProvideDisabled) {
			t.Fatalf("nil config = %v, want ErrProvideDisabled", err)
		}
	})
}

func TestProvideSiteTokenGate(t *testing.T) {
	t.Run("wrong_token_is_401", func(t *testing.T) {
		cfg := &fakeConfig{
			enabled:      map[string]bool{"vod": true},
			authRequired: map[string]bool{"vod": true},
			token:        map[string]string{"vod": "correct-token"},
		}
		svc := newCore(cfg, nil, nil, nil)
		_, err := svc.Query(context.Background(), Request{Type: "vod", Key: "wrong-token"})
		if !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("wrong token = %v, want ErrUnauthenticated", err)
		}
		if got := Code(err); got != CodeUnauthenticated {
			t.Fatalf("Code = %q, want %q", got, CodeUnauthenticated)
		}
		if got := HTTPStatus(err); got != 401 {
			t.Fatalf("HTTPStatus = %d, want 401", got)
		}
	})
	t.Run("empty_token_is_closed", func(t *testing.T) {
		cfg := &fakeConfig{
			enabled:      map[string]bool{"vod": true},
			authRequired: map[string]bool{"vod": true},
			token:        map[string]string{"vod": ""},
		}
		svc := newCore(cfg, nil, nil, nil)
		for _, key := range []string{"anything", ""} {
			if _, err := svc.Query(context.Background(), Request{Type: "vod", Key: key}); !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("empty token with key %q = %v, want ErrUnauthenticated (closed)", key, err)
			}
		}
	})
	t.Run("auth_not_required_skips_gate", func(t *testing.T) {
		cfg := &fakeConfig{
			enabled:      map[string]bool{"vod": true},
			authRequired: map[string]bool{"vod": false},
		}
		lister := &fakeLister{res: sampleList()}
		svc := newCore(cfg, lister, nil, nil)
		if _, err := svc.Query(context.Background(), Request{Type: "vod", Key: "anything"}); err != nil {
			t.Fatalf("auth not required = %v, want nil", err)
		}
		if lister.callCount() != 1 {
			t.Fatalf("lister calls = %d, want 1", lister.callCount())
		}
	})
}

func TestProvideRateLimit(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
	lim := &fakeLimiter{err: errors.New("over limit")}
	svc := newCore(cfg, nil, nil, lim)

	_, err := svc.Query(context.Background(), Request{Type: "vod", ClientIP: "1.2.3.4"})
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("rate limited = %v, want ErrTooManyRequests", err)
	}
	if got := HTTPStatus(err); got != 429 {
		t.Fatalf("HTTPStatus = %d, want 429", got)
	}
	// The limiter must receive the (type, clientIP) bucket identity, not a
	// collapsed or reordered key.
	if lim.typ != "vod" || lim.clientIP != "1.2.3.4" {
		t.Fatalf("limiter saw (typ=%q, ip=%q), want (vod, 1.2.3.4)", lim.typ, lim.clientIP)
	}
}

func TestProvideValidDelegatesToLister(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
	lister := &fakeLister{res: sampleList()}
	svc := newCore(cfg, lister, nil, nil)

	resp, err := svc.Query(context.Background(), Request{
		Type:        "vod",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Query:       map[string]any{"page": "1"},
	})
	if err != nil {
		t.Fatalf("Query = %v", err)
	}
	if resp.Total != 1 || resp.Page != 1 || resp.PerPage != 20 {
		t.Fatalf("resp = total=%d page=%d per_page=%d, want 1/1/20", resp.Total, resp.Page, resp.PerPage)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(resp.Items))
	}
	if lister.callCount() != 1 || lister.typ != "vod" || lister.lang != "zh-Hans" {
		t.Fatalf("lister dispatch = calls=%d typ=%q lang=%q, want 1/vod/zh-Hans", lister.callCount(), lister.typ, lister.lang)
	}
	if lister.query["page"] != "1" {
		t.Fatalf("lister query = %v, want page=1", lister.query)
	}
}

// TestProvideDelegatesToReadModels wires the real content.Controller over fake
// vod/catalog readers to prove the list flows through the public read models,
// not a re-implemented query path. It covers all three types (vod/art/manga).
func TestProvideDelegatesToReadModels(t *testing.T) {
	vod := &fakeVod{}
	cat := &fakeCatalog{}
	ctrl := content.New(vod, cat)

	cfg := &fakeConfig{enabled: map[string]bool{"vod": true, "art": true, "manga": true}}
	svc := newCore(cfg, ctrl, nil, nil)

	if _, err := svc.Query(context.Background(), Request{Type: "vod", Lang: "zh-Hans", DefaultLang: "zh-Hans"}); err != nil {
		t.Fatalf("vod Query = %v", err)
	}
	if vod.listCalls != 1 {
		t.Fatalf("vodpublic list calls = %d, want 1", vod.listCalls)
	}

	if _, err := svc.Query(context.Background(), Request{Type: "art", Lang: "zh-Hans", DefaultLang: "zh-Hans"}); err != nil {
		t.Fatalf("art Query = %v", err)
	}
	if cat.listCalls != 1 || cat.kind != publicapi.KindArt {
		t.Fatalf("catalog list calls/kind = %d/%d, want 1/KindArt", cat.listCalls, cat.kind)
	}

	if _, err := svc.Query(context.Background(), Request{Type: "manga", Lang: "zh-Hans", DefaultLang: "zh-Hans"}); err != nil {
		t.Fatalf("manga Query = %v", err)
	}
	if cat.listCalls != 2 || cat.kind != publicapi.KindManga {
		t.Fatalf("catalog list calls/kind = %d/%d, want 2/KindManga", cat.listCalls, cat.kind)
	}
}

func TestProvideResponseCache(t *testing.T) {
	cfg := &fakeConfig{
		enabled:      map[string]bool{"vod": true},
		cacheMinutes: map[string]int{"vod": 5},
	}
	lister := &fakeLister{res: sampleList()}
	cache := newFakeCache()
	svc := newCore(cfg, lister, cache, nil)

	first, err := svc.Query(context.Background(), Request{Type: "vod", Lang: "zh-Hans", DefaultLang: "zh-Hans", Query: map[string]any{"page": "1"}})
	if err != nil {
		t.Fatalf("first Query = %v", err)
	}
	if first.Total != 1 {
		t.Fatalf("first total = %d, want 1", first.Total)
	}
	if lister.callCount() != 1 {
		t.Fatalf("lister calls after first = %d, want 1", lister.callCount())
	}

	// Second identical query: cache hit, no re-dispatch.
	second, err := svc.Query(context.Background(), Request{Type: "vod", Lang: "zh-Hans", DefaultLang: "zh-Hans", Query: map[string]any{"page": "1"}})
	if err != nil {
		t.Fatalf("second Query = %v", err)
	}
	if second.Total != 1 || len(second.Items) != 1 {
		t.Fatalf("second = total=%d items=%d, want 1/1", second.Total, len(second.Items))
	}
	if lister.callCount() != 1 {
		t.Fatalf("lister calls after hit = %d, want 1 (no re-dispatch)", lister.callCount())
	}

	// A different query is a distinct cache entry → re-dispatch.
	if _, err := svc.Query(context.Background(), Request{Type: "vod", Lang: "zh-Hans", DefaultLang: "zh-Hans", Query: map[string]any{"page": "2"}}); err != nil {
		t.Fatalf("different query = %v", err)
	}
	if lister.callCount() != 2 {
		t.Fatalf("lister calls after different query = %d, want 2", lister.callCount())
	}
}

func TestProvideCacheDefaultTTL(t *testing.T) {
	// nil Config → default 5 minutes.
	svc := newCore(nil, &fakeLister{res: sampleList()}, nil, nil)
	if got := svc.cacheMinutes("vod"); got != DefaultCacheMinutes {
		t.Fatalf("nil-config cacheMinutes = %d, want %d", got, DefaultCacheMinutes)
	}

	// non-nil Config with the cache_minutes_vod key absent → default 5 minutes
	// (this is the case the v11 schema default covers; previously the zero value
	// would have disabled the cache).
	cfgAbsent := &fakeConfig{enabled: map[string]bool{"vod": true}}
	if got := newCore(cfgAbsent, nil, nil, nil).cacheMinutes("vod"); got != DefaultCacheMinutes {
		t.Fatalf("absent-key cacheMinutes = %d, want %d", got, DefaultCacheMinutes)
	}

	// explicit cache_minutes=0 → no cache (present=true, value 0).
	cfgZero := &fakeConfig{enabled: map[string]bool{"vod": true}, cacheMinutes: map[string]int{"vod": 0}}
	minutes, ok := cfgZero.CacheMinutes("vod")
	if !ok || minutes != 0 {
		t.Fatalf("explicit 0 = (%d, %v), want (0, true)", minutes, ok)
	}
	if got := newCore(cfgZero, nil, nil, nil).cacheMinutes("vod"); got != 0 {
		t.Fatalf("explicit-0 cacheMinutes = %d, want 0", got)
	}
}

func TestProvideCacheStoresTTLMinutes(t *testing.T) {
	cfg := &fakeConfig{
		enabled:      map[string]bool{"vod": true},
		cacheMinutes: map[string]int{"vod": 7},
	}
	lister := &fakeLister{res: sampleList()}
	cache := newFakeCache()
	svc := newCore(cfg, lister, cache, nil)

	if _, err := svc.Query(context.Background(), Request{Type: "vod", Lang: "zh-Hans", DefaultLang: "zh-Hans"}); err != nil {
		t.Fatalf("Query = %v", err)
	}
	key := cacheKeyFor("vod", "zh-Hans", "zh-Hans", nil)
	ttl, ok := cache.storedTTL("vod", key)
	if !ok {
		t.Fatal("cache entry missing after build")
	}
	if ttl != 7*time.Minute {
		t.Fatalf("stored TTL = %v, want %v (7 minutes)", ttl, 7*time.Minute)
	}
}

// TestProvideCacheKeyExcludesToken locks the cache-identity contract through the
// Query path: the site token is not part of the cache key, so the same query
// under different tokens shares one entry (no per-token cache pollution, no token
// leak into the key).
func TestProvideCacheKeyExcludesToken(t *testing.T) {
	mk := func(tok string) Config {
		return &fakeConfig{
			enabled:      map[string]bool{"vod": true},
			authRequired: map[string]bool{"vod": true},
			token:        map[string]string{"vod": tok},
			cacheMinutes: map[string]int{"vod": 5},
		}
	}
	lister := &fakeLister{res: sampleList()}
	cache := newFakeCache()

	svcA := newCore(mk("token-A"), lister, cache, nil)
	if _, err := svcA.Query(context.Background(), Request{Type: "vod", Key: "token-A", Lang: "zh-Hans", DefaultLang: "zh-Hans", Query: map[string]any{"page": "1"}}); err != nil {
		t.Fatalf("first Query = %v", err)
	}
	if lister.callCount() != 1 {
		t.Fatalf("lister calls after first = %d, want 1", lister.callCount())
	}

	// A second service configured with a different token shares the cache and
	// must not re-dispatch: the token was not part of the key.
	svcB := newCore(mk("token-B"), lister, cache, nil)
	if _, err := svcB.Query(context.Background(), Request{Type: "vod", Key: "token-B", Lang: "zh-Hans", DefaultLang: "zh-Hans", Query: map[string]any{"page": "1"}}); err != nil {
		t.Fatalf("second Query = %v", err)
	}
	if lister.callCount() != 1 {
		t.Fatalf("lister calls after second = %d, want 1 (shared cache entry)", lister.callCount())
	}
}

func TestProvideCacheKeyFormat(t *testing.T) {
	a := cacheKeyFor("vod", "zh-Hans", "zh-Hans", map[string]any{"page": "1"})
	b := cacheKeyFor("vod", "zh-Hans", "zh-Hans", map[string]any{"page": "1"})
	if a != b {
		t.Fatalf("cache keys differ for identical inputs: %s vs %s", a, b)
	}
	if a == "" || len(a) != 64 {
		t.Fatalf("cache key = %q, want 64-char sha256", a)
	}
	// Query-ordering independence (json.Marshal sorts map keys).
	c := cacheKeyFor("vod", "zh-Hans", "zh-Hans", map[string]any{"page": "1", "type_id": "2"})
	d := cacheKeyFor("vod", "zh-Hans", "zh-Hans", map[string]any{"type_id": "2", "page": "1"})
	if c != d {
		t.Fatalf("cache keys differ for reordered query maps: %s vs %s", c, d)
	}
	if c == a {
		t.Fatalf("different queries must not collide: %s", c)
	}
}

// --- cache degradation-branch regressions ---

func TestProvideCacheReadErrorDegradesToMiss(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}, cacheMinutes: map[string]int{"vod": 5}}
	lister := &fakeLister{res: sampleList()}
	cache := newFakeCache()
	cache.getErr = errors.New("valkey down")
	svc := newCore(cfg, lister, cache, nil)

	resp, err := svc.Query(context.Background(), Request{Type: "vod", Lang: "zh-Hans", DefaultLang: "zh-Hans"})
	if err != nil {
		t.Fatalf("cache read error must not fail the response: %v", err)
	}
	if resp.Total != 1 {
		t.Fatalf("total = %d, want 1 (read-through)", resp.Total)
	}
	if lister.callCount() != 1 {
		t.Fatalf("lister calls = %d, want 1 (read-through rebuild)", lister.callCount())
	}
}

func TestProvideCacheCorruptPayloadRebuilds(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}, cacheMinutes: map[string]int{"vod": 5}}
	lister := &fakeLister{res: sampleList()}
	cache := newFakeCache()
	svc := newCore(cfg, lister, cache, nil)

	key := cacheKeyFor("vod", "zh-Hans", "zh-Hans", nil)
	cache.putRaw("vod", key, []byte("not-json"))

	resp, err := svc.Query(context.Background(), Request{Type: "vod", Lang: "zh-Hans", DefaultLang: "zh-Hans"})
	if err != nil {
		t.Fatalf("corrupt payload must not fail the response: %v", err)
	}
	if resp.Total != 1 {
		t.Fatalf("total = %d, want 1 (rebuilt)", resp.Total)
	}
	if lister.callCount() != 1 {
		t.Fatalf("lister calls = %d, want 1 (rebuild after corrupt payload)", lister.callCount())
	}
}

func TestProvideCacheWriteErrorIgnored(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}, cacheMinutes: map[string]int{"vod": 5}}
	lister := &fakeLister{res: sampleList()}
	cache := newFakeCache()
	cache.setErr = errors.New("valkey down")
	svc := newCore(cfg, lister, cache, nil)

	resp, err := svc.Query(context.Background(), Request{Type: "vod", Lang: "zh-Hans", DefaultLang: "zh-Hans"})
	if err != nil {
		t.Fatalf("cache write error must not fail the response: %v", err)
	}
	if resp.Total != 1 {
		t.Fatalf("total = %d, want 1", resp.Total)
	}
}

// --- openapi double-layer orchestration ---

func newOpenAPIFixture(t *testing.T, status int8, scope []string, secret string, dailyQuota int, cfg Config, lister Lister) (*OpenAPI, *fakeQuotaStore) {
	t.Helper()
	protector, protected := mustProtect(t, secret)

	authStore := &fakeAuthStore{cred: &auth.Credential{
		ID:              1,
		ProtectedSecret: protected,
		Status:          status,
		Scope:           scope,
	}}
	nonceGuard := nonce.New(&fakeNonceStore{})
	authMW := auth.New(authStore, protector, signature.New(), nonceGuard, auth.WithClock(func() time.Time { return testNow }))

	qStore := &fakeQuotaStore{}
	quotaSvc := quota.New(qStore)
	quotaMW := quota.NewMiddleware(quotaSvc, 1000, 60)

	core := newCore(cfg, lister, nil, nil)
	o := NewOpenAPI(core, authMW, quotaMW, &fakeResolver{appID: 1, dailyQuota: dailyQuota})
	return o, qStore
}

func openapiReq(t *testing.T, secret, method, path, rawQuery, appKey string) auth.Request {
	t.Helper()
	ts := strconv.FormatInt(testNow.Unix(), 10)
	nonceVal := "nonce-1"
	sig := hmacSign(t, secret, method, path, rawQuery, nil, ts, nonceVal)
	return auth.Request{
		Method:    method,
		Path:      path,
		RawQuery:  rawQuery,
		AppKey:    appKey,
		Timestamp: ts,
		Nonce:     nonceVal,
		Signature: sig,
	}
}

func TestOpenAPIProvideSuccess(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}, authRequired: map[string]bool{"vod": true}, token: map[string]string{"vod": "tok"}}
	lister := &fakeLister{res: sampleList()}
	o, _ := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, "app-secret", 10000, cfg, lister)

	req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "key=tok", "app-key")
	resp, err := o.Query(context.Background(), OpenAPIRequest{
		AuthRequest: req,
		Type:        "vod",
		Key:         "tok",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
	})
	if err != nil {
		t.Fatalf("OpenAPI.Query = %v", err)
	}
	if resp.Total != 1 || len(resp.Items) != 1 {
		t.Fatalf("resp = total=%d items=%d, want 1/1", resp.Total, len(resp.Items))
	}
	if lister.callCount() != 1 {
		t.Fatalf("lister calls = %d, want 1", lister.callCount())
	}
}

func TestOpenAPIProvideDisabledAfterHMAC(t *testing.T) {
	// Valid HMAC but enabled_vod=false → 403 provide_disabled (the acceptance
	// case: /openapi/v1/provide/vod with valid HMAC but enabled_vod=false).
	cfg := &fakeConfig{enabled: map[string]bool{"vod": false}}
	o, _ := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, "app-secret", 10000, cfg, &fakeLister{res: sampleList()})

	req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "", "app-key")
	_, err := o.Query(context.Background(), OpenAPIRequest{
		AuthRequest: req,
		Type:        "vod",
	})
	if !errors.Is(err, ErrProvideDisabled) {
		t.Fatalf("err = %v, want ErrProvideDisabled", err)
	}
	if got := HTTPStatus(err); got != 403 {
		t.Fatalf("HTTPStatus = %d, want 403", got)
	}
	if got := Code(err); got != CodeProvideDisabled {
		t.Fatalf("Code = %q, want %q", got, CodeProvideDisabled)
	}
}

func TestOpenAPIProvideSiteTokenStillRequired(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}, authRequired: map[string]bool{"vod": true}, token: map[string]string{"vod": "tok"}}
	o, _ := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, "app-secret", 10000, cfg, &fakeLister{res: sampleList()})

	req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "key=wrong", "app-key")
	_, err := o.Query(context.Background(), OpenAPIRequest{
		AuthRequest: req,
		Type:        "vod",
		Key:         "wrong",
	})
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("err = %v, want ErrUnauthenticated (site token gate)", err)
	}
}

func TestOpenAPIProvideScopeDenied(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
	o, _ := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentIngest}, "app-secret", 10000, cfg, &fakeLister{res: sampleList()})

	req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "", "app-key")
	_, err := o.Query(context.Background(), OpenAPIRequest{AuthRequest: req, Type: "vod"})
	if !errors.Is(err, auth.ErrScopeDenied) {
		t.Fatalf("err = %v, want auth.ErrScopeDenied", err)
	}
	if got := auth.HTTPStatus(err); got != 403 {
		t.Fatalf("HTTPStatus = %d, want 403", got)
	}
}

func TestOpenAPIProvideSignatureInvalid(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
	o, _ := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, "app-secret", 10000, cfg, &fakeLister{res: sampleList()})

	req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "", "app-key")
	req.Signature = "deadbeef"
	_, err := o.Query(context.Background(), OpenAPIRequest{AuthRequest: req, Type: "vod"})
	if !errors.Is(err, auth.ErrSignatureInvalid) {
		t.Fatalf("err = %v, want auth.ErrSignatureInvalid", err)
	}
	if got := auth.HTTPStatus(err); got != 401 {
		t.Fatalf("HTTPStatus = %d, want 401", got)
	}
}

func TestOpenAPIProvideQuotaExceeded(t *testing.T) {
	cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
	o, qStore := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, "app-secret", 1, cfg, &fakeLister{res: sampleList()})
	qStore.setCount(1) // INCR returns 2 > 1

	req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "", "app-key")
	_, err := o.Query(context.Background(), OpenAPIRequest{AuthRequest: req, Type: "vod"})
	if !errors.Is(err, quota.ErrQuotaExceeded) {
		t.Fatalf("err = %v, want quota.ErrQuotaExceeded", err)
	}
	if got := quota.HTTPStatus(err); got != 429 {
		t.Fatalf("HTTPStatus = %d, want 429", got)
	}
}

func TestProvideRejectsNilDeps(t *testing.T) {
	panics := []struct {
		name string
		fn   func()
	}{
		{"nil lister", func() { New(Deps{Lister: nil}) }},
	}
	for _, tc := range panics {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("%s: did not panic", tc.name)
				}
			}()
			tc.fn()
		})
	}

	// NewOpenAPI nil deps.
	core := New(Deps{Lister: &fakeLister{}})
	prot, _ := credentials.NewAESProtector(bytes.Repeat([]byte{0x2a}, 32))
	am := auth.New(&fakeAuthStore{}, prot, nil, nonce.New(&fakeNonceStore{}))
	qm := quota.NewMiddleware(quota.New(&fakeQuotaStore{}), 0, 0)
	res := &fakeResolver{}
	openAPIPanics := []struct {
		name string
		fn   func()
	}{
		{"nil core", func() { NewOpenAPI(nil, am, qm, res) }},
		{"nil auth", func() { NewOpenAPI(core, nil, qm, res) }},
		{"nil quota", func() { NewOpenAPI(core, am, nil, res) }},
		{"nil resolver", func() { NewOpenAPI(core, am, qm, nil) }},
	}
	for _, tc := range openAPIPanics {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("%s: did not panic", tc.name)
				}
			}()
			tc.fn()
		})
	}
}

// TestD17 is the D17 domain acceptance entry for the provide orchestration slice
// (docs/AGENTS.md requires a TestDxx entry per slice; run with
// `go test ./service/openapi/provide/... -run '^TestD17$' -count=1 -v`). It locks
// 17-open.md §G5 (first half) and the trace.tsv V27027 / V27468 assertions:
//
//   - V27027 (/api/provide): auth_vod=true + token_vod set, wrong ?key= → 401
//     unauthenticated; unknown type → 404 not_found; enabled_vod=false → 403
//     provide_disabled; rate limited → 429 too_many_requests.
//   - V27468 (/openapi/v1/provide): valid HMAC + scope content:read but
//     enabled_vod=false → 403 provide_disabled; valid HMAC + enabled + token →
//     200 list; missing scope → 403; bad signature → 401; quota exceeded → 429.
func TestD17(t *testing.T) {
	t.Run("V27027/wrong_key_401", func(t *testing.T) {
		cfg := &fakeConfig{enabled: map[string]bool{"vod": true}, authRequired: map[string]bool{"vod": true}, token: map[string]string{"vod": "correct"}}
		svc := newCore(cfg, nil, nil, nil)
		if _, err := svc.Query(context.Background(), Request{Type: "vod", Key: "wrong"}); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("wrong key = %v, want 401 unauthenticated", err)
		}
	})
	t.Run("V27027/unknown_type_404", func(t *testing.T) {
		svc := newCore(&fakeConfig{enabled: map[string]bool{"vod": true}}, nil, nil, nil)
		if _, err := svc.Query(context.Background(), Request{Type: "nope"}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown type = %v, want 404 not_found", err)
		}
	})
	t.Run("V27027/enabled_false_403", func(t *testing.T) {
		svc := newCore(&fakeConfig{enabled: map[string]bool{"vod": false}}, nil, nil, nil)
		if _, err := svc.Query(context.Background(), Request{Type: "vod"}); !errors.Is(err, ErrProvideDisabled) {
			t.Fatalf("disabled = %v, want 403 provide_disabled", err)
		}
	})
	t.Run("V27027/rate_limited_429", func(t *testing.T) {
		svc := newCore(&fakeConfig{enabled: map[string]bool{"vod": true}}, nil, nil, &fakeLimiter{err: errors.New("over")})
		if _, err := svc.Query(context.Background(), Request{Type: "vod", ClientIP: "1.2.3.4"}); !errors.Is(err, ErrTooManyRequests) {
			t.Fatalf("rate limited = %v, want 429 too_many_requests", err)
		}
	})
	t.Run("V27468/hmac_valid_but_disabled_403", func(t *testing.T) {
		cfg := &fakeConfig{enabled: map[string]bool{"vod": false}}
		o, _ := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, "app-secret", 10000, cfg, &fakeLister{res: sampleList()})
		req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "", "app-key")
		_, err := o.Query(context.Background(), OpenAPIRequest{AuthRequest: req, Type: "vod"})
		if !errors.Is(err, ErrProvideDisabled) {
			t.Fatalf("valid HMAC + disabled = %v, want ErrProvideDisabled", err)
		}
		if got := HTTPStatus(err); got != 403 {
			t.Fatalf("HTTPStatus = %d, want 403", got)
		}
	})
	t.Run("V27468/hmac_valid_200", func(t *testing.T) {
		cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
		o, _ := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, "app-secret", 10000, cfg, &fakeLister{res: sampleList()})
		req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "", "app-key")
		resp, err := o.Query(context.Background(), OpenAPIRequest{AuthRequest: req, Type: "vod", Lang: "zh-Hans", DefaultLang: "zh-Hans"})
		if err != nil {
			t.Fatalf("valid HMAC = %v, want nil", err)
		}
		if resp.Total != 1 || len(resp.Items) != 1 {
			t.Fatalf("resp = total=%d items=%d, want 1/1", resp.Total, len(resp.Items))
		}
	})
	t.Run("V27468/scope_denied_403", func(t *testing.T) {
		cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
		o, _ := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentIngest}, "app-secret", 10000, cfg, &fakeLister{res: sampleList()})
		req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "", "app-key")
		if _, err := o.Query(context.Background(), OpenAPIRequest{AuthRequest: req, Type: "vod"}); !errors.Is(err, auth.ErrScopeDenied) {
			t.Fatalf("scope denied = %v, want auth.ErrScopeDenied", err)
		}
	})
	t.Run("V27468/bad_signature_401", func(t *testing.T) {
		cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
		o, _ := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, "app-secret", 10000, cfg, &fakeLister{res: sampleList()})
		req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "", "app-key")
		req.Signature = strings.Repeat("0", 64)
		if _, err := o.Query(context.Background(), OpenAPIRequest{AuthRequest: req, Type: "vod"}); !errors.Is(err, auth.ErrSignatureInvalid) {
			t.Fatalf("bad signature = %v, want auth.ErrSignatureInvalid", err)
		}
	})
	t.Run("V27468/quota_exceeded_429", func(t *testing.T) {
		cfg := &fakeConfig{enabled: map[string]bool{"vod": true}}
		o, qStore := newOpenAPIFixture(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, "app-secret", 1, cfg, &fakeLister{res: sampleList()})
		qStore.setCount(1)
		req := openapiReq(t, "app-secret", "GET", "/openapi/v1/provide/vod", "", "app-key")
		if _, err := o.Query(context.Background(), OpenAPIRequest{AuthRequest: req, Type: "vod"}); !errors.Is(err, quota.ErrQuotaExceeded) {
			t.Fatalf("quota = %v, want quota.ErrQuotaExceeded", err)
		}
	})
}
