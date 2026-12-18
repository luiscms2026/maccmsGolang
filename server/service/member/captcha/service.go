package captcha

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"time"
)

// Key prefixes are fixed runtime-signal keys (v11 CaptchaService::CACHE_KEY_PREFIX
// and VerifyChallengeService::CACHE_KEY_PREFIX). They are not routed through the
// content-domain CacheKey scheme: their life is "one challenge / one token TTL".
// The project/environment/site prefix is applied by the Store adapter (the
// integrator's go-redis wrapper), exactly like the search/guard package.
const (
	captchaKeyPrefix = "captcha:"
	passKeyPrefix    = "verify:pass:"
)

// Service implements the captcha generate/verify/issue/check slice. It owns no
// in-memory state that must outlive a request: config is read per call and the
// answers/tokens live in the injected Store.
type Service struct {
	store  Store
	config ConfigProvider
	random io.Reader
}

// Option configures a Service.
type Option func(*Service)

// WithRand overrides the randomness source (captcha_id, code and token bytes).
// Tests inject a deterministic reader; production uses crypto/rand.Reader.
func WithRand(r io.Reader) Option {
	return func(s *Service) { s.random = r }
}

// New returns a Service backed by the given store. Nil dependencies fall back
// safely: a nil config provider yields the factory-default config (the captcha
// service has no enable switch), a nil store fails every operation (fail-closed
// — ErrCaptchaServiceUnavailable), and a nil randomness source uses
// crypto/rand.Reader.
func New(store Store, config ConfigProvider, opts ...Option) *Service {
	s := &Service{
		store:  store,
		config: config,
		random: rand.Reader,
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.config == nil {
		s.config = func() Config { return Config{} }
	}
	if s.store == nil {
		s.store = nilStore{}
	}
	if s.random == nil {
		s.random = rand.Reader
	}
	return s
}

// Generate mints a one-time graphic challenge: a random 16-byte captcha_id
// (32 hex chars), a random code drawn from the configured character set, the
// answer hash stored under captcha:<id> with ttl_seconds, and a rendered PNG
// data URI. Any store write failure is fail-closed:
// ErrCaptchaServiceUnavailable (HTTP 503), never a silent success.
func (s *Service) Generate(ctx context.Context) (Challenge, error) {
	cfg := normalizeConfig(s.config())

	idBytes, err := readFull(s.random, 16)
	if err != nil {
		return Challenge{}, err
	}
	id := hex.EncodeToString(idBytes)

	code, err := s.randomCode(cfg.CodeSet, cfg.Length)
	if err != nil {
		return Challenge{}, err
	}

	if err := s.store.Set(ctx, captchaKey(id), hashAnswer(code), time.Duration(cfg.TTLSeconds)*time.Second); err != nil {
		return Challenge{}, ErrCaptchaServiceUnavailable
	}

	pngBytes, err := renderPNG(code, cfg.FontSize, cfg.UseNoise, cfg.UseCurve, s.random)
	if err != nil {
		return Challenge{}, err
	}

	return Challenge{
		CaptchaID: id,
		Image:     "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
	}, nil
}

// Verify performs the one-time answer check (v11 CaptchaService::verify): it
// atomically reads and deletes the stored answer hash (GETDEL), so a captcha is
// consumed the moment it is read regardless of the result. An empty id, an
// absent/expired/already-consumed id and a wrong answer all report (false, nil)
// — "wrong code" is not a service fault. A store failure reports
// ErrCaptchaServiceUnavailable (fail-closed). The comparison is case-insensitive
// (uppercase before hashing) and constant-time.
func (s *Service) Verify(ctx context.Context, id, code string) (bool, error) {
	if id == "" {
		return false, nil
	}

	stored, found, err := s.store.GetDel(ctx, captchaKey(id))
	if err != nil {
		return false, ErrCaptchaServiceUnavailable
	}
	if !found {
		return false, nil
	}

	return hashEquals(stored, hashAnswer(code)), nil
}

// Issue verifies a challenge and, on success, mints a reusable pass token for
// the given captcha-wall domain (v11 VerifyChallengeService::issue). A wrong or
// expired answer is ErrCaptchaInvalid (HTTP 422); an unknown type is
// ErrValidationFailed (HTTP 422); a store failure is ErrCaptchaServiceUnavailable
// (HTTP 503). The returned token is reusable within its TTL (Check does not
// consume it).
func (s *Service) Issue(ctx context.Context, typ, captchaID, captchaCode string) (PassToken, error) {
	if !IsValidType(typ) {
		return PassToken{}, ErrValidationFailed
	}

	ok, err := s.Verify(ctx, captchaID, captchaCode)
	if err != nil {
		return PassToken{}, err
	}
	if !ok {
		return PassToken{}, ErrCaptchaInvalid
	}

	cfg := normalizeConfig(s.config())

	tokenBytes, err := readFull(s.random, 32)
	if err != nil {
		return PassToken{}, err
	}
	token := hex.EncodeToString(tokenBytes)

	if err := s.store.Set(ctx, passKey(typ, token), "1", time.Duration(cfg.PassTokenTTLSeconds)*time.Second); err != nil {
		return PassToken{}, ErrCaptchaServiceUnavailable
	}

	return PassToken{Token: token, ExpiresIn: cfg.PassTokenTTLSeconds}, nil
}

// Check reports whether token is currently a valid pass token for the domain
// (v11 VerifyChallengeService::check). It does not consume the token (reusable
// within its TTL). An empty token, an unknown domain and a Valkey outage all
// report false — the caller keeps its own gate closed (e.g.
// search_verification_required 403), never a captcha service error.
func (s *Service) Check(ctx context.Context, typ, token string) bool {
	if token == "" {
		return false
	}
	_, found, err := s.store.Get(ctx, passKey(typ, token))
	if err != nil {
		return false
	}
	return found
}

// randomCode draws length characters from codeSet using rejection sampling so
// the index distribution is uniform even when len(codeSet) does not divide 256
// (v11 uses random_int(0, strlen-1), which is unbiased).
func (s *Service) randomCode(codeSet string, length int) (string, error) {
	var sb strings.Builder
	sb.Grow(length)
	for i := 0; i < length; i++ {
		idx, err := randomIndex(s.random, len(codeSet))
		if err != nil {
			return "", err
		}
		sb.WriteByte(codeSet[idx])
	}
	return sb.String(), nil
}

// randomIndex returns a uniformly-distributed index in [0,n) via rejection
// sampling over single bytes (avoiding the modulo bias of a naive v%n). It
// consumes exactly one byte per accepted sample.
func randomIndex(r io.Reader, n int) (int, error) {
	if n <= 1 {
		return 0, nil
	}
	limit := 256 - 256%n
	var b [1]byte
	for {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, err
		}
		if int(b[0]) < limit {
			return int(b[0]) % n, nil
		}
	}
}

