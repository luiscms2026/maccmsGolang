package suggestiongen

import (
	"context"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestion"
)

var t0 = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

// clock is an injectable fixed clock for deterministic timestamp tests.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func enabledCfg() suggestion.Config {
	return suggestion.Config{Enabled: true, BatchSize: 20, RevokeWindowMinutes: 60}
}

func disabledCfg() suggestion.Config {
	return suggestion.Config{Enabled: false, BatchSize: 20, RevokeWindowMinutes: 60}
}

// newSvc builds a service with a fixed clock and the given collaborators.
func newSvc(enqueuer Enqueuer, store Store, cfg suggestion.Config, submit suggestion.JobSubmitter, clk *clock) *Service {
	svc := New(enqueuer, store, func() suggestion.Config { return cfg }, submit)
	svc.now = clk.now
	return svc
}

// fakeSubmitter returns sequential task ids with a fixed prompt_version/model,
// or a fixed error.
type fakeSubmitter struct {
	next int64
	err  error
}

func (f *fakeSubmitter) Submit(_ context.Context, _, _ int64, _ string) (suggestion.SubmitResult, error) {
	if f.err != nil {
		return suggestion.SubmitResult{}, f.err
	}
	f.next++
	return suggestion.SubmitResult{TaskID: f.next, PromptVersion: "v2", Model: "fake-model"}, nil
}

// enqueueCall records one Enqueue invocation.
type enqueueCall struct {
	mid  int64
	typ  string
	rids []int64
}

// enqueueResp is one scripted Enqueue response, consumed in call order.
type enqueueResp struct {
	res suggestion.EnqueueResult
	err error
}

// fakeEnqueuer records calls and returns scripted responses in order; when the
// script is exhausted it returns an empty success.
type fakeEnqueuer struct {
	calls []enqueueCall
	resps []enqueueResp
}

func (f *fakeEnqueuer) Enqueue(_ context.Context, mid int64, typ string, rids []int64) (suggestion.EnqueueResult, error) {
	f.calls = append(f.calls, enqueueCall{mid: mid, typ: typ, rids: append([]int64(nil), rids...)})
	if len(f.resps) > 0 {
		r := f.resps[0]
		f.resps = f.resps[1:]
		return r.res, r.err
	}
	return suggestion.EnqueueResult{}, nil
}

func strPtr(s string) *string   { return &s }
func f64Ptr(f float64) *float64 { return &f }
func i64Ptr(i int64) *int64     { return &i }

// seedFailed seeds a failed pending summary suggestion (mid=1, rid=7, old task
// id 41) and returns its id.
func seedFailed(store *MemoryStore) int64 {
	genErr := "upstream timeout"
	return store.SeedSuggestion(suggestion.Suggestion{
		Mid:             1,
		RID:             7,
		Type:            suggestion.TypeSummary,
		Status:          suggestion.StatusPending,
		AITaskID:        41,
		PromptVersion:   "v1",
		Model:           "old-model",
		OriginalValue:   "原始简介",
		SuggestedValue:  strPtr("半成品"),
		GenerationError: &genErr,
		Confidence:      f64Ptr(0.9),
	})
}

func TestGenerateValidation(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	ctx := context.Background()

	// unknown mid
	if _, err := newSvc(&fakeEnqueuer{}, store, enabledCfg(), nil, clk).Generate(ctx, 99, nil, nil); suggestion.Code(err) != "validation_failed" {
		t.Fatalf("unknown mid err = %v, want validation_failed", err)
	}
	// unknown type
	if _, err := newSvc(&fakeEnqueuer{}, store, enabledCfg(), nil, clk).Generate(ctx, 1, nil, []string{"bogus"}); suggestion.Code(err) != "validation_failed" {
		t.Fatalf("unknown type err = %v, want validation_failed", err)
	}
	// disabled config
	if _, err := newSvc(&fakeEnqueuer{}, store, disabledCfg(), nil, clk).Generate(ctx, 1, nil, nil); suggestion.Code(err) != "ai_content_disabled" {
		t.Fatalf("disabled err = %v, want ai_content_disabled", err)
	}
	// explicit rids over batch size
	small := newSvc(&fakeEnqueuer{}, store, suggestion.Config{Enabled: true, BatchSize: 2, RevokeWindowMinutes: 60}, nil, clk)
	if _, err := small.Generate(ctx, 1, []int64{1, 2, 3}, nil); suggestion.Code(err) != "validation_failed" {
		t.Fatalf("over batch err = %v, want validation_failed", err)
	}
	// explicit empty rids
	if _, err := small.Generate(ctx, 1, []int64{}, nil); suggestion.Code(err) != "validation_failed" {
		t.Fatalf("empty rids err = %v, want validation_failed", err)
	}
}

