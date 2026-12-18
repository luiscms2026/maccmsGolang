// Package aivideo implements the D07 built-in plugin `aivideo`（AI 短视频）
// task-console slice, mirroring v11 plugin/aivideo/AivideoPlugin.php and
// app/common/service/plugin/aivideo/* (stage 18G, issues #748/#749/#750).
//
// aivideo is the v11 rewrite of the v10 `addons/mpt` "AI 短视频（MPT）" addon:
// it drives a MoneyPrinterTurbo service to synthesise a promotional short video
// for a vod. The slug is `aivideo`, not `mpt` — v11's `mpt` is the unrelated
// 会员付费点播 plugin. The plugin listens on no hook points (its Hooks are
// empty in lifecycle/registry.go); it owns the task table
// `plugin_aivideo_task`, a cron entry that advances tasks, and the
// enable/uninstall lifecycle callbacks (ensure the write-back player entry on
// enable; reclaim orphan result objects before a drop-data uninstall).
//
// The package is self-contained and side-effect free: persistence (the
// `plugin` status read, the `plugin_aivideo_task` rows, the vod/vod_play_url
// reads) is expressed through the Repository interface, the MoneyPrinterTurbo
// REST calls through the Client interface, the result-object storage through
// the ObjectStore interface, the whole-round advance mutex through the Lock
// interface and the per-action quota through the RateLimiter interface. Tests
// run against in-memory implementations with synthetic values only; no
// database, cache, network or real credential is involved.
//
// The semantics mirrored from v11:
//
//   - Task status is the six-value machine 0 待提交 / 1 已就绪 / 2 生成中 /
//     3 完成 / 4 失败 / 5 推进中（内部租约态，对站长等同 2）.
//   - The cron entry `GET /api/plugins/aivideo/cron` takes the token from the
//     `x-mpt-token` header or the `token` query parameter and compares it to
//     the configured cron_token with a fixed-length constant-time comparison
//     (crypto/subtle): an empty / shorter-than-16-bytes / mismatching token is
//     rejected 403; a disabled plugin is rejected 404 (v11 AivideoAdminService::
//     cron uses NotFound, unlike the admin actions which use plugin_not_enabled
//     422 — see docs/reference/domains/07-plugin.md §H, resolved here to the
//     v11 behaviour).
//   - advance is idempotent: a whole-round lock (SET NX EX) makes one round win
//     and the loser report busy without touching any task; inside a round each
//     RUNNING task is claimed with a conditional RUNNING→WORKING update keyed
//     on its updated_at, so a task is processed exactly once per round even
//     without the lock (Valkey failure degrades to unlocked, v11 same).
//   - A drop-data uninstall (BeforeUninstall(dropData=true)) first reaps result
//     objects that no longer have any referrer (no other task and no
//     vod_play_url), because once the table is dropped they can never be
//     recognised again.
package aivideo

import (
	"errors"
	"time"
)

// Task status values, mirroring v11 AivideoTaskService::STATUS_* and the
// plugin_aivideo_task.status column semantics (0 待提交 / 1 已就绪 / 2 生成中 /
// 3 完成 / 4 失败 / 5 推进中).
const (
	StatusNew     int8 = 0 // 待提交
	StatusReady   int8 = 1 // 已就绪
	StatusRunning int8 = 2 // 生成中
	StatusDone    int8 = 3 // 完成
	StatusFailed  int8 = 4 // 失败
	StatusWorking int8 = 5 // 推进中（内部租约态，对站长等同 2）
)

// Advance round constants, mirroring v11 AivideoTaskService.
const (
	// TaskTTL is the "生成中" wall-clock limit (seconds) from the most recent
	// submission; a task older than this is failed for timeout.
	TaskTTL = 7200
	// LeaseSeconds is the claim lease: a WORKING row whose updated_at is older
	// than this is treated as an abandoned claim and returned to RUNNING.
	LeaseSeconds = 600
	// ReadyStaleSeconds re-submits a READY row that has not been submitted
	// within this many seconds (at most one per round).
	ReadyStaleSeconds = 300
	// AdvanceDeadline is the per-round wall-clock cap; remaining tasks are
	// deferred to the next round.
	AdvanceDeadline = 90
	// PageSize is the task-list page size (v10 Api::PAGE_SIZE).
	PageSize = 20
	// MaxCleanupBatch is the cleanup hard cap (v11 cleanup limit 500).
	MaxCleanupBatch = 500
	// MaxPurgeBatch is the orphan-reclaim batch cap per pass (v11 200).
	MaxPurgeBatch = 200
)

