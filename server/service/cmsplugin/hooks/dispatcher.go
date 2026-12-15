package hooks

import (
	"context"
	"fmt"
	"time"
)

// DefaultBudget is the cumulative time budget for one dispatch across all
// listeners (v11 HookDispatcher::TOTAL_BUDGET_MS). It is not a per-plugin
// timeout: a listener that overruns the budget is allowed to finish, and the
// next listener is then skipped. A truly blocked listener can still stall the
// current request — a known v11 limitation this slice deliberately does not
// try to paper over.
const DefaultBudget = 500 * time.Millisecond

// Plugin is a compiled-in hook listener. The registration order of the slice
// returned by Dispatcher.Enabled determines dispatch order.
type Plugin interface {
	// Slug is the plugin's stable identifier.
	Slug() string
	// Hooks lists the hook points this plugin listens on.
	Hooks() []string
	// Handle is the plugin's hook handler. out is shallow-merged into the
	// accumulated payload (later plugins may override earlier keys); drop=true
	// short-circuits the dispatch (the drop semantics only HookSseBeforePublish
	// callers consume); err is isolated as a non-blocking failure unless the
	// hook is blocking.
	Handle(ctx context.Context, hook string, payload map[string]any) (out map[string]any, drop bool, err error)
}

// Failure records one isolated (non-blocking) listener failure.
type Failure struct {
	Slug string
	Err  error
}

// Result is the outcome of one Filter dispatch.
type Result struct {
	// Payload is the accumulated, shallow-merged payload. It is nil when
	// Dropped is true (v11 filter returns false and discards the payload).
	Payload map[string]any
	// Dropped reports whether a listener returned drop=true, short-circuiting
	// the dispatch.
	Dropped bool
	// Elapsed is the cumulative listener handle time (excluding skipped
	// listeners, which are never called).
	Elapsed time.Duration
	// Skipped lists the slugs skipped for budget exhaustion, in dispatch order.
	Skipped []string
	// Failures lists the isolated listener failures, in dispatch order.
	Failures []Failure
}

// Logger receives the human-readable log lines the v11 implementation emits.
// The zero value of a *Dispatcher uses a no-op logger.
type Logger interface {
	Error(msg string)
	Warn(msg string)
}

// Metrics receives one observation per listener invocation (success or
// failure), tagged with "hook:slug". The zero value of a *Dispatcher uses a
// no-op metrics sink.
type Metrics interface {
	ObserveHookDuration(hook, slug string, d time.Duration)
}

// Dispatcher fans a hook out to the currently enabled plugins in registration
// order. The zero value is usable: Budget defaults to DefaultBudget, Now to
// time.Now, Log/Metrics to no-ops, and Enabled to "no listeners".
type Dispatcher struct {
	// Budget is the cumulative budget per dispatch; values <= 0 mean
	// DefaultBudget.
	Budget time.Duration
	// Now returns the current time; nil means time.Now. Injectable for tests.
	Now func() time.Time
	// Log receives isolated-failure errors and budget-skip warnings; nil means
	// no-op.
	Log Logger
	// Metrics receives per-listener duration observations; nil means no-op.
	Metrics Metrics
	// Enabled returns the currently enabled plugins (plugin.status = 2) in
	// registration order. The dispatcher filters them by Hooks(). nil means no
	// listeners are dispatched. A returned error propagates to the caller: it
	// is an infrastructure failure, not an isolated plugin failure.
	Enabled func() ([]Plugin, error)
}

func (d *Dispatcher) budget() time.Duration {
	if d.Budget > 0 {
		return d.Budget
	}
	return DefaultBudget
}

func (d *Dispatcher) now() func() time.Time {
	if d.Now != nil {
		return d.Now
	}
	return time.Now
}

func (d *Dispatcher) log() Logger {
	if d.Log != nil {
		return d.Log
	}
	return noopLogger{}
}

func (d *Dispatcher) metrics() Metrics {
	if d.Metrics != nil {
		return d.Metrics
	}
	return noopMetrics{}
}

