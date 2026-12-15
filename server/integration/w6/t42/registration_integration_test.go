// Package t42_test holds the D08 「注册开关、审核状态和字段校验」 cross-package
// integration (联调) tests: they wire the already-implemented registration
// slice (server/service/member/registration) to the real bcrypt hasher
// (server/utils) through the slice's public API only, and assert the three
// v11 behaviours — the registration switch, the review-status decision and the
// field validation — when composed with a per-request config provider and
// multiple enabled verifiers.
//
// What is integration here (vs the slice's own 38 in-package unit tests):
//
//   - the production bcrypt hasher (utils.BcryptHash) is injected and the
//     stored hash is checked to round-trip through utils.BcryptCheck, proving
//     the pure package's `$test$sha256$` default hasher does not leak into a
//     real wiring;
//   - the ConfigProvider is exercised as a fresh read per call (a mutable
//     config flipped between requests changes the switch verdict), mirroring
//     ConfigService::get('user') being re-read each request;
//   - every rejected request is asserted to perform no store write (empty
//     snapshot), the cross-package Store contract the unit tests do not check
//     on the failure paths;
//   - one combined config (captcha + phone SMS + word filter + pending review)
//     is driven end to end, a composition no unit test exercises.
//
// All data is synthetic; no database, network or external service is touched.
// The graphic-captcha / SMS / mail verifiers are test-double fixtures standing
// in for the still-unwired Valkey / msg-table services (see the slice's 待联调
// list); they are fixtures, not re-modeled production logic.
package t42_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/registration"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
)

// bcryptHasher is the production password hasher adapter (v11
// password_hash($password, PASSWORD_DEFAULT), i.e. bcrypt). It delegates to the
// real utils.BcryptHash so the slice's stored hash can be checked with
// utils.BcryptCheck.
type bcryptHasher struct{}

func (bcryptHasher) Hash(password string) string { return utils.BcryptHash(password) }

// captchaOK is a graphic-captcha verifier fixture (stands in for the unwired
// Valkey captcha service). It accepts any non-empty id/code pair.
type captchaOK struct{}

func (captchaOK) Verify(id, code string) (bool, error) { return id != "" && code != "", nil }

// smsOK is an SMS-verifier fixture (stands in for the unwired msg-table SMS
// service). It accepts any non-empty phone/code pair.
type smsOK struct{}

func (smsOK) VerifyCode(phone, code string) bool { return phone != "" && code != "" }

// mailOK is a mail-verifier fixture (stands in for the unwired msg-table mail
// service). It accepts any non-empty email/code pair.
type mailOK struct{}

func (mailOK) VerifyCode(email, code string) bool { return email != "" && code != "" }

// configBox is a mutable Config whose provider reads the current value on every
// Register call, modelling ConfigService::get('user') being re-read per request.
type configBox struct {
	cfg registration.Config
}

func (b *configBox) provider() registration.ConfigProvider {
	return func() registration.Config { return b.cfg }
}

// openCfg is the permissive factory config: module and registration open,
// immediate activation, no captcha/code, unlimited registrations, empty
// filter/host lists.
func openCfg() registration.Config {
	return registration.Config{Status: true, RegOpen: true, RegStatus: true}
}

func validReq() registration.Request {
	return registration.Request{Name: "alice01", Password: "pass1234", IP: "1.2.3.4"}
}

// TestD08 is the domain-08 integration entry. Subtests run the public Register
// contract end to end with the real bcrypt hasher.
func TestD08(t *testing.T) {
	t.Run("G08", func(t *testing.T) {
		t.Run("registration_switch_read_fresh_and_blocks", testD08G08Switch)
		t.Run("review_status_pending_vs_active", testD08G08ReviewStatus)
		t.Run("field_validation_codes_and_no_write", testD08G08FieldValidation)
		t.Run("bcrypt_hasher_round_trip", testD08G08Bcrypt)
		t.Run("combined_switches_full_flow", testD08G08Combined)
	})
}

