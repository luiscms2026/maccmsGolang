// Package chat implements the D14 front-end AI find-movie slice
// (`POST /api/ai/chat`, v11 `AiChat.php` + `AiChatGate` + `AiChatService` +
// `AiChatLimiter`). It owns three concerns, all injectable and side-effect
// free (no database, no real model call, no real Valkey in tests):
//
//  1. AiChatGate — the pre-flight decision chain that, in v11 order, rejects a
//     request with a stable machine code: disabled (404) → empty question
//     (422) → over-long question (422) → IP sliding-window rate limit (429
//     Retry-After) → guest require_login (401) → anonymous session window
//     exceeded without a valid X-Verify-Token (403 ai_chat_captcha_required)
//     → daily budget (503 ai_chat_daily_exceeded) → circuit open (503
//     ai_chat_circuit_open). A Valkey failure anywhere in the limiter fails
//     closed to ai_chat_circuit_open (503), never open.
//
//  2. ChatService — BuildPayload (cards + content text + follow-up
//     suggestions, plus the resolved response language for the
//     Content-Language header) and Recall (card recall with structured
//     filtering and optional rerank). The only billable outbound is the
//     completion Driver; content text comes from it, cards come from the
//     CatalogSearcher, suggestions are template-generated.
//
//  3. Driver — the OpenAI-compatible completion boundary
//     (model/messages/max_tokens). The API key (secret) appears only in the
//     Authorization header (AuthorizationHeader) and never in an error
//     message or a log line (v11 取舍 4). FakeDriver is the in-test
//     implementation: it records the received request and returns canned
//     text; a failure it returns carries no secret.
//
// The HTTP adapter, the production GORM/Valkey/Meili adapters and the route
// registration are out of scope for this slice and are wired by the
// integrator (issues.md D14 / V23695 has no route or service wiring yet).
package chat

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

// Mid constants for the content modules the chat can search, mirroring v11
// AiChatCatalog::MODULE_BY_MID / MeiliMid (authoritative, do not change):
// 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga. Mid 13 is the v10
// manga alias that is normalized to 12.
const (
	MidVod     = 1
	MidArt     = 2
	MidTopic   = 3
	MidActor   = 8
	MidRole    = 9
	MidWebsite = 11
	MidManga   = 12

	// v10MangaMid is the legacy mid the v10 chat client sends for manga.
	v10MangaMid = 13
)

// mixedMids are the three modules searched when mid == 0 (v11 AiChatService:
// `$mid === 0 ? [1, 2, 12] : [$mid]`).
var mixedMids = [3]int{MidVod, MidArt, MidManga}

// moduleByMid maps a chat mid to its module name (v11 AiChatCatalog::
// MODULE_BY_MID).
var moduleByMid = map[int]string{
	MidVod:     "vod",
	MidArt:     "art",
	MidTopic:   "topic",
	MidActor:   "actor",
	MidRole:    "role",
	MidWebsite: "website",
	MidManga:   "manga",
}

// NormalizeMid maps the v10 manga alias (13) to v11's 12 and leaves every
// other value unchanged (v11 AiChatCatalog::normalizeMid, issue #828).
func NormalizeMid(mid int) int {
	if mid == v10MangaMid {
		return MidManga
	}
	return mid
}

// ModuleForMid returns the module name for a chat mid, or "mixed" when mid is
// 0 or unknown (v11 buildTag fallback).
func ModuleForMid(mid int) string {
	if mid == 0 {
		return "mixed"
	}
	if m, ok := moduleByMid[NormalizeMid(mid)]; ok {
		return m
	}
	return "mixed"
}

// Machine codes returned by this package. They match the v11 ErrorCode strings
// (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1.
const (
	// CodeNotFound mirrors v11 NotFound (404): ai_search.enabled=false.
	CodeNotFound = "not_found"
	// CodeValidationFailed mirrors v11 ValidationFailed (422): empty or
	// over-long question.
	CodeValidationFailed = "validation_failed"
	// CodeTooManyRequests mirrors v11 TooManyRequests (429): IP sliding-window
	// limit hit. The response carries a Retry-After header.
	CodeTooManyRequests = "too_many_requests"
	// CodeUnauthenticated mirrors v11 Unauthenticated (401): ai_search
	// .require_login and the caller is a guest.
	CodeUnauthenticated = "unauthenticated"
	// CodeAiChatCaptchaRequired mirrors v11 AiChatCaptchaRequired (403): an
	// anonymous session exceeded anon_captcha_after without a valid
	// X-Verify-Token of type ai_chat.
	CodeAiChatCaptchaRequired = "ai_chat_captcha_required"
	// CodeAiChatDailyExceeded mirrors v11 AiChatDailyExceeded (503): the daily
	// site-wide budget is reached.
	CodeAiChatDailyExceeded = "ai_chat_daily_exceeded"
	// CodeAiChatCircuitOpen mirrors v11 AiChatCircuitOpen (503): the circuit
	// breaker is open, or the limiter's Valkey store is unavailable
	// (fail-closed).
	CodeAiChatCircuitOpen = "ai_chat_circuit_open"
)

