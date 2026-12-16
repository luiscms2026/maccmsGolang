package chat

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Service implements the D14 chat payload builder (v11 AiChatService:
// buildPayload / recall). Cards come from the CatalogSearcher boundary, the
// content text from the completion Driver (the only billable outbound), and
// the follow-up suggestions are template-generated. The driver is only called
// when the config is wired (provider=openai and api_key non-empty, v11
// AiSearchLlm::configured); otherwise the content is empty and no outbound
// happens. Every driver call is accounted into the circuit breaker via
// RecordLlmCall (best-effort).
type Service struct {
	config   ConfigProvider
	searcher CatalogSearcher
	driver   Driver
	limiter  *AiChatLimiter
	logger   Logger
}

// NewService returns a Service backed by config, searcher, driver and limiter.
// A nil config disables everything (fail-closed); a nil driver means "no
// configured model" (content empty, no outbound); a nil searcher returns no
// cards; a nil logger is replaced with a no-op logger.
func NewService(config ConfigProvider, searcher CatalogSearcher, driver Driver, limiter *AiChatLimiter, logger Logger) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if logger == nil {
		logger = nopLogger{}
	}
	return &Service{config: config, searcher: searcher, driver: driver, limiter: limiter, logger: logger}
}

// defaultModel mirrors v11 AiSearchLlm::chat's fallback model.
const defaultModel = "gpt-4o-mini"

// defaultAPIBase mirrors v11 AiSearchLlm::post's fallback base.
const defaultAPIBase = "https://api.openai.com/v1"

// maxRecallQueries is the cap on the number of queries (original + expanded
// terms) sent to the searcher, mirroring v11 `array_slice(..., 0, 6)`.
const maxRecallQueries = 6

// BuildPayload assembles the chat payload for question (v11 buildPayload):
// normalized mid, resolved response language, recalled cards, driver-generated
// content text and template-generated follow-up suggestions. It never returns
// an error for a model/recall failure — those degrade to empty content/cards,
// exactly like v11 (the gate is the only rejection point). mid is normalized
// (13→12) and limit clamped to [1,12] with default 6.
func (s *Service) BuildPayload(ctx context.Context, question string, mid, limit int) ChatResult {
	mid = NormalizeMid(mid)
	if limit <= 0 {
		limit = 6
	}
	if limit > 12 {
		limit = 12
	}

	cfg := s.config()
	lang := resolveResponseLanguage(cfg, question)
	module := ModuleForMid(mid)

	cards := s.recallCards(ctx, question, nil, mid, limit, CatalogFilter{}, true)
	content := s.requestOverview(ctx, cfg, question, lang)

	return ChatResult{
		Tag:         buildTag(module),
		CMSHit:      len(cards) > 0,
		CMSCount:    len(cards),
		Cards:       cards,
		Content:     content,
		Suggestions: buildSuggestions(question, cards, module, lang),
		Language:    lang,
		TraceID:     newTraceID(question),
	}
}

// Recall implements the card recall slice (v11 AiChatService::recall): the
// same ranking/search path as BuildPayload but with structured filtering and an
// explicit rerank toggle (the fast path passes rerank=false so no model is
// called). It returns the ranked cards truncated to limit; candidate_count and
// sources are folded into the card set. mid=0 searches the mixed modules
// (vod/art/manga).
func (s *Service) Recall(ctx context.Context, query string, terms []string, mid, limit int, f CatalogFilter, rerank bool) ([]Card, error) {
	mid = NormalizeMid(mid)
	if limit <= 0 {
		limit = 6
	}
	if limit > 12 {
		limit = 12
	}
	return s.recallCards(ctx, query, terms, mid, limit, f, rerank), nil
}

// recallCards performs the actual cross-module recall and card building.
func (s *Service) recallCards(ctx context.Context, query string, terms []string, mid, limit int, f CatalogFilter, rerank bool) []Card {
	targets := mixedMids[:]
	if mid != 0 {
		targets = []int{mid}
	}
	fetch := limit * 4
	if fetch < 24 {
		fetch = 24
	}
	queries := dedupeQueries(query, terms)

	type scored struct {
		mid int
		row CatalogRow
	}
	var combined []scored
	for _, tm := range targets {
		if s.searcher == nil {
			continue
		}
		rows, err := s.searcher.Search(ctx, tm, queries, fetch, f, rerank)
		if err != nil {
			// A failed module degrades to no rows from it (v11 catch
			// Throwable → continue); the overall payload still succeeds.
			continue
		}
		for _, r := range rows {
			combined = append(combined, scored{mid: tm, row: r})
		}
	}

	sort.SliceStable(combined, func(i, j int) bool {
		a, b := combined[i].row, combined[j].row
		if a.Score == b.Score {
			if a.Hits == b.Hits {
				return a.ID > b.ID
			}
			return a.Hits > b.Hits
		}
		return a.Score > b.Score
	})

	if len(combined) > limit {
		combined = combined[:limit]
	}

	cards := make([]Card, 0, len(combined))
	for _, c := range combined {
		cards = append(cards, buildCard(c.mid, c.row))
	}
	return cards
}

// buildCard maps a ranked row to the public card shape (v11 buildCard). The
// URL and image are produced by the catalog layer; this slice only assembles
// the fields the searcher already surfaced.
func buildCard(mid int, row CatalogRow) Card {
	return Card{
		ID:        row.ID,
		Mid:       mid,
		Name:      row.Name,
		Actor:     strings.TrimSpace(row.Actor),
		Img:       row.Pic,
		URL:       "",
		Year:      row.Year,
		UpdatedAt: row.UpdatedAt,
		Hits:      row.Hits,
		TypeID:    row.TypeID,
	}
}

