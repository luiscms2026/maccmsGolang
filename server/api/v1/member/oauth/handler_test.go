package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	svcoauth "github.com/flipped-aurora/gin-vue-admin/server/service/member/oauth"
	"github.com/gin-gonic/gin"
)

// --- synthetic test doubles (no DB / cache / network) ---

type memStateStore struct {
	mu     sync.Mutex
	seq    int
	states map[string]string // state -> provider
}

func newMemStateStore() *memStateStore {
	return &memStateStore{states: make(map[string]string)}
}

func (m *memStateStore) Create(_ context.Context, provider string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	state := fmt.Sprintf("state-%d", m.seq)
	m.states[state] = provider
	return state, nil
}

func (m *memStateStore) Consume(_ context.Context, state string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	provider, ok := m.states[state]
	if !ok {
		return "", false, nil
	}
	delete(m.states, state)
	return provider, true, nil
}

// failingStateStore forces Create/Consume to fail (the Valkey-down simulation).
type failingStateStore struct {
	err error
}

func (f failingStateStore) Create(context.Context, string) (string, error) { return "", f.err }
func (f failingStateStore) Consume(context.Context, string) (string, bool, error) {
	return "", false, f.err
}

type stubDriver struct {
	authorizeURL string
	profile      svcoauth.Profile
	err          error
}

func (d stubDriver) BuildAuthorizeURL(state, redirectURI string) string {
	return d.authorizeURL + "?state=" + state + "&redirect_uri=" + redirectURI
}

func (d stubDriver) FetchProfile(_ context.Context, _, _ string) (svcoauth.Profile, error) {
	return d.profile, d.err
}

func driverFactory(drivers map[string]svcoauth.Driver) svcoauth.DriverFactory {
	return func(provider string) (svcoauth.Driver, error) {
		d, ok := drivers[provider]
		if !ok {
			return nil, svcoauth.ErrProviderUnsupported
		}
		return d, nil
	}
}

type stubTokenIssuer struct {
	token     string
	expiresIn int
}

func (s *stubTokenIssuer) IssueOAuthLoginToken(_ context.Context, _ uint32, _ string) (string, int, error) {
	return s.token, s.expiresIn, nil
}

type stubInviteCode struct{}

func (stubInviteCode) AssignCode(context.Context, uint32) error { return nil }

var fullConfig = svcoauth.Config{
	GithubClientID:     "gh-id",
	GithubClientSecret: "gh-secret",
	GiteeClientID:      "gt-id",
	GiteeClientSecret:  "gt-secret",
	QQClientID:         "qq-id",
	QQClientSecret:     "qq-secret",
	QQStatus:           true,
	WeixinClientID:     "wx-id",
	WeixinClientSecret: "wx-secret",
	WeixinStatus:       true,
}

func githubProfile(openid, email string) svcoauth.Profile {
	return svcoauth.Profile{OpenID: openid, Email: email, Nickname: "Octo"}
}

func testDeps(profile svcoauth.Profile) svcoauth.Deps {
	return svcoauth.Deps{
		StateStore:  newMemStateStore(),
		RedirectURI: func(p string) string { return "https://example.test/cb/" + p },
		Tokens:      &stubTokenIssuer{token: "tok-64-hex", expiresIn: 7200},
		InviteCode:  stubInviteCode{},
		OAuthConfig: func() svcoauth.Config { return fullConfig },
		UserConfig:  func() svcoauth.UserConfig { return svcoauth.UserConfig{} },
		Drivers: driverFactory(map[string]svcoauth.Driver{
			svcoauth.ProviderGithub: stubDriver{authorizeURL: "https://github.com/login/oauth/authorize", profile: profile},
			svcoauth.ProviderGitee:  stubDriver{authorizeURL: "https://gitee.com/oauth/authorize", profile: profile},
		}),
	}
}

// fakeUserResolver is the injectable bearer-auth resolver for the adapter.
type fakeUserResolver struct {
	uid uint32
	ok  bool
	err error
}

func (f *fakeUserResolver) ResolveUser(*gin.Context) (uint32, bool, error) {
	return f.uid, f.ok, f.err
}

// newTestRouter builds a gin engine with the adapter mounted on /api and the
// given service + resolver.
func newTestRouter(svc Service, users UserResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc, users))
	return r
}

