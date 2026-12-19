package suggestion

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

// clock is an injectable fixed clock for deterministic window tests.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// recordingInvalidator captures every invalidateAfterApply call.
type recordingInvalidator struct {
	mu    sync.Mutex
	calls []invalidateCall
}

type invalidateCall struct{ mid, rid int64 }

func (r *recordingInvalidator) Invalidate(_ context.Context, mid, rid int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, invalidateCall{mid: mid, rid: rid})
}

func (r *recordingInvalidator) Calls() []invalidateCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]invalidateCall, len(r.calls))
	copy(out, r.calls)
	return out
}

// fakeSubmitter returns sequential task ids, or a fixed error.
type fakeSubmitter struct {
	next int64
	err  error
}

func (f *fakeSubmitter) Submit(_ context.Context, _, _ int64, _ string) (SubmitResult, error) {
	if f.err != nil {
		return SubmitResult{}, f.err
	}
	f.next++
	return SubmitResult{TaskID: f.next, PromptVersion: "v1", Model: "fake-model"}, nil
}

func enabledCfg() Config { return Config{Enabled: true, BatchSize: 20, RevokeWindowMinutes: 60} }

// newSvc builds a service with a fixed clock and the given collaborators.
func newSvc(store *MemoryStore, cfg Config, submit JobSubmitter, inval Invalidator, clk *clock) *Service {
	svc := New(store, func() Config { return cfg }, submit, inval)
	svc.now = clk.now
	return svc
}

func strPtr(s string) *string { return &s }
func int64Ptr(i int64) *int64 { return &i }

// seedSummary stages a vod row and a ready pending summary suggestion, returning
// the content rid and the suggestion id. suggested is the (backfilled) AI output.
func seedSummary(t *testing.T, store *MemoryStore, clk *clock, suggested string) (rid, sid int64) {
	t.Helper()
	rid = 7
	store.SeedContent(midVod, rid, map[string]string{"blurb": "原始简介", "name": "旧标题"})
	sid = store.SeedSuggestion(Suggestion{
		Mid:            midVod,
		RID:            rid,
		Type:           TypeSummary,
		Status:         StatusPending,
		OriginalValue:  "原始简介",
		SuggestedValue: &suggested,
	})
	return rid, sid
}

// seedAccepted stages a vod row, accepts a summary suggestion and returns the
// (rid, suggestion id, service, store, clock) so the caller can exercise revoke.
func seedAccepted(t *testing.T) (rid, sid int64, svc *Service, store *MemoryStore, clk *clock) {
	t.Helper()
	store = NewMemoryStore()
	clk = &clock{t: t0}
	svc = newSvc(store, enabledCfg(), &fakeSubmitter{}, &recordingInvalidator{}, clk)
	rid, sid = seedSummary(t, store, clk, "AI 新简介")
	if _, err := svc.Accept(context.Background(), sid, int64Ptr(1)); err != nil {
		t.Fatalf("seed accept: %v", err)
	}
	return rid, sid, svc, store, clk
}

