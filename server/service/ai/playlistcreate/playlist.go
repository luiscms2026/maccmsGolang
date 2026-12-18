// Package playlistcreate implements the D14 member AI playlist-generation
// request-side Create slice (v11 app/common/service/ai/MemberPlaylistService.php
// ::create(), issue #1180): the service logic behind
//
//	POST /api/ai/playlists
//
// that turns a theme (or an already-uploaded image) into a queued generation
// task. v11 has no such ability in v10 and ships with config.ai.playlist_enabled
// = false, so the slice is fail-closed: a disabled switch rejects Create with
// ai_playlist_disabled (403) before anything is written.
//
// The request-time contract (Create) mirrors v11 exactly:
//
//   - ai.playlist_enabled = false → ai_playlist_disabled (403);
//   - theme (trimmed) empty in text mode, longer than 200 runes, or carrying a
//     disallowed multi-line character → validation_failed (422);
//   - count below 1 or above ai.playlist_max_items → validation_failed (422);
//   - type_ids longer than 50 or carrying a non-positive id → validation_failed
//     (422); duplicates are then dropped (v11 array_unique);
//   - more than ai.playlist_concurrency queued/running tasks for the same member
//     (stale queued excluded, v11 activeCount) → ai_playlist_busy (429);
//   - member daily quota exhausted → ai_member_quota_exceeded (429);
//   - otherwise the ai_task row (scope=ai, task_kind=member_playlist, prompt
//     version v1, prompt = theme or "[image]") is enqueued, one quota unit is
//     charged (purpose ai_playlist, ref ai_task:<task_id>) and the ai_playlist
//     row is written in one transaction, and Create returns the queued task's
//     public view (202).
//
// The task body is the generic ai_task table; ai_playlist records ownership,
// the input parameters and the stage (understand, the first of the
// understand → recall → rank → write machine driven by the worker-side sibling
// package server/service/ai/playlist). The actual queue push
// (Queue::push(..., 'ai.task.member')) is out of scope here — the integrator
// pushes the returned task id to the member queue after Create commits, exactly
// as v11 does after the transaction.
//
// The slice is pure logic plus a persistence boundary (Repository). Repository
// owns the whole atomic Create unit — the member row lock, the active count,
// the ai_task insert (enqueue), the quota charge (conditional usage update +
// ledger insert) and the ai_playlist insert — as one transaction, mirroring
// v11's single Db::transaction around lock → activeCount → enqueue → charge →
// insert. That is what makes a mid-flight failure (quota rejection, insert
// failure, …) leave no orphan ai_task row and no charged-but-unrecorded quota:
// everything rolls back together. The GORM adapter is left to the integrator;
// it must implement Tx.Enqueue by delegating to the ai/task package's enqueue
// on the same transaction, and Tx.Charge by delegating to the ai/quota package
// (whose conditional updates make "charge or reject atomically" and "refund at
// most once" true at the database level) on the same transaction. MemoryStore
// backs tests and local dev and emulates the same rollback semantics in-process.
// No MySQL/Valkey/network/model call is touched here.
package playlistcreate

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"unicode"
	"unicode/utf8"
)

// Status is the outward-facing task state of one playlist generation, mirroring
// v11 MemberPlaylistService::view()'s status mapping. Create only ever produces
// a queued task; the full mapping lives in the worker-side package.
type Status string

const (
	// StatusQueued is "queued": the ai_task row is status 0, waiting for the
	// queue worker.
	StatusQueued Status = "queued"
)

// raw ai_task.status values (v11 AiJobService::STATUS_*). Kept unexported; the
// public view only exposes the Status strings above.
const (
	rawTaskQueued     int8 = 0
	rawTaskProcessing int8 = 1
)

// Task is the public view of one playlist generation returned by Create (v11
// create() returns show(): status=queued, stage=understand, no error/result
// yet). CreatedAt is re-rendered as RFC 3339 in the site timezone (v11
// DATE_ATOM).
type Task struct {
	ID        int64
	Status    Status
	Stage     *string
	Mode      string
	Theme     string
	Count     int
	TypeIDs   []int64
	CreatedAt string
}

// Error is a structured playlist-create failure. Code carries the v11
// ErrorCode machine string so the HTTP adapter maps it 1:1. Sentinel values are
// returned directly, so errors.Is works with the exported sentinels below.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a playlistcreate
// Error (possibly wrapped). It is the assertion hook for tests and HTTP adapters.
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
	// CodeDisabled mirrors ai_playlist_disabled (403).
	CodeDisabled = "ai_playlist_disabled"
	// CodeBusy mirrors ai_playlist_busy (429).
	CodeBusy = "ai_playlist_busy"
	// CodeQuotaExceeded mirrors ai_member_quota_exceeded (429). It is minted by
	// the quota charge (v11 AiMemberQuotaService::charge) when the remaining
	// daily quota is insufficient; this package exposes the sentinel so the
	// Repository contract and tests share one code.
	CodeQuotaExceeded = "ai_member_quota_exceeded"
)

