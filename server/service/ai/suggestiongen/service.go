// Package suggestiongen implements the D14 AI-suggestion batch-generation and
// regeneration slice (v11 AiSuggestionService::generate() and regenerate(),
// issue #739): the two endpoints that were left out of the `suggestion`
// package's lifecycle slice.
//
// It deliberately reuses the sibling `suggestion` package instead of
// re-implementing its rules:
//
//   - Generate reuses suggestion.Service.Enqueue (and, through it, the
//     suggestion.Repository persistence boundary) to register pending rows and
//     queue AI jobs. Generate only adds the "pick content automatically" step
//     and the multi-type orchestration; every per-type enqueue rule (dedup,
//     content snapshot, batch limit, ai_daily_quota_exceeded abort) is the
//     suggestion package's own.
//   - Regenerate reuses the suggestion model/status/error types and the
//     suggestion.JobSubmitter contract to queue the replacement task; the
//     persistence operations it needs that do not exist in suggestion
//     (find-raw, conditional rebind clearing the three result columns) live on
//     this package's own Store.
//
// The slice is pure logic plus a Store persistence boundary; MemoryStore backs
// tests. No MySQL/Valkey/network/model call is touched here, and no HTTP route,
// permission registration or migration is mounted by this package (that is the
// integrator's serial wiring, out of scope for this slice).
package suggestiongen

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestion"
)

// DefaultTypes is the v11 V10_ANNOTATION_TYPES: the three types one v10
// annotation pass produces. When Generate is called with a nil types slice it
// falls back to these (a non-nil empty slice stays empty, mirroring PHP
// `$types ??= V10_ANNOTATION_TYPES`).
var DefaultTypes = []string{suggestion.TypeTag, suggestion.TypeSummary, suggestion.TypeTypeID}

// ErrNotFailed mirrors ai_suggestion_not_failed (422): Regenerate hit a pending
// row whose generation has not failed (generation_error is null), or the
// conditional rebind lost a concurrent race (row no longer pending / old
// ai_task_id no longer matches). It lives here because the suggestion package
// does not model the regenerate failure state.
var ErrNotFailed = &suggestion.Error{Code: "ai_suggestion_not_failed"}

// Enqueuer is the batch-enqueue dependency Generate delegates to. The concrete
// implementation is *suggestion.Service (see the compile-time assertion below),
// so Generate inherits Enqueue's de-duplication, content snapshot, batch-size
// guard and its "any upper limit aborts the whole batch" semantics unchanged.
type Enqueuer interface {
	Enqueue(ctx context.Context, mid int64, typ string, rids []int64) (suggestion.EnqueueResult, error)
}

// _ proves *suggestion.Service satisfies Enqueuer, so Generate can reuse the
// existing Enqueue verbatim without a shim.
var _ Enqueuer = (*suggestion.Service)(nil)

// GenerateResult is the outcome of Generate (v11 generate() return shape): the
// created (or, in v11, reused failed-row) suggestion ids merged across types,
// plus per-type skipped items.
type GenerateResult struct {
	Enqueued []int64
	Skipped  []GenerateSkipItem
}

// GenerateSkipItem records one rid Generate did not register, with its type and
// v11 reason (skipped items carry the type because Generate runs several types).
type GenerateSkipItem struct {
	RID    int64
	Type   string
	Reason string
}

// RebindInput is the replacement-task data written onto a failed pending row by
// Regenerate (v11 rebindFailedRow). Only the three result columns are cleared —
// suggested_value, generation_error and confidence — while original_value (the
// snapshot the row already holds) is preserved: the row is reused, not rebuilt.
type RebindInput struct {
	AITaskID      int64
	PromptVersion string
	Model         string
	UpdatedAt     string
}

// Service implements the D14 suggestion batch-generation/regeneration slice.
type Service struct {
	enqueue Enqueuer
	store   Store
	config  suggestion.ConfigProvider
	submit  suggestion.JobSubmitter
	now     func() time.Time
}

// New returns a Service. config and submit are guarded exactly like the
// suggestion package (nil config → disabled fail-closed with the 20/60 defaults;
// nil submitter → sequential synthetic task ids so the rebind path stays
// exercisable). enqueue must be non-nil for Generate (there is no sensible
// fail-closed substitute: a silent no-op enqueuer would mask dropped work).
func New(enqueue Enqueuer, store Store, config suggestion.ConfigProvider, submit suggestion.JobSubmitter) *Service {
	if config == nil {
		config = func() suggestion.Config {
			return suggestion.Config{Enabled: false, BatchSize: 20, RevokeWindowMinutes: 60}
		}
	}
	if submit == nil {
		submit = &noopSubmitter{}
	}
	return &Service{
		enqueue: enqueue,
		store:   store,
		config:  config,
		submit:  submit,
		now:     func() time.Time { return time.Now().UTC() },
	}
}

