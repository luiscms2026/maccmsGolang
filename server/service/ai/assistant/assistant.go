// Package assistant implements the D14 admin-console AI slices that are wired
// behind the admin authentication boundary and never touch the front-facing
// SSR/member paths:
//
//   - AdminAssistantService (GET /admin/ai/assistant/status, POST
//     /admin/ai/assistant/chat — v11 app/common/service/ai/AdminAssistantService.php):
//     the floating "?" helper. It reads the admin_assistant config scope (with
//     optional ai_search credential inheritance), enforces access_scope=super
//     (only admins holding the '*' permission), rate-limits per admin, sanitizes
//     the question/history, detects pasted secrets, retrieves the top chunks
//     from the read-only markdown knowledge base, assembles a system prompt
//     (environment snapshot + optional menu labels) and performs one LLM call.
//   - EditorAssistService (POST /admin/ai/editor-assist — v11
//     app/common/service/ai/EditorAssistService.php): the rich-text editor
//     write/continue proxy. It reads only the ai_seo scope (independent of
//     admin_assistant), rate-limits at a fixed 30/min per admin, and splits the
//     outbound shape between Anthropic (provider=claude) and OpenAI-compatible.
//   - EnhanceService (GET/POST /admin/ai/content/enhance — v11
//     app/common/service/ai/AiContentEnhanceService.php): the edit-page field
//     polish. It gates on the aicontent plugin (status=2), the ai_content
//     channel credentials, the daily call budget and a 30/min per-admin rate
//     limit; it never writes the content table and never records an ai_task.
//
// Every outbound call goes through the ai/driver contract (driver.Driver), and
// the daily-call ceiling through a BudgetGuard boundary (satisfied by
// ai/budget.Service). The package is pure logic over injected boundaries: no
// MySQL / Valkey / network / real model call happens here, and tests run
// against driver.FakeDriver, the in-memory rate limiter and fixed config
// snapshots. The HTTP routes, AdminAuth (401) middleware, Casbin '*' resolution
// (Admin.HasStar), the real SocialRateLimiter, the resolved config scopes and
// the production AiClient are left to the integrator.
package assistant

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

// Admin is the minimal admin identity the service needs (v11 Admin). HasStar is
// the resolved `hasPermission('*')` result: the integrator resolves the Casbin
// check (a super-admin holds the '*' permission point) before calling — this
// package only consumes the boolean.
type Admin struct {
	ID      int64
	HasStar bool
}

// admin_assistant constants (v11 AdminAssistantService). The knowledge base,
// prompts and rate limits are fixed per the v10/v11 contract; none of them are
// runtime-writable.
const (
	// DefaultAPIBase / DefaultModel are the v10 factory fallbacks applied after
	// credential inheritance still leaves the value empty.
	DefaultAPIBase = "https://api.openai.com/v1"
	DefaultModel   = "gpt-4o-mini"

	rateDomainAssistant = "admin_assistant_chat"
	rateWindowSeconds   = 60
	maxQuestionLength   = 4000
	maxHistoryItems     = 10
	maxHistoryLength    = 8000
	minRetrieveChunks   = 1
	maxRetrieveChunks   = 12
	minMaxTokens        = 256
	maxMaxTokens        = 4096
	minTimeoutSeconds   = 8.0
	openAITemperature   = 0.3
	maxMenuLabels       = 400
	maxMenuLabelLength  = 120
	accessScopeSuper    = "super"
)

// Config is the resolved admin_assistant config snapshot the service reads
// fresh per call (v11 AdminAssistantService::mergedConfig is applied by the
// integrator via ConfigProvider — see below; the provider returns raw values
// and the service applies the ai_search inheritance + factory defaults). Zero
// values mean "not configured" and are interpreted fail-closed.
type Config struct {
	Enabled                bool
	AccessScope            string // "all" (default) or "super"
	UseAISearchCredentials bool
	Provider               string // "openai" or "claude"
	Model                  string
	APIBase                string
	APIKey                 string
	Timeout                float64 // seconds
	MaxTokens              int
	IncludeEnvSnapshot     bool
	RatePerMinute          int
	RetrieveChunks         int

	// ai_search inheritance source (read only when UseAISearchCredentials).
	SearchAPIBase string
	SearchAPIKey  string
	SearchModel   string
}

