package registration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// --- fakes ---

type fakeCaptcha struct {
	ok  bool
	err error
}

func (f fakeCaptcha) Verify(_, _ string) (bool, error) { return f.ok, f.err }

type fakeSms struct {
	ok bool
}

func (f fakeSms) VerifyCode(_, _ string) bool { return f.ok }

type fakeMail struct {
	ok bool
}

func (f fakeMail) VerifyCode(_, _ string) bool { return f.ok }

// --- helpers ---

func ctx() context.Context { return context.Background() }

// openCfg is a permissive factory config: module+registration open, immediate
// activation, no captcha/code, unlimited registrations, empty filter/host lists.
func openCfg() Config {
	return Config{Status: true, RegOpen: true, RegStatus: true}
}

func validReq() Request {
	return Request{Name: "alice01", Password: "pass1234", IP: "1.2.3.4"}
}

func newSvc(cfg Config, store Store, deps Deps) *Service {
	return New(store, func() Config { return cfg }, deps)
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if Code(err) != code {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), code, err)
	}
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
		{ErrRegistrationDisabled, CodeRegistrationDisabled},
		{ErrUserNameDuplicate, CodeUserNameDuplicate},
		{ErrWordFilterRejected, CodeWordFilterRejected},
		{ErrPasswordTooWeak, CodePasswordTooWeak},
		{ErrRegisterIpDailyLimitExceeded, CodeRegisterIpDailyLimitExceeded},
		{ErrCaptchaInvalid, CodeCaptchaInvalid},
		{ErrCaptchaServiceUnavailable, CodeCaptchaServiceUnavailable},
		{ErrValidationFailed, CodeValidationFailed},
		{ErrPhoneDuplicate, CodePhoneDuplicate},
		{ErrEmailDuplicate, CodeEmailDuplicate},
		{ErrSmsVerifyCodeInvalid, CodeSmsVerifyCodeInvalid},
		{ErrMailVerifyCodeInvalid, CodeMailVerifyCodeInvalid},
		{ErrEmailHostNotAllowed, CodeEmailHostNotAllowed},
	}
	for _, p := range pairs {
		if Code(p.err) != p.code {
			t.Fatalf("Code(%v) = %q, want %q", p.err, Code(p.err), p.code)
		}
	}
}

// --- registration switch ---

func TestRegisterSwitchStatusOff(t *testing.T) {
	cfg := openCfg()
	cfg.Status = false
	svc := newSvc(cfg, NewMemoryStore(), Deps{})
	_, err := svc.Register(ctx(), validReq())
	wantCode(t, err, CodeRegistrationDisabled)
}

func TestRegisterSwitchRegOpenOff(t *testing.T) {
	cfg := openCfg()
	cfg.RegOpen = false
	svc := newSvc(cfg, NewMemoryStore(), Deps{})
	_, err := svc.Register(ctx(), validReq())
	wantCode(t, err, CodeRegistrationDisabled)
}

func TestRegisterNilConfigDisables(t *testing.T) {
	svc := New(NewMemoryStore(), nil, Deps{})
	_, err := svc.Register(ctx(), validReq())
	wantCode(t, err, CodeRegistrationDisabled)
}

// --- review status ---

func TestRegisterRegStatusFalseStoresPending(t *testing.T) {
	store := NewMemoryStore()
	cfg := openCfg()
	cfg.RegStatus = false
	svc := newSvc(cfg, store, Deps{})

	res, err := svc.Register(ctx(), validReq())
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if !res.Pending || res.Status != StatusPending {
		t.Fatalf("result = %+v, want pending status 0", res)
	}
	rows := store.Snapshot()
	if len(rows) != 1 || rows[0].Status != StatusPending {
		t.Fatalf("stored rows = %+v, want one pending row", rows)
	}
	if rows[0].Name != "alice01" {
		t.Fatalf("stored name = %q, want alice01", rows[0].Name)
	}
}

func TestRegisterRegStatusTrueStoresActive(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(openCfg(), store, Deps{})

	res, err := svc.Register(ctx(), validReq())
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if res.Pending || res.Status != StatusActive {
		t.Fatalf("result = %+v, want active status 1", res)
	}
	if got := store.Snapshot()[0].Status; got != StatusActive {
		t.Fatalf("stored status = %d, want 1", got)
	}
	if res.UserID == 0 {
		t.Fatal("user id must be assigned")
	}
}

// --- name validation ---

