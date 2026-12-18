package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/authlimit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profileedit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/registration"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

// TestD08 is the D08 domain acceptance entry for the frontend member
// authentication HTTP slice (docs/AGENTS.md requires a TestDxx entry; run with
// -run '^TestD08$'). It aggregates trace.tsv V06301 (register), V06586
// (login), V06731 (logout), V06788 (me) and V06905 (register/check) — the
// 200/401/403/422/429 contract plus the acceptance assertions from
// 08-member.md §A (a legal registration yields a 64-hex token; a duplicate
// name is 422 user_name_duplicate; a wrong/nonexistent/banned login is a
// single invalid_credentials 401; a banned member's token is rejected on the
// next /me) — each as a subtest that performs a real HTTP request through the
// gin router and asserts the v11 status/machine-code contract, so an empty or
// skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V06301/register_success_64hex_token", testD08RegisterSuccess)
	t.Run("V06301/register_pending_no_token", testD08RegisterPending)
	t.Run("V06301/register_duplicate_name_422", testD08RegisterDuplicate)
	t.Run("V06586/login_success_64hex_token", testD08LoginSuccess)
	t.Run("V06586/login_wrong_password_401", testD08LoginWrongPassword)
	t.Run("V06586/login_nonexistent_401", testD08LoginNonexistent)
	t.Run("V06586/login_banned_401", testD08LoginBanned)
	t.Run("V06586/login_too_many_requests_429", testD08LoginTooMany)
	t.Run("V06731/logout_no_token_401", testD08LogoutNoToken)
	t.Run("V06788/me_no_token_401", testD08MeNoToken)
	t.Run("V06905/check_name_duplicate_422", testD08CheckNameDuplicate)
	t.Run("V06905/check_email_duplicate_422", testD08CheckEmailDuplicate)
	t.Run("V06905/check_captcha_invalid_422", testD08CheckCaptchaInvalid)
	t.Run("register_then_ban_then_me_401", testD08RegisterThenBanThenMe401)
	t.Run("register_disabled_fail_closed_403", testD08RegisterDisabledFailClosed)
}

// tokenHexRe matches a v11 token: exactly 64 lowercase hex chars.
var tokenHexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// make64HexToken returns a fresh 64-hex token (v11 bin2hex(random_bytes(32))).
func make64HexToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return hex.EncodeToString(b)
}

// testIssuer is the production-shaped token issuer: it mints a real 64-hex
// token and stores it in the member token store + reverse index (v11
// issueToken → addToTokenIndex), exactly what the integrator wires.
type testIssuer struct {
	tokens *auth.MemoryTokenStore
}

func (i *testIssuer) Issue(ctx context.Context, userID uint32) (string, int, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", 0, err
	}
	token := hex.EncodeToString(b)
	if err := i.tokens.Set(ctx, token, userID); err != nil {
		return "", 0, err
	}
	if err := i.tokens.AddToIndex(ctx, userID, token); err != nil {
		return "", 0, err
	}
	return token, auth.TokenTTL, nil
}

// realMeResolver is the production-shaped /me resolver: it extracts the bearer
// token and resolves the member through the real auth.Service (token store +
// three-state re-check).
type realMeResolver struct {
	authSvc *auth.Service
}

func (m *realMeResolver) ResolveUser(c *gin.Context) (Member, bool, error) {
	u, err := m.authSvc.ResolveUser(c.Request.Context(), bearerToken(c))
	if err != nil {
		return Member{}, false, err
	}
	if u == nil {
		return Member{}, false, nil
	}
	return Member{ID: u.ID, Name: u.Name, Email: u.Email}, true, nil
}

// bearerToken parses the Authorization header (v11 UserAuthService::bearerToken:
// `Bearer\s+(.+)`, case-insensitive).
func bearerToken(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if h == "" {
		return ""
	}
	lower := strings.ToLower(h)
	if !strings.HasPrefix(lower, "bearer ") {
		return ""
	}
	token := strings.TrimSpace(h[len("bearer "):])
	return token
}

