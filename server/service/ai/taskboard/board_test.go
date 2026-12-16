package taskboard

import (
	"context"
	"testing"
)

func sPtr(s string) *string { return &s }

func TestOutwardStatusState(t *testing.T) {
	cases := []struct {
		status int
		out    string
		state  string
	}{
		{StatusQueued, "pending", "queued"},
		{StatusProcessing, "pending", "processing"},
		{StatusDone, "done", "done"},
		{StatusFailed, "failed", "failed"},
		{99, "pending", "queued"},
	}
	for _, c := range cases {
		if got := outwardStatus(c.status); got != c.out {
			t.Fatalf("outwardStatus(%d) = %q, want %q", c.status, got, c.out)
		}
		if got := outwardState(c.status); got != c.state {
			t.Fatalf("outwardState(%d) = %q, want %q", c.status, got, c.state)
		}
	}
}

func TestStatusFilterValues(t *testing.T) {
	if got, ok := statusFilterValues("pending"); !ok || len(got) != 2 || got[0] != StatusQueued || got[1] != StatusProcessing {
		t.Fatalf("statusFilterValues(pending) = %v, %v", got, ok)
	}
	if _, ok := statusFilterValues("bogus"); ok {
		t.Fatal("statusFilterValues(bogus) must not be ok")
	}
}

func TestListStatsAndPagination(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)

	// scope=ai_content: 1 queued, 1 processing, 2 done, 1 failed.
	store.SeedTask(Scope, TaskRow{ID: 1, Status: StatusQueued, Driver: "d", Model: "m"})
	store.SeedTask(Scope, TaskRow{ID: 2, Status: StatusProcessing, Driver: "d", Model: "m"})
	store.SeedTask(Scope, TaskRow{ID: 3, Status: StatusDone, Driver: "d", Model: "m"})
	store.SeedTask(Scope, TaskRow{ID: 4, Status: StatusDone, Driver: "d", Model: "m"})
	store.SeedTask(Scope, TaskRow{ID: 5, Status: StatusFailed, Driver: "d", Model: "m"})
	// A different-scope task must not count or appear.
	store.SeedTask("ai", TaskRow{ID: 6, Status: StatusDone, Driver: "d", Model: "m"})

	page, err := svc.List(context.Background(), "", 1)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	want := Stats{Total: 5, Done: 2, Pending: 2, Failed: 1}
	if page.Stats != want {
		t.Fatalf("stats = %+v, want %+v", page.Stats, want)
	}
	if page.Total != 5 {
		t.Fatalf("total = %d, want 5", page.Total)
	}
	if len(page.Items) != 5 {
		t.Fatalf("items = %d, want 5", len(page.Items))
	}
	// id DESC: first item is the highest id (5, the failed task).
	if page.Items[0].ID != 5 || page.Items[0].Status != "failed" || page.Items[0].State != "failed" {
		t.Fatalf("first item = %+v, want id 5 failed", page.Items[0])
	}
}

