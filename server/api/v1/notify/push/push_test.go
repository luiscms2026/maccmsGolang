package push

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/subscription"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/unsubscribe"
	"github.com/gin-gonic/gin"
)

// --- test doubles ---

// fakeConfig is a synthetic WebpushConfigSource.
type fakeConfig struct {
	cfg WebpushConfig
	err error
}

func (f fakeConfig) Webpush(context.Context) (WebpushConfig, error) { return f.cfg, f.err }

// limiterCall records one Assert invocation.
type limiterCall struct {
	domain, identity string
	max, windowSec   int
}

// fakeLimiter records every Assert call and enforces a fixed-window counter per
// (domain, identity) so tests can assert both the identity used and the 429
// overflow behaviour. max<=0 || windowSec<=0 disables the limit.
type fakeLimiter struct {
	mu     sync.Mutex
	calls  []limiterCall
	counts map[string]int
}

var errRateLimited = errors.New("rate limited")

func (l *fakeLimiter) Assert(domain, identity string, max, windowSec int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, limiterCall{domain, identity, max, windowSec})
	if l.counts == nil {
		l.counts = map[string]int{}
	}
	key := domain + ":" + identity
	l.counts[key]++
	if max > 0 && windowSec > 0 && l.counts[key] > max {
		return errRateLimited
	}
	return nil
}

func (l *fakeLimiter) callCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.calls)
}

func (l *fakeLimiter) lastCall() limiterCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.calls) == 0 {
		return limiterCall{}
	}
	return l.calls[len(l.calls)-1]
}

// headerUserResolver returns the configured member id when the request carries an
// Authorization header (the optional-login analogue), else 0 for a guest.
type headerUserResolver struct{ id int64 }

func (h headerUserResolver) ResolveUser(c *gin.Context) int64 {
	if c.GetHeader("Authorization") != "" {
		return h.id
	}
	return 0
}