// testD08G08Switch verifies both registration gates (user.status and
// user.reg_open) and that the config is read fresh per call: flipping the box
// between requests changes the verdict without rebuilding the Service, and the
// blocked request writes nothing.
func testD08G08Switch(t *testing.T) {
	box := &configBox{cfg: openCfg()}
	store := registration.NewMemoryStore()
	svc := registration.New(store, box.provider(), registration.Deps{Hasher: bcryptHasher{}})

	if _, err := svc.Register(context.Background(), validReq()); err != nil {
		t.Fatalf("open config Register: %v", err)
	}

	// Flip only user.reg_open; the same service must block the next request.
	box.cfg.RegOpen = false
	_, err := svc.Register(context.Background(), validReq())
	if !errors.Is(err, registration.ErrRegistrationDisabled) {
		t.Fatalf("RegOpen=false err = %v, want ErrRegistrationDisabled", err)
	}
	if got := registration.Code(err); got != registration.CodeRegistrationDisabled {
		t.Fatalf("Code = %q, want %q", got, registration.CodeRegistrationDisabled)
	}
	if n := len(store.Snapshot()); n != 1 {
		t.Fatalf("blocked register left %d rows, want 1 (no write)", n)
	}

	// user.status is the second gate: with it false the request is blocked too.
	box.cfg.RegOpen = true
	box.cfg.Status = false
	if _, err := svc.Register(context.Background(), validReq()); !errors.Is(err, registration.ErrRegistrationDisabled) {
		t.Fatalf("Status=false err = %v, want ErrRegistrationDisabled", err)
	}
	if n := len(store.Snapshot()); n != 1 {
		t.Fatalf("Status=false register left %d rows, want 1 (no write)", n)
	}
}

// testD08G08ReviewStatus verifies the review-status branch: user.reg_status
// false stores 待激活 (status 0) and reports pending, true stores 正常 (status 1).
func testD08G08ReviewStatus(t *testing.T) {
	box := &configBox{cfg: openCfg()}
	box.cfg.RegStatus = false
	store := registration.NewMemoryStore()
	svc := registration.New(store, box.provider(), registration.Deps{Hasher: bcryptHasher{}})

	res, err := svc.Register(context.Background(), validReq())
	if err != nil {
		t.Fatalf("pending Register: %v", err)
	}
	if !res.Pending || res.Status != registration.StatusPending {
		t.Fatalf("pending result = %+v, want Pending=true Status=0", res)
	}
	if row := store.Snapshot()[0]; row.Status != registration.StatusPending {
		t.Fatalf("stored status = %d, want 0 (待激活)", row.Status)
	}

	box.cfg.RegStatus = true
	req := validReq()
	req.Name = "bob002"
	res, err = svc.Register(context.Background(), req)
	if err != nil {
		t.Fatalf("active Register: %v", err)
	}
	if res.Pending || res.Status != registration.StatusActive {
		t.Fatalf("active result = %+v, want Pending=false Status=1", res)
	}
	if res.UserID == 0 {
		t.Fatalf("active result user id = 0, want assigned")
	}
}

