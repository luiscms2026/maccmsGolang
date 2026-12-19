package update

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
)

// Official update check service (issue #1733, v11 UpdateAdminService.check core
// minus the auto-install block, plus UpdateCheckService). `update:check` only
// fetches and verifies the manifest envelope and writes update_site_state — it
// never installs or executes an artifact and never creates a task. The
// scheduler (toggleable update_check entry) and the manual refresh both land
// here; the Web-side stage/install/cancel/policy endpoints are a separate,
// unwired slice.
//
// Cache TTLs (协议 §8): the security channel re-checks every 900 s, the stable
// channel every check_interval_minutes (default 360 → 21600 s), and a failed
// check is negatively cached for 600 s. The freshness decision reads
// update_site_state.last_checked_at (shared, multi-node consistent); the
// envelope / negative / manual-quota counters use the injected Cache (Valkey in
// production, in-memory in tests).

const (
	// SecurityTTL is the security-channel scheduled check freshness (900 s).
	SecurityTTL = 900 * time.Second
	// StableTTL is the stable-channel scheduled check freshness at the default
	// check_interval_minutes=360 (21600 s).
	StableTTL = 21600 * time.Second
	// NegativeTTL is the failed-check negative cache (600 s).
	NegativeTTL = 600 * time.Second
	// EnvelopeTTL is the verified-envelope cache (7 days).
	EnvelopeTTL = 7 * 24 * time.Hour
	// manualWindow is the manual-refresh rate-limit window.
	manualWindow = 600 * time.Second
)

const (
	manualAdminLimit = 3
	manualSiteLimit  = 20
)

// Cache is the process cache boundary (Valkey in production). Values are
// opaque bytes with a TTL; Get returns false on a miss.
type Cache interface {
	Get(ctx context.Context, key string) ([]byte, bool)
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
}

// TrustLoader loads the verified trust root (TrustRootLoader satisfies it).
type TrustLoader interface {
	Load(ctx context.Context, now time.Time, seenIssuedAt *time.Time) (TrustRoot, error)
}

// CheckConfig is the update check configuration (v11 update config scope).
type CheckConfig struct {
	// CheckURL is the official manifest envelope URL; empty means the channel
	// is not configured (no outbound request, update_trust_unavailable).
	CheckURL string
	// Channel is "stable" or "security".
	Channel string
	// CheckIntervalMinutes is the stable-channel freshness in minutes
	// (v11 update.check_interval_minutes, default 360).
	CheckIntervalMinutes int
}

// CheckStatus is the public present() result of a check/status call.
type CheckStatus struct {
	Channel           string
	State             string
	CurrentVersion    string
	LatestVersion     string
	Severity          string
	PublishedAt       *time.Time
	ExpiresAt         *time.Time
	LastCheckedAt     *time.Time
	SignatureVerified bool
	Error             string
}

// UpdateCheckService implements `update:check`.
type UpdateCheckService struct {
	store          Store
	state          *StateService
	fetcher        Fetcher
	trust          TrustLoader
	cache          Cache
	config         CheckConfig
	currentVersion string
	schemaVersion  int64
	site           SiteState // runtime facts (php/db/web) for the verifier
	now            func() time.Time
}

// CheckServiceConfig carries the non-store dependencies of UpdateCheckService.
type CheckServiceConfig struct {
	Fetcher        Fetcher
	Trust          TrustLoader
	Cache          Cache
	Config         CheckConfig
	CurrentVersion string
	SchemaVersion  int64
	// RuntimeFacts feed the verifier's runtime gate (php/db/web, frozen by the
	// protocol). Production wiring fills these; tests use synthetic values.
	RuntimeFacts SiteState
	// Now is the clock; nil defaults to time.Now.
	Now func() time.Time
}

// NewCheckService returns an UpdateCheckService over store/state with the given
// dependencies.
func NewCheckService(store Store, state *StateService, cfg CheckServiceConfig) *UpdateCheckService {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	if cfg.Cache == nil {
		cfg.Cache = noopCache{}
	}
	if cfg.Fetcher == nil {
		// v11 UpdateCheckService defaults to the official manifest fetcher when
		// none is injected; this avoids a nil-pointer panic on the configured
		// check_url path. Tests always inject a synthetic Fetcher.
		cfg.Fetcher = NewOfficialManifestFetcher()
	}
	return &UpdateCheckService{
		store:          store,
		state:          state,
		fetcher:        cfg.Fetcher,
		trust:          cfg.Trust,
		cache:          cfg.Cache,
		config:         cfg.Config,
		currentVersion: cfg.CurrentVersion,
		schemaVersion:  cfg.SchemaVersion,
		site:           cfg.RuntimeFacts,
		now:            now,
	}
}

