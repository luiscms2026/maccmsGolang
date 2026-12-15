package binding

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestValidateChannel(t *testing.T) {
	cases := []struct {
		in   string
		want error
	}{
		{ChannelPhone, nil},
		{ChannelEmail, nil},
		{"", ErrValidationFailed},
		{"PHONE", ErrValidationFailed},
		{"wechat", ErrValidationFailed},
		{"phone ", ErrValidationFailed},
	}
	for _, c := range cases {
		if got := ValidateChannel(c.in); !errors.Is(got, c.want) {
			t.Errorf("ValidateChannel(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestValidatePhone(t *testing.T) {
	valid := []string{"12345", "00000", "12345678901234567890"}
	for _, p := range valid {
		if err := ValidatePhone(p); err != nil {
			t.Errorf("ValidatePhone(%q) = %v, want nil", p, err)
		}
	}
	invalid := []string{
		"", "1234", "123456789012345678901", // length bounds
		"12a45", "+12345", "12345 ", "１２３４５", // non-ASCII digits or spacing
		"1234-5",
	}
	for _, p := range invalid {
		if err := ValidatePhone(p); err != ErrValidationFailed {
			t.Errorf("ValidatePhone(%q) = %v, want ErrValidationFailed", p, err)
		}
	}
}

func TestValidateEmail(t *testing.T) {
	valid := []string{
		"a@b.co",
		"user.name+tag@example.com",
		"first.last@sub.domain.example.com",
		"a@a.c",
		"a@a.c0-m",
		"a@[127.0.0.1]",
		"a@[IPv6:2001:db8::1]",
		strings.Repeat("a", 64) + "@example.com",
	}
	for _, e := range valid {
		if err := ValidateEmail(e); err != nil {
			t.Errorf("ValidateEmail(%q) = %v, want nil", e, err)
		}
	}

	tooLong := strings.Repeat("a", 110) + "@example.com" // 110 + 12 = 122 runes
	invalid := []string{
		"", tooLong, "no-at", "a@", "@b.co", "a b@c.co", "a@@b.co", "a@b",
		// PHP FILTER_VALIDATE_EMAIL rejects numeric TLDs, >64-byte local parts,
		// bad domain literals and local parts with leading/trailing/double dots.
		"a@1.2", "a@a.123", "a@a.0-9", "a@a.1c", "a@a.-c", "a@a.c-",
		strings.Repeat("a", 65) + "@example.com",
		"a@[256.1.1.1]", "a@[01.2.3.4]", "a@[1.2.3]", "a@[IPv6:gggg::1]",
		"a@[IPv6:127.0.0.1]", ".a@b.co", "a.@b.co", "a..b@b.co",
	}
	for _, e := range invalid {
		if err := ValidateEmail(e); err != ErrValidationFailed {
			t.Errorf("ValidateEmail(%q) = %v, want ErrValidationFailed", e, err)
		}
	}

	// At the exact 120-rune cap (64-byte local part + 55-byte domain) it is
	// accepted; the local part itself must still respect PHP's 64-byte cap.
	atCap := strings.Repeat("a", 64) + "@" + strings.Repeat("b", 51) + ".com" // 64 + 1 + 55 = 120 runes
	if len(atCap) != 120 {
		t.Fatalf("atCap len = %d, want 120", len(atCap))
	}
	if err := ValidateEmail(atCap); err != nil {
		t.Errorf("ValidateEmail(120 runes) = %v, want nil", err)
	}
}

func TestEmailHostAllowed(t *testing.T) {
	cases := []struct {
		name   string
		email  string
		white  []string
		black  []string
		expect bool
	}{
		{"both empty allow", "a@qq.com", nil, nil, true},
		{"white exact match", "a@qq.com", []string{"qq.com"}, nil, true},
		{"white no suffix match", "a@mail.qq.com", []string{"qq.com"}, nil, false},
		{"white miss", "a@gmail.com", []string{"qq.com"}, nil, false},
		{"black hit", "a@qq.com", nil, []string{"qq.com"}, false},
		{"white pass but black hit", "a@qq.com", []string{"qq.com"}, []string{"qq.com"}, false},
		{"case sensitive", "a@QQ.com", []string{"qq.com"}, nil, false},
		{"no at gives empty host", "no-at", []string{"qq.com"}, nil, false},
		{"no at empty host allow", "no-at", nil, nil, true},
	}
	for _, c := range cases {
		if got := EmailHostAllowed(c.email, c.white, c.black); got != c.expect {
			t.Errorf("%s: EmailHostAllowed(%q) = %v, want %v", c.name, c.email, got, c.expect)
		}
	}
}

// --- test doubles ---

type fakePwd struct {
	verify func(password, hash string) bool
	called bool
}

func (f *fakePwd) Verify(p, h string) bool { f.called = true; return f.verify(p, h) }

func pwIs(pw string) *fakePwd {
	return &fakePwd{verify: func(p, _ string) bool { return p == pw }}
}

type fakeLimiter struct {
	err    error
	called bool
}

func (f *fakeLimiter) Assert(_, _ string, _, _ int) error { f.called = true; return f.err }

type fakeCodes struct {
	err   error
	calls []string
}

func (f *fakeCodes) VerifyCode(ch, target, code string) error {
	f.calls = append(f.calls, ch+"|"+target+"|"+code)
	return f.err
}

type fakeSender struct {
	calls []string
}

func (f *fakeSender) EnqueueCode(ch, target string) error {
	f.calls = append(f.calls, ch+"|"+target)
	return nil
}

const correctPassword = "secret-pw"

func TestTransferContactMovesFromHolder(t *testing.T) {
	st := NewMemoryStore(
		MemoryUser{ID: 1, Phone: ""},
		MemoryUser{ID: 2, Phone: "13800138000"},
	)
	svc := New(st, nil, nil, nil, nil, nil)

	if err := svc.TransferContact(context.Background(), 1, ChannelPhone, "13800138000"); err != nil {
		t.Fatalf("TransferContact = %v, want nil", err)
	}
	snap := st.Snapshot()
	if snap[1].Phone != "13800138000" {
		t.Errorf("user 1 phone = %q, want %q", snap[1].Phone, "13800138000")
	}
	if snap[2].Phone != "" {
		t.Errorf("user 2 phone = %q, want cleared", snap[2].Phone)
	}
}

func TestTransferContactSelfHolderNoop(t *testing.T) {
	st := NewMemoryStore(MemoryUser{ID: 1, Phone: "13800138000"})
	svc := New(st, nil, nil, nil, nil, nil)

	if err := svc.TransferContact(context.Background(), 1, ChannelPhone, "13800138000"); err != nil {
		t.Fatalf("TransferContact = %v, want nil", err)
	}
	if got := st.Snapshot()[1].Phone; got != "13800138000" {
		t.Errorf("user 1 phone = %q, want unchanged %q", got, "13800138000")
	}
}

func TestTransferContactNoHolder(t *testing.T) {
	st := NewMemoryStore(MemoryUser{ID: 1})
	svc := New(st, nil, nil, nil, nil, nil)

	if err := svc.TransferContact(context.Background(), 1, ChannelEmail, "a@b.co"); err != nil {
		t.Fatalf("TransferContact = %v, want nil", err)
	}
	if got := st.Snapshot()[1].Email; got != "a@b.co" {
		t.Errorf("user 1 email = %q, want %q", got, "a@b.co")
	}
}

func TestTransferContactRollbackOnSetFailure(t *testing.T) {
	st := NewMemoryStore(
		MemoryUser{ID: 1, Email: "old@example.com"},
		MemoryUser{ID: 2, Email: "target@example.com"},
	)
	svc := New(st, nil, nil, nil, nil, nil)

	st.FailSet(errors.New("injected set failure"))
	err := svc.TransferContact(context.Background(), 1, ChannelEmail, "target@example.com")
	if err == nil {
		t.Fatalf("TransferContact with failing SetContact = nil, want error")
	}
	snap := st.Snapshot()
	// Rollback: the holder (2) must keep the value, and user 1 must be unchanged.
	if snap[2].Email != "target@example.com" {
		t.Errorf("user 2 email = %q, want %q (rollback)", snap[2].Email, "target@example.com")
	}
	if snap[1].Email != "old@example.com" {
		t.Errorf("user 1 email = %q, want %q (rollback)", snap[1].Email, "old@example.com")
	}
}

func TestTransferContactInvalidColumn(t *testing.T) {
	st := NewMemoryStore(MemoryUser{ID: 1})
	svc := New(st, nil, nil, nil, nil, nil)

	if err := svc.TransferContact(context.Background(), 1, "wechat", "x"); err != ErrValidationFailed {
		t.Fatalf("TransferContact(invalid column) = %v, want ErrValidationFailed", err)
	}
	if got := st.Snapshot()[1].Phone; got != "" {
		t.Errorf("phone = %q, want unchanged", got)
	}
}

func TestBindPasswordFirst(t *testing.T) {
	st := NewMemoryStore(
		MemoryUser{ID: 1},
		MemoryUser{ID: 2, Phone: "13800138000"},
	)
	pwd := pwIs(correctPassword)
	codes := &fakeCodes{}
	svc := New(st, pwd, nil, codes, nil, nil)

	err := svc.Bind(context.Background(), User{ID: 1, Password: "hash"}, ChannelPhone, "13800138000", "123456", "wrong")
	if err != ErrOldPasswordIncorrect {
		t.Fatalf("Bind(wrong password) = %v, want ErrOldPasswordIncorrect", err)
	}
	if len(codes.calls) != 0 {
		t.Errorf("code verifier called %d times, want 0 (password must gate the code)", len(codes.calls))
	}
	if snap := st.Snapshot(); snap[2].Phone != "13800138000" {
		t.Errorf("user 2 phone = %q, want unchanged", snap[2].Phone)
	}
}

func TestBindCodeInvalidNoTransfer(t *testing.T) {
	st := NewMemoryStore(
		MemoryUser{ID: 1},
		MemoryUser{ID: 2, Phone: "13800138000"},
	)
	codes := &fakeCodes{err: errors.New("bad code")}
	svc := New(st, pwIs(correctPassword), nil, codes, nil, nil)

	err := svc.Bind(context.Background(), User{ID: 1, Password: "hash"}, ChannelPhone, "13800138000", "123456", correctPassword)
	if err != ErrSmsVerifyCodeInvalid {
		t.Fatalf("Bind(bad code) = %v, want ErrSmsVerifyCodeInvalid", err)
	}
	if snap := st.Snapshot(); snap[2].Phone != "13800138000" {
		t.Errorf("user 2 phone = %q, want unchanged (no transfer)", snap[2].Phone)
	}
}

func TestBindEmailInvalidCodeMapsToMailCode(t *testing.T) {
	codes := &fakeCodes{err: errors.New("bad code")}
	svc := New(NewMemoryStore(MemoryUser{ID: 1}), pwIs(correctPassword), nil, codes, nil, nil)

	err := svc.Bind(context.Background(), User{ID: 1, Password: "hash"}, ChannelEmail, "a@qq.com", "123456", correctPassword)
	if err != ErrMailVerifyCodeInvalid {
		t.Fatalf("Bind(email bad code) = %v, want ErrMailVerifyCodeInvalid", err)
	}
}

func TestBindPhoneFullTransfer(t *testing.T) {
	st := NewMemoryStore(
		MemoryUser{ID: 1},
		MemoryUser{ID: 2, Phone: "13800138000"},
	)
	codes := &fakeCodes{}
	svc := New(st, pwIs(correctPassword), nil, codes, nil, nil)

	if err := svc.Bind(context.Background(), User{ID: 1, Password: "hash"}, ChannelPhone, "13800138000", "123456", correctPassword); err != nil {
		t.Fatalf("Bind = %v, want nil", err)
	}
	snap := st.Snapshot()
	if snap[1].Phone != "13800138000" || snap[2].Phone != "" {
		t.Errorf("transfer wrong: user1=%q user2=%q", snap[1].Phone, snap[2].Phone)
	}
}

func TestBindEmailHostNotAllowed(t *testing.T) {
	st := NewMemoryStore(
		MemoryUser{ID: 1},
		MemoryUser{ID: 2, Email: "a@qq.com"},
	)
	codes := &fakeCodes{}
	hosts := func() ([]string, []string) { return []string{"allowed.com"}, nil }
	svc := New(st, pwIs(correctPassword), nil, codes, nil, hosts)

	err := svc.Bind(context.Background(), User{ID: 1, Password: "hash"}, ChannelEmail, "a@qq.com", "123456", correctPassword)
	if err != ErrEmailHostNotAllowed {
		t.Fatalf("Bind(blocked host) = %v, want ErrEmailHostNotAllowed", err)
	}
	if len(codes.calls) != 0 {
		t.Errorf("code verifier called %d times, want 0 (host gate precedes code)", len(codes.calls))
	}
	if snap := st.Snapshot(); snap[2].Email != "a@qq.com" {
		t.Errorf("user 2 email = %q, want unchanged", snap[2].Email)
	}
}

func TestBindRateLimitedBeforePassword(t *testing.T) {
	pwd := pwIs(correctPassword)
	limiter := &fakeLimiter{err: errors.New("window full")}
	svc := New(NewMemoryStore(MemoryUser{ID: 1}), pwd, limiter, &fakeCodes{}, nil, nil)

	err := svc.Bind(context.Background(), User{ID: 1, Password: "hash"}, ChannelPhone, "13800138000", "123456", correctPassword)
	if err != ErrTooManyRequests {
		t.Fatalf("Bind(rate limited) = %v, want ErrTooManyRequests", err)
	}
	if pwd.called {
		t.Errorf("password verifier called, want not called (limiter gates it)")
	}
}

func TestUnbindChannelFirst(t *testing.T) {
	pwd := pwIs(correctPassword)
	svc := New(NewMemoryStore(MemoryUser{ID: 1, Phone: "13800138000"}), pwd, nil, nil, nil, nil)

	err := svc.Unbind(context.Background(), User{ID: 1, Password: "hash"}, "wechat", correctPassword)
	if err != ErrValidationFailed {
		t.Fatalf("Unbind(invalid channel) = %v, want ErrValidationFailed", err)
	}
	if pwd.called {
		t.Errorf("password verifier called, want not called (channel check first)")
	}
}

func TestUnbindWrongPassword(t *testing.T) {
	st := NewMemoryStore(MemoryUser{ID: 1, Phone: "13800138000"})
	svc := New(st, pwIs(correctPassword), nil, nil, nil, nil)

	if err := svc.Unbind(context.Background(), User{ID: 1, Password: "hash"}, ChannelPhone, "wrong"); err != ErrOldPasswordIncorrect {
		t.Fatalf("Unbind(wrong password) = %v, want ErrOldPasswordIncorrect", err)
	}
	if got := st.Snapshot()[1].Phone; got != "13800138000" {
		t.Errorf("phone = %q, want unchanged", got)
	}
}

func TestUnbindSuccessAndIdempotent(t *testing.T) {
	st := NewMemoryStore(
		MemoryUser{ID: 1, Phone: "13800138000"},
		MemoryUser{ID: 2}, // already unbound phone
	)
	svc := New(st, pwIs(correctPassword), nil, nil, nil, nil)

	if err := svc.Unbind(context.Background(), User{ID: 1, Password: "hash"}, ChannelPhone, correctPassword); err != nil {
		t.Fatalf("Unbind = %v, want nil", err)
	}
	if got := st.Snapshot()[1].Phone; got != "" {
		t.Errorf("phone = %q, want cleared", got)
	}

	// Idempotent: already-empty column still succeeds.
	if err := svc.Unbind(context.Background(), User{ID: 2, Password: "hash"}, ChannelPhone, correctPassword); err != nil {
		t.Fatalf("Unbind(already empty) = %v, want nil", err)
	}
}

func TestSendCodeNoOccupancyCheck(t *testing.T) {
	// A send-code for an already-bound target must still enqueue: v11 does no
	// occupancy check and requires no password.
	sender := &fakeSender{}
	svc := New(NewMemoryStore(MemoryUser{ID: 1, Phone: "13800138000"}), nil, nil, nil, sender, nil)

	if err := svc.SendCode(ChannelPhone, "13800138000"); err != nil {
		t.Fatalf("SendCode = %v, want nil", err)
	}
	if len(sender.calls) != 1 || sender.calls[0] != "phone|13800138000" {
		t.Errorf("sender calls = %v, want [phone|13800138000]", sender.calls)
	}
}

func TestSendCodeEmailHostGated(t *testing.T) {
	sender := &fakeSender{}
	hosts := func() ([]string, []string) { return []string{"allowed.com"}, nil }
	svc := New(NewMemoryStore(MemoryUser{ID: 1}), nil, nil, nil, sender, hosts)

	if err := svc.SendCode(ChannelEmail, "a@qq.com"); err != ErrEmailHostNotAllowed {
		t.Fatalf("SendCode(blocked host) = %v, want ErrEmailHostNotAllowed", err)
	}
	if len(sender.calls) != 0 {
		t.Errorf("sender called %d times, want 0", len(sender.calls))
	}
}

func TestCodeMapping(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrOldPasswordIncorrect, CodeOldPasswordIncorrect},
		{ErrTooManyRequests, CodeTooManyRequests},
		{ErrValidationFailed, CodeValidationFailed},
		{ErrEmailHostNotAllowed, CodeEmailHostNotAllowed},
		{ErrSmsVerifyCodeInvalid, CodeSmsVerifyCodeInvalid},
		{ErrMailVerifyCodeInvalid, CodeMailVerifyCodeInvalid},
		{errors.New("other"), ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
