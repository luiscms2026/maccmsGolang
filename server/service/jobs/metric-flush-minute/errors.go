package metricflushminute

import "errors"

// ErrMetricsUnavailable is returned when the Valkey minute buckets could not be
// read (v11 MetricsUnavailableException). The command must surface it as a
// non-zero exit (fail-closed), never as a successful empty flush — an empty
// flush means "no observations this minute", while a read failure means "we
// have no idea whether there were observations", which the two are not allowed
// to be conflated.
var ErrMetricsUnavailable = errors.New("metric-flush-minute: valkey minute buckets unavailable")

// ErrStoreUnavailable is returned when the metric_minute store cannot be
// written (missing database wiring or a transaction failure). The command must
// surface it as a non-zero exit rather than silently dropping the flushed rows.
var ErrStoreUnavailable = errors.New("metric-flush-minute: metric_minute store unavailable")
