package oauth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"
)

// Config is the resolved `oauth` scope for one request (ConfigService::get
// ('oauth')). The zero value has no credentials, so availableProviders reports
// nothing.
type Config struct {
	GithubClientID     string
	GithubClientSecret string
	GiteeClientID      string
	GiteeClientSecret  string
	QQClientID         string
	QQClientSecret     string
	QQStatus           bool
	WeixinClientID     string
	WeixinClientSecret string
	WeixinStatus       bool
}

// ConfigProvider returns the resolved `oauth` config for one request,
// mirroring ConfigService::get('oauth') read fresh per call. A nil provider
// yields the zero Config (nothing available).
type ConfigProvider func() Config

// UserConfig is the resolved `user` scope used only by Callback's new-account
// gate (issue #813): user.status && user.reg_open. v11 reads these keys with
// `?? true` (an absent key defaults to enabled) — unlike the password-
// registration slice, whose keys default to disabled. A nil *bool means "key
// absent".
type UserConfig struct {
	Status  *bool
	RegOpen *bool
}

// UserConfigProvider returns the resolved `user` config for one request. A nil
// provider yields the zero UserConfig (both keys absent → enabled, matching the
// v11 `?? true` default).
type UserConfigProvider func() UserConfig

// statusEnabled reports whether the member-module switch allows new accounts
// (v11 `$userConfig['status'] ?? true`).
func (c UserConfig) statusEnabled() bool { return c.Status == nil || *c.Status }

// regOpenEnabled reports whether the registration switch allows new accounts
// (v11 `$userConfig['reg_open'] ?? true`).
func (c UserConfig) regOpenEnabled() bool { return c.RegOpen == nil || *c.RegOpen }

// Profile is the minimal third-party identity returned by a driver's
// fetchProfile (v11 OAuthDriverInterface::fetchProfile). Email may be empty
// (some providers/scopes return none); only then is the email-conflict check
// skipped.
type Profile struct {
	OpenID   string
	Email    string
	Nickname string
}

// Driver builds the third-party authorize URL and exchanges a code for a
// Profile (v11 OAuthDriverInterface). BuildAuthorizeURL never performs I/O;
// FetchProfile's error is collapsed to ErrExchangeFailed by the service (the
// driver must not leak gateway-side diagnostics).
type Driver interface {
	BuildAuthorizeURL(state, redirectURI string) string
	FetchProfile(ctx context.Context, code, redirectURI string) (Profile, error)
}

// DriverFactory returns the driver for an implemented provider. For qq/weixin
// with empty credentials it returns ErrProviderUnsupported (v11
// OAuthProviderRegistry::makeCredentialed); the service rejects unimplemented
// providers itself before calling the factory.
type DriverFactory func(provider string) (Driver, error)

// StateStore is the one-time state persistence boundary (v11 OAuthStateStore:
// a Valkey key bound to provider, TTL 300s, consumed atomically). Create makes
// a fresh state; Consume atomically reads-and-deletes it, so a replayed state
// reads absent.
type StateStore interface {
	// Create generates a fresh one-time state bound to provider.
	Create(ctx context.Context, provider string) (state string, err error)
	// Consume atomically consumes state. ok=false means absent/expired/already
	// consumed/undecodable — all collapsed to oauth_state_invalid, never
	// distinguished (v11 does not leak whether a state was forged or replayed).
	Consume(ctx context.Context, state string) (provider string, ok bool, err error)
}

// TokenIssuer issues the login token for an OAuth-logged-in member (v11
// UserAuthService::issueTokenForOAuthLogin: enforces status===1, writes login
// stats, returns token + expires_in). The production adapter wires the auth
// slice's token store; the slice passes only the member id and ip through.
type TokenIssuer interface {
	IssueOAuthLoginToken(ctx context.Context, userID uint32, ip string) (token string, expiresIn int, err error)
}

// InviteCodeAssigner assigns an invite code to a newly created account (v11
// UserInviteService::assignCode). It is best-effort: a failure does not fail
// the login (v11 assignCode never throws; a lost code is re-generated on a
// later explicit call).
type InviteCodeAssigner interface {
	AssignCode(ctx context.Context, userID uint32) error
}

