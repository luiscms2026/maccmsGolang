package bind

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/binding"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/sms"
	"github.com/gin-gonic/gin"
)

const (
	synPassword = "pw-123"
	heldPhone   = "13800138000"
	heldEmail   = "target@example.com"
)

// --- synthetic test doubles (no DB / cache / network) ---

// stubResolver is the injectable bearer-auth resolver returning a fixed member
// identity (ID + stored password hash).
type stubResolver struct {
	u  binding.User
	ok bool
}

func (r stubResolver) ResolveUser(*gin.Context) (binding.User, bool) { return r.u, r.ok }

type testPwd struct{ accept string }

func (p testPwd) Verify(pw, _ string) bool { return pw == p.accept }

type testCodes struct {
	valid map[string]bool
	err   error
}

func (c testCodes) VerifyCode(ch, target, code string) error {
	if c.valid[ch+"|"+target+"|"+code] {
		return nil
	}
	if c.err != nil {
		return c.err
	}
	return errors.New("invalid code")
}

type testSender struct {
	err   error
	calls []string
}

func (s *testSender) EnqueueCode(ch, target string) error {
	s.calls = append(s.calls, ch+"|"+target)
	return s.err
}

type testLimiter struct{ err error }

func (l testLimiter) Assert(_, _ string, _, _ int) error { return l.err }

// newSvc builds a real binding.Service over a seeded in-memory store with the
// given ports (nil falls back to the package's safe defaults).
func newSvc(seed []binding.MemoryUser, pwd binding.PasswordVerifier, lim binding.RateLimiter, codes binding.CodeVerifier, sender binding.CodeSender, hosts binding.EmailHosts) (*binding.Service, *binding.MemoryStore) {
	st := binding.NewMemoryStore(seed...)
	return binding.New(st, pwd, lim, codes, sender, hosts), st
}

// authedResolver returns the resolver that identifies member id with the given
// stored hash.
func authedResolver(id uint64) stubResolver {
	return stubResolver{u: binding.User{ID: id, Password: "hash"}, ok: true}
}

func newRouter(svc Service, users UserResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc, users))
	return r
}

func doJSON(t *testing.T, r http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd *strings.Reader
	if body == "" {
		rd = strings.NewReader("")
	} else {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeEnv(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response not JSON: %v\nbody=%q", err, w.Body.String())
	}
	return out
}

// assertEnvelope checks the success envelope shape and that data is the empty
// object (v11 ApiResponse::ok((object) [])).
func assertOK(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnv(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	data, ok := env["data"].(map[string]any)
	if !ok || len(data) != 0 {
		t.Fatalf("data = %v, want empty object {}", env["data"])
	}
	if tid, _ := env["trace_id"].(string); !traceIDRe.MatchString(tid) {
		t.Fatalf("trace_id = %v, want 32-hex", env["trace_id"])
	}
}

// assertError checks the failure envelope shape and machine code.
func assertError(t *testing.T, w *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body=%s)", w.Code, wantStatus, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env["status"] != "error" {
		t.Fatalf("status field = %v, want error", env["status"])
	}
	if env["error"] != wantCode {
		t.Fatalf("error = %v, want %q", env["error"], wantCode)
	}
	if msg, _ := env["message"].(string); msg == "" {
		t.Fatalf("message empty for %q", wantCode)
	}
	if tid, _ := env["trace_id"].(string); !traceIDRe.MatchString(tid) {
		t.Fatalf("trace_id = %v, want 32-hex", env["trace_id"])
	}
}

// TestD08 is the D08 domain acceptance entry for the member bind/unbind HTTP
// slice (docs/AGENTS.md requires a TestDxx entry; run with
// -run '^TestD08$'). It aggregates the trace.tsv V IDs owned by this slice —
// V07733 send-code, V07810 bind, V07882 unbind — each as a subtest performing
// a real HTTP request through the gin router and asserting the v11 status/
// machine-code contract, so an empty or skipped run cannot masquerade as a
// pass.
func TestD08(t *testing.T) {
	t.Run("V07733/send_code", testD08SendCode)
	t.Run("V07810/bind", testD08Bind)
	t.Run("V07882/unbind", testD08Unbind)
	t.Run("auth_ordering", testD08AuthOrdering)
	t.Run("fault_injection_rollback", testD08FaultInjection)
}

