// Package contentgen implements the D14「AI 内容同步生成与批量生成」slice
// (v11 app/common/service/ai/AiContentGenerateService.php + AiContentProviderService.php
// + AiTaskBoardService::SCOPE, routes app/admin/route/route.php:1570-1579,
// issue #751/#752, 照 v10 插件 addons/aicontent). It owns exactly the
// synchronous content-generation pieces:
//
//   - Generate: one synchronous call that returns description / tags / seo_title
//     (plus raw + task_id). It never writes the content table. When content_id > 0
//     a scope=ai_content ai_task row is recorded (enqueue-without-task-job) and
//     driven processing→done|failed inline — no queue, no worker.
//   - Batch: reads video/article/topic rows by id, generates each in turn and
//     records one ai_task per item, returning a per-item success/failure list.
//     It never writes the content table either.
//   - Models: the v10 provider-model catalog (GET /admin/ai/content/models).
//   - Test: a synchronous channel connectivity probe (POST /admin/ai/content/test)
//     with the v10 "Reply with the single word: OK" prompt; never counted into the
//     daily call budget (v10 同样不计).
//   - TaskStatus: the public ai_content task-polling view (GET
//     /admin/ai/content/tasks/{id}), returning state/result/error and never the
//     prompt / context / credentials.
//
// The package is pure logic over injected boundaries. The outbound call goes
// through the ai/driver contract (driver.Driver), the daily-call ceiling through
// ai/budget (BudgetGuard.AssertDailyCallBudget — called before enqueue / before
// the synchronous call), and the ai_task ledger through ai/task (a Jobs
// enqueue boundary plus a TaskStore state-machine/read boundary). Content rows
// are read through a Store boundary (MemoryStore for tests; the GORM adapter is
// the integrator's). No MySQL / Valkey / network / real model call happens here:
// tests run against driver.FakeDriver, budget.MemoryStore and the in-memory
// repositories only.
//
// The HTTP routes, permission points (ai_suggestion.create / config_scope.ai_content
// / config.update) and the ai_content channel resolution (v11 AiContentChannel)
// are intentionally left to the integrator: this package receives the already
// resolved channel via ConfigProvider and only enforces the call-side contract.
package contentgen

import (
	"errors"
	"time"
)

// Content type identifiers (v11 AiContentGenerateService::CONTENT_TYPES).
const (
	ContentTypeVideo   = "video"
	ContentTypeArticle = "article"
	ContentTypeTopic   = "topic"
)

// ContentTypes is the registered content-type list, in v11 order.
var ContentTypes = []string{ContentTypeVideo, ContentTypeArticle, ContentTypeTopic}

// contentMID maps a content type to its v11 mid (AiContentGenerateService::CONTENT_MID).
func contentMID(contentType string) int64 {
	switch contentType {
	case ContentTypeVideo:
		return 1
	case ContentTypeArticle:
		return 2
	case ContentTypeTopic:
		return 3
	default:
		return 0
	}
}

// IsContentType reports whether contentType is one of the three registered types.
func IsContentType(contentType string) bool {
	switch contentType {
	case ContentTypeVideo, ContentTypeArticle, ContentTypeTopic:
		return true
	default:
		return false
	}
}

// DATA_KEYS are the v10 template variables (view/admin/generate.html form
// fields), the only keys Generate accepts in its data map.
var dataKeys = []string{"title", "type", "year", "area", "actor", "director"}

// LANGUAGES are the nine output languages ai_content.language may take
// (v10 plugin config.php:150-172).
var LANGUAGES = []string{"zh-cn", "zh-tw", "en-us", "ko-kr", "ja-jp", "de-de", "fr-fr", "es-es", "pt-pt"}

// Per-admin fixed-window rate limits (v11 SocialRateLimiter::assert):
// generate 20/min, batch 5/min, test 3/min, all windowed to 60s by admin id.
const (
	GeneratePerMinute = 20
	BatchPerMinute    = 5
	TestPerMinute     = 3
	rateWindowSeconds = 60
)

