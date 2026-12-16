package sms

import (
	"context"
	"errors"
	"testing"
	"time"
)

var fixedTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// clock is a mutable time source shared by the service and the rate limiter, so
// tests can advance time deterministically.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type fakeConfig struct {
	cfg Config
	err error
}

func (f *fakeConfig) SMS(context.Context) (Config, error) { return f.cfg, f.err }

func validConfig() Config {
	return Config{
		Driver:                   DriverAliyun,
		AccessKeyID:              "ak",
		AccessKeySecret:          "sk",
		AppID:                    "1400000000",
		TencentV5AppKey:          "k",
		SignName:                 "sign",
		TemplateCodeRegister:     "SMS_REG",
		TemplateCodeBind:         "SMS_BIND",
		TemplateCodeFindPassword: "SMS_FIND",
		VerifyCodeRateMax:        1,
		VerifyCodeRateWindow:     60,
		VerifyCodeTTLSeconds:     300,
		VerifyCodeMaxAttempts:    5,
		HourlyLimit:              500,
		TestRateMax:              3,
		TestRateWindow:           60,
	}
}

func newTestService() (*Service, *MemoryStore, *fakeConfig, *fakeHTTP, *clock) {
	store := NewMemoryStore()
	cfg := &fakeConfig{cfg: validConfig()}
	clk := &clock{t: fixedTime}
	lim := NewFixedWindowLimiter(clk.now)
	http := newFakeHTTP()
	svc := New(cfg, lim, store, store, NewAliyunDriver(http), NewTencentDriver(http), NewTencentV5Driver(http))
	svc.now = clk.now
	svc.genCode = func() string { return "123456" }
	return svc, store, cfg, http, clk
}

// TestD12 is the D12 domain acceptance entry for the SMS slice. It groups the
// verification-code (12-notify.md A7 / SmsService.php:65,118), driver-registry
// (SmsService.php:261) and connection-test (V35049) acceptance cases under
// stable sub-test names so `go test -run '^TestD12$'` selects every case.
func TestD12(t *testing.T) {
	t.Run("A7/verification_code_enqueue_hash_and_queue", testEnqueueVerificationCode)
	t.Run("A7/verification_code_one_time_and_attempt_cap", testVerifyCodeOneTimeAndCap)
	t.Run("A7/unregistered_driver_is_sms_driver_invalid", testResolveDriverInvalid)
	t.Run("V35049/connection_test_synchronous_no_msg", testConnectionTestSynchronous)
}