func TestConfirmTokenExact(t *testing.T) {
	cases := []struct {
		name string
		row  Suggestion
		want string
	}{
		{
			name: "pending with value",
			row:  Suggestion{ID: 1, Status: StatusPending, OriginalValue: "old", SuggestedValue: strPtr("new")},
			want: "5c737c0e2d0fdb1efdd5c238067da6855366c463f2fbadb8567e0935680648f8",
		},
		{
			name: "accepted with value",
			row:  Suggestion{ID: 1, Status: StatusAccepted, OriginalValue: "old", SuggestedValue: strPtr("new")},
			want: "b647004e4738483f3075fee994ae5296855d9aa96e19e54ac3b97d073cdfef78",
		},
		{
			name: "null suggested value hashes as empty",
			row:  Suggestion{ID: 1, Status: StatusPending, OriginalValue: "old"},
			want: "04edd71e2a1211d910cdf8d0d1d11bf8bab5b6651637af8247455d2f192133fa",
		},
	}
	for _, c := range cases {
		if got := ConfirmToken(c.row); got != c.want {
			t.Errorf("%s: ConfirmToken = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestConfirmTokenChangesWithState(t *testing.T) {
	base := Suggestion{ID: 1, Status: StatusPending, OriginalValue: "old", SuggestedValue: strPtr("new")}
	tok := ConfirmToken(base)

	if ConfirmToken(base) != tok {
		t.Fatal("ConfirmToken must be deterministic")
	}

	changed := base
	changed.Status = StatusAccepted
	if ConfirmToken(changed) == tok {
		t.Fatal("status change must change the token")
	}

	changed = base
	changed.OriginalValue = "old2"
	if ConfirmToken(changed) == tok {
		t.Fatal("original_value change must change the token")
	}

	changed = base
	changed.SuggestedValue = strPtr("new2")
	if ConfirmToken(changed) == tok {
		t.Fatal("suggested_value change must change the token")
	}

	// a null vs empty suggested value must differ (id|status|orig|"" vs ...|"new")
	nullTok := ConfirmToken(Suggestion{ID: 1, Status: StatusPending, OriginalValue: "old"})
	if nullTok == tok {
		t.Fatal("null vs non-null suggested_value must change the token")
	}
}

func TestEnqueueCreatesPendingAndDedups(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	store.SeedContent(midVod, 7, map[string]string{"blurb": "原始"})
	store.SeedContent(midVod, 8, map[string]string{"blurb": "原始8"})

	res, err := svc.Enqueue(context.Background(), midVod, TypeSummary, []int64{7, 8, 7})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if len(res.Enqueued) != 2 {
		t.Fatalf("enqueued = %v, want 2 (deduped 7)", res.Enqueued)
	}
	if len(res.Skipped) != 0 {
		t.Fatalf("skipped = %v, want none", res.Skipped)
	}

	row := store.Snapshot(res.Enqueued[0])
	if row == nil || row.Status != StatusPending || row.OriginalValue != "原始" || row.AITaskID == 0 {
		t.Fatalf("pending row = %+v, want pending with original_value and task id", row)
	}

	// Re-enqueue the same (mid, rid, type): application-layer de-dup (no UK).
	res2, err := svc.Enqueue(context.Background(), midVod, TypeSummary, []int64{7})
	if err != nil {
		t.Fatalf("second Enqueue: %v", err)
	}
	if len(res2.Enqueued) != 0 || len(res2.Skipped) != 1 {
		t.Fatalf("second enqueue = enqueued %v skipped %v, want skip pending_exists", res2.Enqueued, res2.Skipped)
	}
	if res2.Skipped[0].RID != 7 || res2.Skipped[0].Reason != ReasonPendingExists {
		t.Fatalf("skip = %+v, want rid=7 reason=pending_exists", res2.Skipped[0])
	}
}

func TestEnqueueValidation(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}

	// unknown mid
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)
	if _, err := svc.Enqueue(context.Background(), 99, TypeSummary, []int64{7}); Code(err) != "validation_failed" {
		t.Fatalf("unknown mid err = %v", err)
	}
	// unknown type
	if _, err := svc.Enqueue(context.Background(), midVod, "bogus", []int64{7}); Code(err) != "validation_failed" {
		t.Fatalf("unknown type err = %v", err)
	}
	// empty rids
	if _, err := svc.Enqueue(context.Background(), midVod, TypeSummary, nil); Code(err) != "validation_failed" {
		t.Fatalf("empty rids err = %v", err)
	}
	// disabled config
	disabled := newSvc(store, Config{Enabled: false, BatchSize: 20, RevokeWindowMinutes: 60}, &fakeSubmitter{}, nil, clk)
	if _, err := disabled.Enqueue(context.Background(), midVod, TypeSummary, []int64{7}); Code(err) != "ai_content_disabled" {
		t.Fatalf("disabled err = %v", err)
	}
	// over batch size
	small := newSvc(store, Config{Enabled: true, BatchSize: 2, RevokeWindowMinutes: 60}, &fakeSubmitter{}, nil, clk)
	if _, err := small.Enqueue(context.Background(), midVod, TypeSummary, []int64{1, 2, 3}); Code(err) != "validation_failed" {
		t.Fatalf("over batch err = %v", err)
	}
}

func TestEnqueueSkipsMissingContentAndPropagatesQuota(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	store.SeedContent(midVod, 7, map[string]string{"blurb": "x"})

	res, err := svc.Enqueue(context.Background(), midVod, TypeSummary, []int64{7, 999})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if len(res.Enqueued) != 1 || len(res.Skipped) != 1 {
		t.Fatalf("enqueued %v skipped %v, want 1/1", res.Enqueued, res.Skipped)
	}
	if res.Skipped[0].Reason != ReasonContentNotFound {
		t.Fatalf("skip reason = %s, want content_not_found", res.Skipped[0].Reason)
	}

	// submitter quota error aborts the whole batch (rid 8 has content, no pending row).
	store.SeedContent(midVod, 8, map[string]string{"blurb": "y"})
	quota := newSvc(store, enabledCfg(), &fakeSubmitter{err: ErrDailyQuotaExceeded}, nil, clk)
	if _, err := quota.Enqueue(context.Background(), midVod, TypeSummary, []int64{8}); Code(err) != "ai_daily_quota_exceeded" {
		t.Fatalf("quota err = %v", err)
	}
}

func TestAcceptAppliesSummaryAndTruncates(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	long := strings.Repeat("长", 300)
	rid, sid := seedSummary(t, store, clk, long)

	row, err := svc.Accept(context.Background(), sid, int64Ptr(7))
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if row.Status != StatusAccepted || row.Status.Label() != "accepted" {
		t.Fatalf("status = %v, want accepted", row.Status)
	}
	if row.ProcessedBy == nil || *row.ProcessedBy != 7 {
		t.Fatalf("processed_by = %v, want 7", row.ProcessedBy)
	}
	if row.ProcessedAt == nil || *row.ProcessedAt != t0.Format(DateTimeLayout) {
		t.Fatalf("processed_at = %v, want %s", row.ProcessedAt, t0.Format(DateTimeLayout))
	}

	blurb, ok := store.ContentField(midVod, rid, "blurb")
	if !ok || blurb != strings.Repeat("长", 255) {
		t.Fatalf("blurb length = %d (ok=%v), want 255 runes of 长", len([]rune(blurb)), ok)
	}
	// the stored suggested_value keeps the full text; only the write is truncated.
	snap := store.Snapshot(sid)
	if snap.SuggestedValue == nil || *snap.SuggestedValue != long {
		t.Fatal("suggested_value must keep the full 300-rune text")
	}
}

func TestAcceptNotReadyAndNotPending(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	rid := int64(7)
	store.SeedContent(midVod, rid, map[string]string{"blurb": "原始"})

	// not ready: suggested_value still null.
	sid1 := store.SeedSuggestion(Suggestion{Mid: midVod, RID: rid, Type: TypeSummary, Status: StatusPending, OriginalValue: "原始"})
	if _, err := svc.Accept(context.Background(), sid1, nil); Code(err) != "ai_suggestion_not_ready" {
		t.Fatalf("not-ready err = %v", err)
	}
	// not ready: generation_error present.
	errMsg := "network_error"
	sid2 := store.SeedSuggestion(Suggestion{Mid: midVod, RID: rid, Type: TypeSummary, Status: StatusPending, OriginalValue: "原始", SuggestedValue: strPtr("新"), GenerationError: &errMsg})
	if _, err := svc.Accept(context.Background(), sid2, nil); Code(err) != "ai_suggestion_not_ready" {
		t.Fatalf("generation-error err = %v", err)
	}
	// not pending: already accepted.
	accepted := "新"
	sid3 := store.SeedSuggestion(Suggestion{Mid: midVod, RID: rid, Type: TypeSummary, Status: StatusAccepted, OriginalValue: "原始", SuggestedValue: &accepted})
	if _, err := svc.Accept(context.Background(), sid3, nil); Code(err) != "ai_suggestion_not_pending" {
		t.Fatalf("not-pending err = %v", err)
	}
	// not found.
	if _, err := svc.Accept(context.Background(), 424242, nil); Code(err) != "not_found" {
		t.Fatalf("not-found err = %v", err)
	}
}

func TestAcceptContentMissing(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	suggested := "新"
	sid := store.SeedSuggestion(Suggestion{Mid: midVod, RID: 404, Type: TypeSummary, Status: StatusPending, OriginalValue: "原始", SuggestedValue: &suggested})
	if _, err := svc.Accept(context.Background(), sid, nil); Code(err) != "not_found" {
		t.Fatalf("missing-content err = %v", err)
	}
}

func TestRejectFlipsStatusNoContentChange(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	inval := &recordingInvalidator{}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, inval, clk)

	rid := int64(7)
	store.SeedContent(midVod, rid, map[string]string{"blurb": "原始"})
	suggested := "新"
	sid := store.SeedSuggestion(Suggestion{Mid: midVod, RID: rid, Type: TypeSummary, Status: StatusPending, OriginalValue: "原始", SuggestedValue: &suggested})

	row, err := svc.Reject(context.Background(), sid, int64Ptr(9))
	if err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if row.Status != StatusRejected || row.Status.Label() != "rejected" {
		t.Fatalf("status = %v, want rejected", row.Status)
	}
	if row.ProcessedBy == nil || *row.ProcessedBy != 9 {
		t.Fatalf("processed_by = %v, want 9", row.ProcessedBy)
	}
	if blurb, _ := store.ContentField(midVod, rid, "blurb"); blurb != "原始" {
		t.Fatalf("blurb = %q, want unchanged 原始", blurb)
	}
	if calls := inval.Calls(); len(calls) != 0 {
		t.Fatalf("reject must not invalidate, got %v", calls)
	}
	// reject is terminal: a second reject on the same row is not_pending.
	if _, err := svc.Reject(context.Background(), sid, nil); Code(err) != "ai_suggestion_not_pending" {
		t.Fatalf("second reject err = %v", err)
	}
}

