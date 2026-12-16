// Package themeai implements the D14「主题 AI」slice (v11
// app/common/service/ai/ThemeAiService.php + ThemeAiRateLimiter.php and the
// enqueue side of ThemeAiImageService.php, routes
// app/admin/route/route.php:1291-1301). It owns exactly the pieces that the
// task slices out:
//
//   - the three enqueue endpoints generate-design / detect / generate-image
//     (限流 → 入参消毒 → theme_ai 可用性闸门 → 写 ai_task 行 → 投递 ai.task
//     队列), returning the task id for polling;
//   - the per-admin shared fixed-window rate limiter (5/min, 50/hour) that all
//     three enqueue endpoints consume from the same bucket, fail-closed 503 on
//     Valkey failure and 429 too_many_requests with a real Retry-After;
//   - the synchronous generate-apply (no AI call, no rate limit): it applies an
//     already-reviewed detection result (colors / font_family / font_size)
//     onto the current theme's draft and writes the theme object through the
//     injected D06 boundary interface, never directly;
//   - the theme-task claim idempotency guard (MayResume): a duplicate delivery
//     of an already-processing task is continued only when a transient error
//     was recorded (attempts > 0) or the lease expired (the previous processor
//     is presumed dead) — otherwise the duplicate is dropped so the model /
//     image API is never called twice for one task;
//   - the theme_ai.generate permission-point declaration (the integrator
//     registers it into permissions.DefaultCatalog; this package must not edit
//     the shared catalog).
//
// Persistence and outbound side effects are expressed entirely through injected
// boundaries — JobService (ai_task enqueue), QueuePusher (ai.task), a
// ConfigProvider (theme_ai / ai_cover / site / template scopes), a
// ThemeDesignBoundary (D06 theme draft + apply), a CategoryProvider (the type
// table, only for the generate-design system prompt) and a TaskFinder (task
// polling). No MySQL, Valkey, object storage, queue or model is touched inside
// the package; the rate limiter ships a Valkey adapter (ratelimit.go) and the
// rest are wired by the integrator. Tests run against synthetic in-memory /
// fake implementations only.
//
// 权限点 theme_ai.generate：detect、generate-image 与任务轮询只要求该点；
// generate-design 与 generate-apply 因会创建或原地发布主题，v11 在路由上额外
// 叠加 theme_design.write + theme_design.publish（审核 P1-2，本包只声明
// theme_ai.generate 并把设计器叠加点留给路由接线）。
package themeai

import (
	"context"
	"errors"
	"time"
)

// PermissionGenerate is the v11 theme_ai.generate permission-point name.
// detect / generate-image / task polling require only this point;
// generate-design / generate-apply additionally stack theme_design.write +
// theme_design.publish at the route layer (v11 route.php:1291-1301). The point
// itself must be registered in permissions.DefaultCatalog by the integrator;
// this package only declares the name and the route actions.
const PermissionGenerate = "theme_ai.generate"

// QueueTask is the worker queue both theme jobs are pushed onto (v11
// `Queue::push(..., 'ai.task')`). The worker dispatches on ai_task.task_kind
// (theme_a vs theme_image).
const QueueTask = "ai.task"

// promptVersion is the ai_task.prompt_version recorded for every theme enqueue
// (v11 PROMPT_VERSION = 'v1').
const promptVersion = "v1"

// scopeThemeAI is the ai_task.scope all theme tasks use.
const scopeThemeAI = "theme_ai"

// Task kinds recorded on the ai_task row (v11 task_kind).
const (
	// TaskKindTheme is the text theme task (generate-design / detect).
	TaskKindTheme = "theme_a"
	// TaskKindImage is the image theme task (generate-image).
	TaskKindImage = "theme_image"
)

// DateTimeLayout is the v11 `date('Y-m-d H:i:s')` layout used for ai_task
// created_at / updated_at, parsed by MayResume for the lease check.
const DateTimeLayout = "2006-01-02 15:04:05"

// LeaseSeconds is the theme-image claim lease (v11
// ThemeAiImageService::LEASE_SECONDS = ImageAiConfigResolver::TIMEOUT_MAX +
// 60 = 300 + 60). A processing task whose updated_at is older than this is
// presumed abandoned and may be resumed by a duplicate delivery.
const LeaseSeconds = 360

