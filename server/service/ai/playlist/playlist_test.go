package playlist

import (
	"context"
	"strings"
	"testing"
	"time"
)

// fixedNow is a deterministic clock for timestamp assertions.
var fixedNow = func() time.Time {
	return time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC)
}

// stubCompleter records calls and delegates to a handler (empty text by default).
type stubCompleter struct {
	calls   []CompleteRequest
	handler func(CompleteRequest) (string, error)
}

func (s *stubCompleter) Complete(_ context.Context, req CompleteRequest) (string, error) {
	s.calls = append(s.calls, req)
	if s.handler != nil {
		return s.handler(req)
	}
	return "", nil
}

// stubRecaller records calls and delegates to a handler (empty result by default).
type stubRecaller struct {
	calls   []RecallRequest
	handler func(RecallRequest) (RecallResult, error)
}

func (s *stubRecaller) Recall(_ context.Context, req RecallRequest) (RecallResult, error) {
	s.calls = append(s.calls, req)
	if s.handler != nil {
		return s.handler(req)
	}
	return RecallResult{}, nil
}

// stubExclude returns a preset exclusion list.
type stubExclude struct {
	ids []int64
}

func (s *stubExclude) RecentPlayIDs(_ context.Context, _ int64, _ []int64) ([]int64, error) {
	return s.ids, nil
}

// newService builds a Service with a MemoryStore, a MemoryQuota, and the given
// collaborators, on a fixed clock.
func newService(repo Repository, quota Quota, completer Completer, recaller Recaller, exclude ExcludeSource, annex AnnexReader) *Service {
	s := New(repo, quota, completer, recaller, exclude, annex, nil)
	s.SetNow(fixedNow)
	return s
}

// seedQueued seeds a queued row owned by userID with the given ledger id and a
// fresh updated_at (within the lease).
func seedQueued(store *MemoryStore, userID, taskID, ledgerID int64, theme string, typeIDs string) {
	store.SeedRow(Row{
		TaskID:        taskID,
		UserID:        userID,
		LedgerID:      ledgerID,
		Mode:          ModeText,
		Theme:         theme,
		TypeIDs:       typeIDs,
		ItemCount:     12,
		TaskStatus:    rawTaskQueued,
		TaskUpdatedAt: fixedNow().In(siteLocation).Format(DateTimeLayout),
	})
}

