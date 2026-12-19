package cacheping

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// --- synthetic doubles ---

// fakePingClient implements the narrow valkeyPingClient surface with a
// configurable reply/error, recording every PING. It has no write commands by
// construction (the interface has only Ping).
type fakePingClient struct {
	reply string
	err   error
	calls int
}

func (f *fakePingClient) Ping(_ context.Context) *redis.StatusCmd {
	f.calls++
	return redis.NewStatusResult(f.reply, f.err)
}

// setAuthorizer implements cmsadmin.Authorizer over an already-resolved
// permissions.Set, replicating the production router/cmsadmin.casbinAuthorizer
// logic (keyMatch2 via Set.AllowsRequest). It lets the test prove that a role
// seeded from the real catalog (permissions.ConfigScopePoint("site") /
// permissions.DefaultCatalog config.update) authorizes the endpoint, and that
// a role holding only config_scope.mail does not — the exact regression the
// review flagged (a real config_scope.site holder must not be refused 403).
type setAuthorizer struct{ set *permissions.Set }

func (a setAuthorizer) Authorize(_ *gin.Context, action, scope string) bool {
	if a.set == nil {
		return false
	}
	method := http.MethodGet
	if action == cmsadmin.ActionUpdate {
		method = http.MethodPut
	}
	return a.set.AllowsRequest("/admin/config/"+scope, method)
}

// --- router + request helpers ---

// newRouter mounts the cache-ping handler alone (no identity middleware).
func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// resultFrom decodes the data field of a success envelope as a Result.
func resultFrom(t *testing.T, env envelope) Result {
	t.Helper()
	var res Result
	if err := json.Unmarshal(env.Data, &res); err != nil {
		t.Fatalf("decode result data %q: %v", env.Data, err)
	}
	return res
}

// errData returns the data.error machine code from an error envelope.
func errData(t *testing.T, env envelope) string {
	t.Helper()
	var d struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode error data %q: %v", env.Data, err)
	}
	return d.Error
}

// --- handler acceptance ---

