package suggestion

import (
	"context"
	"errors"
	"time"
)

// Config is the resolved `ai_content` config scope read by the service
// (v11 ConfigService::get('ai_content')). The fields are the three entries the
// suggestion lifecycle consults.
type Config struct {
	// Enabled is ai_content.enabled. When false, Enqueue refuses to register
	// anything (ai_content_disabled) — fail-closed.
	Enabled bool
	// BatchSize is ai_content.batch_size (default 20): the max rids per Enqueue.
	BatchSize int
	// RevokeWindowMinutes is ai_content.revoke_window_minutes (default 60): the
	// accepted→reverted window measured from processed_at.
	RevokeWindowMinutes int
}

// ConfigProvider returns the resolved `ai_content` config, read fresh per call
// (the window is read at revoke time, not accept time). A nil provider yields a
// fail-closed default: Enabled=false, BatchSize=20, RevokeWindowMinutes=60.
type ConfigProvider func() Config

// SubmitResult is the outcome of queueing one AI generation job
// (v11 AiJobService::enqueue).
type SubmitResult struct {
	TaskID        int64
	PromptVersion string
	Model         string
}

// JobSubmitter queues one AI generation job for (mid, rid, type) and returns
// the ai_task id (plus the prompt version / model recorded on the suggestion
// row). A non-nil error aborts the whole Enqueue batch — most importantly
// ErrDailyQuotaExceeded (ai_daily_quota_exceeded, v11 取舍 2: 任一上限触发即停).
type JobSubmitter interface {
	Submit(ctx context.Context, mid, rid int64, typ string) (SubmitResult, error)
}

// Invalidator is the post-commit side-effect sink for invalidateAfterApply
// (v11: Meili syncOne + PageCacheInvalidator::invalidateContent). It is invoked
// outside the transaction, once per accepted/revoked (mid, rid); best-effort,
// must not fail the request. It is never called for reject.
type Invalidator interface {
	Invalidate(ctx context.Context, mid, rid int64)
}

// Service implements the D14 AI-suggestion lifecycle slice.
type Service struct {
	repo        Repository
	config      ConfigProvider
	submit      JobSubmitter
	invalidator Invalidator
	now         func() time.Time
}

// New returns a Service backed by repo. A nil config disables enqueue
// (fail-closed) with the 20/60 defaults; a nil submitter still returns
// sequential synthetic task ids (no real queue is wired, so the enqueue
// registration path remains exercisable); a nil invalidator is a no-op.
// Production wires the resolved ai_content config, the real AiJobService-backed
// submitter and the Meili/cache invalidator.
func New(repo Repository, config ConfigProvider, submit JobSubmitter, invalidator Invalidator) *Service {
	if config == nil {
		config = func() Config {
			return Config{Enabled: false, BatchSize: 20, RevokeWindowMinutes: 60}
		}
	}
	if submit == nil {
		submit = &noopSubmitter{}
	}
	if invalidator == nil {
		invalidator = noopInvalidator{}
	}
	return &Service{
		repo:        repo,
		config:      config,
		submit:      submit,
		invalidator: invalidator,
		now:         func() time.Time { return time.Now().UTC() },
	}
}