// Sentinel failures, each carrying the v11 ErrorCode machine string.
var (
	// ErrValidation mirrors validation_failed (422): empty/over-long theme,
	// disallowed character, out-of-range count, or over-long/non-positive
	// type_ids.
	ErrValidation = &Error{Code: CodeValidationFailed}
	// ErrDisabled mirrors ai_playlist_disabled (403).
	ErrDisabled = &Error{Code: CodeDisabled}
	// ErrBusy mirrors ai_playlist_busy (429).
	ErrBusy = &Error{Code: CodeBusy}
	// ErrQuotaExceeded mirrors ai_member_quota_exceeded (429). The production
	// quota charge returns its own error carrying the same machine code; this
	// sentinel is what the in-package MemoryStore returns so tests can assert
	// the propagated code without depending on the ai/quota slice.
	ErrQuotaExceeded = &Error{Code: CodeQuotaExceeded}
)

// Config is the resolved `ai` config scope read by the slice (v11
// ConfigService::get('ai')). Only the three playlist-create entries are
// consulted; the vision model belongs to the worker/upload slices.
type Config struct {
	// Enabled is ai.playlist_enabled (v11 default false — fail closed).
	Enabled bool
	// MaxItems is ai.playlist_max_items (v11 default 20, min 1, max 50): the
	// count upper bound and the clamp for the default count.
	MaxItems int
	// Concurrency is ai.playlist_concurrency (v11 default 1, min 1): the max
	// queued/running tasks one member may hold.
	Concurrency int
}

// ConfigProvider returns the resolved `ai` config, read fresh per call. A nil
// provider yields the v11 fail-closed defaults: Enabled=false, MaxItems=20,
// Concurrency=1.
type ConfigProvider func() Config

// defaults returns the v11 factory defaults used when ConfigProvider is nil.
func defaults() Config { return Config{Enabled: false, MaxItems: 20, Concurrency: 1} }

// maxItems clamps cfg.MaxItems to at least 1 (v11 max(1, ...)); an unset value
// is clamped so an empty config cannot collapse the count range.
func maxItems(cfg Config) int {
	if cfg.MaxItems < 1 {
		return 1
	}
	return cfg.MaxItems
}

// concurrency clamps cfg.Concurrency to at least 1 (v11 max(1, ...)).
func concurrency(cfg Config) int {
	if cfg.Concurrency < 1 {
		return 1
	}
	return cfg.Concurrency
}

// Slice constants mirroring v11 MemberPlaylistService (and the worker-side
// sibling package).
const (
	// ThemeMax is the theme's rune cap (v11 THEME_MAX).
	ThemeMax = 200
	// DefaultCount is the item count when the request omits count, clamped by
	// MaxItems (v11 DEFAULT_COUNT).
	DefaultCount = 12
	// TypeIDsMax is the max type_ids a create may carry (v11 TYPE_IDS_MAX).
	TypeIDsMax = 50
	// LeaseSeconds is the stale-queued threshold used by activeCount: a queued
	// task whose ai_task.updated_at is older than this no longer counts toward
	// the member's concurrency (v11 LEASE_SECONDS, issue #2234).
	LeaseSeconds = 600

	// scopeAI is the ai_task.scope used for playlist tasks.
	scopeAI = "ai"
	// taskKindMemberPlaylist is the ai_task.task_kind.
	taskKindMemberPlaylist = "member_playlist"
	// promptVersion is the ai_task.prompt_version.
	promptVersion = "v1"
	// imagePrompt is the ai_task prompt recorded when theme is empty (image
	// mode) — v11 `$theme !== '' ? $theme : '[image]'`.
	imagePrompt = "[image]"
	// purposePlaylist is the quota purpose (v11 'ai_playlist').
	purposePlaylist = "ai_playlist"
	// refTypeAITask is the quota ledger ref_type.
	refTypeAITask = "ai_task"

	// ModeText is ai_playlist.mode for a text theme.
	ModeText = "text"
	// ModeImage is ai_playlist.mode for an uploaded image (annex_id > 0).
	ModeImage = "image"

	// StageUnderstand is the ai_playlist.stage written at create time — the
	// first stage of the understand → recall → rank → write machine.
	StageUnderstand = "understand"
)

// DateTimeLayout is the v11 `date('Y-m-d H:i:s')` layout for the
// ai_playlist.created_at / ai_task.updated_at columns.
const DateTimeLayout = "2006-01-02 15:04:05"

// siteLocation is the site-timezone (Asia/Shanghai, UTC+8 fixed — China has no
// DST) used both to write created_at and to re-render it as RFC 3339, mirroring
// v11 date()/strtotime() under PHP's Asia/Shanghai default timezone.
var siteLocation = time.FixedZone("Asia/Shanghai", 8*3600)

