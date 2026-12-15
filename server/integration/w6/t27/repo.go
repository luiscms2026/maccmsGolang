// Package t27 is the D10 integration slice that wires the read-only collect-run
// progress service (service/collect/progress) to a real SQL persistence adapter
// over the `collect_run` table and verifies the two invariants the slice owns
// end to end (v11 CollectRunService::completePage / markFailed /
// recordTransientError / setTotalPages / isCancelled):
//
//  1. breakpoint re-delivery (断点重投): `current_page` is the last fully
//     processed page and CompletePage advances it with one atomic conditional
//     UPDATE guarded by `status = running AND current_page = page-1`, so a
//     replayed or out-of-order page (think-queue at-least-once delivery) never
//     double-counts and a page arriving after `done` never rewinds the run;
//  2. terminal-state protection (终态保护): MarkFailed and
//     RecordTransientError carry the `status = running` guard, so a late
//     failure callback never rewinds a done/failed/cancelled run.
//
// The package owns only the persistence wiring (the GORM adapter) and the
// integration tests. No business rule is re-modeled here: the
// progress.Service decides nothing and only delegates to progress.Repository;
// the adapter below is the deferred "GORM 适配器" from the slice's own
// contract notes, implemented as single UPDATEs with the documented WHERE
// guards and RowsAffected inspection — never as read-then-write. It speaks the
// real `collect_run` column shapes, so the same SQL is portable to MySQL via
// GORM's dialect.
package t27

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
	"gorm.io/gorm"
)

// gormRepo adapts the `collect_run` table to progress.Repository. It is the
// persistence half of the wiring; the logic half is the unmodified
// progress.Service. Each mutation is one atomic conditional UPDATE whose
// RowsAffected decides the applied flag, matching v11's affected-row
// semantics.
type gormRepo struct{ db *gorm.DB }

// NewRepo returns a progress.Repository backed by db. It must be pointed at a
// database carrying the collect_run table (see the test fixture for the column
// shapes).
func NewRepo(db *gorm.DB) progress.Repository { return &gormRepo{db: db} }

// compile-time contract check: the adapter satisfies the read-only module's
// persistence boundary.
var _ progress.Repository = (*gormRepo)(nil)

// CompletePage implements progress.Repository.CompletePage as the v11
// completePage() atomic conditional UPDATE:
//
//	UPDATE collect_run
//	   SET current_page  = page,
//	       success_count = success_count + (inserted+updated),
//	       skipped_count = skipped_count + skipped,
//	       failed_count  = failed_count  + failed,
//	       status        = CASE WHEN total_pages > 0 AND total_pages <= page
//	                             THEN done ELSE running END,
//	       updated_at    = now
//	 WHERE id = runID AND status = running AND current_page = page-1
//
// applied is true only when RowsAffected > 0. The returned status is the
// post-update status read back with one extra SELECT (mirroring v11's metric
// SELECT) so this package never duplicates the CASE condition; on a no-match it
// returns the current status, or Queued when the run does not exist.
func (r *gormRepo) CompletePage(ctx context.Context, runID int64, page, inserted, updated, skipped, failed int) (bool, progress.Status, error) {
	res := r.db.WithContext(ctx).Table("collect_run").
		Where("id = ? AND status = ? AND current_page = ?", runID, progress.Running, page-1).
		Updates(map[string]interface{}{
			"current_page":  page,
			"success_count": gorm.Expr("success_count + ?", inserted+updated),
			"skipped_count": gorm.Expr("skipped_count + ?", skipped),
			"failed_count":  gorm.Expr("failed_count + ?", failed),
			"status":        gorm.Expr("CASE WHEN total_pages > 0 AND total_pages <= ? THEN ? ELSE ? END", page, progress.Done, progress.Running),
			"updated_at":    time.Now(),
		})
	if res.Error != nil {
		return false, 0, res.Error
	}
	if res.RowsAffected == 0 {
		st, err := r.Status(ctx, runID)
		if errors.Is(err, progress.ErrNotFound) {
			return false, 0, nil
		}
		if err != nil {
			return false, 0, err
		}
		return false, st, nil
	}
	st, err := r.Status(ctx, runID)
	if err != nil {
		return true, 0, err
	}
	return true, st, nil
}

// MarkFailed implements progress.Repository.MarkFailed as the guarded
// running→failed transition:
//
//	UPDATE collect_run SET status = failed, last_error = ?, updated_at = now
//	 WHERE id = runID AND status = running
//
// A late failure callback for an already-terminal run yields applied=false and
// leaves the row untouched.
func (r *gormRepo) MarkFailed(ctx context.Context, runID int64, message string) (bool, error) {
	res := r.db.WithContext(ctx).Table("collect_run").
		Where("id = ? AND status = ?", runID, progress.Running).
		Updates(map[string]interface{}{
			"status":     progress.Failed,
			"last_error": message,
			"updated_at": time.Now(),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// RecordTransientError implements progress.Repository.RecordTransientError:
// write last_error without touching status, guarded by status=running (v11
// recordTransientError). The retryable network error is recorded but the run
// stays running for re-delivery of the same page.
func (r *gormRepo) RecordTransientError(ctx context.Context, runID int64, message string) (bool, error) {
	res := r.db.WithContext(ctx).Table("collect_run").
		Where("id = ? AND status = ?", runID, progress.Running).
		Updates(map[string]interface{}{
			"last_error": message,
			"updated_at": time.Now(),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// SetTotalPages implements progress.Repository.SetTotalPages as the v11
// unconditional update by id (no status guard).
func (r *gormRepo) SetTotalPages(ctx context.Context, runID int64, totalPages int) error {
	res := r.db.WithContext(ctx).Table("collect_run").
		Where("id = ?", runID).
		Updates(map[string]interface{}{
			"total_pages": totalPages,
			"updated_at":  time.Now(),
		})
	return res.Error
}

// Status implements progress.Repository.Status, mapping GORM's not-found
// result to progress.ErrNotFound (v11 isCancelled null status → false).
func (r *gormRepo) Status(ctx context.Context, runID int64) (progress.Status, error) {
	var row struct{ Status int8 }
	err := r.db.WithContext(ctx).Table("collect_run").
		Select("status").Where("id = ?", runID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, progress.ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return progress.Status(row.Status), nil
}