// Enqueue implements POST /admin/ai/suggestions (v11 enqueue(), :185): validate
// mid/type/config/batch size, then register one pending ai_suggestion row per
// unique rid, skipping rids that already have a pending row (application-layer
// de-duplication — ai_suggestion has no unique index) or whose content is gone.
// A submitter error (ai_daily_quota_exceeded) aborts the whole batch. Enqueue
// only registers rows and queues the AI job; it never touches the content table
// (v11 取舍 1).
func (s *Service) Enqueue(ctx context.Context, mid int64, typ string, rids []int64) (EnqueueResult, error) {
	if !IsKnownMid(mid) || !IsKnownType(typ) {
		return EnqueueResult{}, ErrValidation
	}
	cfg := s.config()
	if !cfg.Enabled {
		return EnqueueResult{}, ErrContentDisabled
	}
	if len(rids) < 1 || len(rids) > cfg.BatchSize {
		return EnqueueResult{}, ErrValidation
	}

	var out EnqueueResult
	for _, rid := range dedupeIDs(rids) {
		existing, err := s.repo.FindPending(ctx, mid, rid, typ)
		if err != nil {
			return EnqueueResult{}, err
		}
		if existing != nil {
			out.Skipped = append(out.Skipped, SkipItem{RID: rid, Reason: ReasonPendingExists})
			continue
		}

		original, ok, err := s.repo.ContentValue(ctx, mid, rid, typ)
		if err != nil {
			return EnqueueResult{}, err
		}
		if !ok {
			out.Skipped = append(out.Skipped, SkipItem{RID: rid, Reason: ReasonContentNotFound})
			continue
		}

		sub, err := s.submit.Submit(ctx, mid, rid, typ)
		if err != nil {
			return EnqueueResult{}, err
		}

		now := s.now().Format(DateTimeLayout)
		row, err := s.repo.InsertPending(ctx, PendingInput{
			Mid:           mid,
			RID:           rid,
			Type:          typ,
			AITaskID:      sub.TaskID,
			PromptVersion: sub.PromptVersion,
			Model:         sub.Model,
			OriginalValue: original,
			CreatedAt:     now,
			UpdatedAt:     now,
		})
		if err != nil {
			return EnqueueResult{}, err
		}
		out.Enqueued = append(out.Enqueued, row.ID)
	}
	return out, nil
}

// List implements GET /admin/ai/suggestions (v11 list()): filter, paginate
// (updated_at DESC, id DESC) and format each row with its confirm_token. A
// nil/empty status defaults to "pending"; "all" disables the filter; an unknown
// label matches nothing (v11 STATUS_BY_LABEL[...] ?? -1).
func (s *Service) List(ctx context.Context, q Query) (Page, error) {
	lq := ListQuery{Mid: q.Mid, RID: q.RID, Type: q.Type, Page: q.Page, PerPage: q.PerPage}
	label := q.Status
	if label == "" {
		label = "pending"
	}
	if label != "all" {
		st, ok := parseStatusLabel(label)
		if !ok {
			return Page{Items: []Suggestion{}, Total: 0}, nil
		}
		lq.Status = &st
	}

	page, err := s.repo.List(ctx, lq)
	if err != nil {
		return Page{}, err
	}
	for i := range page.Items {
		page.Items[i] = *s.formatRow(&page.Items[i])
	}
	return page, nil
}

// Accept implements POST /admin/ai/suggestions/{id}/accept (v11 accept(), :512):
// lock the row FOR UPDATE, require pending + ready (suggested_value backfilled,
// no generation_error) + content still present, write the (truncated) suggested
// value into the content column/tag, conditionally flip pending→accepted, and —
// after commit — fire invalidateAfterApply. A non-pending row is
// ai_suggestion_not_pending, a not-ready one ai_suggestion_not_ready, a missing
// content row not_found.
func (s *Service) Accept(ctx context.Context, id int64, adminID *int64) (*Suggestion, error) {
	var mid, rid int64
	err := s.repo.Transact(ctx, func(tx Tx) error {
		row, err := tx.LockRow(id)
		if err != nil {
			return err
		}
		mid, rid = row.Mid, row.RID
		return s.acceptLocked(ctx, tx, row, adminID)
	})
	if err != nil {
		return nil, err
	}

	row, err := s.repo.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	s.invalidator.Invalidate(ctx, mid, rid)
	return s.formatRow(row), nil
}

