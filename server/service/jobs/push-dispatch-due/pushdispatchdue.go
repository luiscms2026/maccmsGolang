// Package pushdispatchdue implements the D12 `push:dispatch-due` command — the
// scheduled entry point (ScheduleRegistry key push_dispatch_due, command literal
// `push:dispatch-due`) that claims due Web Push batches and resets stuck ones,
// mirroring v11 PushDispatchDue (app/common/command/PushDispatchDue.php:53).
//
// Core facts reproduced from v11:
//
//   - Readiness gate (issue #818): the command does nothing when Web Push is not
//     ready — `webpush.enabled` off or `webpush.vapid_public_key` empty. Batches
//     stay status=0 (待推送) and no notify.push job is enqueued (v10
//     push_not_ready semantics). This is a clean skip (exit 0), NOT an error.
//   - Claim: the command scans status=0 queues ordered by id ASC, limited to the
//     run's claim cap, and conditionally updates each `WHERE id=? AND status=0`
//     to status=1. Only a row it really won (rows-affected 1) gets its first
//     notify.push job enqueued, so running the command twice in the same minute
//     delivers each pending batch exactly once.
//   - Watchdog: a status=1 queue whose updated_at is older than
//     `config.webpush.stuck_timeout_seconds` is reset back to status=0. The reset
//     runs AFTER the claim in one pass, so a reset queue is only claimed by the
//     NEXT pass (v11 execute() order: dispatchPendingQueues() then
//     resetStuckQueues()).
//   - `--batch`/`--max` overrides (v10 pushbroadcast() compatibility): both
//     optional, integer, 1..1000. An out-of-range value is a hard failure (non-nil
//     error → non-zero exit code) and enqueues nothing — never a silent clamp.
//     Defaults are config.webpush.batch_size (default 20) and MAX_DISPATCH_BATCH
//     (200).
//
// The command is a thin orchestration layer over the dispatch slice
// (service/notify/dispatch), which owns the ClaimDue rule (claim + watchdog reset
// over the Repository optimistic-lock boundary). This package owns exactly what
// the dispatch slice deliberately left open: the readiness gate, the override
// validation, and the notify.push enqueue side effect. Persistence is expressed
// through dispatch.Repository (the integrator wires dispatchstore.GormStore over
// the real push_queue/push_subscription tables) and delivery through the Enqueuer
// boundary (enqueue.go provides the production Valkey enqueuer).
//
// Out of scope for this slice (16 jobs / integrator): registering the
// scheduleCommandRunner case for key push_dispatch_due (the command already
// appears in schedule.DefaultRegistry), the notify.push job wrapper that maps
// dispatch.BatchResult.Outcome to delete/release/enqueue-next (that is the
// SendBatch consumer, a separate slice), and the real Web Push transport (the
// D12 "external channels are test doubles only" rule keeps it a Sender test
// double).
package pushdispatchdue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/dispatch"
)

// Override bounds for the explicit --batch/--max options (v11
// PushDispatchDue::MIN_OVERRIDE / MAX_OVERRIDE, aligned with
// config.webpush.batch_size min/max).
const (
	// MinOverride is the inclusive lower bound for an explicit --batch/--max.
	MinOverride = 1
	// MaxOverride is the inclusive upper bound for an explicit --batch/--max.
	MaxOverride = 1000
	// MaxDispatchBatch is the default single-run claim cap (v11 MAX_DISPATCH_BATCH).
	MaxDispatchBatch = 200
	// DefaultBatchSize is the config.webpush.batch_size default when the scope
	// key is absent or non-positive (v11 ConfigService webpush.batch_size default).
	DefaultBatchSize = 20
	// DefaultStuckTimeoutSeconds is the watchdog threshold default when the scope
	// key is absent or non-positive (v11 webpush.stuck_timeout_seconds default).
	DefaultStuckTimeoutSeconds = 1800
)

// ErrInvalidOverride is returned when an explicit --batch/--max is outside
// [MinOverride, MaxOverride]. The schedule layer maps a non-nil error to a
// visible failed run (non-zero exit code), never a silent clamp.
var ErrInvalidOverride = errors.New("pushdispatchdue: override out of range")