// ConfigProvider returns the raw admin_assistant config, read fresh per call.
// A nil provider yields the zero Config (fail-closed: disabled, no key).
type ConfigProvider func() Config

// EnvSnapshot returns the include_env_snapshot environment snapshot as a map of
// non-secret scalars (lang, site_name, template_dir, cache_type,
// search_frontend, …). It is consulted only when Config.IncludeEnvSnapshot is
// true. A nil provider yields an empty snapshot (the prompt then carries no
// snapshot entries, but still renders the "Environment snapshot:" heading).
type EnvSnapshot func() map[string]any

// OutcomeLogger records one structured success/failure outcome
// (admin_id, provider, result) — v11 logOutcome. It never receives the
// question, history, prompt body or secret. A nil logger is a no-op.
type OutcomeLogger func(adminID int64, provider, result string)

// StatusResult is GET /admin/ai/assistant/status's response (v11 status()).
type StatusResult struct {
	Enabled bool `json:"enabled"`
}

// Citation is one knowledge-base reference attached to a chat reply (v11
// citations entry: file + title, never the content).
type Citation struct {
	File  string `json:"file"`
	Title string `json:"title"`
}

// ChatResult is POST /admin/ai/assistant/chat's response (v11 chat()).
type ChatResult struct {
	Reply     string     `json:"reply"`
	Citations []Citation `json:"citations"`
}

// HistoryInput is one raw history item (v11 chat history entry). The HTTP
// adapter coerces the JSON role/content to strings before calling; the service
// re-sanitizes (role whitelist, strip tags, length) defensively.
type HistoryInput struct {
	Role    string
	Content string
}

// Service implements AdminAssistantService.
type Service struct {
	config ConfigProvider
	docs   LoadDocs
	rate   RateLimiter
	driver driver.Driver
	env    EnvSnapshot
	log    OutcomeLogger
}

// New returns a Service over the injected boundaries. Any nil dependency fails
// closed rather than silently degrading:
//
//   - nil config → zero Config → assistant_disabled (never enabled);
//   - nil docs → empty knowledge base (no citations, generic prompt);
//   - nil rate limiter → an in-memory limiter (local dev only);
//   - nil driver → every call fails assistant_upstream_failed;
//   - nil env → empty snapshot;
//   - nil logger → no-op.
//
// Production wires the resolved admin_assistant ConfigProvider, DirDocs(...)
// for the read-only knowledge base, the shared SocialRateLimiter, the real
// driver, the config-derived EnvSnapshot and the structured OutcomeLogger.
func New(config ConfigProvider, docs LoadDocs, rate RateLimiter, drv driver.Driver, env EnvSnapshot, log OutcomeLogger) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if docs == nil {
		docs = func() []Doc { return nil }
	}
	if rate == nil {
		rate = NewMemoryRateLimiter()
	}
	if drv == nil {
		drv = failClosedDriver{}
	}
	if env == nil {
		env = func() map[string]any { return nil }
	}
	if log == nil {
		log = func(int64, string, string) {}
	}
	return &Service{config: config, docs: docs, rate: rate, driver: drv, env: env, log: log}
}

// Status implements GET /admin/ai/assistant/status (v11 status()): the
// access_scope=super gate applies to status exactly as it does to chat, then
// enabled = admin_assistant.enabled && merged api_key != "".
func (s *Service) Status(_ context.Context, admin Admin) (StatusResult, error) {
	cfg := mergeConfig(s.config())
	if err := assertAccessAllowed(admin, cfg.AccessScope); err != nil {
		return StatusResult{}, err
	}
	return StatusResult{Enabled: isEnabledFromConfig(cfg)}, nil
}

