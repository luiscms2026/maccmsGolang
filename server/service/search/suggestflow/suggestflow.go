// Package suggestflow implements the D04 `GET /api/search/suggest` endpoint
// orchestration: the full SearchService::suggest() flow that the suggest slice
// (the ranking core) deliberately leaves out — the wd minimum-length gate, the
// (IP, visitor) fixed-window rate limit, the result cache, the candidate query
// (module -> mid resolution, Meili gateway first then the seven-table LIKE
// rebuild fallback), and the final de-duplicate/rank through the suggest slice.
//
// It mirrors v11 SearchService::suggest / buildSuggest / consumeSuggestRate
// (app/common/service/SearchService.php:349, 1044, 395) and the search scope
// config defaults (app/common/service/ConfigService.php:359-388):
//
//   - wd shorter than suggest_min_chars (default 2, clamped to >= 1) returns an
//     empty list — 200, no error (v10 parity).
//   - a guest's (IP, visitor) fixed-window counter that exceeds suggest_rate_ip
//     (default 90) within suggest_rate_window_sec (default 60) also returns an
//     empty list. rate_ip <= 0 disables the limit; an empty IP skips it
//     (internal callers). A Valkey failure passes the request through
//     (fail-open), exactly like the v10 Cache::get failure.
//   - results are cached for max(30, suggest_cache_sec) seconds (default 180).
//   - the MySQL path orders by suggest_order: popular =
//     hits_month DESC, updated_at DESC, id DESC; id = id DESC.
//   - the suggest endpoint never writes the search_query_log keyword log.
//
// The package is pure orchestration plus four narrow boundaries (Source,
// suggest.Provider, Cache, RateStore). A production rate-store adapter and the
// Meili-then-rebuild candidate source are provided; tests run against in-memory
// stand-ins. No database, cache, or network is touched here.
//
// Out of scope here and left to the integrator: the HTTP request-key whitelist
// (wd/module/lang; unknown key -> 422 validation_failed), the search.enabled
// switch (403 search_disabled) and the verify gate (both owned by the guard
// slice), the CacheKey domain-version key prefix, and the final item formatting
// (v11 formatSuggestItem: {id, module, name, pic}) — this slice returns the
// ordered, de-duplicated, limited {mid,id} candidates.
package suggestflow

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/suggest"
)

// CodeValidationFailed is the 422 machine code for the empty-wd rejection
// (v11 ErrorCode::ValidationFailed). The request-key whitelist (unknown key ->
// same code) is the HTTP adapter's concern and is not re-checked here.
const CodeValidationFailed = "validation_failed"

// Config defaults of the `search` scope (v11 ConfigService::SEARCH_DEFAULTS).
// The ConfigProvider resolves these when the stored config omits a key; the
// service clamps to the read-side bounds in normalizeConfig, matching v11's
// `?? default` plus the max() clamps at the read sites.
const (
	// DefaultMinChars is search.suggest_min_chars's factory default.
	DefaultMinChars = 2
	// DefaultRateIP is search.suggest_rate_ip's factory default (90 per window).
	DefaultRateIP = 90
	// DefaultRateWindowSec is search.suggest_rate_window_sec's factory default.
	DefaultRateWindowSec = 60
	// DefaultCacheSec is search.suggest_cache_sec's factory default. The actual
	// TTL is max(30, CacheSec) (v11 `max(30, (int) $config['suggest_cache_sec']
	// ?? 180)`).
	DefaultCacheSec = 180
	// DefaultLimit is search.suggest_limit's factory default (clamped to >= 1).
	DefaultLimit = 10
	// DefaultKeywordMaxLength is search.max_length's factory default
	// (v11 SearchService::MAX_KEYWORD_LENGTH).
	DefaultKeywordMaxLength = 50

	// minCacheTTLSec is the suggest result-cache TTL floor (v11 `max(30, ...)`).
	minCacheTTLSec = 30
)

// OrderName mirrors v11 suggest_order's two enum values; only the literal "id"
// selects id order, anything else (including the zero value) is popular order.
const (
	OrderNameID      = "id"
	OrderNamePopular = "popular"
)

// Config is the resolved `search` scope snapshot the service needs for one
// request. Every field carries the factory default as its zero value via
// normalizeConfig, so a zero Config is a valid, fully-defaulted configuration.
type Config struct {
	// MinChars mirrors search.suggest_min_chars, clamped to [1,50].
	MinChars int
	// RateIP mirrors search.suggest_rate_ip, clamped to [0,100000]; 0 = unlimited.
	RateIP int
	// RateWindowSec mirrors search.suggest_rate_window_sec, clamped to [1,86400].
	RateWindowSec int
	// CacheSec mirrors search.suggest_cache_sec, clamped to [0,86400]; the TTL
	// is max(30, CacheSec) seconds.
	CacheSec int
	// Limit mirrors search.suggest_limit, clamped to [1,50].
	Limit int
	// Order mirrors search.suggest_order: "id" or "popular" (default).
	Order string
	// MaxKeywordLength mirrors search.max_length; values < 1 fall back to
	// DefaultKeywordMaxLength (matching SearchService::assertKeyword).
	MaxKeywordLength int
}