func TestCachePingSuccessReturnsOK(t *testing.T) {
	client := &fakePingClient{reply: "PONG"}
	api := NewApi(NewValkeyPinger(client), cmsadmin.NewPointAuthorizer("config.update"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	res := resultFrom(t, env)
	if !res.OK || res.LatencyMs < 0 || res.Reason != "" {
		t.Fatalf("result = %+v, want ok=true latency>=0 reason empty", res)
	}
	if client.calls != 1 {
		t.Fatalf("ping calls = %d, want 1", client.calls)
	}
}

func TestCachePingScopePointAllows(t *testing.T) {
	client := &fakePingClient{reply: "PONG"}
	api := NewApi(NewValkeyPinger(client), cmsadmin.NewPointAuthorizer("config_scope.site"))
	r := newRouter(api)

	w, _ := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if client.calls != 1 {
		t.Fatalf("ping calls = %d, want 1", client.calls)
	}
}

func TestCachePingWildcardAllows(t *testing.T) {
	client := &fakePingClient{reply: "PONG"}
	api := NewApi(NewValkeyPinger(client), cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, _ := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if client.calls != 1 {
		t.Fatalf("ping calls = %d, want 1", client.calls)
	}
}

func TestCachePingNoPermission403(t *testing.T) {
	client := &fakePingClient{reply: "PONG"}
	api := NewApi(NewValkeyPinger(client), cmsadmin.NewPointAuthorizer("config.read"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(t, env) != "forbidden" {
		t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
	}
	if client.calls != 0 {
		t.Fatalf("ping calls = %d, want 0 (no side effect on deny)", client.calls)
	}
}

func TestCachePingNilAuthorizerDefaultDeny403(t *testing.T) {
	client := &fakePingClient{reply: "PONG"}
	api := NewApi(NewValkeyPinger(client), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if env.Code != 7 || errData(t, env) != "forbidden" {
		t.Fatalf("envelope = %+v, want forbidden", env)
	}
	if client.calls != 0 {
		t.Fatalf("ping calls = %d, want 0", client.calls)
	}
}

func TestCachePingDenyPrecedesPing(t *testing.T) {
	// A denied request must be 403 even with a malformed body, and never ping.
	client := &fakePingClient{reply: "PONG"}
	api := NewApi(NewValkeyPinger(client), cmsadmin.NewPointAuthorizer("config.read"))
	r := newRouter(api)

	w, _ := do(t, r, http.MethodPost, "/admin/system/cache-ping", `{bad json`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (permission before body)", w.Code)
	}
	if client.calls != 0 {
		t.Fatalf("ping calls = %d, want 0", client.calls)
	}
}

func TestCachePingValkeyDownReturnsOKFalse(t *testing.T) {
	// A reachable-but-failing connection is a successful test that discovered
	// a failure: HTTP 200 with ok=false and the reason, never a fake ok=true.
	client := &fakePingClient{err: errors.New("dial tcp 127.0.0.1:6379: connection refused")}
	api := NewApi(NewValkeyPinger(client), cmsadmin.NewPointAuthorizer("config.update"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	res := resultFrom(t, env)
	if res.OK {
		t.Fatalf("result = %+v, want ok=false on ping failure", res)
	}
	if res.Reason == "" {
		t.Fatalf("reason = %q, want non-empty failure reason", res.Reason)
	}
}

func TestCachePingValkeyMissingReturnsOKFalse(t *testing.T) {
	// A nil command surface (missing dependency) must fail closed: ok=false
	// with a clear reason, never a fake success.
	pinger := NewValkeyPingerFromRedis(nil)
	api := NewApi(pinger, cmsadmin.NewPointAuthorizer("config.update"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	res := resultFrom(t, env)
	if res.OK {
		t.Fatalf("result = %+v, want ok=false on missing dependency", res)
	}
	if res.Reason != reasonNotConfigured {
		t.Fatalf("reason = %q, want %q", res.Reason, reasonNotConfigured)
	}
}

func TestCachePingNilPingerReturns500(t *testing.T) {
	api := NewApi(nil, cmsadmin.NewPointAuthorizer("config.update"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if env.Code != 7 || errData(t, env) != "internal_error" {
		t.Fatalf("envelope = %+v, want internal_error", env)
	}
}

// TestCachePingPermissionMatrix pins the v11 OR semantics over the shared
// PointAuthorizer (config.update | config_scope.site | "*" allow; anything
// else — including config.read and config_scope.mail — is 403).
func TestCachePingPermissionMatrix(t *testing.T) {
	cases := []struct {
		name   string
		points []string
		want   int
	}{
		{name: "coarse_update_allows", points: []string{"config.update"}, want: http.StatusOK},
		{name: "scope_site_allows", points: []string{"config_scope.site"}, want: http.StatusOK},
		{name: "wildcard_allows", points: []string{"*"}, want: http.StatusOK},
		{name: "coarse_read_denies", points: []string{"config.read"}, want: http.StatusForbidden},
		{name: "scope_mail_denies", points: []string{"config_scope.mail"}, want: http.StatusForbidden},
		{name: "empty_denies", points: nil, want: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakePingClient{reply: "PONG"}
			api := NewApi(NewValkeyPinger(client), cmsadmin.NewPointAuthorizer(tc.points...))
			r := newRouter(api)
			w, _ := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusForbidden && client.calls != 0 {
				t.Fatalf("denied request pinged %d times, want 0", client.calls)
			}
			if tc.want == http.StatusOK && client.calls != 1 {
				t.Fatalf("allowed request pinged %d times, want 1", client.calls)
			}
		})
	}
}

// TestCachePingRealCatalogResolution proves the production authorization path:
// a permission set resolved from the real catalog (permissions.DefaultCatalog's
// config.update, and permissions.ConfigScopePoint("site")) authorizes the
// endpoint via the production casbinAuthorizer semantics (Set.AllowsRequest on
// /admin/config/site PUT), while config_scope.mail does not. This is the
// regression guard for the prior review finding that a real config_scope.site
// holder was refused 403.
func TestCachePingRealCatalogResolution(t *testing.T) {
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("default catalog: %v", err)
	}
	configUpdate, err := cat.Resolve([]string{"config.update"})
	if err != nil {
		t.Fatalf("resolve config.update: %v", err)
	}
	scopeSite := permissions.NewSet(permissions.ConfigScopePoint("site").Actions...)
	scopeMail := permissions.NewSet(permissions.ConfigScopePoint("mail").Actions...)

	cases := []struct {
		name string
		set  *permissions.Set
		want int
	}{
		{name: "config_update_from_catalog_allows", set: configUpdate, want: http.StatusOK},
		{name: "config_scope_site_from_catalog_allows", set: scopeSite, want: http.StatusOK},
		{name: "config_scope_mail_denies", set: scopeMail, want: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakePingClient{reply: "PONG"}
			api := NewApi(NewValkeyPinger(client), setAuthorizer{set: tc.set})
			r := newRouter(api)
			w, _ := do(t, r, http.MethodPost, "/admin/system/cache-ping", "")
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusForbidden && client.calls != 0 {
				t.Fatalf("denied request pinged %d times, want 0", client.calls)
			}
			if tc.want == http.StatusOK && client.calls != 1 {
				t.Fatalf("allowed request pinged %d times, want 1", client.calls)
			}
		})
	}
}

// testIdentityGate is a synthetic replica of the production 401 boundary
// (router/cmsadmin.buildConfigIdentityGate, which sits behind JWTAuth): a
// request without an admin identity is refused 401 before the handler runs. It
// lets the slice test prove the full chain maps no-token → 401 (identity gate)
// and no-permission → 403 (handler authorizer), without depending on the real
// JWTAuth middleware (integrator wiring).
func testIdentityGate(c *gin.Context) {
	if c.GetHeader("x-test-admin-id") == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, response.Response{
			Code: response.ERROR,
			Data: gin.H{"error": "unauthorized"},
			Msg:  "未登录或身份无效",
		})
		return
	}
	c.Next()
}

// TestCachePingNoToken401 demonstrates the 401 boundary: with the production
// identity gate mounted (synthetic replica), a request without an identity is
// refused 401 and the pinger is never reached; a request with an identity but
// no permission falls through the gate and is refused 403 by the handler.
func TestCachePingNoToken401(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/admin")
	g.Use(testIdentityGate)
	api := NewApi(NewValkeyPinger(&fakePingClient{reply: "PONG"}), cmsadmin.NewPointAuthorizer("config.update"))
	InitRouter(g, api)

	// No identity header → 401, pinger never reached.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/admin/system/cache-ping", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no-identity status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode 401 body %q: %v", w.Body.String(), err)
	}
	if env.Code != 7 || errData(t, env) != "unauthorized" {
		t.Fatalf("401 envelope = %+v, want code 7 / error unauthorized", env)
	}

	// Identity present but no permission → gate passes, handler returns 403.
	client := &fakePingClient{reply: "PONG"}
	r2 := gin.New()
	g2 := r2.Group("/admin")
	g2.Use(testIdentityGate)
	api2 := NewApi(NewValkeyPinger(client), cmsadmin.NewPointAuthorizer("config.read"))
	InitRouter(g2, api2)
	req := httptest.NewRequest(http.MethodPost, "/admin/system/cache-ping", nil)
	req.Header.Set("x-test-admin-id", "7")
	w2 := httptest.NewRecorder()
	r2.ServeHTTP(w2, req)
	if w2.Code != http.StatusForbidden {
		t.Fatalf("no-permission status = %d, want 403 (body %s)", w2.Code, w2.Body.String())
	}
	if client.calls != 0 {
		t.Fatalf("ping calls = %d, want 0 (denied request must not ping)", client.calls)
	}
}

// --- ValkeyPinger unit tests (real pinger over a synthetic client) ---

func TestValkeyPingerPongOK(t *testing.T) {
	client := &fakePingClient{reply: "PONG"}
	p := NewValkeyPinger(client)

	res := p.Ping(context.Background())
	if !res.OK || res.LatencyMs < 0 || res.Reason != "" {
		t.Fatalf("result = %+v, want ok=true", res)
	}
	if client.calls != 1 {
		t.Fatalf("ping calls = %d, want 1", client.calls)
	}
}

func TestValkeyPingerPongCaseInsensitive(t *testing.T) {
	// v11 stripos($reply, 'PONG') is case-insensitive.
	client := &fakePingClient{reply: "pong"}
	p := NewValkeyPinger(client)

	if res := p.Ping(context.Background()); !res.OK {
		t.Fatalf("result = %+v, want ok=true for lowercase pong", res)
	}
}

func TestValkeyPingerUnexpectedReply(t *testing.T) {
	client := &fakePingClient{reply: "HELLO"}
	p := NewValkeyPinger(client)

	res := p.Ping(context.Background())
	if res.OK || res.Reason != reasonUnexpectedReply {
		t.Fatalf("result = %+v, want ok=false reason=unexpected reply", res)
	}
}

func TestValkeyPingerError(t *testing.T) {
	client := &fakePingClient{err: errors.New("context deadline exceeded")}
	p := NewValkeyPinger(client)

	res := p.Ping(context.Background())
	if res.OK || res.Reason != "context deadline exceeded" {
		t.Fatalf("result = %+v, want ok=false reason preserved", res)
	}
}

func TestValkeyPingerNilClientFailsClosed(t *testing.T) {
	p := NewValkeyPinger(nil)

	res := p.Ping(context.Background())
	if res.OK || res.Reason != reasonNotConfigured {
		t.Fatalf("result = %+v, want ok=false reason=%s", res, reasonNotConfigured)
	}
}

func TestValkeyPingerFromRedisNilFailsClosed(t *testing.T) {
	p := NewValkeyPingerFromRedis(nil)
	if p == nil {
		t.Fatal("NewValkeyPingerFromRedis(nil) returned nil Pinger")
	}
	if res := p.Ping(context.Background()); res.OK {
		t.Fatalf("result = %+v, want ok=false on nil redis client", res)
	}
}

func TestValkeyPingerTruncatesReason(t *testing.T) {
	long := strings.Repeat("x", 250)
	client := &fakePingClient{err: errors.New(long)}
	p := NewValkeyPinger(client)

	res := p.Ping(context.Background())
	if len([]rune(res.Reason)) != reasonMaxLen {
		t.Fatalf("reason rune length = %d, want %d", len([]rune(res.Reason)), reasonMaxLen)
	}
	if res.Reason != strings.Repeat("x", reasonMaxLen) {
		t.Fatalf("reason not truncated to first %d runes", reasonMaxLen)
	}
}

// TestValkeyPingerIsReadOnly pins that the pinger issues exactly one PING and
// nothing else: the narrow valkeyPingClient surface has no write command, and
// the fake records a single Ping call with no key mutation.
func TestValkeyPingerIsReadOnly(t *testing.T) {
	client := &fakePingClient{reply: "PONG"}
	p := NewValkeyPinger(client)

	if res := p.Ping(context.Background()); !res.OK {
		t.Fatalf("result = %+v, want ok", res)
	}
	if client.calls != 1 {
		t.Fatalf("ping calls = %d, want exactly 1 (read-only)", client.calls)
	}
}

// TestLatencyMsRounds pins the v11 rounding semantics: 1.5 ms rounds to 2
// (v11 round), not 1 (Go's truncating Milliseconds); 1.499 ms rounds to 1.
func TestLatencyMsRounds(t *testing.T) {
	cases := []struct {
		name string
		d    time.Duration
		want int64
	}{
		{name: "zero", d: 0, want: 0},
		{name: "half_ms_rounds_down", d: 499 * time.Microsecond, want: 0},
		{name: "half_ms_rounds_up", d: 500 * time.Microsecond, want: 1},
		{name: "one_and_half_ms_rounds_up", d: 1500 * time.Microsecond, want: 2},
		{name: "just_under_two_ms", d: 1999 * time.Microsecond, want: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := latencyMs(tc.d); got != tc.want {
				t.Fatalf("latencyMs(%v) = %d, want %d", tc.d, got, tc.want)
			}
		})
	}
}