func TestListStatusFilter(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	store.SeedTask(Scope, TaskRow{ID: 1, Status: StatusDone, Driver: "d", Model: "m"})
	store.SeedTask(Scope, TaskRow{ID: 2, Status: StatusFailed, Driver: "d", Model: "m"})
	store.SeedTask(Scope, TaskRow{ID: 3, Status: StatusQueued, Driver: "d", Model: "m"})

	page, err := svc.List(context.Background(), "done", 1)
	if err != nil {
		t.Fatalf("List(done) error = %v", err)
	}
	// Stats are NOT affected by the filter (v11 统计不受状态筛选影响).
	want := Stats{Total: 3, Done: 1, Pending: 1, Failed: 1}
	if page.Stats != want {
		t.Fatalf("stats = %+v, want %+v (unfiltered)", page.Stats, want)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != 1 {
		t.Fatalf("done page total=%d items=%v, want only id 1", page.Total, page.Items)
	}
}

func TestListInvalidStatus(t *testing.T) {
	svc := NewBoard(NewMemoryStore())
	if _, err := svc.List(context.Background(), "bogus", 1); Code(err) != "validation_failed" {
		t.Fatalf("List(bogus) code = %q, want validation_failed (err=%v)", Code(err), err)
	}
}

func TestListPageClamp(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	store.SeedTask(Scope, TaskRow{ID: 1, Status: StatusDone, Driver: "d", Model: "m"})

	// page 0 and negative are clamped to 1 (v11 max(1,$page)).
	for _, p := range []int{0, -5} {
		page, err := svc.List(context.Background(), "", p)
		if err != nil {
			t.Fatalf("List(page=%d) error = %v", p, err)
		}
		if len(page.Items) != 1 {
			t.Fatalf("List(page=%d) items = %d, want 1 (clamped to page 1)", p, len(page.Items))
		}
	}
}

func TestShowV10ContentRef(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	store.SeedTask(Scope, TaskRow{
		ID:     1,
		Status: StatusDone,
		Driver: "d",
		Model:  "m",
		Params: sPtr(`{"v10_content_type":"video","v10_content_id":5,"v10_content_name":"我的影片"}`),
		Output: sPtr(`{"title":"gen"}`),
	})

	got, err := svc.Show(context.Background(), 1)
	if err != nil {
		t.Fatalf("Show() error = %v", err)
	}
	if got.Content == nil || got.Content.Mid != 1 || got.Content.RID != 5 {
		t.Fatalf("content = %+v, want mid 1 rid 5", got.Content)
	}
	if got.Content.Name == nil || *got.Content.Name != "我的影片" {
		t.Fatalf("content name = %v, want stored v10 name", got.Content.Name)
	}
	if got.Kind == nil || *got.Kind != "video" {
		t.Fatalf("kind = %v, want video", got.Kind)
	}
	// Output is JSON-decoded to an object.
	if _, ok := got.Output.(map[string]any); !ok {
		t.Fatalf("output = %#v, want decoded map", got.Output)
	}
}

func TestShowContextRefResolvesName(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	store.SeedContentName(1, 7, "科幻片")
	store.SeedTask(Scope, TaskRow{
		ID:      2,
		Status:  StatusProcessing,
		Driver:  "d",
		Model:   "m",
		Context: sPtr(`{"mid":1,"rid":7,"type":"summary"}`),
	})

	got, err := svc.Show(context.Background(), 2)
	if err != nil {
		t.Fatalf("Show() error = %v", err)
	}
	if got.Content == nil || got.Content.Mid != 1 || got.Content.RID != 7 {
		t.Fatalf("content = %+v, want mid 1 rid 7", got.Content)
	}
	if got.Content.Name == nil || *got.Content.Name != "科幻片" {
		t.Fatalf("content name = %v, want looked-up 科幻片", got.Content.Name)
	}
	if got.Kind == nil || *got.Kind != "summary" {
		t.Fatalf("kind = %v, want summary", got.Kind)
	}
}

func TestShowNotFound(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	// A task exists but in a different scope: still 404 for the board.
	store.SeedTask("ai", TaskRow{ID: 1, Status: StatusDone, Driver: "d", Model: "m"})

	for _, id := range []int64{1, 999} {
		if _, err := svc.Show(context.Background(), id); Code(err) != "not_found" {
			t.Fatalf("Show(%d) code = %q, want not_found (err=%v)", id, Code(err), err)
		}
	}
}

func TestShowOutputDecode(t *testing.T) {
	cases := []struct {
		name   string
		raw    *string
		wantIs func(any) bool
		want   any
	}{
		{"nil", nil, func(v any) bool { return v == nil }, nil},
		{"empty", sPtr(""), func(v any) bool { return v == nil }, nil},
		{"object", sPtr(`{"a":1}`), func(v any) bool { _, ok := v.(map[string]any); return ok }, nil},
		{"array", sPtr(`[1,2]`), func(v any) bool { _, ok := v.([]any); return ok }, nil},
		{"scalar-string", sPtr(`"plain"`), func(v any) bool { s, ok := v.(string); return ok && s == `"plain"` }, nil},
		{"invalid-json", sPtr(`not json`), func(v any) bool { s, ok := v.(string); return ok && s == `not json` }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := decodeOutput(c.raw); !c.wantIs(got) {
				t.Fatalf("decodeOutput(%v) = %#v, predicate failed", c.raw, got)
			}
		})
	}
}