// activeConfig returns a registration config that allows immediate (status=1)
// account-password registration with no captcha/phone/email requirement.
func activeConfig() registration.Config {
	return registration.Config{Status: true, RegOpen: true, RegStatus: true}
}

// newRegisterSvc builds a real registration.Service over an in-memory store.
func newRegisterSvc(cfg registration.Config) (*registration.Service, *registration.MemoryStore) {
	store := registration.NewMemoryStore()
	return registration.New(store, func() registration.Config { return cfg }, registration.Deps{}), store
}

func testD08RegisterSuccess(t *testing.T) {
	regSvc, _ := newRegisterSvc(activeConfig())
	tokenStore := auth.NewMemoryTokenStore()

	d := defaultDeps()
	d.Register = regSvc
	d.Issuer = &testIssuer{tokens: tokenStore}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"moviefan01","password":"correcthorse1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	data := dataOf(t, w)
	token, _ := data["token"].(string)
	if !tokenHexRe.MatchString(token) {
		t.Fatalf("token = %q, want 64-hex", data["token"])
	}
	if data["expires_in"] != float64(7200) {
		t.Fatalf("expires_in = %v, want 7200", data["expires_in"])
	}
	// The token is already live: it resolves through the real auth service.
	authStore := auth.NewMemoryStore()
	authStore.Seed(&auth.User{ID: 1, Name: "moviefan01", Status: auth.StatusActive})
	authSvc := auth.New(authStore, tokenStore, nil, auth.Deps{})
	if u, err := authSvc.ResolveUser(context.Background(), token); err != nil || u == nil || u.Name != "moviefan01" {
		t.Fatalf("issued token must resolve: (%v, %v)", u, err)
	}
}

func testD08RegisterPending(t *testing.T) {
	regSvc, _ := newRegisterSvc(registration.Config{Status: true, RegOpen: true, RegStatus: false})
	tokenStore := auth.NewMemoryTokenStore()

	d := defaultDeps()
	d.Register = regSvc
	d.Issuer = &testIssuer{tokens: tokenStore}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"pendinguser1","password":"correcthorse1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	data := dataOf(t, w)
	if data["pending"] != true {
		t.Fatalf("pending = %v, want true", data["pending"])
	}
	if _, has := data["token"]; has {
		t.Fatalf("data has token %v, want none", data["token"])
	}
	if live := tokenStore.LiveTokens(); len(live) != 0 {
		t.Fatalf("live tokens = %v, want none (pending)", live)
	}
}

func testD08RegisterDuplicate(t *testing.T) {
	regSvc, store := newRegisterSvc(activeConfig())
	// Occupy the name first (the uk_name index is the last line of defence).
	if _, err := regSvc.Register(context.Background(), registration.Request{Name: "taken-name", Password: "Secret123!", IP: "127.0.0.1"}); err != nil {
		t.Fatalf("seed register: %v", err)
	}

	d := defaultDeps()
	d.Register = regSvc

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"taken-name","password":"anotherPass1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUserNameDuplicate {
		t.Fatalf("error = %v, want user_name_duplicate", decodeEnvelope(t, w)["error"])
	}
	if got := len(store.Snapshot()); got != 1 {
		t.Fatalf("user rows = %d, want exactly 1", got)
	}
}

func testD08LoginSuccess(t *testing.T) {
	store := auth.NewMemoryStore()
	store.Seed(&auth.User{ID: 1, Name: "login-ok", Password: mustBcryptForAuth(t, "Secret123!"), Status: auth.StatusActive})
	tokenStore := auth.NewMemoryTokenStore()
	authSvc := auth.New(store, tokenStore, nil, auth.Deps{})

	d := defaultDeps()
	d.Login = authSvc

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"login-ok","password":"Secret123!"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	data := dataOf(t, w)
	token, _ := data["token"].(string)
	if !tokenHexRe.MatchString(token) {
		t.Fatalf("token = %q, want 64-hex", data["token"])
	}
	if data["expires_in"] != float64(7200) {
		t.Fatalf("expires_in = %v, want 7200", data["expires_in"])
	}
}