func TestGenerateAutoPickDefaultsTypes(t *testing.T) {
	store := NewMemoryStore()
	// pickable content, out of order; 4 is not pickable.
	store.SeedContent(1, 3, true)
	store.SeedContent(1, 1, true)
	store.SeedContent(1, 2, true)
	store.SeedContent(1, 4, false)

	enq := &fakeEnqueuer{}
	svc := newSvc(enq, store, enabledCfg(), nil, &clock{t: t0})

	res, err := svc.Generate(context.Background(), 1, nil, nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Enqueued) != 0 || len(res.Skipped) != 0 {
		t.Fatalf("result = enqueued %v skipped %v, want empty (fake enqueuer)", res.Enqueued, res.Skipped)
	}

	wantTypes := []string{suggestion.TypeTag, suggestion.TypeSummary, suggestion.TypeTypeID}
	if len(enq.calls) != len(wantTypes) {
		t.Fatalf("calls = %d, want %d (%v)", len(enq.calls), len(wantTypes), wantTypes)
	}
	for i, c := range enq.calls {
		if c.mid != 1 || c.typ != wantTypes[i] {
			t.Fatalf("call[%d] = mid %d typ %s, want mid 1 typ %s", i, c.mid, c.typ, wantTypes[i])
		}
		if len(c.rids) != 3 || c.rids[0] != 3 || c.rids[1] != 2 || c.rids[2] != 1 {
			t.Fatalf("call[%d] rids = %v, want [3 2 1] (id DESC, pickable only)", i, c.rids)
		}
	}
}

