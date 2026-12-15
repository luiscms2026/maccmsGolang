// Package budget implements the D14「三重上限」AI budget guard
// (v11 app/common/service/ai/AiBudgetGuard.php). It is the single enforcement
// point for the three ceilings that keep a single loop bug from burning real
// money on the AI dependency:
//
//  1. 单次超时 (per-call timeout) — NOT this package's job: config.ai.timeout_seconds
//     is read by the job/transport layer directly and fed to the outbound
//     transport. It needs no cross-call shared state.
//  2. 单次输出 token 上限 (per-call output token cap) — ClampOutputTokens, a
//     clamp (钳制式): a requested value above the cap is squeezed down, never
//     rejected.
//  3. 按日调用次数上限 (daily call count) — AssertDailyCallBudget, a reject
//     (拒绝式): called by the job service before enqueue; at/over the limit it
//     returns 429 ai_daily_quota_exceeded and the task is not enqueued.
//  4. 按日花费上限 (daily spend) — HasSpendBudgetRemaining / RecordSpend, a
//     stop (停止式): the job checks HasSpendBudgetRemaining before actually
//     calling the driver (read-only) and, after a successful call, RecordSpend
//     atomically accumulates the cost derived from the real output tokens via
//     CostForOutputTokens (cost_per_1k_output_tokens_cents, rounded up).
//
// Both counters are stored in Valkey with a single Lua script INCR/INCRBY +
// first-hit EXPIRE (never read-then-write), so concurrent calls cannot
// overshoot. The day boundary is the site-timezone (Asia/Shanghai) natural
// day; the Clock is injectable so tests control cross-day behaviour without
// sleeping. A Valkey failure fails closed with dependency_unavailable (503).
//
// Neither ceiling may be configured as 0 = unlimited (v11: daily_call_limit /
// daily_spend_limit_cents are min 1) — they are the last line of defence and
// must not have an off switch. A nil/zero Config therefore fails closed (every
// call rejected, no spend allowed, output clamped to 1), never open.
package budget

import (
	"context"
	"errors"
	"time"
)

// Scope constants mirroring the v11 config scopes the guard reads
// (ConfigService::SCOPES). ScopeAI is the default; ScopeAIContent resolves its
// output cap from max_tokens (v10 configthemeai 口径, issue #26) instead of
// max_output_tokens; ScopeThemeAI uses max_tokens as well.
const (
	ScopeAI        = "ai"
	ScopeAIContent = "ai_content"
	ScopeThemeAI   = "theme_ai"
)

// Machine codes returned by this package. They match the v11 ErrorCode strings
// (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1.
const (
	// CodeDailyQuotaExceeded mirrors v11 ErrorCode::AiDailyQuotaExceeded
	// (429): the daily call count reached config.ai.daily_call_limit. The
	// rejected attempt still counts (INCR happens first).
	CodeDailyQuotaExceeded = "ai_daily_quota_exceeded"

	// CodeDependencyUnavailable mirrors v11 ErrorCode::DependencyUnavailable
	// (503): Valkey is unavailable — fail closed (no calls, no spend).
	CodeDependencyUnavailable = "dependency_unavailable"

	// ReasonDailySpendLimitReached is the failure reason the job worker records
	// (task → failed) when HasSpendBudgetRemaining returns false before a call
	// (v11 AiJobService::deliver → markFailed('daily_spend_limit_reached')).
	// It is NOT returned by this package — the guard only reports the boolean.
	ReasonDailySpendLimitReached = "daily_spend_limit_reached"
)

// Error is a structured budget failure. Code carries the v11 ErrorCode machine
// string so the HTTP adapter maps it 1:1. Sentinel values are returned
// directly (never minted ad hoc), so errors.Is works with the exported
// sentinels below.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a budget Error
// (possibly wrapped). It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures, each carrying the v11 ErrorCode machine string.
var (
	// ErrDailyQuotaExceeded mirrors ai_daily_quota_exceeded (429).
	ErrDailyQuotaExceeded = &Error{Code: CodeDailyQuotaExceeded}
	// ErrDependencyUnavailable mirrors dependency_unavailable (503, fail closed).
	ErrDependencyUnavailable = &Error{Code: CodeDependencyUnavailable}
)