func TestRevokeWithinWindowRestoresOriginal(t *testing.T) {
	rid, sid, svc, store, clk := seedAccepted(t)

	clk.advance(30 * time.Minute) // still inside 60-minute window

	row, err := svc.Revoke(context.Background(), sid, int64Ptr(9))
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if row.Status != StatusReverted || row.Status.Label() != "reverted" {
		t.Fatalf("status = %v, want reverted", row.Status)
	}
	if row.RevertedBy == nil || *row.RevertedBy != 9 {
		t.Fatalf("reverted_by = %v, want 9", row.RevertedBy)
	}
	if blurb, _ := store.ContentField(midVod, rid, "blurb"); blurb != "原始简介" {
		t.Fatalf("blurb = %q, want restored 原始简介", blurb)
	}
}

func TestRevokeWindowClosed(t *testing.T) {
	rid, sid, svc, store, clk := seedAccepted(t)

	clk.advance(61 * time.Minute) // past the 60-minute window

	if _, err := svc.Revoke(context.Background(), sid, nil); Code(err) != "ai_suggestion_revoke_window_closed" {
		t.Fatalf("expired revoke err = %v", err)
	}
	if blurb, _ := store.ContentField(midVod, rid, "blurb"); blurb != "AI 新简介" {
		t.Fatalf("blurb = %q, must stay AI 新简介 after expired revoke", blurb)
	}
	// still closed even later (no automatic extension).
	clk.advance(24 * time.Hour)
	if _, err := svc.Revoke(context.Background(), sid, nil); Code(err) != "ai_suggestion_revoke_window_closed" {
		t.Fatalf("later revoke err = %v", err)
	}
}

