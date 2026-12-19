package statrollup

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Handler implements the stat:rollup command body (v11
// app/common/command/StatRollup.php): it validates the --granularity enum,
// runs the rollup over the Service, and renders the command output. It is
// fail-closed: a non-nil error maps to a non-zero exit code (a visible failure
// recorded in schedule_run.output), never a silent no-op and never a fake
// success.
//
// The pure rollup computation lives in Service (this package) over a narrow
// Store interface, plus the production GormStore. This package supplies both
// halves because stat:rollup has no pre-existing service elsewhere in the ops
// domain to reuse. The command half provides:
//
//  1. the --granularity / --at option parsing (v11 StatRollup::execute does the
//     --granularity enum validation in the command layer, in front of the
//     service);
//  2. the success-output rendering and the error → non-zero-exit mapping
//     (fail-closed), exactly the responsibilities v11 puts in the command
//     class rather than the service.
//
// Scheduler registration is the integrator's serial wiring: stat:rollup is a
// manual command (raw/commands.tsv:54) and is not itself a schedule entry; the
// zero-argument scheduler wrappers stat:rollup-day / stat:rollup-hour are
// separate command slices. This package only exposes the handler the schedule
// command runner dispatches to; it never touches the registry, the shared
// router, menus, migrations, dependencies or lock files.
type Handler struct {
	svc *Service
}

// NewHandler returns a Handler wrapping a Service over store. A nil store is a
// wiring bug, not a reason to panic: it yields a Handler whose Run fails closed
// with ErrStoreNotWired (the production wiring always passes a real GormStore).
func NewHandler(store Store, opts ...Option) *Handler {
	h := &Handler{}
	if store != nil {
		h.svc = New(store, opts...)
	}
	return h
}

// Args is the parsed stat:rollup command arguments.
type Args struct {
	// Granularity is the resolved --granularity ("hour" or "day"; ParseArgs
	// rejects a missing or invalid value).
	Granularity string
	// At is the --at bucket; "" means omitted (the service resolves the
	// previous complete hour / yesterday), mirroring v11's null-or-empty
	// conversion.
	At string
}

// ParseArgs parses the CLI form `stat:rollup --granularity=hour|day [--at=]`.
// It returns:
//
//   - (Args{}, ErrInvalidGranularity) when --granularity is missing or not
//     hour/day (v11 rejects both identically with a non-zero exit; there is no
//     silent default granularity);
//   - (Args, nil) when the options are well-formed. --at is passed through
//     verbatim (the service validates the format; a bare --at or --at= means
//     "omitted");
//   - (Args{}, error) on an unknown argument — a fail-closed parse error,
//     never a silent fallback.
func ParseArgs(args []string) (Args, error) {
	a := Args{}
	for _, arg := range args {
		switch {
		case arg == "--granularity":
			return Args{}, errors.New("stat:rollup: --granularity requires a value (--granularity=hour|day)")
		case strings.HasPrefix(arg, "--granularity="):
			a.Granularity = strings.TrimPrefix(arg, "--granularity=")
		case arg == "--at":
			a.At = ""
		case strings.HasPrefix(arg, "--at="):
			a.At = strings.TrimPrefix(arg, "--at=")
		default:
			return Args{}, fmt.Errorf("stat:rollup: unknown argument %q", arg)
		}
	}
	if a.Granularity != GranularityHour && a.Granularity != GranularityDay {
		return Args{}, fmt.Errorf("%w: %q", ErrInvalidGranularity, a.Granularity)
	}
	return a, nil
}

// Run executes stat:rollup and returns its command output. granularity is
// hour or day (re-validated defensively), at is the bucket ("" means omitted,
// and the service resolves the default). A non-nil error means the command
// failed and the caller must surface a non-zero exit code — never treat it as
// a silent skip or a fake success.
func (h *Handler) Run(ctx context.Context, granularity, at string) (string, error) {
	if h == nil || h.svc == nil {
		return "", ErrStoreNotWired
	}

	switch granularity {
	case GranularityHour:
		res, err := h.svc.RollupHour(ctx, at)
		if err != nil {
			return "", err
		}
		return renderOutput(granularity, res.BucketStart, res.Metrics), nil
	case GranularityDay:
		res, err := h.svc.RollupDay(ctx, at)
		if err != nil {
			return "", err
		}
		return renderOutput(granularity, res.BucketDate, res.Metrics), nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidGranularity, granularity)
	}
}

// renderOutput renders the v11 StatRollup::execute summary line (without the
// ThinkPHP <info> console tags — schedule_run.output is plain text):
//
//	已计算 <granularity> 聚合（bucket=<bucket>）：pv=<n> uv=<n> session=<n> bounce=<n> events=<n>
func renderOutput(granularity, bucket string, m Metrics) string {
	return fmt.Sprintf(
		"已计算 %s 聚合（bucket=%s）：pv=%d uv=%d session=%d bounce=%d events=%d",
		granularity, bucket, m.PvCount, m.UvCount, m.SessionCount, m.BounceSessionCount, len(m.EventCounts),
	)
}