// Rate-limit domains (the SocialRateLimiter domain strings v11 uses).
const (
	rateDomainGenerate = "ai_content_generate"
	rateDomainBatch    = "ai_content_batch"
	rateDomainTest     = "ai_content_test"
)

// ScopeAIContent is the ai_task scope and budget scope every content-generation
// call uses (v11 AiTaskBoardService::SCOPE).
const ScopeAIContent = "ai_content"

// PromptVersion is the ai_task.prompt_version recorded for every content
// generation (v11 PROMPT_VERSION = 'v10-aicontent-generate').
const PromptVersion = "v10-aicontent-generate"

// TestPrompt is the channel connectivity probe (v11
// AiContentProviderService::TEST_PROMPT).
const TestPrompt = "Reply with the single word: OK"

// defaultBatchSize is ai_content.batch_size's fallback (v11 batch() uses
// max(1, (int) batch_size); a zero/unset value slices to at most 1, but the
// resolved scope defaults to 20 in practice — the provider may choose a higher
// fallback).
const defaultBatchSize = 20

// Machine codes returned by this package. They match the v11 ErrorCode strings
// (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1.
const (
	// CodeValidationFailed mirrors validation_failed (422).
	CodeValidationFailed = "validation_failed"
	// CodeTooManyRequests mirrors too_many_requests (429): the per-admin rate
	// limit fired.
	CodeTooManyRequests = "too_many_requests"
	// CodeAssistantNoKey mirrors assistant_no_key (422): the ai_content channel
	// has no secret / endpoint.
	CodeAssistantNoKey = "assistant_no_key"
	// CodeDailyQuotaExceeded mirrors ai_daily_quota_exceeded (429): the daily
	// call count reached its ceiling before the call was made.
	CodeDailyQuotaExceeded = "ai_daily_quota_exceeded"
	// CodeAssistantUpstreamFailed mirrors assistant_upstream_failed (502): the
	// synchronous model call failed (blocked / network / invalid response).
	CodeAssistantUpstreamFailed = "assistant_upstream_failed"
	// CodeDependencyUnavailable mirrors dependency_unavailable (503): the budget
	// counter (Valkey) is unavailable — fail closed.
	CodeDependencyUnavailable = "dependency_unavailable"
	// CodeNotFound mirrors not_found (404): the polled task does not exist or is
	// not an ai_content/ai/ai_seo/ai_cover task.
	CodeNotFound = "not_found"
)

// Error is a structured content-generation failure. Code carries the v11
// ErrorCode machine string so the HTTP adapter maps it 1:1; RetryAfter carries
// the Retry-After header value for the 429/503 cases and is zero otherwise.
// Sentinel values are returned directly (never minted ad hoc), so errors.Is
// works with the exported sentinels below.
type Error struct {
	Code       string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return "contentgen: " + e.Code
}

// Is reports whether target is an Error with the same machine code, so
// errors.Is(err, ErrTooManyRequests) matches regardless of the per-call
// RetryAfter value.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t != nil && e != nil && t.Code != "" && t.Code == e.Code
}

// Code returns the v11 machine code of err, or "" if err is not a contentgen
// Error (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// RetryAfter returns the Retry-After duration carried by err, or 0 when err is
// not a contentgen Error carrying one.
func RetryAfter(err error) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// RetryAfterSeconds returns the Retry-After header value in whole seconds.
func RetryAfterSeconds(err error) int {
	return int(RetryAfter(err) / time.Second)
}