func TestCodeAndHTTPStatus(t *testing.T) {
	cases := []struct {
		err    error
		code   string
		status int
	}{
		{ErrValidationFailed, CodeValidationFailed, 422},
		{ErrSmsDriverInvalid, CodeSmsDriverInvalid, 422},
		{ErrSmsVerifyCodeInvalid, CodeSmsVerifyCodeInvalid, 422},
		{ErrSmsNotConfigured, CodeSmsNotConfigured, 403},
		{ErrTooManyRequests, CodeTooManyRequests, 429},
		{context.Canceled, "", 0},
		{nil, "", 0},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.code {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
		if got := HTTPStatus(c.err); got != c.status {
			t.Errorf("HTTPStatus(%v) = %d, want %d", c.err, got, c.status)
		}
	}
}

func TestRegistry(t *testing.T) {
	for _, d := range []string{DriverAliyun, DriverTencent, DriverTencentV5} {
		if !isRegistered(d) {
			t.Errorf("isRegistered(%q) = false, want true", d)
		}
	}
	for _, d := range []string{"", "qcloud", "Aliyun", "tencent-v5", "unknown"} {
		if isRegistered(d) {
			t.Errorf("isRegistered(%q) = true, want false", d)
		}
	}
	for _, s := range []string{SceneRegister, SceneBind, SceneFindPassword} {
		if !isVerifyScene(s) {
			t.Errorf("isVerifyScene(%q) = false, want true", s)
		}
	}
	if isVerifyScene("reset_password") {
		t.Error("isVerifyScene(reset_password) = true, want false")
	}
}

func testEnqueueVerificationCode(t *testing.T) {
	ctx := context.Background()
	svc, store, cfg, _, _ := newTestService()

	if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}

	rows, jobs := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Type != TypeSMS || row.Scene != SceneRegister || row.Status != StatusPending {
		t.Fatalf("row = %+v, want type=1 scene=register status=pending", row)
	}
	if row.Target != "13800138000" {
		t.Fatalf("target = %q", row.Target)
	}
	// The plaintext never persists: only its sha256 hash.
	if row.Code == "123456" {
		t.Fatalf("row.code stored plaintext %q", row.Code)
	}
	if row.Code != sha256hex("123456") {
		t.Fatalf("row.code = %q, want sha256 of 123456", row.Code)
	}
	if !row.ConsumedAtIsNil() {
		t.Fatalf("row consumed_at = %v, want nil", row.ConsumedAt)
	}
	if want := fixedTime.Add(300 * time.Second); !row.ExpiresAt.Equal(want) {
		t.Fatalf("expires = %v, want %v (default 300s TTL)", row.ExpiresAt, want)
	}

	if len(jobs) != 1 {
		t.Fatalf("jobs = %d, want 1", len(jobs))
	}
	job := jobs[0]
	if job.To != "13800138000" || job.TemplateCode != "SMS_REG" || job.Params["code"] != "123456" {
		t.Fatalf("job = %+v", job)
	}
	if job.MsgID != row.ID {
		t.Fatalf("job.MsgID = %d, want %d", job.MsgID, row.ID)
	}

	// Template code is chosen per scene (v11 templateCodeForScene).
	svc2, store2, _, _, clk2 := newTestService()
	clk2.t = clk2.t.Add(time.Second)
	if err := svc2.EnqueueVerificationCode(ctx, "13800138001", SceneFindPassword); err != nil {
		t.Fatalf("find_password enqueue: %v", err)
	}
	_, jobs2 := store2.Snapshot()
	if jobs2[0].TemplateCode != "SMS_FIND" {
		t.Fatalf("find_password template = %q, want SMS_FIND", jobs2[0].TemplateCode)
	}
	_ = cfg
}

func testEnqueueInvalidScene(t *testing.T) {
	svc, store, _, _, _ := newTestService()
	err := svc.EnqueueVerificationCode(context.Background(), "13800138000", "reset_password")
	if !errors.Is(err, ErrValidationFailed) || Code(err) != CodeValidationFailed {
		t.Fatalf("err = %v (code=%q), want validation_failed", err, Code(err))
	}
	rows, jobs := store.Snapshot()
	if len(rows) != 0 || len(jobs) != 0 {
		t.Fatalf("invalid scene wrote %d rows / %d jobs, want 0/0", len(rows), len(jobs))
	}
}

func testEnqueueNotConfigured(t *testing.T) {
	svc, store, cfg, _, _ := newTestService()
	cfg.cfg.Driver = ""
	err := svc.EnqueueVerificationCode(context.Background(), "13800138000", SceneRegister)
	if !errors.Is(err, ErrSmsNotConfigured) || Code(err) != CodeSmsNotConfigured || HTTPStatus(err) != 403 {
		t.Fatalf("err = %v (code=%q status=%d), want sms_not_configured 403", err, Code(err), HTTPStatus(err))
	}
	rows, jobs := store.Snapshot()
	if len(rows) != 0 || len(jobs) != 0 {
		t.Fatalf("unconfigured enqueue wrote %d rows / %d jobs, want 0/0", len(rows), len(jobs))
	}
}

func TestEnqueueRateLimits(t *testing.T) {
	ctx := context.Background()

	t.Run("per_target", func(t *testing.T) {
		svc, _, cfg, _, clk := newTestService()
		cfg.cfg.VerifyCodeRateMax = 1
		cfg.cfg.VerifyCodeRateWindow = 60
		if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
			t.Fatalf("first enqueue: %v", err)
		}
		err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister)
		if !errors.Is(err, ErrTooManyRequests) || HTTPStatus(err) != 429 {
			t.Fatalf("second enqueue = %v (status=%d), want too_many_requests 429", err, HTTPStatus(err))
		}
		// A different target is not rate-limited by the per-target window.
		clk.t = clk.t.Add(time.Second)
		if err := svc.EnqueueVerificationCode(ctx, "13800138001", SceneRegister); err != nil {
			t.Fatalf("other target enqueue: %v", err)
		}
	})

	t.Run("global_hourly", func(t *testing.T) {
		svc, _, cfg, _, clk := newTestService()
		cfg.cfg.HourlyLimit = 1
		if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
			t.Fatalf("first enqueue: %v", err)
		}
		clk.t = clk.t.Add(time.Second)
		err := svc.EnqueueVerificationCode(ctx, "13800138001", SceneRegister)
		if !errors.Is(err, ErrTooManyRequests) {
			t.Fatalf("second target enqueue = %v, want too_many_requests (hourly cap)", err)
		}
	})
}