func TestGenerateStageOrder(t *testing.T) {
	store := NewMemoryStore()
	store.SeedRow(Row{
		TaskID:        1,
		UserID:        7,
		LedgerID:      0,
		Mode:          ModeText,
		Theme:         "找部科幻片",
		TypeIDs:       `[3,5]`,
		ItemCount:     4,
		TaskStatus:    rawTaskProcessing,
		TaskUpdatedAt: fixedNow().In(siteLocation).Format(DateTimeLayout),
	})

	var stages []Stage
	completer := &stubCompleter{handler: func(req CompleteRequest) (string, error) {
		if req.JSON && len(req.Images) == 0 {
			stages = append(stages, snapshotStage(store, 1))
			if stages[len(stages)-1] == StageUnderstand {
				return `{"query":"科幻片","keywords":["太空","机器人"],"year":2020}`, nil
			}
			// write stage
			return `{"title":"科幻精选","items":[{"id":10,"reason":"经典"},{"id":20,"reason":"好看"}]}`, nil
		}
		return "", nil
	}}
	recaller := &stubRecaller{handler: func(req RecallRequest) (RecallResult, error) {
		stages = append(stages, snapshotStage(store, 1))
		return RecallResult{
			Cards:          []Card{{ID: 10, Name: "星际穿越", Actor: "马修"}, {ID: 20, Name: "银翼杀手", Actor: "哈里森"}},
			CandidateCount: 42,
		}, nil
	}}

	svc := newService(store, NewMemoryQuota(), completer, recaller, &stubExclude{}, nil)
	res, err := svc.Generate(context.Background(), 1)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if res == nil {
		t.Fatal("Generate returned nil result")
	}
	if res.CandidateCount != 42 {
		t.Fatalf("CandidateCount = %d, want 42", res.CandidateCount)
	}
	if res.Title != "科幻精选" || len(res.Items) != 2 {
		t.Fatalf("result = %+v, want title 科幻精选 with 2 items", res)
	}

	// The completer saw understand then write; the recaller saw recall.
	wantStages := []Stage{StageUnderstand, StageRecall, StageWrite}
	if len(stages) != len(wantStages) {
		t.Fatalf("visited stages = %v, want %v", stages, wantStages)
	}
	for i := range wantStages {
		if stages[i] != wantStages[i] {
			t.Fatalf("stage[%d] = %q, want %q (all %v)", i, stages[i], wantStages[i], stages)
		}
	}
	// Final stage is write.
	if got := snapshotStage(store, 1); got != StageWrite {
		t.Fatalf("final stage = %q, want write", got)
	}
	// Recall carried the resolved exclusion list and type range.
	if len(recaller.calls) != 1 {
		t.Fatalf("recaller calls = %d, want 1", len(recaller.calls))
	}
	if len(recaller.calls[0].Filter.TypeIDs) != 2 || recaller.calls[0].Filter.TypeIDs[0] != 3 {
		t.Fatalf("recall filter type_ids = %v, want [3 5]", recaller.calls[0].Filter.TypeIDs)
	}
	if recaller.calls[0].Filter.Year != 2020 {
		t.Fatalf("recall filter year = %d, want 2020", recaller.calls[0].Filter.Year)
	}
}

func snapshotStage(store *MemoryStore, taskID int64) Stage {
	r := store.Snapshot(taskID)
	if r == nil || r.Stage == nil {
		return ""
	}
	return Stage(*r.Stage)
}

func TestGenerateCancelMidFlightStops(t *testing.T) {
	store := NewMemoryStore()
	store.SeedRow(Row{
		TaskID:        1,
		UserID:        7,
		Mode:          ModeText,
		Theme:         "找部科幻片",
		TypeIDs:       `[]`,
		ItemCount:     4,
		TaskStatus:    rawTaskProcessing,
		TaskUpdatedAt: fixedNow().In(siteLocation).Format(DateTimeLayout),
	})

	var recallCalls int
	completer := &stubCompleter{handler: func(req CompleteRequest) (string, error) {
		// A concurrent cancel lands while understand is in flight.
		if _, err := store.CancelActive(context.Background(), 1, fixedNow().In(siteLocation).Format(DateTimeLayout)); err != nil {
			return "", err
		}
		return `{"query":"科幻片","keywords":["太空"],"year":0}`, nil
	}}
	recaller := &stubRecaller{handler: func(req RecallRequest) (RecallResult, error) {
		recallCalls++
		return RecallResult{Cards: []Card{{ID: 10, Name: "X"}}}, nil
	}}

	svc := newService(store, NewMemoryQuota(), completer, recaller, &stubExclude{}, nil)
	res, err := svc.Generate(context.Background(), 1)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if res != nil {
		t.Fatalf("Generate must return nil after a mid-flight cancel, got %+v", res)
	}
	if recallCalls != 0 {
		t.Fatalf("recaller called %d times after cancel, want 0", recallCalls)
	}
	// The stage must not have advanced past understand.
	if got := snapshotStage(store, 1); got != StageUnderstand {
		t.Fatalf("stage = %q, want understand (stayed before recall)", got)
	}
}

