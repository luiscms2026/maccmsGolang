// Package oauth implements the D08 「第三方登录（OAuth）与显式绑定/解绑」
// slice of the member domain (v11 OAuthLoginService
// app/common/service/oauth/OAuthLoginService.php, OAuthBindingService
// app/common/service/oauth/OAuthBindingService.php, plus the state-store
// contract in OAuthStateStore.php and the provider registry in
// OAuthProviderRegistry.php).
//
// It owns exactly the rules named in the task, and nothing else:
//
//   - availableProviders: only channels whose client_id AND client_secret are
//     both configured are advertised (github/gitee have no status gate;
//     qq/weixin additionally require their *_status flag), in the fixed order
//     github, gitee, qq, weixin. Never leaks any credential.
//   - authorize/callback: one-time state bound to the provider, validated on
//     every callback. A forged / expired / replayed / mismatched state all
//     collapse to oauth_state_invalid (422) without distinguishing the cause.
//   - openid uk(provider,openid) concurrent first-login: the winner commits
//     its user+binding row; the loser's INSERT hits the unique index, its
//     transaction rolls back (no orphan account) and it re-reads the winner's
//     uid and logs in to that same account. Two concurrent first-logins both
//     get a session and produce exactly one account.
//   - email conflict (v11 取舍 7): an unbound identity whose email matches an
//     existing account is never auto-merged — callback returns
//     oauth_bind_required (409), issues no token, and the user must bind
//     explicitly after logging in.
//   - explicit bind/unbind (already logged in): bind is idempotent for an
//     already-owned binding and rejects a (provider,openid) owned by another
//     account with oauth_binding_duplicate (409); unbind locks the member's
//     full binding set before deciding, so the last binding cannot be removed
//     when the account has no usable password (oauth_last_binding_protected,
//     422).
//
// It is a pure, self-contained slice: the only I/O goes through injected ports
// (Store for user/user_oauth persistence, StateStore for one-time state, a
// Driver for building the authorize URL and exchanging the code, a TokenIssuer
// for the login token, an InviteCodeAssigner for the fresh-account invite
// code, and config providers for the oauth/user scopes). Tests run against an
// in-memory store and synthetic stubs only; no database, cache, network or real
// data is involved.
//
// Out of scope for this slice (wired later by adapters / HTTP layer): the
// actual Valkey-backed state store, the per-provider drivers (Github/Gitee/Qq/
// Weixin) and the SSRF-guarded HTTP client, the auth token store (issue token /
// status gate), the invite-code generator, the site.url-derived redirect URI,
// and every HTTP endpoint (GET /api/oauth/providers, GET /api/oauth/{provider}/
// authorize, GET /api/oauth/{provider}/callback, GET|POST /api/user/
// oauth-bindings, DELETE /api/user/oauth-bindings/{id}). The v10 legacy
// callback rebind path (callback with a non-nil currentUser, issue #820) is
// likewise not part of this slice.
package oauth

import "errors"

// Provider identifiers registered in v11 OAuthProviderRegistry::IMPLEMENTED.
// They are the only providers authorize/callback/bind accept; weibo is a
// reserved slot that is NOT implemented and must be rejected, along with any
// unknown value, by every entry point (v11 Q4: both doors stay shut).
const (
	ProviderGithub = "github"
	ProviderGitee  = "gitee"
	ProviderQQ     = "qq"
	ProviderWeixin = "weixin"
)

// providersInOrder is the fixed order availableProviders returns results in
// (v11: github, gitee, qq, weixin).
var providersInOrder = []string{ProviderGithub, ProviderGitee, ProviderQQ, ProviderWeixin}

// Account status values of a member (v11 user.status, tinyint unsigned). They
// match the values used by the sibling member slices.
const (
	StatusPending uint8 = 0 // 待激活
	StatusActive  uint8 = 1 // 正常
	StatusBanned  uint8 = 2 // 封禁
)

// NicknameMaxLength mirrors OAuthLoginService::NICK_NAME_MAX_LENGTH: the rune
// cap on user.nick_name (mb_substr, i.e. utf8 rune count, not bytes).
const NicknameMaxLength = 30

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1. The v11 HTTP status for each:
//
//	oauth_provider_unsupported     422
//	oauth_state_invalid            422
//	oauth_exchange_failed          422
//	oauth_bind_required            409
//	oauth_binding_duplicate        409
//	oauth_last_binding_protected   422
//	user_registration_disabled     403
//	not_found                      404
const (
	CodeProviderUnsupported  = "oauth_provider_unsupported"
	CodeStateInvalid         = "oauth_state_invalid"
	CodeExchangeFailed       = "oauth_exchange_failed"
	CodeBindRequired         = "oauth_bind_required"
	CodeBindingDuplicate     = "oauth_binding_duplicate"
	CodeLastBindingProtected = "oauth_last_binding_protected"
	CodeRegistrationDisabled = "user_registration_disabled"
	CodeNotFound             = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrProviderUnsupported  = errors.New("member/oauth: oauth_provider_unsupported")
	ErrStateInvalid         = errors.New("member/oauth: oauth_state_invalid")
	ErrExchangeFailed       = errors.New("member/oauth: oauth_exchange_failed")
	ErrBindRequired         = errors.New("member/oauth: oauth_bind_required")
	ErrBindingDuplicate     = errors.New("member/oauth: oauth_binding_duplicate")
	ErrLastBindingProtected = errors.New("member/oauth: oauth_last_binding_protected")
	ErrRegistrationDisabled = errors.New("member/oauth: user_registration_disabled")
	ErrNotFound             = errors.New("member/oauth: not_found")

	// ErrBindingTargetMissing is internal, not a v11 ErrorCode: a user_oauth row
	// points at a member that no longer exists (theoretically unreachable in v11
	// because there is no physical member-delete entry). The HTTP adapter maps
	// it to a 500; it deliberately does not carry a Code.
	ErrBindingTargetMissing = errors.New("member/oauth: binding target user missing")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrProviderUnsupported):
		return CodeProviderUnsupported
	case errors.Is(err, ErrStateInvalid):
		return CodeStateInvalid
	case errors.Is(err, ErrExchangeFailed):
		return CodeExchangeFailed
	case errors.Is(err, ErrBindRequired):
		return CodeBindRequired
	case errors.Is(err, ErrBindingDuplicate):
		return CodeBindingDuplicate
	case errors.Is(err, ErrLastBindingProtected):
		return CodeLastBindingProtected
	case errors.Is(err, ErrRegistrationDisabled):
		return CodeRegistrationDisabled
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// isImplemented reports whether provider is one of the four implemented v11
// providers. weibo (reserved) and any unknown value are not implemented.
func isImplemented(provider string) bool {
	switch provider {
	case ProviderGithub, ProviderGitee, ProviderQQ, ProviderWeixin:
		return true
	default:
		return false
	}
}

// assertImplemented mirrors OAuthProviderRegistry::assertImplemented: every
// entry point (authorize, callback, bind) rejects an unimplemented provider
// before touching state, so a half-open door is impossible.
func assertImplemented(provider string) error {
	if !isImplemented(provider) {
		return ErrProviderUnsupported
	}
	return nil
}
