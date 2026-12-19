package statrolluphour

import "context"

// Handler is the stat:rollup-hour command entry point: it wraps a Service and
// exposes Run(ctx, at) returning (output, error), the same shape the schedule
// runner dispatches through (schedule.Runner). at is the raw --at value; ""
// means "omitted" and computes the last fully-completed hour. Any error —
// invalid --at, a store failure, a bumper failure or a missing dependency —
// returns a non-nil error, which the schedule runner maps to a non-zero exit
// code (v11 StatRollupHour::execute returns 1 on RuntimeException /
// InvalidArgumentException). It never returns a fake success.
type Handler struct {
	svc *Service
}

// NewHandler builds a Handler over store. Optional Service options (WithClock /
// WithBumper) are wired by the integrator when the production cache adapter
// exists.
func NewHandler(store Store, opts ...Option) *Handler {
	return &Handler{svc: New(store, opts...)}
}

// Run executes stat:rollup-hour and renders the v11 <info> output line on
// success.
func (h *Handler) Run(ctx context.Context, at string) (string, error) {
	res, err := h.svc.RollupHour(ctx, at)
	if err != nil {
		return "", err
	}
	return res.Summary(), nil
}