func TestGenerateNoMatch(t *testing.T) {
	store := NewMemoryStore()
	store.SeedRow(Row{TaskID: 1, UserID: 7, Mode: ModeText, Theme: "冷门题材", TypeIDs: `[]`, ItemCount: 4, TaskStatus: rawTaskProcessing})
	completer := &stubCompleter{handler: func(req CompleteRequest) (string, error) {
		return `{"query":"冷门题材","year":0}`, nil
	}}
	recaller := &stubRecaller{} // empty result

	svc := newService(store, NewMemoryQuota(), completer, recaller, &stubExclude{}, nil)
	_, err := svc.Generate(context.Background(), 1)
	if GenerationReason(err) != ReasonNoMatch {
		t.Fatalf("Generate error = %v, want no_match", err)
	}
}

func TestGenerateRecallRetriesLooserFilter(t *testing.T) {
	store := NewMemoryStore()
	store.SeedRow(Row{TaskID: 1, UserID: 7, Mode: ModeText, Theme: "2020年代美国科幻", TypeIDs: `[5]`, ItemCount: 4, TaskStatus: rawTaskProcessing})
	completer := &stubCompleter{handler: func(req CompleteRequest) (string, error) {
		if strings.HasPrefix(req.Prompt, "Theme:") {
			return `{"title":"T","items":[{"id":10,"reason":"r"}]}`, nil
		}
		return `{"query":"科幻","year":2020,"area":"美国","genre":"科幻"}`, nil
	}}
	recaller := &stubRecaller{handler: func(req RecallRequest) (RecallResult, error) {
		if req.Filter.Year != 0 || req.Filter.Area != "" || req.Filter.Genre != "" {
			return RecallResult{}, nil // strict filter → empty
		}
		return RecallResult{Cards: []Card{{ID: 10, Name: "X"}}}, nil
	}}

	svc := newService(store, NewMemoryQuota(), completer, recaller, &stubExclude{}, nil)
	res, err := svc.Generate(context.Background(), 1)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if res == nil {
		t.Fatal("Generate returned nil")
	}
	if len(recaller.calls) != 2 {
		t.Fatalf("recaller calls = %d, want 2 (strict + looser retry)", len(recaller.calls))
	}
	// The looser retry dropped the structured conditions but kept type_ids.
	looser := recaller.calls[1]
	if looser.Filter.Year != 0 || looser.Filter.Area != "" || looser.Filter.Genre != "" || looser.Filter.Language != "" {
		t.Fatalf("looser filter = %+v, want structured fields cleared", looser.Filter)
	}
	if len(looser.Filter.TypeIDs) != 1 || looser.Filter.TypeIDs[0] != 5 {
		t.Fatalf("looser filter type_ids = %v, want [5]", looser.Filter.TypeIDs)
	}
}

func TestGenerateWriteIntersection(t *testing.T) {
	store := NewMemoryStore()
	store.SeedRow(Row{TaskID: 1, UserID: 7, Mode: ModeText, Theme: "科幻", TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskProcessing})
	completer := &stubCompleter{handler: func(req CompleteRequest) (string, error) {
		if len(req.Prompt) > 0 && req.Prompt[:6] == "Theme:" {
			// write stage: id 20 in-library, id 99 out-of-library, id 20 dup, id 30 in-library.
			return `{"title":"T","items":[{"id":99,"reason":"out"},{"id":20,"reason":"r1"},{"id":20,"reason":"dup"},{"id":30,"reason":"r3"},{"id":10,"reason":"r10"}]}`, nil
		}
		return `{"query":"科幻"}`, nil
	}}
	recaller := &stubRecaller{handler: func(req RecallRequest) (RecallResult, error) {
		return RecallResult{Cards: []Card{{ID: 10, Name: "A"}, {ID: 20, Name: "B"}, {ID: 30, Name: "C"}}}, nil
	}}

	svc := newService(store, NewMemoryQuota(), completer, recaller, &stubExclude{}, nil)
	res, err := svc.Generate(context.Background(), 1)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// count=3; in-library ordered ids: 20, 30, 10 (dup 20 and out-of-library 99 dropped).
	if len(res.Items) != 3 {
		t.Fatalf("items = %+v, want 3 (count cap)", res.Items)
	}
	if res.Items[0].ID != 20 || res.Items[1].ID != 30 || res.Items[2].ID != 10 {
		t.Fatalf("item ids = [%d %d %d], want [20 30 10]", res.Items[0].ID, res.Items[1].ID, res.Items[2].ID)
	}
	if res.Items[0].Reason != "r1" {
		t.Fatalf("item[0].reason = %q, want r1", res.Items[0].Reason)
	}
}

