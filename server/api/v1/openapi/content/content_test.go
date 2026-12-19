package content

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/auth"
	svccontent "github.com/flipped-aurora/gin-vue-admin/server/service/openapi/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/nonce"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/signature"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	vodpublic "github.com/flipped-aurora/gin-vue-admin/server/service/vod/public"
	"github.com/gin-gonic/gin"
)

// TestD17 is the D17 domain entry owned by this package: the HTTP adapter for
// the OpenAPI v1 content endpoints (reference/raw/trace.tsv V27341/V27413). It
// runs against the real in-memory service slices + the real auth/quota
// middleware over the mounted routes, so a `go test -run '^TestD17$'` run is
// never empty and never a placeholder success. It covers the success structure
// (pagination envelope + Content-Language) plus the acceptance negative
// branches:
//
//   - V27341 list: 200 structure; unknown `:type` → 404 not_found; bad
//     signature → 401 (auth before quota, dispatch never runs); scope denied →
//     403; daily-quota exceeded → 429 (no Retry-After); rate-limited → 429
//     with Retry-After; unknown query key → 422; duplicated query key resolves
//     to its last value → 422; off-shelf and recycled rows excluded.
//   - V27413 detail: 200 structure; invisible/missing id → 404 not_found;
//     non-digit `:id` → 404; a bad signature + Bearer token → 401 (never 503)
//     for both vod and art/manga — the auth gate runs first and the adapter
//     performs no member-store read before it; art/manga detail resolves the
//     guest client identity (the member branch is the S51702 ordering gap).
func TestD17(t *testing.T) {
	t.Run("V27341/list_vod_visible_only", testListVodVisibleOnly)
	t.Run("V27341/list_art_projection", testListArtProjection)
	t.Run("V27341/list_manga_projection", testListMangaProjection)
	t.Run("V27341/unknown_type_404", testUnknownTypeNotFound)
	t.Run("V27341/bad_signature_401", testBadSignatureNotReachDispatch)
	t.Run("V27341/scope_denied_403", testScopeDenied)
	t.Run("V27341/quota_exceeded_429", testQuotaExceeded)
	t.Run("V27341/unknown_query_key_422", testUnknownQueryKey422)
	t.Run("V27341/duplicate_query_last_value_422", testDuplicateQueryLastValue422)
	t.Run("V27341/rate_limit_429_retry_after", testRateLimitRetryAfter)
	t.Run("V27413/show_vod_visible", testShowVodVisible)
	t.Run("V27413/show_invisible_404", testShowInvisibleNotFound)
	t.Run("V27413/non_digit_id_404", testNonDigitID404)
	t.Run("V27413/show_vod_bad_signature_bearer_401", testShowVodBadSignatureBearer401)
	t.Run("V27413/show_art_bad_signature_bearer_401", testShowArtBadSignatureBearer401)
	t.Run("V27413/show_art_guest_identity", testShowArtGuestIdentity)
	t.Run("V27413/show_manga_guest_identity", testShowMangaGuestIdentity)
}

// ——— constants ———

const (
	testAppKey = "0123456789abcdef0123456789abcdef" // 32 hex chars
	testSecret = "test-secret-0123456789abcdef"     // synthetic, never a real credential
	testNowSec = int64(1758300000)
)

// ——— fakes (auth store / nonce / quota / resolver) ———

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

type fakeNonce struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (n *fakeNonce) Consume(_ context.Context, appKey, nonceVal string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	k := appKey + "\x00" + nonceVal
	if n.seen[k] {
		return nonce.ErrNonceReplayed
	}
	n.seen[k] = true
	return nil
}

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

// quotaIncrCount counts only the daily-quota INCRs (ratelimit:openapi_quota:*),
// excluding the rate-limit counter (ratelimit:openapi_call:*), so tests can
// assert that a rate-limited request never reaches the quota stage (先限流后配额).
func (q *fakeQuota) quotaIncrCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for _, k := range q.incrKeys {
		if strings.Contains(k, "openapi_quota") {
			n++
		}
	}
	return n
}

