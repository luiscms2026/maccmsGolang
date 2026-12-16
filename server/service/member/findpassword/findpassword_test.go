package findpassword

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
)

// --- fakes ---

type fakeCaptcha struct {
	ok      bool
	err     error
	calls   int
	gotID   string
	gotCode string
}

func (f *fakeCaptcha) Verify(id, code string) (bool, error) {
	f.calls++
	f.gotID, f.gotCode = id, code
	return f.ok, f.err
}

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

type verifCall struct{ channel, target, code string }

type fakeVerifier struct {
	err   error
	calls []verifCall
}

func (f *fakeVerifier) VerifyCode(channel, target, code string) error {
	f.calls = append(f.calls, verifCall{channel, target, code})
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

// --- helpers ---

func ctx() context.Context { return context.Background() }

func newSvc(store Store, deps Deps) *Service { return New(store, deps) }

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if Code(err) != code {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), code, err)
	}
}

// seeded returns a store with one member that has a security question/answer
// set, plus an email and phone for the code path.
func seeded() *MemoryStore {
	store := NewMemoryStore()
	store.Seed(&User{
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

// --- code mapping ---

func TestCodeUnknownAndNil(t *testing.T) {
	if Code(errors.New("boom")) != "" {
		t.Fatal("unknown error must map to empty code")
	}
	if Code(nil) != "" {
		t.Fatal("nil error must map to empty code")
	}
}

func TestCodeCoversAllSentinels(t *testing.T) {
	pairs := []struct {
		err  error
		code string
	}{
		{ErrValidationFailed, CodeValidationFailed},
		{ErrNotFound, CodeNotFound},
		{ErrPasswordTooWeak, CodePasswordTooWeak},
		{ErrFindPasswordAnswerMismatch, CodeFindPasswordAnswerMismatch},
		{ErrCaptchaInvalid, CodeCaptchaInvalid},
		{ErrCaptchaServiceUnavailable, CodeCaptchaServiceUnavailable},
		{ErrSmsVerifyCodeInvalid, CodeSmsVerifyCodeInvalid},
		{ErrMailVerifyCodeInvalid, CodeMailVerifyCodeInvalid},
		{ErrSmsNotConfigured, CodeSmsNotConfigured},
		{ErrMailNotConfigured, CodeMailNotConfigured},
		{ErrTooManyRequests, CodeTooManyRequests},
	}
	for _, p := range pairs {
		if Code(p.err) != p.code {
			t.Fatalf("Code(%v) = %q, want %q", p.err, Code(p.err), p.code)
		}
	}
}

// --- FindPassword: captcha gate (always on) ---

func TestFindPasswordSuccess(t *testing.T) {
	store := seeded()
	inv := &fakeInvalidator{}
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}, Invalidator: inv})

	err := svc.FindPassword(ctx(), "alice01", "我最喜欢的颜色", "blue", "newpass1", "newpass1", "cap-id", "1234")
	if err != nil {
		t.Fatalf("FindPassword: %v", err)
	}
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password was not rewritten")
	}
	if len(inv.ids) != 1 || inv.ids[0] != 1 {
		t.Fatalf("invalidator calls = %v, want [1]", inv.ids)
	}
}

func TestFindPasswordCaptchaWrong(t *testing.T) {
	store := seeded()
	inv := &fakeInvalidator{}
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: false}, Invalidator: inv})

	err := svc.FindPassword(ctx(), "alice01", "我最喜欢的颜色", "blue", "newpass1", "newpass1", "cap-id", "bad")
	wantCode(t, err, CodeCaptchaInvalid)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on captcha failure: %q", pw)
	}
	if len(inv.ids) != 0 {
		t.Fatalf("invalidator must not be called on captcha failure: %v", inv.ids)
	}
}

func TestFindPasswordCaptchaUnavailable(t *testing.T) {
	store := seeded()
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{err: errors.New("down")}})

	err := svc.FindPassword(ctx(), "alice01", "我最喜欢的颜色", "blue", "newpass1", "newpass1", "cap-id", "1234")
	wantCode(t, err, CodeCaptchaServiceUnavailable)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on captcha failure: %q", pw)
	}
}

func TestFindPasswordCaptchaBeatsPasswordMismatch(t *testing.T) {
	// v11 order: the always-on captcha is checked before anything else, so a
	// wrong captcha wins over a mismatched password confirmation.
	store := seeded()
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: false}})
	err := svc.FindPassword(ctx(), "alice01", "我最喜欢的颜色", "blue", "newpass1", "different2", "cap-id", "bad")
	wantCode(t, err, CodeCaptchaInvalid)
}

