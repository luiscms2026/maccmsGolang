package assistant

import (
	"context"
	"errors"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

// content/enhance constants (v11 AiContentEnhanceService): the aicontent plugin
// gate, a fixed 30/min per-admin rate limit, and the ai_content daily-call
// budget scope. The prompt language is read from ai_content.language.
const (
	enhancePluginSlug  = "aicontent"
	enhanceRateDomain  = "ai_content_enhance"
	enhanceRateWindow  = 60
	enhancePerMinute   = 30
	enhanceMaxDraftLen = 32000
	enhanceDefaultLang = "zh-cn"
)

// EnhanceConfig is the resolved ai_content channel snapshot read fresh per call
// (v11 AiJobService::scopeConfigFor(ai_content)): driver/endpoint/secret/model/
// max_output_tokens/timeout_seconds. Zero values mean "not configured" and are
// interpreted fail-closed (empty secret/endpoint → assistant_no_key).
type EnhanceConfig struct {
	Driver          string
	Endpoint        string
	Secret          string
	Model           string
	MaxOutputTokens int
	TimeoutSeconds  float64
}

// EnhanceConfigProvider returns the resolved ai_content channel, read fresh per
// call. A nil provider yields the zero EnhanceConfig (fail-closed).
type EnhanceConfigProvider func() EnhanceConfig

// PluginEnabled reports whether the aicontent plugin is active (plugin.status ==
// 2 — v11 pluginEnabled). Production queries the plugin table; tests pass a
// fixed bool.
type PluginEnabled func() bool

// Language returns ai_content.language (default "zh-cn"), the output language
// for the enhance prompt (v11 config ai_content.language). Production reads the
// config; tests pass a fixed value.
type Language func() string

// BudgetGuard is the site-level daily-call budget boundary (budget.Service
// satisfies it): AssertDailyCallBudget counts one call and rejects at/over the
// ceiling (ai_daily_quota_exceeded); ClampOutputTokens / CostForOutputTokens /
// RecordSpend meter the single call's output cap and its spend.
type BudgetGuard interface {
	ClampOutputTokens(ctx context.Context, scope string, requested int) int
	AssertDailyCallBudget(ctx context.Context, scope string) error
	CostForOutputTokens(scope string, outputTokens int) int
	RecordSpend(ctx context.Context, scope string, costCents int) error
}

// EnhanceStatus is GET /admin/ai/content/enhance's response (v11 status()):
// available = plugin enabled && channel has secret + endpoint.
type EnhanceStatus struct {
	Available bool `json:"available"`
}

// EnhanceResult is POST /admin/ai/content/enhance's response (v11 enhance()).
type EnhanceResult struct {
	Text string `json:"text"`
}

// EnhanceService implements AiContentEnhanceService.
type EnhanceService struct {
	plugin   PluginEnabled
	language Language
	config   EnhanceConfigProvider
	rate     RateLimiter
	budget   BudgetGuard
	driver   driver.Driver
}

// NewEnhance returns an EnhanceService over the injected boundaries. A nil
// plugin gate fails closed (plugin_not_enabled); a nil language defaults to
// "zh-cn"; a nil config fails closed (assistant_no_key); a nil rate limiter
// falls back to the in-memory limiter; a nil budget rejects every call
// (ai_daily_quota_exceeded); a nil driver fails assistant_upstream_failed.
func NewEnhance(plugin PluginEnabled, language Language, config EnhanceConfigProvider, rate RateLimiter, budgetGuard BudgetGuard, drv driver.Driver) *EnhanceService {
	if plugin == nil {
		plugin = func() bool { return false }
	}
	if language == nil {
		language = func() string { return enhanceDefaultLang }
	}
	if config == nil {
		config = func() EnhanceConfig { return EnhanceConfig{} }
	}
	if rate == nil {
		rate = NewMemoryRateLimiter()
	}
	if budgetGuard == nil {
		budgetGuard = failClosedBudget{}
	}
	if drv == nil {
		drv = failClosedDriver{}
	}
	return &EnhanceService{plugin: plugin, language: language, config: config, rate: rate, budget: budgetGuard, driver: drv}
}

// Status implements GET /admin/ai/content/enhance (v11 status()): the edit-page
// polish button is shown only when the aicontent plugin is active and the
// ai_content channel has a secret and endpoint.
func (s *EnhanceService) Status() EnhanceStatus {
	return EnhanceStatus{Available: s.plugin() && channelConfigured(s.config())}
}

// Enhance implements POST /admin/ai/content/enhance (v11 enhance()): plugin
// gate → 30/min rate limit → empty draft 422 → channel credentials → daily call
// budget → build prompt → one driver call → record spend → trim reply. It never
// writes the content table and never records an ai_task (v10 same).
func (s *EnhanceService) Enhance(ctx context.Context, adminID int64, draft, field, title, contentType string) (EnhanceResult, error) {
	if !s.plugin() {
		return EnhanceResult{}, ErrPluginNotEnabled
	}
	if err := s.rate.Assert(ctx, enhanceRateDomain, adminIdentity(adminID), enhancePerMinute, enhanceRateWindow); err != nil {
		return EnhanceResult{}, err
	}

	draft = strings.TrimSpace(draft)
	if draft == "" {
		return EnhanceResult{}, ErrValidation
	}

	cfg := s.config()
	if !channelConfigured(cfg) {
		return EnhanceResult{}, ErrAssistantNoKey
	}

	if err := s.budget.AssertDailyCallBudget(ctx, budget.ScopeAIContent); err != nil {
		return EnhanceResult{}, mapBudgetErr(err)
	}

	prompt := BuildEnhancePrompt(draft, field, title, contentType, s.language())

	result, err := s.driver.Complete(ctx, driver.Request{
		Endpoint:        cfg.Endpoint,
		Secret:          cfg.Secret,
		Model:           cfg.Model,
		Prompt:          prompt,
		MaxOutputTokens: s.budget.ClampOutputTokens(ctx, budget.ScopeAIContent, cfg.MaxOutputTokens),
		TimeoutSeconds:  cfg.TimeoutSeconds,
		Driver:          cfg.Driver,
		// v11 AiContentEnhanceService constructs AiCompletionRequest without
		// overriding includeMaxTokensInPayload, so the clamped max_output_tokens
		// is emitted as max_tokens (default true).
		IncludeMaxTokensInPayload: true,
	})
	if err != nil {
		if errors.Is(err, driver.ErrTestEnvironmentBlocked) {
			return EnhanceResult{}, err
		}
		return EnhanceResult{}, ErrAssistantUpstreamFailed
	}

	costCents := s.budget.CostForOutputTokens(budget.ScopeAIContent, result.OutputTokens)
	if err := s.budget.RecordSpend(ctx, budget.ScopeAIContent, costCents); err != nil {
		return EnhanceResult{}, mapBudgetErr(err)
	}

	text := strings.TrimSpace(result.Text)
	if text == "" {
		return EnhanceResult{}, ErrAssistantUpstreamFailed
	}

	return EnhanceResult{Text: text}, nil
}

// BuildEnhancePrompt ports v11 AiContentEnhanceService::buildPrompt verbatim:
// field=content → "full description", otherwise "short summary";
// contentType=article → "article", otherwise "video/film"; language starting
// with "zh" → Chinese, otherwise "Write in <UPPERCASE>.".
func BuildEnhancePrompt(draft, field, title, contentType, language string) string {
	typeLabel := "video/film"
	if contentType == "article" {
		typeLabel = "article"
	}
	fieldLabel := "short summary"
	if field == "content" {
		fieldLabel = "full description"
	}
	langInstruction := "Write in " + strings.ToUpper(language) + "."
	if strings.HasPrefix(language, "zh") {
		langInstruction = "Write in Chinese (中文)."
	}

	titleClause := ""
	if title != "" {
		titleClause = " titled \"" + title + "\""
	}

	return "You are a professional content editor for a media platform.\n\n" +
		"The user has written a draft " + fieldLabel + " for a " + typeLabel + titleClause + ".\n\n" +
		"Draft:\n" + draft + "\n\n" +
		"Please enhance this draft: fix grammar, improve clarity, make it more engaging and professional. " +
		"Keep the same meaning and approximate length. " + langInstruction + " " +
		"Return ONLY the enhanced text with no explanation, no quotes, no prefix."
}

// channelConfigured mirrors v11 configured(): the ai_content channel must have a
// non-empty secret and endpoint.
func channelConfigured(cfg EnhanceConfig) bool {
	return strings.TrimSpace(cfg.Secret) != "" && strings.TrimSpace(cfg.Endpoint) != ""
}

// mapBudgetErr maps a budget-package failure to this package's sentinel:
// ai_daily_quota_exceeded → ErrAiDailyQuotaExceeded, anything else (a Valkey
// failure) → ErrDependencyUnavailable (fail closed).
func mapBudgetErr(err error) error {
	if budget.Code(err) == budget.CodeDailyQuotaExceeded {
		return ErrAiDailyQuotaExceeded
	}
	return ErrDependencyUnavailable
}

type failClosedBudget struct{}

func (failClosedBudget) ClampOutputTokens(context.Context, string, int) int { return 1 }
func (failClosedBudget) AssertDailyCallBudget(context.Context, string) error {
	return ErrAiDailyQuotaExceeded
}
func (failClosedBudget) CostForOutputTokens(string, int) int { return 0 }
func (failClosedBudget) RecordSpend(context.Context, string, int) error {
	return ErrDependencyUnavailable
}
