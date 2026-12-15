package run

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
)

// Service implements the D10 collect-run lifecycle slice (start/cancel/resume/
// resumable). It decides everything the state machine owns; persistence and
// row-locking are delegated to Repository.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service { return &Service{repo: repo} }

// Start starts a collect run (v11 CollectRunService::start). It normalizes and
// validates raw (ErrValidationFailed on a bad ac/h/ids/start_page), stamps the
// trigger, then, inside the parent-row-locked transaction, rejects the start
// with ErrAlreadyActive when an active run of the same collect already carries
// the same paramsSignature (issue #775: same source allows parallel runs, only
// an identical-params duplicate is refused). The created run is returned with
// status=running and current_page=start_page-1.
//
// The v11 FetchJob(run_id, start_page) dispatch that follows the transaction is
// the integrator's queue concern and is not performed here.
func (s *Service) Start(ctx context.Context, collectID int64, raw StartParams, trigger Trigger) (*Run, error) {
	p, err := Normalize(raw)
	if err != nil {
		return nil, err
	}
	p.Trigger = string(trigger)
	sig := ParamsSignature(p)

	run, err := s.repo.TransactStart(ctx, collectID, func(active []ActiveRun) (*Run, error) {
		for _, a := range active {
			if ParamsSignature(a.Param) == sig {
				return nil, ErrAlreadyActive
			}
		}
		return &Run{
			CollectID:   collectID,
			Status:      progress.Running,
			Param:       p,
			CurrentPage: p.StartPage - 1,
		}, nil
	})
	if err != nil {
		return nil, err
	}
	return run, nil
}

// Cancel cancels a collect run (v11 CollectRunService::cancel). Only a
// queued|running run is cancellable; any other (terminal) status — including an
// already-cancelled run — is ErrNotCancellable (collect_run_not_cancellable,
// HTTP 422). A missing run is ErrNotFound.
func (s *Service) Cancel(ctx context.Context, runID int64) (*Run, error) {
	run, err := s.repo.TransactCancel(ctx, runID, func(status progress.Status) (bool, error) {
		if status != progress.Queued && status != progress.Running {
			return false, ErrNotCancellable
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return run, nil
}

// Resume resumes a collect run (v11 CollectRunService::resume). Only a
// failed|cancelled run is resumable; queued/running/done is ErrNotResumable
// (collect_run_not_resumable, HTTP 422). Under the same parent-row lock as
// start, it also rejects the resume with ErrAlreadyActive when another active
// run of the same collect already has the same paramsSignature. On success the
// run is flipped back to running, last_error is cleared, and the next page to
// fetch (current_page+1) is returned alongside the updated run.
func (s *Service) Resume(ctx context.Context, runID int64) (*Run, int, error) {
	run, nextPage, err := s.repo.TransactResume(ctx, runID, func(v ResumeView) (int, error) {
		if v.Status != progress.Failed && v.Status != progress.Cancelled {
			return 0, ErrNotResumable
		}
		sig := ParamsSignature(v.Param)
		for _, a := range v.Active {
			if ParamsSignature(a.Param) == sig {
				return 0, ErrAlreadyActive
			}
		}
		return v.CurrentPage + 1, nil
	})
	if err != nil {
		return nil, 0, err
	}
	return run, nextPage, nil
}

// Resumable returns the resumable runs (v11 CollectRunService::resumable): the
// latest run per collect that is failed|cancelled, newest first, capped at
// ResumableMax.
func (s *Service) Resumable(ctx context.Context) ([]Item, error) {
	return s.repo.Resumable(ctx, ResumableMax)
}
