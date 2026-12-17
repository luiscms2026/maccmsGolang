package password

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
)

// --- fakes ---

type verifierCall struct{ password, hash string }

// fakeVerifier models a password verifier with an injectable matcher. When
// matcher is nil it rejects everything (fail-closed).
type fakeVerifier struct {
	matcher func(password, hash string) bool
	calls   []verifierCall
}

func (f *fakeVerifier) Verify(password, hash string) bool {
	f.calls = append(f.calls, verifierCall{password, hash})
	if f.matcher == nil {
		return false
	}
	return f.matcher(password, hash)
}

type fakeHasher struct{}

func (fakeHasher) Hash(password string) string { return "hashed:" + password }

type fakeInvalidator struct {
	ids []uint32
	err error
}

func (f *fakeInvalidator) InvalidateAllTokens(_ context.Context, userID uint32) error {
	f.ids = append(f.ids, userID)
	return f.err
}

type limiterCall struct {
	key       string
	windowSec int
}

// fakeLimiter models the fixed-window rate limiter. Increment returns count
// (or err when non-nil, modelling a Valkey outage) and records every call.
type fakeLimiter struct {
	count int
	err   error
	calls []limiterCall
}

func (f *fakeLimiter) Increment(key string, windowSec int) (int, error) {
	f.calls = append(f.calls, limiterCall{key: key, windowSec: windowSec})
	if f.err != nil {
		return 0, f.err
	}
	return f.count, nil
}

// --- helpers ---

func ctx() context.Context { return context.Background() }

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if Code(err) != code {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), code, err)
	}
}

// matchPassword builds a verifier whose matcher accepts exactly the given
// plaintext (modelling "the stored hash belongs to this password").
func matchPassword(password string) *fakeVerifier {
	return &fakeVerifier{matcher: func(pw, _ string) bool { return pw == password }}
}

// newStore returns a store seeded with member 7 whose password is stored-hash.
func newStore() *MemoryStore {
	store := NewMemoryStore()
	store.Seed(&User{ID: 7, Password: "stored-hash"})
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
		{ErrOldPasswordIncorrect, CodeOldPasswordIncorrect},
		{ErrPasswordTooWeak, CodePasswordTooWeak},
		{ErrValidationFailed, CodeValidationFailed},
		{ErrTooManyRequests, CodeTooManyRequests},
	}
	for _, p := range pairs {
		if Code(p.err) != p.code {
			t.Fatalf("Code(%v) = %q, want %q", p.err, Code(p.err), p.code)
		}
	}
}

// --- success ---

func TestChangePasswordSuccess(t *testing.T) {
	store := newStore()
	inv := &fakeInvalidator{}
	lim := &fakeLimiter{count: 1}
	svc := New(store, Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      fakeHasher{},
		Invalidator: inv,
		Limiter:     lim,
	})

	if err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if got, _ := store.PasswordOf(7); got != "hashed:newpass1" {
		t.Fatalf("stored password = %q, want hashed:newpass1", got)
	}
	if len(inv.ids) != 1 || inv.ids[0] != 7 {
		t.Fatalf("invalidator calls = %v, want [7]", inv.ids)
	}
	if len(lim.calls) != 1 || lim.calls[0].key != "ratelimit:user_change_password:id:7" || lim.calls[0].windowSec != RateLimitWindow {
		t.Fatalf("limiter calls = %+v, want key ratelimit:user_change_password:id:7 window %d", lim.calls, RateLimitWindow)
	}
}

// --- wrong old password (acceptance: 错旧密不改且码正确) ---

func TestChangePasswordWrongOldPassword(t *testing.T) {
	store := newStore()
	inv := &fakeInvalidator{}
	svc := New(store, Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      fakeHasher{},
		Invalidator: inv,
		Limiter:     &fakeLimiter{count: 1},
	})

	err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "wrongpass1", "newpass1")
	wantCode(t, err, CodeOldPasswordIncorrect)
	if got, _ := store.PasswordOf(7); got != "stored-hash" {
		t.Fatalf("password changed on wrong old password: %q", got)
	}
	if len(inv.ids) != 0 {
		t.Fatalf("invalidator must not be called on wrong old password: %v", inv.ids)
	}
}

func TestChangePasswordEmptyOldPassword(t *testing.T) {
	// An empty submitted old password is a verifier miss → old_password_incorrect
	// (v11: LegacyPasswordVerifier::verify("", hash) is always false).
	store := newStore()
	svc := New(store, Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      fakeHasher{},
		Invalidator: &fakeInvalidator{},
		Limiter:     &fakeLimiter{count: 1},
	})
	err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "", "newpass1")
	wantCode(t, err, CodeOldPasswordIncorrect)
	if got, _ := store.PasswordOf(7); got != "stored-hash" {
		t.Fatalf("password changed on empty old password: %q", got)
	}
}

