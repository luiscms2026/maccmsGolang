// Package auth implements the D08 「登录/签发/解析/登出」 slice of the member
// authentication path (v11 UserAuthService::loginReturningUser / issueToken /
// findUserByToken / logout / invalidateAllTokens,
// app/common/service/UserAuthService.php:841, :1200, :1252, :1029, :1049).
//
// It owns exactly the credential-token lifecycle for station members:
//
//   - 登录 (loginReturningUser): captcha gate (config.user.login_verify), then
//     the name lookup, then a timing-safe password verification — when the
//     account does not exist the verification still runs against a fixed
//     dummy bcrypt hash, and the legacy v10 md5 path also runs one dummy
//     password_verify internally (LegacyPasswordVerifier) so the three paths
//     (bcrypt / nonexistent / legacy) cost the same one bcrypt operation and
//     the response time does not reveal whether the account exists. The
//     password is checked before the status gate and every failure collapses
//     into the single invalid_credentials error — account state is never
//     leaked. Only status===1 passes (the three-state rule that also blocks
//     pending 0 and banned 2). On success it issues a 64-hex token and writes
//     it to the token store, and a legacy v10 md5 password that verified is
//     immediately rewritten to bcrypt (password_hash(PASSWORD_DEFAULT)) once.
//   - 解析 (ResolveUser): findUserByToken — token store lookup, then the
//     three-state re-check that status is still exactly 1, with sliding TTL
//     renewal. An invalid/expired token, an absent user and a pending/banned
//     user all resolve to nil with no error (the HTTP adapter maps nil to
//     unauthenticated:401); only a store failure returns an error.
//   - 登出 (Logout): removes exactly this token (and its reverse-index entry),
//     leaving other devices signed in. An already-invalid token is a silent
//     no-op (v11 logout returns void and never throws).
//   - InvalidateAllTokens: revokes every live token of a member in one shot
//     (v11 change-password/ban side effect).
//
// Out of scope for this slice (separate owners): the strict_rate_limit / v10
// fixed-window login limiter (the auth rate-limit slice) and access-log writes
// — those are the integrator's concern and are deliberately not performed
// here. The email-form login-name lookup (matchEmail, v10 User::login) and the
// login-stat write-back (writeMemberLoginStats) are performed here; the ip
// parameter feeds the login_ip write-back.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// Account status values of a member (v11 user.status, tinyint unsigned). They
// match the values used by the sibling member slices.
const (
	StatusPending uint8 = 0 // 待激活
	StatusActive  uint8 = 1 // 正常
	StatusBanned  uint8 = 2 // 封禁
)

// Token shape and lifetime (v11 UserAuthService::TOKEN_TTL = 7200 seconds; the
// token is bin2hex(random_bytes(32)), i.e. 64 lowercase hex characters).
const (
	TokenLen   = 64
	TokenTTL   = 7200
	tokenBytes = 32
)

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings (reference/raw/errors.tsv) so the HTTP adapter can map them 1:1.
const (
	CodeInvalidCredentials        = "invalid_credentials"
	CodeCaptchaInvalid            = "captcha_invalid"
	CodeCaptchaServiceUnavailable = "captcha_service_unavailable"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes. A nil User from
// ResolveUser is not an error: the HTTP adapter maps (nil, nil) to
// unauthenticated:401, mirroring findUserByToken's null return.
var (
	ErrInvalidCredentials        = errors.New("member/auth: invalid_credentials")
	ErrCaptchaInvalid            = errors.New("member/auth: captcha_invalid")
	ErrCaptchaServiceUnavailable = errors.New("member/auth: captcha_service_unavailable")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		return CodeInvalidCredentials
	case errors.Is(err, ErrCaptchaInvalid):
		return CodeCaptchaInvalid
	case errors.Is(err, ErrCaptchaServiceUnavailable):
		return CodeCaptchaServiceUnavailable
	default:
		return ""
	}
}

// User is the minimal member view this slice needs: identity, the stored
// password hash (bcrypt or a v10 legacy md5 form), and the account status. A
// GORM adapter maps `user` table rows onto it.
type User struct {
	ID       uint32
	Name     string
	Password string
	Status   uint8
	// Email is the member's email address. It is populated by the adapters so
	// the email-form login-name lookup (matchEmail) can resolve a member by
	// email; it is otherwise informational on the login envelope.
	Email string
}

// LoginOut is the result of a successful credential login (v11
// loginReturningUser's token + expires_in + user envelope).
type LoginOut struct {
	Token     string
	ExpiresIn int
	User      *User
}