// ConfigProvider returns the resolved search config for one request, mirroring
// ConfigService::get('search') read fresh per call.
type ConfigProvider func() Config

// Input is one `GET /api/search/suggest` request's inputs.
type Input struct {
	// Wd is the raw keyword (trimmed/validated by the service).
	Wd string
	// Module is the raw module name: "all" (or empty) expands to all seven
	// searchable modules, otherwise a single module name. Unlike search(), the
	// suggest endpoint does not validate the module value against an allow-list
	// (v11 resolveModules); an unknown module simply yields no candidates.
	Module string
	// Lang is the resolved language, part of the cache key.
	Lang string
	// IP is the client IP used for the (IP, visitor) rate-limit bucket. An
	// empty IP skips the rate limit (internal callers, v11 `$ip === ''`).
	IP string
	// VisitorID is the guest identity: a member id or a UA digest. It is only
	// mixed into the rate-limit bucket, never into the cache key.
	VisitorID string
}

// Item is one suggestion target: the {mid,id} pair identifying a content row.
// mid is the content module id (1=vod 2=art 3=topic 8=actor 9=role 11=website
// 12=manga). The final {id, module, name, pic} formatting is the integrator's
// concern (v11 formatSuggestItem).
type Item struct {
	Mid int8  `json:"mid"`
	ID  int32 `json:"id"`
}

// Result is the suggest response shape, mirroring v11's `{items: [...]}`.
type Result struct {
	Items []Item `json:"items"`
}

// ErrValidationFailed is the sentinel error for the empty-wd rejection in this
// package (the suggest-specific half of v11 assertKeyword).
var ErrValidationFailed = errors.New("suggestflow: validation_failed")

// Code returns the v11 machine code of err, or "" when err is not this
// package's known error. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}

