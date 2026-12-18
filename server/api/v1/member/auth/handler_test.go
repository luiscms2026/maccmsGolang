package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	svcauth "github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/authlimit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profileedit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/registration"
	"github.com/gin-gonic/gin"
)

// --- synthetic test doubles (no DB / cache / network) ---

type fakeRegister struct {
	result *registration.Result
	err    error
	calls  []registration.Request
}

func (f *fakeRegister) Register(_ context.Context, req registration.Request) (*registration.Result, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return nil, f.err
	}
	return f.result, nil
}

type fakeIssuer struct {
	token     string
	expiresIn int
	err       error
	userIDs   []uint32
}

func (f *fakeIssuer) Issue(_ context.Context, userID uint32) (string, int, error) {
	f.userIDs = append(f.userIDs, userID)
	if f.err != nil {
		return "", 0, f.err
	}
	return f.token, f.expiresIn, nil
}

type loginCall struct {
	name        string
	password    string
	ip          string
	captchaID   *string
	captchaCode *string
}

type fakeLogin struct {
	out   svcauth.LoginOut
	err   error
	calls []loginCall
}

func (f *fakeLogin) Login(_ context.Context, name, password, ip string, captchaID, captchaCode *string) (svcauth.LoginOut, error) {
	f.calls = append(f.calls, loginCall{name: name, password: password, ip: ip, captchaID: captchaID, captchaCode: captchaCode})
	if f.err != nil {
		return svcauth.LoginOut{}, f.err
	}
	return f.out, nil
}

type fakeLimiter struct {
	checkErr     error
	successErr   error
	checkCalls   int
	successCalls int
	checkNames   []string
	successNames []string
}

func (f *fakeLimiter) Check(_ context.Context, name string, _ uint32, _ string, _ bool) error {
	f.checkCalls++
	f.checkNames = append(f.checkNames, name)
	return f.checkErr
}

func (f *fakeLimiter) OnSuccess(_ context.Context, name string, _ uint32, _ string, _ bool) error {
	f.successCalls++
	f.successNames = append(f.successNames, name)
	return f.successErr
}

type fakeLogout struct {
	err    error
	tokens []string
}

func (f *fakeLogout) Logout(_ context.Context, token string) error {
	f.tokens = append(f.tokens, token)
	return f.err
}

type fakeTokenResolver struct {
	token string
	ok    bool
}

func (f *fakeTokenResolver) BearerToken(*gin.Context) (string, bool) { return f.token, f.ok }

type fakeMeResolver struct {
	m   Member
	ok  bool
	err error
}

func (f *fakeMeResolver) ResolveUser(*gin.Context) (Member, bool, error) {
	return f.m, f.ok, f.err
}

type fakeSummarizer struct {
	out profileedit.SummaryOut
	err error
}

func (f *fakeSummarizer) Summary(_ context.Context, _ profileedit.User) (profileedit.SummaryOut, error) {
	return f.out, f.err
}

type fakeChecker struct {
	nameExists  bool
	emailExists bool
	nameErr     error
	emailErr    error
	names       []string
	emails      []string
}

func (f *fakeChecker) NameExists(_ context.Context, name string) (bool, error) {
	f.names = append(f.names, name)
	return f.nameExists, f.nameErr
}

func (f *fakeChecker) EmailExists(_ context.Context, email string) (bool, error) {
	f.emails = append(f.emails, email)
	return f.emailExists, f.emailErr
}

type fakeCaptcha struct {
	ok    bool
	err   error
	ids   []string
	codes []string
}

func (f *fakeCaptcha) Verify(_ context.Context, id, code string) (bool, error) {
	f.ids = append(f.ids, id)
	f.codes = append(f.codes, code)
	return f.ok, f.err
}

// --- router / HTTP helpers ---

func newTestRouter(d Deps) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(d))
	return r
}

