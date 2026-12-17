package password

import (
	"context"
	"errors"
	"strconv"

	"golang.org/x/crypto/bcrypt"
)

// PasswordVerifier verifies a submitted plaintext password against the stored
// hash (v11 LegacyPasswordVerifier::verify, which accepts both bcrypt and the
// v10 legacy md5 forms — issue #526, the same verifier as login). It is called
// twice: once for the old password (a miss → ErrOldPasswordIncorrect) and once
// for the new password (a hit → the new password equals the old one →
// ErrValidationFailed).
type PasswordVerifier interface {
	Verify(password, hash string) bool
}

// PasswordHasher produces the stored bcrypt hash for the new password (v11
// password_hash($password, PASSWORD_DEFAULT)). The default is a real bcrypt
// hasher at bcrypt.DefaultCost; a production adapter may inject its own (e.g.
// utils.BcryptHash).
type PasswordHasher interface {
	Hash(password string) string
}

// TokenInvalidator revokes every live token of a member (v11
// UserAuthService::invalidateAllTokens). It is the already-implemented auth
// slice's Service.InvalidateAllTokens(ctx, userID uint32) error — the
// production adapter passes *member/auth.Service unchanged; tests pass a
// synthetic recording double.
type TokenInvalidator interface {
	InvalidateAllTokens(ctx context.Context, userID uint32) error
}

// RateLimiter is the injected old-password brute-force limiter (v11
// incrementFixedWindow, an INCR-with-conditional-EXPIRE fixed-window counter).
// Increment bumps the counter for key and returns the new count. A non-nil
// error means the backing store (Valkey) is unavailable — the slice fails
// closed, mapping it to ErrTooManyRequests (429) exactly as v11's
// fail-closed ruling (阶段 19V-3).
type RateLimiter interface {
	Increment(key string, windowSec int) (int, error)
}

// Service implements the D08 password-change slice: ChangePassword.
type Service struct {
	store       Store
	verifier    PasswordVerifier
	hasher      PasswordHasher
	invalidator TokenInvalidator
	limiter     RateLimiter
}

// Deps bundles the injectable dependencies. Any nil dependency falls back to a
// fail-closed default: a nil verifier rejects every password, a nil invalidator
// fails every revocation (after the password write — a change that could not
// revoke tokens never reports success), a nil limiter reports the rate limit as
// exhausted (so a change that cannot be rate-limited fails closed with 429),
// and a nil hasher uses a real bcrypt hasher at bcrypt.DefaultCost (matching
// utils.BcryptHash / the auth slice's legacy-rewrite default, so a nil-hasher
// change still stores a hash the member can log in with — never a test marker).
type Deps struct {
	Verifier    PasswordVerifier
	Hasher      PasswordHasher
	Invalidator TokenInvalidator
	Limiter     RateLimiter
}

// New returns a Service backed by the given store. A nil store fails every
// write, so a misconfigured Service never silently succeeds a change.
func New(store Store, deps Deps) *Service {
	if store == nil {
		store = nilStore{}
	}
	if deps.Verifier == nil {
		deps.Verifier = rejectVerifier{}
	}
	if deps.Hasher == nil {
		deps.Hasher = bcryptHasher{}
	}
	if deps.Invalidator == nil {
		deps.Invalidator = rejectInvalidator{}
	}
	if deps.Limiter == nil {
		deps.Limiter = rejectLimiter{}
	}
	return &Service{
		store:       store,
		verifier:    deps.Verifier,
		hasher:      deps.Hasher,
		invalidator: deps.Invalidator,
		limiter:     deps.Limiter,
	}
}