func testD08LoginWrongPassword(t *testing.T) {
	store := auth.NewMemoryStore()
	store.Seed(&auth.User{ID: 1, Name: "login-wrong-pw", Password: mustBcryptForAuth(t, "Secret123!"), Status: auth.StatusActive})
	authSvc := auth.New(store, auth.NewMemoryTokenStore(), nil, auth.Deps{})

	d := defaultDeps()
	d.Login = authSvc

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"login-wrong-pw","password":"wrong-password"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeInvalidCredentials {
		t.Fatalf("error = %v, want invalid_credentials", decodeEnvelope(t, w)["error"])
	}
}

func testD08LoginNonexistent(t *testing.T) {
	authSvc := auth.New(auth.NewMemoryStore(), auth.NewMemoryTokenStore(), nil, auth.Deps{})

	d := defaultDeps()
	d.Login = authSvc

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"no-such-user","password":"whatever123"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeInvalidCredentials {
		t.Fatalf("error = %v, want invalid_credentials (same code as wrong password)", decodeEnvelope(t, w)["error"])
	}
}

func testD08LoginBanned(t *testing.T) {
	store := auth.NewMemoryStore()
	store.Seed(&auth.User{ID: 1, Name: "banned-user", Password: mustBcryptForAuth(t, "Secret123!"), Status: auth.StatusBanned})
	authSvc := auth.New(store, auth.NewMemoryTokenStore(), nil, auth.Deps{})

	d := defaultDeps()
	d.Login = authSvc

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"banned-user","password":"Secret123!"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (banned three-state reject)", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeInvalidCredentials {
		t.Fatalf("error = %v, want invalid_credentials", decodeEnvelope(t, w)["error"])
	}
}

func testD08LoginTooMany(t *testing.T) {
	d := defaultDeps()
	d.Login = &fakeLogin{}

	// A counter backend that always rejects (fail-closed limiter).
	d.Limiter = &fakeLimiter{checkErr: &authlimit.RateLimitError{RetryAfter: 900 * time.Second}}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"alice01","password":"Secret123!"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeTooManyRequests {
		t.Fatalf("error = %v, want too_many_requests", decodeEnvelope(t, w)["error"])
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatalf("Retry-After header missing on 429")
	}
}

func testD08LogoutNoToken(t *testing.T) {
	d := defaultDeps()
	d.Tokens = &fakeTokenResolver{ok: false}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/logout", ``)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}
}

func testD08MeNoToken(t *testing.T) {
	d := defaultDeps()
	d.Me = &fakeMeResolver{ok: false}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodGet, "/api/auth/me", ``)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}
}

func testD08CheckNameDuplicate(t *testing.T) {
	d := defaultDeps()
	d.Check = &fakeChecker{nameExists: true}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", `{"type":"name","value":"taken-name"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUserNameDuplicate {
		t.Fatalf("error = %v, want user_name_duplicate", decodeEnvelope(t, w)["error"])
	}
}

func testD08CheckEmailDuplicate(t *testing.T) {
	d := defaultDeps()
	d.Check = &fakeChecker{emailExists: true}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", `{"type":"email","value":"a@example.com"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUserEmailDuplicate {
		t.Fatalf("error = %v, want user_email_duplicate", decodeEnvelope(t, w)["error"])
	}
}

func testD08CheckCaptchaInvalid(t *testing.T) {
	d := defaultDeps()
	d.Captcha = &fakeCaptcha{ok: false}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", `{"type":"captcha","value":"abcd","captcha_id":"c1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeCaptchaInvalid {
		t.Fatalf("error = %v, want captcha_invalid", decodeEnvelope(t, w)["error"])
	}
}