func TestEnqueueInvalidatesPriorCode(t *testing.T) {
	ctx := context.Background()
	svc, store, cfg, _, clk := newTestService()
	cfg.cfg.VerifyCodeRateMax = 100 // no per-target interference in this case

	if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
		t.Fatalf("first enqueue: %v", err)
	}
	clk.t = clk.t.Add(time.Second)
	if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
		t.Fatalf("second enqueue: %v", err)
	}

	rows, _ := store.Snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].ConsumedAtIsNil() {
		t.Fatalf("first code not superseded (consumed_at still nil)")
	}
	if !rows[1].ConsumedAtIsNil() {
		t.Fatalf("newest code already consumed")
	}

	// The old code can no longer verify (only the newest is found).
	err := svc.VerifyCode(ctx, "13800138000", SceneRegister, "000000")
	if !errors.Is(err, ErrSmsVerifyCodeInvalid) {
		t.Fatalf("verify after supersede = %v, want sms_verify_code_invalid", err)
	}
}

func testVerifyCodeOneTimeAndCap(t *testing.T) {
	ctx := context.Background()
	svc, store, cfg, _, clk := newTestService()
	cfg.cfg.VerifyCodeMaxAttempts = 3
	cfg.cfg.VerifyCodeRateMax = 100 // no per-target interference in this case

	if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	// Correct code verifies once.
	if err := svc.VerifyCode(ctx, "13800138000", SceneRegister, "123456"); err != nil {
		t.Fatalf("first verify: %v", err)
	}
	rows, _ := store.Snapshot()
	if rows[0].ConsumedAtIsNil() {
		t.Fatalf("consumed_at still nil after successful verify")
	}

	// Replay of the same code -> unified sms_verify_code_invalid.
	err := svc.VerifyCode(ctx, "13800138000", SceneRegister, "123456")
	if !errors.Is(err, ErrSmsVerifyCodeInvalid) || Code(err) != CodeSmsVerifyCodeInvalid {
		t.Fatalf("replay = %v (code=%q), want sms_verify_code_invalid", err, Code(err))
	}

	// A fresh code, then wrong attempts until the cap consumes it.
	clk.t = clk.t.Add(61 * time.Second) // leave the per-target rate window too
	svc.genCode = func() string { return "654321" }
	if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
		t.Fatalf("second enqueue: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := svc.VerifyCode(ctx, "13800138000", SceneRegister, "000000"); !errors.Is(err, ErrSmsVerifyCodeInvalid) {
			t.Fatalf("wrong attempt %d = %v, want sms_verify_code_invalid", i+1, err)
		}
	}
	rows, _ = store.Snapshot()
	if rows[1].Attempts != 3 {
		t.Fatalf("attempts = %d, want 3", rows[1].Attempts)
	}
	if rows[1].ConsumedAtIsNil() {
		t.Fatalf("attempt-capped code not consumed")
	}
	// The correct code now fails too (capped).
	err = svc.VerifyCode(ctx, "13800138000", SceneRegister, "654321")
	if !errors.Is(err, ErrSmsVerifyCodeInvalid) {
		t.Fatalf("correct-after-cap = %v, want sms_verify_code_invalid", err)
	}
}