// Reject implements POST /admin/ai/suggestions/{id}/reject (v11 reject()): lock
// the row, require pending, conditionally flip pending→rejected. The content
// table is untouched and no invalidation fires.
func (s *Service) Reject(ctx context.Context, id int64, adminID *int64) (*Suggestion, error) {
	err := s.repo.Transact(ctx, func(tx Tx) error {
		row, err := tx.LockRow(id)
		if err != nil {
			return err
		}
		if row.Status != StatusPending {
			return ErrNotPending
		}
		now := s.now().Format(DateTimeLayout)
		matched, err := tx.UpdateStatus(id, StatusPending, StatusUpdate{To: StatusRejected, By: adminID, At: now})
		if err != nil {
			return err
		}
		if !matched {
			return ErrNotPending
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	row, err := s.repo.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	return s.formatRow(row), nil
}

// Revoke implements POST /admin/ai/suggestions/{id}/revoke (v11 revoke(), :580):
// lock the row, require accepted, enforce the revoke window (processed_at +
// revoke_window_minutes, default 60) and the store's value-still-unchanged
// comparison (Tx.ValueMatches), write the original value back, conditionally
// flip accepted→reverted, and fire invalidateAfterApply after commit. Expired →
// ai_suggestion_revoke_window_closed (422); a changed current value →
// ai_suggestion_value_stale (409); a non-accepted row →
// ai_suggestion_not_accepted.
func (s *Service) Revoke(ctx context.Context, id int64, adminID *int64) (*Suggestion, error) {
	var mid, rid int64
	err := s.repo.Transact(ctx, func(tx Tx) error {
		row, err := tx.LockRow(id)
		if err != nil {
			return err
		}
		mid, rid = row.Mid, row.RID
		if row.Status != StatusAccepted {
			return ErrNotAccepted
		}

		if s.revokeWindowClosed(row.ProcessedAt, s.config().RevokeWindowMinutes) {
			return ErrRevokeWindowClosed
		}

		_, ok, err := tx.ContentValue(mid, rid, row.Type)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		suggested := ""
		if row.SuggestedValue != nil {
			suggested = *row.SuggestedValue
		}
		// The store owns the "value still unchanged" comparison (Tx.ValueMatches)
		// because it knows how accept persisted the value: for a tag it resolves
		// the suggested names against the tag table using the database's own
		// collation (so the accept-side trim/whitespace-collapse/truncation and
		// collation de-duplication are not mistaken for a manual edit, and an
		// untouched >255-rune summary / >100-rune tag stays revocable); content
		// columns compare byte-wise after trim, which still catches any real
		// edit including a case-only change.
		match, err := tx.ValueMatches(mid, rid, row.Type, suggested)
		if err != nil {
			return err
		}
		if !match {
			return ErrValueStale
		}

		if err := tx.WriteValue(mid, rid, row.Type, row.OriginalValue); err != nil {
			return err
		}
		now := s.now().Format(DateTimeLayout)
		matched, err := tx.UpdateStatus(id, StatusAccepted, StatusUpdate{To: StatusReverted, By: adminID, At: now})
		if err != nil {
			return err
		}
		if !matched {
			return ErrNotAccepted
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	row, err := s.repo.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	s.invalidator.Invalidate(ctx, mid, rid)
	return s.formatRow(row), nil
}

// BatchAccept implements POST /admin/ai/suggestions/batch-accept (v11
// batchAccept(), :641): require expected_count == len(items) and unique ids,
// lock every row, verify each confirm_token against the row's current
// sha256 id|status|original_value|suggested_value — any mismatch rejects the
// whole batch untouched (409 ai_suggestion_batch_confirm_stale) — then accept
// rows one by one, landing per-row failures (e.g. not_ready) in failed without
// aborting the rest. Invalidator fires only for the accepted (mid, rid) pairs.
func (s *Service) BatchAccept(ctx context.Context, items []BatchItem, expectedCount int, adminID *int64) (BatchResult, error) {
	if expectedCount != len(items) || len(items) == 0 {
		return BatchResult{}, ErrValidation
	}
	seen := make(map[int64]struct{}, len(items))
	for _, it := range items {
		if _, dup := seen[it.ID]; dup {
			return BatchResult{}, ErrValidation
		}
		seen[it.ID] = struct{}{}
	}

	locked := make(map[int64]*Suggestion, len(items))
	var accepted []int64
	var failed []FailedItem

	err := s.repo.Transact(ctx, func(tx Tx) error {
		// Reset per attempt: the repository may re-run this callback when a
		// transaction rolls back with a retryable deadlock (MySQL 1213 /
		// SQLSTATE 40001). A rolled-back attempt's writes are gone, so any
		// locked rows / accepted / failed accumulated there must not leak into
		// — or duplicate — the committed attempt's results (v11 batchAccept
		// keeps $accepted/$failed local to the Db::transaction closure).
		locked = make(map[int64]*Suggestion, len(items))
		accepted = nil
		failed = nil

		for _, it := range items {
			row, err := tx.LockRow(it.ID)
			if err != nil {
				return err
			}
			if !confirmTokenEqual(ConfirmToken(*row), it.ConfirmToken) {
				return ErrBatchConfirmStale
			}
			locked[it.ID] = row
		}

		for _, it := range items {
			row := locked[it.ID]
			if err := s.acceptLocked(ctx, tx, row, adminID); err != nil {
				// Only business rejections (e.g. not_ready) are isolated into
				// failed; an unexpected persistence error must abort and roll
				// back the whole transaction rather than commit a partial batch.
				var appErr *Error
				if !errors.As(err, &appErr) {
					return err
				}
				failed = append(failed, FailedItem{ID: it.ID, Error: appErr.Code})
				continue
			}
			accepted = append(accepted, it.ID)
		}
		return nil
	})
	if err != nil {
		return BatchResult{}, err
	}

	for _, id := range accepted {
		if r := locked[id]; r != nil {
			s.invalidator.Invalidate(ctx, r.Mid, r.RID)
		}
	}
	return BatchResult{Accepted: accepted, Failed: failed}, nil
}

// acceptLocked is the shared accept body used by Accept (after LockRow) and
// BatchAccept (after LockRow + token verification). It requires the caller to
// already hold the row lock and runs the content write + conditional status
// transition on the given Tx.
func (s *Service) acceptLocked(ctx context.Context, tx Tx, row *Suggestion, adminID *int64) error {
	if row.Status != StatusPending {
		return ErrNotPending
	}
	if row.SuggestedValue == nil || row.GenerationError != nil {
		return ErrNotReady
	}

	_, ok, err := tx.ContentValue(row.Mid, row.RID, row.Type)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}

	if err := tx.WriteValue(row.Mid, row.RID, row.Type, adoptValue(row.Type, *row.SuggestedValue)); err != nil {
		return err
	}

	now := s.now().Format(DateTimeLayout)
	matched, err := tx.UpdateStatus(row.ID, StatusPending, StatusUpdate{To: StatusAccepted, By: adminID, At: now})
	if err != nil {
		return err
	}
	if !matched {
		return ErrNotPending
	}
	return nil
}

// revokeWindowClosed reports whether the revoke window has elapsed for a row
// accepted at processedAt. A nil / unparsable processed_at is treated as closed
// (v11 `$processedAt === false → window closed`), and windowMinutes <= 0 closes
// the window immediately (v11 min=1 in config, but 0 is closed by construction).
func (s *Service) revokeWindowClosed(processedAt *string, windowMinutes int) bool {
	if processedAt == nil {
		return true
	}
	t, err := time.Parse(DateTimeLayout, *processedAt)
	if err != nil {
		return true
	}
	if windowMinutes <= 0 {
		return true
	}
	return s.now().Sub(t) > time.Duration(windowMinutes)*time.Minute
}

// ConfirmToken exposes the confirmToken operation on the service facade
// (docs/reference/domains/14-ai.md F: SuggestionService.ConfirmToken). The
// context parameter is accepted for interface consistency; the computation is a
// pure hash of the row's current state.
func (s *Service) ConfirmToken(ctx context.Context, row Suggestion) string {
	return ConfirmToken(row)
}

// formatRow stamps the confirm_token onto a row and returns it. The raw store
// rows leave ConfirmToken empty; the service computes it from the row's current
// state (v11 formatRow → confirmToken).
func (s *Service) formatRow(row *Suggestion) *Suggestion {
	out := *row
	out.ConfirmToken = ConfirmToken(*row)
	return &out
}

// noopSubmitter never queues: every Submit returns a deterministic task id, so
// enqueue can still exercise row registration when no real queue is wired.
type noopSubmitter struct{ next int64 }

func (n *noopSubmitter) Submit(_ context.Context, _, _ int64, _ string) (SubmitResult, error) {
	n.next++
	return SubmitResult{TaskID: n.next, PromptVersion: "", Model: ""}, nil
}

// noopInvalidator drops every invalidation (nil-invalidator fallback).
type noopInvalidator struct{}

func (noopInvalidator) Invalidate(context.Context, int64, int64) {}
