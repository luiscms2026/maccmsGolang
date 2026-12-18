package configtest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/sms"
	"github.com/gin-gonic/gin"
)

// --- synthetic service doubles (real mail.Service / sms.Service over fakes) ---

type fakeMailConfig struct{ cfg mail.Config }

func (f fakeMailConfig) MailConfig(_ context.Context) (mail.Config, error) { return f.cfg, nil }

type fakeMailer struct {
	err   error
	calls int
}

func (f *fakeMailer) Send(_ context.Context, _ mail.MailerConfig, _ mail.MailMessage) error {
	f.calls++
	return f.err
}

func newMailService(t *testing.T, cfg mail.Config, mailerErr error) (*mail.Service, *fakeMailer) {
	t.Helper()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	fm := &fakeMailer{err: mailerErr}
	svc := mail.New(
		mail.NewMemoryStore(func() time.Time { return now }),
		fakeMailConfig{cfg: cfg},
		mail.WithMailer(fm),
		mail.WithRateLimiter(mail.NewFixedWindowLimiter(func() time.Time { return now })),
		mail.WithNow(func() time.Time { return now }),
	)
	return svc, fm
}

// mailCfg is a synthetic SMTP config: host is a public test IP literal
// (203.0.113.5, TEST-NET-3) so the default SSRF guard allows it without DNS.
// Password is a synthetic secret used only to assert it never reaches a
// response.
func mailCfg() mail.Config {
	return mail.Config{
		Driver:   "smtp",
		Host:     "203.0.113.5",
		Port:     587,
		Password: "synthetic-mail-secret",
		Username: "synthetic-user",
		TestTo:   "admin@example.test",
		SiteName: "合成站",
	}
}

type fakeSmsConfig struct{ cfg sms.Config }

func (f fakeSmsConfig) SMS(_ context.Context) (sms.Config, error) { return f.cfg, nil }

type fakeDriver struct {
	err   error
	calls int
}

func (f *fakeDriver) Send(_ context.Context, _ sms.SmsConfig, _ sms.Message) error {
	f.calls++
	return f.err
}

func newSmsService(t *testing.T, cfg sms.Config, driverErr error) (*sms.Service, *fakeDriver) {
	t.Helper()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	store := sms.NewMemoryStore()
	aliyun := &fakeDriver{err: driverErr}
	svc := sms.New(
		fakeSmsConfig{cfg: cfg},
		sms.NewFixedWindowLimiter(func() time.Time { return now }),
		store,
		store,
		aliyun, &fakeDriver{}, &fakeDriver{},
	)
	return svc, aliyun
}

func smsCfg() sms.Config {
	return sms.Config{
		Driver:          sms.DriverAliyun,
		AccessKeyID:     "synthetic-access-key",
		AccessKeySecret: "synthetic-sms-secret",
		SignName:        "合成签名",
		TestRateMax:     3,
		TestRateWindow:  60,
	}
}

// --- router + request helpers ---

type fixedAdminID int64

func (f fixedAdminID) AdminID(*gin.Context) int64 { return int64(f) }

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

type resultView struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope, resultView) {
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
	var rv resultView
	if len(env.Data) > 0 && env.Data[0] == '{' {
		if err := json.Unmarshal(env.Data, &rv); err != nil {
			t.Fatalf("decode data %q: %v", env.Data, err)
		}
	}
	return w, env, rv
}

func errorCode(t *testing.T, env envelope) string {
	t.Helper()
	var m map[string]string
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode error data %q: %v", env.Data, err)
	}
	return m["error"]
}

// --- mail tests ---