// --- new password equals old password ---

func TestChangePasswordNewEqualsOld(t *testing.T) {
	// v11 阶段 7B 返工 P3: 新密码与旧密码相同直接 validation_failed，不是
	// "改密成功但其实什么都没变" 的静默空操作。
	store := newStore()
	inv := &fakeInvalidator{}
	svc := New(store, Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      fakeHasher{},
		Invalidator: inv,
		Limiter:     &fakeLimiter{count: 1},
	})

	err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "oldpass1")
	wantCode(t, err, CodeValidationFailed)
	if got, _ := store.PasswordOf(7); got != "stored-hash" {
		t.Fatalf("password changed on equal new password: %q", got)
	}
	if len(inv.ids) != 0 {
		t.Fatalf("invalidator must not be called on equal new password: %v", inv.ids)
	}
}

// --- weak password (acceptance: 强度不足被拒无副作用) ---

func TestChangePasswordWeakPassword(t *testing.T) {
	weak := []string{
		"a1",                          // too short (2 bytes)
		strings.Repeat("a", 72) + "1", // 73 bytes
		"abcdefgh",                    // no digit
		"12345678",                    // no letter
	}
	for _, pw := range weak {
		store := newStore()
		inv := &fakeInvalidator{}
		svc := New(store, Deps{
			Verifier:    matchPassword("oldpass1"),
			Hasher:      fakeHasher{},
			Invalidator: inv,
			Limiter:     &fakeLimiter{count: 1},
		})

		err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", pw)
		wantCode(t, err, CodePasswordTooWeak)
		if got, _ := store.PasswordOf(7); got != "stored-hash" {
			t.Fatalf("password %q changed on weak new password: %q", pw, got)
		}
		if len(inv.ids) != 0 {
			t.Fatalf("invalidator must not be called on weak password %q: %v", pw, inv.ids)
		}
	}
}

func TestChangePasswordWeakPasswordBeatsWrongOldPassword(t *testing.T) {
	// v11 order: old password is checked before strength, so a wrong old
	// password wins over a weak new password.
	svc := New(newStore(), Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      fakeHasher{},
		Invalidator: &fakeInvalidator{},
		Limiter:     &fakeLimiter{count: 1},
	})
	err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "wrongpass1", "12345678")
	wantCode(t, err, CodeOldPasswordIncorrect)
}

// --- rate limit ---

func TestChangePasswordRateLimitExceeded(t *testing.T) {
	// count > max (5) → too_many_requests, before the password is even looked
	// at (the limiter is the first thing in v11 order).
	store := newStore()
	ver := matchPassword("oldpass1")
	inv := &fakeInvalidator{}
	svc := New(store, Deps{
		Verifier:    ver,
		Hasher:      fakeHasher{},
		Invalidator: inv,
		Limiter:     &fakeLimiter{count: RateLimitMax + 1},
	})

	err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1")
	wantCode(t, err, CodeTooManyRequests)
	if len(ver.calls) != 0 {
		t.Fatalf("verifier must not be called when rate-limited: %v", ver.calls)
	}
	if got, _ := store.PasswordOf(7); got != "stored-hash" {
		t.Fatalf("password changed when rate-limited: %q", got)
	}
	if len(inv.ids) != 0 {
		t.Fatalf("invalidator must not be called when rate-limited: %v", inv.ids)
	}
}

func TestChangePasswordRateLimiterUnavailable(t *testing.T) {
	// Valkey 挂起 fail-closed 429: Increment returns an error → too_many_requests,
	// no password check and no write.
	store := newStore()
	ver := matchPassword("oldpass1")
	svc := New(store, Deps{
		Verifier:    ver,
		Hasher:      fakeHasher{},
		Invalidator: &fakeInvalidator{},
		Limiter:     &fakeLimiter{err: errors.New("valkey down")},
	})

	err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1")
	wantCode(t, err, CodeTooManyRequests)
	if len(ver.calls) != 0 {
		t.Fatalf("verifier must not be called when the limiter is unavailable: %v", ver.calls)
	}
	if got, _ := store.PasswordOf(7); got != "stored-hash" {
		t.Fatalf("password changed when the limiter is unavailable: %q", got)
	}
}

func TestChangePasswordWrongOldPasswordStillConsumesRateSlot(t *testing.T) {
	// The counter is incremented before the old-password check, so a wrong
	// attempt still consumes a rate-limit slot (v11 时序安全考量).
	lim := &fakeLimiter{count: 1}
	svc := New(newStore(), Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      fakeHasher{},
		Invalidator: &fakeInvalidator{},
		Limiter:     lim,
	})
	if err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "wrongpass1", "newpass1"); Code(err) != CodeOldPasswordIncorrect {
		t.Fatalf("err = %v, want old_password_incorrect", err)
	}
	if len(lim.calls) != 1 {
		t.Fatalf("limiter calls = %d, want 1 (a wrong attempt still counts)", len(lim.calls))
	}
}