// defaultDeps returns a Deps with every required service wired to a benign
// fake, so each test can override only the surface it exercises.
func defaultDeps() Deps {
	return Deps{
		Register: &fakeRegister{result: &registration.Result{UserID: 1, Status: registration.StatusActive}},
		Issuer:   &fakeIssuer{token: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", expiresIn: 7200},
		Login:    &fakeLogin{out: svcauth.LoginOut{Token: "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210", ExpiresIn: 7200, User: &svcauth.User{ID: 1, Name: "alice01", Email: "a@example.com"}}},
		Logout:   &fakeLogout{},
		Tokens:   &fakeTokenResolver{token: "tok-1", ok: true},
		Me:       &fakeMeResolver{m: Member{ID: 1, Name: "alice01"}, ok: true},
		Summary:  &fakeSummarizer{},
		Check:    &fakeChecker{},
		Captcha:  &fakeCaptcha{ok: true},
	}
}

func doJSON(t *testing.T, r http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody=%q", err, w.Body.String())
	}
	return out
}

func dataOf(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	env := decodeEnvelope(t, w)
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("data = %v (%T), want object", env["data"], env["data"])
	}
	return data
}

// --- POST /api/auth/register ---

func TestRegisterSuccessIssuesToken(t *testing.T) {
	d := defaultDeps()
	d.Register = &fakeRegister{result: &registration.Result{UserID: 42, Status: registration.StatusActive}}
	issuer := &fakeIssuer{token: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", expiresIn: 7200}
	d.Issuer = issuer

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"moviefan01","password":"correcthorse1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	data := dataOf(t, w)
	if data["token"] != issuer.token {
		t.Fatalf("token = %v, want %q", data["token"], issuer.token)
	}
	if data["expires_in"] != float64(7200) {
		t.Fatalf("expires_in = %v, want 7200", data["expires_in"])
	}
	if len(issuer.userIDs) != 1 || issuer.userIDs[0] != 42 {
		t.Fatalf("issuer userIDs = %v, want [42]", issuer.userIDs)
	}
}

func TestRegisterPendingNoToken(t *testing.T) {
	d := defaultDeps()
	d.Register = &fakeRegister{result: &registration.Result{UserID: 7, Status: registration.StatusPending, Pending: true}}
	issuer := &fakeIssuer{token: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", expiresIn: 7200}
	d.Issuer = issuer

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
		t.Fatalf("data has token %v, want no token on pending", data["token"])
	}
	if len(issuer.userIDs) != 0 {
		t.Fatalf("issuer called on pending: %v", issuer.userIDs)
	}
}

func TestRegisterDuplicateName422(t *testing.T) {
	d := defaultDeps()
	d.Register = &fakeRegister{err: registration.ErrUserNameDuplicate}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"taken-name","password":"anotherPass1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUserNameDuplicate {
		t.Fatalf("error = %v, want user_name_duplicate", decodeEnvelope(t, w)["error"])
	}
}

func TestRegisterDisabled403(t *testing.T) {
	d := defaultDeps()
	d.Register = &fakeRegister{err: registration.ErrRegistrationDisabled}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"moviefan01","password":"correcthorse1"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUserRegistrationDisabled {
		t.Fatalf("error = %v, want user_registration_disabled", decodeEnvelope(t, w)["error"])
	}
}

func TestRegisterValidationFailed422(t *testing.T) {
	d := defaultDeps()
	reg := &fakeRegister{result: &registration.Result{UserID: 1, Status: registration.StatusActive}}
	d.Register = reg

	r := newTestRouter(d)
	cases := []string{
		``,                                       // empty body
		`{}`,                                     // both missing
		`{"name":"alice"}`,                       // password missing
		`{"password":"x"}`,                       // name missing
		`{"name":"","password":"correcthorse1"}`, // empty name
		`{"name":"alice","password":""}`,         // empty password
		`{"name":123,"password":"correcthorse1"}`,              // non-string name
		`{"name":null,"password":"correcthorse1"}`,             // null name
		`{"name":"alice","password":"correcthorse1"} trailing`, // trailing data
		`not-json`,
	}
	for _, body := range cases {
		w := doJSON(t, r, http.MethodPost, "/api/auth/register", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422", body, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("body %q error = %v, want validation_failed", body, decodeEnvelope(t, w)["error"])
		}
	}
	if len(reg.calls) != 0 {
		t.Fatalf("register service called on invalid body: %v", reg.calls)
	}
}

func TestRegisterIpDailyLimit429(t *testing.T) {
	d := defaultDeps()
	d.Register = &fakeRegister{err: registration.ErrRegisterIpDailyLimitExceeded}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"moviefan01","password":"correcthorse1"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUserRegisterIpDailyLimitExceeded {
		t.Fatalf("error = %v, want user_register_ip_daily_limit_exceeded", decodeEnvelope(t, w)["error"])
	}
}