// --- FindPassword: new-password checks ---

func TestFindPasswordMismatchedConfirmation(t *testing.T) {
	store := seeded()
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}})
	err := svc.FindPassword(ctx(), "alice01", "我最喜欢的颜色", "blue", "newpass1", "newpass2", "cap-id", "1234")
	wantCode(t, err, CodeValidationFailed)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on mismatch: %q", pw)
	}
}

func TestFindPasswordWeakPassword(t *testing.T) {
	weak := []string{
		"a1",                          // too short (2 bytes)
		strings.Repeat("a", 72) + "1", // 73 bytes
		"abcdefgh",                    // no digit
		"12345678",                    // no letter
	}
	for _, pw := range weak {
		store := seeded()
		svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}})
		err := svc.FindPassword(ctx(), "alice01", "我最喜欢的颜色", "blue", pw, pw, "cap-id", "1234")
		wantCode(t, err, CodePasswordTooWeak)
		if got, _ := store.PasswordOf(1); got != "old-hash" {
			t.Fatalf("password %q changed on weak password: %q", pw, got)
		}
	}
}

// --- FindPassword: identity matching (single error code) ---

func TestFindPasswordUserNotFound(t *testing.T) {
	store := seeded()
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}})
	err := svc.FindPassword(ctx(), "ghost01", "q", "a", "newpass1", "newpass1", "cap-id", "1234")
	wantCode(t, err, CodeFindPasswordAnswerMismatch)
}

func TestFindPasswordWrongQuestion(t *testing.T) {
	store := seeded()
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}})
	err := svc.FindPassword(ctx(), "alice01", "别的颜色", "blue", "newpass1", "newpass1", "cap-id", "1234")
	wantCode(t, err, CodeFindPasswordAnswerMismatch)
}

func TestFindPasswordWrongAnswer(t *testing.T) {
	store := seeded()
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}})
	err := svc.FindPassword(ctx(), "alice01", "我最喜欢的颜色", "red", "newpass1", "newpass1", "cap-id", "1234")
	wantCode(t, err, CodeFindPasswordAnswerMismatch)
}

func TestFindPasswordNameTrimmed(t *testing.T) {
	store := seeded()
	inv := &fakeInvalidator{}
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}, Invalidator: inv})
	// PHP User::where('name', trim($name)) — leading/trailing PHP-trim chars
	// are stripped before the lookup.
	if err := svc.FindPassword(ctx(), "  alice01\n", "我最喜欢的颜色", "blue", "newpass1", "newpass1", "cap-id", "1234"); err != nil {
		t.Fatalf("FindPassword with padded name: %v", err)
	}
	if len(inv.ids) != 1 {
		t.Fatalf("invalidator calls = %v, want [1]", inv.ids)
	}
}

// --- FindPassword: byte-for-byte answer comparison (utf8mb4 soft-hyphen) ---

func TestFindPasswordByteExactAnswerComparison(t *testing.T) {
	// The question/answer columns are utf8mb4_0900_ai_ci: soft hyphens,
	// zero-width chars and BOM compare equal to their absence in SQL. The
	// service must compare byte-for-byte, so any such alteration is a mismatch.
	cases := []struct {
		name     string
		question string
		answer   string
	}{
		{name: "soft hyphen inserted", question: "我最喜欢的颜色", answer: "bl\u00adue"},
		{name: "zero-width space prefix", question: "我最喜欢的颜色", answer: "\u200bblue"},
		{name: "BOM prefix", question: "我最喜欢的颜色", answer: "\ufeffblue"},
		{name: "trailing space", question: "我最喜欢的颜色", answer: "blue "},
		{name: "case differs", question: "我最喜欢的颜色", answer: "Blue"},
		{name: "empty answer", question: "我最喜欢的颜色", answer: ""},
		{name: "question soft hyphen", question: "我最喜欢的颜\u00ad色", answer: "blue"},
	}
	for _, tc := range cases {
		store := seeded()
		svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}})
		err := svc.FindPassword(ctx(), "alice01", tc.question, tc.answer, "newpass1", "newpass1", "cap-id", "1234")
		wantCode(t, err, CodeFindPasswordAnswerMismatch)
		if pw, _ := store.PasswordOf(1); pw != "old-hash" {
			t.Fatalf("%s: password changed on mismatch: %q", tc.name, pw)
		}
	}
}

