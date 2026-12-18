// Package suggest implements the D14 front-end AI find-movie input suggestion
// slice (`GET /api/ai/suggest`, v11 AiSuggestService.php +
// AiResponses::suggest, issue #1178). Every returned item is a clickable
// suggestion carrying an executable `plan` that the front end posts verbatim to
// `POST /api/ai/responses`.
//
// Behaviour, mirroring v11 AiSuggestService::suggest and AiResponses::suggest:
//
//   - the endpoint is on only when `ai_search.enabled` and
//     `ai_search.responses_enabled` are both true (v11
//     AiResponsesService::enabled); otherwise 404 not_found.
//   - the only query key is `q`; any extra key, or a `q` that is not a single
//     string, is 422 validation_failed.
//   - with no `q` (empty), the result is the admin manual hot words
//     (legacy.search_hot) plus the log-aggregated hot words, up to 8.
//   - with a `q`, the result is the visible movie titles whose name starts with
//     `q` (hits DESC, id DESC; status=1, recycled_at IS NULL, not under a
//     disabled type) first, then the hot words containing `q` (case-insensitive),
//     up to 8.
//   - every item's plan is `{input: text, metadata: {search_mode: "fast"}}`
//     (v11 AiResponsesService::MODE_FAST).
//   - the list is de-duplicated by lower-cased text (titles win over hot words)
//     and truncated to 8.
//   - per-client-IP fixed-window rate limit (search.suggest_rate_ip /
//     search.suggest_rate_window_sec); over the limit returns an empty list
//     (200, no error); Valkey unavailable passes through (fail-open).
//
// The package is self-contained and side-effect free. Persistence and the rate
// store are expressed through narrow interfaces (TitleFinder, HotWordProvider,
// RateStore) so the integrator can plug the vod table, the search hot-word
// services and the shared Valkey client without editing this package; tests run
// against in-memory stand-ins. The HTTP adapter and route registration are out
// of scope (V23990 is not wired yet) — a component is not the whole site.
package suggest

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Limit mirrors AiSuggestService::LIMIT.
const Limit = 8

// MaxQueryLen mirrors AiSuggestService::suggest's mb_substr(trim($q), 0, 40).
const MaxQueryLen = 40

// DefaultHotDays mirrors the suggest service's hotWords(self::LIMIT, 30) days
// window.
const DefaultHotDays = 30

// ModeFast is the search mode injected into every item's plan
// (v11 AiResponsesService::MODE_FAST). It is the literal value the
// /api/ai/responses endpoint accepts in metadata.search_mode.
const ModeFast = "fast"

// Kind values mirroring v11's `$kind`.
const (
	KindTitle = "title"
	KindHot   = "hot"
)

// Machine codes (v11 ErrorCode strings).
const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
)

// Error is a structured pre-flight rejection. Code carries the v11 ErrorCode
// machine string, Status the mapped HTTP status.
type Error struct {
	Code   string
	Status int
}

func (e *Error) Error() string { return e.Code }

// Sentinel rejections, returned directly (never minted ad hoc) so errors.Is
// works.
var (
	// ErrDisabled mirrors not_found (404): ai_search.enabled or
	// ai_search.responses_enabled is off.
	ErrDisabled = &Error{Code: CodeNotFound, Status: 404}
	// ErrValidationFailed mirrors validation_failed (422): an extra query key
	// or a non-string q.
	ErrValidationFailed = &Error{Code: CodeValidationFailed, Status: 422}
)

