// Package securityprune implements the D15「安全清理」command handler:
// security:prune (v11 app/common/command/SecurityPrune.php + the business logic
// in app/common/service/security/SecurityPruneService.php, 取舍 8「保留期下限
// 不可为 0」).
//
// One command cleans three tables, each retention window computed from its own
// timestamp column:
//
//   - access_anomaly: every row whose created_at is older than the retention
//     window is removed outright — anomaly-detection events are diagnostic
//     data with no reason to outlive their window.
//   - monitor_abnormal_access: the IP×minute aggregate rows whose stat_min
//     (epoch seconds) is older than the same window are removed (issue #746:
//     this table shares the access_anomaly retention days, because v10
//     retain_access_days governed exactly this table).
//   - ip_block: only rows that are BOTH old and already ineffective
//     (revoked_at IS NOT NULL OR expires_at < now) are removed. A still-active
//     block is never deleted no matter how old it is — this command must never
//     remove a block that is still protecting the site.
//
// --days bounds are [1,3650] (MinDays/MaxDays). --days=0 is illegal input, not
// a "do not clean" sentinel (取舍 8). When --days is not passed, access_anomaly
// and monitor_abnormal_access use the configured security.anomaly_retain_days
// (factory default 30, clamped to [1,365]; issue #606), while ip_block uses the
// DEFAULT_DAYS=90 window.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through a small injected Store interface, so the GORM adapter (gorm_store.go)
// plugs the real tables without the package logic changing. Tests run against
// an in-memory store and a temp-file SQLite schema with synthetic data only; no
// database, network or real data is involved.
//
// Schedule registration is deliberately NOT part of this package: the
// security:prune entry in the shared ScheduleRegistry and its dispatch in the
// schedule worker are the integrator's serial-wiring concern (see
// server/initialize/schedule_worker.go).
package securityprune

import (
	"errors"
	"fmt"
)

// DateTimeLayout mirrors v11 date('Y-m-d H:i:s'); the fixed-width layout makes
// lexicographic string comparison equal to chronological comparison for the
// created_at/expires_at datetime columns.
const DateTimeLayout = "2006-01-02 15:04:05"

// daySeconds is the fixed day length in seconds used by the v11 retention
// arithmetic ($now - $days * 86400). It is intentionally not calendar-day
// arithmetic (AddDate), matching v11's epoch-second subtraction exactly.
const daySeconds = 86400

// Days bounds and defaults (v11 SecurityPruneService constants).
const (
	// DefaultDays is the --days default when the option is not passed (v11
	// SecurityPruneService::DEFAULT_DAYS): the ip_block retention window.
	DefaultDays = 90
	// MinDays / MaxDays are the inclusive --days bounds (v11 MIN_DAYS=1 /
	// MAX_DAYS=3650). --days=0 is illegal, not a "do not clean" sentinel.
	MinDays = 1
	MaxDays = 3650
)

// Anomaly-retention clamp and default (issue #606 / #746): when --days is not
// passed, access_anomaly and monitor_abnormal_access use the configured
// security.anomaly_retain_days, clamped to [1,365].
const (
	MinAnomalyDays           = 1
	MaxAnomalyDays           = 365
	DefaultAnomalyRetainDays = 30
)

// MonitorDisabledMessage is v11 MonitorSwitch::DISABLED_MESSAGE: the command
// output when the monitor master switch (config monitor.enabled) is off. This
// is a legitimate "disabled" skip (exit 0), not a fake success — the command
// explicitly does not touch any metric/security table in that case.
const MonitorDisabledMessage = "monitor disabled"

// Result is the per-table delete counts returned by Prune, mirroring v11
// SecurityPruneService::prune's return array
// {access_anomaly, ip_block, monitor_abnormal_access}.
type Result struct {
	// AccessAnomaly is the number of access_anomaly rows removed.
	AccessAnomaly int64
	// IPBlock is the number of ineffective ip_block rows removed.
	IPBlock int64
	// MonitorAbnormalAccess is the number of monitor_abnormal_access rows
	// removed.
	MonitorAbnormalAccess int64
}

// Sentinel errors. ErrInvalidDays is returned (wrapped) when days is outside
// [MinDays, MaxDays]; callers use errors.Is to map it to the v11
// InvalidArgumentException / exit code 1.
var (
	// ErrInvalidDays reports a --days value outside [MinDays, MaxDays].
	ErrInvalidDays = errors.New("securityprune: invalid days")
)

// invalidDaysError formats the v11 InvalidArgumentException message for an
// out-of-bounds days value, wrapping ErrInvalidDays so errors.Is still matches.
func invalidDaysError(days int) error {
	return fmt.Errorf("%w: --days 必须是 %d-%d 之间的整数（取舍 8：保留期下限不可为 0），got %d",
		ErrInvalidDays, MinDays, MaxDays, days)
}

// clampAnomalyDays clamps the anomaly retention window to [MinAnomalyDays,
// MaxAnomalyDays], mirroring v11 min(365, max(1, $anomalyDays)). A directly
// written out-of-range config value can never become a "future threshold" that
// empties the whole table (issue #606).
func clampAnomalyDays(days int) int {
	if days < MinAnomalyDays {
		return MinAnomalyDays
	}
	if days > MaxAnomalyDays {
		return MaxAnomalyDays
	}
	return days
}
