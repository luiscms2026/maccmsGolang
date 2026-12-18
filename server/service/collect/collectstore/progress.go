package collectstore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
)

// CompletePage implements progress.Repository as the v11 atomic conditional
// UPDATE:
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
// It is a single UPDATE with the stated WHERE guards (never read-then-write), so
// a replayed page (current_page already advanced) and a page arriving after a
// terminal state both match zero rows and never double-count or rewind. applied
// is true only when a row matched; the returned status is the post-update status
// on success, the row's current status on a non-matching-but-existing row, and
// 0 on a missing run.
func (s *Store) CompletePage(ctx context.Context, runID int64, page, inserted, updated, skipped, failed int) (bool, progress.Status, error) {
	res := s.db.WithContext(ctx).Exec(
		`UPDATE collect_run SET
			current_page = ?,
			success_count = success_count + ?,
			skipped_count = skipped_count + ?,
			failed_count = failed_count + ?,
			status = CASE WHEN total_pages > 0 AND total_pages <= ? THEN ? ELSE ? END,
			updated_at = ?
		 WHERE id = ? AND status = ? AND current_page = ?`,
		page, inserted+updated, skipped, failed,
		page, int8(progress.Done), int8(progress.Running), s.now(),
		runID, int8(progress.Running), page-1,
	)
	if res.Error != nil {
		return false, 0, res.Error
	}
	if res.RowsAffected == 1 {
		st, err := s.runStatus(ctx, runID)
		return true, st, err
	}
	st, err := s.runStatus(ctx, runID)
	if errors.Is(err, progress.ErrNotFound) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	return false, st, nil
}

// MarkFailed implements progress.Repository: the guarded running→failed
// transition (single UPDATE WHERE status=running). A late failure callback for
// an already-terminal or missing run matches zero rows and never rewinds it.
func (s *Store) MarkFailed(ctx context.Context, runID int64, message string) (bool, error) {
	res := s.db.WithContext(ctx).Exec(
		`UPDATE collect_run SET status = ?, last_error = ?, updated_at = ? WHERE id = ? AND status = ?`,
		int8(progress.Failed), message, s.now(), runID, int8(progress.Running),
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// RecordTransientError implements progress.Repository: writes last_error
// without touching status, guarded by status=running (retryable network errors
// keep the run running for re-delivery).
func (s *Store) RecordTransientError(ctx context.Context, runID int64, message string) (bool, error) {
	res := s.db.WithContext(ctx).Exec(
		`UPDATE collect_run SET last_error = ?, updated_at = ? WHERE id = ? AND status = ?`,
		message, s.now(), runID, int8(progress.Running),
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// SetTotalPages implements progress.Repository: sets total_pages by id,
// unconditionally (v11 setTotalPages). A missing run is a no-op, not an error.
func (s *Store) SetTotalPages(ctx context.Context, runID int64, totalPages int) error {
	return s.db.WithContext(ctx).Exec(
		`UPDATE collect_run SET total_pages = ?, updated_at = ? WHERE id = ?`,
		totalPages, s.now(), runID,
	).Error
}

// Status implements progress.Repository: returns the run's current status, or
// progress.ErrNotFound when no row matches the id.
func (s *Store) Status(ctx context.Context, runID int64) (progress.Status, error) {
	return s.runStatus(ctx, runID)
}

// runStatus reads the collect_run.status for runID, returning
// progress.ErrNotFound when the row is absent.
func (s *Store) runStatus(ctx context.Context, runID int64) (progress.Status, error) {
	var st int8
	err := s.db.WithContext(ctx).
		Raw("SELECT status FROM collect_run WHERE id = ?", runID).
		Row().
		Scan(&st)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, progress.ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return progress.Status(st), nil
}