// Config is the resolved `user` scope for one login request, read fresh per
// call. The zero value has LoginVerify=false (the v11 default), so a nil
// provider never requires a captcha.
type Config struct {
	// LoginVerify is user.login_verify: when true the captcha_id/captcha_code
	// pair must verify before the account is looked up.
	LoginVerify bool
}

// ConfigProvider returns the resolved `user` config for one request,
// mirroring ConfigService::get('user') read fresh per call. A nil provider
// yields the zero Config (no captcha).
type ConfigProvider func() Config

// Captcha is the injected graphic-captcha verifier (v11 CaptchaService::verify).
// A non-nil error means the captcha backend is unavailable, mapped to
// ErrCaptchaServiceUnavailable; ok=false means a wrong/missing answer, mapped
// to ErrCaptchaInvalid.
type Captcha interface {
	Verify(id, code string) (bool, error)
}

// PasswordHasher produces the stored bcrypt hash used when a legacy v10 md5
// password is rewritten (v11 password_hash($password, PASSWORD_DEFAULT)). The
// default hasher uses bcrypt.DefaultCost; a production adapter may inject its
// own bcrypt implementation.
type PasswordHasher interface {
	Hash(password string) string
}

// Store is the member persistence boundary (the `user` table). A GORM adapter
// implements it in production; MemoryStore backs tests and local development.
type Store interface {
	// FindByName returns the member whose name matches under the table's
	// utf8mb4_0900_ai_ci collation (case/accent-insensitive), or nil when no
	// such member exists. The service passes the already-trimmed name.
	FindByName(ctx context.Context, name string) (*User, error)

	// FindByEmail returns the active (status===1) member with the given email
	// address, or nil when none exists. email is not unique in v11, so the
	// active account with the smallest id wins (the email lookup filters
	// status inside the query). The comparison is collation-insensitive.
	FindByEmail(ctx context.Context, email string) (*User, error)

	// FindByID returns the member with the given id, or nil when absent. It is
	// deliberately unfiltered: a pending (0) or banned (2) member is still
	// returned with its three-state status so ResolveUser can reject it.
	FindByID(ctx context.Context, id uint32) (*User, error)

	// RewritePassword replaces the member's password column (legacy v10 md5 ->
	// bcrypt after a successful legacy login).
	RewritePassword(ctx context.Context, id uint32, hash string) error

	// WriteMemberLoginStats writes back the login statistics after a
	// successful credential login (v11 writeMemberLoginStats): login_count
	// increments by one, last_login_at/ip receive the previous login_at/ip and
	// login_at/ip receive this login's timestamp and ip.
	WriteMemberLoginStats(ctx context.Context, id uint32, ip string) error
}

// TokenStore is the token persistence boundary (v11 Valkey auth:user:* keys:
// `auth:user:<sha256(token)>` -> user_id, TTL 7200, plus the reverse index
// `auth:user:idx:<user_id>` set). The production adapter applies the sha256
// key derivation, TTL and sliding renewal; MemoryTokenStore models the same
// behavior in-process for tests.
type TokenStore interface {
	// Set stores userID under the token with the token TTL.
	Set(ctx context.Context, token string, userID uint32) error
	// Get returns the userID stored for token. ok is false when the token is
	// absent or expired.
	Get(ctx context.Context, token string) (userID uint32, ok bool, err error)
	// Delete removes a single token key. Deleting an absent token is a no-op.
	Delete(ctx context.Context, token string) error
	// AddToIndex registers token in the user's reverse-index set.
	AddToIndex(ctx context.Context, userID uint32, token string) error
	// RemoveFromIndex removes token from the user's reverse-index set.
	RemoveFromIndex(ctx context.Context, userID uint32, token string) error
	// RevokeAll removes every live token of the user (and the index itself),
	// returning the number of tokens removed (v11 invalidateAllTokens).
	RevokeAll(ctx context.Context, userID uint32) (int64, error)
	// Touch performs the sliding TTL renewal for token and the user's index
	// after a successful resolve (v11 findUserByToken's EXPIRE calls). It must
	// be a no-op for an absent token.
	Touch(ctx context.Context, token string, userID uint32) error
}

// Service implements the D08 auth slice: Login (loginReturningUser), ResolveUser
// (findUserByToken), Logout and InvalidateAllTokens.
type Service struct {
	store   Store
	tokens  TokenStore
	config  ConfigProvider
	captcha Captcha
	hasher  PasswordHasher
}

