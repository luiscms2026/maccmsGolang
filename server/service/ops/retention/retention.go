// Package retention implements the D15 「留存计算」 slice of the ops domain:
// StatRetentionService::computeCell (app/common/service/analytics/StatRetentionService.php)
// and the surrounding stat:retention batch entry. It is the only writer of the
// `visitor` cohort in `stat_retention` (issue #735: the sibling `register`
// cohort is written by stat:rollup 日汇总, not here).
//
// Visitor semantics follow the stat_hour/stat_day UV 口径 exactly (取舍 8):
// a "visitor" is a distinct (ip_truncated, device_category) combination, not a
// real person — stat_session does not store a uid, so retention cannot and
// must not be more precise than that. cohort_size is the number of distinct
// visitors whose first session started on cohort_date; returned_count is how
// many of them also had a session starting on cohort_date + interval_days.
//
// Idempotency (v11 StatRetentionService::computeCell): each cell is written by
// "in one transaction DELETE the existing (cohort_date, cohort_type,
// interval_days) row, then INSERT the freshly computed row" — never a
// conditional update, to avoid the affected-rows trap. The
// uk_cohort_type_interval unique key is the foundation of that design and the
// last line of defence against a duplicate row.
//
// retention_rate is NOT stored in stat_retention (v11 computes it at read time
// in AnalyticsQueryService::rate); it is a derived field returned by
// ComputeCell/ComputeBatch for callers and tests: round(returned/cohort, 4),
// 0.0 when cohort <= 0.
package retention

import (
	"errors"
	"math"
)

// Date layouts mirroring v11's date('Y-m-d') / date('Y-m-d H:i:s').
const (
	DateLayout     = "2006-01-02"
	DateTimeLayout = "2006-01-02 15:04:05"
)

// CohortTypeVisitor is stat_retention.cohort_type for the first-visit visitor
// cohort this service writes (v11 StatRetentionService::COHORT_TYPE).
const CohortTypeVisitor = "visitor"

// Days bounds mirroring v11 StatRetentionService::MIN_DAYS / MAX_DAYS.
const (
	MinDays = 1
	MaxDays = 365
)

// Cell is one computed retention cell: "cohort_date 当天首次出现的访客里，
// 有多少在 cohort_date + interval_days 那天又出现过".
// RetentionRate is derived (round(ReturnedCount/CohortSize, 4)) and is not
// persisted to stat_retention.
type Cell struct {
	CohortDate    string  // Y-m-d, the first-visit day
	CohortType    string  // "visitor" (this slice writes only visitor)
	IntervalDays  int     // 1 = 次日留存, 7 = 第 7 天留存
	CohortSize    int     // distinct visitors on cohort_date (denominator)
	ReturnedCount int     // of those, distinct visitors also seen on cohort_date+interval_days (numerator)
	RetentionRate float64 // round(ReturnedCount/CohortSize, 4); 0.0 when CohortSize <= 0
}

// VisitorKey is the (ip_truncated, device_category) approximate-visitor
// identity used for UV/retention deduplication (取舍 8: no uid is stored).
type VisitorKey struct {
	IPTruncated    string `gorm:"column:ip_truncated"`
	DeviceCategory string `gorm:"column:device_category"`
}

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; the HTTP/command adapter maps them to v11 machine codes.
var (
	// ErrInvalidDays is returned when --days is outside [1,365].
	ErrInvalidDays = errors.New("retention: invalid days")
	// ErrInvalidReference is returned when --at is not a valid "Y-m-d".
	ErrInvalidReference = errors.New("retention: invalid reference day")
	// ErrInvalidInterval is returned when computeCell's interval < 1.
	ErrInvalidInterval = errors.New("retention: invalid interval")
)

// Rate mirrors v11 AnalyticsQueryService::rate: round(returned/cohort, 4),
// returning 0.0 when cohort <= 0 (avoiding a division-by-zero). Both arguments
// are non-negative counts, so math.Round (round half away from zero) matches
// PHP round(..., 4, PHP_ROUND_HALF_UP) exactly for these inputs.
func Rate(returned, cohort int) float64 {
	if cohort <= 0 {
		return 0.0
	}
	return math.Round(float64(returned)/float64(cohort)*10000) / 10000
}