func TestFindPasswordStoredSoftHyphenMatchesByteExact(t *testing.T) {
	// The stored answer itself may legitimately contain a soft hyphen; only a
	// byte-identical submission matches.
	store := NewMemoryStore()
	store.Seed(&User{ID: 1, Name: "alice01", Question: "q", Answer: "bl\u00adue", Password: "old-hash"})
	inv := &fakeInvalidator{}
	svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}, Invalidator: inv})

	if err := svc.FindPassword(ctx(), "alice01", "q", "blue", "newpass1", "newpass1", "cap-id", "1234"); Code(err) != CodeFindPasswordAnswerMismatch {
		t.Fatalf("plain 'blue' must not match stored soft-hyphen answer, got %v", err)
	}
	if err := svc.FindPassword(ctx(), "alice01", "q", "bl\u00adue", "newpass1", "newpass1", "cap-id", "1234"); err != nil {
		t.Fatalf("byte-identical soft-hyphen answer must match: %v", err)
	}
	if len(inv.ids) != 1 {
		t.Fatalf("invalidator calls = %v, want [1]", inv.ids)
	}
}

// --- FindPasswordCode ---

func TestFindPasswordCodeInvalidChannel(t *testing.T) {
	svc := newSvc(seeded(), Deps{Sender: &fakeSender{}})
	err := svc.FindPasswordCode(ctx(), "sms", "13800000000")
	wantCode(t, err, CodeValidationFailed)
}

func TestFindPasswordCodeEmptyTarget(t *testing.T) {
	svc := newSvc(seeded(), Deps{Sender: &fakeSender{}})
	err := svc.FindPasswordCode(ctx(), ChannelPhone, "   ")
	wantCode(t, err, CodeValidationFailed)
}

func TestFindPasswordCodeTargetNotFound(t *testing.T) {
	svc := newSvc(seeded(), Deps{Sender: &fakeSender{}})
	err := svc.FindPasswordCode(ctx(), ChannelPhone, "13900000000")
	wantCode(t, err, CodeNotFound)
}

func TestFindPasswordCodeEmailNotFound(t *testing.T) {
	svc := newSvc(seeded(), Deps{Sender: &fakeSender{}})
	err := svc.FindPasswordCode(ctx(), ChannelEmail, "nobody@example.com")
	wantCode(t, err, CodeNotFound)
}

func TestFindPasswordCodeEnqueues(t *testing.T) {
	sender := &fakeSender{}
	svc := newSvc(seeded(), Deps{Sender: sender})
	if err := svc.FindPasswordCode(ctx(), ChannelPhone, "13800000000"); err != nil {
		t.Fatalf("FindPasswordCode: %v", err)
	}
	if len(sender.channels) != 1 || sender.channels[0] != ChannelPhone || len(sender.targets) != 1 || sender.targets[0] != "13800000000" {
		t.Fatalf("sender calls = %v/%v, want phone/13800000000", sender.channels, sender.targets)
	}

	sender2 := &fakeSender{}
	svc2 := newSvc(seeded(), Deps{Sender: sender2})
	if err := svc2.FindPasswordCode(ctx(), ChannelEmail, "alice@example.com"); err != nil {
		t.Fatalf("FindPasswordCode email: %v", err)
	}
	if len(sender2.channels) != 1 || sender2.channels[0] != ChannelEmail {
		t.Fatalf("sender email calls = %v, want [email]", sender2.channels)
	}
}

func TestFindPasswordCodeSenderErrorPropagated(t *testing.T) {
	svc := newSvc(seeded(), Deps{Sender: &fakeSender{err: ErrSmsNotConfigured}})
	err := svc.FindPasswordCode(ctx(), ChannelPhone, "13800000000")
	wantCode(t, err, CodeSmsNotConfigured)

	svc2 := newSvc(seeded(), Deps{Sender: &fakeSender{err: ErrTooManyRequests}})
	if err := svc2.FindPasswordCode(ctx(), ChannelPhone, "13800000000"); Code(err) != CodeTooManyRequests {
		t.Fatalf("Code = %q, want too_many_requests", Code(err))
	}
}

// --- FindPasswordReset ---

func TestFindPasswordResetInvalidChannel(t *testing.T) {
	svc := newSvc(seeded(), Deps{Verifier: &fakeVerifier{}})
	err := svc.FindPasswordReset(ctx(), "mail", "alice@example.com", "123456", "newpass1", "newpass1")
	wantCode(t, err, CodeValidationFailed)
}

func TestFindPasswordResetEmptyTarget(t *testing.T) {
	svc := newSvc(seeded(), Deps{Verifier: &fakeVerifier{}})
	err := svc.FindPasswordReset(ctx(), ChannelPhone, " \t", "123456", "newpass1", "newpass1")
	wantCode(t, err, CodeValidationFailed)
}

