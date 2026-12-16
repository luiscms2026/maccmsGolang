// Package auth implements the D17 「对外 OpenAPI 签名鉴权中间件」 slice:
// OpenApiAuthMiddleware.Handle, the five fixed-order checks that gate every
// /openapi/v1/ endpoint that requires an application credential (17-open.md
// §A2/§C/§G2-§G3; v11 app/common/middleware/OpenApiAuthMiddleware.php).
//
// The five checks run in a fixed order and the first failure short-circuits
// (any failure is rejected immediately, later checks never run):
//
//  1. request-header presence (X-App-Key/X-Timestamp/X-Nonce/X-Signature)
//  2. app lookup by app_key (unknown app_key collapses to signature-invalid)
//  3. HMAC-SHA256 signature verification (reusing service/openapi/signature)
//  4. timestamp window (±300s, bidirectional, via nonce.TimeWindow)
//  5. nonce one-time consumption (reusing service/openapi/nonce, TTL 600s)
//  6. enabled/disabled status
//  7. scope membership
//
// Each failure returns one of five machine codes; the first three are 401 and
// the last two are 403 (reference/raw/errors.tsv:193-197 →
// ErrorCode.php:646/651/655/659/661). An unregistered app_key and a
// mis-computed signature deliberately return the same code
// (open_app_signature_invalid) so the error does not leak whether an app_key
// exists (v11 OpenApiAuthMiddleware.php:88-93, same invalid_credentials stance
// as the login flow).
//
// This slice is deliberately dependency-light and testable without MySQL or
// Valkey. It reuses the already-implemented pure slices:
//
//   - service/openapi/signature for query canonicalization, string-to-sign
//     assembly and constant-time HMAC verification;
//   - service/openapi/nonce for the atomic nonce guard (SET NX EX, TTL 600s)
//     and the nonce.TTL >= 2×nonce.TimeWindow invariant;
//   - service/openapp/credentials.SecretProtector.Reveal to turn the protected
//     at-rest secret (v11 差异 §B: 受保护存储) back into the plaintext the
//     HMAC needs. The plaintext never enters the credential cache or any view
//     outside this one call.
//
// The app persistence boundary is self-built: Store.FindByAppKey returns the
// (id, protectedSecret, status, scope) tuple this middleware needs, so the
// signature check and the status/scope checks share one lookup (unlike v11,
// which reads app_secret directly and then getEffective via the cache — the
// Go side keeps the secret protected, so the single row read must carry the
// protected secret too). The concrete GORM adapter and HTTP route mounting are
// the integrator's serial wiring, out of scope for this slice (组件不等于整站).
package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/nonce"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/signature"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
)

// Machine codes, mirroring reference/raw/errors.tsv:193-197 (ErrorCode.php
// 646/651/655/659/661). The nonce code is re-exported from the nonce slice so
// there is exactly one string literal for it.
const (
	CodeSignatureInvalid = "open_app_signature_invalid"
	CodeTimestampExpired = "open_app_timestamp_expired"
	CodeNonceReplayed    = nonce.CodeNonceReplayed // "open_app_nonce_replayed"
	CodeDisabled         = "open_app_disabled"
	CodeScopeDenied      = "open_app_scope_denied"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code/HTTPStatus map them back to their v11 machine codes and HTTP
// statuses. The nonce replay error is reused from the nonce slice rather than
// re-declared, so a single sentinel drives both packages.
var (
	// ErrSignatureInvalid covers check 1 (missing header), 2 (unknown app_key)
	// and 3 (bad signature). Unknown app_key and bad signature deliberately
	// share this sentinel (no existence leak).
	ErrSignatureInvalid = errors.New("openapi/auth: open_app_signature_invalid")
	// ErrTimestampExpired covers check 4 (non-digit or out-of-window timestamp).
	ErrTimestampExpired = errors.New("openapi/auth: open_app_timestamp_expired")
	// ErrDisabled covers check 6 (status != enabled).
	ErrDisabled = errors.New("openapi/auth: open_app_disabled")
	// ErrScopeDenied covers check 7 (required scope not granted).
	ErrScopeDenied = errors.New("openapi/auth: open_app_scope_denied")
	// ErrNotFound is the Store boundary's "app_key does not exist" signal. It is
	// never surfaced to the caller as-is: Handle collapses it into
	// ErrSignatureInvalid (same code as a wrong signature, no existence leak).
	ErrNotFound = errors.New("openapi/auth: app_key not found")
)

// Code maps err to its v11 machine code, or "" when err is not one of this
// package's known rejections (an infrastructure error: store/protector/nonce
// failure). It is the assertion hook for tests and the HTTP adapter.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrSignatureInvalid):
		return CodeSignatureInvalid
	case errors.Is(err, ErrTimestampExpired):
		return CodeTimestampExpired
	case errors.Is(err, nonce.ErrNonceReplayed):
		return CodeNonceReplayed
	case errors.Is(err, ErrDisabled):
		return CodeDisabled
	case errors.Is(err, ErrScopeDenied):
		return CodeScopeDenied
	default:
		return ""
	}
}