// Deps bundles the injectable dependencies. Any nil dependency falls back to a
// fail-closed/no-op default: a nil captcha reports unavailable, a nil hasher
// uses bcrypt.DefaultCost. A nil token store fails every write and returns
// absent on reads.
type Deps struct {
	Captcha Captcha
	Hasher  PasswordHasher
}

// New returns a Service backed by the given store and token store. A nil
// config disables the captcha gate (zero Config has LoginVerify=false).
func New(store Store, tokens TokenStore, config ConfigProvider, deps Deps) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if deps.Captcha == nil {
		deps.Captcha = unavailableCaptcha{}
	}
	if deps.Hasher == nil {
		deps.Hasher = bcryptHasher{}
	}
	return &Service{
		store:   store,
		tokens:  tokens,
		config:  config,
		captcha: deps.Captcha,
		hasher:  deps.Hasher,
	}
}

// Login mirrors v11 loginReturningUser in order: captcha gate (login_verify),
// name trim, account lookup, timing-safe password verification (dummy hash
// when the account does not exist), then the three-state status gate, the
// legacy-rewrite and finally token issuance. Every credential failure — a
// nonexistent account, a wrong password and a pending/banned status — returns
// ErrInvalidCredentials, so account state is never leaked.
func (s *Service) Login(ctx context.Context, name, password, ip string, captchaID, captchaCode *string) (LoginOut, error) {
	if err := s.assertCaptchaIfRequired(captchaID, captchaCode); err != nil {
		return LoginOut{}, err
	}

	normalized := strings.Trim(name, phpTrimChars)

	// issue #617: an email-form login name resolves by email (matchEmail, v10
	// User::login); otherwise by the uk_name index. The email branch selects
	// status===1 inside the query (email is not unique — the active account
	// with the smallest id wins), while the name branch leaves status to the
	// three-state gate below.
	user, err := s.lookupUser(ctx, normalized)
	if err != nil {
		return LoginOut{}, err
	}

	// Timing-safe: always run one bcrypt verify — against the real hash when
	// the account exists, against the fixed dummy hash when it does not. The
	// legacy md5 path runs its own dummy bcrypt inside LegacyPasswordVerifier.
	hashToVerify := dummyHash
	if user != nil {
		hashToVerify = user.Password
	}
	isLegacy := user != nil && (LegacyPasswordVerifier{}).NeedsRehash(hashToVerify)
	passwordValid := (LegacyPasswordVerifier{}).Verify(password, hashToVerify)

	// Three-state rule: status must be exactly 1 (blocks pending 0 and banned
	// 2). Password is checked first, and all failures collapse into one error.
	if user == nil || !passwordValid || user.Status != StatusActive {
		return LoginOut{}, ErrInvalidCredentials
	}

	// Legacy v10 md5 verified: rewrite to bcrypt exactly once (a successful
	// rewrite is not a password-change event — no token invalidation).
	if isLegacy {
		hash := s.hasher.Hash(password)
		if hash == "" {
			return LoginOut{}, errors.New("member/auth: password hash failed")
		}
		if err := s.store.RewritePassword(ctx, user.ID, hash); err != nil {
			return LoginOut{}, err
		}
	}

	// issue #2044: write back the login statistics after the password/status
	// gate passes and before the token is issued (v11 writeMemberLoginStats).
	// A failed, pending or banned login never reaches this point. A store error
	// here fails the login (this slice's fail-closed store-error handling; v11's
	// writeMemberLoginStats is void and would swallow the same failure).
	if err := s.store.WriteMemberLoginStats(ctx, user.ID, ip); err != nil {
		return LoginOut{}, err
	}

	token, err := newToken()
	if err != nil {
		return LoginOut{}, err
	}
	if err := s.tokens.Set(ctx, token, user.ID); err != nil {
		return LoginOut{}, err
	}
	if err := s.tokens.AddToIndex(ctx, user.ID, token); err != nil {
		_ = s.tokens.Delete(ctx, token)
		return LoginOut{}, err
	}

	return LoginOut{Token: token, ExpiresIn: TokenTTL, User: user}, nil
}

// lookupUser resolves the login name to a member: an email-form name matches
// by email (matchEmail), everything else by name.
func (s *Service) lookupUser(ctx context.Context, name string) (*User, error) {
	if isEmailLoginName(name) {
		return s.store.FindByEmail(ctx, name)
	}
	return s.store.FindByName(ctx, name)
}