func TestRegisterNameValidation(t *testing.T) {
	cases := []struct {
		name string
		ok   bool
	}{
		{name: "ab", ok: false},                    // too short
		{name: strings.Repeat("a", 31), ok: false}, // too long
		{name: "Ａdmin", ok: false},                 // fullwidth A
		{name: "аdmin", ok: false},                 // cyrillic a
		{name: "admin!", ok: false},                // disallowed symbol
		{name: "admin name", ok: false},            // space
		{name: "alice01", ok: true},                // ascii letters+digits
		{name: "张三丰", ok: true},                    // CJK
		{name: "user-01", ok: true},                // hyphen
		{name: "user_01", ok: true},                // underscore
		{name: "中-文_01", ok: true},                 // mixed
		{name: "  alice01  ", ok: false},           // controller regex rejects spaces
		{name: "alice01\t", ok: false},             // controller regex rejects tabs
		{name: "alice01\n", ok: true},              // PCRE $ accepts one final LF; service trims it
		{name: "ab\n", ok: true},                   // raw rune length 3 (LF counted) passes, then trimmed to 2-char "ab" (v11 parity)
	}
	for _, tc := range cases {
		store := NewMemoryStore()
		svc := newSvc(openCfg(), store, Deps{})
		req := validReq()
		req.Name = tc.name
		_, err := svc.Register(ctx(), req)
		if tc.ok && err != nil {
			t.Fatalf("name %q: unexpected error %v", tc.name, err)
		}
		if !tc.ok {
			wantCode(t, err, CodeValidationFailed)
		}
	}
}

func TestRegisterNameTrailingLFTrimmedBeforeStore(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(openCfg(), store, Deps{})
	req := validReq()
	req.Name = "alice01\n"
	if _, err := svc.Register(ctx(), req); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if got := store.Snapshot()[0].Name; got != "alice01" {
		t.Fatalf("stored name = %q, want trimmed alice01", got)
	}
}

func TestRegisterControllerFieldValidation(t *testing.T) {
	longPhone := strings.Repeat("1", 21)
	longCode := strings.Repeat("9", 21)
	longCaptchaID := strings.Repeat("c", 65)
	longCaptchaCode := strings.Repeat("d", 21)
	longEmail := strings.Repeat("a", 110) + "@example.com" // 122 runes
	cases := []struct {
		name string
		req  Request
		cfg  Config
	}{
		{"empty password open", Request{Name: "alice01", Password: "", IP: "1.2.3.4"}, openCfg()},
		{"empty password disabled", Request{Name: "alice01", Password: "", IP: "1.2.3.4"}, Config{}},
		{"long phone even when sms switch off", Request{Name: "alice01", Password: "pass1234", IP: "1.2.3.4", Phone: longPhone}, openCfg()},
		{"long sms code", Request{Name: "alice01", Password: "pass1234", IP: "1.2.3.4", SmsCode: longCode}, openCfg()},
		{"long email even when email switch off", Request{Name: "alice01", Password: "pass1234", IP: "1.2.3.4", Email: longEmail}, openCfg()},
		{"long mail code", Request{Name: "alice01", Password: "pass1234", IP: "1.2.3.4", MailCode: longCode}, openCfg()},
		{"long captcha id even when verify off", Request{Name: "alice01", Password: "pass1234", IP: "1.2.3.4", CaptchaID: longCaptchaID}, openCfg()},
		{"long captcha code", Request{Name: "alice01", Password: "pass1234", IP: "1.2.3.4", CaptchaCode: longCaptchaCode}, openCfg()},
		{"invalid name beats disabled", Request{Name: " bad name ", Password: "", IP: "1.2.3.4"}, Config{}},
	}
	for _, tc := range cases {
		svc := newSvc(tc.cfg, NewMemoryStore(), Deps{})
		if _, err := svc.Register(ctx(), tc.req); Code(err) != CodeValidationFailed {
			t.Fatalf("%s: Code(err) = %q, want %q (err=%v)", tc.name, Code(err), CodeValidationFailed, err)
		}
	}
}

// --- password policy ---

func TestRegisterPasswordPolicy(t *testing.T) {
	cases := []struct {
		password string
		ok       bool
	}{
		{password: "a1", ok: false},                          // too short (2)
		{password: strings.Repeat("a", 6) + "1", ok: false},  // too short (7)
		{password: "abcdefgh", ok: false},                    // no digit
		{password: "12345678", ok: false},                    // no letter
		{password: "pass1234", ok: true},                     // letter+digit, 8
		{password: strings.Repeat("a", 71) + "1", ok: true},  // 72 bytes
		{password: strings.Repeat("a", 72) + "1", ok: false}, // 73 bytes
	}
	for _, tc := range cases {
		svc := newSvc(openCfg(), NewMemoryStore(), Deps{})
		req := validReq()
		req.Password = tc.password
		_, err := svc.Register(ctx(), req)
		if tc.ok && err != nil {
			t.Fatalf("password %q: unexpected error %v", tc.password, err)
		}
		if !tc.ok {
			wantCode(t, err, CodePasswordTooWeak)
		}
	}
}