func doJSON(t *testing.T, r http.Handler, method, path string, headers map[string]string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd *strings.Reader
	if body == "" {
		rd = strings.NewReader("")
	} else {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// decodeEnvelope decodes a v11 envelope response body.
func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody=%q", err, w.Body.String())
	}
	return out
}

func mustCreateState(t *testing.T, ss svcoauth.StateStore, provider string) string {
	t.Helper()
	state, err := ss.Create(context.Background(), provider)
	if err != nil {
		t.Fatalf("create state: %v", err)
	}
	return state
}

// --- providers ---

func TestProvidersConfiguredAndUnconfigured(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), svcoauth.Deps{
		OAuthConfig: func() svcoauth.Config {
			return svcoauth.Config{GithubClientID: "a", GithubClientSecret: "b"}
		},
	})
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/oauth/providers", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	data := env["data"].(map[string]any)
	providers := data["providers"].([]any)
	if len(providers) != 1 || providers[0] != "github" {
		t.Fatalf("providers = %v, want [github]", providers)
	}
	// The unconfigured channel (gitee) must not be advertised.
	body := w.Body.String()
	if strings.Contains(body, "gitee") {
		t.Fatalf("unconfigured gitee leaked into providers: %s", body)
	}
}

func TestProvidersNeverLeaksCredentials(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), svcoauth.Deps{
		OAuthConfig: func() svcoauth.Config { return fullConfig },
	})
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/oauth/providers", nil, "")
	body := w.Body.String()
	for _, secret := range []string{"gh-id", "gh-secret", "gt-id", "gt-secret", "qq-id", "qq-secret", "wx-id", "wx-secret"} {
		if strings.Contains(body, secret) {
			t.Fatalf("credential %q leaked into providers response: %s", secret, body)
		}
	}
}

// --- authorize ---

func TestAuthorizeSuccess(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/authorize", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnvelope(t, w)
	data := env["data"].(map[string]any)
	if data["state"] == "" || data["authorize_url"] == "" {
		t.Fatalf("authorize response = %v, want state and authorize_url", data)
	}
}

func TestAuthorizeUnimplementedProvider422(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, nil)

	for _, p := range []string{"weibo", "facebook"} {
		w := doJSON(t, r, http.MethodGet, "/api/oauth/"+p+"/authorize", nil, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("provider %q status = %d, want 422", p, w.Code)
		}
		env := decodeEnvelope(t, w)
		if env["error"] != svcoauth.CodeProviderUnsupported {
			t.Fatalf("error = %v, want oauth_provider_unsupported", env["error"])
		}
	}
}

func TestAuthorizeMalformedProvider404(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, nil)

	// Uppercase / too-long / empty are route-pattern non-matches (404), not 422.
	for _, p := range []string{"Github", "a1", "aaaaaaaaaaaaaaaaaaaaa"} {
		w := doJSON(t, r, http.MethodGet, "/api/oauth/"+p+"/authorize", nil, "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("provider %q status = %d, want 404", p, w.Code)
		}
	}
}

func TestAuthorizeStateStoreDependency503(t *testing.T) {
	deps := testDeps(githubProfile("a", ""))
	deps.StateStore = WrapStateStore(failingStateStore{err: errors.New("valkey down")})
	svc := svcoauth.New(svcoauth.NewMemoryStore(), deps)
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/authorize", nil, "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeDependencyUnavail {
		t.Fatalf("error = %v, want dependency_unavailable", env["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "3" {
		t.Fatalf("Retry-After = %q, want 3", ra)
	}
}

// TestWrapStateStoreMarksDependencyFailure locks the mechanism: the wrapper
// must attach ErrDependencyUnavailable to the underlying store's error so the
// adapter's errors.Is mapping sees it.
func TestWrapStateStoreMarksDependencyFailure(t *testing.T) {
	underlying := errors.New("valkey down")
	wrapped := WrapStateStore(failingStateStore{err: underlying})
	_, err := wrapped.Create(context.Background(), svcoauth.ProviderGithub)
	if !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("Create() err = %v, want to wrap ErrDependencyUnavailable", err)
	}
	_, _, err = wrapped.Consume(context.Background(), "s")
	if !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("Consume() err = %v, want to wrap ErrDependencyUnavailable", err)
	}
}

