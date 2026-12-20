// Package scheduletick implements the D16 `schedule:tick` command handler
// (v11 app/common/command/ScheduleTick.php). It is a thin command-layer
// wrapper over the already-implemented single-process scheduler loop
// (schedule.ScheduleTickRunner.Tick): it adds the command's fail-closed
// dependency contract and the optional per-tick monitor heartbeat, then
// delegates the entire selection / disabled-list / execution / failure
// aggregation to the schedule package — it never re-implements the loop.
//
// Why not re-implement: schedule.ScheduleTickRunner.Tick is the single
// authoritative tick loop — selection via the pure schedule.IsDue predicate,
// the issue #395 disabled-list read, per-entry execution, failure aggregation
// and the non-zero overall exit code (schedule.ErrTickFailed). A second copy of
// that loop here would drift and produce two divergent state semantics (this
// was the rejected prior attempt). This package only owns the concerns the loop
// itself cannot own: nil-dependency fail-closed validation (the loop panics on
// a nil registry/store/runner) and the best-effort monitor heartbeat (v11
// ScheduleTick::execute records it before selection).
//
// Fail-closed contract: a nil registry / store / runner is a wiring bug and
// makes Execute return a sentinel error (mapped by the caller to a non-zero
// exit code) before any work happens — never a panic, never a silent no-op,
// never a fake success. A tick with at least one failing entry returns
// schedule.ErrTickFailed (non-zero exit); only a fully clean tick returns nil.
//
// Scheduler registration (making `schedule:tick` a schedulable entry and
// dispatching it in the production command runner) is the integrator's serial
// wiring, deliberately not done here.
package scheduletick

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
)

// Heartbeat records one scheduler tick for the monitor (v11
// MonitorHeartbeatService::recordTick, deployment plan 18S). It is best-effort
// by design: the hook carries no error return because v11's recordTick must
// never fail the tick (Valkey degradation semantics), and a nil Heartbeat
// simply disables the heartbeat. The D15 monitor service that backs it is
// wired by the integrator.
type Heartbeat func(now time.Time)

// Missing-dependency sentinel errors. Execute returns them before any work is
// attempted; the caller maps a non-nil error to a non-zero exit code.
var (
	ErrRegistryNotWired = errors.New("schedule:tick: registry not wired (missing dependency)")
	ErrStoreNotWired    = errors.New("schedule:tick: store not wired (missing dependency)")
	ErrRunnerNotWired   = errors.New("schedule:tick: runner not wired (missing dependency)")
)

// Handler implements the schedule:tick command body. It is a thin wrapper over
// schedule.ScheduleTickRunner; see the package doc for the split of
// responsibilities.
type Handler struct {
	registry  *schedule.Registry
	store     schedule.Store
	runner    schedule.Runner
	heartbeat Heartbeat
}

// New returns a Handler over the given registry, store and command runner. All
// three are required: nil values make Execute fail closed (see the package
// doc). schedule.DefaultRegistry() supplies the production registry; the
// integrator supplies the GORM store (schedule.GormStore) and the production
// command runner.
func New(registry *schedule.Registry, store schedule.Store, runner schedule.Runner) *Handler {
	return &Handler{registry: registry, store: store, runner: runner}
}

// SetHeartbeat wires the optional per-tick monitor heartbeat. nil disables it.
// It returns h for chaining.
func (h *Handler) SetHeartbeat(hb Heartbeat) *Handler {
	if h != nil {
		h.heartbeat = hb
	}
	return h
}

// Execute runs one scheduler pass and returns the structured report. It
// delegates the whole loop (selection, disabled-list read, per-entry execution,
// failure aggregation) to schedule.NewTickRunner(...).Tick — the single
// authoritative implementation — and only adds the command-layer concerns:
//
//  1. fail-closed dependency validation: a nil registry / store / runner is a
//     wiring bug and returns a sentinel error before any work (the underlying
//     loop would otherwise panic on a nil dependency, or silently skip the
//     disabled-list read for a nil store while running non-toggleable entries).
//  2. the best-effort monitor heartbeat, recorded before selection (v11
//     ScheduleTick::execute order).
//
// The returned error maps to the command's exit code: nil = exit 0 (clean
// round, including a round with nothing due); schedule.ErrTickFailed = exit
// non-zero (at least one entry failed or was dirty); a sentinel error = exit
// non-zero (missing dependency). Execute never reports success (nil error) when
// a dependency is missing or an entry failed.
func (h *Handler) Execute(ctx context.Context) (schedule.TickReport, error) {
	if h == nil || h.registry == nil {
		return schedule.TickReport{}, ErrRegistryNotWired
	}
	if h.store == nil {
		return schedule.TickReport{}, ErrStoreNotWired
	}
	if h.runner == nil {
		return schedule.TickReport{}, ErrRunnerNotWired
	}

	if h.heartbeat != nil {
		// v11 records the heartbeat with the same clock it selects with. The
		// selection clock lives inside schedule.Tick (its single authoritative
		// time.Now); the heartbeat uses this handler's own time.Now, so the two
		// can differ by microseconds. That is immaterial for an alive-signal
		// heartbeat and is documented here rather than re-derived by
		// duplicating the loop's clock.
		h.heartbeat(time.Now())
	}

	return schedule.NewTickRunner(h.registry, h.store, h.runner).Tick(ctx)
}
