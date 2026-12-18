package findpassword

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	svcfind "github.com/flipped-aurora/gin-vue-admin/server/service/member/findpassword"
	"github.com/gin-gonic/gin"
)

// --- synthetic test doubles (no DB / cache / network) ---

type fakeCaptcha struct {
	ok  bool
	err error
}

func (f *fakeCaptcha) Verify(_, _ string) (bool, error) { return f.ok, f.err }

type fakeSender struct {
	err      error
	channels []string
	targets  []string
}

func (f *fakeSender) EnqueueCode(channel, target string) error {
	f.channels = append(f.channels, channel)
	f.targets = append(f.targets, target)
	return f.err
}

type fakeVerifier struct {
	err   error
	calls int
}

func (f *fakeVerifier) VerifyCode(_, _, _ string) error {
	f.calls++
	return f.err
}

type fakeInvalidator struct {
	ids []uint32
	err error
}

func (f *fakeInvalidator) InvalidateAllTokens(_ context.Context, userID uint32) error {
	f.ids = append(f.ids, userID)
	return f.err
}

// seededStore returns a findpassword.MemoryStore with one member that has a
// security question/answer set plus an email and phone for the code path.
func seededStore() *svcfind.MemoryStore {
	store := svcfind.NewMemoryStore()
	store.Seed(&svcfind.User{
		ID:       1,
		Name:     "alice01",
		Phone:    "13800000000",
		Email:    "alice@example.com",
		Question: "我最喜欢的颜色",
		Answer:   "blue",
		Password: "old-hash",
	})
	return store
}

// newTestRouter builds a gin engine with the adapter mounted on /api and the
// given service.
func newTestRouter(svc Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc))
	return r
}

func doJSON(t *testing.T, r http.Handler, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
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

// requireErrorEnvelope asserts the common failure-envelope shape (status=error,
// error=<code>, X-Trace-Id present) and returns the decoded body.
func requireErrorEnvelope(t *testing.T, w *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body=%s)", w.Code, status, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "error" {
		t.Fatalf("status field = %v, want error", env["status"])
	}
	if env["error"] != code {
		t.Fatalf("error = %v, want %s", env["error"], code)
	}
	if env["message"] == "" {
		t.Fatalf("message is empty: %v", env)
	}
	if tid := w.Header().Get("X-Trace-Id"); !traceIDRe.MatchString(tid) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", tid)
	}
	return env
}

// requireDependencyUnavailable asserts the v11 token-revocation outage contract:
// 503 dependency_unavailable + Retry-After: 3.
func requireDependencyUnavailable(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	requireErrorEnvelope(t, w, http.StatusServiceUnavailable, codeDependencyUnavail)
	if got := w.Header().Get("Retry-After"); got != "3" {
		t.Fatalf("Retry-After = %q, want 3", got)
	}
}

// --- POST /api/auth/find-password (V07060) ---

func TestFindPasswordSuccess200(t *testing.T) {
	store := seededStore()
	inv := &fakeInvalidator{}
	svc := svcfind.New(store, svcfind.Deps{Captcha: &fakeCaptcha{ok: true}, Invalidator: inv})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"我最喜欢的颜色","answer":"blue","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	// data must be an empty object, never null (v11 ApiResponse::ok((object) [])).
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("data = %v (%T), want an empty object", env["data"], env["data"])
	}
	if len(data) != 0 {
		t.Fatalf("data = %v, want empty object", data)
	}
	if tid := w.Header().Get("X-Trace-Id"); !traceIDRe.MatchString(tid) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", tid)
	}
	// Side effects: password rewritten + every token invalidated.
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password was not rewritten")
	}
	if len(inv.ids) != 1 || inv.ids[0] != 1 {
		t.Fatalf("invalidator calls = %v, want [1]", inv.ids)
	}
}

func TestFindPasswordCaptchaInvalid422(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{Captcha: &fakeCaptcha{ok: false}})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"q","answer":"a","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"bad"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeCaptchaInvalid)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on captcha failure: %q", pw)
	}
}