// --- word filter ---

func TestRegisterWordFilterRejected(t *testing.T) {
	cfg := openCfg()
	cfg.FilterWords = []string{"admin", "sex"}
	svc := newSvc(cfg, NewMemoryStore(), Deps{})

	_, err := svc.Register(ctx(), validReq()) // alice01 contains none
	if err != nil {
		t.Fatalf("clean name: %v", err)
	}

	req := validReq()
	req.Name = "admin01"
	_, err = svc.Register(ctx(), req)
	wantCode(t, err, CodeWordFilterRejected)
}

func TestRegisterWordFilterCaseInsensitive(t *testing.T) {
	cfg := openCfg()
	cfg.FilterWords = []string{"Admin"}
	svc := newSvc(cfg, NewMemoryStore(), Deps{})
	req := validReq()
	req.Name = "aDmIn01"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeWordFilterRejected)
}

func TestRegisterWordFilterEmptyWordSkipped(t *testing.T) {
	cfg := openCfg()
	cfg.FilterWords = []string{"  ", ""}
	svc := newSvc(cfg, NewMemoryStore(), Deps{})
	if _, err := svc.Register(ctx(), validReq()); err != nil {
		t.Fatalf("empty filter words must not reject: %v", err)
	}
}

// --- captcha ---

func TestRegisterCaptchaMissingWhenVerifyOn(t *testing.T) {
	cfg := openCfg()
	cfg.RegVerify = true
	svc := newSvc(cfg, NewMemoryStore(), Deps{Captcha: fakeCaptcha{ok: true}})
	_, err := svc.Register(ctx(), validReq())
	wantCode(t, err, CodeCaptchaInvalid)
}

func TestRegisterCaptchaWrong(t *testing.T) {
	cfg := openCfg()
	cfg.RegVerify = true
	svc := newSvc(cfg, NewMemoryStore(), Deps{Captcha: fakeCaptcha{ok: false}})
	req := validReq()
	req.CaptchaID, req.CaptchaCode = "c", "1"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeCaptchaInvalid)
}

func TestRegisterCaptchaUnavailable(t *testing.T) {
	cfg := openCfg()
	cfg.RegVerify = true
	svc := newSvc(cfg, NewMemoryStore(), Deps{Captcha: fakeCaptcha{err: errors.New("down")}})
	req := validReq()
	req.CaptchaID, req.CaptchaCode = "c", "1"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeCaptchaServiceUnavailable)
}

func TestRegisterCaptchaPass(t *testing.T) {
	cfg := openCfg()
	cfg.RegVerify = true
	svc := newSvc(cfg, NewMemoryStore(), Deps{Captcha: fakeCaptcha{ok: true}})
	req := validReq()
	req.CaptchaID, req.CaptchaCode = "c", "1"
	if _, err := svc.Register(ctx(), req); err != nil {
		t.Fatalf("Register: %v", err)
	}
}

// --- reg_num daily cap ---

func TestRegisterIpDailyLimit(t *testing.T) {
	store := NewMemoryStore()
	cfg := openCfg()
	cfg.RegNum = 1
	svc := newSvc(cfg, store, Deps{})
	// Fix the clock so the seeded "today" row matches the window.
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	svc.now = func() time.Time { return now }

	// Seed one member registered today from the same IP.
	store.Seed(User{ID: 1, Name: "other01", Status: StatusActive, RegIP: "1.2.3.4", CreatedAt: now.Format("2006-01-02 15:04:05")})

	_, err := svc.Register(ctx(), validReq())
	wantCode(t, err, CodeRegisterIpDailyLimitExceeded)
}