// ErrEnqueueUnavailable is returned when the command runs with no Enqueuer wired.
// It is detected BEFORE any queue is claimed, so a missing delivery dependency
// never leaves a claimed-but-undeliverable queue (fail closed, no false success).
var ErrEnqueueUnavailable = errors.New("pushdispatchdue: notify.push enqueuer not wired (missing dependency)")

// Config is the webpush config scope subset the command reads. The integrator
// wires ConfigSource over the config table (settings.ConfigStore.Load(ctx,
// "webpush")); this struct is the typed projection the command consumes, so the
// readiness gate and the defaults live in one place.
type Config struct {
	// Enabled is webpush.enabled (total switch; v11 default false).
	Enabled bool
	// VapidPublicKey is webpush.vapid_public_key (non-empty + enabled ⇒ ready).
	VapidPublicKey string
	// BatchSize is webpush.batch_size (default 20); <= 0 means "apply default".
	BatchSize int
	// StuckTimeoutSeconds is webpush.stuck_timeout_seconds (default 1800);
	// <= 0 means "apply default".
	StuckTimeoutSeconds int
}

// ConfigSource reads the webpush config scope. A read failure is surfaced
// verbatim by Run (fail closed), never treated as "not ready".
type ConfigSource interface {
	Get(ctx context.Context) (Config, error)
}

// Enqueuer delivers one notify.push job after a queue is claimed. The command
// enqueues exactly one job per claimed queue id; the payload carries
// {queue_id, batch_size} so the SendBatch consumer re-reads last_id from the row
// (never trusts a cursor from the job payload).
type Enqueuer func(ctx context.Context, queueID int64, batchSize int) error

// Options carries the explicit --batch/--max overrides already extracted by the
// caller (the schedule runner passes none; the v10 pushbroadcast() action passes
// pointers). nil means "use config/default".
type Options struct {
	// BatchSize overrides the per-batch subscription count (1..1000).
	BatchSize *int
	// MaxDispatch overrides the single-run claim cap (1..1000).
	MaxDispatch *int
}

// Result reports one command pass.
type Result struct {
	// NotReady is true when Web Push is not ready (enabled off or no public key):
	// the pass skipped with no claim, no enqueue and no reset.
	NotReady bool
	// Dispatched is the number of queues claimed and enqueued in this pass.
	Dispatched int
	// Reset is the number of stuck queues the watchdog reset back to status=0.
	Reset int64
}

// Summary renders the v11-style output lines for the schedule run log.
func (r Result) Summary() string {
	if r.NotReady {
		return "push:dispatch-due: 推送未启用（webpush.enabled 关闭或未配置公钥），本次不派发"
	}
	return fmt.Sprintf("push:dispatch-due: 已投递 %d 个待推送的 Web Push 批次\npush:dispatch-due: 看门狗已复位 %d 个卡死超时的批次", r.Dispatched, r.Reset)
}

// Command implements the `push:dispatch-due` scheduled command body.
type Command struct {
	dispatch *dispatch.Dispatch
	cfg      ConfigSource
	enqueue  Enqueuer
	now      func() time.Time
}

// New returns a Command backed by repo (the push_queue/push_subscription
// persistence boundary), cfg (the webpush config scope) and enqueue (the
// notify.push delivery boundary). A nil enqueue makes Run fail closed with
// ErrEnqueueUnavailable BEFORE claiming anything. The dispatch.Dispatch is
// constructed with a nil Sender because ClaimDue never delivers — SendBatch is
// the notify.push job's concern, not this command's.
func New(repo dispatch.Repository, cfg ConfigSource, enqueue Enqueuer) *Command {
	return &Command{
		dispatch: dispatch.New(repo, nil),
		cfg:      cfg,
		enqueue:  enqueue,
		now:      time.Now,
	}
}