func TestGenerateWriteEmptyFails(t *testing.T) {
	store := NewMemoryStore()
	store.SeedRow(Row{TaskID: 1, UserID: 7, Mode: ModeText, Theme: "科幻", TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskProcessing})
	completer := &stubCompleter{handler: func(req CompleteRequest) (string, error) {
		if len(req.Prompt) > 0 && req.Prompt[:6] == "Theme:" {
			return `{"title":"T","items":[]}`, nil
		}
		return `{"query":"科幻"}`, nil
	}}
	recaller := &stubRecaller{handler: func(req RecallRequest) (RecallResult, error) {
		return RecallResult{Cards: []Card{{ID: 10, Name: "A"}}}, nil
	}}

	svc := newService(store, NewMemoryQuota(), completer, recaller, &stubExclude{}, nil)
	_, err := svc.Generate(context.Background(), 1)
	if GenerationReason(err) != ReasonGenerationFailed {
		t.Fatalf("Generate error = %v, want generation_failed", err)
	}
}

func TestUnderstandFallsBackOnInvalidJSON(t *testing.T) {
	store := NewMemoryStore()
	store.SeedRow(Row{TaskID: 1, UserID: 7, Mode: ModeText, Theme: "找部温馨家庭片", TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskProcessing})
	completer := &stubCompleter{handler: func(req CompleteRequest) (string, error) {
		if strings.HasPrefix(req.Prompt, "Theme:") {
			return `{"title":"T","items":[{"id":10,"reason":"r"}]}`, nil
		}
		return "not-json", nil
	}}
	recaller := &stubRecaller{handler: func(req RecallRequest) (RecallResult, error) {
		return RecallResult{Cards: []Card{{ID: 10, Name: "A"}}}, nil
	}}

	svc := newService(store, NewMemoryQuota(), completer, recaller, &stubExclude{}, nil)
	_, err := svc.Generate(context.Background(), 1)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(recaller.calls) != 1 {
		t.Fatalf("recaller calls = %d, want 1", len(recaller.calls))
	}
	if got := recaller.calls[0].Query; got != "找部温馨家庭片" {
		t.Fatalf("fallback query = %q, want theme text", got)
	}
}

func TestMidnightSmartThemeSkipsUnderstandModel(t *testing.T) {
	store := NewMemoryStore()
	theme := MidnightSmartThemeMark + " 用户近期搜索：太空,机器人。请挑一部好看的。"
	store.SeedRow(Row{TaskID: 1, UserID: 7, Mode: ModeText, Theme: theme, TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskProcessing})

	var completerCalls int
	completer := &stubCompleter{handler: func(req CompleteRequest) (string, error) {
		completerCalls++
		return `{"title":"T","items":[{"id":10,"reason":"r"}]}`, nil
	}}
	recaller := &stubRecaller{handler: func(req RecallRequest) (RecallResult, error) {
		return RecallResult{Cards: []Card{{ID: 10, Name: "A"}}}, nil
	}}

	svc := newService(store, NewMemoryQuota(), completer, recaller, &stubExclude{}, nil)
	if _, err := svc.Generate(context.Background(), 1); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// Only the write stage called the model — understand was derived locally.
	if completerCalls != 1 {
		t.Fatalf("completer calls = %d, want 1 (write only)", completerCalls)
	}
	if got := recaller.calls[0].Query; got != "太空 机器人" {
		t.Fatalf("smart-theme query = %q, want '太空 机器人'", got)
	}
	if len(recaller.calls[0].Keywords) != 2 {
		t.Fatalf("smart-theme keywords = %v, want 2", recaller.calls[0].Keywords)
	}
}