// Chat implements POST /admin/ai/assistant/chat (v11 chat()), in the exact v11
// order: merge config → access gate → enabled → api_key → rate limit → sanitize
// question → empty 422 → secret-paste 422 → sanitize history → sanitize menu
// labels → retrieve → assemble system prompt → one driver call → trim reply.
func (s *Service) Chat(ctx context.Context, admin Admin, question string, history []HistoryInput, locale *string, menuLabels []string) (ChatResult, error) {
	cfg := mergeConfig(s.config())

	if err := assertAccessAllowed(admin, cfg.AccessScope); err != nil {
		return ChatResult{}, err
	}
	if !cfg.Enabled {
		return ChatResult{}, ErrAssistantDisabled
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return ChatResult{}, ErrAssistantNoKey
	}

	rateLimit := max(1, cfg.RatePerMinute)
	if err := s.rate.Assert(ctx, rateDomainAssistant, adminIdentity(admin.ID), rateLimit, rateWindowSeconds); err != nil {
		return ChatResult{}, err
	}

	q := sanitizeQuestion(question)
	if q == "" {
		return ChatResult{}, ErrValidation
	}
	if looksLikeSecretPaste(q) {
		return ChatResult{}, ErrAssistantSecretPaste
	}

	hist := sanitizeHistory(history)
	labels, err := sanitizeMenuLabels(menuLabels)
	if err != nil {
		return ChatResult{}, err
	}

	docs := s.docs()
	retrieved := retrieveFrom(docs, q, clampRetrieveChunks(cfg.RetrieveChunks))

	envSnapshot := map[string]any{}
	if cfg.IncludeEnvSnapshot {
		envSnapshot = s.env()
	}
	if locale != nil && len(envSnapshot) > 0 {
		envSnapshot["admin_ui_locale"] = *locale
	}
	systemPrompt := buildSystemPrompt(retrieved, envSnapshot, locale, labels)

	driverCode := driver.DriverOpenAICompatible
	if cfg.Provider == "claude" {
		driverCode = driver.DriverAnthropic
	}

	var temperature *float64
	if driverCode == driver.DriverOpenAICompatible {
		t := openAITemperature
		temperature = &t
	}

	result, err := s.driver.Complete(ctx, driver.Request{
		Endpoint:        strings.TrimRight(cfg.APIBase, "/") + endpointTail(driverCode),
		Secret:          cfg.APIKey,
		Model:           cfg.Model,
		Prompt:          q,
		MaxOutputTokens: clampMaxTokens(cfg.MaxTokens),
		TimeoutSeconds:  math.Max(minTimeoutSeconds, cfg.Timeout),
		Driver:          driverCode,
		SystemPrompt:    systemPrompt,
		History:         hist,
		Temperature:     temperature,
		// v11 AiCompletionRequest defaults includeMaxTokensInPayload=true, so
		// the clamped single-call output cap (256..4096) is emitted as
		// max_tokens for both OpenAI-compatible and Anthropic shapes.
		IncludeMaxTokensInPayload: true,
	})
	if err != nil {
		// Test-environment guard is not an upstream failure: rethrow so the
		// caller sees the real cause (v11 re-throws AiTestEnvironmentBlockedException).
		if errors.Is(err, driver.ErrTestEnvironmentBlocked) {
			return ChatResult{}, err
		}
		s.log(admin.ID, driverCode, "fail")
		return ChatResult{}, ErrAssistantUpstreamFailed
	}

	reply := strings.TrimSpace(result.Text)
	if reply == "" {
		s.log(admin.ID, driverCode, "fail")
		return ChatResult{}, ErrAssistantUpstreamFailed
	}

	s.log(admin.ID, driverCode, "ok")
	return ChatResult{Reply: reply, Citations: citations(retrieved)}, nil
}

// ───────────────────── config merge & access gate ─────────────────────

// mergeConfig applies v11 mergedConfig(): ai_search credential inheritance
// (only when use_ai_search_credentials and the local field is empty), then the
// v10 factory defaults for api_base/model. It never copies the search api_key
// into a log or result — the merged value only feeds the driver request.
func mergeConfig(cfg Config) Config {
	if cfg.UseAISearchCredentials {
		if cfg.APIBase == "" {
			cfg.APIBase = cfg.SearchAPIBase
		}
		if cfg.APIKey == "" {
			cfg.APIKey = cfg.SearchAPIKey
		}
		if cfg.Model == "" {
			cfg.Model = cfg.SearchModel
		}
	}
	if cfg.APIBase == "" {
		cfg.APIBase = DefaultAPIBase
	}
	if cfg.Model == "" {
		cfg.Model = DefaultModel
	}
	return cfg
}

// isEnabledFromConfig mirrors v11 isEnabledFromConfig: enabled && merged
// api_key != "".
func isEnabledFromConfig(cfg Config) bool {
	return cfg.Enabled && strings.TrimSpace(cfg.APIKey) != ""
}

