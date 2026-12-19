// Package vodpublishdue implements the D02 「定时发布」 command `vod:publish-due`
// (v11 app/common/command/VodPublishDue.php → VodPublishService::publishDue,
// app/common/service/VodPublishService.php): scan the `vod` rows whose
// review/publish state is 定时(4) or 草稿(3) and whose published_at has elapsed,
// then flip each of them to 已审(1) via a conditional update so every row is
// published exactly once even under concurrent instances.
//
// The package is the real command body, self-contained behind three injected
// dependencies:
//
//   - Store — the due-scan and the conditional publish (a GORM adapter plugs
//     the real `vod` table, reusing service/vod/entity.Vod);
//   - Lock — the cross-instance mutual exclusion (a Valkey SET NX PX adapter
//     plugs v11's `lock:vod:publish-due`);
//   - DomainInvalidator — the post-commit vod-domain cache bump (v11
//     CacheKey::bumpDomain('vod'); the 05 ssr integrator wires
//     pagewire.ContentVersion.Bump).
//
// fail-closed contract: an invalid --limit, a missing dependency (store / lock /
// invalidator), a failed lock acquisition/release, a failed conditional update
// or a failed cache bump all return an error — the command never reports
// success unless every due row actually transitioned and the cache version
// actually advanced. A lock already held by another instance is the one normal
// "did no work" case and returns (0, nil) (v11 直接返回 0，不做任何处理). The
// schedule registration (schedule.DefaultRegistry's `vod_publish_due` entry and
// the initialize.scheduleCommandRunner dispatch case) is the integrator's
// serial wiring and is deliberately not touched here.
package vodpublishdue

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// vod review/publish states (mirror service/vod/publish.Status; the `vod.status`
// column is a plain int in service/vod/entity.Vod).
const (
	statusApproved  = 1 // 已审
	statusDraft     = 3 // 草稿
	statusScheduled = 4 // 定时
)

// limit bounds (v11 VodPublishDue::configure / VodPublishDueAction).
const (
	MinLimit     = 1
	MaxLimit     = 500
	DefaultLimit = 200
)

// ErrInvalidLimit reports a --limit outside [1,500] (v11 command exit code 1).
var ErrInvalidLimit = errors.New("vod-publish-due: --limit must be an integer between 1 and 500")

// missing-dependency sentinel errors (fail-closed: a misconfigured Service never
// silently reports success).
var (
	errStoreNotConfigured       = errors.New("vod-publish-due: store not configured")
	errLockNotConfigured        = errors.New("vod-publish-due: lock not configured")
	errInvalidatorNotConfigured = errors.New("vod-publish-due: domain invalidator not configured")
)

// Service is the vod:publish-due command body. It orchestrates the due-scan
// over the Store, the Lock and the DomainInvalidator without touching storage
// directly.
type Service struct {
	store      Store
	lock       Lock
	invalidate DomainInvalidator
	now        func() time.Time
}

// New builds a Service on the given store, lock and invalidator. A nil store,
// lock or invalidator fails the corresponding call (a misconfigured Service
// never silently reports success). now defaults to time.Now; tests in this
// package may override it.
func New(store Store, lock Lock, invalidate DomainInvalidator) *Service {
	return &Service{
		store:      store,
		lock:       lock,
		invalidate: invalidate,
		now:        time.Now,
	}
}

// PublishDue runs one due-scan (v11 VodPublishService::publishDue). It returns
// the number of vod rows actually published. Errors are fail-closed: an invalid
// limit, a missing dependency, a failed lock acquisition/release, a failed
// conditional update or a failed cache bump all surface an error. A lock
// already held by another instance returns (0, nil) — the one normal no-work
// outcome (v11 直接返回 0).
func (s *Service) PublishDue(ctx context.Context, limit int) (int, error) {
	if limit < MinLimit || limit > MaxLimit {
		return 0, ErrInvalidLimit
	}
	if s.store == nil {
		return 0, errStoreNotConfigured
	}
	if s.lock == nil {
		return 0, errLockNotConfigured
	}

	acquired, err := s.lock.Acquire(ctx)
	if err != nil {
		return 0, fmt.Errorf("vod-publish-due: acquire lock: %w", err)
	}
	if !acquired {
		return 0, nil
	}

	count, workErr := s.publishDueLocked(ctx, limit)
	if relErr := s.lock.Release(ctx); relErr != nil && workErr == nil {
		workErr = fmt.Errorf("vod-publish-due: release lock: %w", relErr)
	}
	if workErr != nil {
		return 0, workErr
	}
	return count, nil
}

// publishDueLocked runs the due-scan while holding the lock (v11
// VodPublishService::publishDueLocked). The `now` snapshot is taken once and
// used for both the due query and the per-row conditional updates, so the scan
// is deterministic and a row that becomes due mid-scan is simply left for the
// next pass (never double-published).
func (s *Service) publishDueLocked(ctx context.Context, limit int) (int, error) {
	now := s.now()
	ids, err := s.store.DueIDs(ctx, now, limit)
	if err != nil {
		return 0, err
	}

	count := 0
	for _, id := range ids {
		ok, err := s.store.PublishDueRow(ctx, id, now)
		if err != nil {
			return count, err
		}
		if ok {
			count++
		}
	}

	if count > 0 {
		if s.invalidate == nil {
			return count, errInvalidatorNotConfigured
		}
		if err := s.invalidate.Bump(ctx); err != nil {
			return count, fmt.Errorf("vod-publish-due: bump vod domain: %w", err)
		}
	}
	return count, nil
}

// Run is the command entry (v11 VodPublishDue::execute): it runs PublishDue and
// renders the v11 command output line ("已上架 N 条"). Any PublishDue error is
// returned verbatim so the schedule worker records a visible failure, never a
// silent success.
func (s *Service) Run(ctx context.Context, limit int) (string, error) {
	count, err := s.PublishDue(ctx, limit)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("已上架 %d 条", count), nil
}