// ResolveUser mirrors v11 findUserByToken: token store lookup, then the
// three-state re-check that status is still exactly 1, with sliding TTL
// renewal. An invalid/expired token, an absent user and a pending/banned user
// all resolve to (nil, nil) — the HTTP adapter maps that to unauthenticated.
// Only a store failure returns an error.
func (s *Service) ResolveUser(ctx context.Context, token string) (*User, error) {
	if token == "" {
		return nil, nil
	}

	userID, ok, err := s.tokens.Get(ctx, token)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}

	user, err := s.store.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	// Three-state: only status===1 keeps a live session — a member banned
	// (1->2) or deactivated while holding a token is rejected on the next use.
	if user == nil || user.Status != StatusActive {
		return nil, nil
	}

	if err := s.tokens.Touch(ctx, token, userID); err != nil {
		return nil, err
	}

	return user, nil
}

// Logout mirrors v11 logout: remove exactly this token (and its reverse-index
// entry), leaving other devices signed in. An already-invalid or expired token
// is a silent no-op (nil error), matching v11's void return; only a store
// failure is propagated.
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}

	userID, ok, err := s.tokens.Get(ctx, token)
	if err != nil {
		return err
	}
	if err := s.tokens.Delete(ctx, token); err != nil {
		return err
	}
	if ok {
		return s.tokens.RemoveFromIndex(ctx, userID, token)
	}
	return nil
}

// InvalidateAllTokens mirrors v11 invalidateAllTokens: revoke every live token
// of the member in one shot (the change-password/ban side effect). It returns
// the number of tokens removed; an id with no live tokens removes nothing.
func (s *Service) InvalidateAllTokens(ctx context.Context, userID uint32) error {
	_, err := s.tokens.RevokeAll(ctx, userID)
	return err
}

// assertCaptchaIfRequired mirrors v11 assertCaptchaIfRequired for login_verify:
// off -> pass through; on -> both fields non-empty and verifier ok, else
// captcha_invalid / captcha_service_unavailable.
func (s *Service) assertCaptchaIfRequired(captchaID, captchaCode *string) error {
	if !s.config().LoginVerify {
		return nil
	}
	if captchaID == nil || *captchaID == "" || captchaCode == nil || *captchaCode == "" {
		return ErrCaptchaInvalid
	}
	ok, err := s.captcha.Verify(*captchaID, *captchaCode)
	if err != nil {
		return ErrCaptchaServiceUnavailable
	}
	if !ok {
		return ErrCaptchaInvalid
	}
	return nil
}

// newToken returns a fresh 64-character lowercase-hex token (v11
// bin2hex(random_bytes(32))).
func newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// phpTrimChars is PHP trim()'s default character list (space, \t, \n, \r,
// NUL, \v), used to normalize a submitted login name exactly as v11 does.
const phpTrimChars = " \t\n\r\x00\x0B"

// emailLoginNameRe mirrors v11 UserAuthService::V10_EMAIL_LOGIN_PATTERN
// (app/common/service/UserAuthService.php:97): the unanchored PCRE
// `\w+([-+.]\w+)*@\w+([-.]\w+)*\.\w+([-.]\w+)*`. Go's `\w` is the ASCII
// [0-9A-Za-z_] set like PHP's non-/u PCRE `\w`, and MatchString reproduces
// preg_match(...)===1 (a match anywhere in the string).
var emailLoginNameRe = regexp.MustCompile(`\w+([-+.]\w+)*@\w+([-.]\w+)*\.\w+([-.]\w+)*`)

// isEmailLoginName reports whether name contains an email-form login name.
func isEmailLoginName(name string) bool {
	return emailLoginNameRe.MatchString(name)
}

// unavailableCaptcha is the nil-captcha fallback: always unavailable (v11
// Valkey captcha backend is fail-closed).
type unavailableCaptcha struct{}

func (unavailableCaptcha) Verify(_, _ string) (bool, error) {
	return false, errors.New("member/auth: captcha unavailable")
}

// bcryptHasher is the default production hasher for legacy-password rewrite: a
// real bcrypt hash at bcrypt.DefaultCost (v11 password_hash(..., PASSWORD_DEFAULT)).
// The PasswordHasher interface cannot return an error, so hash failures yield
// "" which Login rejects before touching the stored row.
type bcryptHasher struct{}

func (bcryptHasher) Hash(password string) string {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return ""
	}
	return string(h)
}