// assertAccessAllowed mirrors v11 assertAccessAllowed: access_scope=super
// requires the '*' permission point, otherwise 403 forbidden.
func assertAccessAllowed(admin Admin, accessScope string) error {
	if accessScope == accessScopeSuper && !admin.HasStar {
		return ErrForbidden
	}
	return nil
}

// endpointTail returns the per-driver endpoint suffix (v11 chat/editor).
func endpointTail(driverCode string) string {
	if driverCode == driver.DriverAnthropic {
		return "/messages"
	}
	return "/chat/completions"
}

// clampMaxTokens clamps the single-call output cap into [256, 4096] (v11
// max(MIN_MAX_TOKENS, min(MAX_MAX_TOKENS, cfg.max_tokens))).
func clampMaxTokens(n int) int {
	return max(minMaxTokens, min(maxMaxTokens, n))
}

// clampRetrieveChunks clamps the retrieval chunk count into [1, 12] (v11
// clampRetrieveChunks).
func clampRetrieveChunks(k int) int {
	return max(minRetrieveChunks, min(maxRetrieveChunks, k))
}

func citations(docs []Doc) []Citation {
	out := make([]Citation, len(docs))
	for i, d := range docs {
		out[i] = Citation{File: d.File, Title: d.Title}
	}
	return out
}

// ───────────────────── sanitization ─────────────────────

// tagPattern strips HTML/PHP tags the way PHP strip_tags() does for these
// inputs: everything between '<' and '>' (no allow-list). It is not a full
// HTML parser — it matches the v10/v11 practical behaviour for the assistant
// question/history inputs.
var tagPattern = regexp.MustCompile(`(?s)<[^>]*>`)

func stripTags(s string) string {
	return tagPattern.ReplaceAllString(s, "")
}

// runeLen returns the Unicode character count (mb_strlen).
func runeLen(s string) int {
	return utf8.RuneCountInString(s)
}

// truncateRunes truncates s to at most max Unicode characters (mb_substr).
func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// sanitizeQuestion implements v11 sanitizeQuestion: strip tags, trim, truncate
// to maxQuestionLength characters.
func sanitizeQuestion(question string) string {
	clean := strings.TrimSpace(stripTags(question))
	if runeLen(clean) > maxQuestionLength {
		clean = truncateRunes(clean, maxQuestionLength)
	}
	return clean
}

// sanitizeHistory implements v11 sanitizeHistory: keep only the last
// maxHistoryItems (taken before filtering), then drop any item whose role is
// not user/assistant, whose stripped content is empty, or whose content exceeds
// maxHistoryLength characters (dropped whole, never truncated).
func sanitizeHistory(history []HistoryInput) []driver.Turn {
	if len(history) > maxHistoryItems {
		history = history[len(history)-maxHistoryItems:]
	}
	out := make([]driver.Turn, 0, len(history))
	for _, item := range history {
		if item.Role != "user" && item.Role != "assistant" {
			continue
		}
		clean := strings.TrimSpace(stripTags(item.Content))
		if clean == "" || runeLen(clean) > maxHistoryLength {
			continue
		}
		out = append(out, driver.Turn{Role: item.Role, Content: clean})
	}
	return out
}

// secret-paste patterns (v11 AdminAssistantService::SECRET_PATTERNS, verbatim):
// "sk-" + 10+ alphanumerics; "api_key=" / "api-key:" + 12+ non-space (case
// insensitive); "BEGIN RSA PRIVATE KEY". The third pattern is stored without the
// PEM dashes so the source never carries a private-key marker.
var (
	secretSkPattern     = regexp.MustCompile(`sk-[A-Za-z0-9]{10,}`)
	secretAPIKeyPattern = regexp.MustCompile(`(?i)api[_-]key\s*[=:]\s*\S{12,}`)
	secretPEMPattern    = regexp.MustCompile(`BEGIN RSA PRIVATE KEY`)
)

// looksLikeSecretPaste reports whether text looks like a pasted API key/private
// key (v11 looksLikeSecretPaste). A match rejects the request before any
// outbound call.
func looksLikeSecretPaste(text string) bool {
	return secretSkPattern.MatchString(text) ||
		secretAPIKeyPattern.MatchString(text) ||
		secretPEMPattern.MatchString(text)
}