type fakeResolver struct {
	m map[string]svccontent.AppIdentity
}

func (r *fakeResolver) Resolve(_ context.Context, appKey string) (svccontent.AppIdentity, error) {
	return r.m[appKey], nil
}

// ——— signing ———

// hashBody mirrors auth's hashBody (SHA-256 lowercase hex of the raw body).
func hashBody(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// signHeaders computes the four X-* headers for a valid HMAC-SHA256 signature
// over the given method/path/rawQuery.
func signHeaders(method, path, rawQuery string, appKey, ts, nonceVal, secret string) map[string]string {
	svc := signature.New()
	canonical := svc.CanonicalizeQuery(rawQuery)
	sts := svc.BuildStringToSign(strings.ToUpper(method), path, canonical, hashBody(nil), ts, nonceVal)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(sts))
	return map[string]string{
		"X-App-Key":   appKey,
		"X-Timestamp": ts,
		"X-Nonce":     nonceVal,
		"X-Signature": hex.EncodeToString(mac.Sum(nil)),
	}
}

// signedTarget returns the request target and signed headers for a GET.
func signedTarget(path, rawQuery, appKey, ts, nonceVal, secret string) (string, map[string]string) {
	target := path
	if rawQuery != "" {
		target = path + "?" + rawQuery
	}
	return target, signHeaders("GET", path, rawQuery, appKey, ts, nonceVal, secret)
}

func doSigned(t *testing.T, r *gin.Engine, target string, hdrs map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return doSignedHeaders(t, r, target, hdrs, nil)
}

func doSignedHeaders(t *testing.T, r *gin.Engine, target string, hdrs map[string]string, extra map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range hdrs {
		req.Header.Set(k, v)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	r.ServeHTTP(w, req)
	return w
}

// ——— router + endpoint assembly ———

// newAPI builds a fully-wired adapter over fakes with the rate limit disabled.
// The fourth return value is the catalog service, so tests can seed password
// unlock evidence on the in-memory store.
func newAPI(t *testing.T, status int8, scope []string, dailyQuota int, vods []entity.Vod, rows ...publicapi.Row) (*gin.Engine, *Api, *fakeQuota, *publicapi.Service) {
	t.Helper()
	return newAPIWithLimits(t, status, scope, dailyQuota, 0, 0, vods, rows...)
}

// newAPIWithLimits builds a fully-wired adapter over fakes: a real auth
// middleware (fixed clock, AES protector, fake store/nonce), a real quota
// middleware over a fake quota store (rateMax/windowSec configurable), and a
// real Controller over the in-memory vod/catalog read models. It returns the
// router, the adapter, the fake quota store and the catalog service.
func newAPIWithLimits(t *testing.T, status int8, scope []string, dailyQuota, rateMax, windowSec int, vods []entity.Vod, rows ...publicapi.Row) (*gin.Engine, *Api, *fakeQuota, *publicapi.Service) {
	t.Helper()

	prot, err := credentials.NewAESProtector(bytes.Repeat([]byte{0x2a}, 32))
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	protected, err := prot.Protect(context.Background(), testSecret)
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}

	store := &fakeAuthStore{byKey: map[string]*auth.Credential{
		testAppKey: {ID: 1, ProtectedSecret: protected, Status: status, Scope: scope},
	}}
	am := auth.New(store, prot, nil, &fakeNonce{seen: map[string]bool{}}, auth.WithClock(func() time.Time {
		return time.Unix(testNowSec, 0)
	}))

	qs := newFakeQuota()
	qm := quota.NewMiddleware(quota.New(qs), rateMax, windowSec)

	vs := vodpublic.NewMemoryStore()
	for _, v := range vods {
		vs.SeedVod(v)
	}
	catSvc := publicapi.New(publicapi.NewMemoryStore(rows...))
	ctrl := svccontent.New(vodpublic.New(vs), catSvc)

	resolver := &fakeResolver{m: map[string]svccontent.AppIdentity{testAppKey: {ID: 1, DailyQuota: dailyQuota}}}
	endpoint := svccontent.NewEndpoint(am, qm, ctrl, resolver)

	api := NewApi(Deps{
		Endpoint:    endpoint,
		Lang:        langFromQuery("zh-Hans"),
		DefaultLang: func(*gin.Context) string { return "zh-Hans" },
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitOpenApiContentRouter(r.Group("/openapi/v1"), api)
	return r, api, qs, catSvc
}

// langFromQuery returns a Lang resolver that honours the v11 `lang` query
// parameter (config/lang.php detect_var='lang'), falling back to def.
func langFromQuery(def string) func(*gin.Context) string {
	return func(c *gin.Context) string {
		if v := c.Query("lang"); v != "" {
			return v
		}
		return def
	}
}

func recycled(t time.Time) *time.Time { return &t }

// ——— envelope helpers ———

type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

func decodeEnv(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return env
}

func assertOK(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Status != "ok" {
		t.Fatalf("envelope status = %q, want ok (body %s)", env.Status, w.Body.String())
	}
	if env.TraceID == "" || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id missing or header mismatch: %+v", env)
	}
	return env
}

func assertError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Status != "error" || env.Error != code {
		t.Fatalf("envelope = %+v, want status=error error=%s", env, code)
	}
	if env.TraceID == "" || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id missing or header mismatch: %+v", env)
	}
}