func TestRegisterIpDailyLimitDifferentIpOrDay(t *testing.T) {
	store := NewMemoryStore()
	cfg := openCfg()
	cfg.RegNum = 1
	svc := newSvc(cfg, store, Deps{})
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	svc.now = func() time.Time { return now }

	// Different IP: not counted.
	store.Seed(User{ID: 1, Name: "other01", Status: StatusActive, RegIP: "9.9.9.9", CreatedAt: now.Format("2006-01-02 15:04:05")})
	if _, err := svc.Register(ctx(), validReq()); err != nil {
		t.Fatalf("different IP: %v", err)
	}

	// Same IP but previous day: not counted.
	store2 := NewMemoryStore()
	svc2 := newSvc(cfg, store2, Deps{})
	svc2.now = func() time.Time { return now }
	prev := now.AddDate(0, 0, -1)
	store2.Seed(User{ID: 1, Name: "other01", Status: StatusActive, RegIP: "1.2.3.4", CreatedAt: prev.Format("2006-01-02 15:04:05")})
	if _, err := svc2.Register(ctx(), validReq()); err != nil {
		t.Fatalf("previous day: %v", err)
	}
}

func TestRegisterIpDailyLimitZeroUnlimited(t *testing.T) {
	cfg := openCfg() // RegNum=0
	svc := newSvc(cfg, NewMemoryStore(), Deps{})
	if _, err := svc.Register(ctx(), validReq()); err != nil {
		t.Fatalf("reg_num=0 must be unlimited: %v", err)
	}
}

// --- phone / email code ---

func TestRegisterPhoneSmsEmpty(t *testing.T) {
	cfg := openCfg()
	cfg.RegPhoneSms = true
	svc := newSvc(cfg, NewMemoryStore(), Deps{Sms: fakeSms{ok: true}})
	_, err := svc.Register(ctx(), validReq())
	wantCode(t, err, CodeValidationFailed)
}

func TestRegisterPhoneSmsDuplicate(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(User{ID: 1, Name: "other01", Status: StatusActive, Phone: "13800000000"})
	cfg := openCfg()
	cfg.RegPhoneSms = true
	svc := newSvc(cfg, store, Deps{Sms: fakeSms{ok: true}})
	req := validReq()
	req.Phone, req.SmsCode = "13800000000", "123456"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodePhoneDuplicate)
}

func TestRegisterPhoneSmsWrongCode(t *testing.T) {
	cfg := openCfg()
	cfg.RegPhoneSms = true
	svc := newSvc(cfg, NewMemoryStore(), Deps{Sms: fakeSms{ok: false}})
	req := validReq()
	req.Phone, req.SmsCode = "13800000000", "123456"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeSmsVerifyCodeInvalid)
}

func TestRegisterPhoneSmsPassStoresPhone(t *testing.T) {
	store := NewMemoryStore()
	cfg := openCfg()
	cfg.RegPhoneSms = true
	svc := newSvc(cfg, store, Deps{Sms: fakeSms{ok: true}})
	req := validReq()
	req.Phone, req.SmsCode = "13800000000", "123456"
	if _, err := svc.Register(ctx(), req); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if got := store.Snapshot()[0].Phone; got != "13800000000" {
		t.Fatalf("stored phone = %q", got)
	}
}

func TestRegisterPhoneWinsOverEmail(t *testing.T) {
	store := NewMemoryStore()
	cfg := openCfg()
	cfg.RegPhoneSms = true
	cfg.RegEmailSms = true
	svc := newSvc(cfg, store, Deps{Sms: fakeSms{ok: true}, Mail: fakeMail{ok: true}})
	req := validReq()
	req.Phone, req.SmsCode = "13800000000", "123456"
	// email left empty: must NOT be required because phone branch wins.
	if _, err := svc.Register(ctx(), req); err != nil {
		t.Fatalf("phone must win over email: %v", err)
	}
	if got := store.Snapshot()[0].Phone; got != "13800000000" {
		t.Fatalf("stored phone = %q", got)
	}
}

func TestRegisterEmailSmsHostNotAllowed(t *testing.T) {
	cfg := openCfg()
	cfg.RegEmailSms = true
	cfg.EmailWhiteHosts = []string{"qq.com"}
	svc := newSvc(cfg, NewMemoryStore(), Deps{Mail: fakeMail{ok: true}})
	req := validReq()
	req.Email, req.MailCode = "a@163.com", "123456"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeEmailHostNotAllowed)
}

func TestRegisterEmailSmsHostWhitelistExact(t *testing.T) {
	cfg := openCfg()
	cfg.RegEmailSms = true
	cfg.EmailWhiteHosts = []string{"qq.com"}
	svc := newSvc(cfg, NewMemoryStore(), Deps{Mail: fakeMail{ok: true}})
	req := validReq()
	req.Email, req.MailCode = "a@mail.qq.com", "123456"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeEmailHostNotAllowed) // not a suffix match
}