// readFull reads exactly n bytes from r, matching crypto/rand's failure mode:
// a short read is an error (a broken randomness source must not yield a
// predictable challenge).
func readFull(r io.Reader, n int) ([]byte, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// captchaKey builds the challenge answer key: captcha:<captcha_id>.
func captchaKey(id string) string {
	return captchaKeyPrefix + id
}

// passKey builds the pass-token key: verify:pass:<type>:<sha256(token)>,
// matching v11 VerifyChallengeService::cacheKey.
func passKey(typ, token string) string {
	return passKeyPrefix + typ + ":" + sha256Hex(token)
}

// hashAnswer mirrors v11 CaptchaService::hashAnswer: the uppercase, PHP-trimmed
// code hashed with sha256 (hex digest). Because the stored value is a raw hex
// string, the Go Store has no PHP serialize() wrapping to undo.
func hashAnswer(code string) string {
	return sha256Hex(strings.ToUpper(trimPHP(code)))
}

// sha256Hex returns the lowercase hex SHA-256 digest, mirroring PHP hash().
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// hashEquals is a constant-time comparison of two answer digests (both always
// 64 hex chars when produced by hashAnswer). It mirrors PHP hash_equals.
func hashEquals(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// phpTrimChars is PHP trim()'s default character list, matching v11's
// CaptchaService::hashAnswer trim($code).
const phpTrimChars = " \t\n\r\x00\x0B"

func trimPHP(s string) string { return strings.Trim(s, phpTrimChars) }

// normalizeConfig re-applies the factory defaults for zero/empty/out-of-range
// values, mirroring v11 ConfigService::get('captcha') which always returns
// defaults and schema-validated values. It does not clamp upper bounds: the
// ConfigProvider supplies schema-validated values (v11 trusts them on read).
func normalizeConfig(cfg Config) Config {
	if cfg.CodeSet == "" {
		cfg.CodeSet = DefaultCodeSet
	}
	if cfg.Length < 1 {
		cfg.Length = DefaultLength
	}
	if cfg.FontSize < 8 {
		cfg.FontSize = DefaultFontSize
	}
	if cfg.TTLSeconds <= 0 {
		cfg.TTLSeconds = DefaultTTLSeconds
	}
	if cfg.PassTokenTTLSeconds <= 0 {
		cfg.PassTokenTTLSeconds = DefaultPassTokenTTLSeconds
	}
	return cfg
}

// errNotConfigured is returned by the nil-store fallback so a misconfigured
// Service never silently succeeds.
var errNotConfigured = errors.New("captcha: store not configured")

// nilStore is the nil-store fallback: every operation fails, so generate/verify/
// issue report ErrCaptchaServiceUnavailable and Check reports false.
type nilStore struct{}

func (nilStore) Set(context.Context, string, string, time.Duration) error {
	return errNotConfigured
}
func (nilStore) GetDel(context.Context, string) (string, bool, error) {
	return "", false, errNotConfigured
}
func (nilStore) Get(context.Context, string) (string, bool, error) {
	return "", false, errNotConfigured
}