func TestCancelQueuedRefunds(t *testing.T) {
	store := NewMemoryStore()
	quota := NewMemoryQuota()
	quota.SeedLedger(11, 7, 1)
	seedQueued(store, 7, 1, 11, "科幻", `[]`)

	svc := newService(store, quota, &stubCompleter{}, &stubRecaller{}, &stubExclude{}, nil)
	v, err := svc.Cancel(context.Background(), 7, 1)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if v.Status != StatusCanceled {
		t.Fatalf("status = %q, want canceled", v.Status)
	}

	row := store.Snapshot(1)
	if row.TaskStatus != rawTaskFailed || row.TaskError != ErrorCanceled {
		t.Fatalf("task = status %d error %q, want failed/canceled", row.TaskStatus, row.TaskError)
	}
	if row.CanceledAt == nil {
		t.Fatal("canceled_at not stamped")
	}
	if !quota.LedgerRefunded(11) || quota.Used(7) != 0 {
		t.Fatalf("quota not refunded: refunded=%v used=%d", quota.LedgerRefunded(11), quota.Used(7))
	}
}

func TestCancelDoneNotCancelable(t *testing.T) {
	store := NewMemoryStore()
	quota := NewMemoryQuota()
	quota.SeedLedger(11, 7, 1)
	store.SeedRow(Row{TaskID: 1, UserID: 7, LedgerID: 11, Mode: ModeText, Theme: "x", TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskDone})

	svc := newService(store, quota, &stubCompleter{}, &stubRecaller{}, &stubExclude{}, nil)
	_, err := svc.Cancel(context.Background(), 7, 1)
	if Code(err) != CodeNotCancelable {
		t.Fatalf("Cancel error = %v, want ai_playlist_not_cancelable", err)
	}
	if quota.LedgerRefunded(11) {
		t.Fatal("done task must not be refunded on failed cancel")
	}
}

func TestCancelForeignNotFound(t *testing.T) {
	store := NewMemoryStore()
	seedQueued(store, 7, 1, 0, "x", `[]`)
	svc := newService(store, NewMemoryQuota(), &stubCompleter{}, &stubRecaller{}, &stubExclude{}, nil)
	_, err := svc.Cancel(context.Background(), 999, 1)
	if Code(err) != CodeNotFound {
		t.Fatalf("Cancel error = %v, want not_found", err)
	}
}

func TestReclaimStaleQueued(t *testing.T) {
	store := NewMemoryStore()
	quota := NewMemoryQuota()
	quota.SeedLedger(11, 7, 1)
	quota.SeedLedger(22, 7, 1)

	// stale queued (updated_at well past the lease)
	store.SeedRow(Row{TaskID: 1, UserID: 7, LedgerID: 11, Mode: ModeText, Theme: "x", TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskQueued, TaskUpdatedAt: "2026-12-16 17:00:00", CreatedAt: "2026-12-16 17:00:00"})
	// fresh queued (within the lease)
	seedQueued(store, 7, 2, 22, "y", `[]`)

	svc := newService(store, quota, &stubCompleter{}, &stubRecaller{}, &stubExclude{}, nil)
	n, err := svc.ReclaimStaleQueued(context.Background(), 7)
	if err != nil {
		t.Fatalf("ReclaimStaleQueued: %v", err)
	}
	if n != 1 {
		t.Fatalf("reclaimed = %d, want 1", n)
	}

	stale := store.Snapshot(1)
	if stale.TaskStatus != rawTaskFailed || stale.TaskError != ErrorStaleQueued {
		t.Fatalf("stale task = status %d error %q, want failed/stale_queued", stale.TaskStatus, stale.TaskError)
	}
	if !quota.LedgerRefunded(11) {
		t.Fatal("stale task's quota not refunded")
	}
	fresh := store.Snapshot(2)
	if fresh.TaskStatus != rawTaskQueued {
		t.Fatalf("fresh task status = %d, want queued (untouched)", fresh.TaskStatus)
	}
	if quota.LedgerRefunded(22) {
		t.Fatal("fresh task's quota must not be refunded")
	}
}