func TestFindPasswordCaptchaServiceUnavailable503(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{Captcha: &fakeCaptcha{err: errors.New("valkey down")}})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"q","answer":"a","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	requireErrorEnvelope(t, w, http.StatusServiceUnavailable, svcfind.CodeCaptchaServiceUnavailable)
	// v11 CaptchaService throws captcha_service_unavailable WITHOUT Retry-After
	// (unlike dependency_unavailable) — the two 503 codes carry different headers.
	if got := w.Header().Get("Retry-After"); got != "" {
		t.Fatalf("Retry-After = %q, want none for captcha_service_unavailable", got)
	}
}

func TestFindPasswordAnswerMismatch422(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{Captcha: &fakeCaptcha{ok: true}})
	r := newTestRouter(svc)

	// Wrong answer, wrong question and unknown name all collapse into the same
	// code — no account-state leak.
	for _, body := range []string{
		`{"name":"alice01","question":"我最喜欢的颜色","answer":"red","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`,
		`{"name":"alice01","question":"别的颜色","answer":"blue","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`,
		`{"name":"ghost01","question":"q","answer":"a","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`,
	} {
		w := doJSON(t, r, FindPasswordPath, body)
		requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeFindPasswordAnswerMismatch)
	}
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on mismatch: %q", pw)
	}
}

// TestFindPasswordSoftHyphenBypassRejected drives G06 through HTTP: an answer
// altered with a utf8mb4 collation-equal soft hyphen must NOT match the
// byte-for-byte comparison, and the password must stay unchanged.
func TestFindPasswordSoftHyphenBypassRejected(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{Captcha: &fakeCaptcha{ok: true}})
	r := newTestRouter(svc)

	// "bl\u00adue" (soft hyphen inserted) compares equal to "blue" under
	// utf8mb4_0900_ai_ci, but not byte-for-byte.
	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"我最喜欢的颜色","answer":"bl\u00adue","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeFindPasswordAnswerMismatch)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on soft-hyphen bypass attempt: %q", pw)
	}
}

// TestFindPasswordNoSecurityAnswerMismatch is the G06 negative example: an
// account with no security question/answer (factory empty strings) must yield
// find_password_answer_mismatch (not 404) and leave the password unchanged.
func TestFindPasswordNoSecurityAnswerMismatch(t *testing.T) {
	store := svcfind.NewMemoryStore()
	store.Seed(&svcfind.User{ID: 1, Name: "alice01", Question: "", Answer: "", Password: "old-hash"})
	svc := svcfind.New(store, svcfind.Deps{Captcha: &fakeCaptcha{ok: true}})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"任何问题","answer":"任何答案","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeFindPasswordAnswerMismatch)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed: %q, want old-hash", pw)
	}
}

func TestFindPasswordTooWeak422(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{Captcha: &fakeCaptcha{ok: true}})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"我最喜欢的颜色","answer":"blue","password":"12345678","password2":"12345678","captcha_id":"cap","captcha_code":"1234"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodePasswordTooWeak)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on weak password: %q", pw)
	}
}

// TestFindPasswordInvalidationFailureReported locks the V07060 dependency
// contract: a wrapped token-revocation outage (the integrator's production
// invalidator through WrapInvalidator) surfaces as 503 dependency_unavailable +
// Retry-After: 3 — never a silent success leaving old tokens alive, and never
// a bare 500.
func TestFindPasswordInvalidationFailureReported(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{
		Captcha:     &fakeCaptcha{ok: true},
		Invalidator: WrapInvalidator(&fakeInvalidator{err: errors.New("valkey down")}),
	})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"我最喜欢的颜色","answer":"blue","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	requireDependencyUnavailable(t, w)
	// The password write lands first (v11 sequential), then invalidation fails.
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password write should have landed before the invalidation failure")
	}
}