// dedupeQueries merges the original query with expanded terms, trims/dedupes,
// drops empties and caps at maxRecallQueries (v11 rankedRowsForMid).
func dedupeQueries(query string, terms []string) []string {
	out := make([]string, 0, maxRecallQueries)
	seen := map[string]struct{}{}
	add := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		if _, ok := seen[q]; ok {
			return
		}
		seen[q] = struct{}{}
		if len(out) < maxRecallQueries {
			out = append(out, q)
		}
	}
	add(query)
	for _, t := range terms {
		add(t)
	}
	return out
}

// configured mirrors v11 AiSearchLlm::configured: only an openai provider with
// a non-empty API key performs outbound calls.
func configured(cfg Config) bool {
	return strings.EqualFold(strings.TrimSpace(cfg.Provider), "openai") &&
		strings.TrimSpace(cfg.APIKey) != ""
}

// requestOverview generates the content text via the driver (v11
// requestKeywordOverviewReply). It returns "" when the driver is not
// configured, or when the call fails; either way the failure is logged with a
// secret-free message and accounted into the circuit breaker.
func (s *Service) requestOverview(ctx context.Context, cfg Config, question, lang string) string {
	if !configured(cfg) || s.driver == nil {
		return ""
	}

	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = defaultModel
	}
	base := strings.TrimSpace(cfg.APIBase)
	if base == "" {
		base = defaultAPIBase
	}
	maxTokens := cfg.MaxOutputTokens
	if maxTokens < 1 {
		maxTokens = 1
	}

	system, user := overviewMessages(question, lang)
	req := CompletionRequest{
		Model:     model,
		Messages:  []Message{{Role: "system", Content: system}, {Role: "user", Content: user}},
		MaxTokens: maxTokens,
		Secret:    cfg.APIKey,
		Endpoint:  base,
	}

	result, err := s.driver.Complete(ctx, req)
	if err != nil {
		s.recordCall(ctx, cfg, false)
		s.logger.Errorf("ai_chat llm failed: %v", err)
		return ""
	}
	s.recordCall(ctx, cfg, true)
	return strings.TrimSpace(result.Text)
}

// recordCall accounts one billable call into the circuit breaker. It is
// best-effort and never fails the request.
func (s *Service) recordCall(ctx context.Context, cfg Config, ok bool) {
	if s.limiter != nil {
		s.limiter.RecordLlmCall(ctx, cfg, ok, s.logger)
	}
}

// overviewMessages builds the system/user prompt pair for the keyword overview
// (v11 requestKeywordOverviewReply, condensed). The exact wording is not a
// contract; what matters is that the driver receives non-empty messages.
func overviewMessages(question, lang string) (string, string) {
	if lang == "zh" {
		return "你是影视与文娱内容的助理，只用简体中文作答。",
			fmt.Sprintf("用户输入的关键词或短语：「%s」\n请用 2～4 句简短说明：它通常指什么、常见于什么语境（类型或含义层面即可）。\n要求：语气自然；不要提到数据库、站内、站外、是否搜到结果或链接；不要编造具体未经验证的剧情细节；总字数约 120 字以内。", question)
	}
	return "You help visitors of an entertainment/media site. Reply only in English.",
		fmt.Sprintf("Keyword or phrase: \"%s\"\nWrite 2-4 short sentences: what it usually refers to and in what context (genre/meaning level is enough).\nRules: natural tone; do not mention databases, on-site/off-site search, whether anything was found, or links; do not invent specific unverified plot facts.", question)
}

// buildSuggestions builds the follow-up questions (v11 buildSuggestions).
func buildSuggestions(question string, cards []Card, module, lang string) []string {
	var out []string
	if len(cards) > 0 && cards[0].Name != "" {
		if lang == "zh" {
			out = append(out, "推荐更多类似《"+cards[0].Name+"》的内容")
			out = append(out, "《"+cards[0].Name+"》还有哪些相关作品？")
		} else {
			out = append(out, "Recommend more content like "+cards[0].Name)
			out = append(out, "What other works are related to "+cards[0].Name+"?")
		}
	}
	prefix := "继续搜索："
	if lang != "zh" {
		prefix = "Continue searching: "
	}
	out = append(out, prefix+question+" "+buildTag(module))
	return uniqueStrings(out)
}

func uniqueStrings(in []string) []string {
	seen := map[string]struct{}{}
	out := in[:0]
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// buildTag maps a module to the chat tag (v11 buildTag). plot → vod, and only
// a known module survives; otherwise "default".
func buildTag(module string) string {
	module = strings.ToLower(module)
	if module == "plot" {
		module = "vod"
	}
	switch module {
	case "mixed", "vod", "art", "topic", "actor", "role", "website", "manga":
		return "tag_" + module
	default:
		return "tag_default"
	}
}

// newTraceID builds a synthetic trace id (v11 buildPayload trace_id).
func newTraceID(question string) string {
	return fmt.Sprintf("chat_%s_%s", time.Now().Format("20060102_150405"), hex8(question))
}

func hex8(s string) string {
	sum := sha256Hex(s)
	if len(sum) > 8 {
		return sum[:8]
	}
	return sum
}