func testD08SendCode(t *testing.T) {
	sender := &testSender{}
	svc, _ := newSvc(nil, nil, nil, nil, sender, nil)
	r := newRouter(svc, authedResolver(1))

	// Success: enqueues exactly once, data is the empty object.
	w := doJSON(t, r, http.MethodPost, "/api/user/bind/send-code", `{"channel":"phone","target":"`+heldPhone+`"}`)
	assertOK(t, w)
	if len(sender.calls) != 1 || sender.calls[0] != "phone|"+heldPhone {
		t.Fatalf("sender calls = %v, want [phone|%s]", sender.calls, heldPhone)
	}

	// Unauthenticated → 401.
	svc2, _ := newSvc(nil, nil, nil, nil, &testSender{}, nil)
	r2 := newRouter(svc2, stubResolver{ok: false})
	w = doJSON(t, r2, http.MethodPost, "/api/user/bind/send-code", `{"channel":"phone","target":"`+heldPhone+`"}`)
	assertError(t, w, http.StatusUnauthorized, codeUnauthenticated)

	// Shape failures → 422 validation_failed.
	for _, body := range []string{
		`{}`,
		`{"channel":"wechat","target":"13800138000"}`,
		`{"channel":"phone"}`,
		`{"channel":"phone","target":""}`,
		`{"channel":"phone","target":13800138000}`,
		`{"channel":"phone","target":null}`,
		`{"channel":"phone","target":"` + strings.Repeat("1", 121) + `"}`,
	} {
		w = doJSON(t, r, http.MethodPost, "/api/user/bind/send-code", body)
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	}
	if len(sender.calls) != 1 {
		t.Fatalf("sender called %d times after rejections, want still 1", len(sender.calls))
	}

	// Channel not configured → 403 (v11 sms_not_configured / mail_not_configured).
	svc3, _ := newSvc(nil, nil, nil, nil, &testSender{err: sms.ErrSmsNotConfigured}, nil)
	r3 := newRouter(svc3, authedResolver(1))
	w = doJSON(t, r3, http.MethodPost, "/api/user/bind/send-code", `{"channel":"phone","target":"`+heldPhone+`"}`)
	assertError(t, w, http.StatusForbidden, sms.CodeSmsNotConfigured)

	svc4, _ := newSvc(nil, nil, nil, nil, &testSender{err: mail.ErrMailNotConfigured}, nil)
	r4 := newRouter(svc4, authedResolver(1))
	w = doJSON(t, r4, http.MethodPost, "/api/user/bind/send-code", `{"channel":"email","target":"`+heldEmail+`"}`)
	assertError(t, w, http.StatusForbidden, mail.CodeMailNotConfigured)

	// Sender rate limit → 429 too_many_requests.
	svc5, _ := newSvc(nil, nil, nil, nil, &testSender{err: sms.ErrTooManyRequests}, nil)
	r5 := newRouter(svc5, authedResolver(1))
	w = doJSON(t, r5, http.MethodPost, "/api/user/bind/send-code", `{"channel":"phone","target":"`+heldPhone+`"}`)
	assertError(t, w, http.StatusTooManyRequests, "too_many_requests")
}