func (d *Dispatcher) enabled() ([]Plugin, error) {
	if d.Enabled == nil {
		return nil, nil
	}
	return d.Enabled()
}

// Filter fans hook out to the enabled listeners in order, accumulating their
// returned maps into a shallow merge. A listener error is isolated (logged and
// skipped) for non-blocking hooks, and propagated for blocking hooks; a
// listener returning drop=true short-circuits with Dropped set; the remaining
// listeners are skipped once the cumulative budget is exhausted.
//
// The input payload is never mutated: the accumulated result starts as a
// shallow copy of payload.
func (d *Dispatcher) Filter(ctx context.Context, hook string, payload map[string]any) (Result, error) {
	if !IsKnown(hook) {
		return Result{}, fmt.Errorf("%w: %q", ErrUnknownHookPoint, hook)
	}
	plugins, err := d.enabled()
	if err != nil {
		return Result{}, err
	}

	res := Result{Payload: cloneMap(payload)}
	budget := d.budget()
	now := d.now()
	log := d.log()
	metrics := d.metrics()

	for _, p := range plugins {
		if !listens(p, hook) {
			continue
		}
		if res.Elapsed >= budget {
			log.Warn(fmt.Sprintf(
				"plugin hook budget exceeded, skip remaining listener: hook=%s skipped_slug=%s elapsed_ms=%.2f budget_ms=%.2f",
				hook, p.Slug(), float64(res.Elapsed.Milliseconds()), float64(budget.Milliseconds()),
			))
			res.Skipped = append(res.Skipped, p.Slug())
			continue
		}

		start := now()
		out, drop, herr := call(ctx, p, hook, res.Payload)
		dur := now().Sub(start)
		res.Elapsed += dur
		metrics.ObserveHookDuration(hook, p.Slug(), dur)

		if herr != nil {
			if IsBlocking(hook) {
				return Result{}, herr
			}
			log.Error(fmt.Sprintf(
				"plugin hook failed (non-blocking, isolated): hook=%s slug=%s error=%s",
				hook, p.Slug(), herr,
			))
			res.Failures = append(res.Failures, Failure{Slug: p.Slug(), Err: herr})
			continue
		}

		if drop {
			res.Dropped = true
			res.Payload = nil
			return res, nil
		}

		res.Payload = merge(res.Payload, out)
	}

	return res, nil
}

// Notify is the observation-style dispatch: it runs the same pipeline as
// Filter but the caller does not consume the payload or the drop flag (v11
// HookDispatcher::notify). An isolated plugin failure never surfaces as an
// error; only an unknown hook point or an Enabled() error does.
func (d *Dispatcher) Notify(ctx context.Context, hook string, payload map[string]any) error {
	_, err := d.Filter(ctx, hook, payload)
	return err
}

// call invokes p.Handle, recovering a panic so it is isolated exactly like a
// returned error (the Go analog of PHP's catch (Throwable), which also covers
// Error, not just Exception).
func call(ctx context.Context, p Plugin, hook string, payload map[string]any) (out map[string]any, drop bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, drop = nil, false
			err = fmt.Errorf("plugin hook panic: %v", r)
		}
	}()
	return p.Handle(ctx, hook, payload)
}

// listens reports whether the plugin declared the hook.
func listens(p Plugin, hook string) bool {
	for _, h := range p.Hooks() {
		if h == hook {
			return true
		}
	}
	return false
}

// merge shallow-merges extra into base, mirroring PHP array_merge for string
// keys: keys from a later listener override earlier ones. base is mutated in
// place and returned.
func merge(base, extra map[string]any) map[string]any {
	if base == nil {
		base = make(map[string]any, len(extra))
	}
	for k, v := range extra {
		base[k] = v
	}
	return base
}

// cloneMap returns a shallow copy of in, never nil.
func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

type noopLogger struct{}

func (noopLogger) Error(string) {}
func (noopLogger) Warn(string)  {}

type noopMetrics struct{}

func (noopMetrics) ObserveHookDuration(string, string, time.Duration) {}