// --- write / invalidation failures ---

func TestChangePasswordStoreFailure(t *testing.T) {
	store := newStore()
	store.FailSet(errors.New("db down"))
	inv := &fakeInvalidator{}
	svc := New(store, Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      fakeHasher{},
		Invalidator: inv,
		Limiter:     &fakeLimiter{count: 1},
	})

	err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1")
	if err == nil {
		t.Fatal("store failure must be reported")
	}
	if len(inv.ids) != 0 {
		t.Fatalf("invalidator must not be called when the write failed: %v", inv.ids)
	}
}

func TestChangePasswordInvalidationFailureReported(t *testing.T) {
	// The password write lands before invalidation (v11 sequential), but a
	// failed invalidation must surface as an error — never a silent success
	// that left old tokens alive.
	store := newStore()
	svc := New(store, Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      fakeHasher{},
		Invalidator: &fakeInvalidator{err: errors.New("valkey down")},
		Limiter:     &fakeLimiter{count: 1},
	})

	err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1")
	if err == nil {
		t.Fatal("invalidation failure must be reported")
	}
	if got, _ := store.PasswordOf(7); got != "hashed:newpass1" {
		t.Fatalf("password write should have landed before the invalidation failure: %q", got)
	}
}

func TestChangePasswordHasherFailure(t *testing.T) {
	// A hasher returning "" (bcrypt failure) must fail the change before the
	// store is touched.
	store := newStore()
	svc := New(store, Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      emptyHasher{},
		Invalidator: &fakeInvalidator{},
		Limiter:     &fakeLimiter{count: 1},
	})
	err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1")
	if err == nil {
		t.Fatal("hasher failure must be reported")
	}
	if got, _ := store.PasswordOf(7); got != "stored-hash" {
		t.Fatalf("password changed despite hasher failure: %q", got)
	}
}

type emptyHasher struct{}

func (emptyHasher) Hash(string) string { return "" }

// --- fail-closed nil defaults ---

func TestNewNilDepsFailClosed(t *testing.T) {
	// nil limiter: a change that cannot be rate-limited fails closed with 429
	// (before any password check).
	svc := New(newStore(), Deps{})
	if err := svc.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1"); Code(err) != CodeTooManyRequests {
		t.Fatalf("nil limiter Code = %q, want too_many_requests", Code(err))
	}

	// nil verifier (limiter wired): every old password is rejected.
	svc2 := New(newStore(), Deps{Limiter: &fakeLimiter{count: 1}})
	if err := svc2.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1"); Code(err) != CodeOldPasswordIncorrect {
		t.Fatalf("nil verifier Code = %q, want old_password_incorrect", Code(err))
	}

	// nil invalidator (verifier + limiter wired): the change must not report
	// success when tokens could not be revoked (fail-closed after the write).
	store := newStore()
	svc3 := New(store, Deps{
		Verifier: matchPassword("oldpass1"),
		Limiter:  &fakeLimiter{count: 1},
	})
	if err := svc3.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1"); err == nil {
		t.Fatal("nil invalidator must fail, not silently succeed")
	}

	// nil hasher (verifier + limiter + invalidator wired): defaults to a real
	// bcrypt hasher (R12/T28 parity), so a successful change stores a genuine
	// bcrypt hash the member can still log in with — never a test marker.
	store4 := newStore()
	svc4 := New(store4, Deps{
		Verifier:    matchPassword("oldpass1"),
		Invalidator: &fakeInvalidator{},
		Limiter:     &fakeLimiter{count: 1},
	})
	if err := svc4.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1"); err != nil {
		t.Fatalf("nil hasher (bcrypt default) must succeed: %v", err)
	}
	got, _ := store4.PasswordOf(7)
	if strings.HasPrefix(got, "$test$") {
		t.Fatalf("nil hasher wrote a test marker hash %q, want genuine bcrypt", got)
	}
	if !(auth.LegacyPasswordVerifier{}).Verify("newpass1", got) {
		t.Fatalf("nil hasher wrote %q that does not verify the new password", got)
	}

	// nil store (everything wired): the write fails, never a silent success.
	svc5 := New(nil, Deps{
		Verifier:    matchPassword("oldpass1"),
		Hasher:      fakeHasher{},
		Invalidator: &fakeInvalidator{},
		Limiter:     &fakeLimiter{count: 1},
	})
	if err := svc5.ChangePassword(ctx(), User{ID: 7, Password: "stored-hash"}, "oldpass1", "newpass1"); err == nil {
		t.Fatal("nil store must fail, not silently succeed")
	}
}
