// Package memberimage implements the D14 member AI text-to-image slice
// (v11 app/common/service/ai/MemberAiImageService.php): the service behind
//
//	POST /api/ai/images           (Create, 202)
//	GET  /api/ai/images/{id}      (Show)
//	GET  /api/ai/images/statuses  (Statuses)
//
// plus the worker-side terminal-failure refund hook. v11 has no such ability in
// v10 and ships with config.ai.member_image_enabled = false, so the slice is
// fail-closed: a disabled switch rejects Create with ai_member_image_disabled
// (403) before anything is written.
//
// The request-time contract (Create) mirrors v11 exactly:
//
//   - thread_id, when given, must match ^[A-Za-z0-9_-]{1,64}$ — otherwise
//     validation_failed (422);
//   - ai.member_image_enabled = false → ai_member_image_disabled (403);
//   - prompt (trimmed) empty, longer than ai.member_image_prompt_max runes, or
//     carrying a disallowed multi-line character → validation_failed (422);
//   - more than ai.member_image_concurrency queued/running tasks for the same
//     member → ai_member_image_busy (429);
//   - member daily quota exhausted → ai_member_quota_exceeded (429);
//   - otherwise the task is enqueued, the quota is charged and the
//     ai_member_image row is written in one transaction, and Create returns the
//     queued task's public view (202).
//
// The task body is the generic `ai_task` table (task_kind = member_image, scope
// = ai); ai_member_image only records ownership (task_id = ai_task.id, user_id,
// ledger_id, thread_id, created_at). Show and Statuses are read-only, return
// only the caller's own rows (foreign/missing ids are omitted or 404) and never
// advance any state.
//
// The slice is pure logic plus a persistence boundary (Repository). Repository
// owns the whole atomic Create unit — the member row lock, the queued/running
// count, the ai_task insert (enqueue), the quota charge (conditional usage
// update + ledger insert) and the ai_member_image insert — as one transaction,
// mirroring v11's single Db::transaction around
// lock → activeCount → enqueue → charge → insert. That is what makes a
// mid-flight failure (quota rejection, insert failure, …) leave no orphan
// ai_task row and no charged-but-unrecorded quota: everything rolls back
// together. The GORM adapter is left to the integrator; it must implement
// Tx.Enqueue by delegating to the ai/task package's enqueue on the same
// transaction, and Tx.Charge / Repository.Refund by delegating to the
// memberquota package (whose conditional updates make "refund at most once"
// true at the database level). MemoryStore backs tests and local dev and
// emulates the same rollback semantics in-process. No MySQL/Valkey/network/
// model call is touched here.
package memberimage

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Status is the outward-facing task state of one member image task, mirroring
// v11 MemberAiImageService::rows()'s status mapping (queued → "queued",
// processing → "running", done → "succeeded", anything else → "failed").
type Status string

const (
	// StatusQueued is "queued": the ai_task row is status 0, waiting for the
	// queue worker.
	StatusQueued Status = "queued"
	// StatusRunning is "running": ai_task status 1 (worker claimed it).
	StatusRunning Status = "running"
	// StatusSucceeded is "succeeded": ai_task status 2 (image produced).
	StatusSucceeded Status = "succeeded"
	// StatusFailed is "failed": ai_task status 3 (terminal failure).
	StatusFailed Status = "failed"
)

// raw ai_task.status values (v11 AiJobService::STATUS_*). They are kept
// unexported; the public view only exposes the Status strings above.
const (
	rawTaskQueued     int8 = 0
	rawTaskProcessing int8 = 1
	rawTaskDone       int8 = 2
	rawTaskFailed     int8 = 3
)

// Task is the public view of one member image task (v11
// {id,status,url,error,thread_id,created_at}). URL is non-nil only when the
// task succeeded and a stored result with a url exists; Error is non-nil only
// when the task failed (coarse "generation_failed", never the provider's raw
// message). CreatedAt is the ai_member_image.created_at re-rendered as RFC 3339
// in the site timezone (v11 DATE_ATOM).
type Task struct {
	ID        int64
	Status    Status
	URL       *string
	Error     *string
	ThreadID  *string
	CreatedAt string
}