// HTTPStatus maps err to its HTTP status. The three 401 codes
// (signature/timestamp/nonce) are authentication failures; the two 403 codes
// (disabled/scope) are authorization failures (the caller proved it holds the
// secret, so the status differs). Unknown/infrastructure errors map to 500.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrSignatureInvalid),
		errors.Is(err, ErrTimestampExpired),
		errors.Is(err, nonce.ErrNonceReplayed):
		return http.StatusUnauthorized
	case errors.Is(err, ErrDisabled), errors.Is(err, ErrScopeDenied):
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

// Credential is the app auth view returned by Store.FindByAppKey: exactly the
// tuple the five checks need. ProtectedSecret is the reversible protected
// representation produced by credentials.SecretProtector (never the plaintext);
// the middleware Reveals it only for the HMAC call.
type Credential struct {
	ID              uint64
	ProtectedSecret string
	Status          int8
	Scope           []string
}

// Store is the self-built app-persistence boundary (v11: a direct
// `open_app WHERE app_key=?` row read carrying id/app_secret, plus the
// status/scope view getEffective would supply). FindByAppKey returns the row by
// app_key, or ErrNotFound when no app with that key exists. A GORM adapter (by
// the integrator) is expected to query the unique index idx_app_key; this slice
// only owns the interface and leaves the concrete adapter to serial wiring.
type Store interface {
	FindByAppKey(ctx context.Context, appKey string) (*Credential, error)
}

// NonceConsumer is the one-method view of the nonce guard this middleware needs
// (service/openapi/nonce.Guard satisfies it). Consume returns
// nonce.ErrNonceReplayed on a replayed nonce and propagates the underlying
// store error (e.g. Valkey unavailable) unchanged.
type NonceConsumer interface {
	Consume(ctx context.Context, appKey, nonce string) error
}

// Request carries the HTTP-level inputs the middleware signs over. The wiring
// layer (HTTP adapter) parses these from the raw request; this slice has no
// HTTP dependency. Method must be uppercased by Handle (v11 strtoupper); Path
// is the verbatim request path ("?"-less, leading "/" kept); RawQuery is the
// bytes after "?" without the "?"; Body is the raw request body bytes.
type Request struct {
	Method    string
	Path      string
	RawQuery  string
	Body      []byte
	AppKey    string
	Timestamp string
	Nonce     string
	Signature string
}

// Handler is the wrapped downstream operation invoked only after all five
// checks pass. Its error (or nil) is returned unchanged on success.
type Handler func(ctx context.Context) error

// OpenApiAuthMiddleware implements the five fixed-order checks (v11
// OpenApiAuthMiddleware, 17-open.md §A2/§C). Construct with New; the zero value
// is not usable.
type OpenApiAuthMiddleware struct {
	store     Store
	protector credentials.SecretProtector
	signature *signature.OpenApiSignatureService
	nonce     NonceConsumer
	now       func() time.Time
}

// Option configures an OpenApiAuthMiddleware.
type Option func(*OpenApiAuthMiddleware)

// WithClock overrides the time source (default time.Now). Tests use it to pin
// the timestamp-window boundary deterministically.
func WithClock(now func() time.Time) Option {
	return func(m *OpenApiAuthMiddleware) { m.now = now }
}