// RedirectURI resolves the callback redirect URI for a provider (v11
// OAuthRedirectUri::for, derived from site.url + fixed path). authorize and
// callback/bind must pass the same value.
type RedirectURI func(provider string) string

// AuthorizeOut is the result of Authorize (v11 authorize(): authorize_url +
// state).
type AuthorizeOut struct {
	AuthorizeURL string
	State        string
}

// CallbackOut is the result of Callback (v11 callback(): status + created +
// token + expires_in). Status is always "login" in this slice (the v10 legacy
// "bound" rebind is out of scope).
type CallbackOut struct {
	Status    string
	Created   bool
	Token     string
	ExpiresIn int
}

// BindingOut is a binding as returned by Bind/List (v11 OAuthBindingService:
// id + provider + created_at).
type BindingOut struct {
	ID        uint64
	Provider  string
	CreatedAt string
}

// StatusLogin is the callback status for a successful login.
const StatusLogin = "login"

// Service implements the D08 oauth slice: AvailableProviders, Authorize,
// Callback, plus the explicit Bind/List/Unbind for logged-in members.
type Service struct {
	store       Store
	states      StateStore
	drivers     DriverFactory
	redirectURI RedirectURI
	tokens      TokenIssuer
	inviteCode  InviteCodeAssigner
	oauthConfig ConfigProvider
	userConfig  UserConfigProvider
}

// Deps bundles the injectable dependencies. Any nil dependency falls back to a
// fail-closed/no-op default: a nil store fails every write, a nil state store
// creates nothing and consumes nothing, a nil driver factory resolves no
// driver, a nil redirect URI yields "", a nil token issuer issues nothing, a
// nil invite-code assigner assigns nothing, and nil config providers yield the
// zero configs (nothing available / registration enabled per v11's `?? true`).
type Deps struct {
	StateStore  StateStore
	Drivers     DriverFactory
	RedirectURI RedirectURI
	Tokens      TokenIssuer
	InviteCode  InviteCodeAssigner
	OAuthConfig ConfigProvider
	UserConfig  UserConfigProvider
}

// New returns a Service backed by the given store and dependencies.
func New(store Store, deps Deps) *Service {
	if store == nil {
		store = nilStore{}
	}
	if deps.StateStore == nil {
		deps.StateStore = nilStateStore{}
	}
	if deps.Drivers == nil {
		deps.Drivers = func(string) (Driver, error) { return nil, errNotConfigured }
	}
	if deps.RedirectURI == nil {
		deps.RedirectURI = func(string) string { return "" }
	}
	if deps.Tokens == nil {
		deps.Tokens = nilTokenIssuer{}
	}
	if deps.InviteCode == nil {
		deps.InviteCode = noopInviteCode{}
	}
	if deps.OAuthConfig == nil {
		deps.OAuthConfig = func() Config { return Config{} }
	}
	if deps.UserConfig == nil {
		deps.UserConfig = func() UserConfig { return UserConfig{} }
	}
	return &Service{
		store:       store,
		states:      deps.StateStore,
		drivers:     deps.Drivers,
		redirectURI: deps.RedirectURI,
		tokens:      deps.Tokens,
		inviteCode:  deps.InviteCode,
		oauthConfig: deps.OAuthConfig,
		userConfig:  deps.UserConfig,
	}
}

// AvailableProviders mirrors v11 availableProviders: it returns the provider
// names whose client_id AND client_secret are both non-empty (github/gitee),
// plus the *_status gate for qq/weixin, in the fixed order github, gitee, qq,
// weixin. It never returns credentials.
func (s *Service) AvailableProviders() []string {
	cfg := s.oauthConfig()
	out := make([]string, 0, len(providersInOrder))
	for _, p := range providersInOrder {
		if cfg.available(p) {
			out = append(out, p)
		}
	}
	return out
}