// MemberImageService is the service contract suggested by
// docs/reference/domains/14-ai.md (F). Refund is not part of this interface —
// it is an additional worker-side method on *Service (v11
// MemberAiImageService::refund()).
type MemberImageService interface {
	Create(ctx context.Context, userID int64, prompt string, threadID *string) (Task, error) // 202
	Show(ctx context.Context, userID, id int64) (Task, error)
	Statuses(ctx context.Context, userID int64, ids []int64) ([]Task, error)
}

// Error is a structured member-image failure. Code carries the v11 ErrorCode
// machine string so the HTTP adapter maps it 1:1. Sentinel values are returned
// directly, so errors.Is works with the exported sentinels below.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a memberimage
// Error (possibly wrapped). It is the assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Machine codes returned by this slice, mirroring v11 ErrorCode strings.
const (
	// CodeValidationFailed mirrors validation_failed (422).
	CodeValidationFailed = "validation_failed"
	// CodeNotFound mirrors not_found (404).
	CodeNotFound = "not_found"
	// CodeDisabled mirrors ai_member_image_disabled (403).
	CodeDisabled = "ai_member_image_disabled"
	// CodeBusy mirrors ai_member_image_busy (429).
	CodeBusy = "ai_member_image_busy"
	// CodeQuotaExceeded mirrors ai_member_quota_exceeded (429). It is minted by
	// the quota charge (v11 AiMemberQuotaService::charge) when the remaining
	// daily quota is insufficient; this package exposes the sentinel so the
	// Repository contract and tests share one code.
	CodeQuotaExceeded = "ai_member_quota_exceeded"
)

// Sentinel failures, each carrying the v11 ErrorCode machine string.
var (
	// ErrValidation mirrors validation_failed (422): empty/over-long prompt,
	// disallowed character, invalid thread_id, or an empty/over-long Statuses
	// id list.
	ErrValidation = &Error{Code: CodeValidationFailed}
	// ErrNotFound mirrors not_found (404): Show on an id the caller does not own.
	ErrNotFound = &Error{Code: CodeNotFound}
	// ErrDisabled mirrors ai_member_image_disabled (403).
	ErrDisabled = &Error{Code: CodeDisabled}
	// ErrBusy mirrors ai_member_image_busy (429).
	ErrBusy = &Error{Code: CodeBusy}
	// ErrQuotaExceeded mirrors ai_member_quota_exceeded (429). The production
	// quota charge returns its own error carrying the same machine code; this
	// sentinel is what the in-package MemoryStore returns so tests can assert
	// the propagated code without depending on the memberquota slice.
	ErrQuotaExceeded = &Error{Code: CodeQuotaExceeded}
)

// Config is the resolved `ai` config scope read by the slice (v11
// ConfigService::get('ai')). Only the three member-image entries are consulted.
type Config struct {
	// Enabled is ai.member_image_enabled (v11 default false — fail closed).
	Enabled bool
	// PromptMax is ai.member_image_prompt_max (v11 default 1000, min 1).
	PromptMax int
	// Concurrency is ai.member_image_concurrency (v11 default 2, min 1): the
	// max queued/running tasks one member may hold.
	Concurrency int
}

// ConfigProvider returns the resolved `ai` config, read fresh per call. A nil
// provider yields the v11 fail-closed defaults: Enabled=false, PromptMax=1000,
// Concurrency=2.
type ConfigProvider func() Config

// defaults returns the v11 defaults used when ConfigProvider is nil.
func defaults() Config { return Config{Enabled: false, PromptMax: 1000, Concurrency: 2} }

// promptMax clamps cfg.PromptMax to at least 1 (v11 max(1, ...)).
func promptMax(cfg Config) int {
	if cfg.PromptMax < 1 {
		return 1
	}
	return cfg.PromptMax
}

// concurrency clamps cfg.Concurrency to at least 1 (v11 config min is 1; the
// clamp only guards an unset/0 value so an empty config is not "always busy").
func concurrency(cfg Config) int {
	if cfg.Concurrency < 1 {
		return 1
	}
	return cfg.Concurrency
}

// DateTimeLayout is the v11 `date('Y-m-d H:i:s')` layout for the
// ai_member_image.created_at column.
const DateTimeLayout = "2006-01-02 15:04:05"