// testD08G08FieldValidation drives a representative field-validation negative
// set through the public API and, for each, asserts the v11 machine code and
// that no member row was written.
func testD08G08FieldValidation(t *testing.T) {
	mailCfg := openCfg()
	mailCfg.RegEmailSms = true
	mailCfg.EmailBlackHosts = []string{"spam.com"}

	filterCfg := openCfg()
	filterCfg.FilterWords = []string{"admin"}

	cases := []struct {
		name     string
		req      registration.Request
		cfg      registration.Config
		wantCode string
	}{
		{"short name", registration.Request{Name: "ab", Password: "pass1234", IP: "1.2.3.4"}, openCfg(), registration.CodeValidationFailed},
		{"fullwidth A", registration.Request{Name: "Ａdmin01", Password: "pass1234", IP: "1.2.3.4"}, openCfg(), registration.CodeValidationFailed},
		{"filter word", registration.Request{Name: "admin01", Password: "pass1234", IP: "1.2.3.4"}, filterCfg, registration.CodeWordFilterRejected},
		{"weak password", registration.Request{Name: "alice01", Password: "12345678", IP: "1.2.3.4"}, openCfg(), registration.CodePasswordTooWeak},
		{"email host not allowed", registration.Request{Name: "alice01", Password: "pass1234", IP: "1.2.3.4", Email: "a@spam.com", MailCode: "123456"}, mailCfg, registration.CodeEmailHostNotAllowed},
	}
	for _, tc := range cases {
		store := registration.NewMemoryStore()
		svc := registration.New(store, func() registration.Config { return tc.cfg }, registration.Deps{Mail: mailOK{}, Hasher: bcryptHasher{}})
		_, err := svc.Register(context.Background(), tc.req)
		if got := registration.Code(err); got != tc.wantCode {
			t.Fatalf("%s: Code(err) = %q, want %q (err=%v)", tc.name, got, tc.wantCode, err)
		}
		if n := len(store.Snapshot()); n != 0 {
			t.Fatalf("%s: rejected register left %d rows, want 0", tc.name, n)
		}
	}
}

// testD08G08Bcrypt verifies the production password hasher wiring: injecting
// utils.BcryptHash must store a real bcrypt hash (never the pure package's
// `$test$sha256$` marker) that the production checker accepts.
func testD08G08Bcrypt(t *testing.T) {
	store := registration.NewMemoryStore()
	svc := registration.New(store, func() registration.Config { return openCfg() }, registration.Deps{Hasher: bcryptHasher{}})

	const password = "S3cret!pass"
	req := validReq()
	req.Name = "carol03"
	req.Password = password
	if _, err := svc.Register(context.Background(), req); err != nil {
		t.Fatalf("Register: %v", err)
	}
	row := store.Snapshot()[0]

	if strings.HasPrefix(row.Password, "$test$") {
		t.Fatalf("stored password = %q, want a real bcrypt hash (test marker must not leak)", row.Password)
	}
	if !utils.BcryptCheck(password, row.Password) {
		t.Fatalf("BcryptCheck(correct password) = false, want true")
	}
	if utils.BcryptCheck("wrong-password", row.Password) {
		t.Fatalf("BcryptCheck(wrong password) = true, want false")
	}
}

// testD08G08Combined drives one realistic combined config end to end: graphic
// captcha + phone SMS + word filter + pending review, asserting the stored
// member carries the phone, the pending status and a bcrypt-verifiable hash.
func testD08G08Combined(t *testing.T) {
	cfg := registration.Config{
		Status:      true,
		RegOpen:     true,
		RegStatus:   false, // pending review
		RegVerify:   true,
		RegPhoneSms: true,
		RegNum:      5,
		FilterWords: []string{"badword", "spam"},
	}
	store := registration.NewMemoryStore()
	svc := registration.New(store, func() registration.Config { return cfg }, registration.Deps{
		Captcha: captchaOK{},
		Sms:     smsOK{},
		Hasher:  bcryptHasher{},
	})
	req := registration.Request{
		Name:        "dave04",
		Password:    "pass1234",
		IP:          "1.2.3.4",
		CaptchaID:   "captcha-id",
		CaptchaCode: "1234",
		Phone:       "13800000000",
		SmsCode:     "654321",
	}
	res, err := svc.Register(context.Background(), req)
	if err != nil {
		t.Fatalf("combined Register: %v", err)
	}
	row := store.Snapshot()[0]
	if row.Phone != req.Phone {
		t.Fatalf("stored phone = %q, want %q", row.Phone, req.Phone)
	}
	if row.Status != registration.StatusPending || !res.Pending {
		t.Fatalf("combined result = %+v, stored status = %d, want pending/0", res, row.Status)
	}
	if !utils.BcryptCheck(req.Password, row.Password) {
		t.Fatalf("combined stored password is not bcrypt-verifiable")
	}
}