// Config is the resolved AI budget config for one scope, mirroring the v11
// ConfigService::SCOPES['ai'] keys the guard reads. Zero values mean "not
// configured" and are interpreted fail-closed (never open).
type Config struct {
	// MaxOutputTokens is config.max_output_tokens (single-call output cap).
	MaxOutputTokens int
	// MaxTokens is config.max_tokens (theme_ai / ai_content use this key).
	MaxTokens int
	// DailyCallLimit is config.daily_call_limit (reject at/over this many
	// calls; the rejected attempt still counts). 0 = fail closed.
	DailyCallLimit int
	// DailySpendLimitCents is config.daily_spend_limit_cents (stop once the
	// accumulated spend is >= this). 0 = fail closed.
	DailySpendLimitCents int
	// CostPer1kOutputTokensCents is config.cost_per_1k_output_tokens_cents
	// (price per 1000 output tokens, rounded up to whole cents).
	CostPer1kOutputTokensCents int
}

// ConfigProvider returns the resolved budget config for a scope, read fresh per
// call. A nil provider yields the zero Config (fail closed); production wires
// the real config store. The scope argument is the normalized scope
// (ScopeAI when empty).
type ConfigProvider func(scope string) Config

// Clock supplies the current instant. Production uses SystemClock (time.Now);
// tests inject a controllable clock to drive the day boundary without
// sleeping.
type Clock interface {
	Now() time.Time
}

// SystemClock is the default Clock (time.Now).
type SystemClock struct{}

// Now returns the current wall-clock time.
func (SystemClock) Now() time.Time { return time.Now() }

// key prefixes and TTL mirroring AiBudgetGuard (KEY_TTL = 172800 seconds =
// 2 days, same 口径 as OpenApiQuotaService::QUOTA_KEY_TTL).
const (
	callKeyPrefix  = "ai_budget:calls:"
	spendKeyPrefix = "ai_budget:spend_cents:"
	keyTTLSeconds  = 172800
)

// keyTTL is the Store-level TTL corresponding to keyTTLSeconds.
const keyTTL = keyTTLSeconds * time.Second

// siteLocation is the site-timezone day boundary (Asia/Shanghai, UTC+8 fixed —
// China has no DST). The natural-day key is computed in this zone, mirroring
// v11 date('Ymd', clock->now()) under PHP's Asia/Shanghai default timezone.
var siteLocation = time.FixedZone("Asia/Shanghai", 8*3600)

// Service implements the triple-ceiling budget guard.
type Service struct {
	store  Store
	config ConfigProvider
	clock  Clock
	loc    *time.Location
}

// New returns a Service backed by store. A nil config fails closed (zero
// Config); a nil clock defaults to SystemClock. The day boundary is computed
// in the site timezone (Asia/Shanghai).
func New(store Store, config ConfigProvider, clock Clock) *Service {
	if config == nil {
		config = func(string) Config { return Config{} }
	}
	if clock == nil {
		clock = SystemClock{}
	}
	return &Service{store: store, config: config, clock: clock, loc: siteLocation}
}

// ClampOutputTokens implements the single-call output-token cap (钳制式).
// A requested value above the scope's cap is squeezed down to the cap; a value
// below 1 is clamped to 1 (0/negative has no meaning and some providers reject
// max_tokens <= 0). scope ScopeAIContent resolves the cap from max_tokens; all
// other scopes use max_output_tokens, falling back to max_tokens, then 1.
func (s *Service) ClampOutputTokens(_ context.Context, scope string, requested int) int {
	scope = normalizeScope(scope)
	cfg := s.config(scope)

	cap := cfg.MaxOutputTokens
	if scope == ScopeAIContent {
		cap = cfg.MaxTokens
	} else if cap <= 0 {
		cap = cfg.MaxTokens
	}
	if cap < 1 {
		cap = 1
	}

	lo := requested
	if lo > cap {
		lo = cap
	}
	if lo < 1 {
		lo = 1
	}
	return lo
}