func TestFindPasswordValidationFailed422(t *testing.T) {
	svc := svcfind.New(seededStore(), svcfind.Deps{Captcha: &fakeCaptcha{ok: true}})
	r := newTestRouter(svc)

	bodies := []string{
		`{}`,
		`{"name":"alice01"}`, // missing rest
		`{"name":"","question":"q","answer":"a","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`,                 // empty name
		`{"name":123,"question":"q","answer":"a","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`,                // non-string name
		`{"name":"alice01","question":"q","answer":"a","password":"newpass1","password2":"newpass1","captcha_id":null,"captcha_code":"1234"}`,           // null captcha_id
		`{"name":"alice01","question":"q","answer":"a","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"} trailing`, // trailing data
		`[1,2,3]`, // non-object body
	}
	for _, body := range bodies {
		w := doJSON(t, r, FindPasswordPath, body)
		requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeValidationFailed)
	}
}

func TestFindPasswordOverLengthQuestion422(t *testing.T) {
	svc := svcfind.New(seededStore(), svcfind.Deps{Captcha: &fakeCaptcha{ok: true}})
	r := newTestRouter(svc)

	long := strings.Repeat("问", 256) // 256 chars > max:255
	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"`+long+`","answer":"blue","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeValidationFailed)
}

// --- POST /api/auth/find-password/code (V07125) ---

func TestFindPasswordCodeSuccessPhoneAndEmail(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{Sender: &fakeSender{}})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordCodePath, `{"channel":"phone","target":"13800000000"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("phone status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if data, ok := decodeEnvelope(t, w)["data"].(map[string]any); !ok || len(data) != 0 {
		t.Fatalf("phone data = %v, want empty object", decodeEnvelope(t, w)["data"])
	}

	w = doJSON(t, r, FindPasswordCodePath, `{"channel":"email","target":"alice@example.com"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("email status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
}

func TestFindPasswordCodeNotFound404(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{Sender: &fakeSender{}})
	r := newTestRouter(svc)

	for _, body := range []string{
		`{"channel":"phone","target":"13900000000"}`,
		`{"channel":"email","target":"nobody@example.com"}`,
	} {
		w := doJSON(t, r, FindPasswordCodePath, body)
		requireErrorEnvelope(t, w, http.StatusNotFound, svcfind.CodeNotFound)
	}
}

func TestFindPasswordCodeNotConfigured403(t *testing.T) {
	svc := svcfind.New(seededStore(), svcfind.Deps{Sender: &fakeSender{err: svcfind.ErrSmsNotConfigured}})
	r := newTestRouter(svc)
	w := doJSON(t, r, FindPasswordCodePath, `{"channel":"phone","target":"13800000000"}`)
	requireErrorEnvelope(t, w, http.StatusForbidden, svcfind.CodeSmsNotConfigured)

	svc2 := svcfind.New(seededStore(), svcfind.Deps{Sender: &fakeSender{err: svcfind.ErrMailNotConfigured}})
	r2 := newTestRouter(svc2)
	w = doJSON(t, r2, FindPasswordCodePath, `{"channel":"email","target":"alice@example.com"}`)
	requireErrorEnvelope(t, w, http.StatusForbidden, svcfind.CodeMailNotConfigured)
}

func TestFindPasswordCodeTooManyRequests429(t *testing.T) {
	svc := svcfind.New(seededStore(), svcfind.Deps{Sender: &fakeSender{err: svcfind.ErrTooManyRequests}})
	r := newTestRouter(svc)
	w := doJSON(t, r, FindPasswordCodePath, `{"channel":"phone","target":"13800000000"}`)
	requireErrorEnvelope(t, w, http.StatusTooManyRequests, svcfind.CodeTooManyRequests)
}

func TestFindPasswordCodeValidationFailed422(t *testing.T) {
	svc := svcfind.New(seededStore(), svcfind.Deps{Sender: &fakeSender{}})
	r := newTestRouter(svc)

	for _, body := range []string{
		`{}`,
		`{"channel":"sms","target":"13800000000"}`,   // channel not in email,phone
		`{"channel":"EMAIL","target":"13800000000"}`, // case-sensitive
		`{"channel":"phone"}`,                        // missing target
		`{"channel":"phone","target":""}`,            // empty target
		`{"channel":"phone","target":123}`,           // non-string target
	} {
		w := doJSON(t, r, FindPasswordCodePath, body)
		requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeValidationFailed)
	}
}

