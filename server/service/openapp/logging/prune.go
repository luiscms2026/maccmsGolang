package logging

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// open-app-log:prune day bounds (v11 OpenAppLogPrune 0-3650 and the
// config.open_app.log_retain_days default 90).
const (
	// LogRetainDaysDefault is the config.open_app.log_retain_days fallback when
	// the command's --days option is omitted (v11 default 90).
	LogRetainDaysDefault = 90
	// LogRetainDaysMin is the inclusive lower bound for an explicit --days
	// (0 = skip pruning).
	LogRetainDaysMin = 0
	// LogRetainDaysMax is the inclusive upper bound for an explicit --days.
	LogRetainDaysMax = 3650
)

// ErrInvalidDays is returned when a command's --days is outside its valid
// range (Prune: 0-3650; Archive: 1-31). The command layer maps a non-nil error
// to exit code 1, so a negative/over-large --days is a visible failure rather
// than a silent no-op or a destructive full-table sweep.
var ErrInvalidDays = errors.New("openapp/logging: invalid days")

// errMissingDependency marks a mis-wired service (nil db / nil usage source):
// it fails closed instead of panicking.
var errMissingDependency = errors.New("openapp/logging: missing dependency")

// PruneResult summarizes one prune pass: the number of rows physically deleted
// and whether the pass was skipped (days == 0).
type PruneResult struct {
	Deleted int64
	Skipped bool
}

// LogPruner is the open-app-log:prune command body (v11
// OpenAppLogPrune::execute): it physically deletes open_app_log rows whose
// created_at is older than the retain window (now - days*86400s), keeping the
// most recent `days` days.
type LogPruner struct {
	db  *gorm.DB
	now func() time.Time // wall clock driving the cutoff (tests override)
}

// NewLogPruner returns a LogPruner backed by db. now defaults to time.Now;
// tests may override the unexported field.
func NewLogPruner(db *gorm.DB) *LogPruner { return &LogPruner{db: db, now: time.Now} }

// Prune deletes open_app_log rows older than `days` days (by created_at).
//
//   - days == 0: skip — return PruneResult{Skipped: true} with no delete.
//   - days < 0 or days > LogRetainDaysMax: return ErrInvalidDays (the command
//     layer maps it to exit code 1). A negative days would otherwise move the
//     cutoff into the future and DELETE WHERE created_at < future could sweep
//     the whole table.
//   - otherwise: DELETE ... WHERE created_at < now - days*86400s.
//
// The caller resolves the effective days from config (LogRetainDaysDefault
// when the --days option is omitted); this method only validates and executes.
func (p *LogPruner) Prune(ctx context.Context, days int) (PruneResult, error) {
	if days < LogRetainDaysMin || days > LogRetainDaysMax {
		return PruneResult{}, ErrInvalidDays
	}
	if p.db == nil {
		return PruneResult{}, errMissingDependency
	}
	if days == 0 {
		return PruneResult{Skipped: true}, nil
	}

	threshold := p.now().Add(-time.Duration(days) * 86400 * time.Second)
	res := p.db.WithContext(ctx).
		Where("created_at < ?", threshold).
		Delete(&openAppLogRow{})
	if res.Error != nil {
		return PruneResult{}, res.Error
	}
	return PruneResult{Deleted: res.RowsAffected}, nil
}
