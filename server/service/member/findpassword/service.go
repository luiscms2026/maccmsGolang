package findpassword

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
)

// Captcha is the injected graphic-captcha verifier (v11 CaptchaService::verify).
// A non-nil error means the captcha backend is unavailable, mapped to
// ErrCaptchaServiceUnavailable; ok=false means a wrong/missing answer, mapped
// to ErrCaptchaInvalid. The find-password question path requires it with no
// config switch.
type Captcha interface {
	Verify(id, code string) (bool, error)
}

// CodeSender enqueues a one-time find-password code (v11
// SmsService/MailService enqueueVerificationCode, SCENE_FIND_PASSWORD). Its
// error (sms_not_configured / mail_not_configured / too_many_requests) is
// propagated verbatim by FindPasswordCode — the production adapter returns the
// package sentinels (or errors wrapping them).
type CodeSender interface {
	EnqueueCode(channel, target string) error
}

// CodeVerifier verifies and consumes a one-time find-password code (v11
// SmsService/MailService verifyCode, SCENE_FIND_PASSWORD). A non-nil error
// means the code is wrong or already consumed; the slice maps it to the
// channel's unified invalid-code error.
type CodeVerifier interface {
	VerifyCode(channel, target, code string) error
}

// PasswordHasher produces the stored password hash (v11
// password_hash($password, PASSWORD_DEFAULT), i.e. bcrypt). The pure package
// ships a deterministic test/dev hasher; the production GORM adapter MUST
// inject a bcrypt hasher.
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

// Service implements the D08 find-password slice: FindPassword (findByQuestion),
// FindPasswordCode (sendCode) and FindPasswordReset (resetByCode). It maps to
// v11 UserFindPasswordService.
type Service struct {
	store       Store
	captcha     Captcha
	sender      CodeSender
	verifier    CodeVerifier
	hasher      PasswordHasher
	invalidator TokenInvalidator
}

// Deps bundles the injectable dependencies. Any nil dependency falls back to a
// fail-closed default: a nil captcha reports unavailable, a nil sender reports
// the channel's not-configured error, a nil verifier rejects every code, a nil
// invalidator fails every reset (after the password write — so a reset that
// could not revoke tokens never reports success), and a nil hasher uses the
// deterministic test/dev hasher (the production adapter MUST inject bcrypt).
type Deps struct {
	Captcha     Captcha
	Sender      CodeSender
	Verifier    CodeVerifier
	Hasher      PasswordHasher
	Invalidator TokenInvalidator
}

// New returns a Service backed by the given store. A nil store fails every
// read with errNotConfigured, so a misconfigured Service never silently
// succeeds a recovery.
func New(store Store, deps Deps) *Service {
	if store == nil {
		store = nilStore{}
	}
	if deps.Captcha == nil {
		deps.Captcha = unavailableCaptcha{}
	}
	if deps.Sender == nil {
		deps.Sender = unconfiguredSender{}
	}
	if deps.Verifier == nil {
		deps.Verifier = rejectVerifier{}
	}
	if deps.Invalidator == nil {
		deps.Invalidator = rejectInvalidator{}
	}
	if deps.Hasher == nil {
		deps.Hasher = testHasher{}
	}
	return &Service{
		store:       store,
		captcha:     deps.Captcha,
		sender:      deps.Sender,
		verifier:    deps.Verifier,
		hasher:      deps.Hasher,
		invalidator: deps.Invalidator,
	}
}