func TestFindPasswordResetTargetNotFound(t *testing.T) {
	svc := newSvc(seeded(), Deps{Verifier: &fakeVerifier{}})
	err := svc.FindPasswordReset(ctx(), ChannelEmail, "ghost@example.com", "123456", "newpass1", "newpass1")
	wantCode(t, err, CodeNotFound)
}

func TestFindPasswordResetPasswordMismatchDoesNotConsumeCode(t *testing.T) {
	ver := &fakeVerifier{}
	store := seeded()
	svc := newSvc(store, Deps{Verifier: ver})
	err := svc.FindPasswordReset(ctx(), ChannelPhone, "13800000000", "123456", "newpass1", "different2")
	wantCode(t, err, CodeValidationFailed)
	if len(ver.calls) != 0 {
		t.Fatalf("code must not be consumed on a mismatched password: %v", ver.calls)
	}
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on mismatch: %q", pw)
	}
}

func TestFindPasswordResetWeakPasswordDoesNotConsumeCode(t *testing.T) {
	ver := &fakeVerifier{}
	store := seeded()
	svc := newSvc(store, Deps{Verifier: ver})
	err := svc.FindPasswordReset(ctx(), ChannelPhone, "13800000000", "123456", "12345678", "12345678")
	wantCode(t, err, CodePasswordTooWeak)
	if len(ver.calls) != 0 {
		t.Fatalf("code must not be consumed on a weak password: %v", ver.calls)
	}
}

func TestFindPasswordResetWrongCodePhone(t *testing.T) {
	store := seeded()
	svc := newSvc(store, Deps{Verifier: &fakeVerifier{err: errors.New("bad")}})
	err := svc.FindPasswordReset(ctx(), ChannelPhone, "13800000000", "000000", "newpass1", "newpass1")
	wantCode(t, err, CodeSmsVerifyCodeInvalid)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on bad code: %q", pw)
	}
}

func TestFindPasswordResetWrongCodeEmail(t *testing.T) {
	store := seeded()
	svc := newSvc(store, Deps{Verifier: &fakeVerifier{err: errors.New("bad")}})
	err := svc.FindPasswordReset(ctx(), ChannelEmail, "alice@example.com", "000000", "newpass1", "newpass1")
	wantCode(t, err, CodeMailVerifyCodeInvalid)
	if pw, _ := store.PasswordOf(1); pw != "old-hash" {
		t.Fatalf("password changed on bad code: %q", pw)
	}
}

func TestFindPasswordResetSuccessPhone(t *testing.T) {
	store := seeded()
	ver := &fakeVerifier{}
	inv := &fakeInvalidator{}
	svc := newSvc(store, Deps{Verifier: ver, Invalidator: inv})

	if err := svc.FindPasswordReset(ctx(), ChannelPhone, "13800000000", "123456", "newpass1", "newpass1"); err != nil {
		t.Fatalf("FindPasswordReset: %v", err)
	}
	if len(ver.calls) != 1 || ver.calls[0].channel != ChannelPhone || ver.calls[0].code != "123456" {
		t.Fatalf("verifier calls = %v, want one phone call with code 123456", ver.calls)
	}
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password was not rewritten")
	}
	if len(inv.ids) != 1 || inv.ids[0] != 1 {
		t.Fatalf("invalidator calls = %v, want [1]", inv.ids)
	}
}

func TestFindPasswordResetSuccessEmail(t *testing.T) {
	store := seeded()
	inv := &fakeInvalidator{}
	svc := newSvc(store, Deps{Verifier: &fakeVerifier{}, Invalidator: inv})

	if err := svc.FindPasswordReset(ctx(), ChannelEmail, "alice@example.com", "123456", "newpass1", "newpass1"); err != nil {
		t.Fatalf("FindPasswordReset email: %v", err)
	}
	if len(inv.ids) != 1 || inv.ids[0] != 1 {
		t.Fatalf("invalidator calls = %v, want [1]", inv.ids)
	}
}

func TestFindPasswordResetInvalidationFailureReported(t *testing.T) {
	// The password write lands before invalidation (v11 sequential), but a
	// failed invalidation must surface as an error — never a silent success
	// that left old tokens alive.
	store := seeded()
	svc := newSvc(store, Deps{
		Verifier:    &fakeVerifier{},
		Invalidator: &fakeInvalidator{err: errors.New("valkey down")},
	})
	err := svc.FindPasswordReset(ctx(), ChannelPhone, "13800000000", "123456", "newpass1", "newpass1")
	if err == nil {
		t.Fatal("invalidation failure must be reported")
	}
	if pw, _ := store.PasswordOf(1); pw == "old-hash" {
		t.Fatal("password write should have landed before the invalidation failure")
	}
}