// --- callback ---

func TestCallbackJSONSuccess(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	deps := testDeps(githubProfile("910001", "brand-new@example.test"))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	state := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state="+state, nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	data := env["data"].(map[string]any)
	if data["status"] != "login" || data["created"] != true || data["token"] == "" {
		t.Fatalf("callback data = %v, want login/created/token", data)
	}
	if len(store.SnapshotUsers()) != 1 {
		t.Fatalf("users = %d, want 1", len(store.SnapshotUsers()))
	}
	// HttpOnly page cookie must be set.
	if !strings.Contains(w.Header().Get("Set-Cookie"), pageCookieName) {
		t.Fatalf("Set-Cookie = %q, want cmsai_user_token", w.Header().Get("Set-Cookie"))
	}
}

func TestCallbackStateMismatch422(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	deps := testDeps(githubProfile("a", "a@example.test"))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	// Forged state (never created).
	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state=forged", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcoauth.CodeStateInvalid {
		t.Fatalf("error = %v, want oauth_state_invalid", env["error"])
	}
	if len(store.SnapshotUsers()) != 0 {
		t.Fatalf("users = %d, want 0 (no account on invalid state)", len(store.SnapshotUsers()))
	}
}

func TestCallbackEmailConflict409(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 5, Name: "victim", Password: "x", Email: "victim@example.test", Status: svcoauth.StatusActive})
	deps := testDeps(githubProfile("930001", "victim@example.test"))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	state := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state="+state, nil, "")
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcoauth.CodeBindRequired {
		t.Fatalf("error = %v, want oauth_bind_required", env["error"])
	}
}

func TestCallbackExchangeFailed422(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	deps := testDeps(githubProfile("a", ""))
	deps.Drivers = driverFactory(map[string]svcoauth.Driver{
		svcoauth.ProviderGithub: stubDriver{authorizeURL: "https://github.com/login/oauth/authorize", err: errors.New("network")},
	})
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	state := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state="+state, nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcoauth.CodeExchangeFailed {
		t.Fatalf("error = %v, want oauth_exchange_failed", env["error"])
	}
}

func TestCallbackRegistrationDisabled403(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	deps := testDeps(githubProfile("i813", "i813@example.test"))
	f := false
	deps.UserConfig = func() svcoauth.UserConfig { return svcoauth.UserConfig{Status: &f} }
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	state := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state="+state, nil, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcoauth.CodeRegistrationDisabled {
		t.Fatalf("error = %v, want user_registration_disabled", env["error"])
	}
}

func TestCallbackMissingCodeOrState422(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, nil)

	for _, q := range []string{"", "?code=c", "?state=s"} {
		w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback"+q, nil, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q status = %d, want 422", q, w.Code)
		}
		env := decodeEnvelope(t, w)
		if env["error"] != codeValidationFailed {
			t.Fatalf("error = %v, want validation_failed", env["error"])
		}
	}
}

func TestCallbackStateStoreDependency503(t *testing.T) {
	deps := testDeps(githubProfile("a", ""))
	deps.StateStore = WrapStateStore(failingStateStore{err: errors.New("valkey down")})
	svc := svcoauth.New(svcoauth.NewMemoryStore(), deps)
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state=s", nil, "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeDependencyUnavail {
		t.Fatalf("error = %v, want dependency_unavailable", env["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "3" {
		t.Fatalf("Retry-After = %q, want 3", ra)
	}
}

func TestCallbackBrowserNavSuccess302(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	deps := testDeps(githubProfile("bn-1", "bn@example.test"))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	state := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state="+state, map[string]string{
		"Accept": "text/html,application/xhtml+xml",
	}, "")
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != loginRedirectPath {
		t.Fatalf("Location = %q, want %q", loc, loginRedirectPath)
	}
	setCookies := w.Header().Values("Set-Cookie")
	joined := strings.Join(setCookies, "; ")
	if !strings.Contains(joined, pageCookieName) || !strings.Contains(joined, scriptCookieName) {
		t.Fatalf("Set-Cookie = %v, want both cmsai_user_token and mac_user_token", setCookies)
	}
	// The browser redirect must still carry the X-Trace-Id response header (v11
	// global TraceId middleware stamps every response).
	if tid := w.Header().Get("X-Trace-Id"); !traceIDRe.MatchString(tid) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", tid)
	}
}

