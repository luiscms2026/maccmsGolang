package extsync

import (
	"context"
	"strings"
)

// Runner is the federation sync runner (v11 ExternalSyncRunner). It snapshots
// each enabled provider, ensures a federation sync job exists, executes the
// due jobs, and reports a {total, success, msg} summary. It is wired with a
// Registry (enabled providers), a Repository (persistence) and the configured
// ext_sync_interval (from config ai_search.ext_sync_interval); the interval is
// clamped to MinIntervalSec (300) inside RunDueJobs, mirroring v11.
type Runner struct {
	registry        Registry
	repo            Repository
	extSyncInterval int
}

// New returns a Runner. extSyncInterval is the configured ai_search.
// ext_sync_interval in seconds; any value below MinIntervalSec is treated as
// MinIntervalSec by RunDueJobs.
func New(registry Registry, repo Repository, extSyncInterval int) *Runner {
	return &Runner{registry: registry, repo: repo, extSyncInterval: extSyncInterval}
}

// RunDueJobs runs one federation sync pass. It first snapshots every enabled
// provider and upserts its sync job, then executes each due federation job.
// providerCode, when non-empty, restricts the due jobs to that code (v11
// getDueSyncJobs filter). It returns the {total, success, msg} summary; a
// non-nil error reports a repository plumbing failure that aborted the pass.
// Per-job failures — occupied code, disabled provider, fetch error — are
// recorded as failure logs with retry+1 and do not interrupt the remaining
// jobs.
func (r *Runner) RunDueJobs(ctx context.Context, providerCode string) (Result, error) {
	providers := r.registry.Enabled()
	interval := maxInt(MinIntervalSec, r.extSyncInterval)

	taken := make(map[string]bool, len(providers))
	for code, p := range providers {
		owned, err := r.repo.SaveProviderSnapshot(ctx, code, p.Label(), true, r.registry.SnapshotConf(code))
		if err != nil {
			return Result{}, err
		}
		if !owned {
			// The code is taken by an 8E resource station: do not create a job
			// or write items under it (issue #409).
			taken[code] = true
			continue
		}
		if err := r.repo.UpsertSyncJob(ctx, code, interval); err != nil {
			return Result{}, err
		}
	}

	jobs, err := r.repo.GetDueSyncJobs(ctx, providerCode)
	if err != nil {
		return Result{}, err
	}
	if len(jobs) == 0 {
		return Result{Msg: "no due jobs"}, nil
	}

	res := Result{Msg: "ok"}
	for _, job := range jobs {
		res.Total++
		code := strings.ToLower(job.ProviderCode)
		every := job.IntervalSec
		retry := job.Retry

		if taken[code] {
			if err := r.repo.AddSyncLog(ctx, job.ID, code, false, "provider code in use", 0, 0); err != nil {
				return Result{}, err
			}
			if err := r.repo.UpdateJobSchedule(ctx, job.ID, every, retry+1); err != nil {
				return Result{}, err
			}
			continue
		}

		provider, enabled := providers[code]
		if !enabled {
			if err := r.repo.AddSyncLog(ctx, job.ID, code, false, "provider not enabled", 0, 0); err != nil {
				return Result{}, err
			}
			if err := r.repo.UpdateJobSchedule(ctx, job.ID, every, retry+1); err != nil {
				return Result{}, err
			}
			continue
		}

		rows, err := provider.FetchRecent(ctx, FetchOptions{Limit: RecentFetchLimit})
		if err != nil {
			if err := r.repo.AddSyncLog(ctx, job.ID, code, false, err.Error(), 0, 0); err != nil {
				return Result{}, err
			}
			if err := r.repo.UpdateJobSchedule(ctx, job.ID, every, retry+1); err != nil {
				return Result{}, err
			}
			continue
		}
		saved, err := r.repo.SaveItems(ctx, code, rows)
		if err != nil {
			return Result{}, err
		}
		if err := r.repo.AddSyncLog(ctx, job.ID, code, true, "sync ok", len(rows), saved); err != nil {
			return Result{}, err
		}
		if err := r.repo.UpdateJobSchedule(ctx, job.ID, every, 0); err != nil {
			return Result{}, err
		}
		res.Success++
	}
	return res, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