// Authorize mirrors v11 authorize(): it rejects an unimplemented provider,
// creates a fresh one-time state bound to the provider, and returns the
// driver-built authorize URL plus that state.
func (s *Service) Authorize(ctx context.Context, provider string) (AuthorizeOut, error) {
	if err := assertImplemented(provider); err != nil {
		return AuthorizeOut{}, err
	}
	driver, err := s.drivers(provider)
	if err != nil {
		return AuthorizeOut{}, err
	}
	state, err := s.states.Create(ctx, provider)
	if err != nil {
		return AuthorizeOut{}, err
	}
	return AuthorizeOut{
		AuthorizeURL: driver.BuildAuthorizeURL(state, s.redirectURI(provider)),
		State:        state,
	}, nil
}

// Callback mirrors v11 callback(): provider check, then one-time state
// validation (forged/expired/replayed/mismatched all collapse to
// oauth_state_invalid), then the code exchange, then one of: login into the
// already-bound account, oauth_bind_required on an email conflict, or the
// registration-gated concurrent first-login account creation.
func (s *Service) Callback(ctx context.Context, provider, code, state, ip string) (CallbackOut, error) {
	if err := assertImplemented(provider); err != nil {
		return CallbackOut{}, err
	}
	stateProvider, ok, err := s.states.Consume(ctx, state)
	if err != nil {
		return CallbackOut{}, err
	}
	if !ok || stateProvider != provider {
		return CallbackOut{}, ErrStateInvalid
	}

	driver, err := s.drivers(provider)
	if err != nil {
		return CallbackOut{}, err
	}
	profile, err := driver.FetchProfile(ctx, code, s.redirectURI(provider))
	if err != nil {
		return CallbackOut{}, ErrExchangeFailed
	}

	// Already-bound identity: log straight into the bound account. This path is
	// NOT gated by the user.status/reg_open switches (issue #813: an
	// already-bound identity logs in like v10 login(), regardless of the total
	// switch).
	existing, err := s.store.FindBinding(ctx, provider, profile.OpenID)
	if err != nil {
		return CallbackOut{}, err
	}
	if existing != nil {
		user, err := s.store.FindUserByID(ctx, existing.UID)
		if err != nil {
			return CallbackOut{}, err
		}
		if user == nil {
			return CallbackOut{}, ErrBindingTargetMissing
		}
		token, expiresIn, err := s.tokens.IssueOAuthLoginToken(ctx, existing.UID, ip)
		if err != nil {
			return CallbackOut{}, err
		}
		return CallbackOut{Status: StatusLogin, Created: false, Token: token, ExpiresIn: expiresIn}, nil
	}

	// v11 取舍 7: an unbound identity whose email matches an existing account
	// must NOT be auto-merged — guide the frontend to log in and bind
	// explicitly. Only checked when the third party actually returned an email.
	if profile.Email != "" {
		if found, err := s.store.FindUserByEmail(ctx, profile.Email); err != nil {
			return CallbackOut{}, err
		} else if found != nil {
			return CallbackOut{}, ErrBindRequired
		}
	}

	// issue #813: first-login account creation obeys the member total switch
	// and the registration switch.
	if !s.userConfig().statusEnabled() || !s.userConfig().regOpenEnabled() {
		return CallbackOut{}, ErrRegistrationDisabled
	}

	uid, created, err := s.createAccountJoiningRace(ctx, provider, profile)
	if err != nil {
		return CallbackOut{}, err
	}
	if created {
		// Best-effort invite code, exactly like v11 assignCode (never fails the
		// login). The loser of the race (created=false) does not assign: the
		// winner already did.
		_ = s.inviteCode.AssignCode(ctx, uid)
	}

	token, expiresIn, err := s.tokens.IssueOAuthLoginToken(ctx, uid, ip)
	if err != nil {
		return CallbackOut{}, err
	}
	return CallbackOut{Status: StatusLogin, Created: created, Token: token, ExpiresIn: expiresIn}, nil
}