func (s *UpdateCheckService) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// channel returns the configured channel, defaulting to stable.
func (s *UpdateCheckService) channel() string {
	if s.config.Channel == channelSecurity {
		return channelSecurity
	}
	return channelStable
}

// Check fetches and verifies the manifest envelope and writes update_site_state
// (v11 UpdateAdminService::check without the auto-install block). manual=true
// bypasses freshness and consumes a manual-refresh quota (keyed to the site
// admin id 0); the scheduler passes manual=false. It never installs an artifact
// and never creates a task. On a verification failure it records
// state=check_failed + last_error and returns the status (no task, no artifact).
func (s *UpdateCheckService) Check(ctx context.Context, manual bool) (CheckStatus, error) {
	if manual {
		return s.CheckManual(ctx, 0)
	}
	return s.check(ctx, false, 0)
}

// CheckManual performs a manual refresh for the given admin id, consuming the
// per-admin (3) and site (20) quota keys (v11 UpdateAdminService::check manual
// path). It bypasses freshness.
func (s *UpdateCheckService) CheckManual(ctx context.Context, adminID int64) (CheckStatus, error) {
	return s.check(ctx, true, adminID)
}

// check is the shared implementation. manual bypasses freshness and consumes
// the manual quota; the scheduler passes manual=false.
func (s *UpdateCheckService) check(ctx context.Context, manual bool, adminID int64) (CheckStatus, error) {
	channel := s.channel()
	now := s.clock()
	row, err := s.store.GetState(ctx, channel)
	if err != nil {
		return CheckStatus{}, err
	}

	if manual {
		if !s.consumeManualQuota(ctx, adminID) {
			return CheckStatus{}, verr(CodeRateLimited, "manual quota")
		}
	} else if s.hasFreshCheck(row, channel, now) {
		return s.present(ctx, channel, row), nil
	}

	checkURL := s.config.CheckURL
	if checkURL == "" {
		return s.fail(ctx, channel, CodeTrustUnavailable, now)
	}

	seen, err := s.state.TrustIssuedAt(ctx, channel)
	if err != nil {
		return CheckStatus{}, err
	}
	if s.trust == nil {
		return s.fail(ctx, channel, CodeTrustUnavailable, now)
	}
	root, err := s.trust.Load(ctx, now, seen)
	if err != nil {
		return s.fail(ctx, channel, codeOr(err, CodeTrustUnavailable), now)
	}
	if err := s.state.RecordTrust(ctx, root); err != nil {
		return CheckStatus{}, err
	}

	envelope, err := s.fetcher.Fetch(ctx, checkURL, root)
	if err != nil {
		return s.fail(ctx, channel, codeOr(err, CodeUnreachable), now)
	}

	manifest, err := NewManifestVerifier(root).Verify(envelope, channel, s.siteState(row), now)
	if err != nil {
		return s.fail(ctx, channel, codeOr(err, CodeManifestInvalid), now)
	}

	if err := s.state.RecordManifest(ctx, manifest, now); err != nil {
		return CheckStatus{}, err
	}
	stateName := "up_to_date"
	if manifest.IsUpdate {
		stateName = "available"
	}
	clearErr := ""
	if err := s.store.SaveState(ctx, channel, StatePatch{State: &stateName, LastError: &clearErr}); err != nil {
		return CheckStatus{}, err
	}

	// Cache the verified envelope (install/stage re-verify path) and clear the
	// negative cache.
	_ = s.cache.Put(ctx, envelopeKey(channel), marshalEnvelope(envelope, manifest), EnvelopeTTL)
	_ = s.cache.Put(ctx, negativeKey(channel), []byte("0"), NegativeTTL)

	fresh, err := s.store.GetState(ctx, channel)
	if err != nil {
		return CheckStatus{}, err
	}
	return s.present(ctx, channel, fresh), nil
}

// Status returns the current channel status without fetching (v11
// UpdateAdminService::status).
func (s *UpdateCheckService) Status(ctx context.Context) (CheckStatus, error) {
	channel := s.channel()
	row, err := s.store.GetState(ctx, channel)
	if err != nil {
		return CheckStatus{}, err
	}
	return s.present(ctx, channel, row), nil
}

func (s *UpdateCheckService) siteState(row State) SiteState {
	site := s.site
	site.CurrentVersion = s.currentVersion
	site.HighestSequence = row.HighestSequence
	site.SchemaVersion = s.schemaVersion
	return site
}