// FindPassword mirrors v11 findByQuestion in order: the always-on graphic
// captcha, then the new-password confirmation and strength checks, then the
// name lookup and byte-for-byte security-answer comparison, then the password
// write and full token invalidation. Every identity failure — an absent
// account, a wrong question, a wrong answer and an account with no security
// question/answer set — collapses into the single
// find_password_answer_mismatch error, so account state is never leaked.
func (s *Service) FindPassword(ctx context.Context, name, question, answer, password, password2, captchaID, captchaCode string) error {
	// 恒需图形码，不受任何配置开关控制 (v10 findpass unconditionally calls
	// captcha_check before anything else).
	if err := s.assertCaptcha(captchaID, captchaCode); err != nil {
		return err
	}

	if password != password2 {
		return ErrValidationFailed
	}
	if !passwordPolicyValid(password) {
		return ErrPasswordTooWeak
	}

	user, err := s.store.FindByName(ctx, trimPHP(name))
	if err != nil {
		return err
	}
	if user == nil || !securityAnswerMatches(user.Question, user.Answer, question, answer) {
		return ErrFindPasswordAnswerMismatch
	}

	return s.resetPassword(ctx, user, password)
}

// FindPasswordCode mirrors v11 sendCode: validate the channel/target and
// confirm the target is registered (not_found otherwise), then enqueue the
// code. It requires no password and no captcha — the code channel is the
// identity factor (v10 findpass_msg).
func (s *Service) FindPasswordCode(ctx context.Context, channel, target string) error {
	if _, err := s.findUserByChannel(ctx, channel, target); err != nil {
		return err
	}
	return s.sender.EnqueueCode(channel, target)
}

// FindPasswordReset mirrors v11 resetByCode in order: confirm the channel/
// target is registered, then validate the new password (confirmation and
// strength) BEFORE consuming the code — a clearly-invalid submission must not
// burn the user's single usable code — then verify the code and write the new
// password + invalidate every token.
func (s *Service) FindPasswordReset(ctx context.Context, channel, target, code, password, password2 string) error {
	user, err := s.findUserByChannel(ctx, channel, target)
	if err != nil {
		return err
	}

	if password != password2 {
		return ErrValidationFailed
	}
	if !passwordPolicyValid(password) {
		return ErrPasswordTooWeak
	}

	if err := s.verifier.VerifyCode(channel, target, code); err != nil {
		if channel == ChannelEmail {
			return ErrMailVerifyCodeInvalid
		}
		return ErrSmsVerifyCodeInvalid
	}

	return s.resetPassword(ctx, user, password)
}

// findUserByChannel mirrors v11 UserFindPasswordService::findUserByChannel:
// reject an unknown channel or an empty (after PHP trim) target with
// validation_failed, then look up the raw target in the channel's column and
// return not_found when absent. The status column is not consulted (v11 does
// not gate recovery on user.status).
func (s *Service) findUserByChannel(ctx context.Context, channel, target string) (*User, error) {
	if channel != ChannelEmail && channel != ChannelPhone {
		return nil, ErrValidationFailed
	}
	if trimPHP(target) == "" {
		return nil, ErrValidationFailed
	}

	var (
		user *User
		err  error
	)
	if channel == ChannelEmail {
		user, err = s.store.FindByEmail(ctx, target)
	} else {
		user, err = s.store.FindByPhone(ctx, target)
	}
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrNotFound
	}
	return user, nil
}

// resetPassword mirrors v11 UserFindPasswordService::resetPassword: hash the
// new password, write it, then invalidate every live token. The two writes are
// sequential (not transactional) exactly as v11 — a token-invalidation failure
// is reported even though the password write already landed, because a
// successful recovery that left old tokens alive would break the security
// contract.
func (s *Service) resetPassword(ctx context.Context, user *User, password string) error {
	hash := s.hasher.Hash(password)
	if hash == "" {
		return errors.New("findpassword: password hash failed")
	}
	if err := s.store.SetPassword(ctx, user.ID, hash); err != nil {
		return err
	}
	return s.invalidator.InvalidateAllTokens(ctx, user.ID)
}

// assertCaptcha mirrors v11 CaptchaService::verify for the always-on path:
// ok=true passes; ok=false is ErrCaptchaInvalid; a non-nil error is
// ErrCaptchaServiceUnavailable (Valkey fail-closed).
func (s *Service) assertCaptcha(captchaID, captchaCode string) error {
	ok, err := s.captcha.Verify(captchaID, captchaCode)
	if err != nil {
		return ErrCaptchaServiceUnavailable
	}
	if !ok {
		return ErrCaptchaInvalid
	}
	return nil
}

