package assistant

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

// editor-assist constants (v11 EditorAssistService). The rate limit is fixed at
// 30/60s per admin and is deliberately not configurable (v10 照抄).
const (
	editorRateDomain      = "admin_editor_assist"
	editorRateWindow      = 60
	editorRatePerWindow   = 30
	editorMaxPromptLength = 32000
	editorAnthropicMaxTok = 4096
	editorOpenAITemp      = 0.7
	editorMinTimeout      = 5.0
)

// EditorConfig is the resolved ai_seo config snapshot read fresh per call (v11
// EditorAssistService reads ConfigService::SCOPE = ai_seo only — never
// admin_assistant). Zero values mean "not configured" and are interpreted
// fail-closed.
type EditorConfig struct {
	Enabled  bool
	Provider string // "openai" or "claude"
	Model    string
	APIBase  string
	APIKey   string
	Timeout  float64 // seconds
}

// EditorConfigProvider returns the resolved ai_seo config, read fresh per call.
// A nil provider yields the zero EditorConfig (fail-closed: disabled).
type EditorConfigProvider func() EditorConfig

// EditorResult is POST /admin/ai/editor-assist's response (v11 generate()).
type EditorResult struct {
	Text string `json:"text"`
}

// EditorService implements EditorAssistService.
type EditorService struct {
	config EditorConfigProvider
	rate   RateLimiter
	driver driver.Driver
	log    OutcomeLogger
}

// NewEditor returns an EditorService over the injected boundaries. A nil config
// fails closed (editor_ai_disabled); a nil rate limiter falls back to the
// in-memory limiter; a nil driver fails assistant_upstream_failed; a nil logger
// is a no-op.
func NewEditor(config EditorConfigProvider, rate RateLimiter, drv driver.Driver, log OutcomeLogger) *EditorService {
	if config == nil {
		config = func() EditorConfig { return EditorConfig{} }
	}
	if rate == nil {
		rate = NewMemoryRateLimiter()
	}
	if drv == nil {
		drv = failClosedDriver{}
	}
	if log == nil {
		log = func(int64, string, string) {}
	}
	return &EditorService{config: config, rate: rate, driver: drv, log: log}
}

// Generate implements POST /admin/ai/editor-assist (v11 generate()): enabled →
// api_key → fixed 30/min rate limit → truncate both prompts to 32000 chars →
// both-empty 422 → provider split (claude → Anthropic shape; otherwise
// OpenAI-compatible) → one driver call → trim reply.
func (s *EditorService) Generate(ctx context.Context, adminID int64, rawSystemPrompt, rawUserPrompt string) (EditorResult, error) {
	cfg := s.config()

	if !cfg.Enabled {
		return EditorResult{}, ErrEditorAiDisabled
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return EditorResult{}, ErrAssistantNoKey
	}

	if err := s.rate.Assert(ctx, editorRateDomain, adminIdentity(adminID), editorRatePerWindow, editorRateWindow); err != nil {
		return EditorResult{}, err
	}

	systemPrompt := truncateRunes(strings.TrimSpace(rawSystemPrompt), editorMaxPromptLength)
	userPrompt := truncateRunes(strings.TrimSpace(rawUserPrompt), editorMaxPromptLength)
	if systemPrompt == "" && userPrompt == "" {
		return EditorResult{}, ErrValidation
	}

	driverCode := driver.DriverOpenAICompatible
	if cfg.Provider == "claude" {
		driverCode = driver.DriverAnthropic
	}

	// v11: Anthropic carries the system field only when both prompts are
	// non-empty; OpenAI-compatible carries it whenever non-empty (already "").
	bothNonEmpty := systemPrompt != "" && userPrompt != ""
	systemForRequest := systemPrompt
	if driverCode == driver.DriverAnthropic && !bothNonEmpty {
		systemForRequest = ""
	}

	var temperature *float64
	if driverCode == driver.DriverOpenAICompatible {
		t := editorOpenAITemp
		temperature = &t
	}

	result, err := s.driver.Complete(ctx, driver.Request{
		Endpoint:        strings.TrimRight(cfg.APIBase, "/") + endpointTail(driverCode),
		Secret:          cfg.APIKey,
		Model:           cfg.Model,
		Prompt:          userPrompt,
		MaxOutputTokens: editorAnthropicMaxTok,
		TimeoutSeconds:  math.Max(editorMinTimeout, cfg.Timeout),
		Driver:          driverCode,
		SystemPrompt:    systemForRequest,
		Temperature:     temperature,
		// max_tokens is emitted only for the Anthropic shape; the
		// OpenAI-compatible shape omits it (v11 includeMaxTokensInPayload=false).
		IncludeMaxTokensInPayload: driverCode != driver.DriverOpenAICompatible,
	})
	if err != nil {
		if errors.Is(err, driver.ErrTestEnvironmentBlocked) {
			return EditorResult{}, err
		}
		s.log(adminID, driverCode, "fail")
		return EditorResult{}, ErrAssistantUpstreamFailed
	}

	text := strings.TrimSpace(result.Text)
	if text == "" {
		s.log(adminID, driverCode, "fail")
		return EditorResult{}, ErrAssistantUpstreamFailed
	}

	s.log(adminID, driverCode, "ok")
	return EditorResult{Text: text}, nil
}