func TestDeleteCascadePendingSuggestions(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	store.SeedTask(Scope, TaskRow{ID: 1, Status: StatusDone, Driver: "d", Model: "m"})
	store.SeedTask(Scope, TaskRow{ID: 2, Status: StatusDone, Driver: "d", Model: "m"})
	store.SeedTask("ai", TaskRow{ID: 4, Status: StatusDone, Driver: "d", Model: "m"})

	// Pending suggestions are orphaned by delete; accepted are audit records.
	sugPending1 := store.SeedSuggestion(1, suggestionStatusPending)
	sugAccepted1 := store.SeedSuggestion(1, 1) // accepted
	sugPending2 := store.SeedSuggestion(2, suggestionStatusPending)
	sugPendingOther := store.SeedSuggestion(4, suggestionStatusPending) // on out-of-scope task

	res, err := svc.Delete(context.Background(), []int64{1, 2, 4})
	if err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if res.Deleted != 2 || res.SuggestionsDeleted != 2 {
		t.Fatalf("result = %+v, want deleted=2 suggestions_deleted=2", res)
	}
	if store.TaskExists(1) || store.TaskExists(2) {
		t.Fatal("owned tasks must be deleted")
	}
	if !store.TaskExists(4) {
		t.Fatal("out-of-scope task must be kept")
	}
	if store.SuggestionExists(sugPending1) || store.SuggestionExists(sugPending2) {
		t.Fatal("pending suggestions on owned tasks must be deleted")
	}
	if !store.SuggestionExists(sugAccepted1) || !store.SuggestionExists(sugPendingOther) {
		t.Fatal("accepted suggestion and out-of-scope pending suggestion must be kept")
	}
}

func TestDeleteSanitizesIDs(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	store.SeedTask(Scope, TaskRow{ID: 1, Status: StatusDone, Driver: "d", Model: "m"})

	// Duplicates and non-positive ids are dropped before the store is touched.
	res, err := svc.Delete(context.Background(), []int64{0, -3, 1, 1})
	if err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if res.Deleted != 1 {
		t.Fatalf("deleted = %d, want 1", res.Deleted)
	}
	if store.TaskExists(1) {
		t.Fatal("task 1 must be deleted")
	}
}

func TestDeleteEmptyIDs(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	store.SeedTask(Scope, TaskRow{ID: 1, Status: StatusDone, Driver: "d", Model: "m"})

	for _, ids := range [][]int64{nil, {}, {0, -1}} {
		res, err := svc.Delete(context.Background(), ids)
		if err != nil {
			t.Fatalf("Delete(%v) error = %v", ids, err)
		}
		if res.Deleted != 0 || res.SuggestionsDeleted != 0 {
			t.Fatalf("Delete(%v) = %+v, want zero result", ids, res)
		}
	}
	if !store.TaskExists(1) {
		t.Fatal("task must not be deleted by an empty id set")
	}
}

func TestDeleteNothingOwned(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	store.SeedTask("ai", TaskRow{ID: 1, Status: StatusDone, Driver: "d", Model: "m"})

	res, err := svc.Delete(context.Background(), []int64{1})
	if err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if res.Deleted != 0 {
		t.Fatalf("deleted = %d, want 0 (not an ai_content task)", res.Deleted)
	}
	if !store.TaskExists(1) {
		t.Fatal("out-of-scope task must be kept")
	}
}

func TestDeleteConcurrentSameIDs(t *testing.T) {
	store := NewMemoryStore()
	svc := NewBoard(store)
	store.SeedTask(Scope, TaskRow{ID: 1, Status: StatusDone, Driver: "d", Model: "m"})
	store.SeedTask(Scope, TaskRow{ID: 2, Status: StatusDone, Driver: "d", Model: "m"})
	store.SeedSuggestion(1, suggestionStatusPending)
	store.SeedSuggestion(2, suggestionStatusPending)

	const n = 8
	resCh := make(chan DeleteResult, n)
	errCh := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			res, err := svc.Delete(context.Background(), []int64{1, 2})
			resCh <- res
			errCh <- err
		}()
	}
	deleted, suggestions := 0, 0
	for i := 0; i < n; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		res := <-resCh
		deleted += res.Deleted
		suggestions += res.SuggestionsDeleted
	}
	// Exactly one worker wins each task; the serialized delete never double-deletes.
	if deleted != 2 || suggestions != 2 {
		t.Fatalf("aggregate deleted=%d suggestions=%d, want 2/2", deleted, suggestions)
	}
	if store.TaskExists(1) || store.TaskExists(2) {
		t.Fatal("tasks must be fully deleted after concurrent deletes")
	}
}