func TestRevokeValueStale(t *testing.T) {
	rid, sid, svc, store, _ := seedAccepted(t)

	// Someone edits the content after accept.
	store.SeedContent(midVod, rid, map[string]string{"blurb": "采纳后又被别人改过"})

	if _, err := svc.Revoke(context.Background(), sid, nil); Code(err) != "ai_suggestion_value_stale" {
		t.Fatalf("stale revoke err = %v", err)
	}
	if blurb, _ := store.ContentField(midVod, rid, "blurb"); blurb != "采纳后又被别人改过" {
		t.Fatalf("blurb = %q, must not be rolled back", blurb)
	}
	if snap := store.Snapshot(sid); snap.Status != StatusAccepted {
		t.Fatalf("status = %v, must stay accepted on stale revoke", snap.Status)
	}
}

func TestRevokeNotAccepted(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	rid := int64(7)
	store.SeedContent(midVod, rid, map[string]string{"blurb": "原始"})
	sid := store.SeedSuggestion(Suggestion{Mid: midVod, RID: rid, Type: TypeSummary, Status: StatusPending, OriginalValue: "原始"})

	if _, err := svc.Revoke(context.Background(), sid, nil); Code(err) != "ai_suggestion_not_accepted" {
		t.Fatalf("pending revoke err = %v", err)
	}
}

func TestValuesEqualTrims(t *testing.T) {
	if !valuesEqual("  foo  ", "foo") {
		t.Fatal("trimmed equality must hold")
	}
	if !valuesEqual("", "   ") {
		t.Fatal("empty vs whitespace must be equal after trim")
	}
	if valuesEqual("Foo", "foo") {
		t.Fatal("case difference must be detected (strict ===, not collation)")
	}
	if valuesEqual("a", "b") {
		t.Fatal("different values must not be equal")
	}
}

func TestBatchAcceptWholeBatchRejectOnTokenMismatch(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	_, sidA := seedSummary(t, store, clk, "A的新简介")
	_, sidB := seedSummary(t, store, clk, "B的新简介")

	tokenA := ConfirmToken(*store.Snapshot(sidA))
	tokenB := ConfirmToken(*store.Snapshot(sidB))

	// A is rejected after the caller saw its token, so its token is now stale.
	if _, err := svc.Reject(context.Background(), sidA, nil); err != nil {
		t.Fatalf("reject A: %v", err)
	}

	_, err := svc.BatchAccept(context.Background(), []BatchItem{
		{ID: sidA, ConfirmToken: tokenA},
		{ID: sidB, ConfirmToken: tokenB},
	}, 2, nil)
	if Code(err) != "ai_suggestion_batch_confirm_stale" {
		t.Fatalf("batch err = %v, want batch_confirm_stale", err)
	}

	// Whole batch rejected: B (whose token was valid) is untouched.
	if snap := store.Snapshot(sidB); snap.Status != StatusPending {
		t.Fatalf("B status = %v, must stay pending (whole batch rejected)", snap.Status)
	}
}