func TestVerifyCodeExpiryAndMissing(t *testing.T) {
	ctx := context.Background()
	svc, store, cfg, _, clk := newTestService()

	if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	// Advance past the 300s TTL.
	clk.t = clk.t.Add(301 * time.Second)
	err := svc.VerifyCode(ctx, "13800138000", SceneRegister, "123456")
	if !errors.Is(err, ErrSmsVerifyCodeInvalid) {
		t.Fatalf("expired verify = %v, want sms_verify_code_invalid", err)
	}
	rows, _ := store.Snapshot()
	if rows[0].ConsumedAtIsNil() {
		t.Fatalf("expired code not marked consumed")
	}

	// Missing row (no code ever issued for this target/scene).
	err = svc.VerifyCode(ctx, "13900000000", SceneRegister, "123456")
	if !errors.Is(err, ErrSmsVerifyCodeInvalid) {
		t.Fatalf("missing verify = %v, want sms_verify_code_invalid", err)
	}

	// Scene isolation: a register code does not verify under bind.
	svc2, _, _, _, clk2 := newTestService()
	if err := svc2.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
		t.Fatalf("enqueue register: %v", err)
	}
	clk2.t = clk2.t.Add(time.Second)
	err = svc2.VerifyCode(ctx, "13800138000", SceneBind, "123456")
	if !errors.Is(err, ErrSmsVerifyCodeInvalid) {
		t.Fatalf("cross-scene verify = %v, want sms_verify_code_invalid", err)
	}
	_ = cfg
}

func TestVerifyCodeTTLDefault300s(t *testing.T) {
	ctx := context.Background()
	svc, store, cfg, _, _ := newTestService()
	cfg.cfg.VerifyCodeTTLSeconds = 0 // under-populated -> default 300

	if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	rows, _ := store.Snapshot()
	if want := fixedTime.Add(300 * time.Second); !rows[0].ExpiresAt.Equal(want) {
		t.Fatalf("expires = %v, want %v (default 300s)", rows[0].ExpiresAt, want)
	}
}

func testResolveDriverInvalid(t *testing.T) {
	svc, _, _, _, _ := newTestService()
	if _, err := svc.resolveDriver("aliyun"); err != nil {
		t.Fatalf("resolveDriver(aliyun) = %v", err)
	}
	if _, err := svc.resolveDriver("tencent"); err != nil {
		t.Fatalf("resolveDriver(tencent) = %v", err)
	}
	if _, err := svc.resolveDriver("tencent_v5"); err != nil {
		t.Fatalf("resolveDriver(tencent_v5) = %v", err)
	}
	_, err := svc.resolveDriver("qcloud")
	if !errors.Is(err, ErrSmsDriverInvalid) || Code(err) != CodeSmsDriverInvalid || HTTPStatus(err) != 422 {
		t.Fatalf("resolveDriver(qcloud) = %v (code=%q status=%d), want sms_driver_invalid 422", err, Code(err), HTTPStatus(err))
	}
}