func TestRegisterIssuerFailure503(t *testing.T) {
	d := defaultDeps()
	d.Register = &fakeRegister{result: &registration.Result{UserID: 1, Status: registration.StatusActive}}
	d.Issuer = &fakeIssuer{err: errors.New("token store down")}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register", `{"name":"moviefan01","password":"correcthorse1"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeDependencyUnavailable {
		t.Fatalf("error = %v, want dependency_unavailable", decodeEnvelope(t, w)["error"])
	}
}

// --- POST /api/auth/login ---

func TestLoginSuccess(t *testing.T) {
	d := defaultDeps()
	d.Login = &fakeLogin{out: svcauth.LoginOut{
		Token:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		ExpiresIn: 7200,
		User:      &svcauth.User{ID: 3, Name: "alice01", Email: "a@example.com"},
	}}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"alice01","password":"Secret123!"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	data := dataOf(t, w)
	if data["token"] != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("token = %v", data["token"])
	}
	if data["expires_in"] != float64(7200) {
		t.Fatalf("expires_in = %v, want 7200", data["expires_in"])
	}
	user, ok := data["user"].(map[string]any)
	if !ok || user["name"] != "alice01" || user["email"] != "a@example.com" {
		t.Fatalf("user = %v, want {id:3 name:alice01 email:a@example.com}", data["user"])
	}
	if _, has := user["password"]; has {
		t.Fatalf("user envelope leaks password: %v", user)
	}
}

func TestLoginInvalidCredentials401(t *testing.T) {
	for _, err := range []error{svcauth.ErrInvalidCredentials} {
		d := defaultDeps()
		d.Login = &fakeLogin{err: err}

		r := newTestRouter(d)
		w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"no-such-user","password":"whatever123"}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeInvalidCredentials {
			t.Fatalf("error = %v, want invalid_credentials", decodeEnvelope(t, w)["error"])
		}
		if decodeEnvelope(t, w)["message"] != "账号或密码错误" {
			t.Fatalf("message = %v, want 账号或密码错误", decodeEnvelope(t, w)["message"])
		}
	}
}

func TestLoginCaptchaInvalid422(t *testing.T) {
	d := defaultDeps()
	d.Login = &fakeLogin{err: svcauth.ErrCaptchaInvalid}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"alice01","password":"Secret123!","captcha_id":"c1","captcha_code":"9999"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeCaptchaInvalid {
		t.Fatalf("error = %v, want captcha_invalid", decodeEnvelope(t, w)["error"])
	}
}