// Bind mirrors v11 OAuthBindingService::bind for a logged-in member: provider
// check, one-time state, code exchange, then idempotent bind if the identity is
// already owned by the member, oauth_binding_duplicate if owned by another
// account, or a fresh insert (with uk_provider_openid as the concurrency
// backstop).
func (s *Service) Bind(ctx context.Context, u User, provider, code, state string) (BindingOut, error) {
	if err := assertImplemented(provider); err != nil {
		return BindingOut{}, err
	}
	stateProvider, ok, err := s.states.Consume(ctx, state)
	if err != nil {
		return BindingOut{}, err
	}
	if !ok || stateProvider != provider {
		return BindingOut{}, ErrStateInvalid
	}

	driver, err := s.drivers(provider)
	if err != nil {
		return BindingOut{}, err
	}
	profile, err := driver.FetchProfile(ctx, code, s.redirectURI(provider))
	if err != nil {
		return BindingOut{}, ErrExchangeFailed
	}

	existing, err := s.store.FindBinding(ctx, provider, profile.OpenID)
	if err != nil {
		return BindingOut{}, err
	}
	if existing != nil {
		if existing.UID == u.ID {
			// Already bound to this account: idempotent, no re-insert, no error.
			return BindingOut{ID: existing.ID, Provider: provider, CreatedAt: existing.CreatedAt}, nil
		}
		return BindingOut{}, ErrBindingDuplicate
	}

	var id uint64
	err = s.store.RunInTx(ctx, func(tx Tx) error {
		bid, ierr := tx.InsertBinding(ctx, u.ID, provider, profile.OpenID)
		if ierr != nil {
			return ierr
		}
		id = bid
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrBindingDuplicate) {
			// A concurrent request bound this identity first (uk_provider_openid
			// backstop) — v11 collapses it to oauth_binding_duplicate regardless
			// of who won.
			return BindingOut{}, ErrBindingDuplicate
		}
		return BindingOut{}, err
	}
	return BindingOut{ID: id, Provider: provider}, nil
}