func TestBatchAcceptSuccessAndPerItemFailure(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	_, sidA := seedSummary(t, store, clk, "A的新简介")
	_, sidB := seedSummary(t, store, clk, "B的新简介")
	// C is pending but its AI result is not backfilled yet.
	ridC := int64(9)
	store.SeedContent(midVod, ridC, map[string]string{"blurb": "原始C"})
	sidC := store.SeedSuggestion(Suggestion{Mid: midVod, RID: ridC, Type: TypeSummary, Status: StatusPending, OriginalValue: "原始C"})

	tokenA := ConfirmToken(*store.Snapshot(sidA))
	tokenB := ConfirmToken(*store.Snapshot(sidB))
	tokenC := ConfirmToken(*store.Snapshot(sidC))

	res, err := svc.BatchAccept(context.Background(), []BatchItem{
		{ID: sidA, ConfirmToken: tokenA},
		{ID: sidB, ConfirmToken: tokenB},
		{ID: sidC, ConfirmToken: tokenC},
	}, 3, nil)
	if err != nil {
		t.Fatalf("BatchAccept: %v", err)
	}
	if len(res.Accepted) != 2 || res.Accepted[0] != sidA || res.Accepted[1] != sidB {
		t.Fatalf("accepted = %v, want [%d %d]", res.Accepted, sidA, sidB)
	}
	if len(res.Failed) != 1 || res.Failed[0].ID != sidC || res.Failed[0].Error != "ai_suggestion_not_ready" {
		t.Fatalf("failed = %v, want [{sidC ai_suggestion_not_ready}]", res.Failed)
	}
	if snap := store.Snapshot(sidA); snap.Status != StatusAccepted {
		t.Fatalf("A status = %v, want accepted", snap.Status)
	}
	if blurb, _ := store.ContentField(midVod, ridC, "blurb"); blurb != "原始C" {
		t.Fatalf("C blurb = %q, must be untouched", blurb)
	}
}

func TestBatchAcceptValidation(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	_, sid := seedSummary(t, store, clk, "新")
	token := ConfirmToken(*store.Snapshot(sid))

	// empty items
	if _, err := svc.BatchAccept(context.Background(), nil, 0, nil); Code(err) != "validation_failed" {
		t.Fatalf("empty batch err = %v", err)
	}
	// expected_count mismatch
	if _, err := svc.BatchAccept(context.Background(), []BatchItem{{ID: sid, ConfirmToken: token}}, 2, nil); Code(err) != "validation_failed" {
		t.Fatalf("expected_count mismatch err = %v", err)
	}
	// duplicate ids
	if _, err := svc.BatchAccept(context.Background(), []BatchItem{
		{ID: sid, ConfirmToken: token},
		{ID: sid, ConfirmToken: token},
	}, 2, nil); Code(err) != "validation_failed" {
		t.Fatalf("duplicate id err = %v", err)
	}
	// unknown id aborts the whole batch with not_found
	if _, err := svc.BatchAccept(context.Background(), []BatchItem{{ID: 9999, ConfirmToken: token}}, 1, nil); Code(err) != "not_found" {
		t.Fatalf("unknown id batch err = %v", err)
	}
}

