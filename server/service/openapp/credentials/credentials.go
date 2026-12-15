// Package credentials implements the D17 「开放应用凭据」 backend slice of
// OpenAppService (v11 app/common/service/openapi/OpenAppService.php): the
// third-party app credential CRUD — List/Create/Detail/Update/UpdateStatus/
// ResetSecret/Delete — plus the cache-backed auth view GetEffective that the
// 15B signature middleware consumes.
//
// Semantics mirror v11:
//
//   - open_app is keyed by PK `id` with a UK on `app_key`; delete is a hard
//     delete (no soft delete). status is exactly 0 (disabled) / 1 (enabled).
//   - app_key is 16 random bytes hex-encoded (32 chars); app_secret is 32
//     random bytes hex-encoded (64 chars). The plaintext secret appears in a
//     response exactly once — Create and ResetSecret only — and is masked with
//     SecretMask on every read path.
//   - v11 差异 (Go-side improvement, spec 17-open.md §B): the secret is not
//     persisted in plaintext. The service protects it through an injected
//     SecretProtector before it ever reaches the Store, so "at rest" storage
//     holds only a reversible protected representation (v11 §H1: the
//     representation must stay reversible or signature verification breaks).
//   - write operations (Update/UpdateStatus/ResetSecret/Delete) run inside a
//     DeadlockRetry + transaction + SELECT ... FOR UPDATE owned by the Store
//     adapter, and after commit the service precisely invalidates the
//     credential cache for that id (v11 取舍 7, GetEffective 精确失效).
//
// The package is self-contained: persistence is expressed through the Store
// interface, the credential cache through Cache, randomness through
// RandomSource and secret protection through SecretProtector. A GORM adapter
// (gorm.go) and a MemoryStore (store.go) back integration and tests; no MySQL,
// Valkey or network is touched by this package's logic.
package credentials

import (
	"errors"
	"unicode"
	"unicode/utf8"
)

// open_app.status states (v11 OpenAppService::STATUS_*).
const (
	StatusDisabled int8 = 0
	StatusEnabled  int8 = 1
)

// OpenApp scope whitelist (v11 OpenAppScope). scope is a JSON array of these
// strings; anything not listed here is rejected with validation_failed.
const (
	// ScopeContentRead is the read-only content retrieval scope and the default
	// for a newly created app (v11 取舍 6: least privilege by default).
	ScopeContentRead = "content:read"
	// ScopeContentIngest is the write (ingest) scope, granted only when the
	// operator explicitly selects it.
	ScopeContentIngest = "content:ingest"
)

// Field/behaviour bounds mirroring v11 OpenAppService constants.
const (
	// NameMaxLength is the rune cap on open_app.name (v11 NAME_MAX_LENGTH).
	NameMaxLength = 80
	// RemarkMaxLength is the rune cap on open_app.remark (v11 REMARK_MAX_LENGTH).
	RemarkMaxLength = 255
	// AppKeyBytes is the app_key byte length (v11 generateAppKey: 16 bytes).
	AppKeyBytes = 16
	// AppSecretBytes is the app_secret byte length (v11 generateSecret: 32 bytes).
	AppSecretBytes = 32
	// AppKeyRetryLimit is the app_key unique-conflict retry ceiling (v11
	// APP_KEY_RETRY_LIMIT). Exhausting it yields internal_error.
	AppKeyRetryLimit = 5
	// DefaultDailyQuota is the daily_quota applied when Create omits it (v11
	// default 10000). daily_quota<=0 means unlimited.
	DefaultDailyQuota = 10000
)

// SecretMask is the fixed placeholder returned for a non-empty app_secret on
// every read path (v11 SecretMask::MASK). It is a constant-length string that
// never leaks the original value length.
const SecretMask = "********"

// allScopes is the whitelist in registry order (v11 OpenAppScope::ALL).
var allScopes = []string{ScopeContentRead, ScopeContentIngest}

// defaultScopes is the least-privilege default for Create (v11
// OpenAppScope::DEFAULT_SCOPES).
var defaultScopes = []string{ScopeContentRead}

// IsKnownScope reports whether s is a registered open_app scope.
func IsKnownScope(s string) bool {
	for _, k := range allScopes {
		if k == s {
			return true
		}
	}
	return false
}

// AllScopes returns a defensive copy of the registered scopes.
func AllScopes() []string {
	return append([]string(nil), allScopes...)
}

// OpenApp is the admin-facing app credential view. AppSecret is SecretMask on
// every read path (Detail/List/Update/UpdateStatus); only Create and
// ResetSecret return an OpenApp whose AppSecret holds the one-shot plaintext.
// The Store never sees or returns plaintext — its Row carries the protected
// representation instead.
type OpenApp struct {
	ID           uint64
	Name         string
	AppKey       string // 32 hex chars (16 bytes)
	AppSecret    string // SecretMask on read; plaintext only in Create/ResetSecret
	Status       int8   // StatusDisabled (0) or StatusEnabled (1)
	Scope        []string
	DailyQuota   int
	Remark       string
	LastCalledAt *string // nullable Y-m-d H:i:s; nil = never called
	CreatedAt    string  // Y-m-d H:i:s
	UpdatedAt    string  // Y-m-d H:i:s
}

// EffectiveCredential is the auth-facing view returned by GetEffective for the
// 15B signature middleware (v11 getEffective: id/status/scope/daily_quota).
// It deliberately omits app_secret so the plaintext never enters the shared
// credential cache.
type EffectiveCredential struct {
	ID         uint64
	Status     int8
	Scope      []string
	DailyQuota int
}

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrValidationFailed mirrors v11 validation_failed (422): unknown/illegal
	// field, invalid scope, status, quota, or a name/remark with disallowed
	// characters or over the length cap.
	ErrValidationFailed = errors.New("openapp: validation_failed")
	// ErrNotFound mirrors v11 not_found (404): the app id does not exist.
	ErrNotFound = errors.New("openapp: not_found")
	// ErrInternal mirrors v11 internal_error (500): Create exhausted the
	// app_key unique-conflict retry limit (should never happen with a 128-bit
	// random key).
	ErrInternal = errors.New("openapp: internal_error")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return "validation_failed"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrInternal):
		return "internal_error"
	default:
		return ""
	}
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for
// single-line fields: ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode
// line/paragraph separators U+2028/U+2029, and every Unicode Cf format
// character except ZWNJ (U+200C), ZWJ (U+200D) and soft hyphen (U+00AD).
// open_app.name/remark are single-line display strings, so the strict form is
// used (no multiline/format exceptions).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// runeLen is utf8.RuneCountInString, aliased for readability of mb_strlen
// semantics.
func runeLen(s string) int { return utf8.RuneCountInString(s) }