// hasDisallowedChar ports v11 FormatCharGuard::hasDisallowedChar: ASCII control
// chars (incl. NUL/tab/newline/CR) and DEL, U+2028/U+2029, and the Unicode Cf
// format category — except the three whitelisted ZWNJ (U+200C), ZWJ (U+200D)
// and soft hyphen (U+00AD). Used for menu_labels (single-line text fields).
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
		if unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// sanitizeMenuLabels implements v11 sanitizeMenuLabels: at most maxMenuLabels
// items; each must be a single-line string (no disallowed char), non-empty
// after trim and at most maxMenuLabelLength characters — any violation rejects
// the whole request (422), never truncates or drops (issue #840).
func sanitizeMenuLabels(raw []string) ([]string, error) {
	if len(raw) > maxMenuLabels {
		return nil, ErrValidation
	}
	labels := make([]string, 0, len(raw))
	for _, item := range raw {
		if hasDisallowedChar(item) {
			return nil, ErrValidation
		}
		label := strings.TrimSpace(item)
		if label == "" || runeLen(label) > maxMenuLabelLength {
			return nil, ErrValidation
		}
		labels = append(labels, label)
	}
	return labels, nil
}

// ───────────────────── knowledge retrieval ─────────────────────

// termSplitPattern splits on whitespace/punctuation (v11 extractTerms split
// regex), termPluralPattern matches an English plural to strip the trailing
// "s", hanPattern finds CJK runs for the bigram sliding window.
var (
	termSplitPattern  = regexp.MustCompile(`[\s,.!?;:，。！？；：、"'()\[\]{}「」《》]+`)
	termPluralPattern = regexp.MustCompile(`^[a-z]{2,}s$`)
	hanPattern        = regexp.MustCompile(`\p{Han}+`)
)

// retrieveFrom implements v11 retrieveFrom: score every document (whole-sentence
// hit +24; each term hit +3 if the term is longer than 2 characters else +2;
// plus min(10, matched term count)), drop zero-score documents, sort by score
// desc then original index asc, and return the top k. When every score is zero,
// fall back to the original order's first k documents. k is clamped by the
// caller.
func retrieveFrom(docs []Doc, question string, k int) []Doc {
	questionLower := strings.ToLower(strings.TrimSpace(question))
	terms := extractTerms(question)

	type scored struct {
		index int
		score int
		doc   Doc
	}
	rows := make([]scored, 0, len(docs))
	for i, d := range docs {
		contentLower := strings.ToLower(d.Title + "\n" + d.Content)
		rows = append(rows, scored{
			index: i,
			score: scoreDocument(questionLower, terms, contentLower),
			doc:   d,
		})
	}

	nonZero := make([]scored, 0, len(rows))
	for _, r := range rows {
		if r.score > 0 {
			nonZero = append(nonZero, r)
		}
	}
	if len(nonZero) == 0 {
		if k >= len(docs) {
			return docs
		}
		return docs[:k]
	}

	sort.SliceStable(nonZero, func(a, b int) bool {
		if nonZero[a].score != nonZero[b].score {
			return nonZero[a].score > nonZero[b].score
		}
		return nonZero[a].index < nonZero[b].index
	})
	if k > len(nonZero) {
		k = len(nonZero)
	}
	out := make([]Doc, 0, k)
	for _, r := range nonZero[:k] {
		out = append(out, r.doc)
	}
	return out
}

// scoreDocument implements v11 scoreDocument for one document.
func scoreDocument(questionLower string, terms []string, contentLower string) int {
	score := 0
	if questionLower != "" && strings.Contains(contentLower, questionLower) {
		score += 24
	}
	matched := 0
	for _, term := range terms {
		if term == "" || !strings.Contains(contentLower, term) {
			continue
		}
		matched++
		if runeLen(term) > 2 {
			score += 3
		} else {
			score += 2
		}
	}
	return score + min(10, matched)
}