func testD08Bind(t *testing.T) {
	// Success: silent transfer from holder (2) to actor (1).
	holder := binding.MemoryUser{ID: 2, Phone: heldPhone}
	actor := binding.MemoryUser{ID: 1}
	codes := testCodes{valid: map[string]bool{"phone|" + heldPhone + "|123456": true}}
	svc, st := newSvc([]binding.MemoryUser{actor, holder}, testPwd{accept: synPassword}, nil, codes, nil, nil)
	r := newRouter(svc, authedResolver(1))

	w := doJSON(t, r, http.MethodPost, "/api/user/bind", `{"channel":"phone","target":"`+heldPhone+`","code":"123456","password":"`+synPassword+`"}`)
	assertOK(t, w)
	snap := st.Snapshot()
	if snap[1].Phone != heldPhone || snap[2].Phone != "" {
		t.Fatalf("transfer wrong: user1=%q user2=%q", snap[1].Phone, snap[2].Phone)
	}

	// Wrong password → 422 old_password_incorrect, no transfer.
	svc2, st2 := newSvc([]binding.MemoryUser{{ID: 1}, {ID: 2, Phone: heldPhone}}, testPwd{accept: synPassword}, nil, codes, nil, nil)
	r2 := newRouter(svc2, authedResolver(1))
	w = doJSON(t, r2, http.MethodPost, "/api/user/bind", `{"channel":"phone","target":"`+heldPhone+`","code":"123456","password":"wrong"}`)
	assertError(t, w, http.StatusUnprocessableEntity, binding.CodeOldPasswordIncorrect)
	if snap := st2.Snapshot(); snap[2].Phone != heldPhone || snap[1].Phone != "" {
		t.Fatalf("state changed on wrong password: user1=%q user2=%q", snap[1].Phone, snap[2].Phone)
	}

	// Bad phone code → 422 sms_verify_code_invalid.
	svc3, _ := newSvc([]binding.MemoryUser{{ID: 1}}, testPwd{accept: synPassword}, nil, testCodes{err: errors.New("bad")}, nil, nil)
	r3 := newRouter(svc3, authedResolver(1))
	w = doJSON(t, r3, http.MethodPost, "/api/user/bind", `{"channel":"phone","target":"`+heldPhone+`","code":"bad","password":"`+synPassword+`"}`)
	assertError(t, w, http.StatusUnprocessableEntity, binding.CodeSmsVerifyCodeInvalid)

	// Bad email code → 422 mail_verify_code_invalid.
	svc4, _ := newSvc([]binding.MemoryUser{{ID: 1}}, testPwd{accept: synPassword}, nil, testCodes{err: errors.New("bad")}, nil, nil)
	r4 := newRouter(svc4, authedResolver(1))
	w = doJSON(t, r4, http.MethodPost, "/api/user/bind", `{"channel":"email","target":"`+heldEmail+`","code":"bad","password":"`+synPassword+`"}`)
	assertError(t, w, http.StatusUnprocessableEntity, binding.CodeMailVerifyCodeInvalid)

	// Rate limit → 429 too_many_requests.
	svc5, _ := newSvc([]binding.MemoryUser{{ID: 1}}, testPwd{accept: synPassword}, testLimiter{err: errors.New("window full")}, testCodes{}, nil, nil)
	r5 := newRouter(svc5, authedResolver(1))
	w = doJSON(t, r5, http.MethodPost, "/api/user/bind", `{"channel":"phone","target":"`+heldPhone+`","code":"123456","password":"`+synPassword+`"}`)
	assertError(t, w, http.StatusTooManyRequests, "too_many_requests")

	// Email host blocked → 422 email_host_not_allowed.
	hosts := func() ([]string, []string) { return []string{"allowed.com"}, nil }
	svc6, _ := newSvc([]binding.MemoryUser{{ID: 1}, {ID: 2, Email: heldEmail}}, testPwd{accept: synPassword}, nil, testCodes{valid: map[string]bool{"email|" + heldEmail + "|123456": true}}, nil, hosts)
	r6 := newRouter(svc6, authedResolver(1))
	w = doJSON(t, r6, http.MethodPost, "/api/user/bind", `{"channel":"email","target":"`+heldEmail+`","code":"123456","password":"`+synPassword+`"}`)
	assertError(t, w, http.StatusUnprocessableEntity, binding.CodeEmailHostNotAllowed)

	// Missing/typed fields → 422 validation_failed.
	svc7, _ := newSvc([]binding.MemoryUser{{ID: 1}}, testPwd{accept: synPassword}, nil, testCodes{}, nil, nil)
	r7 := newRouter(svc7, authedResolver(1))
	for _, body := range []string{
		`{}`,
		`{"channel":"phone","target":"` + heldPhone + `","code":"123456"}`,
		`{"channel":"phone","target":"` + heldPhone + `","code":"123456","password":""}`,
		`{"channel":"phone","target":"` + heldPhone + `","code":123456,"password":"` + synPassword + `"}`,
	} {
		w = doJSON(t, r7, http.MethodPost, "/api/user/bind", body)
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	}
}

func testD08Unbind(t *testing.T) {
	// Success clears the column.
	svc, st := newSvc([]binding.MemoryUser{{ID: 1, Phone: heldPhone}}, testPwd{accept: synPassword}, nil, nil, nil, nil)
	r := newRouter(svc, authedResolver(1))
	w := doJSON(t, r, http.MethodPost, "/api/user/unbind", `{"channel":"phone","password":"`+synPassword+`"}`)
	assertOK(t, w)
	if got := st.Snapshot()[1].Phone; got != "" {
		t.Fatalf("phone = %q, want cleared", got)
	}

	// Idempotent: already-empty column still succeeds.
	w = doJSON(t, r, http.MethodPost, "/api/user/unbind", `{"channel":"phone","password":"`+synPassword+`"}`)
	assertOK(t, w)

	// Wrong password → 422 old_password_incorrect.
	svc2, st2 := newSvc([]binding.MemoryUser{{ID: 1, Phone: heldPhone}}, testPwd{accept: synPassword}, nil, nil, nil, nil)
	r2 := newRouter(svc2, authedResolver(1))
	w = doJSON(t, r2, http.MethodPost, "/api/user/unbind", `{"channel":"phone","password":"wrong"}`)
	assertError(t, w, http.StatusUnprocessableEntity, binding.CodeOldPasswordIncorrect)
	if got := st2.Snapshot()[1].Phone; got != heldPhone {
		t.Fatalf("phone = %q, want unchanged", got)
	}

	// Invalid channel → 422 validation_failed.
	w = doJSON(t, r2, http.MethodPost, "/api/user/unbind", `{"channel":"wechat","password":"`+synPassword+`"}`)
	assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)

	// Guest → 401.
	r3 := newRouter(svc2, stubResolver{ok: false})
	w = doJSON(t, r3, http.MethodPost, "/api/user/unbind", `{"channel":"phone","password":"`+synPassword+`"}`)
	assertError(t, w, http.StatusUnauthorized, codeUnauthenticated)
}

