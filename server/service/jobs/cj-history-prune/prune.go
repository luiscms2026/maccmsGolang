// Package cjhistoryprune implements the D10 `cj:history-prune` command body:
// physically removes `cj_history` rows whose created_at is older than a
// retention window, mirroring v11 CjHistoryPrune
// (app/common/command/CjHistoryPrune.php:29) and the commands.tsv /
// backlog.tsv registration (`COMMAND cj:history-prune 10`).
//
// Core facts reproduced from v11:
//
//   - `cj_history` is the custom-rule collection (CJ) URL dedup fingerprint
//     table: `md5` is the char(32) primary key (md5 of the source URL) and
//     `created_at` (datetime, nullable) is the capture time used for expiry.
//     It only ever grows, so the scheduler prunes it daily to keep the "has
//     this URL already been collected" lookup fast.
//   - The retention cutoff is `now - days*86400s`, compared as
//     `created_at < threshold` (strictly less than). Rows at or inside the
//     window survive. Pruning only frees URLs to be re-collected later; it
//     never touches already-ingested vod/art/manga content.
//   - `--days` must be an integer in [1, 3650] (v11 default 90 when the option
//     is omitted). Unlike notify:prune / open-app-log:prune (which treat 0 as
//     "skip"), a `--days` of 0 is an explicit error here: v11 rejects it with
//     `--days 必须是 1-3650 之间的整数` and exits 1. A negative or over-large
//     `--days` is likewise a visible failure — a negative value would move the
//     cutoff into the future and sweep the whole table, so it must fail closed.
//
// The package is self-contained and depends only on *gorm.DB (already a server
// dependency). The DELETE is expressed over an unexported GORM row model pinned
// to the v11 `cj_history` table; it never migrates — the table's DDL is owned
// by the D10 collect slice (service/collect/cjstore.Models() already returns
// the CjHistoryModel for the integrator's central AutoMigrate). The wall clock
// (`now`) defaults to time.Now() (server-local time), matching v11's naive
// `date('Y-m-d H:i:s')` literal and cjstore's timeLayout, so the cutoff
// comparison stays on the same naive-local axis the rows were written in.
//
// Out of scope for this slice (left to the integrator's serial wiring): the
// schedule command dispatch (`cj_history_prune` → `cj:history-prune` is already
// a ScheduleRegistry entry keyed cj_history_prune, wired daily at 04:10; the
// `scheduleCommandRunner` case that maps the key to this Pruner lives in
// initialize/schedule_worker.go and is the 16-jobs domain's wiring, not this
// package's), the CLI option parsing (--days=N) with the 90-day default when
// omitted, and the exit-code mapping (a non-nil Prune error → non-zero exit).
package cjhistoryprune

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// RetainDaysDefault is the --days fallback when the command's option is omitted
// (v11 CjHistoryPrune's option default '90').
const RetainDaysDefault = 90

// RetainDaysMin is the inclusive lower bound for an explicit --days. v11
// validates 1-3650: there is no "0 = skip" contract for this command, so 0 and
// negatives are errors.
const RetainDaysMin = 1

// RetainDaysMax is the inclusive upper bound for an explicit --days, mirroring
// v11 CjHistoryPrune's 1-3650 validation.
const RetainDaysMax = 3650

// ErrInvalidDays is returned when --days is outside [1, 3650] (zero, negative,
// or over-large). The command layer maps a non-nil error to a non-zero exit
// code, so an out-of-range --days is a visible failure rather than a silent
// no-op or a destructive full-table sweep.
var ErrInvalidDays = errors.New("cj-history-prune: invalid days")

// errMissingDependency marks a mis-wired Pruner (nil db): it fails closed
// instead of panicking.
var errMissingDependency = errors.New("cj-history-prune: missing dependency")

// Result summarizes one prune pass: the number of cj_history rows physically
// removed.
type Result struct {
	Deleted int64
}

// Pruner is the cj:history-prune command body (v11 CjHistoryPrune::execute):
// it physically deletes cj_history rows whose created_at is older than the
// retain window (now - days*86400s), keeping the most recent `days` days.
type Pruner struct {
	db  *gorm.DB
	now func() time.Time // wall clock driving the cutoff (tests override)
}

// NewPruner returns a Pruner backed by db. now defaults to time.Now (server
// local, matching v11's naive date literal); tests may override the unexported
// field.
func NewPruner(db *gorm.DB) *Pruner {
	return &Pruner{db: db, now: time.Now}
}

// Prune deletes cj_history rows older than `days` days (by created_at).
//
//   - days < RetainDaysMin or days > RetainDaysMax: return ErrInvalidDays (the
//     command layer maps it to exit code 1). This includes days == 0, which
//     v11 rejects for this command (no "0 = skip" contract).
//   - nil db: return errMissingDependency (fail-closed, never a panic or a
//     silent success).
//   - otherwise: DELETE ... WHERE created_at < now - days*86400s, strictly
//     less-than, so rows exactly at the cutoff and inside the window survive.
//
// The caller resolves the effective days from RetainDaysDefault when the --days
// option is omitted; this method only validates and executes.
func (p *Pruner) Prune(ctx context.Context, days int) (Result, error) {
	if days < RetainDaysMin || days > RetainDaysMax {
		return Result{}, ErrInvalidDays
	}
	if p.db == nil {
		return Result{}, errMissingDependency
	}

	threshold := p.now().Add(-time.Duration(days) * 86400 * time.Second)
	res := p.db.WithContext(ctx).
		Where("created_at < ?", threshold).
		Delete(&cjHistoryRow{})
	if res.Error != nil {
		return Result{}, res.Error
	}
	return Result{Deleted: res.RowsAffected}, nil
}

// cjHistoryRow is the GORM row shape for cj_history, matching the v11
// migration (20260910000012_create_collect_tables.php:83): md5 char(32) primary
// key, created_at datetime nullable. It is unexported: the table is written by
// the D10 collect slice (cjstore) and cleaned only by this Pruner. There is
// deliberately no soft-delete field — cj_history has no recycled_at, and the
// prune is a hard DELETE.
type cjHistoryRow struct {
	Md5       string    `gorm:"column:md5;type:char(32);primaryKey"`
	CreatedAt time.Time `gorm:"column:created_at;type:datetime"`
}

// TableName pins the model to v11's cj_history table name.
func (cjHistoryRow) TableName() string { return "cj_history" }