func TestRegisterEmailSmsHostBlacklist(t *testing.T) {
	cfg := openCfg()
	cfg.RegEmailSms = true
	cfg.EmailBlackHosts = []string{"spam.com"}
	svc := newSvc(cfg, NewMemoryStore(), Deps{Mail: fakeMail{ok: true}})
	req := validReq()
	req.Email, req.MailCode = "a@spam.com", "123456"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeEmailHostNotAllowed)
}

func TestRegisterEmailSmsDuplicate(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(User{ID: 1, Name: "other01", Status: StatusActive, Email: "a@qq.com"})
	cfg := openCfg()
	cfg.RegEmailSms = true
	svc := newSvc(cfg, store, Deps{Mail: fakeMail{ok: true}})
	req := validReq()
	req.Email, req.MailCode = "a@qq.com", "123456"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeEmailDuplicate)
}

func TestRegisterEmailSmsWrongCode(t *testing.T) {
	cfg := openCfg()
	cfg.RegEmailSms = true
	svc := newSvc(cfg, NewMemoryStore(), Deps{Mail: fakeMail{ok: false}})
	req := validReq()
	req.Email, req.MailCode = "a@qq.com", "123456"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeMailVerifyCodeInvalid)
}

func TestRegisterEmailSmsPassStoresEmail(t *testing.T) {
	store := NewMemoryStore()
	cfg := openCfg()
	cfg.RegEmailSms = true
	svc := newSvc(cfg, store, Deps{Mail: fakeMail{ok: true}})
	req := validReq()
	req.Email, req.MailCode = "a@qq.com", "123456"
	if _, err := svc.Register(ctx(), req); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if got := store.Snapshot()[0].Email; got != "a@qq.com" {
		t.Fatalf("stored email = %q", got)
	}
}

// --- duplicate name ---

func TestRegisterDuplicateName(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(User{ID: 1, Name: "alice01", Status: StatusActive})
	svc := newSvc(openCfg(), store, Deps{})
	_, err := svc.Register(ctx(), validReq()) // name alice01 already taken
	wantCode(t, err, CodeUserNameDuplicate)
}

// --- order: switch beats weaker validations but name beats switch ---

func TestRegisterNameValidatedBeforeSwitch(t *testing.T) {
	// v11: the controller's name rule runs before the service's config gate, so
	// an invalid name with registration disabled still yields validation_failed.
	cfg := openCfg()
	cfg.Status = false
	svc := newSvc(cfg, NewMemoryStore(), Deps{})
	req := validReq()
	req.Name = "ab"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodeValidationFailed)
}

// --- pure helpers ---

func TestNormalizeName(t *testing.T) {
	cases := []struct {
		in   string
		want string
		err  bool
	}{
		{in: "alice01", want: "alice01"},
		{in: "  alice01  ", err: true},
		{in: "alice01\n", want: "alice01"},
		{in: "ab\n", want: "ab"},
		{in: "ab", err: true},
		{in: strings.Repeat("名", 31), err: true},
		{in: "含\ttab", err: true},
	}
	for _, tc := range cases {
		got, err := normalizeName(tc.in)
		if tc.err {
			if !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("normalizeName(%q) err = %v, want ErrValidationFailed", tc.in, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("normalizeName(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestPasswordPolicyValid(t *testing.T) {
	if passwordPolicyValid("pass1234") {
		return
	}
	t.Fatal("pass1234 must be valid")
}

func TestIsUsernameFiltered(t *testing.T) {
	if !isUsernameFiltered("Admin01", []string{"admin"}) {
		t.Fatal("case-insensitive substring must match")
	}
	if isUsernameFiltered("alice01", []string{"admin", "  "}) {
		t.Fatal("no match expected")
	}
}

func TestEmailHostAllowed(t *testing.T) {
	if !emailHostAllowed("a@qq.com", nil, nil) {
		t.Fatal("empty lists must allow")
	}
	if !emailHostAllowed("a@qq.com", []string{"qq.com"}, nil) {
		t.Fatal("exact whitelist match must allow")
	}
	if emailHostAllowed("a@mail.qq.com", []string{"qq.com"}, nil) {
		t.Fatal("suffix must not match whitelist")
	}
	if emailHostAllowed("a@QQ.com", []string{"qq.com"}, nil) {
		t.Fatal("host match is case-sensitive")
	}
	if emailHostAllowed("a@spam.com", nil, []string{"spam.com"}) {
		t.Fatal("blacklist must reject")
	}
	if emailHostAllowed("no-at-sign", []string{"qq.com"}, nil) {
		t.Fatal("missing @ gives empty host, must fail whitelist")
	}
}
