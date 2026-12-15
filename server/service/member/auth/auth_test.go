package auth

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// --- fakes ---

type fakeCaptcha struct {
	ok  bool
	err error
}

func (f fakeCaptcha) Verify(_, _ string) (bool, error) { return f.ok, f.err }

type fakeHasher struct {
	calls []string
}

func (f *fakeHasher) Hash(password string) string {
	f.calls = append(f.calls, password)
	return "$fake$bcrypt$" + password
}

// --- helpers ---

func ctx() context.Context { return context.Background() }

func newSvc(store Store, tokens TokenStore, cfg ConfigProvider, deps Deps) *Service {
	return New(store, tokens, cfg, deps)
}

func seedActive(store *MemoryStore, name, passwordHash string) *User {
	u := &User{ID: 1, Name: name, Password: passwordHash, Status: StatusActive}
	store.Seed(u)
	return u
}

var tokenRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func assertInvalidCredentials(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("err = %v, want ErrInvalidCredentials", err)
	}
	if Code(err) != CodeInvalidCredentials {
		t.Fatalf("Code(err) = %q, want %q", Code(err), CodeInvalidCredentials)
	}
}

func bcryptHash(t *testing.T, password string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt generate: %v", err)
	}
	return string(h)
}

// --- code mapping ---

func TestCodeCoversAllSentinels(t *testing.T) {
	pairs := []struct {
		err  error
		code string
	}{
		{ErrInvalidCredentials, CodeInvalidCredentials},
		{ErrCaptchaInvalid, CodeCaptchaInvalid},
		{ErrCaptchaServiceUnavailable, CodeCaptchaServiceUnavailable},
	}
	for _, p := range pairs {
		if Code(p.err) != p.code {
			t.Fatalf("Code(%v) = %q, want %q", p.err, Code(p.err), p.code)
		}
	}
	if Code(errors.New("boom")) != "" || Code(nil) != "" {
		t.Fatal("unknown/nil error must map to empty code")
	}
}

// --- login: valid credentials issue a 64-hex token and write the store ---

func TestLoginValidIssues64HexToken(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	seedActive(store, "alice01", bcryptHash(t, "pass1234"))
	svc := newSvc(store, tokens, nil, Deps{})

	out, err := svc.Login(ctx(), "alice01", "pass1234", "1.2.3.4", nil, nil)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !tokenRe.MatchString(out.Token) {
		t.Fatalf("token %q is not a 64-hex string", out.Token)
	}
	if out.ExpiresIn != TokenTTL {
		t.Fatalf("ExpiresIn = %d, want %d", out.ExpiresIn, TokenTTL)
	}
	if out.User == nil || out.User.ID != 1 {
		t.Fatalf("User = %+v, want id 1", out.User)
	}

	// The token must actually be written to the token store.
	live := tokens.LiveTokens()
	if userID, ok := live[out.Token]; !ok || userID != 1 {
		t.Fatalf("token store does not contain %q -> 1 (got %+v)", out.Token, live)
	}
}

// --- login: unified invalid_credentials without leaking state ---

func TestLoginWrongPasswordAndNonexistentAreUnified(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	seedActive(store, "alice01", bcryptHash(t, "correct-horse-1"))
	svc := newSvc(store, tokens, nil, Deps{})

	_, wrongErr := svc.Login(ctx(), "alice01", "wrong-password-1", "1.2.3.4", nil, nil)
	_, absentErr := svc.Login(ctx(), "nobody99", "whatever-1", "1.2.3.4", nil, nil)

	// Both paths must yield the very same sentinel: the account's existence is
	// not distinguishable from the caller's error.
	assertInvalidCredentials(t, wrongErr)
	assertInvalidCredentials(t, absentErr)
	if errors.Is(wrongErr, absentErr) != true || Code(wrongErr) != Code(absentErr) {
		t.Fatalf("wrong-password (%v) and nonexistent (%v) must collapse identically", wrongErr, absentErr)
	}
	if got := len(tokens.LiveTokens()); got != 0 {
		t.Fatalf("failed logins must not write tokens, got %d", got)
	}
}