// Machine codes carried by this package's errors, matching v11 ErrorCode so the
// HTTP adapter maps them 1:1 (forbidden → 403, not_found → 404, the rest →
// 422/429/503).
const (
	CodeForbidden             = "forbidden"
	CodeNotFound              = "not_found"
	CodeNotInstalled          = "plugin_not_installed"
	CodeNotEnabled            = "plugin_not_enabled"
	CodeFailed                = "aivideo_failed"
	CodeTooManyRequests       = "too_many_requests"
	CodeDependencyUnavailable = "dependency_unavailable"
)

// Sentinel errors, returned directly (unwrapped) so callers can use errors.Is;
// Code maps them back to their v11 machine codes.
var (
	ErrForbidden             = errors.New("aivideo: forbidden")
	ErrNotFound              = errors.New("aivideo: not_found")
	ErrNotInstalled          = errors.New("aivideo: plugin_not_installed")
	ErrNotEnabled            = errors.New("aivideo: plugin_not_enabled")
	ErrTaskNotFound          = errors.New("aivideo: task_not_found")
	ErrTaskRunning           = errors.New("aivideo: task_running")
	ErrTooManyRequests       = errors.New("aivideo: too_many_requests")
	ErrDependencyUnavailable = errors.New("aivideo: dependency_unavailable")
)

// ErrFailed is the generic business-failure sentinel (v10 code=0 → 422
// aivideo_failed). The concrete sanitised v11 text is wrapped via fmt.Errorf
// with %w so errors.Is still matches and the message stays desensitised.
var ErrFailed = errors.New("aivideo: aivideo_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrNotInstalled):
		return CodeNotInstalled
	case errors.Is(err, ErrNotEnabled):
		return CodeNotEnabled
	case errors.Is(err, ErrFailed):
		return CodeFailed
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	default:
		return ""
	}
}

// Task is one plugin_aivideo_task row as this slice reads/writes it. The
// status machine and the six states are the business identity; there is no
// business unique key on the table (v11 same), so advance/retry/remove use
// conditional updates keyed on (status, updated_at) for idempotency.
type Task struct {
	ID          int64
	Mid         int8
	ObjID       int32
	ObjName     string
	Subject     string
	Script      string
	Terms       string
	Params      string // JSON snapshot of the payload last submitted to MPT
	RemoteID    string
	Progress    int8
	ResultURL   string
	Error       string
	Status      int8
	AdminID     int32
	CreatedAt   time.Time
	SubmittedAt *time.Time
	UpdatedAt   time.Time
}

// IsTerminal reports whether the task is in a terminal state (done/failed).
func (t Task) IsTerminal() bool { return t.Status == StatusDone || t.Status == StatusFailed }

// IsRunning reports whether the task is currently being generated or claimed
// for advancement (2 生成中 / 5 推进中).
func (t Task) IsRunning() bool { return t.Status == StatusRunning || t.Status == StatusWorking }

// VodHit is one search result from the vod picker (v11 searchVods).
type VodHit struct {
	ID    int64
	Name  string
	Year  int32
	Class string
}

// Vod is the subset of vod fields the script preview reads (v11 ScriptBuilder::
// loadVod).
type Vod struct {
	ID       int64
	Name     string
	Sub      string
	Year     string
	Area     string
	Class    string // 扩展分类名，逗号分隔
	Tag      string // 标签名，逗号分隔
	Actor    string // 演员，逗号分隔
	Director string // 导演，逗号分隔
	Score    string
	Blurb    string
	Content  string
}

// AdvanceCounts is the advance round result, mirroring v11 advance()'s data
// shape {checked, deferred, done, failed, pending, busy}.
type AdvanceCounts struct {
	Checked  int
	Deferred int
	Done     int
	Failed   int
	Pending  int
	Busy     int
}