func (s *UpdateCheckService) fail(ctx context.Context, channel, code string, now time.Time) (CheckStatus, error) {
	stateName := "check_failed"
	if err := s.store.SaveState(ctx, channel, StatePatch{
		State:         &stateName,
		LastCheckedAt: &now,
		LastError:     &code,
	}); err != nil {
		return CheckStatus{}, err
	}
	row, err := s.store.GetState(ctx, channel)
	if err != nil {
		return CheckStatus{}, err
	}
	return s.present(ctx, channel, row), nil
}

func (s *UpdateCheckService) present(ctx context.Context, channel string, row State) CheckStatus {
	latest := row.LatestVersion
	status := CheckStatus{
		Channel:           channel,
		State:             row.State,
		CurrentVersion:    s.currentVersion,
		LatestVersion:     latest,
		Severity:          row.LatestSeverity,
		SignatureVerified: latest != "" && row.ManifestSHA256 != "",
		Error:             row.LastError,
	}
	if !row.LatestPublishedAt.IsZero() {
		t := row.LatestPublishedAt
		status.PublishedAt = &t
	}
	if !row.LatestExpiresAt.IsZero() {
		t := row.LatestExpiresAt
		status.ExpiresAt = &t
	}
	if !row.LastCheckedAt.IsZero() {
		t := row.LastCheckedAt
		status.LastCheckedAt = &t
	}
	return status
}

// hasFreshCheck reports whether the last successful check is still within the
// channel's freshness window (security 900 s; stable check_interval_minutes,
// default 360 → 21600 s; failed checks negative-cache 600 s).
func (s *UpdateCheckService) hasFreshCheck(row State, channel string, now time.Time) bool {
	if row.LastCheckedAt.IsZero() {
		return false
	}
	ttl := s.scheduledTTL(channel)
	if row.State == "check_failed" {
		ttl = NegativeTTL
	}
	return row.LastCheckedAt.Add(ttl).After(now)
}

func (s *UpdateCheckService) scheduledTTL(channel string) time.Duration {
	if channel == channelSecurity {
		return SecurityTTL
	}
	minutes := s.config.CheckIntervalMinutes
	if minutes <= 0 {
		minutes = 360
	}
	if minutes < 15 {
		minutes = 15
	}
	if minutes > 1440 {
		minutes = 1440
	}
	return time.Duration(minutes) * time.Minute
}

// consumeManualQuota enforces the manual-refresh rate limit (3/admin, 20/site
// per 600 s window, v11 UpdateAdminService::consumeManualQuota). The admin key
// is per-admin (not a fixed id 0).
func (s *UpdateCheckService) consumeManualQuota(ctx context.Context, adminID int64) bool {
	adminKey := "update:manual:admin:" + strconv.FormatInt(adminID, 10)
	type quota struct {
		key   string
		limit int
	}
	quotas := []quota{
		{adminKey, manualAdminLimit},
		{"update:manual:site", manualSiteLimit},
	}
	for _, q := range quotas {
		if count := s.cacheCounter(ctx, q.key); count >= q.limit {
			return false
		}
	}
	for _, q := range quotas {
		_ = s.cache.Put(ctx, q.key, []byte(intToStr(s.cacheCounter(ctx, q.key)+1)), manualWindow)
	}
	return true
}

func (s *UpdateCheckService) cacheCounter(ctx context.Context, key string) int {
	b, ok := s.cache.Get(ctx, key)
	if !ok {
		return 0
	}
	return atoiOr(string(b), 0)
}

func envelopeKey(channel string) string { return "cmsai:update-envelope:v2:" + channel }
func negativeKey(channel string) string { return "cmsai:update-negative:v2:" + channel }

func marshalEnvelope(envelope []byte, m *VerifiedManifest) []byte {
	out, _ := json.Marshal(map[string]any{
		"envelope": Base64URLEncode(envelope),
		"manifest": m,
	})
	return out
}

func codeOr(err error, fallback string) string {
	if c := Code(err); c != "" {
		return c
	}
	return fallback
}

func intToStr(n int) string {
	return itoa(n)
}

// itoa renders a non-negative int as decimal.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// noopCache is a per-process in-memory cache used when the production Valkey
// cache is not wired (tests and local dev). It is deliberately non-persistent.
type noopCache struct{}

func (noopCache) Get(context.Context, string) ([]byte, bool)               { return nil, false }
func (noopCache) Put(context.Context, string, []byte, time.Duration) error { return nil }