func TestLoginPendingStatusBlockedAsInvalidCredentials(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	store.Seed(&User{ID: 1, Name: "pending01", Password: bcryptHash(t, "pass1234"), Status: StatusPending})
	svc := newSvc(store, tokens, nil, Deps{})

	_, err := svc.Login(ctx(), "pending01", "pass1234", "1.2.3.4", nil, nil)
	assertInvalidCredentials(t, err)
}

func TestLoginBannedStatusBlockedAsInvalidCredentials(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	store.Seed(&User{ID: 1, Name: "banned01", Password: bcryptHash(t, "pass1234"), Status: StatusBanned})
	svc := newSvc(store, tokens, nil, Deps{})

	_, err := svc.Login(ctx(), "banned01", "pass1234", "1.2.3.4", nil, nil)
	assertInvalidCredentials(t, err)
}

func TestLoginPasswordCheckedBeforeStatusGate(t *testing.T) {
	// A banned account with a wrong password must still fail as
	// invalid_credentials (and not reveal the ban through a distinct error);
	// a banned account with the right password must also fail — status===1 is
	// required regardless of password correctness.
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	store.Seed(&User{ID: 1, Name: "banned01", Password: bcryptHash(t, "pass1234"), Status: StatusBanned})
	svc := newSvc(store, tokens, nil, Deps{})

	_, err1 := svc.Login(ctx(), "banned01", "pass1234", "1.2.3.4", nil, nil)
	assertInvalidCredentials(t, err1)
	_, err2 := svc.Login(ctx(), "banned01", "wrong-pw-1", "1.2.3.4", nil, nil)
	assertInvalidCredentials(t, err2)
}

// --- legacy v10 md5 -> verify then rewrite to bcrypt ---

func TestLoginLegacyV10Md5RewritesToBcrypt(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	legacy := "v10md5$" + md5Hex("legacy-pass-1")
	seedActive(store, "alice01", legacy)
	hasher := &fakeHasher{}
	svc := newSvc(store, tokens, nil, Deps{Hasher: hasher})

	out, err := svc.Login(ctx(), "alice01", "legacy-pass-1", "1.2.3.4", nil, nil)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !tokenRe.MatchString(out.Token) {
		t.Fatalf("token %q is not 64-hex", out.Token)
	}

	// The stored password must have been rewritten to the bcrypt hasher output.
	if len(hasher.calls) != 1 || hasher.calls[0] != "legacy-pass-1" {
		t.Fatalf("hasher calls = %v, want exactly one with the plaintext", hasher.calls)
	}
	rows := store.Snapshot()
	if len(rows) != 1 || rows[0].Password != "$fake$bcrypt$legacy-pass-1" {
		t.Fatalf("stored password not rewritten: %+v", rows)
	}
}

func TestLoginLegacyV10Md5RewritesToBcryptWithDefaultHasher(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	legacy := "v10md5$" + md5Hex("legacy-pass-1")
	seedActive(store, "alice01", legacy)
	svc := newSvc(store, tokens, nil, Deps{}) // default hasher must be real bcrypt

	out, err := svc.Login(ctx(), "alice01", "legacy-pass-1", "1.2.3.4", nil, nil)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !tokenRe.MatchString(out.Token) {
		t.Fatalf("token %q is not 64-hex", out.Token)
	}
	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].Password == legacy || !strings.HasPrefix(rows[0].Password, "$2") {
		t.Fatalf("stored password = %q, want real bcrypt ($2...) rewrite", rows[0].Password)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(rows[0].Password), []byte("legacy-pass-1")); err != nil {
		t.Fatalf("rewritten hash is not valid bcrypt for the plaintext: %v", err)
	}
	// Second login takes the bcrypt path and still succeeds without rewriting again.
	if _, err := svc.Login(ctx(), "alice01", "legacy-pass-1", "1.2.3.4", nil, nil); err != nil {
		t.Fatalf("second Login after rewrite: %v", err)
	}
	if got := store.Snapshot()[0].Password; got != rows[0].Password {
		t.Fatal("bcrypt password was rewritten a second time")
	}
}