// Service implements the suggest endpoint orchestration. It owns no in-memory
// state that must outlive a request: config is read per call, and the rate /
// cache state lives in the injected boundaries.
type Service struct {
	config ConfigProvider
	rate   RateStore
	cache  Cache
	source Source
	ranker *suggest.Service
	now    func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the wall clock (rate-window bucketing). Tests use it for
// deterministic window rollover.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// New returns a Service backed by the given dependencies. Nil dependencies
// fail safely: a nil config is fully defaulted, a nil rate store passes the
// rate gate through (a missing limiter must not 500), a nil cache skips the
// read/write-through, and a nil Source yields empty candidates (never a panic).
func New(config ConfigProvider, rate RateStore, cache Cache, source Source, rows suggest.Provider, opts ...Option) *Service {
	s := &Service{
		config: config,
		rate:   rate,
		cache:  cache,
		source: source,
		ranker: suggest.New(rows),
		now:    time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.config == nil {
		s.config = func() Config { return Config{} }
	}
	return s
}

// Suggest runs the v11 suggest() flow in order:
//
//  1. keyword normalization — trim, reject empty (validation_failed 422),
//     truncate to max_length runes;
//  2. minimum-length gate — wd shorter than MinChars returns an empty list
//     (200, no error);
//  3. (IP, visitor) fixed-window rate limit — exceeded returns an empty list;
//  4. result cache — a hit returns the cached items without re-querying;
//  5. candidate query — module -> mid resolution plus the Meili gateway (or the
//     seven-table LIKE rebuild fallback);
//  6. de-duplicate + rank through the suggest slice (popular = hits_month DESC,
//     updated_at DESC, id DESC; id = id DESC);
//  7. write the ordered items back to the cache with max(30, CacheSec) TTL.
//
// It never writes the search_query_log keyword log: the query-log recorder is
// deliberately not a dependency of this package (v11 logFromParam is only
// called from search(), never from suggest()).
func (s *Service) Suggest(ctx context.Context, in Input) (Result, error) {
	cfg := normalizeConfig(s.config())

	wd, err := normalizeKeyword(in.Wd, cfg.MaxKeywordLength)
	if err != nil {
		return Result{}, err
	}

	// Minimum-length gate: below suggest_min_chars -> empty list, no error.
	if runeLen(wd) < cfg.MinChars {
		return Result{Items: []Item{}}, nil
	}

	// (IP, visitor) rate limit: exceeded -> empty list, no error.
	if in.IP != "" && !s.allowRate(ctx, in.IP, in.VisitorID, cfg) {
		return Result{Items: []Item{}}, nil
	}

	modules := resolveModules(in.Module)
	order := suggest.OrderPopular
	if cfg.Order == OrderNameID {
		order = suggest.OrderID
	}

	key := cacheKey(in.Lang, order, wd, modules)

	if s.cache != nil {
		if items, ok, err := s.cache.Get(ctx, key); err == nil && ok {
			return Result{Items: items}, nil
		}
		// err != nil: cache unavailable — treat as a miss (v11 CacheKey::get
		// returns null on failure), never a 500.
	}

	candidates, err := s.source.Candidates(ctx, wd, modules, cfg.Limit)
	if err != nil {
		return Result{}, err
	}

	ranked, err := s.ranker.Suggest(ctx, candidates, order, cfg.Limit)
	if err != nil {
		return Result{}, err
	}

	items := toItems(ranked)

	if s.cache != nil {
		ttl := time.Duration(maxInt(minCacheTTLSec, cfg.CacheSec)) * time.Second
		_ = s.cache.Set(ctx, key, items, ttl) // best-effort: v11 put failure is silent
	}

	return Result{Items: items}, nil
}

// allowRate consumes one fixed-window (IP, visitor) token and reports whether
// the request is under the limit. rate_ip <= 0 is unlimited; a nil store or a
// store failure passes the request through (fail-open, v11 catches
// RedisException).
func (s *Service) allowRate(ctx context.Context, ip, visitorID string, cfg Config) bool {
	if cfg.RateIP <= 0 {
		return true
	}
	if s.rate == nil {
		return true
	}

	windowSec := int64(cfg.RateWindowSec)
	key := rateKey(ip, visitorID, windowSec, s.now())

	count, err := s.rate.Incr(ctx, key, windowSec+1)
	if err != nil {
		return true // Valkey failure: pass through
	}
	return count <= int64(cfg.RateIP)
}

// normalizeConfig applies the v11 factory defaults and read-side clamps. The
// zero value yields the fully-defaulted configuration.
func normalizeConfig(cfg Config) Config {
	cfg.MinChars = clampInt(cfg.MinChars, 1, 50)
	cfg.RateIP = clampInt(cfg.RateIP, 0, 100000)
	cfg.RateWindowSec = clampInt(cfg.RateWindowSec, 1, 86400)
	cfg.CacheSec = clampInt(cfg.CacheSec, 0, 86400)
	cfg.Limit = clampInt(cfg.Limit, 1, 50)
	if cfg.Order != OrderNameID {
		cfg.Order = OrderNamePopular
	}
	if cfg.MaxKeywordLength < 1 {
		cfg.MaxKeywordLength = DefaultKeywordMaxLength
	}
	return cfg
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

// phpTrimChars is PHP trim()'s default character list (space, \t, \n, \r, NUL,
// vertical tab), used by SearchService::normalizeKeyword.
const phpTrimChars = " \t\n\r\x00\x0B"

// normalizeKeyword mirrors SearchService::assertKeyword's visible contract for
// suggest: trim, reject the empty keyword (validation_failed), then truncate to
// maxLength runes (PHP mb_substr).
func normalizeKeyword(raw string, maxLength int) (string, error) {
	wd := strings.Trim(raw, phpTrimChars)
	if wd == "" {
		return "", ErrValidationFailed
	}
	limit := maxLength
	if limit < 1 {
		limit = DefaultKeywordMaxLength
	}
	return truncateRunes(wd, limit), nil
}

// truncateRunes truncates s to at most n Unicode code points (PHP mb_substr's
// character counting).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// runeLen counts Unicode code points (PHP mb_strlen).
func runeLen(s string) int { return len([]rune(s)) }

// resolveModules mirrors SearchService::resolveModules for the suggest endpoint:
// an absent/"all" module expands to all seven searchable modules, any other
// value is a single-element list (not validated against an allow-list, so an
// unknown module simply yields no candidates downstream).
func resolveModules(module string) []string {
	if module == "" || module == "all" {
		out := make([]string, len(rebuild.Modules))
		copy(out, rebuild.Modules)
		return out
	}
	return []string{module}
}

// cacheKey builds the suggest result-cache key: the order, language, keyword and
// module list are folded through a SHA-256 digest so arbitrary keywords (":",
// "%", UTF-8) cannot collide or leak into the key name space, mirroring v11
// cacheRest's sha256(json(...)). The integrator applies the CacheKey
// domain-version prefix around this base key.
func cacheKey(lang string, order suggest.Order, wd string, modules []string) string {
	payload := map[string]any{
		"wd":       wd,
		"modules":  modules,
		"lang":     lang,
		"page":     0,
		"per_page": 0,
	}
	b, _ := marshalSorted(payload)
	return "suggest:" + string(order) + ":" + sha256Hex(string(b))
}

// toItems projects ranked candidates into the wire item shape.
func toItems(cands []suggest.Candidate) []Item {
	out := make([]Item, len(cands))
	for i, c := range cands {
		out[i] = Item{Mid: c.Mid, ID: c.ID}
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