func TestLoginTooManyRequests429RetryAfter(t *testing.T) {
	d := defaultDeps()
	d.Limiter = &fakeLimiter{checkErr: &authlimit.RateLimitError{RetryAfter: 900 * 1_000_000_000}}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"alice01","password":"Secret123!"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeTooManyRequests {
		t.Fatalf("error = %v, want too_many_requests", decodeEnvelope(t, w)["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "900" {
		t.Fatalf("Retry-After = %q, want 900", ra)
	}
}

func TestLoginWithLimiterSuccess(t *testing.T) {
	d := defaultDeps()
	d.Login = &fakeLogin{out: svcauth.LoginOut{Token: "t-token", ExpiresIn: 7200, User: &svcauth.User{ID: 1, Name: "alice01"}}}
	limiter := &fakeLimiter{}
	d.Limiter = limiter
	d.LoginCfg = func() LoginConfig { return LoginConfig{StrictRateLimit: true} }

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"alice01","password":"Secret123!"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if limiter.checkCalls != 1 || limiter.successCalls != 1 {
		t.Fatalf("limiter check=%d success=%d, want 1/1", limiter.checkCalls, limiter.successCalls)
	}
}

func TestLoginLimiterOnSuccessFailure429(t *testing.T) {
	d := defaultDeps()
	d.Login = &fakeLogin{out: svcauth.LoginOut{Token: "t-token", ExpiresIn: 7200, User: &svcauth.User{ID: 1, Name: "alice01"}}}
	d.Limiter = &fakeLimiter{successErr: &authlimit.RateLimitError{RetryAfter: 900 * 1_000_000_000}}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"alice01","password":"Secret123!"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeTooManyRequests {
		t.Fatalf("error = %v, want too_many_requests", decodeEnvelope(t, w)["error"])
	}
}

func TestLoginLimiterReceivesTrimmedName(t *testing.T) {
	// The account/account+ip rate-limit buckets must key off the normalized
	// (trimmed) login name — the same strings.Trim(name, phpTrimChars) that
	// auth.Service.Login applies (auth.go:259) and v11 applies before computing
	// the rate-limit key (UserAuthService.php:858) — so a padded variant of the
	// same name cannot split the buckets (previous review P1).
	d := defaultDeps()
	d.Login = &fakeLogin{out: svcauth.LoginOut{Token: "t-token", ExpiresIn: 7200, User: &svcauth.User{ID: 1, Name: "alice01"}}}
	limiter := &fakeLimiter{}
	d.Limiter = limiter
	d.LoginCfg = func() LoginConfig { return LoginConfig{StrictRateLimit: true} }

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"  alice01\t","password":"Secret123!"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if len(limiter.checkNames) != 1 || limiter.checkNames[0] != "alice01" {
		t.Fatalf("limiter Check name = %v, want [alice01] (trimmed)", limiter.checkNames)
	}
	if len(limiter.successNames) != 1 || limiter.successNames[0] != "alice01" {
		t.Fatalf("limiter OnSuccess name = %v, want [alice01] (trimmed)", limiter.successNames)
	}
}

func TestLoginValidationFailed422(t *testing.T) {
	d := defaultDeps()
	login := &fakeLogin{out: svcauth.LoginOut{Token: "t", ExpiresIn: 7200}}
	d.Login = login

	r := newTestRouter(d)
	cases := []string{``, `{}`, `{"name":"alice"}`, `{"password":"x"}`, `{"name":"","password":"x"}`, `{"name":1,"password":"x"}`, `not-json`}
	for _, body := range cases {
		w := doJSON(t, r, http.MethodPost, "/api/auth/login", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422", body, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("body %q error = %v, want validation_failed", body, decodeEnvelope(t, w)["error"])
		}
	}
	if len(login.calls) != 0 {
		t.Fatalf("login service called on invalid body: %v", login.calls)
	}
}

func TestLoginInternalError500NotLeaked(t *testing.T) {
	d := defaultDeps()
	d.Login = &fakeLogin{err: errors.New("db down")}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/login", `{"name":"alice01","password":"Secret123!"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("internal error text leaked: %s", w.Body.String())
	}
}

// --- POST /api/auth/logout ---

func TestLogoutSuccess(t *testing.T) {
	d := defaultDeps()
	logout := &fakeLogout{}
	d.Logout = logout

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/logout", ``)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if len(logout.tokens) != 1 || logout.tokens[0] != "tok-1" {
		t.Fatalf("logout tokens = %v, want [tok-1]", logout.tokens)
	}
}

func TestLogoutNoToken401(t *testing.T) {
	d := defaultDeps()
	d.Tokens = &fakeTokenResolver{token: "", ok: false}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/logout", ``)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}
}

func TestLogoutStoreFailure503(t *testing.T) {
	d := defaultDeps()
	d.Logout = &fakeLogout{err: errors.New("token store down")}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/logout", ``)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeDependencyUnavailable {
		t.Fatalf("error = %v, want dependency_unavailable", decodeEnvelope(t, w)["error"])
	}
}

// --- GET /api/auth/me ---

func TestMeSuccess(t *testing.T) {
	d := defaultDeps()
	d.Me = &fakeMeResolver{m: Member{ID: 5, Name: "me-user", NickName: "nick", QQ: "12345", Email: "m@example.com", Phone: "13800138000"}, ok: true}
	d.Summary = &fakeSummarizer{out: profileedit.SummaryOut{
		PrimaryGroup:  profileedit.Group{ID: 2, Name: "默认会员"},
		Groups:        []profileedit.Group{{ID: 2, Name: "默认会员"}},
		VipEndAt:      nil,
		Points:        10,
		InviteCode:    "INV123",
		Portrait:      "p.png",
		PortraitThumb: "pt.png",
	}}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodGet, "/api/auth/me", ``)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	data := dataOf(t, w)
	if data["name"] != "me-user" || data["nick_name"] != "nick" || data["qq"] != "12345" || data["email"] != "m@example.com" || data["phone"] != "13800138000" {
		t.Fatalf("identity = %v", data)
	}
	if data["points"] != float64(10) || data["invite_code"] != "INV123" {
		t.Fatalf("summary = %v", data)
	}
}