// List mirrors v11 OAuthBindingService::list: the member's own bindings, in
// ascending id order.
func (s *Service) List(ctx context.Context, u User) ([]BindingOut, error) {
	bindings, err := s.store.ListBindings(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	out := make([]BindingOut, 0, len(bindings))
	for _, b := range bindings {
		out = append(out, BindingOut{ID: b.ID, Provider: b.Provider, CreatedAt: b.CreatedAt})
	}
	return out, nil
}

// Unbind mirrors v11 OAuthBindingService::unbind: under a lock over the
// member's FULL binding set (id order), it verifies the target belongs to the
// member (else not_found), then refuses to remove the last binding when the
// account has no usable password (oauth_last_binding_protected). Locking all
// rows — not just the target — is what stops two concurrent unbinds from
// emptying a pure-OAuth account.
func (s *Service) Unbind(ctx context.Context, u User, id uint64) error {
	return s.store.RunInTx(ctx, func(tx Tx) error {
		ids, err := tx.LockedBindingIDs(ctx, u.ID)
		if err != nil {
			return err
		}
		if !containsUint64(ids, id) {
			return ErrNotFound
		}
		if len(ids) == 1 {
			pwd, err := tx.UserPassword(ctx, u.ID)
			if err != nil {
				return err
			}
			if pwd == "" {
				return ErrLastBindingProtected
			}
		}
		return tx.DeleteBinding(ctx, id)
	})
}

// createAccountJoiningRace mirrors v11 createAccountJoiningRaceIfNeeded: it
// inserts the user and its first binding in one transaction. When the
// (provider,openid) binding already exists (uk_provider_openid duplicate), the
// whole transaction rolls back — including the just-inserted user row, so no
// orphan account is left — and it re-reads the winner's uid so the losing
// request logs into the account the winner created. Exactly one account is
// produced for two concurrent first-logins.
func (s *Service) createAccountJoiningRace(ctx context.Context, provider string, profile Profile) (uint32, bool, error) {
	name, err := oauthAccountName(provider)
	if err != nil {
		return 0, false, err
	}

	var uid uint32
	err = s.store.RunInTx(ctx, func(tx Tx) error {
		id, ierr := tx.InsertUser(ctx, NewUser{
			Name:     name,
			Password: "",
			NickName: sanitizeNickname(profile.Nickname),
			Email:    profile.Email,
			Status:   StatusActive,
		})
		if ierr != nil {
			return ierr
		}
		if _, ierr := tx.InsertBinding(ctx, id, provider, profile.OpenID); ierr != nil {
			return ierr
		}
		uid = id
		return nil
	})
	if err == nil {
		return uid, true, nil
	}
	if errors.Is(err, ErrBindingDuplicate) {
		winner, werr := s.store.FindBinding(ctx, provider, profile.OpenID)
		if werr != nil {
			return 0, false, werr
		}
		if winner == nil || winner.UID == 0 {
			// The duplicate was NOT on uk_provider_openid (e.g. the 64-bit random
			// user.name collided — negligible) — not the race this method handles,
			// so propagate (v11 rethrows).
			return 0, false, err
		}
		return winner.UID, false, nil
	}
	return 0, false, err
}

// available reports whether the provider is advertised by availableProviders.
func (c Config) available(provider string) bool {
	clientID, clientSecret, statusGated := c.credentials(provider)
	if clientID == "" || clientSecret == "" {
		return false
	}
	if !statusGated {
		return true
	}
	switch provider {
	case ProviderQQ:
		return c.QQStatus
	case ProviderWeixin:
		return c.WeixinStatus
	default:
		return false
	}
}

// credentials returns the (client_id, client_secret) pair and whether the
// provider is status-gated (qq/weixin only, v11 availableProviders).
func (c Config) credentials(provider string) (clientID, clientSecret string, statusGated bool) {
	switch provider {
	case ProviderGithub:
		return c.GithubClientID, c.GithubClientSecret, false
	case ProviderGitee:
		return c.GiteeClientID, c.GiteeClientSecret, false
	case ProviderQQ:
		return c.QQClientID, c.QQClientSecret, true
	case ProviderWeixin:
		return c.WeixinClientID, c.WeixinClientSecret, true
	default:
		return "", "", false
	}
}

// oauthAccountName builds the generated user.name for a first-login account:
// <provider>_<16 hex> (v11 Q3: high-entropy, independent of any third-party
// input, so uk_name collisions are negligible and no retry loop is needed).
func oauthAccountName(provider string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return provider + "_" + hex.EncodeToString(b), nil
}

// sanitizeNickname mirrors v11 OAuthLoginService::sanitizeNickname: trim, then
// empty stays empty, then truncate to NicknameMaxLength runes, then reject the
// whole nickname (return "") when any FormatCharGuard-disallowed character
// remains — a dirty third-party nickname must never reject the login.
func sanitizeNickname(nickname string) string {
	trimmed := strings.Trim(nickname, phpTrimChars)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) > NicknameMaxLength {
		runes = runes[:NicknameMaxLength]
	}
	truncated := string(runes)
	if hasDisallowedChar(truncated) {
		return ""
	}
	return truncated
}

// hasDisallowedChar is the single-line port of v11 FormatCharGuard::PATTERN:
// ASCII controls (\x00-\x1F) and DEL (\x7F), Unicode line/paragraph separators
// U+2028/U+2029, and the Unicode Cf (Format) category — except the three
// allowed code points U+200C (ZWNJ), U+200D (ZWJ) and U+00AD (soft hyphen).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r == 0x200C || r == 0x200D || r == 0x00AD {
			continue
		}
		if unicode.In(r, unicode.Cf) {
			return true
		}
	}
	return false
}

// phpTrimChars is PHP trim()'s default character list (space, \t, \n, \r,
// NUL, \v), used to normalize the third-party nickname exactly as v11 does.
const phpTrimChars = " \t\n\r\x00\x0B"

func containsUint64(haystack []uint64, needle uint64) bool {
	for _, v := range haystack {
		if v == needle {
			return true
		}
	}
	return false
}

// --- nil / no-op fallbacks ---

type nilStateStore struct{}

func (nilStateStore) Create(context.Context, string) (string, error) { return "", errNotConfigured }
func (nilStateStore) Consume(context.Context, string) (string, bool, error) {
	return "", false, nil
}

type nilTokenIssuer struct{}

func (nilTokenIssuer) IssueOAuthLoginToken(context.Context, uint32, string) (string, int, error) {
	return "", 0, errNotConfigured
}

type noopInviteCode struct{}

func (noopInviteCode) AssignCode(context.Context, uint32) error { return nil }
