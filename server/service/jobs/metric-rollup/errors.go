package metricrollup

import "errors"

// ErrMetricsUnavailable is returned when the Valkey minute buckets could not be
// read (v11 MetricsUnavailableException). The command must surface it as a
// non-zero exit (fail-closed), never as a successful empty rollup — an empty
// rollup means "no observations in that hour", while a read failure means "we
// have no idea whether there were observations", which the two are not allowed
// to be conflated (15-ops.md G05).
var ErrMetricsUnavailable = errors.New("metric-rollup: valkey minute buckets unavailable")

// ErrStoreUnavailable is returned when the metric_hour / metric_minute /
// metric_day stores cannot be written (missing database wiring or a transaction
// failure). The command must surface it as a non-zero exit rather than silently
// dropping the rolled-up rows.
var ErrStoreUnavailable = errors.New("metric-rollup: metric store unavailable")

// ErrInvalidAt is returned when the optional --at option is not a valid
// "Y-m-d H:i" or "Y-m-d H:i:s" wall-clock time (v11 MetricRollup's
// InvalidArgumentException). The command maps it to a non-zero exit, the same
// failure class as a Valkey/store failure — "this pass did not succeed".
var ErrInvalidAt = errors.New("metric-rollup: invalid --at (want \"Y-m-d H:i\" or \"Y-m-d H:i:s\")")