func TestMeNoToken401(t *testing.T) {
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

func TestMeResolverFailure503(t *testing.T) {
	d := defaultDeps()
	d.Me = &fakeMeResolver{err: errors.New("token store down")}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodGet, "/api/auth/me", ``)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeDependencyUnavailable {
		t.Fatalf("error = %v, want dependency_unavailable", decodeEnvelope(t, w)["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "3" {
		t.Fatalf("Retry-After = %q, want 3", ra)
	}
}

// --- POST /api/auth/register/check ---

func TestRegisterCheckNameDuplicate422(t *testing.T) {
	d := defaultDeps()
	checker := &fakeChecker{nameExists: true}
	d.Check = checker

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", `{"type":"name","value":"taken-name"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUserNameDuplicate {
		t.Fatalf("error = %v, want user_name_duplicate", decodeEnvelope(t, w)["error"])
	}
	if len(checker.names) != 1 || checker.names[0] != "taken-name" {
		t.Fatalf("names checked = %v, want [taken-name]", checker.names)
	}
}

func TestRegisterCheckEmailDuplicate422(t *testing.T) {
	d := defaultDeps()
	checker := &fakeChecker{emailExists: true}
	d.Check = checker

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", `{"type":"email","value":"a@example.com"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUserEmailDuplicate {
		t.Fatalf("error = %v, want user_email_duplicate", decodeEnvelope(t, w)["error"])
	}
}

func TestRegisterCheckCaptchaInvalid422(t *testing.T) {
	d := defaultDeps()
	captcha := &fakeCaptcha{ok: false}
	d.Captcha = captcha

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", `{"type":"captcha","value":"abcd","captcha_id":"c1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeCaptchaInvalid {
		t.Fatalf("error = %v, want captcha_invalid", decodeEnvelope(t, w)["error"])
	}
	if len(captcha.ids) != 1 || captcha.ids[0] != "c1" || captcha.codes[0] != "abcd" {
		t.Fatalf("captcha verify = ids %v codes %v, want [c1]/[abcd]", captcha.ids, captcha.codes)
	}
}

func TestRegisterCheckCaptchaUnavailable503(t *testing.T) {
	d := defaultDeps()
	d.Captcha = &fakeCaptcha{err: errors.New("captcha store down")}

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", `{"type":"captcha","value":"abcd","captcha_id":"c1"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeCaptchaServiceUnavailable {
		t.Fatalf("error = %v, want captcha_service_unavailable", decodeEnvelope(t, w)["error"])
	}
}

func TestRegisterCheckSuccess(t *testing.T) {
	d := defaultDeps()
	d.Check = &fakeChecker{nameExists: false, emailExists: false}
	d.Captcha = &fakeCaptcha{ok: true}

	r := newTestRouter(d)
	for _, body := range []string{
		`{"type":"name","value":"free-name"}`,
		`{"type":"email","value":"free@example.com"}`,
		`{"type":"captcha","value":"abcd","captcha_id":"c1"}`,
	} {
		w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", body)
		if w.Code != http.StatusOK {
			t.Fatalf("body %q status = %d, want 200, resp=%s", body, w.Code, w.Body.String())
		}
		data := dataOf(t, w)
		if len(data) != 0 {
			t.Fatalf("body %q data = %v, want empty object", body, data)
		}
	}
}

func TestRegisterCheckValidationFailed422(t *testing.T) {
	d := defaultDeps()
	r := newTestRouter(d)
	cases := []string{
		``,                             // empty body
		`{}`,                           // type+value missing
		`{"type":"name"}`,              // value missing
		`{"value":"x"}`,                // type missing
		`{"type":"phone","value":"x"}`, // unknown type
		`{"type":"name","value":""}`,   // empty value
		`{"type":"name","value":123}`,  // non-string value
		`{"type":"captcha","value":"abcd","captcha_id":123}`, // non-string captcha_id
	}
	for _, body := range cases {
		w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422", body, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("body %q error = %v, want validation_failed", body, decodeEnvelope(t, w)["error"])
		}
	}
}