func TestMailTestSuccessReturnsOK(t *testing.T) {
	svc, fm := newMailService(t, mailCfg(), nil)
	api := NewApi(svc, nil, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	w, env, rv := do(t, r, http.MethodPost, "/admin/config/mail/test", `{"to":"ops@example.test"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	if !rv.OK || rv.Reason != "ok" {
		t.Fatalf("result = %+v, want {ok:true reason:ok}", rv)
	}
	if fm.calls != 1 {
		t.Fatalf("mailer calls = %d, want 1", fm.calls)
	}
	// The response must not contain any credential.
	if strings.Contains(w.Body.String(), "synthetic-mail-secret") || strings.Contains(w.Body.String(), "synthetic-user") {
		t.Fatalf("response leaked a credential: %s", w.Body.String())
	}
}

func TestMailTestDefaultToUsesConfiguredTestTo(t *testing.T) {
	svc, _ := newMailService(t, mailCfg(), nil)
	api := NewApi(svc, nil, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	w, _, rv := do(t, r, http.MethodPost, "/admin/config/mail/test", "")
	if w.Code != http.StatusOK || !rv.OK {
		t.Fatalf("empty body => status %d result %+v, want ok", w.Code, rv)
	}

	// Empty "to" is also "use the default" (v11 testMail converts empty to null).
	w2, _, rv2 := do(t, r, http.MethodPost, "/admin/config/mail/test", `{"to":""}`)
	if w2.Code != http.StatusOK || !rv2.OK {
		t.Fatalf("empty to => status %d result %+v, want ok", w2.Code, rv2)
	}
}

func TestMailTestFailureReturnsReasonWithoutSecret(t *testing.T) {
	svc, _ := newMailService(t, mailCfg(), mail.ErrTimeout)
	api := NewApi(svc, nil, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	w, env, rv := do(t, r, http.MethodPost, "/admin/config/mail/test", `{"to":"ops@example.test"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	if rv.OK || rv.Reason != "timeout" {
		t.Fatalf("result = %+v, want {ok:false reason:timeout}", rv)
	}
	if strings.Contains(w.Body.String(), "synthetic-mail-secret") || strings.Contains(w.Body.String(), "synthetic-user") {
		t.Fatalf("response leaked a credential: %s", w.Body.String())
	}
}

func TestMailTestNotConfigured(t *testing.T) {
	cfg := mailCfg()
	cfg.Driver = ""
	svc, fm := newMailService(t, cfg, nil)
	api := NewApi(svc, nil, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	w, _, rv := do(t, r, http.MethodPost, "/admin/config/mail/test", "")
	if w.Code != http.StatusOK || rv.OK || rv.Reason != "not_configured" {
		t.Fatalf("status %d result %+v, want ok=false reason=not_configured", w.Code, rv)
	}
	if fm.calls != 0 {
		t.Fatalf("mailer calls = %d, want 0 (never sends when not configured)", fm.calls)
	}
}

func TestMailTestInvalidRecipientReturns422(t *testing.T) {
	svc, _ := newMailService(t, mailCfg(), nil)
	api := NewApi(svc, nil, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	w, env, _ := do(t, r, http.MethodPost, "/admin/config/mail/test", `{"to":"not-an-email"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if errorCode(t, env) != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", errorCode(t, env))
	}
}

func TestMailTestToTooLongReturns422(t *testing.T) {
	svc, _ := newMailService(t, mailCfg(), nil)
	api := NewApi(svc, nil, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	long := strings.Repeat("a", 141) + "@example.test" // > 150 chars
	w, env, _ := do(t, r, http.MethodPost, "/admin/config/mail/test", `{"to":"`+long+`"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if errorCode(t, env) != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", errorCode(t, env))
	}
}

func TestMailTestRateLimitedReturns429(t *testing.T) {
	cfg := mailCfg()
	cfg.TestRateMax = 3
	cfg.TestRateWindow = 60
	svc, _ := newMailService(t, cfg, nil)
	api := NewApi(svc, nil, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	for i := 0; i < 3; i++ {
		w, _, rv := do(t, r, http.MethodPost, "/admin/config/mail/test", "")
		if w.Code != http.StatusOK || !rv.OK {
			t.Fatalf("call %d: status %d result %+v, want ok", i, w.Code, rv)
		}
	}
	w, env, _ := do(t, r, http.MethodPost, "/admin/config/mail/test", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("4th call status = %d, want 429", w.Code)
	}
	if errorCode(t, env) != "too_many_requests" {
		t.Fatalf("error = %q, want too_many_requests", errorCode(t, env))
	}
}

// --- sms tests ---

func TestSmsTestSuccessReturnsOK(t *testing.T) {
	svc, driver := newSmsService(t, smsCfg(), nil)
	api := NewApi(nil, svc, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	w, env, rv := do(t, r, http.MethodPost, "/admin/config/sms/test", `{"to":"13800138000","template_code":"SMS_123456","params":{"code":"123456"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	if !rv.OK || rv.Reason != "ok" {
		t.Fatalf("result = %+v, want {ok:true reason:ok}", rv)
	}
	if driver.calls != 1 {
		t.Fatalf("driver calls = %d, want 1", driver.calls)
	}
	if strings.Contains(w.Body.String(), "synthetic-sms-secret") || strings.Contains(w.Body.String(), "synthetic-access-key") {
		t.Fatalf("response leaked a credential: %s", w.Body.String())
	}
}

func TestSmsTestFailureReturnsReasonWithoutSecret(t *testing.T) {
	svc, _ := newSmsService(t, smsCfg(), &sms.NetworkError{Kind: sms.KindTimeout})
	api := NewApi(nil, svc, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	w, _, rv := do(t, r, http.MethodPost, "/admin/config/sms/test", `{"to":"13800138000","template_code":"SMS_123456"}`)
	if w.Code != http.StatusOK || rv.OK || rv.Reason != "timeout" {
		t.Fatalf("status %d result %+v, want ok=false reason=timeout", w.Code, rv)
	}
	if strings.Contains(w.Body.String(), "synthetic-sms-secret") || strings.Contains(w.Body.String(), "synthetic-access-key") {
		t.Fatalf("response leaked a credential: %s", w.Body.String())
	}
}

func TestSmsTestUnknownDriverReturnsDriverInvalid(t *testing.T) {
	cfg := smsCfg()
	cfg.Driver = "unknown_driver"
	svc, driver := newSmsService(t, cfg, nil)
	api := NewApi(nil, svc, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	w, _, rv := do(t, r, http.MethodPost, "/admin/config/sms/test", `{"to":"13800138000","template_code":"SMS_123456"}`)
	if w.Code != http.StatusOK || rv.OK || rv.Reason != "driver_invalid" {
		t.Fatalf("status %d result %+v, want ok=false reason=driver_invalid", w.Code, rv)
	}
	if driver.calls != 0 {
		t.Fatalf("driver calls = %d, want 0 (unknown driver resolves before any send)", driver.calls)
	}
}

func TestSmsTestNotConfigured(t *testing.T) {
	cfg := smsCfg()
	cfg.Driver = ""
	svc, driver := newSmsService(t, cfg, nil)
	api := NewApi(nil, svc, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	w, _, rv := do(t, r, http.MethodPost, "/admin/config/sms/test", `{"to":"13800138000","template_code":"SMS_123456"}`)
	if w.Code != http.StatusOK || rv.OK || rv.Reason != "not_configured" {
		t.Fatalf("status %d result %+v, want ok=false reason=not_configured", w.Code, rv)
	}
	if driver.calls != 0 {
		t.Fatalf("driver calls = %d, want 0", driver.calls)
	}
}

func TestSmsTestValidation(t *testing.T) {
	svc, _ := newSmsService(t, smsCfg(), nil)
	api := NewApi(nil, svc, cmsadmin.NewPointAuthorizer("*"), fixedAdminID(7))
	r := newRouter(api)

	cases := []struct {
		name string
		body string
	}{
		{name: "missing_body", body: ""},
		{name: "missing_to", body: `{"template_code":"SMS_123456"}`},
		{name: "missing_template_code", body: `{"to":"13800138000"}`},
		{name: "to_not_digits", body: `{"to":"abc","template_code":"SMS_123456"}`},
		{name: "to_too_short", body: `{"to":"1234","template_code":"SMS_123456"}`},
		{name: "to_too_long", body: `{"to":"123456789012345678901","template_code":"SMS_123456"}`},
		{name: "template_too_long", body: `{"to":"13800138000","template_code":"` + strings.Repeat("x", 65) + `"}`},
		{name: "unknown_key", body: `{"to":"13800138000","template_code":"SMS_123456","extra":1}`},
		{name: "params_not_object", body: `{"to":"13800138000","template_code":"SMS_123456","params":[1,2]}`},
		{name: "non_object_body", body: `[1,2,3]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, env, _ := do(t, r, http.MethodPost, "/admin/config/sms/test", tc.body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if errorCode(t, env) != "validation_failed" {
				t.Fatalf("error = %q, want validation_failed", errorCode(t, env))
			}
		})
	}
}

// --- authorization (default deny + point semantics + no side effect) ---

func TestMailTestDefaultDenyWithoutAuthorizer(t *testing.T) {
	svc, fm := newMailService(t, mailCfg(), nil)
	api := NewApi(svc, nil, nil, fixedAdminID(7)) // nil authorizer -> default deny
	r := newRouter(api)

	w, env, _ := do(t, r, http.MethodPost, "/admin/config/mail/test", `{"to":"ops@example.test"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if errorCode(t, env) != "forbidden" {
		t.Fatalf("error = %q, want forbidden", errorCode(t, env))
	}
	if fm.calls != 0 {
		t.Fatalf("mailer calls = %d, want 0 (no side effect on deny)", fm.calls)
	}
}

func TestSmsTestDefaultDenyWithoutAuthorizer(t *testing.T) {
	svc, driver := newSmsService(t, smsCfg(), nil)
	api := NewApi(nil, svc, nil, fixedAdminID(7))
	r := newRouter(api)

	w, _, _ := do(t, r, http.MethodPost, "/admin/config/sms/test", `{"to":"13800138000","template_code":"SMS_123456"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if driver.calls != 0 {
		t.Fatalf("driver calls = %d, want 0 (no side effect on deny)", driver.calls)
	}
}

func TestMailTestPointSemantics(t *testing.T) {
	cases := []struct {
		name   string
		points []string
		want   int
	}{
		{name: "no_points_deny", points: nil, want: http.StatusForbidden},
		{name: "wrong_scope_deny", points: []string{"config_scope.sms"}, want: http.StatusForbidden},
		{name: "coarse_update_allows", points: []string{"config.update"}, want: http.StatusOK},
		{name: "scope_mail_allows", points: []string{"config_scope.mail"}, want: http.StatusOK},
		{name: "read_point_denies", points: []string{"config.read"}, want: http.StatusForbidden},
		{name: "wildcard_allows", points: []string{"*"}, want: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, fm := newMailService(t, mailCfg(), nil)
			api := NewApi(svc, nil, cmsadmin.NewPointAuthorizer(tc.points...), fixedAdminID(7))
			r := newRouter(api)
			w, _, _ := do(t, r, http.MethodPost, "/admin/config/mail/test", `{"to":"ops@example.test"}`)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusForbidden && fm.calls != 0 {
				t.Fatalf("mailer calls = %d, want 0 on deny", fm.calls)
			}
		})
	}
}

func TestSmsTestPointSemantics(t *testing.T) {
	cases := []struct {
		name   string
		points []string
		want   int
	}{
		{name: "wrong_scope_deny", points: []string{"config_scope.mail"}, want: http.StatusForbidden},
		{name: "coarse_update_allows", points: []string{"config.update"}, want: http.StatusOK},
		{name: "scope_sms_allows", points: []string{"config_scope.sms"}, want: http.StatusOK},
		{name: "read_point_denies", points: []string{"config.read"}, want: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, driver := newSmsService(t, smsCfg(), nil)
			api := NewApi(nil, svc, cmsadmin.NewPointAuthorizer(tc.points...), fixedAdminID(7))
			r := newRouter(api)
			w, _, _ := do(t, r, http.MethodPost, "/admin/config/sms/test", `{"to":"13800138000","template_code":"SMS_123456"}`)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusForbidden && driver.calls != 0 {
				t.Fatalf("driver calls = %d, want 0 on deny", driver.calls)
			}
		})
	}
}

// TestDenyPrecedesBodyValidation locks the v11 ordering: permission is checked
// before the body is read, so a denied request is 403 even with a malformed
// body and the service is never reached.
func TestDenyPrecedesBodyValidation(t *testing.T) {
	svc, fm := newMailService(t, mailCfg(), nil)
	api := NewApi(svc, nil, cmsadmin.NewPointAuthorizer("config_scope.sms"), fixedAdminID(7)) // wrong scope
	r := newRouter(api)

	w, env, _ := do(t, r, http.MethodPost, "/admin/config/mail/test", `{bad json`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (permission before body)", w.Code)
	}
	if errorCode(t, env) != "forbidden" {
		t.Fatalf("error = %q, want forbidden", errorCode(t, env))
	}
	if fm.calls != 0 {
		t.Fatalf("mailer calls = %d, want 0", fm.calls)
	}
}
