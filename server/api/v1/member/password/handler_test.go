package password

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	svcpassword "github.com/flipped-aurora/gin-vue-admin/server/service/member/password"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

// --- synthetic test doubles (no DB / cache / network) ---

// fakeService records ChangePassword calls and returns a configured error.
type fakeService struct {
	err   error
	calls []svcCall
}

type svcCall struct {
	u           svcpassword.User
	oldPassword string
	newPassword string
}

func (f *fakeService) ChangePassword(_ context.Context, u svcpassword.User, oldPassword, newPassword string) error {
	f.calls = append(f.calls, svcCall{u: u, oldPassword: oldPassword, newPassword: newPassword})
	return f.err
}

// fakeResolver is the injectable bearer-auth resolver for the adapter.
type fakeResolver struct {
	user svcpassword.User
	ok   bool
	err  error
}

func (f *fakeResolver) ResolveUser(*gin.Context) (svcpassword.User, bool, error) {
	return f.user, f.ok, f.err
}

// fakeHasher produces a deterministic marker hash (test-only, never the
// service default). It is only used in the end-to-end test to avoid a bcrypt
// DefaultCost round-trip while still proving token invalidation.
type fakeHasher struct{}

func (fakeHasher) Hash(password string) string { return "hashed:" + password }

// fakeLimiter is a permissive fixed-window limiter (count 1, never errors).
type fakeLimiter struct{}

func (fakeLimiter) Increment(string, int) (int, error) { return 1, nil }

// fakeInvalidator records every InvalidateAllTokens call (test-only recording
// double for the token-invalidator port).
type fakeInvalidator struct {
	ids []uint32
	err error
}

func (f *fakeInvalidator) InvalidateAllTokens(_ context.Context, userID uint32) error {
	f.ids = append(f.ids, userID)
	return f.err
}

// newTestRouter builds a gin engine with the adapter mounted on /api.
func newTestRouter(svc Service, users UserResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc, users))
	return r
}

func doJSON(t *testing.T, r http.Handler, method, path string, body string) *httptest.ResponseRecorder {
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

// mustBcrypt seeds a genuine bcrypt hash at MinCost (test speed only).
func mustBcrypt(t *testing.T, password string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt seed: %v", err)
	}
	return string(h)
}

// --- authentication ---

func TestChangePasswordUnauthenticated401(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{ok: false})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", env["error"])
	}
	if len(svc.calls) != 0 {
		t.Fatalf("service called despite missing auth: %v", svc.calls)
	}
}

func TestChangePasswordNilResolverDenies401(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (nil resolver default deny)", w.Code)
	}
}

func TestChangePasswordResolverError503(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{err: errors.New("token store down")})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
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
	if len(svc.calls) != 0 {
		t.Fatalf("service called despite resolver failure: %v", svc.calls)
	}
}

// --- request shape validation ---

func TestChangePasswordValidationFailed422(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{user: svcpassword.User{ID: 7, Password: "hash"}, ok: true})

	cases := []string{
		``,                            // empty body
		`{}`,                          // both missing
		`{"old_password":"oldpass1"}`, // new_password missing
		`{"new_password":"newpass1"}`, // old_password missing
		`{"old_password":"","new_password":"newpass1"}`,                  // empty old_password
		`{"old_password":"oldpass1","new_password":""}`,                  // empty new_password
		`{"old_password":123,"new_password":"newpass1"}`,                 // non-string old_password
		`{"old_password":"oldpass1","new_password":true}`,                // non-string new_password
		`{"old_password":"oldpass1","new_password":"newpass1"} trailing`, // trailing data
		`not-json`, // non-JSON
	}
	for _, body := range cases {
		w := doJSON(t, r, http.MethodPut, "/api/user/password", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422", body, w.Code)
		}
		env := decodeEnvelope(t, w)
		if env["error"] != codeValidationFailed {
			t.Fatalf("body %q error = %v, want validation_failed", body, env["error"])
		}
	}
	if len(svc.calls) != 0 {
		t.Fatalf("service called on invalid body: %v", svc.calls)
	}
}

