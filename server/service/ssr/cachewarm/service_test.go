package cachewarm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// testNow is a fixed clock so formatted timestamps are deterministic.
var testNow = time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC)

func newSvc(t *testing.T, enabled bool) (*Service, *MemoryStore, *RecordingQueue) {
	t.Helper()
	store := NewMemoryStore()
	queue := NewRecordingQueue()
	svc := New(store, queue, StaticEnabledProvider(enabled))
	svc.now = func() time.Time { return testNow }
	return svc, store, queue
}

func mustSeed(t *testing.T, store *MemoryStore, row Task) Task {
	t.Helper()
	return store.SeedTask(row)
}

func int64Ptr(v int64) *int64 { return &v }

// --- V15118: POST /admin/page-cache/warm (register) ---

func TestRegisterValidEnqueuesOneWarmJob(t *testing.T) {
	svc, store, queue := newSvc(t, true)
	ctx := context.Background()

	view, err := svc.Register(ctx, RegisterInput{
		URLs:         []string{"/vod/1.html", "/vod/2.html"},
		ForceRefresh: true,
		AdminID:      int64Ptr(7),
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if view.ID != 1 || view.Status != "queued" {
		t.Fatalf("view = %+v, want id=1 status=queued", view)
	}
	if view.TotalPlanned == nil || *view.TotalPlanned != 2 {
		t.Fatalf("total_planned = %v, want 2", view.TotalPlanned)
	}
	if !view.ForceRefresh {
		t.Fatalf("force_refresh = false, want true (stored from task source)")
	}
	if view.CreatedAt != "2026-12-16 10:30:00" {
		t.Fatalf("created_at = %q, want formatted fixed now", view.CreatedAt)
	}

	pushes := queue.Pushes()
	if len(pushes) != 1 {
		t.Fatalf("enqueue count = %d, want 1", len(pushes))
	}
	if pushes[0].Queue != QueueName {
		t.Fatalf("queue = %q, want %q", pushes[0].Queue, QueueName)
	}
	var payload WarmPayload
	if err := json.Unmarshal(pushes[0].Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.TaskID != 1 {
		t.Fatalf("payload task_id = %d, want 1", payload.TaskID)
	}

	rows := store.Tasks()
	if len(rows) != 1 || rows[0].Status != StatusQueued || rows[0].RequestedBy == nil || *rows[0].RequestedBy != 7 {
		t.Fatalf("stored rows = %+v, want one queued row with admin_id 7", rows)
	}
}

func TestRegisterDeduplicatesURLs(t *testing.T) {
	svc, store, queue := newSvc(t, true)
	ctx := context.Background()

	view, err := svc.Register(ctx, RegisterInput{
		URLs: []string{"/vod/1.html", "/vod/2.html", "/vod/1.html", " /vod/2.html "},
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	// Duplicates (including the whitespace-wrapped one) collapse to 2 unique
	// URLs: the worker never warms the same URL twice (去重不双跑).
	if view.TotalPlanned == nil || *view.TotalPlanned != 2 {
		t.Fatalf("total_planned = %v, want 2 (deduped)", view.TotalPlanned)
	}
	if len(view.URLs) != 2 || view.URLs[0] != "/vod/1.html" || view.URLs[1] != "/vod/2.html" {
		t.Fatalf("urls = %v, want [/vod/1.html /vod/2.html] in first-occurrence order", view.URLs)
	}
	if store.TaskCount() != 1 || queue.Count() != 1 {
		t.Fatalf("rows=%d enqueues=%d, want 1/1 (one task, one job)", store.TaskCount(), queue.Count())
	}
}

func TestRegisterStaticDisabledIs403(t *testing.T) {
	svc, store, queue := newSvc(t, false)
	ctx := context.Background()

	_, err := svc.Register(ctx, RegisterInput{URLs: []string{"/vod/1.html"}})
	if !errors.Is(err, ErrStaticDisabled) {
		t.Fatalf("err = %v, want ErrStaticDisabled", err)
	}
	if Code(err) != CodeStaticDisabled {
		t.Fatalf("code = %q, want static_disabled", Code(err))
	}
	if store.TaskCount() != 0 || queue.Count() != 0 {
		t.Fatalf("disabled register had side effects: rows=%d enqueues=%d", store.TaskCount(), queue.Count())
	}
}

func TestRegisterAlreadyRunningIs422(t *testing.T) {
	svc, store, queue := newSvc(t, true)
	ctx := context.Background()

	if _, err := svc.Register(ctx, RegisterInput{URLs: []string{"/vod/1.html"}}); err != nil {
		t.Fatalf("first register: %v", err)
	}
	before := store.TaskCount()

	_, err := svc.Register(ctx, RegisterInput{URLs: []string{"/vod/2.html"}})
	if !errors.Is(err, ErrStaticWarmAlreadyRunning) {
		t.Fatalf("second err = %v, want ErrStaticWarmAlreadyRunning", err)
	}
	if Code(err) != CodeStaticWarmAlreadyRunning {
		t.Fatalf("code = %q, want static_warm_already_running", Code(err))
	}
	if store.TaskCount() != before || queue.Count() != 1 {
		t.Fatalf("rejected register had side effects: rows=%d enqueues=%d", store.TaskCount(), queue.Count())
	}
}

func TestRegisterForceRefreshIsTaskOnlyInput(t *testing.T) {
	svc, store, _ := newSvc(t, true)
	ctx := context.Background()

	// true and false both round-trip through detail; the flag is a task-source
	// input the D16 worker reads from the row.
	if _, err := svc.Register(ctx, RegisterInput{URLs: []string{"/a"}, ForceRefresh: true}); err != nil {
		t.Fatalf("register force=true: %v", err)
	}
	// Release the lock so a second register can run (test-only stand-in for the
	// worker completing).
	store.running = false
	store.currentTaskID = nil

	if _, err := svc.Register(ctx, RegisterInput{URLs: []string{"/b"}, ForceRefresh: false}); err != nil {
		t.Fatalf("register force=false: %v", err)
	}

	rows := store.Tasks()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	byID := map[int64]Task{rows[0].ID: rows[0], rows[1].ID: rows[1]}
	if !byID[1].ForceRefresh || byID[2].ForceRefresh {
		t.Fatalf("force_refresh rows = %+v, want task1=true task2=false", rows)
	}
}

func TestRegisterEnqueueFailureFailClosed(t *testing.T) {
	svc, store, queue := newSvc(t, true)
	queue.SetError(errors.New("queue down"))
	ctx := context.Background()

	_, err := svc.Register(ctx, RegisterInput{URLs: []string{"/vod/1.html"}})
	if !errors.Is(err, ErrEnqueueFailed) {
		t.Fatalf("err = %v, want ErrEnqueueFailed", err)
	}
	if Code(err) != CodeEnqueueFailed {
		t.Fatalf("code = %q, want static_warm_enqueue_failed", Code(err))
	}
	// Fail-closed: the row exists but is marked failed, and the lock is
	// released so the single-run protection is not stuck.
	rows := store.Tasks()
	if len(rows) != 1 || rows[0].Status != StatusFailed || rows[0].ErrorMessage == nil {
		t.Fatalf("rows = %+v, want one failed row with an error message", rows)
	}
	if store.IsRunning() {
		t.Fatalf("lock still running after fail-closed enqueue failure")
	}

	// A follow-up register (queue healthy again) must succeed — the lock was
	// released.
	queue.SetError(nil)
	if _, err := svc.Register(ctx, RegisterInput{URLs: []string{"/vod/2.html"}}); err != nil {
		t.Fatalf("register after lock release: %v", err)
	}
}

func TestRegisterNilQueueFailClosed(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store, nil, StaticEnabledProvider(true))
	svc.now = func() time.Time { return testNow }
	ctx := context.Background()

	_, err := svc.Register(ctx, RegisterInput{URLs: []string{"/vod/1.html"}})
	if !errors.Is(err, ErrEnqueueFailed) {
		t.Fatalf("err = %v, want ErrEnqueueFailed (missing queue boundary)", err)
	}
	if Code(err) != CodeEnqueueFailed {
		t.Fatalf("code = %q, want static_warm_enqueue_failed", Code(err))
	}
	rows := store.Tasks()
	if len(rows) != 1 || rows[0].Status != StatusFailed {
		t.Fatalf("rows = %+v, want one failed row (no fake success)", rows)
	}
	if store.IsRunning() {
		t.Fatalf("lock still running after nil-queue fail-closed")
	}
}

func TestRegisterInvalidInput(t *testing.T) {
	svc, store, queue := newSvc(t, true)
	ctx := context.Background()

	over := make([]string, MaxURLs+1)
	for i := range over {
		over[i] = fmt.Sprintf("/v/%d", i)
	}
	long := string(make([]rune, MaxURLLength+1))

	for _, c := range []struct {
		name string
		in   RegisterInput
	}{
		{"empty urls", RegisterInput{URLs: nil}},
		{"empty item", RegisterInput{URLs: []string{"/a", "   "}}},
		{"too many urls", RegisterInput{URLs: over}},
		{"over-long item", RegisterInput{URLs: []string{long}}},
		{"control char", RegisterInput{URLs: []string{"/a\nb"}}},
	} {
		_, err := svc.Register(ctx, c.in)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("%s err = %v, want ErrValidationFailed", c.name, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("%s code = %q, want validation_failed", c.name, Code(err))
		}
	}
	if store.TaskCount() != 0 || queue.Count() != 0 {
		t.Fatalf("invalid registers wrote rows/enqueued: rows=%d enqueues=%d", store.TaskCount(), queue.Count())
	}
}

func TestRegisterConcurrentSingleRun(t *testing.T) {
	svc, store, queue := newSvc(t, true)
	ctx := context.Background()

	const n = 8
	var wg sync.WaitGroup
	results := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.Register(ctx, RegisterInput{URLs: []string{fmt.Sprintf("/vod/%d.html", i)}})
			results[i] = err
		}(i)
	}
	wg.Wait()

	ok, running := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrStaticWarmAlreadyRunning):
			running++
		default:
			t.Fatalf("unexpected err: %v", err)
		}
	}
	if ok != 1 || running != n-1 {
		t.Fatalf("ok=%d running=%d, want exactly 1 ok and %d already_running", ok, running, n-1)
	}
	if store.TaskCount() != 1 || queue.Count() != 1 {
		t.Fatalf("rows=%d enqueues=%d, want exactly 1/1 (single run, no double)", store.TaskCount(), queue.Count())
	}
}

