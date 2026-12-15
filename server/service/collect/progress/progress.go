// Package progress implements the D10 collect-run progress slice: the
// `collect_run` breakpoint (`current_page`) tracking, the at-least-once
// re-delivery guard, and the terminal-state protection (a run that reached
// done/failed/cancelled is never reverted by a late or replayed callback).
// Semantics mirror v11 CollectRunService::completePage / markFailed /
// recordTransientError / setTotalPages / isCancelled
// (app/common/service/collect/CollectRunService.php).
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface so a later GORM adapter can plug the
// `collect_run` table without editing this package; tests run against a
// synthetic in-memory repository. No database, network or real content is
// touched.
//
// The single most important correctness property lives inside the Repository:
// CompletePage / MarkFailed / RecordTransientError must be implemented as one
// atomic conditional UPDATE guarded by `status = running` (and, for
// CompletePage, additionally `current_page = page-1`). That guard is what makes
// the think-queue at-least-once re-delivery and out-of-order completion safe: a
// replayed page never double-counts, and a late failure/completion callback
// never rewinds a terminal state. The service layer only delegates and
// interprets the affected-row count; it never reads-then-writes.
//
// Out of scope here and left to the integrator: run lifecycle (start/cancel/
// resume with the collect-parent row lock, the param-signature dedupe and the
// collect_run_already_active / collect_run_not_cancellable /
// collect_run_not_resumable error codes), the FetchJob/IngestJob dispatch, the
// MetricsService counters (METRIC_COLLECT_RUN_SUCCESS / _FAILURE fire only when
// the update actually reached done / failed — the caller may use the returned
// status of CompletePage and the applied flag of MarkFailed for that), and
// CredentialMask masking of last_error (the adapter must mask the message
// before calling MarkFailed / RecordTransientError).
package progress

import (
	"context"
	"errors"
	"time"
)

// Status is the collect_run.status state (v11 CollectRunService STATUS_*:
// 0=queued 1=running 2=done 3=failed 4=cancelled). It is a tinyint, not a DB
// enum, matching the rest of the schema.
type Status int8

// The five collect_run.status states.
const (
	// Queued (0) is the transient state before start flips it to running.
	Queued Status = 0
	// Running (1) is the only active state; progress callbacks only apply here.
	Running Status = 1
	// Done (2) is the successful terminal state.
	Done Status = 2
	// Failed (3) is the failure terminal state (recoverable via explicit resume).
	Failed Status = 3
	// Cancelled (4) is the user-cancelled terminal state.
	Cancelled Status = 4
)

// Valid reports whether the status is one of the five defined states.
func (s Status) Valid() bool { return s >= Queued && s <= Cancelled }

// Terminal reports whether the status is a terminal state that a progress
// callback must never rewind (done/failed/cancelled).
func (s Status) Terminal() bool {
	return s == Done || s == Failed || s == Cancelled
}

// String returns the v11 machine name for the status (used in error/log output
// and in the run detail DTO).
func (s Status) String() string {
	switch s {
	case Queued:
		return "queued"
	case Running:
		return "running"
	case Done:
		return "done"
	case Failed:
		return "failed"
	case Cancelled:
		return "cancelled"
	default:
		return "unknown"
	}
}

// Run is the minimal view of a collect_run row this slice needs, mirroring
// database/migrations/20260914000002_create_collect_run_table.php. The `param`
// JSON snapshot is set by the lifecycle slice (start) and is deliberately not
// modelled here.
type Run struct {
	ID           int64     // collect_run.id (bigint)
	CollectID    int64     // collect_run.collect_id -> collect.id
	Status       Status    // collect_run.status
	CurrentPage  int       // collect_run.current_page: last fully-processed page
	TotalPages   int       // collect_run.total_pages: 0 = unknown yet
	SuccessCount int       // collect_run.success_count
	SkippedCount int       // collect_run.skipped_count
	FailedCount  int       // collect_run.failed_count
	LastError    string    // collect_run.last_error
	CreatedAt    time.Time // collect_run.created_at
	UpdatedAt    time.Time // collect_run.updated_at
}

// ErrNotFound is returned by Repository.Status (and mapped to false by
// Service.IsCancelled) when no collect_run row matches the id. The other
// methods express "no match" through their applied=false return value rather
// than this error, mirroring v11's affected-row semantics.
var ErrNotFound = errors.New("collect: progress: run not found")