func TestInvalidateAfterApply(t *testing.T) {
	// accept
	{
		store := NewMemoryStore()
		clk := &clock{t: t0}
		inval := &recordingInvalidator{}
		svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, inval, clk)
		rid, sid := seedSummary(t, store, clk, "新")
		if _, err := svc.Accept(context.Background(), sid, nil); err != nil {
			t.Fatalf("accept: %v", err)
		}
		calls := inval.Calls()
		if len(calls) != 1 || calls[0].mid != midVod || calls[0].rid != rid {
			t.Fatalf("accept invalidation = %v, want [(vod %d)]", calls, rid)
		}
	}
	// revoke
	{
		store := NewMemoryStore()
		clk := &clock{t: t0}
		inval := &recordingInvalidator{}
		svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, inval, clk)
		rid, sid := seedSummary(t, store, clk, "新")
		if _, err := svc.Accept(context.Background(), sid, nil); err != nil {
			t.Fatalf("accept: %v", err)
		}
		if _, err := svc.Revoke(context.Background(), sid, nil); err != nil {
			t.Fatalf("revoke: %v", err)
		}
		calls := inval.Calls()
		if len(calls) != 2 || calls[1].mid != midVod || calls[1].rid != rid {
			t.Fatalf("revoke invalidation = %v, want two calls ending [(vod %d)]", calls, rid)
		}
	}
	// batch accept: only accepted items invalidate
	{
		store := NewMemoryStore()
		clk := &clock{t: t0}
		inval := &recordingInvalidator{}
		svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, inval, clk)
		_, sidA := seedSummary(t, store, clk, "A")
		_, sidB := seedSummary(t, store, clk, "B")
		items := []BatchItem{
			{ID: sidA, ConfirmToken: ConfirmToken(*store.Snapshot(sidA))},
			{ID: sidB, ConfirmToken: ConfirmToken(*store.Snapshot(sidB))},
		}
		if _, err := svc.BatchAccept(context.Background(), items, 2, nil); err != nil {
			t.Fatalf("batch: %v", err)
		}
		if calls := inval.Calls(); len(calls) != 2 {
			t.Fatalf("batch invalidation = %v, want 2 calls", calls)
		}
	}
}

func TestAcceptConcurrentSingleWinner(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)
	rid, sid := seedSummary(t, store, clk, "并发新简介")

	const n = 8
	results := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = svc.Accept(context.Background(), sid, nil)
		}(i)
	}
	wg.Wait()

	wins, loses := 0, 0
	for _, err := range results {
		switch Code(err) {
		case "":
			wins++
		case "ai_suggestion_not_pending":
			loses++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if wins != 1 || loses != n-1 {
		t.Fatalf("wins=%d loses=%d, want exactly 1 winner and %d losers", wins, loses, n-1)
	}
	if blurb, _ := store.ContentField(midVod, rid, "blurb"); blurb != "并发新简介" {
		t.Fatalf("blurb = %q, want the winner's value written exactly once", blurb)
	}
}

func TestListFiltersAndFormats(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)

	store.SeedSuggestion(Suggestion{Mid: midVod, RID: 1, Type: TypeSummary, Status: StatusPending, OriginalValue: "a", CreatedAt: "2026-01-15 12:00:00", UpdatedAt: "2026-01-15 12:00:00"})
	store.SeedSuggestion(Suggestion{Mid: midVod, RID: 2, Type: TypeSummary, Status: StatusAccepted, OriginalValue: "b", CreatedAt: "2026-01-15 12:00:01", UpdatedAt: "2026-01-15 12:00:01"})
	store.SeedSuggestion(Suggestion{Mid: midVod, RID: 3, Type: TypeSeoTitle, Status: StatusPending, OriginalValue: "c", CreatedAt: "2026-01-15 12:00:02", UpdatedAt: "2026-01-15 12:00:02"})

	// default status = pending
	page, err := svc.List(context.Background(), Query{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("pending list total=%d items=%d, want 2", page.Total, len(page.Items))
	}
	// ordered updated_at DESC: rid 3 (type seo_title) then rid 1.
	if page.Items[0].RID != 3 || page.Items[1].RID != 1 {
		t.Fatalf("order = [%d %d], want [3 1]", page.Items[0].RID, page.Items[1].RID)
	}
	for _, it := range page.Items {
		if it.ConfirmToken != ConfirmToken(it) {
			t.Fatalf("list item %d confirm_token not populated", it.ID)
		}
		if it.Status == StatusPending && it.Status.Label() != "pending" {
			t.Fatalf("label mismatch for %d", it.ID)
		}
	}

	// all = no filter
	all, err := svc.List(context.Background(), Query{Status: "all", Page: 1, PerPage: 10})
	if err != nil {
		t.Fatalf("List all: %v", err)
	}
	if all.Total != 3 {
		t.Fatalf("all total = %d, want 3", all.Total)
	}

	// unknown label = empty
	unknown, err := svc.List(context.Background(), Query{Status: "bogus", Page: 1, PerPage: 10})
	if err != nil {
		t.Fatalf("List unknown: %v", err)
	}
	if unknown.Total != 0 || len(unknown.Items) != 0 {
		t.Fatalf("unknown status total=%d, want 0", unknown.Total)
	}
}

// TestServiceConfirmTokenMethod pins the service-facade ConfirmToken method
// (docs/reference/domains/14-ai.md F) to the package helper.
func TestServiceConfirmTokenMethod(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, nil, clk)
	row := Suggestion{ID: 1, Status: StatusPending, OriginalValue: "old", SuggestedValue: strPtr("new")}
	if got, want := svc.ConfirmToken(context.Background(), row), ConfirmToken(row); got != want {
		t.Fatalf("Service.ConfirmToken = %s, want %s", got, want)
	}
}