// Machine codes returned by this package. They match the v11 ErrorCode strings
// (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1.
const (
	// CodeValidationFailed mirrors validation_failed (422).
	CodeValidationFailed = "validation_failed"
	// CodeNotFound mirrors not_found (404): the polled task does not exist or
	// is not a theme_ai task.
	CodeNotFound = "not_found"
	// CodeTooManyRequests mirrors too_many_requests (429): the per-admin rate
	// limit fired (or adminId <= 0).
	CodeTooManyRequests = "too_many_requests"
	// CodeDependencyUnavailable mirrors dependency_unavailable (503): Valkey is
	// unavailable — the rate limiter fails closed (refuses rather than allows).
	CodeDependencyUnavailable = "dependency_unavailable"
	// CodeThemeAiDisabled mirrors theme_ai_disabled (403): theme_ai.enabled is
	// false at enqueue time.
	CodeThemeAiDisabled = "theme_ai_disabled"
	// CodeThemeAiKeyMissing mirrors theme_ai_key_missing (422): theme_ai lacks
	// api_key / api_base.
	CodeThemeAiKeyMissing = "theme_ai_key_missing"
	// CodeThemeAiImageDisabled mirrors theme_ai_image_disabled (403).
	CodeThemeAiImageDisabled = "theme_ai_image_disabled"
	// CodeThemeAiImageKeyMissing mirrors theme_ai_image_key_missing (422).
	CodeThemeAiImageKeyMissing = "theme_ai_image_key_missing"
)

// Error is a structured theme-ai failure. Code is the v11 machine string so
// the HTTP adapter maps it 1:1; RetryAfter carries the Retry-After header
// value for the 429/503 cases and is zero otherwise. Sentinel values are
// returned directly (never minted ad hoc), so errors.Is works with the
// exported sentinels below.
type Error struct {
	Code       string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return "themeai: " + e.Code
}

// Is reports whether target is an Error with the same machine code, so
// errors.Is(err, ErrTooManyRequests) matches regardless of the per-call
// RetryAfter value.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t != nil && e != nil && t.Code != "" && t.Code == e.Code
}

// Code returns the v11 machine code of err, or "" if err is not a themeai
// Error (possibly wrapped). It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// RetryAfter returns the Retry-After duration carried by err, or 0 when err is
// not a themeai Error carrying one.
func RetryAfter(err error) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// RetryAfterSeconds returns the Retry-After header value in whole seconds
// (v11 uses integer seconds).
func RetryAfterSeconds(err error) int {
	return int(RetryAfter(err) / time.Second)
}

// Sentinel failures, each carrying the v11 ErrorCode machine string. The 429/503
// sentinels carry no RetryAfter; a concrete refusal is minted as
// &Error{Code: CodeTooManyRequests, RetryAfter: n} and still matches the
// sentinel through Error.Is.
var (
	ErrValidation             = &Error{Code: CodeValidationFailed}
	ErrNotFound               = &Error{Code: CodeNotFound}
	ErrTooManyRequests        = &Error{Code: CodeTooManyRequests}
	ErrDependencyUnavailable  = &Error{Code: CodeDependencyUnavailable}
	ErrThemeAiDisabled        = &Error{Code: CodeThemeAiDisabled}
	ErrThemeAiKeyMissing      = &Error{Code: CodeThemeAiKeyMissing}
	ErrThemeAiImageDisabled   = &Error{Code: CodeThemeAiImageDisabled}
	ErrThemeAiImageKeyMissing = &Error{Code: CodeThemeAiImageKeyMissing}
)

// Status is the ai_task.status int (0..3) as seen by the task-polling view,
// mirroring v11 AiJobService::STATUS_*.
type Status int

const (
	StatusQueued     Status = 0
	StatusProcessing Status = 1
	StatusDone       Status = 2
	StatusFailed     Status = 3
)

// State returns the v11 taskView state string for the status.
func (s Status) State() string {
	switch s {
	case StatusQueued:
		return "queued"
	case StatusProcessing:
		return "processing"
	case StatusDone:
		return "done"
	default:
		return "failed"
	}
}

// Config is the resolved config snapshot the enqueue endpoints read at enqueue
// time (v11 ConfigService::get over theme_ai / ai_cover / site / template).
// Zero values mean "not configured" and are interpreted fail-closed.
type Config struct {
	// ThemeAI is the theme_ai scope (assertThemeAiUsable + image fallback).
	ThemeAI ThemeAIConfig
	// Cover is the ai_cover scope (first image-credential candidate).
	Cover CoverConfig
	// Site is the site scope (name used by the image prompt).
	Site SiteConfig
	// Template is the template scope (active theme dir = the merge base).
	Template TemplateConfig
}