// --- POST /api/auth/find-password/reset (V07194) ---

func TestFindPasswordResetSuccess200(t *testing.T) {
	store := seededStore()
	inv := &fakeInvalidator{}
	svc := svcfind.New(store, svcfind.Deps{Verifier: &fakeVerifier{}, Invalidator: inv})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"123456","password":"newpass1","password2":"newpass1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if data, ok := decodeEnvelope(t, w)["data"].(map[string]any); !ok || len(data) != 0 {
		t.Fatalf("data = %v, want empty object", decodeEnvelope(t, w)["data"])
	}
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password was not rewritten")
	}
	if len(inv.ids) != 1 || inv.ids[0] != 1 {
		t.Fatalf("invalidator calls = %v, want [1]", inv.ids)
	}
}

// TestFindPasswordResetRevokesAllTokens is the G06 acceptance: a code reset
// drives the real auth.Service.InvalidateAllTokens so every previously-live
// token of the member dies at once.
func TestFindPasswordResetRevokesAllTokens(t *testing.T) {
	ctx := context.Background()
	as := auth.NewMemoryStore()
	ats := auth.NewMemoryTokenStore()
	authSvc := auth.New(as, ats, nil, auth.Deps{})
	as.Seed(&auth.User{ID: 1, Name: "alice01", Password: "$2a$10$deadbeef", Status: auth.StatusActive})

	for _, tok := range []string{"tok-old-1", "tok-old-2"} {
		if err := ats.Set(ctx, tok, 1); err != nil {
			t.Fatalf("Set(%s): %v", tok, err)
		}
		if err := ats.AddToIndex(ctx, 1, tok); err != nil {
			t.Fatalf("AddToIndex(%s): %v", tok, err)
		}
	}
	if u, err := authSvc.ResolveUser(ctx, "tok-old-1"); err != nil || u == nil {
		t.Fatalf("ResolveUser before reset = (%v, %v), want active user", u, err)
	}

	store := svcfind.NewMemoryStore()
	store.Seed(&svcfind.User{ID: 1, Name: "alice01", Phone: "13800000000", Password: "old-hash"})
	svc := svcfind.New(store, svcfind.Deps{Verifier: &fakeVerifier{}, Invalidator: authSvc})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"123456","password":"newpass1","password2":"newpass1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	for _, tok := range []string{"tok-old-1", "tok-old-2"} {
		if u, err := authSvc.ResolveUser(ctx, tok); err != nil || u != nil {
			t.Fatalf("ResolveUser(%s) after reset = (%v, %v), want (nil, nil)", tok, u, err)
		}
	}
}