// TestRevokeAfterAcceptLongSummaryRestoresOriginal covers the truncated write
// path: accept stores 255 runes, and an untouched row must still be revocable
// (valuesEqual compares against the adopted value actually written).
func TestRevokeAfterAcceptLongSummaryRestoresOriginal(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	inval := &recordingInvalidator{}
	svc := newSvc(store, enabledCfg(), &fakeSubmitter{}, inval, clk)

	long := strings.Repeat("长", 300)
	store.SeedContent(midVod, 7, map[string]string{"blurb": "旧简介"})
	sid := store.SeedSuggestion(Suggestion{
		Mid: midVod, RID: 7, Type: TypeSummary, Status: StatusPending,
		OriginalValue: "旧简介", SuggestedValue: &long,
	})
	if _, err := svc.Accept(context.Background(), sid, int64Ptr(1)); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if got, _ := store.ContentField(midVod, 7, "blurb"); got != strings.Repeat("长", 255) {
		t.Fatalf("accepted blurb len=%d, want 255", len([]rune(got)))
	}
	row, err := svc.Revoke(context.Background(), sid, int64Ptr(2))
	if err != nil {
		t.Fatalf("Revoke after accept of truncated summary: %v", err)
	}
	if row.Status != StatusReverted {
		t.Fatalf("status = %v, want reverted", row.Status)
	}
	if got, _ := store.ContentField(midVod, 7, "blurb"); got != "旧简介" {
		t.Fatalf("blurb = %q, want restored 旧简介", got)
	}
}

// failingWriteRepo wraps MemoryStore so WriteValue fails for one rid, emulating
// a persistence error during a batch-accept transaction.
type failingWriteRepo struct {
	*MemoryStore
	failRID int64
	err     error
}

func (r *failingWriteRepo) Transact(ctx context.Context, fn func(tx Tx) error) error {
	return r.MemoryStore.Transact(ctx, func(tx Tx) error {
		return fn(&failingWriteTx{Tx: tx, failRID: r.failRID, err: r.err})
	})
}

type failingWriteTx struct {
	Tx
	failRID int64
	err     error
}

func (t *failingWriteTx) WriteValue(mid, rid int64, typ, value string) error {
	if rid == t.failRID {
		return t.err
	}
	return t.Tx.WriteValue(mid, rid, typ, value)
}

// TestBatchAcceptAbortsOnUnexpectedRepositoryError ensures a non-business
// persistence failure is not swallowed into failed[]; it aborts and rolls back
// the whole batch so earlier rows are not committed partially.
func TestBatchAcceptAbortsOnUnexpectedRepositoryError(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	svc := New(&failingWriteRepo{MemoryStore: store, failRID: 8, err: errors.New("db write failed")},
		func() Config { return enabledCfg() }, &fakeSubmitter{}, &recordingInvalidator{})
	svc.now = clk.now

	store.SeedContent(midVod, 7, map[string]string{"blurb": "旧A"})
	store.SeedContent(midVod, 8, map[string]string{"blurb": "旧B"})
	sugA, sugB := "新A", "新B"
	sidA := store.SeedSuggestion(Suggestion{Mid: midVod, RID: 7, Type: TypeSummary, Status: StatusPending, OriginalValue: "旧A", SuggestedValue: &sugA})
	sidB := store.SeedSuggestion(Suggestion{Mid: midVod, RID: 8, Type: TypeSummary, Status: StatusPending, OriginalValue: "旧B", SuggestedValue: &sugB})

	res, err := svc.BatchAccept(context.Background(), []BatchItem{
		{ID: sidA, ConfirmToken: ConfirmToken(*store.Snapshot(sidA))},
		{ID: sidB, ConfirmToken: ConfirmToken(*store.Snapshot(sidB))},
	}, 2, int64Ptr(1))
	if err == nil || Code(err) != "" {
		t.Fatalf("BatchAccept err=%v code=%q, want raw persistence error", err, Code(err))
	}
	if len(res.Accepted) != 0 || len(res.Failed) != 0 {
		t.Fatalf("result = %+v, want empty on aborted transaction", res)
	}
	if snap := store.Snapshot(sidA); snap.Status != StatusPending {
		t.Fatalf("A status = %v, must roll back to pending", snap.Status)
	}
	if got, _ := store.ContentField(midVod, 7, "blurb"); got != "旧A" {
		t.Fatalf("A blurb = %q, must roll back to 旧A", got)
	}
	if snap := store.Snapshot(sidB); snap.Status != StatusPending {
		t.Fatalf("B status = %v, must stay pending", snap.Status)
	}
}