// Error is a structured gate failure. Code carries the v11 ErrorCode machine
// string, Status the mapped HTTP status (so tests and HTTP adapters can assert
// the 404/422/429/401/403/503 mapping directly), and RetryAfter the seconds
// for the 429 response's Retry-After header (0 when not applicable).
type Error struct {
	Code       string
	Status     int
	RetryAfter int
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a chat Error
// (possibly wrapped). It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Status returns the mapped HTTP status of err, or 0 when err is not a chat
// Error.
func Status(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// RetryAfter returns the Retry-After seconds of err, or 0 when err is not a
// chat Error or carries no retry hint.
func RetryAfter(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// newError builds a chat Error with the given code/status. RetryAfter stays 0
// unless the caller sets it.
func newError(code string, status int) *Error {
	return &Error{Code: code, Status: status}
}

// Sentinel failures, each carrying its fixed v11 machine code and HTTP status.
// They are returned directly (never minted ad hoc), so errors.Is works.
var (
	// ErrDisabled mirrors not_found (404).
	ErrDisabled = newError(CodeNotFound, 404)
	// ErrEmptyQuestion mirrors validation_failed (422) for a blank question.
	ErrEmptyQuestion = newError(CodeValidationFailed, 422)
	// ErrTooLong mirrors validation_failed (422) for an over-long question.
	ErrTooLong = newError(CodeValidationFailed, 422)
	// ErrLoginRequired mirrors unauthenticated (401).
	ErrLoginRequired = newError(CodeUnauthenticated, 401)
	// ErrCaptchaRequired mirrors ai_chat_captcha_required (403).
	ErrCaptchaRequired = newError(CodeAiChatCaptchaRequired, 403)
	// ErrDailyExceeded mirrors ai_chat_daily_exceeded (503).
	ErrDailyExceeded = newError(CodeAiChatDailyExceeded, 503)
	// ErrCircuitOpen mirrors ai_chat_circuit_open (503).
	ErrCircuitOpen = newError(CodeAiChatCircuitOpen, 503)
)

// Config is the resolved `ai_search` config scope the gate/service/limiter
// read (v11 ConfigService::get('ai_search')). Zero values are interpreted
// fail-closed wherever the field is a safety limit.
type Config struct {
	// Enabled mirrors ai_search.enabled. false → the gate denies with 404.
	Enabled bool
	// MaxQuestionChars mirrors ai_search.max_question_chars. 0 means "the
	// site owner set no cap", which the gate still clamps to 8000 runes.
	MaxQuestionChars int
	// RequireLogin mirrors ai_search.require_login. When true a guest is
	// denied with 401.
	RequireLogin bool
	// AnonCaptchaAfter mirrors ai_search.anon_captcha_after: the anonymous
	// session sliding-window limit before a captcha token is required.
	// Values < 1 are clamped to 1.
	AnonCaptchaAfter int

	// RateLimitEnabled mirrors ai_search.rate_limit_enabled. false → the IP
	// window check is skipped.
	RateLimitEnabled bool
	// RateLimitWindow mirrors ai_search.rate_limit_window (seconds); clamped
	// to >= 10 for the IP window and >= 60 for the session window.
	RateLimitWindow int
	// RateLimitMax mirrors ai_search.rate_limit_max (clamped to >= 1).
	RateLimitMax int

	// DailyBudget mirrors ai_search.daily_budget (site-wide daily calls).
	// <= 0 means unlimited (no budget check).
	DailyBudget int

	// CircuitFailThreshold mirrors ai_search.circuit_fail_threshold (clamped
	// to >= 1).
	CircuitFailThreshold int
	// CircuitHoldSeconds mirrors ai_search.circuit_hold_seconds (clamped to
	// >= 30).
	CircuitHoldSeconds int

	// ResponseLanguage mirrors ai_search.response_language
	// (auto|zh|en|ja|ko|fr|es|de|pt). "auto" and unknown values resolve by
	// detecting Han characters in the question.
	ResponseLanguage string

	// Provider mirrors ai_search.provider. The driver is only called when it
	// is "openai" (case-insensitive) and APIKey is non-empty (v11
	// AiSearchLlm::configured).
	Provider string
	// APIKey mirrors ai_search.api_key. It is a secret: it may appear only in
	// the Authorization header, never in an error or log.
	APIKey string
	// APIBase mirrors ai_search.api_base (defaults to
	// https://api.openai.com/v1).
	APIBase string
	// Model mirrors ai_search.model (defaults to gpt-4o-mini).
	Model string
	// MaxOutputTokens mirrors ai_search.max_output_tokens: the per-call output
	// token cap. Values < 1 are clamped to 1.
	MaxOutputTokens int
}

// ConfigProvider returns the resolved `ai_search` config, read fresh per call.
// A nil provider yields the zero Config (fail-closed: disabled).
type ConfigProvider func() Config

// Logger is the minimal logging boundary. Errorf logs a failure; the service
// logs only failure messages, never a secret.
type Logger interface {
	Errorf(format string, args ...any)
}

// nopLogger is the nil-logger fallback.
type nopLogger struct{}

func (nopLogger) Errorf(string, ...any) {}

// resolveResponseLanguage picks the response language for a question, mirroring
// v11 AiChatService::resolveResponseLanguage: an explicit language in the
// whitelist is used; otherwise "auto" falls back to zh when the question has
// Han characters, else en.
func resolveResponseLanguage(cfg Config, question string) string {
	lang := strings.ToLower(strings.TrimSpace(cfg.ResponseLanguage))
	switch lang {
	case "zh", "en", "ja", "ko", "fr", "es", "de", "pt":
		return lang
	case "auto":
		if containsHan(question) {
			return "zh"
		}
		return "en"
	default:
		if containsHan(question) {
			return "zh"
		}
		return "en"
	}
}

// containsHan reports whether s contains at least one CJK unified ideograph
// (U+4E00–U+9FFF), the same range v11 uses to auto-detect Chinese.
func containsHan(s string) bool {
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			return true
		}
	}
	return false
}

// Card is one search card in the chat payload (v11 AiChatService::buildCard).
type Card struct {
	ID        int    `json:"id"`
	Mid       int    `json:"mid"`
	Name      string `json:"name"`
	Actor     string `json:"actor"`
	Img       string `json:"img"`
	URL       string `json:"url"`
	Year      int    `json:"year"`
	UpdatedAt string `json:"updated_at"`
	Hits      int    `json:"hits"`
	TypeID    int    `json:"type_id"`
}

// CatalogRow is one ranked candidate row returned by the CatalogSearcher
// boundary. Score is the relevance score already computed by the searcher
// (Meili hit score + popularity, or SQL fallback score); the service only
// sorts, truncates and builds cards from these rows.
type CatalogRow struct {
	ID        int
	Name      string
	En        string
	Pic       string
	Hits      int
	Actor     string
	TypeID    int
	UpdatedAt string
	Year      int
	Score     float64
}

// CatalogFilter is the structured catalog filter (v11 AiCatalogFilter). It is
// applied by the CatalogSearcher; the service passes it through unchanged.
type CatalogFilter struct {
	ExcludeIDs []int
	Playable   bool
	Year       int
	Area       string
	Language   string
	Genre      string
	PersonName string
	TypeIDs    []int
}

// CatalogSearcher is the recall boundary. The production adapter queries
// Meilisearch and falls back to SQL (v11 AiChatService::rowsByMeili /
// rowsBySql), returning ranked CatalogRows for one mid. Tests use a synthetic
// implementation. A failure to query a mid is folded into an empty result by
// the caller; the searcher may return a non-nil error for a hard failure.
type CatalogSearcher interface {
	// Search returns ranked candidate rows for mid over the given queries
	// (original + expanded terms, deduped, up to 6). fetch is the candidate
	// ceiling. A filter narrows the rows; rerank=false disables the semantic
	// rerank (fast path must not call the model).
	Search(ctx context.Context, mid int, queries []string, fetch int, f CatalogFilter, rerank bool) ([]CatalogRow, error)
}

// ChatResult is the chat payload returned by BuildPayload, mirroring the v11
// buildPayload shape reduced to the fields this slice owns: cards, content
// text, follow-up suggestions and the resolved response language (the
// controller turns Language into the Content-Language header).
type ChatResult struct {
	// Tag is the localized module tag (v11 buildTag).
	Tag string
	// CMSHit reports whether any site card was found.
	CMSHit bool
	// CMSCount is the number of cards.
	CMSCount int
	// Cards are the ranked site cards.
	Cards []Card
	// Content is the generated answer text (may be empty when the driver is
	// not configured or failed).
	Content string
	// Suggestions are the follow-up questions (追问), template-generated.
	Suggestions []string
	// Language is the resolved response language for the Content-Language
	// header.
	Language string
	// TraceID is a synthetic trace identifier.
	TraceID string
}

// runeLen returns the rune count of s (v11 mb_strlen).
func runeLen(s string) int { return utf8.RuneCountInString(s) }