func TestFindPasswordResetInvalidCode422(t *testing.T) {
	svc := svcfind.New(seededStore(), svcfind.Deps{Verifier: &fakeVerifier{err: errors.New("bad")}})
	r := newTestRouter(svc)
	w := doJSON(t, r, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"000000","password":"newpass1","password2":"newpass1"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeSmsVerifyCodeInvalid)

	svc2 := svcfind.New(seededStore(), svcfind.Deps{Verifier: &fakeVerifier{err: errors.New("bad")}})
	r2 := newTestRouter(svc2)
	w = doJSON(t, r2, FindPasswordResetPath,
		`{"channel":"email","target":"alice@example.com","code":"000000","password":"newpass1","password2":"newpass1"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeMailVerifyCodeInvalid)
}

func TestFindPasswordResetNotFound404(t *testing.T) {
	svc := svcfind.New(seededStore(), svcfind.Deps{Verifier: &fakeVerifier{}})
	r := newTestRouter(svc)
	w := doJSON(t, r, FindPasswordResetPath,
		`{"channel":"phone","target":"13900000000","code":"123456","password":"newpass1","password2":"newpass1"}`)
	requireErrorEnvelope(t, w, http.StatusNotFound, svcfind.CodeNotFound)
}

// TestFindPasswordResetMismatchDoesNotConsumeCode locks the v11 ordering: a
// password-confirmation mismatch is rejected before the code is consumed.
func TestFindPasswordResetMismatchDoesNotConsumeCode(t *testing.T) {
	store := seededStore()
	ver := &fakeVerifier{}
	svc := svcfind.New(store, svcfind.Deps{Verifier: ver})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"123456","password":"newpass1","password2":"different2"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeValidationFailed)
	if ver.calls != 0 {
		t.Fatalf("code must not be consumed on a mismatched password: %d calls", ver.calls)
	}
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on mismatch: %q", pw)
	}
}

func TestFindPasswordResetWeakDoesNotConsumeCode(t *testing.T) {
	store := seededStore()
	ver := &fakeVerifier{}
	svc := svcfind.New(store, svcfind.Deps{Verifier: ver})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"123456","password":"12345678","password2":"12345678"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodePasswordTooWeak)
	if ver.calls != 0 {
		t.Fatalf("code must not be consumed on a weak password: %d calls", ver.calls)
	}
}

// TestFindPasswordResetInvalidationFailureReported locks the V07194 security +
// dependency contract: the password write lands first (v11 sequential), but a
// wrapped token-revocation outage must surface as 503 dependency_unavailable +
// Retry-After: 3 — never a silent success leaving old tokens alive, and never a
// bare 500.
func TestFindPasswordResetInvalidationFailureReported(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{
		Verifier:    &fakeVerifier{},
		Invalidator: WrapInvalidator(&fakeInvalidator{err: errors.New("valkey down")}),
	})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"123456","password":"newpass1","password2":"newpass1"}`)
	requireDependencyUnavailable(t, w)
	// The password write lands first, then invalidation fails.
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password write should have landed before the invalidation failure")
	}
}