// --- V15253: GET /admin/page-cache/warms/{id} (detail + progress) ---

func TestDetailProgressReadable(t *testing.T) {
	svc, store, _ := newSvc(t, true)
	ctx := context.Background()

	planned := 10
	started := testNow.Add(time.Minute)
	seeded := mustSeed(t, store, Task{
		Status:       StatusRunning,
		URLs:         []string{"/vod/1.html", "/vod/2.html"},
		ForceRefresh: false,
		TotalPlanned: &planned,
		SuccessCount: 4,
		FailedCount:  1,
		CreatedAt:    testNow,
		StartedAt:    &started,
	})

	view, err := svc.Detail(ctx, seeded.ID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if view.Status != "running" || view.TotalPlanned == nil || *view.TotalPlanned != 10 {
		t.Fatalf("detail = %+v, want status=running total_planned=10", view)
	}
	if view.SuccessCount != 4 || view.FailedCount != 1 {
		t.Fatalf("progress = %d/%d, want 4/1", view.SuccessCount, view.FailedCount)
	}
	if view.StartedAt == nil || *view.StartedAt != "2026-12-16 10:31:00" {
		t.Fatalf("started_at = %v, want formatted", view.StartedAt)
	}
}

func TestDetailNotFound(t *testing.T) {
	svc, _, _ := newSvc(t, true)
	ctx := context.Background()

	if _, err := svc.Detail(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Detail(ctx, 9999); Code(err) != CodeNotFound {
		t.Fatalf("code = %q, want not_found", Code(err))
	}
}

// --- V15211: GET /admin/page-cache/warms (list + pagination) ---

func TestListPagination(t *testing.T) {
	svc, store, _ := newSvc(t, true)
	ctx := context.Background()

	mustSeed(t, store, Task{Status: StatusQueued, URLs: []string{"/a"}, CreatedAt: testNow})
	mustSeed(t, store, Task{Status: StatusFailed, URLs: []string{"/b"}, CreatedAt: testNow})
	mustSeed(t, store, Task{Status: StatusDone, URLs: []string{"/c"}, CreatedAt: testNow})

	res, err := svc.List(ctx, ListInput{Page: 1, PerPage: 2})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if res.Total != 3 || len(res.Items) != 2 {
		t.Fatalf("total=%d items=%d, want 3/2", res.Total, len(res.Items))
	}
	if res.Items[0].ID != 3 || res.Items[1].ID != 2 {
		t.Fatalf("order ids = [%d %d], want [3 2] (id desc)", res.Items[0].ID, res.Items[1].ID)
	}

	// Second page.
	res, err = svc.List(ctx, ListInput{Page: 2, PerPage: 2})
	if err != nil {
		t.Fatalf("list page 2: %v", err)
	}
	if res.Total != 3 || len(res.Items) != 1 || res.Items[0].ID != 1 {
		t.Fatalf("page 2 total=%d items=%+v, want total=3 one item id=1", res.Total, res.Items)
	}

	// Out-of-range page returns empty items but the correct total.
	res, err = svc.List(ctx, ListInput{Page: 9, PerPage: 2})
	if err != nil || res.Total != 3 || len(res.Items) != 0 {
		t.Fatalf("out-of-range page = (%+v, %v), want empty items total=3", res, err)
	}
}

func TestListValidation(t *testing.T) {
	svc, _, _ := newSvc(t, true)
	ctx := context.Background()

	for _, c := range []struct {
		name string
		in   ListInput
	}{
		{"per_page negative", ListInput{PerPage: -1}},
		{"per_page over", ListInput{PerPage: 101}},
		{"page over", ListInput{Page: pageMax + 1, PerPage: 20}},
	} {
		if _, err := svc.List(ctx, c.in); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("%s err = %v, want ErrValidationFailed", c.name, err)
		}
	}
}

func TestCodeMapping(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{
		{ErrStaticDisabled, CodeStaticDisabled},
		{ErrStaticWarmAlreadyRunning, CodeStaticWarmAlreadyRunning},
		{ErrValidationFailed, CodeValidationFailed},
		{ErrNotFound, CodeNotFound},
		{ErrEnqueueFailed, CodeEnqueueFailed},
		{fmt.Errorf("wrapped: %w", ErrEnqueueFailed), CodeEnqueueFailed},
		{errors.New("other"), ""},
	} {
		if got := Code(c.err); got != c.code {
			t.Fatalf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
	}
}

func TestStatusLabelRoundTrip(t *testing.T) {
	for _, c := range []struct {
		s     Status
		label string
	}{
		{StatusQueued, "queued"},
		{StatusRunning, "running"},
		{StatusDone, "done"},
		{StatusFailed, "failed"},
	} {
		if got := c.s.Label(); got != c.label {
			t.Fatalf("Label(%d) = %q, want %q", c.s, got, c.label)
		}
		parsed, ok := ParseStatusLabel(c.label)
		if !ok || parsed != c.s {
			t.Fatalf("ParseStatusLabel(%q) = (%d, %v), want (%d, true)", c.label, parsed, ok, c.s)
		}
	}
	if _, ok := ParseStatusLabel("bogus"); ok {
		t.Fatalf("ParseStatusLabel(bogus) ok=true, want false")
	}
	if Status(99).Label() != "unknown" {
		t.Fatalf("Label(99) = %q, want unknown", Status(99).Label())
	}
}