// testD08AuthOrdering proves the v11 route order: the bearer-auth gate runs
// before body validation, so a guest with a malformed body is 401, not 422.
func testD08AuthOrdering(t *testing.T) {
	svc, _ := newSvc(nil, nil, nil, nil, nil, nil)
	r := newRouter(svc, stubResolver{ok: false})
	w := doJSON(t, r, http.MethodPost, "/api/user/bind", `{not-json`)
	assertError(t, w, http.StatusUnauthorized, codeUnauthenticated)
}

// testD08FaultInjection proves the A05 silent-transfer rollback through the
// HTTP layer: a persistence write failure after password+code verification
// surfaces as 500 internal_error and leaves both parties unchanged; clearing
// the fault and retrying succeeds.
func testD08FaultInjection(t *testing.T) {
	holder := binding.MemoryUser{ID: 2, Email: heldEmail}
	actor := binding.MemoryUser{ID: 1, Email: "old@example.com"}
	codes := testCodes{valid: map[string]bool{"email|" + heldEmail + "|123456": true}}
	svc, st := newSvc([]binding.MemoryUser{actor, holder}, testPwd{accept: synPassword}, nil, codes, nil, nil)
	r := newRouter(svc, authedResolver(1))

	st.FailSet(errors.New("synthetic db write failure"))
	w := doJSON(t, r, http.MethodPost, "/api/user/bind", `{"channel":"email","target":"`+heldEmail+`","code":"123456","password":"`+synPassword+`"}`)
	assertError(t, w, http.StatusInternalServerError, codeInternalError)
	snap := st.Snapshot()
	if snap[2].Email != heldEmail || snap[1].Email != "old@example.com" {
		t.Fatalf("rollback wrong: user1=%q user2=%q", snap[1].Email, snap[2].Email)
	}

	st.FailSet(nil)
	w = doJSON(t, r, http.MethodPost, "/api/user/bind", `{"channel":"email","target":"`+heldEmail+`","code":"123456","password":"`+synPassword+`"}`)
	assertOK(t, w)
	snap = st.Snapshot()
	if snap[1].Email != heldEmail || snap[2].Email != "" {
		t.Fatalf("retry transfer wrong: user1=%q user2=%q", snap[1].Email, snap[2].Email)
	}
}

// TestShapeValidationUnknownKeysIgnored confirms unknown body keys are ignored
// (v11 think-validate checks only the listed rules) and a non-object/null body
// is 422.
func TestShapeValidationUnknownKeysIgnored(t *testing.T) {
	sender := &testSender{}
	svc, _ := newSvc(nil, nil, nil, nil, sender, nil)
	r := newRouter(svc, authedResolver(1))

	w := doJSON(t, r, http.MethodPost, "/api/user/bind/send-code", `{"channel":"phone","target":"`+heldPhone+`","extra":"ignored"}`)
	assertOK(t, w)

	for _, body := range []string{`[1,2]`, `"str"`, `null`, ``} {
		w = doJSON(t, r, http.MethodPost, "/api/user/bind/send-code", body)
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	}
}

// TestEmailBindSilentTransfer confirms a full email bind moves the value from
// its holder to the actor in one request (the phone path is covered in
// testD08Bind; this pins the email channel end-to-end).
func TestEmailBindSilentTransfer(t *testing.T) {
	codes := testCodes{valid: map[string]bool{"email|" + heldEmail + "|123456": true}}
	svc, st := newSvc(
		[]binding.MemoryUser{{ID: 1}, {ID: 2, Email: heldEmail}},
		testPwd{accept: synPassword}, nil, codes, nil, nil,
	)
	r := newRouter(svc, authedResolver(1))
	w := doJSON(t, r, http.MethodPost, "/api/user/bind", `{"channel":"email","target":"`+heldEmail+`","code":"123456","password":"`+synPassword+`"}`)
	assertOK(t, w)
	snap := st.Snapshot()
	if snap[1].Email != heldEmail || snap[2].Email != "" {
		t.Fatalf("transfer wrong: user1=%q user2=%q", snap[1].Email, snap[2].Email)
	}
}