// securityAnswerMatches mirrors v11 UserFindPasswordService::
// securityAnswerMatches: an account with no stored question or answer never
// matches (factory empty string → 未设密保), and both the question and answer
// are compared byte-for-byte with constant-time equality (PHP hash_equals), so
// utf8mb4_0900_ai_ci's soft-hyphen/zero-width/BOM/empty equivalences cannot
// bypass the check. Both are compared before combining the result, so a wrong
// question is not distinguishable by timing.
func securityAnswerMatches(storedQuestion, storedAnswer, question, answer string) bool {
	if storedQuestion == "" || storedAnswer == "" {
		return false
	}
	questionOK := subtle.ConstantTimeCompare([]byte(storedQuestion), []byte(question)) == 1
	answerOK := subtle.ConstantTimeCompare([]byte(storedAnswer), []byte(answer)) == 1
	return questionOK && answerOK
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

// phpTrimChars is PHP trim()'s default character list, matching v11's
// `trim($name)` and `trim($target)` (no explicit charlist).
const phpTrimChars = " \t\n\r\x00\x0B"

func trimPHP(s string) string { return strings.Trim(s, phpTrimChars) }

// errNotConfigured is returned by a nil store/invalidator fallback so a
// misconfigured Service never silently succeeds a write path.
var errNotConfigured = errors.New("findpassword: dependency not configured")

// nilStore is the nil-store fallback: every read fails.
type nilStore struct{}

func (nilStore) FindByName(_ context.Context, _ string) (*User, error) {
	return nil, errNotConfigured
}
func (nilStore) FindByPhone(_ context.Context, _ string) (*User, error) {
	return nil, errNotConfigured
}
func (nilStore) FindByEmail(_ context.Context, _ string) (*User, error) {
	return nil, errNotConfigured
}
func (nilStore) SetPassword(_ context.Context, _ uint32, _ string) error {
	return errNotConfigured
}

// unavailableCaptcha is the nil-captcha fallback: always unavailable (the
// find-password captcha is mandatory, so a missing captcha is fail-closed).
type unavailableCaptcha struct{}

func (unavailableCaptcha) Verify(_, _ string) (bool, error) {
	return false, errors.New("findpassword: captcha unavailable")
}

// unconfiguredSender is the nil-sender fallback: fail-closed per channel — a
// code that was never actually sent must not report success.
type unconfiguredSender struct{}

func (unconfiguredSender) EnqueueCode(channel, _ string) error {
	if channel == ChannelEmail {
		return ErrMailNotConfigured
	}
	return ErrSmsNotConfigured
}

// rejectVerifier is the nil-code-verifier fallback: every code is rejected
// (fail-closed — a code path must never pass without a wired verifier).
type rejectVerifier struct{}

func (rejectVerifier) VerifyCode(_, _, _ string) error {
	return errors.New("findpassword: verifier not configured")
}

// rejectInvalidator is the nil-token-invalidator fallback: every invalidation
// fails, so a reset that could not revoke tokens never reports success.
type rejectInvalidator struct{}

func (rejectInvalidator) InvalidateAllTokens(_ context.Context, _ uint32) error {
	return errNotConfigured
}

// testHasher is the default password hasher for the pure package: a
// deterministic sha256 marker so the slice stays dependency-free and tests
// stay fast. It is NOT for production — the GORM adapter must inject a bcrypt
// hasher (v11 password_hash(..., PASSWORD_DEFAULT), e.g. utils.BcryptHash).
type testHasher struct{}

func (testHasher) Hash(password string) string {
	sum := sha256.Sum256([]byte(password))
	return "$test$sha256$" + hex.EncodeToString(sum[:])
}