func TestRegisterCheckStoreFailureFailsClosed(t *testing.T) {
	// A production Store outage must never report "available" (fail-closed):
	// the check surfaces internal_error 500, not a 200 ok envelope.
	for _, tc := range []struct {
		name  string
		body  string
		check RegisterChecker
	}{
		{"name store down", `{"type":"name","value":"free-name"}`, &fakeChecker{nameErr: errors.New("db down")}},
		{"email store down", `{"type":"email","value":"free@example.com"}`, &fakeChecker{emailErr: errors.New("db down")}},
	} {
		d := defaultDeps()
		d.Check = tc.check
		r := newTestRouter(d)
		w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", tc.body)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s status = %d, want 500 (fail-closed, not 200 available)", tc.name, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeInternalError {
			t.Fatalf("%s error = %v, want internal_error", tc.name, decodeEnvelope(t, w)["error"])
		}
	}
}

func TestRegisterCheckTrimsValue(t *testing.T) {
	d := defaultDeps()
	checker := &fakeChecker{nameExists: true}
	d.Check = checker

	r := newTestRouter(d)
	w := doJSON(t, r, http.MethodPost, "/api/auth/register/check", `{"type":"name","value":"  taken-name  "}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if len(checker.names) != 1 || checker.names[0] != "taken-name" {
		t.Fatalf("names checked = %v, want [taken-name] (trimmed)", checker.names)
	}
}

// --- error-code / status coverage ---

// TestStatusForCoversEveryEmittedCode locks the 1:1 HTTP mapping for every
// machine code this adapter can emit (errors.tsv), so a new code cannot fall
// through to 500 unnoticed.
func TestStatusForCoversEveryEmittedCode(t *testing.T) {
	want := map[string]int{
		codeInvalidCredentials:               http.StatusUnauthorized,
		codeUnauthenticated:                  http.StatusUnauthorized,
		codeUserRegistrationDisabled:         http.StatusForbidden,
		codeCaptchaServiceUnavailable:        http.StatusServiceUnavailable,
		codeDependencyUnavailable:            http.StatusServiceUnavailable,
		codeTooManyRequests:                  http.StatusTooManyRequests,
		codeUserRegisterIpDailyLimitExceeded: http.StatusTooManyRequests,
		codeValidationFailed:                 http.StatusUnprocessableEntity,
		codeCaptchaInvalid:                   http.StatusUnprocessableEntity,
		codeUserNameDuplicate:                http.StatusUnprocessableEntity,
		codeUserEmailDuplicate:               http.StatusUnprocessableEntity,
		codeUserPhoneDuplicate:               http.StatusUnprocessableEntity,
		codeWordFilterRejected:               http.StatusUnprocessableEntity,
		codePasswordTooWeak:                  http.StatusUnprocessableEntity,
		codeSmsVerifyCodeInvalid:             http.StatusUnprocessableEntity,
		codeMailVerifyCodeInvalid:            http.StatusUnprocessableEntity,
		codeEmailHostNotAllowed:              http.StatusUnprocessableEntity,
	}
	for code, status := range want {
		if got := statusFor(code); got != status {
			t.Fatalf("statusFor(%q) = %d, want %d", code, got, status)
		}
	}
}

// TestNewApiPanicsOnMissingRequiredService guards the fail-fast construction.
func TestNewApiPanicsOnMissingRequiredService(t *testing.T) {
	for _, mutate := range []func(*Deps){
		func(d *Deps) { d.Register = nil },
		func(d *Deps) { d.Issuer = nil },
		func(d *Deps) { d.Login = nil },
		func(d *Deps) { d.Logout = nil },
		func(d *Deps) { d.Tokens = nil },
		func(d *Deps) { d.Me = nil },
		func(d *Deps) { d.Summary = nil },
		func(d *Deps) { d.Check = nil },
		func(d *Deps) { d.Captcha = nil },
	} {
		d := defaultDeps()
		mutate(&d)
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("NewApi did not panic on a missing required service")
				}
			}()
			NewApi(d)
		}()
	}
}