func TestReclaimStaleQueuedIdempotent(t *testing.T) {
	store := NewMemoryStore()
	quota := NewMemoryQuota()
	quota.SeedLedger(11, 7, 1)
	store.SeedRow(Row{TaskID: 1, UserID: 7, LedgerID: 11, Mode: ModeText, Theme: "x", TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskQueued, TaskUpdatedAt: "2026-12-16 17:00:00", CreatedAt: "2026-12-16 17:00:00"})

	svc := newService(store, quota, &stubCompleter{}, &stubRecaller{}, &stubExclude{}, nil)
	if n, err := svc.ReclaimStaleQueued(context.Background(), 7); err != nil || n != 1 {
		t.Fatalf("first reclaim = %d, %v; want 1, nil", n, err)
	}
	if n, err := svc.ReclaimStaleQueued(context.Background(), 7); err != nil || n != 0 {
		t.Fatalf("second reclaim = %d, %v; want 0, nil", n, err)
	}
}

func TestRefundAtMostOnce(t *testing.T) {
	store := NewMemoryStore()
	quota := NewMemoryQuota()
	quota.SeedLedger(11, 7, 1)
	store.SeedRow(Row{TaskID: 1, UserID: 7, LedgerID: 11, Mode: ModeText, Theme: "x", TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskFailed})

	svc := newService(store, quota, &stubCompleter{}, &stubRecaller{}, &stubExclude{}, nil)
	first, err := svc.Refund(context.Background(), 1)
	if err != nil || !first {
		t.Fatalf("first Refund = %v, %v; want true, nil", first, err)
	}
	second, err := svc.Refund(context.Background(), 1)
	if err != nil || second {
		t.Fatalf("second Refund = %v, %v; want false, nil", second, err)
	}
	if quota.Used(7) != 0 {
		t.Fatalf("used = %d, want 0 (refunded once)", quota.Used(7))
	}
}

func TestMayResume(t *testing.T) {
	now := fixedNow()
	fresh := now.Add(-60 * time.Second).In(siteLocation).Format(DateTimeLayout)
	stale := now.Add(-2 * LeaseSeconds * time.Second).In(siteLocation).Format(DateTimeLayout)

	if !MayResume(1, fresh, now) {
		t.Fatal("attempts>0 must resume")
	}
	if MayResume(0, fresh, now) {
		t.Fatal("fresh updated_at without attempts must not resume")
	}
	if !MayResume(0, stale, now) {
		t.Fatal("stale updated_at must resume")
	}
	if !MayResume(0, "not-a-date", now) {
		t.Fatal("unparsable updated_at must resume")
	}
}