// Run executes one pass of `push:dispatch-due`, mirroring v11
// PushDispatchDue::execute() order:
//
//  1. Read the webpush config (a read error is returned verbatim — fail closed).
//  2. Validate explicit --batch/--max overrides (1..1000); invalid → error
//     (non-zero exit), BEFORE the readiness gate — an out-of-range override is
//     a loud failure even when push is not ready, never a silent skip.
//  3. Readiness gate: not ready → Result{NotReady: true}, nil (skip, exit 0).
//  4. Claim pending queues + watchdog-reset stuck queues via dispatch.ClaimDue.
//  5. Enqueue one notify.push job per claimed queue id (fail closed on enqueue
//     error — already-claimed queues fall back via the watchdog next pass).
//
// The returned error is a hard failure the schedule layer maps to a visible
// failed run; the command never fabricates success.
func (c *Command) Run(ctx context.Context, opts Options) (Result, error) {
	if c.cfg == nil {
		return Result{}, errors.New("pushdispatchdue: nil ConfigSource")
	}
	cfg, err := c.cfg.Get(ctx)
	if err != nil {
		return Result{}, err
	}

	batchSize, err := resolveBatchSize(cfg, opts)
	if err != nil {
		return Result{}, err
	}
	maxDispatch, err := resolveMaxDispatch(opts)
	if err != nil {
		return Result{}, err
	}

	if !ready(cfg) {
		return Result{NotReady: true}, nil
	}

	if c.enqueue == nil {
		return Result{}, ErrEnqueueUnavailable
	}

	stuckSeconds := cfg.StuckTimeoutSeconds
	if stuckSeconds <= 0 {
		stuckSeconds = DefaultStuckTimeoutSeconds
	}

	claim, err := c.dispatch.ClaimDue(ctx, dispatch.ClaimOptions{
		MaxDispatch:  maxDispatch,
		StuckTimeout: time.Duration(stuckSeconds) * time.Second,
		Now:          c.now(),
	})
	if err != nil {
		return Result{}, err
	}

	dispatched := 0
	for _, id := range claim.Claimed {
		if err := c.enqueue(ctx, id, batchSize); err != nil {
			return Result{Dispatched: dispatched, Reset: claim.Reset},
				fmt.Errorf("push:dispatch-due: enqueue notify.push queue_id=%d: %w", id, err)
		}
		dispatched++
	}

	return Result{Dispatched: dispatched, Reset: claim.Reset}, nil
}

// ready mirrors v11 PushReadiness::isReady: enabled on AND public key non-empty
// (after trim).
func ready(cfg Config) bool {
	return cfg.Enabled && strings.TrimSpace(cfg.VapidPublicKey) != ""
}

// resolveBatchSize returns the effective per-batch subscription count: the
// explicit --batch override (validated 1..1000) when present, else
// config.webpush.batch_size with the DefaultBatchSize fallback.
func resolveBatchSize(cfg Config, opts Options) (int, error) {
	if opts.BatchSize != nil {
		if err := validateOverride("--batch", *opts.BatchSize); err != nil {
			return 0, err
		}
		return *opts.BatchSize, nil
	}
	if cfg.BatchSize <= 0 {
		return DefaultBatchSize, nil
	}
	return cfg.BatchSize, nil
}

// resolveMaxDispatch returns the single-run claim cap: the explicit --max
// override (validated 1..1000) when present, else MaxDispatchBatch.
func resolveMaxDispatch(opts Options) (int, error) {
	if opts.MaxDispatch != nil {
		if err := validateOverride("--max", *opts.MaxDispatch); err != nil {
			return 0, err
		}
		return *opts.MaxDispatch, nil
	}
	return MaxDispatchBatch, nil
}

// validateOverride enforces the v11 --batch/--max range [1, 1000]. An
// out-of-range value is a hard failure (non-zero exit), never a silent clamp —
// the same contract as PushDispatchDue::execute() returning 1.
func validateOverride(name string, v int) error {
	if v < MinOverride || v > MaxOverride {
		return fmt.Errorf("%w: %s must be in [%d,%d], got %d", ErrInvalidOverride, name, MinOverride, MaxOverride, v)
	}
	return nil
}