// extractTerms implements v11 extractTerms: lowercased words split on
// whitespace/punctuation, English plurals de-suffixed ("s"), and CJK bigram
// sliding windows, deduplicated. The whole sentence itself is handled separately
// by scoreDocument and is not added here.
func extractTerms(question string) []string {
	lower := strings.ToLower(strings.TrimSpace(question))
	if lower == "" {
		return nil
	}

	var terms []string
	for _, part := range termSplitPattern.Split(lower, -1) {
		if part == "" {
			continue
		}
		terms = append(terms, part)
		if termPluralPattern.MatchString(part) {
			terms = append(terms, part[:len(part)-1])
		}
	}

	for _, run := range hanPattern.FindAllString(lower, -1) {
		rs := []rune(run)
		for i := 0; i+1 < len(rs); i++ {
			terms = append(terms, string(rs[i:i+2]))
		}
	}

	return dedupeTerms(terms)
}

func dedupeTerms(terms []string) []string {
	seen := make(map[string]struct{}, len(terms))
	out := make([]string, 0, len(terms))
	for _, t := range terms {
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

// ───────────────────── system prompt assembly ─────────────────────

// buildSystemPrompt implements v11 buildSystemPrompt: the fixed assistant
// preamble, the locale directive, the optional ADMIN_MENU_LABELS block, the
// environment snapshot (sorted keys for determinism) and the knowledge-base
// excerpts. It never receives the api_key or endpoint — only non-secret
// snapshot scalars and the retrieved documents.
func buildSystemPrompt(docs []Doc, envSnapshot map[string]any, locale *string, menuLabels []string) string {
	var b strings.Builder

	b.WriteString("You are the maccms v11 admin backend assistant embedded in the admin console.\n")
	b.WriteString("Answer only based on the knowledge base excerpts and environment snapshot below; never fabricate menu names, page names, or configuration keys that do not literally appear in the excerpts.\n")
	b.WriteString("Never ask for, request, or repeat back any API key, password, secret, or other credential, even if the administrator provides one.\n")
	b.WriteString("You cannot perform any action in the admin backend yourself; only describe the steps the administrator should take.\n")
	if locale != nil {
		fmt.Fprintf(&b, "Always reply in the admin backend's current UI language (%s), unless the administrator explicitly asks for another language.\n", *locale)
	} else {
		b.WriteString("Always reply in the admin backend's current language, indicated by the \"lang\" field in the environment snapshot below.\n")
	}

	if len(menuLabels) > 0 {
		b.WriteString("ADMIN_MENU_LABELS lists the exact sidebar menu titles for this admin UI language, one \"Group → Item\" per line.\n")
		b.WriteString("For every admin path you mention, use ADMIN_MENU_LABELS text only; if the knowledge base names a menu in another language or wording, map it to the matching ADMIN_MENU_LABELS entry.\n")
		b.WriteString("Do not invent or guess menu wording; only use ADMIN_MENU_LABELS plus logical \" → \" joins between a parent sidebar group and its submenu.\n")
		b.WriteString("\n")
		loc := "unknown"
		if locale != nil {
			loc = *locale
		}
		fmt.Fprintf(&b, "ADMIN_MENU_LABELS (locale=%s):\n", loc)
		for _, label := range menuLabels {
			b.WriteString("- " + label + "\n")
		}
	}

	b.WriteString("\n")
	b.WriteString("Environment snapshot:\n")
	for _, key := range sortedKeys(envSnapshot) {
		fmt.Fprintf(&b, "- %s: %s\n", key, formatSnapshotValue(envSnapshot[key]))
	}
	b.WriteString("\n")
	b.WriteString("Knowledge base excerpts:\n")
	for _, d := range docs {
		fmt.Fprintf(&b, "## %s (%s)\n", d.Title, d.File)
		b.WriteString(d.Content)
		b.WriteString("\n\n")
	}

	return b.String()
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// formatSnapshotValue renders one snapshot value (v11: bool → "true"/"false",
// scalar → its string form).
func formatSnapshotValue(v any) string {
	if b, ok := v.(bool); ok {
		if b {
			return "true"
		}
		return "false"
	}
	return fmt.Sprint(v)
}

// ───────────────────── fail-closed fallback driver ─────────────────────

type failClosedDriver struct{}

func (failClosedDriver) Complete(context.Context, driver.Request) (driver.Result, error) {
	return driver.Result{}, &driver.ResponseInvalidError{Reason: "no driver wired"}
}