func TestLoginLegacyWrongPasswordRejectedWithoutRewrite(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	legacy := "v10md5$" + md5Hex("legacy-pass-1")
	seedActive(store, "alice01", legacy)
	hasher := &fakeHasher{}
	svc := newSvc(store, tokens, nil, Deps{Hasher: hasher})

	_, err := svc.Login(ctx(), "alice01", "wrong-pass-1", "1.2.3.4", nil, nil)
	assertInvalidCredentials(t, err)
	if len(hasher.calls) != 0 {
		t.Fatalf("failed legacy login must not rewrite, calls = %v", hasher.calls)
	}
	if got := store.Snapshot()[0].Password; got != legacy {
		t.Fatalf("password changed on failed login: %q", got)
	}
}

// --- resolve: three-state determination ---

func TestResolveUserValid(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	seedActive(store, "alice01", bcryptHash(t, "pass1234"))
	svc := newSvc(store, tokens, nil, Deps{})

	out, err := svc.Login(ctx(), "alice01", "pass1234", "1.2.3.4", nil, nil)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	u, err := svc.ResolveUser(ctx(), out.Token)
	if err != nil {
		t.Fatalf("ResolveUser: %v", err)
	}
	if u == nil || u.ID != 1 || u.Name != "alice01" {
		t.Fatalf("ResolveUser = %+v, want member 1", u)
	}
}

func TestResolveUserBanInvalidatesToken(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	seedActive(store, "alice01", bcryptHash(t, "pass1234"))
	svc := newSvc(store, tokens, nil, Deps{})

	out, err := svc.Login(ctx(), "alice01", "pass1234", "1.2.3.4", nil, nil)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	// Ban the member after the token was issued.
	store.SetStatus(1, StatusBanned)

	u, err := svc.ResolveUser(ctx(), out.Token)
	if err != nil {
		t.Fatalf("ResolveUser: %v", err)
	}
	if u != nil {
		t.Fatalf("banned member still resolved to %+v", u)
	}
}

func TestResolveUserUnknownToken(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	seedActive(store, "alice01", bcryptHash(t, "pass1234"))
	svc := newSvc(store, tokens, nil, Deps{})

	u, err := svc.ResolveUser(ctx(), "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	if err != nil {
		t.Fatalf("ResolveUser: %v", err)
	}
	if u != nil {
		t.Fatalf("unknown token resolved to %+v", u)
	}
}

func TestResolveUserEmptyToken(t *testing.T) {
	svc := newSvc(NewMemoryStore(), NewMemoryTokenStore(), nil, Deps{})
	u, err := svc.ResolveUser(ctx(), "")
	if err != nil || u != nil {
		t.Fatalf("ResolveUser(empty) = (%+v, %v), want (nil, nil)", u, err)
	}
}

// --- logout: only this token, other devices stay signed in ---

func TestLogoutRemovesOnlyThisToken(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	seedActive(store, "alice01", bcryptHash(t, "pass1234"))
	svc := newSvc(store, tokens, nil, Deps{})

	out1, _ := svc.Login(ctx(), "alice01", "pass1234", "1.2.3.4", nil, nil)
	out2, _ := svc.Login(ctx(), "alice01", "pass1234", "1.2.3.4", nil, nil)

	if err := svc.Logout(ctx(), out1.Token); err != nil {
		t.Fatalf("Logout: %v", err)
	}

	if u, _ := svc.ResolveUser(ctx(), out1.Token); u != nil {
		t.Fatal("logged-out token still resolves")
	}
	if u, _ := svc.ResolveUser(ctx(), out2.Token); u == nil {
		t.Fatal("other device's token must stay valid after one logout")
	}
}

func TestLogoutUnknownTokenIsSilent(t *testing.T) {
	svc := newSvc(NewMemoryStore(), NewMemoryTokenStore(), nil, Deps{})
	if err := svc.Logout(ctx(), "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"); err != nil {
		t.Fatalf("Logout(unknown) = %v, want nil (silent no-op)", err)
	}
}

// --- invalidate all tokens ---