func TestViewMapping(t *testing.T) {
	done := Row{TaskID: 1, UserID: 7, Mode: ModeText, Theme: "科幻", TypeIDs: `[3,5]`, ItemCount: 4, TaskStatus: rawTaskDone, TaskResult: `{"title":"T","items":[{"id":10,"name":"A","reason":"r"}]}`, CreatedAt: "2026-12-16 10:00:00"}
	v := viewFromRow(done)
	if v.Status != StatusSucceeded {
		t.Fatalf("done status = %q, want succeeded", v.Status)
	}
	if v.Result == nil || v.Result.Title != "T" || len(v.Result.Items) != 1 {
		t.Fatalf("done result = %+v, want parsed", v.Result)
	}
	if len(v.TypeIDs) != 2 || v.TypeIDs[0] != 3 {
		t.Fatalf("type_ids = %v, want [3 5]", v.TypeIDs)
	}
	if v.CreatedAt == "" || v.CreatedAt == "2026-12-16 10:00:00" {
		t.Fatalf("created_at not re-rendered: %q", v.CreatedAt)
	}

	// canceled wins over the raw status.
	cancelledAt := "2026-12-16 11:00:00"
	can := Row{TaskID: 2, UserID: 7, Mode: ModeText, TaskStatus: rawTaskFailed, TaskError: ErrorCanceled, CanceledAt: &cancelledAt}
	if got := viewFromRow(can).Status; got != StatusCanceled {
		t.Fatalf("canceled status = %q, want canceled", got)
	}

	// failed error is coarse: no_match preserved, anything else → generation_failed.
	nm := Row{TaskID: 3, UserID: 7, Mode: ModeText, TaskStatus: rawTaskFailed, TaskError: FailurePrefix + ReasonNoMatch}
	if got := viewFromRow(nm).Error; got == nil || *got != ReasonNoMatch {
		t.Fatalf("no_match error = %v, want no_match", got)
	}
	gen := Row{TaskID: 4, UserID: 7, Mode: ModeText, TaskStatus: rawTaskFailed, TaskError: "server_error: boom"}
	if got := viewFromRow(gen).Error; got == nil || *got != "generation_failed" {
		t.Fatalf("generic error = %v, want generation_failed", got)
	}

	// queued / running.
	if got := viewFromRow(Row{TaskID: 5, UserID: 7, TaskStatus: rawTaskQueued}).Status; got != StatusQueued {
		t.Fatalf("queued status = %q, want queued", got)
	}
	if got := viewFromRow(Row{TaskID: 6, UserID: 7, TaskStatus: rawTaskProcessing}).Status; got != StatusRunning {
		t.Fatalf("processing status = %q, want running", got)
	}
}

func TestParseTypeIDs(t *testing.T) {
	got := parseTypeIDs(`[3,5,0,-1,"7","abc",99.5]`)
	want := []int64{3, 5, 7}
	if len(got) != len(want) {
		t.Fatalf("parseTypeIDs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parseTypeIDs[%d] = %d, want %d (all %v)", i, got[i], want[i], got)
		}
	}
	if got := parseTypeIDs("not-json"); got != nil {
		t.Fatalf("parseTypeIDs(not-json) = %v, want nil", got)
	}
}

func TestIDFromAny(t *testing.T) {
	cases := map[string]struct {
		in   any
		want int64
	}{
		"int-float":    {float64(10), 10},
		"frac-float":   {99.5, 0},
		"neg-float":    {-1.0, 0},
		"digit-string": {"20", 20},
		"non-digit":    {"20x", 0},
		"empty-string": {"", 0},
		"bool":         {true, 0},
		"nil":          {nil, 0},
	}
	for name, c := range cases {
		if got := idFromAny(c.in); got != c.want {
			t.Fatalf("idFromAny(%s) = %d, want %d", name, got, c.want)
		}
	}
}

func TestYearFromAny(t *testing.T) {
	cases := map[string]struct {
		in   any
		want int
	}{
		"int":        {float64(2020), 2020},
		"int-string": {"2020", 2020},
		"float":      {2020.9, 2020},
		"out-high":   {float64(2200), 0},
		"out-low":    {float64(1800), 0},
		"non-num":    {"abc", 0},
		"nil":        {nil, 0},
	}
	for name, c := range cases {
		if got := yearFromAny(c.in); got != c.want {
			t.Fatalf("yearFromAny(%s) = %d, want %d", name, got, c.want)
		}
	}
}

func TestCleanAny(t *testing.T) {
	if got := cleanAny("a\x00b\tc", 10); got != "a b c" {
		t.Fatalf("cleanAny = %q, want %q", got, "a b c")
	}
	if got := cleanAny("  中文标题  ", 2); got != "中文" {
		t.Fatalf("cleanAny = %q, want %q (rune truncate)", got, "中文")
	}
	if got := cleanAny(123, 10); got != "" {
		t.Fatalf("cleanAny(non-string) = %q, want empty", got)
	}
}