// CostForOutputTokens converts a real output-token count into a cost in cents
// using config.cost_per_1k_output_tokens_cents, rounded up (v11: "宁可多计
// 一点，不要因为四舍五入少计导致花费上限形同虚设"). Zero or negative
// tokens, or a zero/negative rate, yield 0.
func (s *Service) CostForOutputTokens(scope string, outputTokens int) int {
	scope = normalizeScope(scope)
	rate := s.config(scope).CostPer1kOutputTokensCents
	if outputTokens <= 0 || rate <= 0 {
		return 0
	}
	return ceilDiv(outputTokens*rate, 1000)
}

// AssertDailyCallBudget implements the daily call-count ceiling (拒绝式).
// It is called by the job service before enqueue. It INCRs the day's counter
// first and compares after, so the rejected attempt still counts toward the
// day (v11 OpenApiQuotaService 口径). count > limit yields
// ErrDailyQuotaExceeded (429). A Valkey failure yields
// ErrDependencyUnavailable (503, fail closed).
func (s *Service) AssertDailyCallBudget(ctx context.Context, scope string) error {
	scope = normalizeScope(scope)
	limit := s.config(scope).DailyCallLimit

	count, err := s.store.IncrBy(ctx, s.callKey(scope), 1, keyTTL)
	if err != nil {
		return ErrDependencyUnavailable
	}
	if count > int64(limit) {
		return ErrDailyQuotaExceeded
	}
	return nil
}

// HasSpendBudgetRemaining reports whether the day's accumulated spend is still
// below the daily spend limit (停止式). It is read-only — it never increments.
// It is checked by the job worker before actually calling the driver; false
// means the caller stops and records ReasonDailySpendLimitReached. A Valkey
// failure yields ErrDependencyUnavailable (fail closed).
func (s *Service) HasSpendBudgetRemaining(ctx context.Context, scope string) (bool, error) {
	scope = normalizeScope(scope)
	limit := s.config(scope).DailySpendLimitCents

	spent, _, err := s.store.Get(ctx, s.spendKey(scope))
	if err != nil {
		return false, ErrDependencyUnavailable
	}
	return spent < int64(limit), nil
}

// RecordSpend atomically accumulates costCents into the day's spend counter
// (INCRBY + first-hit EXPIRE). It is called by the job worker after a
// successful driver call; costCents is the value produced by
// CostForOutputTokens from the real output tokens. A non-positive costCents is
// a no-op. A Valkey failure yields ErrDependencyUnavailable (fail closed).
func (s *Service) RecordSpend(ctx context.Context, scope string, costCents int) error {
	scope = normalizeScope(scope)
	if costCents <= 0 {
		return nil
	}

	_, err := s.store.IncrBy(ctx, s.spendKey(scope), int64(costCents), keyTTL)
	if err != nil {
		return ErrDependencyUnavailable
	}
	return nil
}

// callKey builds the day's call-counter key {scope}:{YYYYMMDD}.
func (s *Service) callKey(scope string) string {
	return callKeyPrefix + scope + ":" + s.today()
}

// spendKey builds the day's spend-counter key {scope}:{YYYYMMDD}.
func (s *Service) spendKey(scope string) string {
	return spendKeyPrefix + scope + ":" + s.today()
}

// today returns the site-timezone natural day (YYYYMMDD) for the current
// clock instant, mirroring v11 date('Ymd', clock->now()).
func (s *Service) today() string {
	return s.clock.Now().In(s.loc).Format("20060102")
}

// normalizeScope defaults an empty scope to ScopeAI.
func normalizeScope(scope string) string {
	if scope == "" {
		return ScopeAI
	}
	return scope
}

// ceilDiv returns ceil(a/b) for non-negative integers (b > 0).
func ceilDiv(a, b int) int {
	return (a + b - 1) / b
}