func TestGenerateExplicitRidsReuseSuggestionEnqueue(t *testing.T) {
	// The real reuse: wire *suggestion.Service (backed by suggestion.MemoryStore
	// as the Repository) as the Enqueuer and drive Generate with explicit rids.
	repo := suggestion.NewMemoryStore()
	repo.SeedContent(1, 7, map[string]string{"tag": "科幻", "blurb": "简介7", "type_id": "3"})
	repo.SeedContent(1, 8, map[string]string{"tag": "动作", "blurb": "简介8", "type_id": "4"})

	enqueuer := suggestion.New(repo, func() suggestion.Config { return enabledCfg() }, &fakeSubmitter{}, nil)
	svc := newSvc(enqueuer, NewMemoryStore(), enabledCfg(), nil, &clock{t: t0})

	res, err := svc.Generate(context.Background(), 1, []int64{7, 8}, nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// 3 default types × 2 rids = 6 pending rows.
	if len(res.Enqueued) != 6 {
		t.Fatalf("enqueued = %v (len %d), want 6", res.Enqueued, len(res.Enqueued))
	}

	mid1 := int64(1)
	pending := suggestion.StatusPending
	page, err := repo.List(context.Background(), suggestion.ListQuery{Mid: &mid1, Status: &pending, PerPage: 100})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 6 {
		t.Fatalf("repo total = %d, want 6 pending rows", page.Total)
	}
	// Each row is pending with a real task id assigned by the enqueuer's submitter.
	for _, item := range page.Items {
		if item.Status != suggestion.StatusPending || item.AITaskID == 0 || item.OriginalValue == "" {
			t.Fatalf("pending row malformed: %+v", item)
		}
	}
}

func TestGenerateStopsOnQuotaAcrossTypes(t *testing.T) {
	store := NewMemoryStore()
	store.SeedContent(1, 5, true)

	enq := &fakeEnqueuer{resps: []enqueueResp{
		{res: suggestion.EnqueueResult{Enqueued: []int64{10}}}, // tag succeeds
		{err: suggestion.ErrDailyQuotaExceeded},                // summary aborts
	}}
	svc := newSvc(enq, store, enabledCfg(), nil, &clock{t: t0})

	_, err := svc.Generate(context.Background(), 1, nil, nil)
	if suggestion.Code(err) != "ai_daily_quota_exceeded" {
		t.Fatalf("err = %v, want ai_daily_quota_exceeded", err)
	}
	// tag enqueued, then summary hit the limit → type_id never reached.
	if len(enq.calls) != 2 {
		t.Fatalf("calls = %d, want 2 (stop after summary quota)", len(enq.calls))
	}
	if enq.calls[0].typ != suggestion.TypeTag || enq.calls[1].typ != suggestion.TypeSummary {
		t.Fatalf("call types = %s,%s, want tag,summary", enq.calls[0].typ, enq.calls[1].typ)
	}
}

func TestGenerateEmptyAndDedupedTypes(t *testing.T) {
	store := NewMemoryStore()
	store.SeedContent(1, 5, true)

	// explicit empty types (non-nil) → no enqueue, empty result (v11 `??=` only
	// defaults a null, not an empty array).
	enq := &fakeEnqueuer{}
	if _, err := newSvc(enq, store, enabledCfg(), nil, &clock{t: t0}).Generate(context.Background(), 1, nil, []string{}); err != nil {
		t.Fatalf("empty types err = %v, want nil", err)
	}
	if len(enq.calls) != 0 {
		t.Fatalf("empty types calls = %d, want 0", len(enq.calls))
	}

	// duplicate types collapse to one enqueue call.
	enq2 := &fakeEnqueuer{}
	if _, err := newSvc(enq2, store, enabledCfg(), nil, &clock{t: t0}).Generate(context.Background(), 1, []int64{5}, []string{suggestion.TypeTag, suggestion.TypeTag}); err != nil {
		t.Fatalf("dup types err = %v", err)
	}
	if len(enq2.calls) != 1 || enq2.calls[0].typ != suggestion.TypeTag {
		t.Fatalf("dup types calls = %+v, want one tag call", enq2.calls)
	}
}

func TestPickContentDescExcludesSuggestedAndLimit(t *testing.T) {
	store := NewMemoryStore()
	store.SeedContent(1, 1, true)
	store.SeedContent(1, 2, true)
	store.SeedContent(1, 3, true)
	store.SeedContent(1, 4, false) // not pickable
	store.SeedContent(2, 9, true)  // other mid

	// rid 2 already has a suggestion of any status → excluded.
	store.SeedSuggestion(suggestion.Suggestion{Mid: 1, RID: 2, Type: suggestion.TypeSummary, Status: suggestion.StatusRejected})

	ctx := context.Background()
	rids, err := store.PickContent(ctx, 1, suggestion.TypeSummary, 10)
	if err != nil {
		t.Fatalf("PickContent: %v", err)
	}
	if len(rids) != 2 || rids[0] != 3 || rids[1] != 1 {
		t.Fatalf("rids = %v, want [3 1] (desc, exclude suggested 2, non-pickable 4, other mid 9)", rids)
	}

	limited, err := store.PickContent(ctx, 1, suggestion.TypeSummary, 1)
	if err != nil || len(limited) != 1 || limited[0] != 3 {
		t.Fatalf("limited = %v err %v, want [3]", limited, err)
	}

	empty, err := store.PickContent(ctx, 1, suggestion.TypeSummary, 0)
	if err != nil || len(empty) != 0 {
		t.Fatalf("limit 0 = %v err %v, want empty", empty, err)
	}
}

func TestRegenerateRebindsFailedRow(t *testing.T) {
	store := NewMemoryStore()
	sid := seedFailed(store)

	svc := newSvc(&fakeEnqueuer{}, store, enabledCfg(), &fakeSubmitter{}, &clock{t: t0})
	row, err := svc.Regenerate(context.Background(), sid)
	if err != nil {
		t.Fatalf("Regenerate: %v", err)
	}

	if row.AITaskID != 1 {
		t.Fatalf("AITaskID = %d, want 1 (new fakeSubmitter task)", row.AITaskID)
	}
	if row.PromptVersion != "v2" || row.Model != "fake-model" {
		t.Fatalf("prompt/model = %s/%s, want v2/fake-model", row.PromptVersion, row.Model)
	}
	// three result columns cleared.
	if row.SuggestedValue != nil || row.GenerationError != nil || row.Confidence != nil {
		t.Fatalf("result columns not cleared: suggested=%v err=%v confidence=%v", row.SuggestedValue, row.GenerationError, row.Confidence)
	}
	// original row reused: original_value preserved, status still pending.
	if row.OriginalValue != "原始简介" || row.Status != suggestion.StatusPending {
		t.Fatalf("row = original %q status %v, want preserved pending", row.OriginalValue, row.Status)
	}
	if row.UpdatedAt == "" || row.ConfirmToken == "" {
		t.Fatalf("row missing updated_at/confirm_token: %+v", row)
	}
	if row.ConfirmToken != suggestion.ConfirmToken(*row) {
		t.Fatalf("confirm_token mismatch")
	}
}

func TestRegenerateErrors(t *testing.T) {
	ctx := context.Background()
	clk := &clock{t: t0}

	t.Run("not found", func(t *testing.T) {
		store := NewMemoryStore()
		if _, err := newSvc(&fakeEnqueuer{}, store, enabledCfg(), &fakeSubmitter{}, clk).Regenerate(ctx, 999); suggestion.Code(err) != "not_found" {
			t.Fatalf("err = %v, want not_found", err)
		}
	})
	t.Run("not pending", func(t *testing.T) {
		store := NewMemoryStore()
		sid := store.SeedSuggestion(suggestion.Suggestion{Mid: 1, RID: 7, Type: suggestion.TypeSummary, Status: suggestion.StatusAccepted})
		if _, err := newSvc(&fakeEnqueuer{}, store, enabledCfg(), &fakeSubmitter{}, clk).Regenerate(ctx, sid); suggestion.Code(err) != "ai_suggestion_not_pending" {
			t.Fatalf("err = %v, want ai_suggestion_not_pending", err)
		}
	})
	t.Run("pending not failed", func(t *testing.T) {
		store := NewMemoryStore()
		sid := store.SeedSuggestion(suggestion.Suggestion{Mid: 1, RID: 7, Type: suggestion.TypeSummary, Status: suggestion.StatusPending})
		if _, err := newSvc(&fakeEnqueuer{}, store, enabledCfg(), &fakeSubmitter{}, clk).Regenerate(ctx, sid); suggestion.Code(err) != "ai_suggestion_not_failed" {
			t.Fatalf("err = %v, want ai_suggestion_not_failed", err)
		}
	})
	t.Run("disabled config", func(t *testing.T) {
		store := NewMemoryStore()
		sid := seedFailed(store)
		if _, err := newSvc(&fakeEnqueuer{}, store, disabledCfg(), &fakeSubmitter{}, clk).Regenerate(ctx, sid); suggestion.Code(err) != "ai_content_disabled" {
			t.Fatalf("err = %v, want ai_content_disabled", err)
		}
	})
}

func TestRegenerateQuotaLeavesRowUnchanged(t *testing.T) {
	store := NewMemoryStore()
	sid := seedFailed(store)

	svc := newSvc(&fakeEnqueuer{}, store, enabledCfg(), &fakeSubmitter{err: suggestion.ErrDailyQuotaExceeded}, &clock{t: t0})
	if _, err := svc.Regenerate(context.Background(), sid); suggestion.Code(err) != "ai_daily_quota_exceeded" {
		t.Fatalf("err = %v, want ai_daily_quota_exceeded", err)
	}

	snap := store.Snapshot(sid)
	if snap.AITaskID != 41 || snap.GenerationError == nil || snap.SuggestedValue == nil {
		t.Fatalf("row mutated on quota: %+v", snap)
	}
}

func TestRegenerateSecondCallNotFailed(t *testing.T) {
	store := NewMemoryStore()
	sid := seedFailed(store)
	svc := newSvc(&fakeEnqueuer{}, store, enabledCfg(), &fakeSubmitter{}, &clock{t: t0})

	if _, err := svc.Regenerate(context.Background(), sid); err != nil {
		t.Fatalf("first Regenerate: %v", err)
	}
	// The row is no longer failed, so a second regenerate is refused.
	if _, err := svc.Regenerate(context.Background(), sid); suggestion.Code(err) != "ai_suggestion_not_failed" {
		t.Fatalf("second err = %v, want ai_suggestion_not_failed", err)
	}
}

func TestRebindFailedConditional(t *testing.T) {
	store := NewMemoryStore()
	sid := seedFailed(store)
	ctx := context.Background()
	now := t0.Format(suggestion.DateTimeLayout)

	// First rebind with the correct old task id wins.
	if err := store.RebindFailed(ctx, sid, 41, RebindInput{AITaskID: 99, PromptVersion: "v2", Model: "m", UpdatedAt: now}); err != nil {
		t.Fatalf("first rebind: %v", err)
	}
	// A stale concurrent rebind (still keyed on old task id 41) matches 0 rows.
	if err := store.RebindFailed(ctx, sid, 41, RebindInput{AITaskID: 100, UpdatedAt: now}); err != ErrNotFailed {
		t.Fatalf("stale rebind err = %v, want ai_suggestion_not_failed", err)
	}
	// Rebind on a non-pending row is refused too.
	acc := store.SeedSuggestion(suggestion.Suggestion{Mid: 1, RID: 8, Type: suggestion.TypeSummary, Status: suggestion.StatusAccepted, AITaskID: 5})
	if err := store.RebindFailed(ctx, acc, 5, RebindInput{AITaskID: 101, UpdatedAt: now}); err != ErrNotFailed {
		t.Fatalf("non-pending rebind err = %v, want ai_suggestion_not_failed", err)
	}
	// Rebind on a missing row.
	if err := store.RebindFailed(ctx, 999999, 5, RebindInput{AITaskID: 102, UpdatedAt: now}); err != ErrNotFailed {
		t.Fatalf("missing rebind err = %v, want ai_suggestion_not_failed", err)
	}
}