// Code returns the machine code of err, or "" if err is not a suggest Error.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Status returns the mapped HTTP status of err, or 0 if err is not a suggest
// Error.
func Status(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// Metadata is the plan's metadata object
// (v11 ['metadata' => ['search_mode' => MODE_FAST]]).
type Metadata struct {
	SearchMode string `json:"search_mode"`
}

// Plan is the executable request body the front end posts to
// /api/ai/responses (v11 ['input' => $text, 'metadata' => ['search_mode' =>
// 'fast']]).
type Plan struct {
	Input    string   `json:"input"`
	Metadata Metadata `json:"metadata"`
}

// Item is one suggestion entry (v11 ['text','kind','id?','plan']).
type Item struct {
	Text string `json:"text"`
	Kind string `json:"kind"`
	ID   *int32 `json:"id,omitempty"`
	Plan Plan   `json:"plan"`
}

// Result is the suggest response body (v11 ['items' => [...]]).
type Result struct {
	Items []Item `json:"items"`
}

// Input carries one GET /api/ai/suggest request's inputs.
type Input struct {
	// Q is the raw query string (may be empty).
	Q string
	// IP is the client IP used for the rate-limit bucket; an empty IP skips it.
	IP string
}

// Service implements the D14 AI suggest slice.
type Service struct {
	config ConfigProvider
	titles TitleFinder
	hot    HotWordProvider
	rate   RateStore
	now    func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the wall clock (rate-window bucketing). Tests use it for
// deterministic window rollover.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// New returns a Service. A nil config fails closed (disabled); a nil titles
// finder yields no title items; a nil hot provider yields no hot words; a nil
// rate store passes the rate gate through (fail-open).
func New(config ConfigProvider, titles TitleFinder, hot HotWordProvider, rate RateStore, opts ...Option) *Service {
	s := &Service{config: config, titles: titles, hot: hot, rate: rate, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	if s.config == nil {
		s.config = func() Config { return Config{} }
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s
}

// Enabled reports whether the suggest endpoint is on (v11
// AiResponsesService::enabled): ai_search.enabled AND
// ai_search.responses_enabled. A false result is mapped to 404 not_found
// (ErrDisabled) by the HTTP adapter.
func (s *Service) Enabled() bool {
	cfg := s.config()
	return cfg.Enabled && cfg.ResponsesEnabled
}

// ValidateQuery mirrors the v11 controller's query gate (AiResponses::suggest):
// the only allowed key is "q"; a "q" that is not exactly one string — in Go's
// url.Values that means the key appears more than once, the shape of PHP's
// array-valued `q[]=…` — is rejected as non-string, exactly like v11's
// `!is_string($query['q'])`. Any extra key is also rejected. Both rejections
// carry ErrValidationFailed (422).
func ValidateQuery(values map[string][]string) error {
	for key, vals := range values {
		if key != "q" {
			return ErrValidationFailed
		}
		if len(vals) != 1 {
			return ErrValidationFailed
		}
	}
	return nil
}

// Suggest runs the v11 suggest() flow: normalize q (trim, truncate to
// MaxQueryLen runes), consume the per-IP rate limit (over the limit → empty
// list), collect the matching titles then hot words, de-duplicate by
// lower-cased text and truncate to Limit. The only hard error is a title-store
// failure; hot-word and rate-store failures degrade per v11.
func (s *Service) Suggest(ctx context.Context, in Input) (Result, error) {
	q := normalizeQuery(in.Q)

	if !s.allowRate(ctx, in.IP) {
		return Result{Items: []Item{}}, nil
	}

	b := newItemBuilder(Limit)

	if q != "" && s.titles != nil {
		rows, err := s.titles.Titles(ctx, q, Limit)
		if err != nil {
			return Result{}, err
		}
		for _, r := range rows {
			id := r.ID
			b.add(r.Name, KindTitle, &id)
		}
	}

	for _, w := range s.hotWords(ctx, q) {
		b.add(w, KindHot, nil)
	}

	return Result{Items: b.items()}, nil
}

// hotWords merges the admin manual words with the log-aggregated hot words
// (v11 AiSuggestService::hotWords): config words first, then log words; a log
// failure (search disabled or query failure) degrades to config words only.
// The result is trimmed, empty-dropped and filtered to words containing q
// (case-insensitive; an empty q keeps all).
func (s *Service) hotWords(ctx context.Context, q string) []string {
	var words []string
	if s.hot != nil {
		if cw, err := s.hot.ConfigHotWords(ctx); err == nil {
			words = append(words, cw...)
		}
		if hw, err := s.hot.HotWords(ctx, Limit, DefaultHotDays); err == nil {
			words = append(words, hw...)
		}
	}

	qLower := strings.ToLower(q)
	out := make([]string, 0, len(words))
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		if q == "" || strings.Contains(strings.ToLower(w), qLower) {
			out = append(out, w)
		}
	}
	return out
}

// allowRate consumes one per-IP fixed-window token and reports whether the
// request is under the limit. SuggestRateIP <= 0 is unlimited; a nil store or
// a store failure passes the request through (fail-open, v11 catches
// RedisException).
func (s *Service) allowRate(ctx context.Context, ip string) bool {
	cfg := normalizeConfig(s.config())
	if cfg.SuggestRateIP <= 0 || ip == "" {
		return true
	}
	if s.rate == nil {
		return true
	}

	windowSec := int64(cfg.SuggestRateWindowSec)
	key := rateKey(ip, windowSec, s.now())
	count, err := s.rate.Incr(ctx, key, windowSec+1)
	if err != nil {
		return true // Valkey failure: pass through
	}
	return count <= int64(cfg.SuggestRateIP)
}

// itemBuilder assembles the de-duplicated, limited item list (v11 $add): the
// de-duplication key is the lower-cased text, so a title always wins over a
// hot word of the same text.
type itemBuilder struct {
	limit int
	list  []Item
	seen  map[string]struct{}
}

func newItemBuilder(limit int) *itemBuilder {
	return &itemBuilder{limit: limit, seen: make(map[string]struct{})}
}

func (b *itemBuilder) add(text, kind string, id *int32) {
	key := strings.ToLower(text)
	if text == "" {
		return
	}
	if _, dup := b.seen[key]; dup {
		return
	}
	if len(b.list) >= b.limit {
		return
	}
	b.seen[key] = struct{}{}

	item := Item{
		Text: text,
		Kind: kind,
		Plan: Plan{Input: text, Metadata: Metadata{SearchMode: ModeFast}},
	}
	if id != nil {
		item.ID = id
	}
	b.list = append(b.list, item)
}

func (b *itemBuilder) items() []Item {
	if b.list == nil {
		return []Item{}
	}
	return b.list
}

// phpTrimChars is PHP trim()'s default character list (space, \t, \n, \r, NUL,
// vertical tab), used by AiSuggestService::suggest.
const phpTrimChars = " \t\n\r\x00\x0B"

// normalizeQuery mirrors AiSuggestService::suggest's mb_substr(trim($q), 0, 40):
// trim, then truncate to MaxQueryLen code points.
func normalizeQuery(q string) string {
	q = strings.Trim(q, phpTrimChars)
	return truncateRunes(q, MaxQueryLen)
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