// Generate implements POST /admin/ai/suggestions/generate (v11 generate(),
// :276): validate mid/types/config/batch size, then for each unique type either
// auto-pick up to batch_size content rids (v11 pickPending, id DESC) or use the
// caller-supplied rids, and enqueue them through the reused suggestion.Service.
// Results are merged across types; a non-nil enqueue error (most importantly
// ai_daily_quota_exceeded, 429) aborts the remaining types — "any upper limit
// triggered stops the batch" — while the already-enqueued rows stay persisted
// (v11 取舍 2 / 429 中断剩余项).
func (s *Service) Generate(ctx context.Context, mid int64, rids []int64, types []string) (GenerateResult, error) {
	if !suggestion.IsKnownMid(mid) {
		return GenerateResult{}, suggestion.ErrValidation
	}
	if types == nil {
		types = DefaultTypes
	}
	for _, typ := range types {
		if !suggestion.IsKnownType(typ) {
			return GenerateResult{}, suggestion.ErrValidation
		}
	}

	cfg := s.config()
	if !cfg.Enabled {
		return GenerateResult{}, suggestion.ErrContentDisabled
	}
	if rids != nil && (len(rids) < 1 || len(rids) > cfg.BatchSize) {
		return GenerateResult{}, suggestion.ErrValidation
	}

	var out GenerateResult
	for _, typ := range dedupeStrings(types) {
		picked := rids
		if picked == nil {
			var err error
			picked, err = s.store.PickContent(ctx, mid, typ, cfg.BatchSize)
			if err != nil {
				return GenerateResult{}, err
			}
		}
		if len(picked) == 0 {
			continue
		}

		res, err := s.enqueue.Enqueue(ctx, mid, typ, picked)
		if err != nil {
			return GenerateResult{}, err
		}
		out.Enqueued = append(out.Enqueued, res.Enqueued...)
		for _, it := range res.Skipped {
			out.Skipped = append(out.Skipped, GenerateSkipItem{RID: it.RID, Type: typ, Reason: it.Reason})
		}
	}
	return out, nil
}

// Regenerate implements POST /admin/ai/suggestions/{id}/regenerate (v11
// regenerate(), :326): only a generation-failed pending row may be re-run. It
// reuses the original row — a conditional update (status=pending AND
// ai_task_id=<old>) swaps in the new ai_task_id / prompt_version / model and
// clears the three result columns (suggested_value, generation_error,
// confidence); original_value is preserved. A missing row is 404 not_found, a
// non-pending row 422 ai_suggestion_not_pending, a pending row whose generation
// has not failed 422 ai_suggestion_not_failed, and a lost concurrent rebind is
// also ai_suggestion_not_failed (the conditional update matched 0 rows). The
// new task is queued via the injected JobSubmitter, which may surface
// ai_daily_quota_exceeded (429).
func (s *Service) Regenerate(ctx context.Context, id int64) (*suggestion.Suggestion, error) {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, suggestion.ErrNotFound
	}
	if row.Status != suggestion.StatusPending {
		return nil, suggestion.ErrNotPending
	}
	if row.GenerationError == nil {
		return nil, ErrNotFailed
	}
	if !s.config().Enabled {
		return nil, suggestion.ErrContentDisabled
	}

	sub, err := s.submit.Submit(ctx, row.Mid, row.RID, row.Type)
	if err != nil {
		return nil, err
	}
	if err := s.store.RebindFailed(ctx, id, row.AITaskID, RebindInput{
		AITaskID:      sub.TaskID,
		PromptVersion: sub.PromptVersion,
		Model:         sub.Model,
		UpdatedAt:     s.now().Format(suggestion.DateTimeLayout),
	}); err != nil {
		return nil, err
	}

	out, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, suggestion.ErrNotFound
	}
	out.ConfirmToken = suggestion.ConfirmToken(*out)
	return out, nil
}

// noopSubmitter never queues: every Submit returns a deterministic task id, so
// Regenerate can still exercise the rebind path when no real queue is wired.
type noopSubmitter struct{ next int64 }

func (n *noopSubmitter) Submit(_ context.Context, _, _ int64, _ string) (suggestion.SubmitResult, error) {
	n.next++
	return suggestion.SubmitResult{TaskID: n.next, PromptVersion: "", Model: ""}, nil
}

// dedupeStrings returns the unique strings in first-occurrence order, mirroring
// v11 array_values(array_unique($types)).
func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