// ChangePassword mirrors v11 UserProfileService::changePassword in order:
// rate-limit increment (before anything else), old-password verification, the
// new-password-equals-old-password guard, the strength policy, then the
// password write and full token invalidation. u.Password is the member's
// current stored hash, supplied by the already-authenticated caller (the auth
// middleware), exactly as v11 passes the loaded User model.
//
// Error mapping (v11): too_many_requests → 429, everything else → 422.
func (s *Service) ChangePassword(ctx context.Context, u User, oldPassword, newPassword string) error {
	// 1. Fixed-window limiter, incremented before the old-password check so a
	// wrong attempt still counts. Valkey unavailable → fail-closed 429.
	count, err := s.limiter.Increment(rateLimitKey(u.ID), RateLimitWindow)
	if err != nil {
		return ErrTooManyRequests
	}
	if count > RateLimitMax {
		return ErrTooManyRequests
	}

	// 2. Old password (issue #526: same verifier as login — bcrypt or v10
	// legacy md5).
	if !s.verifier.Verify(oldPassword, u.Password) {
		return ErrOldPasswordIncorrect
	}

	// 3. New password equals the old one → validation_failed (阶段 7B 返工
	// P3): a no-op "change" must not silently succeed. The check reuses the
	// already-loaded stored hash — one extra verify, no extra hash.
	if s.verifier.Verify(newPassword, u.Password) {
		return ErrValidationFailed
	}

	// 4. Strength policy (PasswordPolicy: 8-72 bytes, ≥1 letter + ≥1 digit).
	if !passwordPolicyValid(newPassword) {
		return ErrPasswordTooWeak
	}

	// 5. Write the new hash (v11: password_hash + updated_at in one UPDATE).
	hash := s.hasher.Hash(newPassword)
	if hash == "" {
		return errors.New("password: password hash failed")
	}
	if err := s.store.SetPassword(ctx, u.ID, hash); err != nil {
		return err
	}

	// 6. Revoke every live token. The two writes are sequential (not
	// transactional) exactly as v11 — an invalidation failure is reported even
	// though the password write landed, because a successful change that left
	// old tokens alive would break the security contract.
	return s.invalidator.InvalidateAllTokens(ctx, u.ID)
}

// rateLimitKey builds the Valkey counter key (v11 oldPasswordRateLimitKey):
// ratelimit:user_change_password:id:<user_id>.
func rateLimitKey(userID uint32) string {
	return "ratelimit:user_change_password:id:" + strconv.FormatUint(uint64(userID), 10)
}

// passwordPolicyValid mirrors v11 PasswordPolicy::validate
// (app/common/util/PasswordPolicy.php): 8-72 bytes (bcrypt truncates at 72),
// and must contain at least one ASCII letter and one ASCII digit. Length is
// measured in bytes (PHP strlen), not runes.
func passwordPolicyValid(password string) bool {
	if l := len(password); l < PasswordMinLen || l > PasswordMaxLen {
		return false
	}
	var hasLetter, hasDigit bool
	for i := 0; i < len(password); i++ {
		c := password[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
			hasLetter = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	return hasLetter && hasDigit
}

var errNotConfigured = errors.New("password: dependency not configured")

// nilStore is the nil-store fallback: every write fails.
type nilStore struct{}

func (nilStore) SetPassword(_ context.Context, _ uint32, _ string) error {
	return errNotConfigured
}

// rejectVerifier is the nil-password-verifier fallback: rejects everything
// (fail-closed — a change must never proceed without a wired verifier).
type rejectVerifier struct{}

func (rejectVerifier) Verify(_, _ string) bool { return false }

// rejectInvalidator is the nil-token-invalidator fallback: every invalidation
// fails, so a change that could not revoke tokens never reports success.
type rejectInvalidator struct{}

func (rejectInvalidator) InvalidateAllTokens(_ context.Context, _ uint32) error {
	return errNotConfigured
}

// rejectLimiter is the nil-rate-limiter fallback: every increment reports the
// backing store as unavailable, so a change that cannot be rate-limited fails
// closed with 429 (v11 阶段 19V-3 fail-closed ruling).
type rejectLimiter struct{}

func (rejectLimiter) Increment(_ string, _ int) (int, error) {
	return 0, errNotConfigured
}

// bcryptHasher is the default production password hasher (v11
// password_hash($password, PASSWORD_DEFAULT), i.e. bcrypt at
// bcrypt.DefaultCost). It is the same default the auth slice uses for
// legacy-password rewrite (R12/T28 parity), so a nil-Hasher password change
// stores a genuine bcrypt hash the member can still log in with — the
// deterministic test marker hasher is deliberately NOT the default.
type bcryptHasher struct{}

func (bcryptHasher) Hash(password string) string {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return ""
	}
	return string(h)
}
