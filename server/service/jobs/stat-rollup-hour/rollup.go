// Package statrolluphour implements the D15 `stat:rollup-hour` command
// handler: the v11 StatRollupHour command + StatRollupService::rollupHour
// (app/common/command/StatRollupHour.php,
// app/common/service/analytics/StatRollupService.php), which pre-computes the
// hour-granularity aggregates `stat_hour` + `stat_hour_dim` from the
// `stat_session` / `stat_pv` / `stat_event` detail tables.
//
// Field semantics (v11 StatRollupService::rollupHour, and the stat_hour table
// migration 20260920000701):
//   - pv_count:        COUNT of stat_pv rows whose created_at is in the window.
//   - session_count:   COUNT of stat_session rows whose started_at is in the
//     window (a session counts into the window where it first started).
//   - uv_count:        COUNT(DISTINCT visitor_id) over those sessions, with
//     the empty visitor_id excluded (issue #1950: UV is by anonymous
//     visitor_id, not the old (ip_truncated, device_category) approximation).
//   - bounce_session_count: of those sessions, the number whose session_id
//     appears at most once across the whole stat_pv table (classic single-page
//     bounce; sessions with 0 or 1 PV both count).
//   - event_counts:    stat_event grouped by event_name (only names actually
//     present in the window; never pre-filled zeros).
//
// Idempotency (v11): a bucket is written by "in one transaction DELETE the
// existing stat_hour_dim rows for bucket_start, INSERT the freshly computed
// dim rows, DELETE the existing stat_hour row for bucket_start, INSERT the
// freshly computed row" — never a conditional update, to avoid the
// affected-rows trap. The uk_bucket_start / uk_bucket_dim unique keys are the
// last line of defence against duplicate rows.
//
// The Service holds no database handle: all I/O goes through the injected
// Store (a GORM adapter in production, MemoryStore in tests). The schema
// itself (stat_hour / stat_hour_dim and the detail tables) is created by the
// D15 schema migrations (service/schema/stat_*), not here.
//
// Schedule wiring (key stat_rollup_hour → command stat:rollup-hour, hourly_at
// minute 5) is the integrator's serial assembly — this package only provides
// the handler and its output/exit contract, mirroring the v11
// StatRollupHour::execute exit code (0 on success, 1 on any error, never a
// silent no-op).
package statrolluphour

import (
	"errors"
	"fmt"
)

// CommandName is the v11 command name registered in ScheduleRegistry.
const CommandName = "stat:rollup-hour"

// ScheduleKey is the v11 ScheduleRegistry key for this command.
const ScheduleKey = "stat_rollup_hour"

// CacheDomain is the analytics report cache domain invalidated after a
// successful rollup (v11 AnalyticsReportService::CACHE_DOMAIN, issue #1824).
const CacheDomain = "analytics"

// Time layouts mirroring v11 date('Y-m-d') / date('Y-m-d H:i') /
// date('Y-m-d H:i:s'). bucket_start and the window boundaries are always the
// fixed-width "Y-m-d H:i:s" string, so lexicographic comparison is a plain
// time comparison (v11 semantics).
const (
	DateLayout     = "2006-01-02"
	HourLayout     = "2006-01-02 15:04"
	DateTimeLayout = "2006-01-02 15:04:05"
)

// Metrics is the window-level aggregate (v11 computeMetrics return shape).
type Metrics struct {
	PVCount            int
	UVCount            int
	SessionCount       int
	BounceSessionCount int
	// EventCounts maps event_name → count. Empty when the window has no events
	// (JSON-marshalled as {} by the store, matching the v11 "JSON 映射" shape).
	EventCounts map[string]int
}

// DimRow is one stat_hour_dim row (v11 computeHourDims output element).
type DimRow struct {
	DimType      string // "all" (dim_key "") or "device" (dim_key = device_type)
	DimKey       string
	PVCount      int
	UVCount      int
	SessionCount int
}

// Result is the rollupHour return shape: the bucket plus the computed metrics
// (v11 array_merge(['bucket_start' => $bucketStart], $metrics)).
type Result struct {
	BucketStart string
	Metrics
}

// Summary renders the command output line (v11 StatRollupHour::execute
// <info> line). events is the number of distinct event names in the window.
func (r Result) Summary() string {
	return fmt.Sprintf("已计算 hour 聚合（bucket=%s）：pv=%d uv=%d session=%d bounce=%d events=%d",
		r.BucketStart, r.PVCount, r.UVCount, r.SessionCount, r.BounceSessionCount, len(r.EventCounts))
}

// Sentinel errors, returned unwrapped so callers can use errors.Is and the
// schedule runner maps any error to a non-zero exit code.
var (
	// ErrInvalidReference is returned when --at is not a valid "Y-m-d H:i" or
	// "Y-m-d H:i:s" (v11 InvalidArgumentException).
	ErrInvalidReference = errors.New("statrolluphour: invalid --at reference (want Y-m-d H:i or Y-m-d H:i:s)")

	// ErrStoreNotWired is returned when RollupHour runs without a store
	// (fail-closed precondition, never a fake success).
	ErrStoreNotWired = errors.New("statrolluphour: store not wired (missing dependency)")
)