// errDeadlockSentinel emulates the GORM adapter's retryable deadlock error
// (MySQL 1213). It is distinct from a suggestion.Error so the Service treats it
// as a raw persistence failure and lets the repository roll back + retry.
var errDeadlockSentinel = errors.New("suggestion: simulated deadlock")

// deadlockRetryingStore wraps MemoryStore and emulates GormStore's
// runWithDeadlockRetry: when the callback surfaces errDeadlockSentinel the
// (already rolled-back) transaction is retried exactly once, so the Service's
// callback is invoked twice for one logical operation.
type deadlockRetryingStore struct {
	*MemoryStore
	injectOnRID int64 // first WriteValue for this rid fails with the sentinel
	injected    bool
	attempts    int
}

func (s *deadlockRetryingStore) Transact(ctx context.Context, fn func(tx Tx) error) error {
	for {
		s.attempts++
		err := s.MemoryStore.Transact(ctx, func(tx Tx) error {
			return fn(&deadlockTx{Tx: tx, store: s})
		})
		if err == nil || !errors.Is(err, errDeadlockSentinel) || s.attempts >= 2 {
			return err
		}
	}
}

type deadlockTx struct {
	Tx
	store *deadlockRetryingStore
}

func (t *deadlockTx) WriteValue(mid, rid int64, typ, value string) error {
	if !t.store.injected && rid == t.store.injectOnRID {
		t.store.injected = true
		return errDeadlockSentinel
	}
	return t.Tx.WriteValue(mid, rid, typ, value)
}

// TestBatchAcceptDeadlockRetryNoDuplicateResults pins the deadlock-retry
// idempotency contract: when the repository retries a rolled-back transaction,
// BatchAccept must return each accepted/failed id exactly once and fire exactly
// one invalidation per accepted row (the rolled-back attempt's results must not
// leak into the committed attempt's results).
func TestBatchAcceptDeadlockRetryNoDuplicateResults(t *testing.T) {
	store := NewMemoryStore()
	clk := &clock{t: t0}
	inval := &recordingInvalidator{}
	retry := &deadlockRetryingStore{MemoryStore: store, injectOnRID: 8}
	svc := New(retry, func() Config { return enabledCfg() }, &fakeSubmitter{}, inval)
	svc.now = clk.now

	store.SeedContent(midVod, 7, map[string]string{"blurb": "旧A", "name": "A"})
	store.SeedContent(midVod, 8, map[string]string{"blurb": "旧B", "name": "B"})
	sugA, sugB := "新A", "新B"
	sidA := store.SeedSuggestion(Suggestion{Mid: midVod, RID: 7, Type: TypeSummary, Status: StatusPending, OriginalValue: "旧A", SuggestedValue: &sugA})
	sidB := store.SeedSuggestion(Suggestion{Mid: midVod, RID: 8, Type: TypeSummary, Status: StatusPending, OriginalValue: "旧B", SuggestedValue: &sugB})

	res, err := svc.BatchAccept(context.Background(), []BatchItem{
		{ID: sidA, ConfirmToken: ConfirmToken(*store.Snapshot(sidA))},
		{ID: sidB, ConfirmToken: ConfirmToken(*store.Snapshot(sidB))},
	}, 2, int64Ptr(1))
	if err != nil {
		t.Fatalf("BatchAccept: %v", err)
	}
	if retry.attempts != 2 {
		t.Fatalf("attempts = %d, want 2 (deadlock + one retry)", retry.attempts)
	}
	if len(res.Accepted) != 2 || res.Accepted[0] != sidA || res.Accepted[1] != sidB {
		t.Fatalf("accepted = %v, want [%d %d] with no duplicates", res.Accepted, sidA, sidB)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("failed = %v, want empty", res.Failed)
	}
	if calls := inval.Calls(); len(calls) != 2 {
		t.Fatalf("invalidations = %v, want exactly 2 (one per accepted, no dup)", calls)
	}
	// The committed attempt's writes are present exactly once.
	if got, _ := store.ContentField(midVod, 7, "blurb"); got != "新A" {
		t.Fatalf("A blurb = %q, want 新A", got)
	}
	if got, _ := store.ContentField(midVod, 8, "blurb"); got != "新B" {
		t.Fatalf("B blurb = %q, want 新B", got)
	}
}