// ThemeAIConfig is the theme_ai scope keys this slice reads.
type ThemeAIConfig struct {
	Enabled bool
	APIKey  string
	APIBase string
	// Image* are the dedicated image-model credentials (issue #27), resolved
	// independently of the text model.
	ImageAPIBase string
	ImageAPIKey  string
	ImageModel   string
}

// CoverConfig is the ai_cover scope (first image-credential candidate, v11
// ImageAiConfigResolver priority 1).
type CoverConfig struct {
	Enabled bool
	APIKey  string
	APIBase string
	Model   string
	Timeout int
}

// SiteConfig is the site scope.
type SiteConfig struct {
	Name string
}

// TemplateConfig is the template scope.
type TemplateConfig struct {
	Active string
}

// ConfigProvider returns the resolved config snapshot, read fresh per call. A
// nil provider yields the zero Config (fail closed: theme_ai disabled).
type ConfigProvider func() Config

// Category is one type-table row for the generate-design system prompt (v11
// categoriesForPrompt: id + name, ordered by id ascending).
type Category struct {
	ID   int64
	Name string
}

// CategoryProvider returns the categories available to the generate-design
// system prompt. A nil provider yields no categories (the prompt still builds,
// with an empty CATEGORIES list).
type CategoryProvider func() []Category

// ThemeMeta is the create-time meta the D06 boundary writes into info.ini
// (v11 applyDesignConfig's $meta array).
type ThemeMeta struct {
	Name  string
	Intro string
}

// BoundaryResult is what ThemeDesignBoundary.ApplyDesignConfig returns for a
// successful write (v11 applyDesignConfig's return shape).
type BoundaryResult struct {
	Dir     string
	Version string
	Created bool
}

// ThemeDesignBoundary is the D06 boundary interface for theme design objects.
// This package never writes a theme object itself: it delegates to the real
// theme-design service (builder) through this port. The integrator wires the
// D06 theme-design service once it lands; tests use a fake.
type ThemeDesignBoundary interface {
	// BaseDraft returns the current active theme's draft (or published) config
	// as the merge baseline, mirroring v11 ThemeAiService::baseDraft(). An
	// empty/nil map means "no draft, start from the default color scheme".
	BaseDraft(ctx context.Context) (map[string]any, error)
	// ApplyDesignConfig writes config as the target dir's draft + published
	// object and returns the applied result (v11 applyDesignConfig). It rejects
	// an illegal/reserved target dir with validation_failed.
	ApplyDesignConfig(ctx context.Context, baseDir, targetDir string, config map[string]any, meta ThemeMeta) (BoundaryResult, error)
	// PreviewLink returns the public preview URL for dir (v11 previewLink).
	PreviewLink(ctx context.Context, dir string) (string, error)
	// IsAllowedNewDir reports whether dir is a legal, non-reserved theme dir
	// (v11 ThemeDesignService::isAllowedNewDir).
	IsAllowedNewDir(dir string) bool
}

// TaskRecord is the minimal ai_task row the task-polling view reads (v11
// AiJobService::findRaw).
type TaskRecord struct {
	ID        int64
	Status    Status
	Scope     string
	TaskKind  string
	Result    string // raw JSON string, empty = none
	Error     string // empty = none
	Attempts  int
	UpdatedAt string
}

// TaskFinder loads an ai_task row for task polling. The integrator wires the
// ai/task repository; tests use a fake.
type TaskFinder interface {
	FindRaw(ctx context.Context, id int64) (*TaskRecord, bool, error)
}

// TaskView is the public task-polling view (v11 taskView), serialized as JSON
// by the HTTP adapter.
type TaskView struct {
	ID     int64   `json:"id"`
	State  string  `json:"state"`
	Kind   string  `json:"kind"`
	Result any     `json:"result"`
	Error  *string `json:"error"`
}

// AppliedCounts is the per-field "how many entries took effect" tally returned
// by the sanitize/merge step (v11 sanitizeGeneratedDraft's $applied).
type AppliedCounts struct {
	Colors   int `json:"colors"`
	Font     int `json:"font"`
	FontSize int `json:"font_size"`
	Sections int `json:"sections"`
	Nav      int `json:"nav"`
}

// ApplyOutcome is the generate-apply return shape (v11 applyDetected).
type ApplyOutcome struct {
	Applied    AppliedCounts `json:"applied"`
	NewTheme   string        `json:"new_theme"`
	NewCreated bool          `json:"new_created"`
	Version    string        `json:"version"`
	Preview    string        `json:"preview"`
	DesignURL  string        `json:"design_url"`
}