// PlaylistRow is the ai_playlist row written by Create (v11 insert columns plus
// stage=understand). The joined ai_task status at creation is always queued, so
// it is not part of this input.
type PlaylistRow struct {
	TaskID    int64
	UserID    int64
	LedgerID  int64
	Mode      string
	Theme     string
	AnnexID   int64
	TypeIDs   string // JSON array of ints
	ItemCount int
	Stage     string
	CreatedAt string
}

// CreateInput is the parsed request handed to Create by the HTTP adapter. The
// image upload (multipart → object store → annex_id) already happened in the
// adapter (v11 UploadService::store before the transaction); AnnexID > 0 selects
// image mode, 0 selects text mode. Count is nil when the request omitted it
// (defaults to min(DefaultCount, max_items)). TypeIDs is the already-parsed
// positive-id list; the slice validates length and positivity, then de-dupes.
type CreateInput struct {
	UserID  int64
	Theme   string
	AnnexID int64
	Count   *int
	TypeIDs []int64
}

// EnqueueInput is the ai_task enqueue payload the Create transaction writes
// (v11 AiJobService::enqueueWithoutTaskJob). Driver, model, max_output_tokens
// and context are not present: the worker resolves them at consume time (v11
// passes null for these columns), and Params is unused for playlist tasks.
type EnqueueInput struct {
	Prompt        string
	PromptVersion string
	Scope         string
	TaskKind      string
}

// ChargeInput is the member-quota charge the Create transaction applies (v11
// AiMemberQuotaService::charge). RefID is the ai_task id rendered as a decimal
// string; RefType is the ai_task ref type.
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
// charge and the ai_playlist insert — commits or rolls back together.
type Tx interface {
	// LockMember serializes concurrent Create calls for one member
	// (SELECT id FROM user WHERE id=? FOR UPDATE in the real adapter).
	// MemoryStore is a no-op because its transaction mutex already serializes.
	LockMember(ctx context.Context, userID int64) error

	// ActiveCount counts the member's queued/running ai_playlist tasks, where a
	// queued task counts only while its ai_task.updated_at is within
	// LeaseSeconds (v11 activeCount: processing always counts; stale queued are
	// excluded). It must be read under the member lock so the
	// count-then-insert window cannot be raced.
	ActiveCount(ctx context.Context, userID int64) (int, error)

	// Enqueue writes the queued ai_task row (scope=ai, task_kind=member_playlist,
	// prompt_version=v1) and returns its id. The real adapter delegates to the
	// ai/task package's enqueue on this same transaction; MemoryStore records
	// the input and returns a sequential id.
	Enqueue(ctx context.Context, in EnqueueInput) (int64, error)

	// Charge deducts one quota unit and writes the ledger row, returning the
	// ledger id (0 when quota is disabled — no data written). It returns an
	// error whose Code is ai_member_quota_exceeded when the remaining quota is
	// insufficient; no ledger row is written in that case. The real adapter
	// delegates to the ai/quota package's charge on this same transaction.
	Charge(ctx context.Context, in ChargeInput) (int64, error)

	// InsertPlaylist writes the ai_playlist row (task_id primary key) with
	// stage=understand.
	InsertPlaylist(ctx context.Context, row PlaylistRow) error
}

// Repository is the persistence boundary for the playlist-create slice. It owns
// the ai_playlist table and — because the Create transaction spans them — the
// transaction-scoped enqueue (ai_task) and quota charge (ai_member_quota_usage/
// ledger). The integrator implements it against ai_playlist / ai_task /
// ai_member_quota_* / user; tests use MemoryStore.
type Repository interface {
	// Transact runs fn inside a single transaction. The real GORM adapter
	// serializes concurrent Create calls for the same member (FOR UPDATE on the
	// user row) and runs the enqueue, charge and ai_playlist insert atomically;
	// MemoryStore emulates the atomicity with a single mutex and a full state
	// snapshot that is restored when fn returns an error.
	Transact(ctx context.Context, fn func(tx Tx) error) error
}

// dedupeIDs returns the unique positive ids in first-occurrence order (v11
// array_unique after positivity already validated).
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

// encodeTypeIDs renders the ai_playlist.type_ids JSON array (v11
// `json_encode($typeIds)`).
func encodeTypeIDs(ids []int64) string {
	b, err := json.Marshal(ids)
	if err != nil {
		return "[]"
	}
	return string(b)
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

// validTheme reports whether the trimmed theme passes the v11 shape check: in
// text mode (annexID == 0) it must be non-empty, and in either mode it must fit
// within ThemeMax runes and carry no disallowed character.
func validTheme(theme string, annexID int64) bool {
	if theme == "" && annexID == 0 {
		return false
	}
	return utf8.RuneCountInString(theme) <= ThemeMax && !hasDisallowedMultilineChar(theme)
}

// validTypeIDs reports whether the id list passes the v11 shape check: at most
// TypeIDsMax entries, every one positive.
func validTypeIDs(ids []int64) bool {
	if len(ids) > TypeIDsMax {
		return false
	}
	for _, id := range ids {
		if id < 1 {
			return false
		}
	}
	return true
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

// cloneStringPtr returns a defensive copy of p (nil-safe).
func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