// --- test scaffolding ---

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// apiEnvelope is the frontend success/failure envelope.
type apiEnvelope struct {
	Status  string         `json:"status"`
	Data    map[string]any `json:"data"`
	Error   string         `json:"error"`
	Message string         `json:"message"`
	TraceID string         `json:"trace_id"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string, hdr map[string]string) (*httptest.ResponseRecorder, apiEnvelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	req.RemoteAddr = "203.0.113.5:1234" // TEST-NET-3, deterministic source IP
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env apiEnvelope
	if len(w.Body.Bytes()) > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

func readyConfig(timespan int) WebpushConfig {
	return WebpushConfig{Enabled: true, VapidPublicKey: "pub-key", SubscribeTimespan: timespan}
}

// --- 验收 V35240: GET /api/push/vapid ---

func TestVapidReturnsPublicKeyWhenReady(t *testing.T) {
	api := NewApi(fakeConfig{cfg: WebpushConfig{Enabled: true, VapidPublicKey: "public-key-value"}}, nil, nil, nil, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/api/push/vapid", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if env.Data["enabled"] != float64(1) {
		t.Fatalf("enabled = %#v, want 1", env.Data["enabled"])
	}
	if env.Data["vapid_public"] != "public-key-value" {
		t.Fatalf("vapid_public = %#v, want public-key-value", env.Data["vapid_public"])
	}
	if len(env.Data) != 2 {
		t.Fatalf("data keys = %#v, want exactly enabled + vapid_public", env.Data)
	}
}

func TestVapidReturnsDisabledWhenSwitchOff(t *testing.T) {
	api := NewApi(fakeConfig{cfg: WebpushConfig{Enabled: false, VapidPublicKey: "public-key-value"}}, nil, nil, nil, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/api/push/vapid", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if env.Data["enabled"] != float64(0) || env.Data["vapid_public"] != "" {
		t.Fatalf("data = %#v, want enabled=0 vapid_public=\"\"", env.Data)
	}
}

func TestVapidReturnsDisabledWhenPublicKeyEmpty(t *testing.T) {
	api := NewApi(fakeConfig{cfg: WebpushConfig{Enabled: true, VapidPublicKey: ""}}, nil, nil, nil, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/api/push/vapid", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if env.Data["enabled"] != float64(0) || env.Data["vapid_public"] != "" {
		t.Fatalf("data = %#v, want enabled=0 vapid_public=\"\" (empty key not ready)", env.Data)
	}
}

func TestVapidNeverLeaksPrivateKeyOrSubject(t *testing.T) {
	// The private key/subject are not even part of WebpushConfig, but the test
	// asserts the wire response never contains those names or a secret value.
	api := NewApi(fakeConfig{cfg: WebpushConfig{Enabled: true, VapidPublicKey: "public-key-value"}}, nil, nil, nil, nil)
	r := newRouter(api)

	w, _ := do(t, r, http.MethodGet, "/api/push/vapid", "", nil)
	body := w.Body.String()
	for _, forbidden := range []string{"vapid_private_key", "vapid_subject", "private-secret-value", "mailto:secret@example.com"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("response leaked %q: %s", forbidden, body)
		}
	}
}

// --- 验收 V35271: POST /api/push/subscribe ---

func TestSubscribeGuestIdempotentUpsert(t *testing.T) {
	subs := subscription.NewMemoryStore()
	limiter := &fakeLimiter{}
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, limiter, subs, unsubscribe.NewMemoryStore(), nil)
	r := newRouter(api)

	endpoint := "https://203.0.113.10/ep/uniq"
	body1 := `{"endpoint":"` + endpoint + `","p256dh":"p256dh-value-1","auth":"auth-value-1"}`
	body2 := `{"endpoint":"` + endpoint + `","p256dh":"p256dh-value-2","auth":"auth-value-2"}`

	if w, _ := do(t, r, http.MethodPost, "/api/push/subscribe", body1, nil); w.Code != http.StatusNoContent {
		t.Fatalf("first subscribe: expected 204, got %d (body %s)", w.Code, w.Body.String())
	}
	if w, _ := do(t, r, http.MethodPost, "/api/push/subscribe", body2, nil); w.Code != http.StatusNoContent {
		t.Fatalf("repeat subscribe: expected 204, got %d (body %s)", w.Code, w.Body.String())
	}

	rows := subs.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want exactly 1 (no second row)", len(rows))
	}
	if rows[0].UserID != 0 {
		t.Fatalf("user_id = %d, want 0 (guest)", rows[0].UserID)
	}
	if rows[0].P256DH != "p256dh-value-2" {
		t.Fatalf("p256dh = %q, want refreshed to p256dh-value-2", rows[0].P256DH)
	}
	if rows[0].Auth != "auth-value-2" {
		t.Fatalf("auth = %q, want refreshed to auth-value-2", rows[0].Auth)
	}
}

func TestSubscribeMemberAndGuestAreSeparateRows(t *testing.T) {
	subs := subscription.NewMemoryStore()
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, &fakeLimiter{}, subs, unsubscribe.NewMemoryStore(), headerUserResolver{id: 42})
	r := newRouter(api)

	endpoint := "https://203.0.113.10/ep/uniq"
	body := `{"endpoint":"` + endpoint + `","p256dh":"p","auth":"a"}`

	// guest (no Authorization header)
	if w, _ := do(t, r, http.MethodPost, "/api/push/subscribe", body, nil); w.Code != http.StatusNoContent {
		t.Fatalf("guest subscribe: expected 204, got %d", w.Code)
	}
	// member
	if w, _ := do(t, r, http.MethodPost, "/api/push/subscribe", body, map[string]string{"Authorization": "Bearer x"}); w.Code != http.StatusNoContent {
		t.Fatalf("member subscribe: expected 204, got %d", w.Code)
	}

	rows := subs.Snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (guest + member independent)", len(rows))
	}
	seen := map[int64]bool{}
	for _, row := range rows {
		seen[row.UserID] = true
	}
	if !seen[0] || !seen[42] {
		t.Fatalf("user_ids = %#v, want both 0 and 42", seen)
	}
}

func TestSubscribeHttpEndpointBlocked(t *testing.T) {
	subs := subscription.NewMemoryStore()
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, &fakeLimiter{}, subs, unsubscribe.NewMemoryStore(), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/api/push/subscribe",
		`{"endpoint":"http://127.0.0.1/x","p256dh":"p","auth":"a"}`, nil)
	if w.Code != http.StatusUnprocessableEntity || env.Error != "push_endpoint_blocked" {
		t.Fatalf("expected 422 push_endpoint_blocked, got %d %#v", w.Code, env)
	}
	if len(subs.Snapshot()) != 0 {
		t.Fatalf("blocked endpoint must not be stored")
	}
}

func TestSubscribeHttpsLoopbackBlocked(t *testing.T) {
	subs := subscription.NewMemoryStore()
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, &fakeLimiter{}, subs, unsubscribe.NewMemoryStore(), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/api/push/subscribe",
		`{"endpoint":"https://127.0.0.1/x","p256dh":"p","auth":"a"}`, nil)
	if w.Code != http.StatusUnprocessableEntity || env.Error != "push_endpoint_blocked" {
		t.Fatalf("expected 422 push_endpoint_blocked, got %d %#v", w.Code, env)
	}
	if len(subs.Snapshot()) != 0 {
		t.Fatalf("blocked loopback endpoint must not be stored")
	}
}

func TestSubscribeDomainEndpointStored(t *testing.T) {
	subs := subscription.NewMemoryStore()
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, &fakeLimiter{}, subs, unsubscribe.NewMemoryStore(), nil)
	r := newRouter(api)

	w, _ := do(t, r, http.MethodPost, "/api/push/subscribe",
		`{"endpoint":"https://push.always-unresolvable.example.test/ep/x","p256dh":"p","auth":"a"}`, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d (body %s)", w.Code, w.Body.String())
	}
	rows := subs.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("domain endpoint must be stored (no DNS at entry layer); rows=%d", len(rows))
	}
}

func TestSubscribeMissingFieldsValidationFailed(t *testing.T) {
	subs := subscription.NewMemoryStore()
	limiter := &fakeLimiter{}
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, limiter, subs, unsubscribe.NewMemoryStore(), nil)
	r := newRouter(api)

	cases := map[string]string{
		"missing p256dh/auth": `{"endpoint":"https://203.0.113.10/x"}`,
		"empty p256dh":        `{"endpoint":"https://203.0.113.10/x","p256dh":"","auth":"a"}`,
		"empty auth":          `{"endpoint":"https://203.0.113.10/x","p256dh":"p","auth":""}`,
		"endpoint not a url":  `{"endpoint":"not-a-url","p256dh":"p","auth":"a"}`,
		"endpoint too long":   `{"endpoint":"https://` + strings.Repeat("a", 513) + `","p256dh":"p","auth":"a"}`,
		"not json":            `{`,
	}
	for name, body := range cases {
		w, env := do(t, r, http.MethodPost, "/api/push/subscribe", body, nil)
		if w.Code != http.StatusUnprocessableEntity || env.Error != "validation_failed" {
			t.Fatalf("case %q: expected 422 validation_failed, got %d %#v", name, w.Code, env)
		}
	}
	if len(subs.Snapshot()) != 0 || limiter.callCount() != 0 {
		t.Fatalf("invalid input must not write the store nor hit the rate limiter")
	}
}

func TestSubscribeDisabledForbidden(t *testing.T) {
	subs := subscription.NewMemoryStore()
	limiter := &fakeLimiter{}
	api := NewApi(fakeConfig{cfg: WebpushConfig{Enabled: false, VapidPublicKey: "pub-key", SubscribeTimespan: 0}}, limiter, subs, unsubscribe.NewMemoryStore(), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/api/push/subscribe",
		`{"endpoint":"https://203.0.113.10/x","p256dh":"p","auth":"a"}`, nil)
	if w.Code != http.StatusForbidden || env.Error != "push_disabled" {
		t.Fatalf("expected 403 push_disabled, got %d %#v", w.Code, env)
	}
	if len(subs.Snapshot()) != 0 || limiter.callCount() != 0 {
		t.Fatalf("disabled webpush must not write the store nor hit the rate limiter")
	}
}

func TestSubscribeRateLimited429(t *testing.T) {
	subs := subscription.NewMemoryStore()
	limiter := &fakeLimiter{}
	api := NewApi(fakeConfig{cfg: readyConfig(60)}, limiter, subs, unsubscribe.NewMemoryStore(), nil)
	r := newRouter(api)

	body1 := `{"endpoint":"https://203.0.113.10/ep/1","p256dh":"p","auth":"a"}`
	body2 := `{"endpoint":"https://203.0.113.10/ep/2","p256dh":"p","auth":"a"}`

	if w, _ := do(t, r, http.MethodPost, "/api/push/subscribe", body1, nil); w.Code != http.StatusNoContent {
		t.Fatalf("first subscribe: expected 204, got %d", w.Code)
	}
	w2, env2 := do(t, r, http.MethodPost, "/api/push/subscribe", body2, nil)
	if w2.Code != http.StatusTooManyRequests || env2.Error != "too_many_requests" {
		t.Fatalf("second subscribe (same IP): expected 429 too_many_requests, got %d %#v", w2.Code, env2)
	}

	rows := subs.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1 (only the first, accepted subscribe)", len(rows))
	}
	if rows[0].Endpoint != "https://203.0.113.10/ep/1" {
		t.Fatalf("stored endpoint = %q, want the first one", rows[0].Endpoint)
	}
}

func TestSubscribeRateLimitIdentityUsesSourceIP(t *testing.T) {
	subs := subscription.NewMemoryStore()
	limiter := &fakeLimiter{}
	api := NewApi(fakeConfig{cfg: readyConfig(60)}, limiter, subs, unsubscribe.NewMemoryStore(), nil)
	r := newRouter(api)

	if w, _ := do(t, r, http.MethodPost, "/api/push/subscribe",
		`{"endpoint":"https://203.0.113.10/x","p256dh":"p","auth":"a"}`, nil); w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", w.Code)
	}

	call := limiter.lastCall()
	if call.domain != "push_subscribe" {
		t.Fatalf("domain = %q, want push_subscribe", call.domain)
	}
	if call.identity != "ip:203.0.113.5" {
		t.Fatalf("identity = %q, want ip:203.0.113.5", call.identity)
	}
	if call.max != 1 || call.windowSec != 60 {
		t.Fatalf("max/window = %d/%d, want 1/60", call.max, call.windowSec)
	}
}

// --- 验收 V35368: DELETE /api/push/subscribe ---

func TestUnsubscribeDeletesExactRow(t *testing.T) {
	unsub := unsubscribe.NewMemoryStore(unsubscribe.Subscription{UserID: 0, Endpoint: "https://203.0.113.10/ep/x"})
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, &fakeLimiter{}, subscription.NewMemoryStore(), unsub, nil)
	r := newRouter(api)

	w, _ := do(t, r, http.MethodDelete, "/api/push/subscribe",
		`{"endpoint":"https://203.0.113.10/ep/x"}`, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d (body %s)", w.Code, w.Body.String())
	}
	if len(unsub.Snapshot()) != 0 {
		t.Fatalf("row not deleted")
	}
}

func TestUnsubscribeMissingIsIdempotent204(t *testing.T) {
	unsub := unsubscribe.NewMemoryStore()
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, &fakeLimiter{}, subscription.NewMemoryStore(), unsub, nil)
	r := newRouter(api)

	for i := 0; i < 2; i++ {
		w, _ := do(t, r, http.MethodDelete, "/api/push/subscribe",
			`{"endpoint":"https://203.0.113.10/ep/absent"}`, nil)
		if w.Code != http.StatusNoContent {
			t.Fatalf("delete %d: expected 204, got %d", i+1, w.Code)
		}
	}
}

func TestUnsubscribeExactUserEndpointMatch(t *testing.T) {
	unsub := unsubscribe.NewMemoryStore(
		unsubscribe.Subscription{UserID: 0, Endpoint: "https://203.0.113.10/ep/x"},
		unsubscribe.Subscription{UserID: 42, Endpoint: "https://203.0.113.10/ep/x"},
	)
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, &fakeLimiter{}, subscription.NewMemoryStore(), unsub, headerUserResolver{id: 42})
	r := newRouter(api)

	// member 42 deletes only its own row.
	w, _ := do(t, r, http.MethodDelete, "/api/push/subscribe",
		`{"endpoint":"https://203.0.113.10/ep/x"}`, map[string]string{"Authorization": "Bearer x"})
	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", w.Code)
	}
	rows := unsub.Snapshot()
	if len(rows) != 1 || rows[0].UserID != 0 {
		t.Fatalf("rows = %+v, want only the guest row (user_id=0) remaining", rows)
	}
}

func TestUnsubscribeMissingEndpointValidationFailed(t *testing.T) {
	unsub := unsubscribe.NewMemoryStore(unsubscribe.Subscription{UserID: 0, Endpoint: "https://203.0.113.10/ep/x"})
	api := NewApi(fakeConfig{cfg: readyConfig(0)}, &fakeLimiter{}, subscription.NewMemoryStore(), unsub, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/api/push/subscribe", `{}`, nil)
	if w.Code != http.StatusUnprocessableEntity || env.Error != "validation_failed" {
		t.Fatalf("expected 422 validation_failed, got %d %#v", w.Code, env)
	}
	if len(unsub.Snapshot()) != 1 {
		t.Fatalf("validation failure must not delete anything")
	}
}

// --- pure helper ---

func TestRateLimitBucket(t *testing.T) {
	cases := map[string]string{
		"203.0.113.5":        "203.0.113.5",           // IPv4 verbatim
		"::ffff:203.0.113.5": "203.0.113.5",           // IPv4-mapped IPv6 unmapped
		"2001:db8::1":        "20010db800000000::/64", // IPv6 /64 aggregate
		"2001:db8:0:1::abcd": "20010db800000001::/64",
		"not-an-ip":          "not-an-ip", // invalid verbatim
	}
	for in, want := range cases {
		if got := rateLimitBucket(in); got != want {
			t.Fatalf("rateLimitBucket(%q) = %q, want %q", in, got, want)
		}
	}
}