func TestInvalidateAllTokensRevokesEveryDevice(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	seedActive(store, "alice01", bcryptHash(t, "pass1234"))
	svc := newSvc(store, tokens, nil, Deps{})

	out1, _ := svc.Login(ctx(), "alice01", "pass1234", "1.2.3.4", nil, nil)
	out2, _ := svc.Login(ctx(), "alice01", "pass1234", "1.2.3.4", nil, nil)

	if err := svc.InvalidateAllTokens(ctx(), 1); err != nil {
		t.Fatalf("InvalidateAllTokens: %v", err)
	}
	if u, _ := svc.ResolveUser(ctx(), out1.Token); u != nil {
		t.Fatal("token1 must be revoked")
	}
	if u, _ := svc.ResolveUser(ctx(), out2.Token); u != nil {
		t.Fatal("token2 must be revoked")
	}
}

// --- captcha gate ---

func TestLoginCaptchaGate(t *testing.T) {
	store := NewMemoryStore()
	tokens := NewMemoryTokenStore()
	seedActive(store, "alice01", bcryptHash(t, "pass1234"))

	captchaOn := func() Config { return Config{LoginVerify: true} }

	// Missing captcha fields.
	svc := newSvc(store, tokens, captchaOn, Deps{Captcha: fakeCaptcha{ok: true}})
	if _, err := svc.Login(ctx(), "alice01", "pass1234", "1.2.3.4", nil, nil); !errors.Is(err, ErrCaptchaInvalid) {
		t.Fatalf("missing captcha err = %v, want ErrCaptchaInvalid", err)
	}

	id, code := "c", "1"

	// Wrong answer.
	svcWrong := newSvc(store, tokens, captchaOn, Deps{Captcha: fakeCaptcha{ok: false}})
	if _, err := svcWrong.Login(ctx(), "alice01", "pass1234", "1.2.3.4", &id, &code); !errors.Is(err, ErrCaptchaInvalid) {
		t.Fatalf("wrong captcha err = %v, want ErrCaptchaInvalid", err)
	}

	// Unavailable backend.
	svcUnavail := newSvc(store, tokens, captchaOn, Deps{Captcha: fakeCaptcha{err: errors.New("down")}})
	if _, err := svcUnavail.Login(ctx(), "alice01", "pass1234", "1.2.3.4", &id, &code); !errors.Is(err, ErrCaptchaServiceUnavailable) {
		t.Fatalf("unavailable captcha err = %v, want ErrCaptchaServiceUnavailable", err)
	}

	// Passing captcha.
	svcOk := newSvc(store, tokens, captchaOn, Deps{Captcha: fakeCaptcha{ok: true}})
	if _, err := svcOk.Login(ctx(), "alice01", "pass1234", "1.2.3.4", &id, &code); err != nil {
		t.Fatalf("passing captcha err = %v", err)
	}
}

// --- newToken shape ---

func TestNewTokenIs64Hex(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 32; i++ {
		tok, err := newToken()
		if err != nil {
			t.Fatalf("newToken: %v", err)
		}
		if !tokenRe.MatchString(tok) {
			t.Fatalf("token %q is not 64-hex", tok)
		}
		if seen[tok] {
			t.Fatalf("duplicate token %q", tok)
		}
		seen[tok] = true
	}
}

// --- LegacyPasswordVerifier (mirrors v11 tests/Unit/Auth/LegacyPasswordVerifierTest.php) ---

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestLegacyVerifyBcrypt(t *testing.T) {
	hash := bcryptHash(t, "secret-1")
	v := LegacyPasswordVerifier{}
	if !v.Verify("secret-1", hash) {
		t.Fatal("bcrypt must verify the plaintext")
	}
	if v.Verify("wrong", hash) {
		t.Fatal("bcrypt must reject a wrong password")
	}
	if v.NeedsRehash(hash) {
		t.Fatal("bcrypt hash must not need rehash")
	}
}

func TestLegacyVerifyV10Prefixed(t *testing.T) {
	v := LegacyPasswordVerifier{}
	stored := "v10md5$" + md5Hex("raw-pass-1")
	if !v.Verify("raw-pass-1", stored) {
		t.Fatal("v10md5$+md5(raw) must verify raw")
	}
	if v.Verify("wrong", stored) {
		t.Fatal("v10md5$+md5(raw) must reject wrong")
	}
	if !v.NeedsRehash(stored) {
		t.Fatal("v10md5$ form must need rehash")
	}
}