func TestCallbackBrowserNavFailure302(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state=forged", map[string]string{
		"Accept": "text/html",
	}, "")
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != loginErrorPath+"?oauth_error="+svcoauth.CodeStateInvalid {
		t.Fatalf("Location = %q, want %q", loc, loginErrorPath+"?oauth_error=oauth_state_invalid")
	}
	if tid := w.Header().Get("X-Trace-Id"); !traceIDRe.MatchString(tid) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", tid)
	}
}

// TestCallbackBrowserNavInternalErrorStaysJSON locks the v11 divergence fix:
// OAuthCallbackRedirect only redirects ApiException/ValidateException; a genuine
// internal failure (500) stays a JSON error envelope, never a 302.
func TestCallbackBrowserNavInternalErrorStaysJSON(t *testing.T) {
	// ErrBindingTargetMissing is a service-internal error (no machine code),
	// which the adapter maps to 500 internal_error.
	store := svcoauth.NewMemoryStore()
	store.SeedBinding(svcoauth.MemoryBinding{ID: 1, UID: 999, Provider: svcoauth.ProviderGithub, OpenID: "ghost"})
	deps := testDeps(githubProfile("ghost", ""))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	state := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state="+state, map[string]string{
		"Accept": "text/html",
	}, "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "" {
		t.Fatalf("Location = %q, want empty (500 must not redirect)", loc)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeInternalError {
		t.Fatalf("error = %v, want internal_error", env["error"])
	}
}

func TestCallbackXHRStaysJSON(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state=forged", map[string]string{
		"Accept":           "text/html",
		"X-Requested-With": "XMLHttpRequest",
	}, "")
	// XHR with Accept text/html is NOT browser navigation → JSON 422, not 302.
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (XHR stays JSON)", w.Code)
	}
}

// TestCallbackConcurrentFirstLoginOneAccount drives the HTTP adapter end-to-end:
// two concurrent callbacks for the same (provider, openid) must both log in and
// produce exactly one account (the uk_provider_openid race backstop).
func TestCallbackConcurrentFirstLoginOneAccount(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	deps := testDeps(githubProfile("c-1", "c1@example.test"))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	state1 := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	state2 := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)

	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]struct {
		code int
		body map[string]any
	}, 2)
	for i, st := range []string{state1, state2} {
		wg.Add(1)
		go func(i int, st string) {
			defer wg.Done()
			<-start
			w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state="+st, nil, "")
			results[i].code = w.Code
			results[i].body = decodeEnvelope(t, w)
		}(i, st)
	}
	close(start)
	wg.Wait()

	created := 0
	for i, r := range results {
		if r.code != http.StatusOK {
			t.Fatalf("call %d status = %d, want 200", i, r.code)
		}
		data := r.body["data"].(map[string]any)
		if data["created"] == true {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("created = %d, want exactly 1", created)
	}
	if users := store.SnapshotUsers(); len(users) != 1 {
		t.Fatalf("users = %d, want exactly 1", len(users))
	}
	if bindings := store.SnapshotBindings(); len(bindings) != 1 {
		t.Fatalf("bindings = %d, want exactly 1", len(bindings))
	}
}

// --- bindings ---

func TestListBindingsUnauthenticated401(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{ok: false})

	w := doJSON(t, r, http.MethodGet, "/api/user/oauth-bindings", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", env["error"])
	}
}

func TestListBindingsNilResolverDenies(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/user/oauth-bindings", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (nil resolver default deny)", w.Code)
	}
}

func TestListBindingsSuccessSnakeCase(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 21, Name: "u", Status: svcoauth.StatusActive})
	store.SeedBinding(svcoauth.MemoryBinding{ID: 1, UID: 21, Provider: svcoauth.ProviderGithub, OpenID: "a", CreatedAt: "2026-01-01 00:00:00"})
	svc := svcoauth.New(store, testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{uid: 21, ok: true})

	w := doJSON(t, r, http.MethodGet, "/api/user/oauth-bindings", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnvelope(t, w)
	data := env["data"].(map[string]any)
	items := data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items = %v, want 1 binding", items)
	}
	item := items[0].(map[string]any)
	// V42305: OauthBindingItem is snake_case id/provider/created_at, never the
	// Go field names ID/Provider/CreatedAt.
	if item["id"] != float64(1) {
		t.Fatalf("item id = %v, want 1", item["id"])
	}
	if item["provider"] != svcoauth.ProviderGithub {
		t.Fatalf("item provider = %v, want github", item["provider"])
	}
	if item["created_at"] != "2026-01-01 00:00:00" {
		t.Fatalf("item created_at = %v, want 2026-01-01 00:00:00", item["created_at"])
	}
	for _, bad := range []string{"ID", "Provider", "CreatedAt"} {
		if _, ok := item[bad]; ok {
			t.Fatalf("item leaks Go field name %q: %v", bad, item)
		}
	}
}