// assertErrorRetryAfter asserts the failure envelope plus the Retry-After
// header value (v11 conventions.md: 依赖故障 503 带 Retry-After, 429 带剩余
// 窗口秒数).
func assertErrorRetryAfter(t *testing.T, w *httptest.ResponseRecorder, status int, code, retryAfter string) {
	t.Helper()
	assertError(t, w, status, code)
	if got := w.Header().Get("Retry-After"); got != retryAfter {
		t.Fatalf("Retry-After = %q, want %q", got, retryAfter)
	}
}

// assertNoRetryAfter asserts the response carries no Retry-After header (e.g.
// open_app_quota_exceeded, which has no retry hint per openapi.yaml).
func assertNoRetryAfter(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if got := w.Header().Get("Retry-After"); got != "" {
		t.Fatalf("Retry-After = %q, want absent", got)
	}
}

// listPage is the wire shape of the pagination envelope's data.
type listPage struct {
	Items      json.RawMessage `json:"items"`
	Pagination struct {
		Page       int `json:"page"`
		PerPage    int `json:"per_page"`
		Total      int `json:"total"`
		TotalPages int `json:"total_pages"`
	} `json:"pagination"`
}

// ——— subtests ———

// testListVodVisibleOnly locks V27341's visibility predicate on the HTTP path:
// only status=1 non-recycled rows are returned, wrapped in the pagination
// envelope with the Content-Language header.
func testListVodVisibleOnly(t *testing.T) {
	now := time.Now()
	r, _, _, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota,
		[]entity.Vod{
			{ID: 1, Status: 1, Name: "visible"},
			{ID: 2, Status: 0, Name: "hidden"},
			{ID: 3, Status: 1, RecycledAt: recycled(now), Name: "recycled"},
		})

	target, hdrs := signedTarget("/openapi/v1/content/vod", "", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	env := assertOK(t, w)
	if w.Header().Get("Content-Language") != "zh-Hans" {
		t.Fatalf("Content-Language = %q, want zh-Hans", w.Header().Get("Content-Language"))
	}

	var page listPage
	if err := json.Unmarshal(env.Data, &page); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if page.Pagination.Total != 1 || page.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v, want total=1 total_pages=1", page.Pagination)
	}
	var items []vodpublic.ListItem
	if err := json.Unmarshal(page.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(items) != 1 || items[0].ID != 1 {
		t.Fatalf("items = %+v, want [id 1] (hidden and recycled excluded)", items)
	}
}