func TestChangePasswordUnknownKeysIgnored(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{user: svcpassword.User{ID: 7, Password: "hash"}, ok: true})

	// v11 require|string validate ignores unknown keys (no additionalProperties
	// rejection), so an extra key must not turn a valid body into 422.
	w := doJSON(t, r, http.MethodPut, "/api/user/password",
		`{"old_password":"oldpass1","new_password":"newpass1","extra":123}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (unknown keys ignored), body=%s", w.Code, w.Body.String())
	}
	if len(svc.calls) != 1 {
		t.Fatalf("service calls = %d, want 1", len(svc.calls))
	}
}

// --- service error mapping ---

func TestChangePasswordWrongOldPassword422(t *testing.T) {
	svc := &fakeService{err: svcpassword.ErrOldPasswordIncorrect}
	r := newTestRouter(svc, &fakeResolver{user: svcpassword.User{ID: 7, Password: "hash"}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"wrong1","new_password":"newpass1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcpassword.CodeOldPasswordIncorrect {
		t.Fatalf("error = %v, want old_password_incorrect", env["error"])
	}
	if env["message"] != "原密码不正确" {
		t.Fatalf("message = %v, want 原密码不正确", env["message"])
	}
}

func TestChangePasswordWeakPassword422(t *testing.T) {
	svc := &fakeService{err: svcpassword.ErrPasswordTooWeak}
	r := newTestRouter(svc, &fakeResolver{user: svcpassword.User{ID: 7, Password: "hash"}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"abcdefgh"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcpassword.CodePasswordTooWeak {
		t.Fatalf("error = %v, want password_too_weak", env["error"])
	}
}

func TestChangePasswordNewEqualsOld422(t *testing.T) {
	svc := &fakeService{err: svcpassword.ErrValidationFailed}
	r := newTestRouter(svc, &fakeResolver{user: svcpassword.User{ID: 7, Password: "hash"}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"oldpass1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcpassword.CodeValidationFailed {
		t.Fatalf("error = %v, want validation_failed", env["error"])
	}
}

func TestChangePasswordTooManyRequests429(t *testing.T) {
	svc := &fakeService{err: svcpassword.ErrTooManyRequests}
	r := newTestRouter(svc, &fakeResolver{user: svcpassword.User{ID: 7, Password: "hash"}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcpassword.CodeTooManyRequests {
		t.Fatalf("error = %v, want too_many_requests", env["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "900" {
		t.Fatalf("Retry-After = %q, want 900 (v11 fail-closed window)", ra)
	}
}

func TestChangePasswordInternalError500(t *testing.T) {
	svc := &fakeService{err: errors.New("db down")}
	r := newTestRouter(svc, &fakeResolver{user: svcpassword.User{ID: 7, Password: "hash"}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeInternalError {
		t.Fatalf("error = %v, want internal_error", env["error"])
	}
	// The underlying error text must never be echoed.
	if strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("internal error text leaked: %s", w.Body.String())
	}
}

// --- success ---

func TestChangePasswordSuccess(t *testing.T) {
	svc := &fakeService{}
	u := svcpassword.User{ID: 7, Password: "stored-hash"}
	r := newTestRouter(svc, &fakeResolver{user: u, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	// data must be an empty object {}, not null.
	data, ok := env["data"].(map[string]any)
	if !ok || len(data) != 0 {
		t.Fatalf("data = %v (%T), want empty object", env["data"], env["data"])
	}
	if len(svc.calls) != 1 {
		t.Fatalf("service calls = %d, want 1", len(svc.calls))
	}
	call := svc.calls[0]
	if call.u != u || call.oldPassword != "oldpass1" || call.newPassword != "newpass1" {
		t.Fatalf("service call = %+v, want u=%+v old=oldpass1 new=newpass1", call, u)
	}
	// X-Trace-Id must be a valid 32-hex id.
	if tid := w.Header().Get("X-Trace-Id"); !traceIDRe.MatchString(tid) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", tid)
	}
}

// --- end-to-end: success invalidates every live token ---

// memberResolver is the production-shaped resolver: it resolves the member via
// the real auth.Service (token store + three-state re-check) and returns the
// member's current stored hash — exactly what the integrator wires.
type memberResolver struct {
	authSvc *auth.Service
	token   string
}

func (m *memberResolver) ResolveUser(_ *gin.Context) (svcpassword.User, bool, error) {
	u, err := m.authSvc.ResolveUser(context.Background(), m.token)
	if err != nil {
		return svcpassword.User{}, false, err
	}
	if u == nil {
		return svcpassword.User{}, false, nil
	}
	return svcpassword.User{ID: u.ID, Password: u.Password}, true, nil
}

func TestChangePasswordInvalidatesAllTokensEndToEnd(t *testing.T) {
	hash := mustBcrypt(t, "oldpass1")

	// Real auth service (memory user store + memory token store).
	authStore := auth.NewMemoryStore()
	tokenStore := auth.NewMemoryTokenStore()
	authSvc := auth.New(authStore, tokenStore, nil, auth.Deps{})
	authStore.Seed(&auth.User{ID: 7, Name: "alice01", Password: hash, Status: auth.StatusActive})

	// Two live tokens before the change.
	ctx := context.Background()
	for _, tok := range []string{"tok-old-1", "tok-old-2"} {
		if err := tokenStore.Set(ctx, tok, 7); err != nil {
			t.Fatalf("Set(%s): %v", tok, err)
		}
		if err := tokenStore.AddToIndex(ctx, 7, tok); err != nil {
			t.Fatalf("AddToIndex(%s): %v", tok, err)
		}
	}
	if u, err := authSvc.ResolveUser(ctx, "tok-old-1"); err != nil || u == nil {
		t.Fatalf("ResolveUser before change = (%v, %v), want active user", u, err)
	}

	// Real password service with the real auth service as the token invalidator.
	pwdStore := svcpassword.NewMemoryStore()
	pwdStore.Seed(&svcpassword.User{ID: 7, Password: hash})
	pwdSvc := svcpassword.New(pwdStore, svcpassword.Deps{
		Verifier:    auth.LegacyPasswordVerifier{},
		Hasher:      fakeHasher{},
		Invalidator: authSvc,
		Limiter:     fakeLimiter{},
	})

	r := newTestRouter(pwdSvc, &memberResolver{authSvc: authSvc, token: "tok-old-1"})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}

	// The password write landed and every pre-change token now fails to resolve.
	if got, _ := pwdStore.PasswordOf(7); got != "hashed:newpass1" {
		t.Fatalf("stored password = %q, want hashed:newpass1", got)
	}
	for _, tok := range []string{"tok-old-1", "tok-old-2"} {
		if u, err := authSvc.ResolveUser(ctx, tok); err != nil || u != nil {
			t.Fatalf("ResolveUser(%s) after change = (%v, %v), want (nil, nil)", tok, u, err)
		}
	}
	if live := tokenStore.LiveTokens(); len(live) != 0 {
		t.Fatalf("live tokens after change = %v, want none", live)
	}
}

// TestChangePasswordWrongOldPasswordEndToEnd proves the wrong-old-password
// negative through the full stack (real service + real verifier): the password
// is unchanged and no token is revoked.
func TestChangePasswordWrongOldPasswordEndToEnd(t *testing.T) {
	hash := mustBcrypt(t, "oldpass1")

	authStore := auth.NewMemoryStore()
	tokenStore := auth.NewMemoryTokenStore()
	authSvc := auth.New(authStore, tokenStore, nil, auth.Deps{})
	authStore.Seed(&auth.User{ID: 7, Name: "alice01", Password: hash, Status: auth.StatusActive})
	if err := tokenStore.Set(context.Background(), "tok-old-1", 7); err != nil {
		t.Fatalf("Set: %v", err)
	}

	pwdStore := svcpassword.NewMemoryStore()
	pwdStore.Seed(&svcpassword.User{ID: 7, Password: hash})
	pwdSvc := svcpassword.New(pwdStore, svcpassword.Deps{
		Verifier:    auth.LegacyPasswordVerifier{},
		Hasher:      fakeHasher{},
		Invalidator: authSvc,
		Limiter:     fakeLimiter{},
	})

	r := newTestRouter(pwdSvc, &memberResolver{authSvc: authSvc, token: "tok-old-1"})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"wrongpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcpassword.CodeOldPasswordIncorrect {
		t.Fatalf("error = %v, want old_password_incorrect", decodeEnvelope(t, w)["error"])
	}
	if got, _ := pwdStore.PasswordOf(7); got != hash {
		t.Fatalf("password changed on wrong old password: %q", got)
	}
	if u, err := authSvc.ResolveUser(context.Background(), "tok-old-1"); err != nil || u == nil {
		t.Fatalf("token must survive a failed change: (%v, %v)", u, err)
	}
}