func TestPlanFromMidnightSmartTheme(t *testing.T) {
	theme := MidnightSmartThemeMark + " 用户近期搜索：太空、机器人；未来。请推荐。"
	p := planFromMidnightSmartTheme(theme)
	if p.Query != "太空 机器人 未来" {
		t.Fatalf("query = %q", p.Query)
	}
	if len(p.Keywords) != 3 {
		t.Fatalf("keywords = %v, want 3", p.Keywords)
	}
	// Without the search tail the query falls back to the default.
	if p2 := planFromMidnightSmartTheme(MidnightSmartThemeMark + " 随便看看"); p2.Query != "午夜 推荐" {
		t.Fatalf("fallback query = %q, want 午夜 推荐", p2.Query)
	}
}

func TestGenerateImageMode(t *testing.T) {
	store := NewMemoryStore()
	store.SeedRow(Row{TaskID: 1, UserID: 7, Mode: ModeImage, Theme: "", AnnexID: 5, TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskProcessing})

	annex := &stubAnnex{img: ImageFile{Bytes: []byte("abc"), Mime: "image/png"}}
	completer := &stubCompleter{handler: func(req CompleteRequest) (string, error) {
		if len(req.Images) == 1 {
			if req.Images[0] != "data:image/png;base64,YWJj" {
				t.Fatalf("image data URL = %q", req.Images[0])
			}
			return "a moody sci-fi scene", nil
		}
		if req.JSON && len(req.Images) == 0 && !strings.HasPrefix(req.Prompt, "Theme:") {
			// understand: the (empty) theme plus the image description, trimmed.
			if req.Prompt != "Image: a moody sci-fi scene" {
				t.Fatalf("understand prompt = %q", req.Prompt)
			}
			return `{"query":"sci-fi","year":0}`, nil
		}
		return `{"title":"T","items":[{"id":10,"reason":"r"}]}`, nil
	}}
	recaller := &stubRecaller{handler: func(req RecallRequest) (RecallResult, error) {
		return RecallResult{Cards: []Card{{ID: 10, Name: "A"}}}, nil
	}}

	svc := newService(store, NewMemoryQuota(), completer, recaller, &stubExclude{}, annex)
	res, err := svc.Generate(context.Background(), 1)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if res == nil || len(res.Items) != 1 {
		t.Fatalf("result = %+v, want 1 item", res)
	}
}

type stubAnnex struct {
	img ImageFile
	err error
}

func (s *stubAnnex) ReadImage(_ context.Context, _ int64) (ImageFile, error) {
	if s.err != nil {
		return ImageFile{}, s.err
	}
	return s.img, nil
}

func TestGenerateImageMissing(t *testing.T) {
	store := NewMemoryStore()
	store.SeedRow(Row{TaskID: 1, UserID: 7, Mode: ModeImage, Theme: "", AnnexID: 5, TypeIDs: `[]`, ItemCount: 3, TaskStatus: rawTaskProcessing})

	svc := newService(store, NewMemoryQuota(), &stubCompleter{}, &stubRecaller{}, &stubExclude{}, &stubAnnex{err: ErrImageMissing})
	_, err := svc.Generate(context.Background(), 1)
	if GenerationReason(err) != ReasonImageMissing {
		t.Fatalf("Generate error = %v, want image_missing", err)
	}
}

func TestGenerateMissingRow(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, NewMemoryQuota(), &stubCompleter{}, &stubRecaller{}, &stubExclude{}, nil)
	_, err := svc.Generate(context.Background(), 404)
	if GenerationReason(err) != ReasonMissingRow {
		t.Fatalf("Generate error = %v, want missing_row", err)
	}
}