// New returns an OpenApiAuthMiddleware over the given dependencies. store and
// protector are required (nil panics on first use); a nil signature falls back
// to signature.New() and a nil nonce is a programming error (replay protection
// is mandatory, never silently dropped).
func New(store Store, protector credentials.SecretProtector, sig *signature.OpenApiSignatureService, nonceConsumer NonceConsumer, opts ...Option) *OpenApiAuthMiddleware {
	if sig == nil {
		sig = signature.New()
	}
	m := &OpenApiAuthMiddleware{
		store:     store,
		protector: protector,
		signature: sig,
		nonce:     nonceConsumer,
		now:       time.Now,
	}
	for _, o := range opts {
		o(m)
	}
	return m
}

// Handle runs the five checks in the fixed order (signature → timestamp →
// nonce → disabled → scope) and invokes next only when all pass. The first
// failure is returned immediately and later checks never run, so a request
// cannot learn anything about status/scope until it has proven it holds the
// secret, and a failure at an earlier step does not consume a nonce (observable
// side-effect ordering is part of the contract, see the tests).
func (m *OpenApiAuthMiddleware) Handle(ctx context.Context, req Request, requiredScope string, next Handler) error {
	// Check 1: header presence. A missing app_key/timestamp/nonce/signature is
	// signature-invalid before any lookup (no app_id to attribute, no leak).
	if req.AppKey == "" || req.Timestamp == "" || req.Nonce == "" || req.Signature == "" {
		return ErrSignatureInvalid
	}

	// Check 2: app lookup by app_key. Unknown app_key collapses to the same
	// code as a bad signature (no existence leak); a store failure is an
	// infrastructure error and propagates unchanged.
	cred, err := m.store.FindByAppKey(ctx, req.AppKey)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrSignatureInvalid
		}
		return err
	}

	// Check 3: signature. The protected at-rest secret is Revealed only here,
	// for the HMAC call, and never escapes the middleware.
	secret, err := m.protector.Reveal(ctx, cred.ProtectedSecret)
	if err != nil {
		return err
	}
	method := strings.ToUpper(req.Method)
	bodyHash := hashBody(req.Body)
	canonical := m.signature.CanonicalizeQuery(req.RawQuery)
	stringToSign := m.signature.BuildStringToSign(method, req.Path, canonical, bodyHash, req.Timestamp, req.Nonce)
	if !m.signature.Verify(secret, stringToSign, req.Signature) {
		return ErrSignatureInvalid
	}

	// Check 4: timestamp window (bidirectional ±300s, v11 ctype_digit then
	// |now - ts| <= TIMESTAMP_WINDOW_SECONDS). A non-decimal-integer string is
	// timestamp-expired (it can never be inside any window); a value that does
	// not fit int64 is treated the same way.
	if !isDigits(req.Timestamp) {
		return ErrTimestampExpired
	}
	ts, err := strconv.ParseInt(req.Timestamp, 10, 64)
	if err != nil {
		return ErrTimestampExpired
	}
	if diff := absDiff(m.now().Unix(), ts); diff > int64(nonce.TimeWindow/time.Second) {
		return ErrTimestampExpired
	}

	// Check 5: nonce one-time consumption (atomic SET NX EX, TTL 600s). A
	// replay returns nonce.ErrNonceReplayed; a store failure propagates.
	if err := m.nonce.Consume(ctx, req.AppKey, req.Nonce); err != nil {
		return err
	}

	// Check 6: enabled status.
	if cred.Status != credentials.StatusEnabled {
		return ErrDisabled
	}

	// Check 7: scope membership.
	if !hasScope(cred.Scope, requiredScope) {
		return ErrScopeDenied
	}

	if next == nil {
		return nil
	}
	return next(ctx)
}

// hashBody is the v11 OpenApiSignatureService::hashBody: SHA-256 of the raw
// body bytes, lowercase hex. An empty body hashes to the well-known empty
// string (e3b0c442…).
func hashBody(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// isDigits mirrors PHP ctype_digit: true only when s is non-empty and every
// byte is an ASCII decimal digit (no sign, decimal point, exponent or trailing
// garbage).
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// absDiff returns |a-b| without overflow (a, b are Unix seconds).
func absDiff(a, b int64) int64 {
	if a > b {
		return a - b
	}
	return b - a
}

// hasScope reports whether required is present in scopes (v11 in_array with
// strict comparison).
func hasScope(scopes []string, required string) bool {
	for _, s := range scopes {
		if s == required {
			return true
		}
	}
	return false
}