func TestListBindingsEmptyIsArray(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 22, Name: "u", Status: svcoauth.StatusActive})
	svc := svcoauth.New(store, testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{uid: 22, ok: true})

	w := doJSON(t, r, http.MethodGet, "/api/user/oauth-bindings", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnvelope(t, w)
	data := env["data"].(map[string]any)
	items, ok := data["items"].([]any)
	if !ok {
		t.Fatalf("items is %T, want []any (not null)", data["items"])
	}
	if len(items) != 0 {
		t.Fatalf("items = %v, want empty array", items)
	}
}

func TestListBindingsDependencyUnavailable503(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{err: errors.New("token store down")})

	w := doJSON(t, r, http.MethodGet, "/api/user/oauth-bindings", nil, "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeDependencyUnavail {
		t.Fatalf("error = %v, want dependency_unavailable", env["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "3" {
		t.Fatalf("Retry-After = %q, want 3", ra)
	}
}

func TestCreateBindingUnauthenticated401(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{ok: false})

	w := doJSON(t, r, http.MethodPost, "/api/user/oauth-bindings", nil, `{"provider":"github","code":"c","state":"s"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

func TestCreateBindingSuccess(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 11, Name: "alice", Status: svcoauth.StatusActive})
	deps := testDeps(githubProfile("700001", ""))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, &fakeUserResolver{uid: 11, ok: true})

	state := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	w := doJSON(t, r, http.MethodPost, "/api/user/oauth-bindings", nil,
		fmt.Sprintf(`{"provider":"github","code":"c","state":"%s"}`, state))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	data := env["data"].(map[string]any)
	if data["provider"] != "github" || data["id"] == nil {
		t.Fatalf("bind data = %v", data)
	}
	if bindings := store.SnapshotBindings(); len(bindings) != 1 || bindings[0].UID != 11 {
		t.Fatalf("bindings = %+v, want one for uid 11", bindings)
	}
}

func TestCreateBindingDuplicate409(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 13, Name: "owner", Status: svcoauth.StatusActive})
	store.SeedBinding(svcoauth.MemoryBinding{ID: 6, UID: 13, Provider: svcoauth.ProviderGithub, OpenID: "710001"})
	deps := testDeps(githubProfile("710001", ""))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, &fakeUserResolver{uid: 14, ok: true})

	state := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	w := doJSON(t, r, http.MethodPost, "/api/user/oauth-bindings", nil,
		fmt.Sprintf(`{"provider":"github","code":"c","state":"%s"}`, state))
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcoauth.CodeBindingDuplicate {
		t.Fatalf("error = %v, want oauth_binding_duplicate", env["error"])
	}
}

func TestCreateBindingValidationFailed422(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{uid: 1, ok: true})

	for _, body := range []string{
		`{}`,
		`{"provider":"github","code":"c"}`,
		`{"provider":"","code":"c","state":"s"}`,
		`{"provider":"github","code":"c","state":"s"} trailing`,
		`{"provider":123,"code":"c","state":"s"}`,
	} {
		w := doJSON(t, r, http.MethodPost, "/api/user/oauth-bindings", nil, body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422", body, w.Code)
		}
	}
}

func TestCreateBindingStateStoreDependency503(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 11, Name: "alice", Status: svcoauth.StatusActive})
	deps := testDeps(githubProfile("700001", ""))
	deps.StateStore = WrapStateStore(failingStateStore{err: errors.New("valkey down")})
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, &fakeUserResolver{uid: 11, ok: true})

	w := doJSON(t, r, http.MethodPost, "/api/user/oauth-bindings", nil, `{"provider":"github","code":"c","state":"s"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeDependencyUnavail {
		t.Fatalf("error = %v, want dependency_unavailable", env["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "3" {
		t.Fatalf("Retry-After = %q, want 3", ra)
	}
}

func TestDeleteBindingUnauthenticated401(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{ok: false})

	w := doJSON(t, r, http.MethodDelete, "/api/user/oauth-bindings/1", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

func TestDeleteBindingSuccess204(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 31, Name: "u", Password: "", Status: svcoauth.StatusActive})
	store.SeedBinding(svcoauth.MemoryBinding{ID: 1, UID: 31, Provider: svcoauth.ProviderGithub, OpenID: "a"})
	store.SeedBinding(svcoauth.MemoryBinding{ID: 2, UID: 31, Provider: svcoauth.ProviderGitee, OpenID: "b"})
	svc := svcoauth.New(store, testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{uid: 31, ok: true})

	w := doJSON(t, r, http.MethodDelete, "/api/user/oauth-bindings/1", nil, "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	if bindings := store.SnapshotBindings(); len(bindings) != 1 || bindings[0].ID != 2 {
		t.Fatalf("bindings = %+v, want only id 2", bindings)
	}
}

func TestDeleteBindingNotFound404(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedBinding(svcoauth.MemoryBinding{ID: 1, UID: 41, Provider: svcoauth.ProviderGithub, OpenID: "a"})
	svc := svcoauth.New(store, testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	w := doJSON(t, r, http.MethodDelete, "/api/user/oauth-bindings/1", nil, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcoauth.CodeNotFound {
		t.Fatalf("error = %v, want not_found", env["error"])
	}
}

func TestDeleteBindingMalformedIDBeforeAuth404(t *testing.T) {
	// v11 checks the '\d+' route pattern before the UserAuth middleware, so a
	// non-digit {id} is 404 even without a token (not 401).
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{ok: false})

	for _, id := range []string{"abc", "-1", ""} {
		w := doJSON(t, r, http.MethodDelete, "/api/user/oauth-bindings/"+id, nil, "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("id %q status = %d, want 404 (route non-match precedes auth)", id, w.Code)
		}
	}
}

func TestDeleteBindingMalformedID404(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{uid: 1, ok: true})

	// "0" matches '\d+', passes auth, then the service returns not_found (404)
	// because no binding has id 0 — exactly like v11 delete(0) → where id=0.
	w := doJSON(t, r, http.MethodDelete, "/api/user/oauth-bindings/0", nil, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("id \"0\" status = %d, want 404", w.Code)
	}
}

// TestDeleteBindingOverflowDigitsAuthFirst locks the v11 ordering fix: a digit
// string that overflows uint64 still matches the '\d+' route, so auth runs
// first (401 when unauthenticated) rather than a premature 404.
func TestDeleteBindingOverflowDigitsAuthFirst(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{ok: false})

	big := "99999999999999999999999999999"
	w := doJSON(t, r, http.MethodDelete, "/api/user/oauth-bindings/"+big, nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("overflow id status = %d, want 401 (route matches \\d+, auth first)", w.Code)
	}

	// Authenticated: the id cannot exist, so not_found 404.
	svc2 := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r2 := newTestRouter(svc2, &fakeUserResolver{uid: 1, ok: true})
	w2 := doJSON(t, r2, http.MethodDelete, "/api/user/oauth-bindings/"+big, nil, "")
	if w2.Code != http.StatusNotFound {
		t.Fatalf("overflow id (authed) status = %d, want 404", w2.Code)
	}
}

func TestDeleteBindingLastBindingProtected422(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 32, Name: "u", Password: "", Status: svcoauth.StatusActive})
	store.SeedBinding(svcoauth.MemoryBinding{ID: 1, UID: 32, Provider: svcoauth.ProviderGithub, OpenID: "a"})
	svc := svcoauth.New(store, testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{uid: 32, ok: true})

	w := doJSON(t, r, http.MethodDelete, "/api/user/oauth-bindings/1", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcoauth.CodeLastBindingProtected {
		t.Fatalf("error = %v, want oauth_last_binding_protected", env["error"])
	}
	if bindings := store.SnapshotBindings(); len(bindings) != 1 {
		t.Fatalf("bindings = %d, want 1 (not deleted)", len(bindings))
	}
}