// testListArtProjection locks V27341's art dispatch and the snake_case item
// projection (publicapi.Item has no JSON tags).
func testListArtProjection(t *testing.T) {
	r, _, _, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota,
		nil,
		publicapi.Row{Kind: publicapi.KindArt, ID: 1, TypeID: 10, Status: 1, Name: "art-visible", UpdatedAt: time.Now()},
		publicapi.Row{Kind: publicapi.KindArt, ID: 2, Status: 0, Name: "art-hidden"},
	)

	target, hdrs := signedTarget("/openapi/v1/content/art", "page=1&per_page=100", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	env := assertOK(t, w)

	var page listPage
	if err := json.Unmarshal(env.Data, &page); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if page.Pagination.Total != 1 {
		t.Fatalf("total = %d, want 1 (status=0 excluded)", page.Pagination.Total)
	}
	var items []struct {
		ID     int32  `json:"id"`
		TypeID int32  `json:"type_id"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal(page.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(items) != 1 || items[0].ID != 1 || items[0].TypeID != 10 || items[0].Name != "art-visible" {
		t.Fatalf("items = %+v, want [id 1 type_id 10 art-visible]", items)
	}
}

// testListMangaProjection locks V27341's manga dispatch (the second catalog
// kind) with the same snake_case projection and visibility predicate.
func testListMangaProjection(t *testing.T) {
	r, _, _, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota,
		nil,
		publicapi.Row{Kind: publicapi.KindManga, ID: 5, TypeID: 3, Status: 1, Name: "manga-visible", UpdatedAt: time.Now()},
		publicapi.Row{Kind: publicapi.KindManga, ID: 6, Status: 0, Name: "manga-hidden"},
	)

	target, hdrs := signedTarget("/openapi/v1/content/manga", "page=1&per_page=100", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	env := assertOK(t, w)

	var page listPage
	if err := json.Unmarshal(env.Data, &page); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if page.Pagination.Total != 1 {
		t.Fatalf("total = %d, want 1 (status=0 excluded)", page.Pagination.Total)
	}
	var items []struct {
		ID   int32  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(page.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(items) != 1 || items[0].ID != 5 || items[0].Name != "manga-visible" {
		t.Fatalf("items = %+v, want [id 5 manga-visible]", items)
	}
}

// testUnknownTypeNotFound locks the V27341 default branch: a validly-signed
// request with an unknown `:type` returns 404 not_found (never a 500).
func testUnknownTypeNotFound(t *testing.T) {
	r, _, qs, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota, nil)

	target, hdrs := signedTarget("/openapi/v1/content/book", "", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	assertError(t, w, http.StatusNotFound, codeNotFound)
	// auth + quota ran (the request is validly signed); only the dispatch 404s.
	if qs.incrCount() == 0 {
		t.Fatal("quota INCR count = 0, want >0 (auth+quota ran before the default-branch 404)")
	}
}

// testBadSignatureNotReachDispatch locks the auth-before-quota-before-dispatch
// ordering: a tampered signature fails 401 open_app_signature_invalid and the
// quota counter is never incremented.
func testBadSignatureNotReachDispatch(t *testing.T) {
	r, _, qs, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota, nil)

	target, hdrs := signedTarget("/openapi/v1/content/vod", "", testAppKey, "1758300000", "n-1", testSecret)
	hdrs["X-Signature"] = strings.Repeat("0", 64)
	w := doSigned(t, r, target, hdrs)
	assertError(t, w, http.StatusUnauthorized, auth.CodeSignatureInvalid)
	if qs.incrCount() != 0 {
		t.Fatalf("quota INCR count = %d, want 0 (quota must be after auth)", qs.incrCount())
	}
}

// testScopeDenied locks the scope gate: an app granted only content:ingest is
// rejected 403 open_app_scope_denied before quota/dispatch.
func testScopeDenied(t *testing.T) {
	r, _, qs, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentIngest}, credentials.DefaultDailyQuota, nil)

	target, hdrs := signedTarget("/openapi/v1/content/vod", "", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	assertError(t, w, http.StatusForbidden, auth.CodeScopeDenied)
	if qs.incrCount() != 0 {
		t.Fatalf("quota INCR count = %d, want 0", qs.incrCount())
	}
}

// testQuotaExceeded locks the daily-quota gate: with daily_quota=1 the first
// request passes and the second (fresh nonce) is 429 open_app_quota_exceeded,
// which carries no Retry-After (openapi.yaml).
func testQuotaExceeded(t *testing.T) {
	r, _, _, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, 1,
		[]entity.Vod{{ID: 1, Status: 1, Name: "visible"}})

	target1, hdrs1 := signedTarget("/openapi/v1/content/vod", "", testAppKey, "1758300000", "n-1", testSecret)
	assertOK(t, doSigned(t, r, target1, hdrs1))

	target2, hdrs2 := signedTarget("/openapi/v1/content/vod", "", testAppKey, "1758300000", "n-2", testSecret)
	w := doSigned(t, r, target2, hdrs2)
	assertError(t, w, http.StatusTooManyRequests, quota.CodeQuotaExceeded)
	assertNoRetryAfter(t, w)
}

// testUnknownQueryKey422 locks the query-boundary 422 after the application
// gate: a validly-signed request with an unknown art query key passes auth +
// quota and then fails 422 validation_failed at the dispatch.
func testUnknownQueryKey422(t *testing.T) {
	r, _, qs, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota,
		nil, publicapi.Row{Kind: publicapi.KindArt, ID: 1, Status: 1, Name: "a"})

	target, hdrs := signedTarget("/openapi/v1/content/art", "unknown_key=x", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	if qs.incrCount() == 0 {
		t.Fatal("quota INCR count = 0, want >0 (quota ran before the dispatch 422)")
	}
}

// testDuplicateQueryLastValue422 locks the v11 `$request->get()` last-value
// semantics: a duplicated query key resolves to its last occurrence, so
// page=1&page=bad fails 422 rather than silently using the first value.
func testDuplicateQueryLastValue422(t *testing.T) {
	r, _, _, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota,
		nil, publicapi.Row{Kind: publicapi.KindArt, ID: 1, Status: 1, Name: "a"})

	target, hdrs := signedTarget("/openapi/v1/content/art", "page=1&page=bad", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
}

// testRateLimitRetryAfter locks the 先限流后配额 order and the Retry-After
// contract: with rateMax=1 the first request passes and the second (fresh
// nonce) is 429 too_many_requests with Retry-After = the remaining window.
func testRateLimitRetryAfter(t *testing.T) {
	r, _, qs, _ := newAPIWithLimits(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota, 1, 60,
		[]entity.Vod{{ID: 1, Status: 1, Name: "visible"}})

	target1, hdrs1 := signedTarget("/openapi/v1/content/vod", "", testAppKey, "1758300000", "n-1", testSecret)
	assertOK(t, doSigned(t, r, target1, hdrs1))

	target2, hdrs2 := signedTarget("/openapi/v1/content/vod", "", testAppKey, "1758300000", "n-2", testSecret)
	w := doSigned(t, r, target2, hdrs2)
	assertErrorRetryAfter(t, w, http.StatusTooManyRequests, quota.CodeTooManyRequests, "60")
	// The rate-limit rejection never reaches the quota INCR (先限流后配额): the
	// first (accepted) request is the only one to INCR the daily-quota counter.
	if qs.quotaIncrCount() != 1 {
		t.Fatalf("quota INCR count = %d, want 1 (rate limit runs first, no quota INCR on the rejected call)", qs.quotaIncrCount())
	}
}

// testShowVodVisible locks V27413's success path: a visible vod detail resolves
// with the Content-Language header.
func testShowVodVisible(t *testing.T) {
	r, _, _, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota,
		[]entity.Vod{{ID: 1, Status: 1, Name: "visible"}})

	target, hdrs := signedTarget("/openapi/v1/content/vod/1", "", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	env := assertOK(t, w)
	if w.Header().Get("Content-Language") != "zh-Hans" {
		t.Fatalf("Content-Language = %q, want zh-Hans", w.Header().Get("Content-Language"))
	}
	var d vodpublic.Detail
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if d.ID != 1 {
		t.Fatalf("detail id = %d, want 1", d.ID)
	}
}

// testShowInvisibleNotFound locks V27413's visibility rule on the detail path:
// an invisible/missing vod id is 404 not_found.
func testShowInvisibleNotFound(t *testing.T) {
	r, _, _, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota,
		[]entity.Vod{{ID: 1, Status: 1, Name: "visible"}, {ID: 2, Status: 0, Name: "hidden"}})

	for _, id := range []string{"2", "9999"} {
		target, hdrs := signedTarget("/openapi/v1/content/vod/"+id, "", testAppKey, "1758300000", "n-"+id, testSecret)
		w := doSigned(t, r, target, hdrs)
		assertError(t, w, http.StatusNotFound, codeNotFound)
	}
}

// testNonDigitID404 locks the `:id` `\d+` route shape: a non-digit id is a route
// miss (404), before auth.
func testNonDigitID404(t *testing.T) {
	r, _, _, _ := newAPI(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota, nil)

	target, hdrs := signedTarget("/openapi/v1/content/vod/abc", "", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	assertError(t, w, http.StatusNotFound, codeNotFound)
}

// testShowVodBadSignatureBearer401 locks the auth-first ordering for vod: a bad
// signature with a Bearer token must 401 open_app_signature_invalid — never 503
// dependency_unavailable — because the auth gate runs before any dispatch and
// the vod path ignores identity.
func testShowVodBadSignatureBearer401(t *testing.T) {
	r, _, _, _ := newAPIWithLimits(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota, 0, 0,
		[]entity.Vod{{ID: 1, Status: 1, Name: "visible"}})

	target, hdrs := signedTarget("/openapi/v1/content/vod/1", "", testAppKey, "1758300000", "n-1", testSecret)
	hdrs["X-Signature"] = strings.Repeat("0", 64)
	w := doSignedHeaders(t, r, target, hdrs, map[string]string{"Authorization": "Bearer tok-1"})
	assertError(t, w, http.StatusUnauthorized, auth.CodeSignatureInvalid)
}

// testShowArtBadSignatureBearer401 locks the P1 fix (auth-first ordering) for
// art/manga detail: a bad signature with a Bearer token must 401
// open_app_signature_invalid — never 503 dependency_unavailable — because the
// adapter derives only the guest identity (a pure IP computation, no member
// store read) before the Endpoint, and the Endpoint's auth gate runs first. The
// previous delivery resolved the member token before auth, so a broken member
// store surfaced this exact request as 503 instead of the contract 401.
func testShowArtBadSignatureBearer401(t *testing.T) {
	r, _, qs, _ := newAPIWithLimits(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota, 0, 0,
		nil, publicapi.Row{Kind: publicapi.KindArt, ID: 1, TypeID: 10, Status: 1, Name: "art-1"})

	target, hdrs := signedTarget("/openapi/v1/content/art/1", "", testAppKey, "1758300000", "n-1", testSecret)
	hdrs["X-Signature"] = strings.Repeat("0", 64)
	w := doSignedHeaders(t, r, target, hdrs, map[string]string{"Authorization": "Bearer tok-1"})
	assertError(t, w, http.StatusUnauthorized, auth.CodeSignatureInvalid)
	if qs.incrCount() != 0 {
		t.Fatalf("quota INCR count = %d, want 0 (auth gate ran first)", qs.incrCount())
	}
}

// testShowArtGuestIdentity locks the guest client identity on the art detail
// path: a password-locked row is `restricted` for a fresh guest identity, and
// — once the guest IP bucket holds unlock evidence — flips to unrestricted. It
// proves the adapter passes the exact v11 guest identity ("ip:<bucket>") to the
// read model (not an empty string and not a member identity: the member branch
// is the S51702 ordering gap, so a Bearer token does not produce a member read).
func testShowArtGuestIdentity(t *testing.T) {
	r, _, _, catSvc := newAPIWithLimits(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota, 0, 0,
		nil, publicapi.Row{Kind: publicapi.KindArt, ID: 1, TypeID: 10, Status: 1, Name: "art-1", Pwd: "lock"})

	target, hdrs := signedTarget("/openapi/v1/content/art/1", "", testAppKey, "1758300000", "n-1", testSecret)
	w := doSignedHeaders(t, r, target, hdrs, map[string]string{"Authorization": "Bearer tok-1"})
	env := assertOK(t, w)

	var d struct {
		ID         int32 `json:"id"`
		PwdSet     bool  `json:"pwd_set"`
		Restricted bool  `json:"restricted"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if d.ID != 1 || !d.PwdSet || !d.Restricted {
		t.Fatalf("detail = %+v, want id=1 pwd_set=true restricted=true (fresh guest identity)", d)
	}

	// Seed the guest IP bucket's unlock evidence (v11 ClientIdentity "ip:"+
	// ClientIp::rateLimitBucket(REMOTE_ADDR); httptest.NewRequest defaults the
	// remote address to 192.0.2.1, which rateLimitBucket leaves unchanged) and
	// assert the same request now reads the unlocked view.
	if err := catSvc.VerifyPassword(context.Background(), publicapi.KindArt, 1, "lock", "ip:192.0.2.1"); err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}

	target2, hdrs2 := signedTarget("/openapi/v1/content/art/1", "", testAppKey, "1758300000", "n-2", testSecret)
	w2 := doSignedHeaders(t, r, target2, hdrs2, map[string]string{"Authorization": "Bearer tok-1"})
	env2 := assertOK(t, w2)
	var d2 struct {
		PwdSet     bool `json:"pwd_set"`
		Restricted bool `json:"restricted"`
	}
	if err := json.Unmarshal(env2.Data, &d2); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if !d2.PwdSet || d2.Restricted {
		t.Fatalf("detail after guest unlock = %+v, want pwd_set=true restricted=false", d2)
	}
}

// testShowMangaGuestIdentity locks the manga detail dispatch (the second
// catalog kind) with the guest identity: a row without a password is never
// restricted.
func testShowMangaGuestIdentity(t *testing.T) {
	r, _, _, _ := newAPIWithLimits(t, credentials.StatusEnabled, []string{credentials.ScopeContentRead}, credentials.DefaultDailyQuota, 0, 0,
		nil, publicapi.Row{Kind: publicapi.KindManga, ID: 5, TypeID: 3, Status: 1, Name: "manga-1"})

	target, hdrs := signedTarget("/openapi/v1/content/manga/5", "", testAppKey, "1758300000", "n-1", testSecret)
	w := doSigned(t, r, target, hdrs)
	env := assertOK(t, w)
	if w.Header().Get("Content-Language") != "zh-Hans" {
		t.Fatalf("Content-Language = %q, want zh-Hans", w.Header().Get("Content-Language"))
	}

	var d struct {
		ID         int32 `json:"id"`
		PwdSet     bool  `json:"pwd_set"`
		Restricted bool  `json:"restricted"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if d.ID != 5 || d.PwdSet || d.Restricted {
		t.Fatalf("detail = %+v, want id=5 pwd_set=false restricted=false", d)
	}
}