func TestLegacyVerifyUppercaseHex(t *testing.T) {
	v := LegacyPasswordVerifier{}
	stored := "v10md5$" + upperHex(md5Hex("raw-pass-1"))
	if !v.Verify("raw-pass-1", stored) {
		t.Fatal("uppercase v10md5$ hex must verify (compared case-insensitively)")
	}
}

func TestLegacyVerifyBare32Hex(t *testing.T) {
	v := LegacyPasswordVerifier{}
	stored := md5Hex("raw-pass-1")
	if !v.Verify("raw-pass-1", stored) {
		t.Fatal("bare 32-hex must behave like the prefixed form")
	}
	if !v.NeedsRehash(stored) {
		t.Fatal("bare 32-hex must need rehash")
	}
}

func TestLegacyVerifyRejectsHashItself(t *testing.T) {
	v := LegacyPasswordVerifier{}
	h := md5Hex("raw-pass-1")
	if v.Verify(h, "v10md5$"+h) {
		t.Fatal("submitting the hash itself must be rejected (v10 漏洞 8)")
	}
	if v.Verify(h, h) {
		t.Fatal("submitting the hash against the bare form must be rejected")
	}
}

func TestLegacyVerifyHTMLSpecialCharsCandidates(t *testing.T) {
	// f(r) = htmlspecialchars(urldecode(trim(r))): r = "p&'%41 x".
	v := LegacyPasswordVerifier{}
	raw := "p&'%41 x"
	fNew := "p&amp;&#039;A x" // PHP 8.1+ flags
	fOld := "p&amp;'A x"      // pre-8.1 flags

	if !v.Verify(raw, "v10md5$"+md5Hex(fNew)) {
		t.Fatal("f_new candidate must match")
	}
	if !v.Verify(raw, "v10md5$"+md5Hex(fOld)) {
		t.Fatal("f_old candidate must match")
	}
}

func TestLegacyVerifyMalformedAndEmptyStored(t *testing.T) {
	v := LegacyPasswordVerifier{}
	cases := []string{
		"",
		"v10md5$",
		"v10md5$" + md5Hex("x")[:31],
		"v10md5$" + "gggggggggggggggggggggggggggggggg",
		"v10md5$" + md5Hex("x") + "a",
	}
	for _, stored := range cases {
		if v.Verify("raw-pass-1", stored) {
			t.Fatalf("stored %q must reject", stored)
		}
		if v.Verify("", stored) {
			t.Fatalf("stored %q must reject empty raw", stored)
		}
	}
	if v.NeedsRehash("") {
		t.Fatal("empty stored must not need rehash")
	}
}

func TestLegacyVerifyEmptyCandidateSkips(t *testing.T) {
	// md5("") legacy form: empty raw and f()-empty inputs must not pass.
	v := LegacyPasswordVerifier{}
	stored := "v10md5$" + md5Hex("")
	if v.Verify("", stored) || v.Verify("\xff", stored) || v.Verify("   ", stored) {
		t.Fatal("empty/whitespace/invalid-utf8 inputs must not match md5('')")
	}
}

func TestLegacyVerifyOldHTMLFlagsRejectInvalidUTF8(t *testing.T) {
	// PHP htmlspecialchars($s, ENT_COMPAT) returns "" when $s contains an
	// invalid UTF-8 sequence, so the old-flags candidate must be dropped rather
	// than silently dropping just the invalid byte (which would turn "\xffA"
	// into "A" and accept md5("A")).
	v := LegacyPasswordVerifier{}
	if v.Verify("\xffA", "v10md5$"+md5Hex("A")) {
		t.Fatal("invalid-UTF8 input matched md5 of the truncated old-flags candidate")
	}
}

// --- helpers for the legacy tests ---

func upperHex(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'f' {
			b[i] = c - ('a' - 'A')
		}
	}
	return string(b)
}