// Sentinel failures, each carrying the v11 ErrorCode machine string. The
// 429/503 sentinels carry no RetryAfter; a concrete refusal is minted as
// &Error{Code: CodeTooManyRequests, RetryAfter: n} and still matches the
// sentinel through Error.Is.
var (
	ErrValidation            = &Error{Code: CodeValidationFailed}
	ErrNoKey                 = &Error{Code: CodeAssistantNoKey}
	ErrDailyQuotaExceeded    = &Error{Code: CodeDailyQuotaExceeded}
	ErrUpstreamFailed        = &Error{Code: CodeAssistantUpstreamFailed}
	ErrTooManyRequests       = &Error{Code: CodeTooManyRequests}
	ErrDependencyUnavailable = &Error{Code: CodeDependencyUnavailable}
	ErrNotFound              = &Error{Code: CodeNotFound}
)

// Config is the resolved config snapshot Generate/Batch/Test read fresh per
// call. It is the ai_content channel (v11 AiContentChannel::resolve already
// applied by the integrator) plus the prompt-template and batch keys the slice
// consults. Zero values mean "not configured" and are interpreted fail-closed
// (empty secret/endpoint → assistant_no_key).
type Config struct {
	// Driver is the resolved driver code (openai_compatible / anthropic / gemini).
	Driver string
	// Endpoint is the resolved outbound endpoint. Empty → unconfigured.
	Endpoint string
	// Secret is the resolved API secret (never logged). Empty → unconfigured.
	Secret string
	// Model is the resolved model id.
	Model string
	// TimeoutSeconds is the single-call wall-clock cap.
	TimeoutSeconds int
	// MaxOutputTokens is the resolved single-call output cap (ai_content.max_tokens).
	MaxOutputTokens int

	// Prompt templates (ai_content.prompt_video / prompt_article / prompt_topic);
	// buildPrompt falls back prompt_<type> → prompt_video → built-in default.
	PromptVideo   string
	PromptArticle string
	PromptTopic   string

	// BatchSize is ai_content.batch_size (default 20): the max ids batch keeps.
	BatchSize int
}

// ConfigProvider returns the resolved config, read fresh per call. A nil
// provider yields the zero Config (fail-closed: no key → assistant_no_key).
type ConfigProvider func() Config

// GenerateResult is the successful Generate return shape (v11 generate()):
// description / tags / seo_title plus the raw model text and the task id
// (nil when content_id == 0 — no task row was recorded).
type GenerateResult struct {
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	SeoTitle    string   `json:"seo_title"`
	Raw         string   `json:"raw"`
	TaskID      *int64   `json:"task_id"`
}

// BatchItem is one per-id outcome in a Batch call (v11 batch() item).
type BatchItem struct {
	ID      int64           `json:"id"`
	Name    string          `json:"name"`
	Success bool            `json:"success"`
	Error   string          `json:"error,omitempty"`
	Result  *GenerateResult `json:"result,omitempty"`
	TaskID  *int64          `json:"task_id"`
}

// BatchResult is the Batch return shape (v11 batch()).
type BatchResult struct {
	Items     []BatchItem `json:"items"`
	Processed int         `json:"processed"`
	Succeeded int         `json:"succeeded"`
}

// Model is one provider-model catalog entry (v11 AiContentChannel::MODELS).
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TestResult is the channel connectivity probe result (v11
// AiContentProviderService::test). Reason is "" on success; it is one of the
// v10 reason codes and never echoes the secret, endpoint or the provider's raw
// error.
type TestResult struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
	Driver string `json:"driver"`
	Model  string `json:"model"`
}

// TaskStatus is the public ai_task polling view (v11 contentAiPublicTask):
// contract fields only, never the prompt / context / credentials.
type TaskStatus struct {
	ID     int64   `json:"id"`
	State  string  `json:"state"`
	Result any     `json:"result"`
	Error  *string `json:"error"`
}

// taskScopes are the scopes the public task view may read (v11
// AiJobService::contentAiPublicTask: ai_seo / ai_cover / ai / ai_content).
var taskScopes = map[string]struct{}{
	"ai":         {},
	"ai_seo":     {},
	"ai_cover":   {},
	"ai_content": {},
}