// siteLocation is the site-timezone (Asia/Shanghai, UTC+8 fixed — China has no
// DST) used both to write created_at and to re-render it as RFC 3339, mirroring
// v11 date()/strtotime() under PHP's Asia/Shanghai default timezone.
var siteLocation = time.FixedZone("Asia/Shanghai", 8*3600)

// MemberImageRow is the ai_member_image row written by Create. The joined
// ai_task status at creation is always queued, so it is not part of this input.
type MemberImageRow struct {
	TaskID    int64
	UserID    int64
	LedgerID  int64
	ThreadID  *string
	CreatedAt string
}

// Row is the ai_member_image ⋈ ai_task join read back by Show/Statuses.
type Row struct {
	TaskID     int64
	UserID     int64
	LedgerID   int64
	ThreadID   *string
	CreatedAt  string
	TaskStatus int8
	Result     string
}

// EnqueueInput is the ai_task enqueue payload the Create transaction writes
// (v11 AiJobService::enqueue). Driver and model are not present: the real
// adapter resolves them from config.ai (v11 AiJobService::enqueue does the same
// internally).
type EnqueueInput struct {
	Prompt        string
	PromptVersion string
	Scope         string
	TaskKind      string
	Params        string // pre-encoded JSON (empty when no params)
}

// ChargeInput is the member-quota charge the Create transaction applies (v11
// AiMemberQuotaService::charge). RefID is the ai_task id rendered as a decimal
// string.
type ChargeInput struct {
	UserID  int64
	Purpose string
	Amount  int
	RefType string
	RefID   string
}

// Tx is the transaction-scoped view handed to the Service's Create callback
// inside Repository.Transact. It is the single atomic unit that mirrors v11's
// Db::transaction around lock → activeCount → enqueue → charge → insert: the
// store holds the member row lock (FOR UPDATE) so concurrent Create calls for
// the same member serialize, and every write — the ai_task insert, the quota
// charge and the ai_member_image insert — commits or rolls back together.
type Tx interface {
	// LockMember serializes concurrent Create calls for one member
	// (SELECT id FROM user WHERE id=? FOR UPDATE in the real adapter).
	// MemoryStore is a no-op because its transaction mutex already serializes.
	LockMember(ctx context.Context, userID int64) error

	// ActiveCount counts the member's queued/running ai_member_image tasks
	// (join ai_task where status in 0,1). It must be read under the member lock
	// so the count-then-insert window cannot be raced.
	ActiveCount(ctx context.Context, userID int64) (int, error)

	// Enqueue writes the queued ai_task row (scope=ai, task_kind=member_image,
	// prompt_version=v1) and returns its id. The real adapter delegates to the
	// ai/task package's enqueue on this same transaction; MemoryStore records
	// the input and returns a sequential id.
	Enqueue(ctx context.Context, in EnqueueInput) (int64, error)

	// Charge deducts one quota unit and writes the ledger row, returning the
	// ledger id (0 when quota is disabled — no data written). It returns an
	// error whose Code is ai_member_quota_exceeded when the remaining quota is
	// insufficient; no ledger row is written in that case. The real adapter
	// delegates to the memberquota package's charge on this same transaction.
	Charge(ctx context.Context, in ChargeInput) (int64, error)

	// InsertMemberImage writes the ai_member_image row (task_id primary key).
	InsertMemberImage(ctx context.Context, row MemberImageRow) error
}

// Repository is the persistence boundary for the member-image slice. It owns
// the ai_member_image table, the join read against ai_task, and — because the
// Create transaction spans them — the transaction-scoped enqueue (ai_task) and
// quota charge (ai_member_quota_usage/ledger) plus the out-of-transaction
// conditional refund. The integrator implements it against ai_member_image /
// ai_task / ai_member_quota_* / user; tests use MemoryStore.
type Repository interface {
	// Transact runs fn inside a single transaction. The real GORM adapter
	// serializes concurrent Create calls for the same member (FOR UPDATE on the
	// user row) and runs the enqueue, charge and member-image insert atomically;
	// MemoryStore emulates the atomicity with a single mutex and a full state
	// snapshot that is restored when fn returns an error.
	Transact(ctx context.Context, fn func(tx Tx) error) error

	// FindByID returns the join row for (userID, taskID), or (nil, nil) when the
	// task does not exist or belongs to another member.
	FindByID(ctx context.Context, userID, taskID int64) (*Row, error)

	// ListByIDs returns the join rows for the given task ids owned by userID,
	// omitting ids that do not exist or belong to another member.
	ListByIDs(ctx context.Context, userID int64, ids []int64) ([]Row, error)

	// LedgerID returns ai_member_image.ledger_id for taskID (the worker's refund
	// source). A missing row yields (0, nil) — v11 refund on a missing row reads
	// null → 0 → no-op.
	LedgerID(ctx context.Context, taskID int64) (int64, error)

	// Refund refunds one ledger row by id and returns whether a refund actually
	// happened: false when ledgerID <= 0 (quota disabled), the row is missing,
	// or it was already refunded — the conditional update (status 1 → 2) refunds
	// at most once. The real adapter delegates to the memberquota package's
	// refund; MemoryStore applies the same conditional update in-process.
	Refund(ctx context.Context, ledgerID int64) (bool, error)
}