// Repository is the persistence boundary for collect_run progress. The
// integrator implements it against the `collect_run` table; tests use an
// in-memory implementation. The atomic conditional-update semantics below are
// the contract — a real adapter must implement them as single UPDATEs with the
// stated WHERE guards (and inspect RowsAffected), never as read-then-write.
type Repository interface {
	// CompletePage performs the v11 completePage() atomic conditional UPDATE:
	//
	//	UPDATE collect_run
	//	   SET current_page  = page,
	//	       success_count = success_count + (inserted+updated),
	//	       skipped_count = skipped_count + skipped,
	//	       failed_count  = failed_count  + failed,
	//	       status        = CASE WHEN total_pages > 0 AND total_pages <= page
	//	                             THEN done ELSE running END
	//	 WHERE id = runID AND status = running AND current_page = page-1
	//
	// It returns applied=true only when a row matched (this page really was the
	// next page to process and the run was still running), plus the post-update
	// status. A replayed page (current_page already advanced past page-1) and a
	// page arriving after the run reached a terminal state both yield
	// applied=false and must not touch the row.
	CompletePage(ctx context.Context, runID int64, page, inserted, updated, skipped, failed int) (applied bool, status Status, err error)

	// MarkFailed performs the guarded running→failed transition:
	//
	//	UPDATE collect_run SET status = failed, last_error = ? WHERE id = runID AND status = running
	//
	// It returns applied=false when the run is missing or already terminal, so a
	// late failure callback for an already done/cancelled/failed run never
	// rewinds it.
	MarkFailed(ctx context.Context, runID int64, message string) (applied bool, err error)

	// RecordTransientError writes last_error without touching status, guarded by
	// status=running (v11 recordTransientError): the retryable network error is
	// recorded but the run stays running for FetchJob::release() to re-deliver
	// the same page. Returns applied=false when missing or not running.
	RecordTransientError(ctx context.Context, runID int64, message string) (applied bool, err error)

	// SetTotalPages sets total_pages by id, unconditionally (v11 setTotalPages).
	SetTotalPages(ctx context.Context, runID int64, totalPages int) error

	// Status returns the run's current status, or ErrNotFound when no row
	// matches the id.
	Status(ctx context.Context, runID int64) (Status, error)
}

// Service implements the D10 collect-run progress slice.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service { return &Service{repo: repo} }

// CompletePage records that `page` was fully ingested (its insert/update/skip/
// fail counts are settled). It returns applied=true only when this call
// actually advanced the breakpoint — i.e. the run was still running and
// `page` was exactly `current_page+1`. The caller (IngestJob) uses the applied
// flag to decide whether to dispatch the next-page FetchJob; a false return
// means the page was already counted (replay) or the run is no longer running,
// and no further page should be dispatched for this run.
//
// current_page semantics: it is the last fully-processed page; the next page to
// fetch is current_page+1 (v11「断点续采」).
func (s *Service) CompletePage(ctx context.Context, runID int64, page, inserted, updated, skipped, failed int) (bool, error) {
	applied, _, err := s.repo.CompletePage(ctx, runID, page, inserted, updated, skipped, failed)
	return applied, err
}

// MarkFailed transitions a running run to failed with the given (already
// masked) last_error. It returns applied=true only when the run was running;
// a false return means the run was missing or already terminal, and the
// terminal state was left untouched (v11「终态保护」— a late failure callback
// never rewinds done/cancelled/failed back to failed).
func (s *Service) MarkFailed(ctx context.Context, runID int64, message string) (bool, error) {
	return s.repo.MarkFailed(ctx, runID, message)
}

// RecordTransientError records a retryable error's message in last_error while
// keeping the run running (v11「可重试网络错误只记 last_error 不改状态」). It
// returns applied=true only when the run was running; a false return means the
// run was missing or already terminal.
func (s *Service) RecordTransientError(ctx context.Context, runID int64, message string) (bool, error) {
	return s.repo.RecordTransientError(ctx, runID, message)
}

// SetTotalPages records the total page count learned from the source's first
// page response. It has no status guard (it applies to a run in any state by
// id), matching v11 setTotalPages.
func (s *Service) SetTotalPages(ctx context.Context, runID int64, totalPages int) error {
	return s.repo.SetTotalPages(ctx, runID, totalPages)
}

// IsCancelled reports whether the run is in the cancelled terminal state. A
// missing run reports false (v11 isCancelled: null status → false).
func (s *Service) IsCancelled(ctx context.Context, runID int64) (bool, error) {
	st, err := s.repo.Status(ctx, runID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return st == Cancelled, nil
}