// --- fail-closed nil defaults ---

func TestNewNilDepsFailClosed(t *testing.T) {
	// nil store + nil captcha: the mandatory captcha fails unavailable before
	// the store is touched.
	svc := New(nil, Deps{})
	if err := svc.FindPassword(ctx(), "alice01", "q", "a", "newpass1", "newpass1", "cap-id", "1234"); Code(err) != CodeCaptchaServiceUnavailable {
		t.Fatalf("nil deps FindPassword Code = %q, want captcha_service_unavailable", Code(err))
	}

	// nil store: the code path fails on the lookup — never a silent success.
	if err := svc.FindPasswordCode(ctx(), ChannelPhone, "13800000000"); err == nil {
		t.Fatal("nil store FindPasswordCode must fail, not silently succeed")
	}

	// nil sender with a real store: a code that was never sent must not report
	// success — it fails with the channel's not-configured code.
	store := seeded()
	svc2 := New(store, Deps{})
	if err := svc2.FindPasswordCode(ctx(), ChannelPhone, "13800000000"); Code(err) != CodeSmsNotConfigured {
		t.Fatalf("nil sender FindPasswordCode Code = %q, want sms_not_configured", Code(err))
	}

	// nil verifier with a real store: every code is rejected (fail-closed).
	svc3 := New(store, Deps{})
	if err := svc3.FindPasswordReset(ctx(), ChannelPhone, "13800000000", "123456", "newpass1", "newpass1"); Code(err) != CodeSmsVerifyCodeInvalid {
		t.Fatalf("nil verifier FindPasswordReset Code = %q, want sms_verify_code_invalid", Code(err))
	}

	// nil invalidator: the reset must not report success when tokens could not
	// be revoked (fail-closed after the password write).
	svc4 := New(store, Deps{Verifier: &fakeVerifier{}})
	if err := svc4.FindPasswordReset(ctx(), ChannelPhone, "13800000000", "123456", "newpass1", "newpass1"); err == nil {
		t.Fatal("nil invalidator FindPasswordReset must fail, not silently succeed")
	}
}

// --- G06 aggregation (domain acceptance entry) ---

// TestD08 is the domain acceptance entry for the find-password slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the two G06 negative examples so an empty or skipped run cannot
// masquerade as a pass.
func TestD08(t *testing.T) {
	ctx := context.Background()

	t.Run("G06/no_security_answer_submit_yields_mismatch_and_password_unchanged", func(t *testing.T) {
		// 未设密保（出厂空串）账号提交 findPassword：统一返回
		// find_password_answer_mismatch（而非 404），且密码不变。
		store := NewMemoryStore()
		store.Seed(&User{ID: 1, Name: "alice01", Question: "", Answer: "", Password: "old-hash"})
		inv := &fakeInvalidator{}
		svc := newSvc(store, Deps{Captcha: &fakeCaptcha{ok: true}, Invalidator: inv})

		err := svc.FindPassword(ctx, "alice01", "任何问题", "任何答案", "newpass1", "newpass1", "cap-id", "1234")
		wantCode(t, err, CodeFindPasswordAnswerMismatch)
		if pw, _ := store.PasswordOf(1); pw != "old-hash" {
			t.Fatalf("password changed: %q, want old-hash", pw)
		}
		if len(inv.ids) != 0 {
			t.Fatalf("invalidator must not be called: %v", inv.ids)
		}
	})

	t.Run("G06/code_reset_revokes_all_tokens_via_auth", func(t *testing.T) {
		// 验证码重置成功后，旧 token 全失效——通过真实 auth.Service 的
		// InvalidateAllTokens（内存 token store）端到端验证。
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

		store := NewMemoryStore()
		store.Seed(&User{ID: 1, Name: "alice01", Phone: "13800000000", Password: "old-hash"})
		svc := newSvc(store, Deps{Verifier: &fakeVerifier{}, Invalidator: authSvc})

		if err := svc.FindPasswordReset(ctx, ChannelPhone, "13800000000", "123456", "newpass1", "newpass1"); err != nil {
			t.Fatalf("FindPasswordReset: %v", err)
		}
		for _, tok := range []string{"tok-old-1", "tok-old-2"} {
			if u, err := authSvc.ResolveUser(ctx, tok); err != nil || u != nil {
				t.Fatalf("ResolveUser(%s) after reset = (%v, %v), want (nil, nil)", tok, u, err)
			}
		}
	})
}