// testD08RegisterDisabledFailClosed proves the "production Store/config not
// wired" negative: a registration.Service with no config provider yields the
// zero config (Status=false/RegOpen=false), so registration is disabled rather
// than silently creating an account — 403 user_registration_disabled.
func testD08RegisterDisabledFailClosed(t *testing.T) {
	// New with a nil config provider → zero Config → registration disabled.
	regSvc := registration.New(registration.NewMemoryStore(), nil, registration.Deps{})

	d := defaultDeps()
	d.Register = regSvc

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"moviefan01","password":"correcthorse1"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (fail-closed, no account created)", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUserRegistrationDisabled {
		t.Fatalf("error = %v, want user_registration_disabled", decodeEnvelope(t, w)["error"])
	}
}

// testD08RegisterThenBanThenMe401 is the full cross-endpoint acceptance flow:
// register → 64-hex token → /me 200 → ban (status 1→2) → /me 401. The token is
// issued by the production-shaped issuer and resolved by the real auth.Service
// three-state re-check, so the ban invalidation is proven end to end, not
// faked.
func testD08RegisterThenBanThenMe401(t *testing.T) {
	regSvc, regStore := newRegisterSvc(activeConfig())
	tokenStore := auth.NewMemoryTokenStore()
	authStore := auth.NewMemoryStore()
	authSvc := auth.New(authStore, tokenStore, nil, auth.Deps{})

	d := defaultDeps()
	d.Register = regSvc
	d.Issuer = &testIssuer{tokens: tokenStore}
	d.Me = &realMeResolver{authSvc: authSvc}
	d.Summary = &fakeSummarizer{out: emptySummaryForTest()}

	r := newTestRouter(d)

	// 1. register → token.
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"later-banned-user","password":"Secret123!"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("register status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	token, _ := dataOf(t, w)["token"].(string)
	if !tokenHexRe.MatchString(token) {
		t.Fatalf("token = %q, want 64-hex", token)
	}

	// Mirror the production single `user` table: the just-created member is
	// visible to the auth store (same row).
	created := regStore.Snapshot()
	if len(created) != 1 {
		t.Fatalf("registered rows = %d, want 1", len(created))
	}
	authStore.Seed(&auth.User{ID: created[0].ID, Name: created[0].Name, Password: created[0].Password, Status: created[0].Status})

	// 2. /me with the fresh token → 200.
	req := httptestNewBearer(r, http.MethodGet, "/api/auth/me", token)
	if req.Code != http.StatusOK {
		t.Fatalf("me before ban = %d, want 200, body=%s", req.Code, req.Body.String())
	}
	if dataOf(t, req)["name"] != "later-banned-user" {
		t.Fatalf("me name = %v, want later-banned-user", dataOf(t, req)["name"])
	}

	// 3. ban (status 1→2) and close the token path exactly as v11's admin ban.
	authStore.SetStatus(created[0].ID, auth.StatusBanned)

	// 4. the old token is rejected on the next use (three-state re-check).
	req = httptestNewBearer(r, http.MethodGet, "/api/auth/me", token)
	if req.Code != http.StatusUnauthorized {
		t.Fatalf("me after ban = %d, want 401, body=%s", req.Code, req.Body.String())
	}
	if decodeEnvelope(t, req)["error"] != codeUnauthenticated {
		t.Fatalf("me after ban error = %v, want unauthenticated", decodeEnvelope(t, req)["error"])
	}
}

// --- shared test helpers ---

// mustBcryptForAuth seeds a genuine bcrypt hash at MinCost (test speed only).
func mustBcryptForAuth(t *testing.T, password string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt seed: %v", err)
	}
	return string(h)
}

// emptySummaryForTest returns an empty /me summary envelope.
func emptySummaryForTest() profileedit.SummaryOut {
	return profileedit.SummaryOut{Groups: []profileedit.Group{}}
}

// httptestNewBearer performs an HTTP request with a Bearer Authorization header.
func httptestNewBearer(r http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}