// Slice constants mirroring v11 MemberAiImageService.
const (
	// scopeAI is the ai_task.scope used for member image tasks.
	scopeAI = "ai"
	// taskKindMemberImage is the ai_task.task_kind.
	taskKindMemberImage = "member_image"
	// promptVersion is the ai_task.prompt_version.
	promptVersion = "v1"
	// purposeImage is the quota purpose (v11 'ai_image').
	purposeImage = "ai_image"
	// refTypeAITask is the quota ledger ref_type.
	refTypeAITask = "ai_task"
	// StatusesMax is the max id count accepted by Statuses (v11 STATUSES_MAX=50).
	StatusesMax = 50
	// errorGenerationFailed is the coarse public error string for a failed task.
	errorGenerationFailed = "generation_failed"
)

// threadIDPattern is the v11 thread_id shape: 1-64 chars of [A-Za-z0-9_-].
var threadIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// dedupeIDs returns the unique ids in first-occurrence order (v11 array_unique).
func dedupeIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// mapStatus converts a raw ai_task.status to the public Status string (v11
// rows() match: queued/processing/done → named, default → failed).
func mapStatus(raw int8) Status {
	switch raw {
	case rawTaskQueued:
		return StatusQueued
	case rawTaskProcessing:
		return StatusRunning
	case rawTaskDone:
		return StatusSucceeded
	default:
		return StatusFailed
	}
}

// storedResult is the v11 MemberAiImageService::storedResult equivalent: parse
// the ai_task.result JSON and return its url when both annex_id and url are
// present (isset semantics — a null field fails the check).
func storedResult(result string) (string, bool) {
	if strings.TrimSpace(result) == "" {
		return "", false
	}
	var v struct {
		AnnexID *int64  `json:"annex_id"`
		URL     *string `json:"url"`
	}
	if err := json.Unmarshal([]byte(result), &v); err != nil {
		return "", false
	}
	if v.AnnexID == nil || v.URL == nil {
		return "", false
	}
	return *v.URL, true
}

// formatCreatedAt re-renders a raw `Y-m-d H:i:s` created_at as RFC 3339 in the
// site timezone (v11 date(DATE_ATOM, strtotime(...))). An unparsable value is
// returned verbatim (defensive).
func formatCreatedAt(raw string) string {
	t, err := time.ParseInLocation(DateTimeLayout, raw, siteLocation)
	if err != nil {
		return raw
	}
	return t.Format(time.RFC3339)
}

// hasDisallowedMultilineChar mirrors v11 FormatCharGuard::hasDisallowedMultilineChar:
// LF is allowed, every other ASCII control/DEL, U+2028/U+2029 and Unicode Cf
// (except ZWNJ U+200C, ZWJ U+200D, SHY U+00AD) is rejected. It is identical to
// the guard the ai/task package uses for prompt validation.
func hasDisallowedMultilineChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F && r != '\n' {
			return true
		}
		if r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// validPrompt reports whether the trimmed prompt passes the v11 member-image
// shape check (non-empty, within max runes, no disallowed char). It is
// separated from Create only for direct unit testing.
func validPrompt(prompt string, max int) bool {
	return prompt != "" && utf8.RuneCountInString(prompt) <= max && !hasDisallowedMultilineChar(prompt)
}

// cloneStringPtr returns a defensive copy of p (nil-safe).
func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