func TestDeliver(t *testing.T) {
	ctx := context.Background()
	svc, store, cfg, http, _ := newTestService()

	// Seed a msg row by enqueuing, then deliver through the fake client.
	if err := svc.EnqueueVerificationCode(ctx, "13800138000", SceneRegister); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	rows, jobs := store.Snapshot()
	msgID := jobs[0].MsgID

	http.getResp = jsonBody(t, 200, `{"Code":"OK"}`)
	if err := svc.Deliver(ctx, msgID, "13800138000", "SMS_REG", map[string]string{"code": "123456"}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	rows, _ = store.Snapshot()
	if rows[0].Status != StatusSent {
		t.Fatalf("status = %d, want sent(1)", rows[0].Status)
	}
	if len(http.gets) != 1 {
		t.Fatalf("http gets = %d, want 1", len(http.gets))
	}

	// Unregistered driver -> sms_driver_invalid (no send).
	cfg.cfg.Driver = "qcloud"
	err := svc.Deliver(ctx, msgID, "13800138000", "SMS_REG", nil)
	if !errors.Is(err, ErrSmsDriverInvalid) {
		t.Fatalf("Deliver(unregistered) = %v, want sms_driver_invalid", err)
	}
	if len(http.gets) != 1 {
		t.Fatalf("http gets after invalid driver = %d, want 1", len(http.gets))
	}

	_ = rows
}

func testConnectionTestSynchronous(t *testing.T) {
	ctx := context.Background()
	svc, store, cfg, http, _ := newTestService()
	cfg.cfg.TestRateMax = 100 // isolate the mapping cases from the rate-limit test

	// Success: one synchronous send, no job enqueued, no msg row written.
	http.getResp = jsonBody(t, 200, `{"Code":"OK"}`)
	res, err := svc.TestConnection(ctx, 1, "13800138000", "SMS_REG", map[string]string{"code": "123456"})
	if err != nil {
		t.Fatalf("TestConnection: %v", err)
	}
	if !res.OK || res.Reason != ReasonOK {
		t.Fatalf("result = %+v, want ok", res)
	}
	if len(http.gets) != 1 {
		t.Fatalf("http gets = %d, want 1", len(http.gets))
	}
	rows, jobs := store.Snapshot()
	if len(rows) != 0 || len(jobs) != 0 {
		t.Fatalf("connection test wrote %d rows / %d jobs, want 0/0 (synchronous, no msg)", len(rows), len(jobs))
	}

	// Empty driver -> not_configured (no send).
	cfg.cfg.Driver = ""
	res, err = svc.TestConnection(ctx, 1, "13800138000", "SMS_REG", nil)
	if err != nil || res.OK || res.Reason != ReasonNotConfigured {
		t.Fatalf("empty driver = %+v err=%v, want not_configured", res, err)
	}

	// Unregistered driver -> driver_invalid (no send).
	cfg.cfg.Driver = "qcloud"
	res, err = svc.TestConnection(ctx, 1, "13800138000", "SMS_REG", nil)
	if err != nil || res.OK || res.Reason != ReasonDriverInvalid {
		t.Fatalf("bad driver = %+v err=%v, want driver_invalid", res, err)
	}

	// Provider business failure -> client_error (still no msg write).
	cfg.cfg.Driver = DriverAliyun
	http.getResp = jsonBody(t, 200, `{"Code":"isv.BUSINESS_LIMIT_CONTROL"}`)
	res, err = svc.TestConnection(ctx, 1, "13800138000", "SMS_REG", nil)
	if err != nil || res.OK || res.Reason != ReasonClientError {
		t.Fatalf("provider fail = %+v err=%v, want client_error", res, err)
	}
}

func TestConnectionTestFailureMappingAndRateLimit(t *testing.T) {
	ctx := context.Background()
	svc, _, cfg, http, _ := newTestService()
	cfg.cfg.Driver = DriverAliyun
	cfg.cfg.TestRateMax = 100 // isolate the mapping cases from the rate-limit test

	// SSRF intercept -> host_blocked.
	http.getErr = &BlockedURLError{URL: "https://127.0.0.1/"}
	res, err := svc.TestConnection(ctx, 1, "1", "T", nil)
	if err != nil || res.OK || res.Reason != ReasonHostBlocked {
		t.Fatalf("blocked = %+v err=%v, want host_blocked", res, err)
	}

	// Network kinds map to their reason.
	for _, c := range []struct {
		kind NetworkErrorKind
		want string
	}{
		{KindTimeout, ReasonTimeout},
		{KindServerError, ReasonServerError},
		{KindConnectionFailed, ReasonConnectionFailed},
	} {
		http.getErr = &NetworkError{Kind: c.kind, Message: "x"}
		res, err = svc.TestConnection(ctx, 1, "1", "T", nil)
		if err != nil || res.OK || res.Reason != c.want {
			t.Fatalf("kind %v = %+v err=%v, want %s", c.kind, res, err, c.want)
		}
	}

	// Rate limit: a fresh service with the default test_rate_max=3; the 4th
	// call overflows (each call, including failures, consumes the window).
	svc2, _, _, http2, _ := newTestService()
	http2.getResp = jsonBody(t, 200, `{"Code":"OK"}`)
	for i := 0; i < 3; i++ {
		if _, err := svc2.TestConnection(ctx, 1, "1", "T", nil); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	_, err = svc2.TestConnection(ctx, 1, "1", "T", nil)
	if !errors.Is(err, ErrTooManyRequests) || HTTPStatus(err) != 429 {
		t.Fatalf("4th call = %v (status=%d), want too_many_requests 429", err, HTTPStatus(err))
	}
}