// TestFindPasswordResetUnwrappedInvalidatorInternal500 locks the "must wrap"
// boundary: an unwrapped (unknown) invalidator error is still reported (never a
// silent success), but as internal_error — the integrator must wire the
// production invalidator through WrapInvalidator to surface the v11 503
// dependency_unavailable contract.
func TestFindPasswordResetUnwrappedInvalidatorInternal500(t *testing.T) {
	store := seededStore()
	svc := svcfind.New(store, svcfind.Deps{
		Verifier:    &fakeVerifier{},
		Invalidator: &fakeInvalidator{err: errors.New("valkey down")}, // not wrapped
	})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"123456","password":"newpass1","password2":"newpass1"}`)
	requireErrorEnvelope(t, w, http.StatusInternalServerError, codeInternalError)
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password write should have landed before the invalidation failure")
	}
}

func TestFindPasswordResetValidationFailed422(t *testing.T) {
	svc := svcfind.New(seededStore(), svcfind.Deps{Verifier: &fakeVerifier{}})
	r := newTestRouter(svc)

	for _, body := range []string{
		`{}`,
		`{"channel":"sms","target":"13800000000","code":"123456","password":"newpass1","password2":"newpass1"}`,
		`{"channel":"phone","target":"13800000000","password":"newpass1","password2":"newpass1"}`,               // missing code
		`{"channel":"phone","target":"13800000000","code":123456,"password":"newpass1","password2":"newpass1"}`, // non-string code
	} {
		w := doJSON(t, r, FindPasswordResetPath, body)
		requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeValidationFailed)
	}
}

// --- WrapInvalidator unit test ---

func TestWrapInvalidatorNilInnerDependencyUnavailable(t *testing.T) {
	inv := WrapInvalidator(nil)
	if err := inv.InvalidateAllTokens(context.Background(), 1); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("nil-inner invalidator error = %v, want ErrDependencyUnavailable", err)
	}
}

// --- D08 domain acceptance entry ---

// TestD08 is the D08 domain acceptance entry for the find-password HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the trace.tsv V IDs owned by this slice — V07060 find-password,
// V07125 find-password/code, V07194 find-password/reset — each as a subtest
// that performs a real HTTP request through the gin router and asserts the v11
// status/machine-code contract, so an empty or skipped run cannot masquerade
// as a pass.
func TestD08(t *testing.T) {
	t.Run("V07060/find_password_success_and_captcha_mismatch", testD08FindPassword)
	t.Run("V07060/find_password_soft_hyphen_and_no_security_answer", testD08FindPasswordBypass)
	t.Run("V07125/find_password_code_send_and_not_found", testD08FindPasswordCode)
	t.Run("V07194/find_password_reset_and_token_revocation", testD08FindPasswordReset)
}

func testD08FindPassword(t *testing.T) {
	store := seededStore()
	inv := &fakeInvalidator{}
	svc := svcfind.New(store, svcfind.Deps{Captcha: &fakeCaptcha{ok: true}, Invalidator: inv})
	r := newTestRouter(svc)

	// Success (200, empty data object) + side effects.
	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"我最喜欢的颜色","answer":"blue","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("success status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if data, ok := decodeEnvelope(t, w)["data"].(map[string]any); !ok || len(data) != 0 {
		t.Fatalf("success data = %v, want empty object", decodeEnvelope(t, w)["data"])
	}
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password not rewritten on success")
	}
	if len(inv.ids) != 1 {
		t.Fatalf("invalidator calls = %v, want 1", inv.ids)
	}

	// Wrong answer → 422 find_password_answer_mismatch.
	svc2 := svcfind.New(seededStore(), svcfind.Deps{Captcha: &fakeCaptcha{ok: true}})
	r2 := newTestRouter(svc2)
	w = doJSON(t, r2, FindPasswordPath,
		`{"name":"alice01","question":"我最喜欢的颜色","answer":"red","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeFindPasswordAnswerMismatch)

	// Wrong captcha → 422 captcha_invalid.
	svc3 := svcfind.New(seededStore(), svcfind.Deps{Captcha: &fakeCaptcha{ok: false}})
	r3 := newTestRouter(svc3)
	w = doJSON(t, r3, FindPasswordPath,
		`{"name":"alice01","question":"q","answer":"a","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"bad"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeCaptchaInvalid)

	// Wrapped token-revocation outage → 503 dependency_unavailable + Retry-After.
	store4 := seededStore()
	svc4 := svcfind.New(store4, svcfind.Deps{
		Captcha:     &fakeCaptcha{ok: true},
		Invalidator: WrapInvalidator(&fakeInvalidator{err: errors.New("valkey down")}),
	})
	r4 := newTestRouter(svc4)
	w = doJSON(t, r4, FindPasswordPath,
		`{"name":"alice01","question":"我最喜欢的颜色","answer":"blue","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	requireDependencyUnavailable(t, w)
	if pw, _ := store4.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password write should land before the invalidation failure")
	}
}

func testD08FindPasswordBypass(t *testing.T) {
	// Soft-hyphen answer must not bypass the byte-for-byte comparison.
	svc := svcfind.New(seededStore(), svcfind.Deps{Captcha: &fakeCaptcha{ok: true}})
	r := newTestRouter(svc)
	w := doJSON(t, r, FindPasswordPath,
		`{"name":"alice01","question":"我最喜欢的颜色","answer":"bl\u00adue","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeFindPasswordAnswerMismatch)

	// No security answer (factory empty) → mismatch (not 404), password unchanged.
	store := svcfind.NewMemoryStore()
	store.Seed(&svcfind.User{ID: 1, Name: "alice01", Question: "", Answer: "", Password: "old-hash"})
	svc2 := svcfind.New(store, svcfind.Deps{Captcha: &fakeCaptcha{ok: true}})
	r2 := newTestRouter(svc2)
	w = doJSON(t, r2, FindPasswordPath,
		`{"name":"alice01","question":"任何问题","answer":"任何答案","password":"newpass1","password2":"newpass1","captcha_id":"cap","captcha_code":"1234"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeFindPasswordAnswerMismatch)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on no-security-answer: %q", pw)
	}
}

func testD08FindPasswordCode(t *testing.T) {
	sender := &fakeSender{}
	svc := svcfind.New(seededStore(), svcfind.Deps{Sender: sender})
	r := newTestRouter(svc)

	// Send success (200) and the sender receives the right channel/target.
	w := doJSON(t, r, FindPasswordCodePath, `{"channel":"phone","target":"13800000000"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("send status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if len(sender.channels) != 1 || sender.channels[0] != svcfind.ChannelPhone || len(sender.targets) != 1 || sender.targets[0] != "13800000000" {
		t.Fatalf("sender calls = %v/%v, want phone/13800000000", sender.channels, sender.targets)
	}

	// Unregistered target → 404 not_found.
	w = doJSON(t, r, FindPasswordCodePath, `{"channel":"phone","target":"13900000000"}`)
	requireErrorEnvelope(t, w, http.StatusNotFound, svcfind.CodeNotFound)

	// Not configured → 403.
	svc2 := svcfind.New(seededStore(), svcfind.Deps{Sender: &fakeSender{err: svcfind.ErrSmsNotConfigured}})
	r2 := newTestRouter(svc2)
	w = doJSON(t, r2, FindPasswordCodePath, `{"channel":"phone","target":"13800000000"}`)
	requireErrorEnvelope(t, w, http.StatusForbidden, svcfind.CodeSmsNotConfigured)
}

func testD08FindPasswordReset(t *testing.T) {
	// Success with token revocation via the real auth.Service.
	ctx := context.Background()
	as := auth.NewMemoryStore()
	ats := auth.NewMemoryTokenStore()
	authSvc := auth.New(as, ats, nil, auth.Deps{})
	as.Seed(&auth.User{ID: 1, Name: "alice01", Password: "$2a$10$deadbeef", Status: auth.StatusActive})
	if err := ats.Set(ctx, "tok-old-1", 1); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := ats.AddToIndex(ctx, 1, "tok-old-1"); err != nil {
		t.Fatalf("AddToIndex: %v", err)
	}

	store := svcfind.NewMemoryStore()
	store.Seed(&svcfind.User{ID: 1, Name: "alice01", Phone: "13800000000", Password: "old-hash"})
	svc := svcfind.New(store, svcfind.Deps{Verifier: &fakeVerifier{}, Invalidator: authSvc})
	r := newTestRouter(svc)

	w := doJSON(t, r, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"123456","password":"newpass1","password2":"newpass1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reset status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password not rewritten on reset")
	}
	if u, err := authSvc.ResolveUser(ctx, "tok-old-1"); err != nil || u != nil {
		t.Fatalf("ResolveUser after reset = (%v, %v), want (nil, nil)", u, err)
	}

	// Wrong code → 422 sms_verify_code_invalid.
	svc2 := svcfind.New(seededStore(), svcfind.Deps{Verifier: &fakeVerifier{err: errors.New("bad")}})
	r2 := newTestRouter(svc2)
	w = doJSON(t, r2, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"000000","password":"newpass1","password2":"newpass1"}`)
	requireErrorEnvelope(t, w, http.StatusUnprocessableEntity, svcfind.CodeSmsVerifyCodeInvalid)

	// Wrapped token-revocation outage → 503 dependency_unavailable + Retry-After.
	store3 := seededStore()
	svc3 := svcfind.New(store3, svcfind.Deps{
		Verifier:    &fakeVerifier{},
		Invalidator: WrapInvalidator(&fakeInvalidator{err: errors.New("valkey down")}),
	})
	r3 := newTestRouter(svc3)
	w = doJSON(t, r3, FindPasswordResetPath,
		`{"channel":"phone","target":"13800000000","code":"123456","password":"newpass1","password2":"newpass1"}`)
	requireDependencyUnavailable(t, w)
	if pw, _ := store3.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password write should land before the invalidation failure")
	}
}
