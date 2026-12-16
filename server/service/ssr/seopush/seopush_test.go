package seopush

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// testNow is a fixed clock so quota windows and formatted timestamps are
// deterministic. It is 2026-12-16 10:30:00 UTC; the calendar-day window is
// [2026-12-16T00:00:00Z, 2026-12-17T00:00:00Z).
var testNow = time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC)

func newSvc(t *testing.T, quota int) (*Service, *MemoryStore, *RecordingQueue) {
	t.Helper()
	store := NewMemoryStore()
	queue := NewRecordingQueue()
	svc := New(store, queue, StaticQuota(quota), nil, nil, nil)
	svc.now = func() time.Time { return testNow }
	return svc, store, queue
}

func mustSeed(t *testing.T, store *MemoryStore, row Task) Task {
	t.Helper()
	return store.SeedTask(row)
}

// --- V42455: POST /admin/seo-push (single register) ---

func TestRegisterValidEnqueuesOnePushJob(t *testing.T) {
	svc, store, queue := newSvc(t, 100)
	ctx := context.Background()

	view, err := svc.Register(ctx, RegisterInput{Endpoint: EndpointBaidu, URL: "https://a.example/vod/1.html"}, int64Ptr(7))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if view.ID != 1 || view.Status != "queued" || view.Endpoint != EndpointBaidu || view.URL != "https://a.example/vod/1.html" {
		t.Fatalf("view = %+v, want id=1 status=queued endpoint=baidu url kept", view)
	}
	if view.Domain != "a.example" {
		t.Fatalf("domain = %q, want a.example", view.Domain)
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
	var payload PushPayload
	if err := json.Unmarshal(pushes[0].Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.TaskID != 1 {
		t.Fatalf("payload task_id = %d, want 1", payload.TaskID)
	}

	rows := store.Tasks()
	if len(rows) != 1 || rows[0].Status != StatusQueued || rows[0].AdminID == nil || *rows[0].AdminID != 7 {
		t.Fatalf("stored rows = %+v, want one queued row with admin_id 7", rows)
	}
}

func TestRegisterInvalidEndpointAndURL(t *testing.T) {
	svc, store, queue := newSvc(t, 100)
	ctx := context.Background()

	for _, c := range []struct {
		name string
		in   RegisterInput
	}{
		{"unregistered endpoint", RegisterInput{Endpoint: "google", URL: "https://a.example/x"}},
		{"empty url", RegisterInput{Endpoint: EndpointBaidu, URL: ""}},
		{"ftp scheme", RegisterInput{Endpoint: EndpointBaidu, URL: "ftp://a.example/x"}},
		{"whitespace in url", RegisterInput{Endpoint: EndpointBaidu, URL: "https://a.example/x y"}},
		{"no host", RegisterInput{Endpoint: EndpointBaidu, URL: "https:///path"}},
	} {
		_, err := svc.Register(ctx, c.in, nil)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("%s err = %v, want ErrValidationFailed", c.name, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("%s code = %q, want validation_failed", c.name, Code(err))
		}
	}
	if store.TaskCount() != 0 {
		t.Fatalf("invalid registers wrote %d rows, want 0", store.TaskCount())
	}
	if queue.Count() != 0 {
		t.Fatalf("invalid registers enqueued %d jobs, want 0", queue.Count())
	}
}

func TestRegisterQuotaExhaustedIs429(t *testing.T) {
	svc, store, queue := newSvc(t, 2)
	ctx := context.Background()

	// Fill the quota with two same-domain rows today.
	mustSeed(t, store, Task{Endpoint: EndpointBaidu, URL: "https://a.example/1", Domain: "a.example", Status: StatusQueued, CreatedAt: testNow, UpdatedAt: testNow})
	mustSeed(t, store, Task{Endpoint: EndpointBaidu, URL: "https://a.example/2", Domain: "a.example", Status: StatusQueued, CreatedAt: testNow, UpdatedAt: testNow})

	before := store.TaskCount()
	_, err := svc.Register(ctx, RegisterInput{Endpoint: EndpointBaidu, URL: "https://a.example/3"}, nil)
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("err = %v, want ErrTooManyRequests", err)
	}
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("code = %q, want too_many_requests", Code(err))
	}
	var qee *QuotaExhaustedError
	if !errors.As(err, &qee) {
		t.Fatalf("err = %v does not carry RetryAfter", err)
	}
	wantRetry := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC).Sub(testNow)
	if qee.RetryAfter != wantRetry {
		t.Fatalf("retry_after = %v, want %v", qee.RetryAfter, wantRetry)
	}
	if store.TaskCount() != before {
		t.Fatalf("quota-exhausted register wrote a row: %d -> %d", before, store.TaskCount())
	}
	if queue.Count() != 0 {
		t.Fatalf("quota-exhausted register enqueued %d jobs, want 0", queue.Count())
	}
}

func TestRegisterQuotaIsPerDomain(t *testing.T) {
	svc, store, _ := newSvc(t, 1)
	ctx := context.Background()

	// a.example already at quota.
	mustSeed(t, store, Task{Endpoint: EndpointBaidu, URL: "https://a.example/1", Domain: "a.example", Status: StatusQueued, CreatedAt: testNow, UpdatedAt: testNow})

	// b.example still has quota (per-domain dimension, v11 18W-5).
	if _, err := svc.Register(ctx, RegisterInput{Endpoint: EndpointBaidu, URL: "https://b.example/1"}, nil); err != nil {
		t.Fatalf("b.example register: %v", err)
	}
	// a.example is exhausted.
	if _, err := svc.Register(ctx, RegisterInput{Endpoint: EndpointBaidu, URL: "https://a.example/2"}, nil); !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("a.example err = %v, want too_many_requests", err)
	}
}

func TestRegisterEnqueueFailureKeepsQueuedRow(t *testing.T) {
	svc, store, queue := newSvc(t, 100)
	queue.SetError(errors.New("queue down"))
	ctx := context.Background()

	_, err := svc.Register(ctx, RegisterInput{Endpoint: EndpointBaidu, URL: "https://a.example/x"}, nil)
	if err == nil {
		t.Fatalf("expected enqueue error to propagate")
	}
	// The row is committed (v11 queue push happens after the transaction
	// commit); it stays queued for a later at-least-once pickup.
	if store.TaskCount() != 1 {
		t.Fatalf("rows = %d, want 1 queued row left committed", store.TaskCount())
	}
}

func TestRegisterConcurrentQuotaNeverOverCommits(t *testing.T) {
	svc, store, queue := newSvc(t, 1)
	ctx := context.Background()

	const n = 8
	var wg sync.WaitGroup
	results := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.Register(ctx, RegisterInput{Endpoint: EndpointBaidu, URL: fmt.Sprintf("https://a.example/vod/%d", i)}, nil)
			results[i] = err
		}(i)
	}
	wg.Wait()

	ok, exhausted := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrTooManyRequests):
			exhausted++
		default:
			t.Fatalf("unexpected err: %v", err)
		}
	}
	if ok != 1 || exhausted != n-1 {
		t.Fatalf("ok=%d exhausted=%d, want exactly 1 ok and %d exhausted", ok, exhausted, n-1)
	}
	if store.TaskCount() != 1 {
		t.Fatalf("rows = %d, want exactly 1 (quota never over-committed)", store.TaskCount())
	}
	if queue.Count() != 1 {
		t.Fatalf("enqueue count = %d, want 1", queue.Count())
	}
}

// --- V42595: GET /admin/seo-push/{id} (detail by id) ---

func TestDetailByIDAndNotFound(t *testing.T) {
	svc, store, _ := newSvc(t, 100)
	ctx := context.Background()

	seeded := mustSeed(t, store, Task{Endpoint: EndpointBing, URL: "https://a.example/x", Domain: "a.example", Status: StatusDone, CreatedAt: testNow, UpdatedAt: testNow})

	view, err := svc.Detail(ctx, seeded.ID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if view.ID != seeded.ID || view.Status != "done" {
		t.Fatalf("detail view = %+v, want id=%d status=done", view, seeded.ID)
	}

	if _, err := svc.Detail(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing detail err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Detail(ctx, 9999); Code(err) != CodeNotFound {
		t.Fatalf("missing detail code = %q, want not_found", Code(err))
	}
}

// --- V42530: GET /admin/seo-push (list + quota) ---

func TestListPaginationFiltersAndQuota(t *testing.T) {
	svc, store, _ := newSvc(t, 10)
	ctx := context.Background()

	mustSeed(t, store, Task{Endpoint: EndpointBaidu, URL: "https://a.example/1", Domain: "a.example", Status: StatusQueued, CreatedAt: testNow, UpdatedAt: testNow})
	mustSeed(t, store, Task{Endpoint: EndpointBing, URL: "https://a.example/2", Domain: "a.example", Status: StatusFailed, CreatedAt: testNow, UpdatedAt: testNow})
	mustSeed(t, store, Task{Endpoint: EndpointBaidu, URL: "https://a.example/3", Domain: "a.example", Status: StatusQueued, CreatedAt: testNow.Add(-48 * time.Hour), UpdatedAt: testNow.Add(-48 * time.Hour)})

	res, err := svc.List(ctx, ListInput{Page: 1, PerPage: 2})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if res.Total != 3 || len(res.Items) != 2 {
		t.Fatalf("total=%d items=%d, want total=3 items=2", res.Total, len(res.Items))
	}
	// id desc: 3, 2.
	if res.Items[0].ID != 3 || res.Items[1].ID != 2 {
		t.Fatalf("order ids = [%d %d], want [3 2]", res.Items[0].ID, res.Items[1].ID)
	}
	// Only 2 of the 3 rows are today (the third is 48h old).
	if res.Quota.DailyQuota != 10 || res.Quota.UsedToday != 2 || res.Quota.Remaining != 8 {
		t.Fatalf("quota = %+v, want daily=10 used=2 remaining=8", res.Quota)
	}

	// status filter.
	res, err = svc.List(ctx, ListInput{Page: 1, PerPage: 20, Status: "failed"})
	if err != nil {
		t.Fatalf("list failed filter: %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 || res.Items[0].Endpoint != EndpointBing {
		t.Fatalf("failed filter total=%d items=%+v, want 1 bing row", res.Total, res.Items)
	}

	// endpoint filter.
	res, err = svc.List(ctx, ListInput{Page: 1, PerPage: 20, Endpoint: EndpointBaidu})
	if err != nil {
		t.Fatalf("list endpoint filter: %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("baidu filter total=%d, want 2", res.Total)
	}
}

func TestListValidation(t *testing.T) {
	svc, _, _ := newSvc(t, 10)
	ctx := context.Background()

	for _, c := range []struct {
		name string
		in   ListInput
	}{
		{"bad status", ListInput{Status: "running"}},
		{"bad endpoint", ListInput{Endpoint: "google"}},
		{"per_page negative", ListInput{PerPage: -1}},
		{"per_page over", ListInput{PerPage: 101}},
		{"page over", ListInput{Page: pageMax + 1, PerPage: 20}},
	} {
		if _, err := svc.List(ctx, c.in); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("%s err = %v, want ErrValidationFailed", c.name, err)
		}
	}
}

// --- V42629: POST /admin/seo-push/batch ---

type fakeTargets struct {
	targets []Target
	err     error
}

func (f *fakeTargets) Resolve(context.Context) ([]Target, error) { return f.targets, f.err }

type fakeContent struct {
	rows []ContentRow
	err  error
}

func (f *fakeContent) List(context.Context, string, ContentListOptions) ([]ContentRow, error) {
	return f.rows, f.err
}

type fakeURLs struct {
	fn func(scheme, domain, module string, row ContentRow) (string, error)
}

func (f *fakeURLs) Build(_ context.Context, scheme, domain, module string, row ContentRow) (string, error) {
	return f.fn(scheme, domain, module, row)
}

func defaultURLs() *fakeURLs {
	return &fakeURLs{fn: func(scheme, domain, _ string, row ContentRow) (string, error) {
		return fmt.Sprintf("%s://%s/vod/%d.html", scheme, domain, row.ID), nil
	}}
}

func newBatchSvc(t *testing.T, quota int, targets []Target, rows []ContentRow, urls *fakeURLs) (*Service, *MemoryStore, *RecordingQueue) {
	t.Helper()
	store := NewMemoryStore()
	queue := NewRecordingQueue()
	if urls == nil {
		urls = defaultURLs()
	}
	svc := New(store, queue, StaticQuota(quota), &fakeTargets{targets: targets}, &fakeContent{rows: rows}, urls)
	svc.now = func() time.Time { return testNow }
	return svc, store, queue
}

func contentIDs(n int) []ContentRow {
	rows := make([]ContentRow, n)
	for i := range rows {
		rows[i] = ContentRow{ID: int64(i + 1)}
	}
	return rows
}

func TestBatchOverQuotaSkippedNotError(t *testing.T) {
	targets := []Target{{SiteID: nil, Domain: "main.example", Scheme: "https"}}
	svc, store, queue := newBatchSvc(t, 2, targets, contentIDs(5), nil)
	ctx := context.Background()

	res, err := svc.RegisterBatch(ctx, BatchInput{Endpoint: EndpointBaidu, Module: "vod", Scope: "all"}, nil)
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if res.Accepted != 2 || res.Skipped != 3 {
		t.Fatalf("accepted=%d skipped=%d, want accepted=2 skipped=3", res.Accepted, res.Skipped)
	}
	if res.QuotaLeft != 0 {
		t.Fatalf("quota_left = %d, want 0", res.QuotaLeft)
	}
	if len(res.Sites) != 1 || res.Sites[0].Accepted != 2 || res.Sites[0].Skipped != 3 {
		t.Fatalf("sites = %+v, want one site accepted=2 skipped=3", res.Sites)
	}
	if res.NextPage != nil {
		t.Fatalf("next_page = %v, want nil (all_pages not set)", res.NextPage)
	}
	if store.TaskCount() != 2 {
		t.Fatalf("rows = %d, want 2", store.TaskCount())
	}
	if queue.Count() != 2 {
		t.Fatalf("enqueue count = %d, want 2 (one per accepted task)", queue.Count())
	}
}

func TestBatchInvalidInput(t *testing.T) {
	targets := []Target{{SiteID: nil, Domain: "main.example", Scheme: "https"}}
	ctx := context.Background()

	for _, c := range []struct {
		name string
		in   BatchInput
	}{
		{"bad endpoint", BatchInput{Endpoint: "google", Module: "vod"}},
		{"bad module", BatchInput{Endpoint: EndpointBaidu, Module: "live"}},
		{"bad scope", BatchInput{Endpoint: EndpointBaidu, Module: "vod", Scope: "yesterday"}},
		{"empty ids", BatchInput{Endpoint: EndpointBaidu, Module: "vod", IDs: []int64{}}},
		{"ids too many", BatchInput{Endpoint: EndpointBaidu, Module: "vod", IDs: make([]int64, BatchMaxIDs+1)}},
		{"id < 1", BatchInput{Endpoint: EndpointBaidu, Module: "vod", IDs: []int64{0}}},
		{"limit 0", BatchInput{Endpoint: EndpointBaidu, Module: "vod", Limit: -1}},
		{"limit over", BatchInput{Endpoint: EndpointBaidu, Module: "vod", Limit: BatchMaxLimit + 1}},
	} {
		svc, store, queue := newBatchSvc(t, 10, targets, contentIDs(1), nil)
		if _, err := svc.RegisterBatch(ctx, c.in, nil); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("%s err = %v, want ErrValidationFailed", c.name, err)
		}
		if store.TaskCount() != 0 || queue.Count() != 0 {
			t.Fatalf("%s wrote rows/enqueued despite invalid input", c.name)
		}
	}
}

func TestBatchNoTargetsIsValidationFailed(t *testing.T) {
	svc, _, _ := newBatchSvc(t, 10, nil, contentIDs(3), nil)
	ctx := context.Background()
	if _, err := svc.RegisterBatch(ctx, BatchInput{Endpoint: EndpointBaidu, Module: "vod"}, nil); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("empty targets err = %v, want ErrValidationFailed", err)
	}
}

func TestBatchInvalidURLCountedSkipped(t *testing.T) {
	targets := []Target{{SiteID: nil, Domain: "main.example", Scheme: "https"}}
	// Two of three URLs are invalid (ftp and empty) → both skipped without
	// occupying quota.
	urls := &fakeURLs{fn: func(scheme, domain, _ string, row ContentRow) (string, error) {
		switch row.ID {
		case 1:
			return "ftp://" + domain + "/vod/1", nil
		case 2:
			return "", nil
		default:
			return fmt.Sprintf("%s://%s/vod/%d.html", scheme, domain, row.ID), nil
		}
	}}
	svc, store, _ := newBatchSvc(t, 10, targets, contentIDs(3), urls)
	ctx := context.Background()

	res, err := svc.RegisterBatch(ctx, BatchInput{Endpoint: EndpointBaidu, Module: "vod"}, nil)
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if res.Accepted != 1 || res.Skipped != 2 {
		t.Fatalf("accepted=%d skipped=%d, want accepted=1 skipped=2", res.Accepted, res.Skipped)
	}
	if store.TaskCount() != 1 {
		t.Fatalf("rows = %d, want 1", store.TaskCount())
	}
}

func TestBatchAllPagesRelay(t *testing.T) {
	targets := []Target{{SiteID: nil, Domain: "main.example", Scheme: "https"}}
	svc, _, queue := newBatchSvc(t, 100, targets, contentIDs(2), nil)
	ctx := context.Background()

	res, err := svc.RegisterBatch(ctx, BatchInput{Endpoint: EndpointBaidu, Module: "vod", Scope: "all", Limit: 2, AllPages: true}, nil)
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if res.NextPage == nil || *res.NextPage != 2 {
		t.Fatalf("next_page = %v, want 2", res.NextPage)
	}
	// 2 task pushes + 1 batch-page relay.
	if queue.Count() != 3 {
		t.Fatalf("enqueue count = %d, want 3", queue.Count())
	}
	var relay BatchPagePayload
	if err := json.Unmarshal(queue.Pushes()[2].Payload, &relay); err != nil {
		t.Fatalf("unmarshal relay: %v", err)
	}
	if relay.Batch.Page != 2 || !relay.Batch.AllPages || relay.Batch.Module != "vod" {
		t.Fatalf("relay batch = %+v, want page=2 all_pages module=vod", relay.Batch)
	}
}

func TestBatchEmptyRowsReturnsQuotaLeft(t *testing.T) {
	targets := []Target{{SiteID: nil, Domain: "main.example", Scheme: "https"}}
	svc, store, queue := newBatchSvc(t, 5, targets, nil, nil)
	ctx := context.Background()

	// One today row already used for this domain.
	mustSeed(t, store, Task{Endpoint: EndpointBaidu, URL: "https://main.example/x", Domain: "main.example", Status: StatusQueued, CreatedAt: testNow, UpdatedAt: testNow})

	res, err := svc.RegisterBatch(ctx, BatchInput{Endpoint: EndpointBaidu, Module: "vod"}, nil)
	if err != nil {
		t.Fatalf("batch empty rows: %v", err)
	}
	if res.Accepted != 0 || res.Skipped != 0 {
		t.Fatalf("accepted=%d skipped=%d, want 0/0", res.Accepted, res.Skipped)
	}
	if res.QuotaLeft != 4 || len(res.Sites) != 1 || res.Sites[0].QuotaLeft != 4 {
		t.Fatalf("quota_left = %d sites = %+v, want 4", res.QuotaLeft, res.Sites)
	}
	if queue.Count() != 0 {
		t.Fatalf("empty-rows batch enqueued %d jobs, want 0", queue.Count())
	}
}

// --- misc ---

func TestValidPushURL(t *testing.T) {
	for _, c := range []struct {
		url string
		ok  bool
	}{
		{"https://a.example/vod/1.html", true},
		{"http://a.example/x", true},
		{"HTTPS://A.Example/x", true}, // scheme regex is case-insensitive (v11 /Di)
		{"ftp://a.example/x", false},
		{"https://a.example/x y", false},
		{"", false},
		{"https:///no-host", false},
	} {
		got := validPushURL(c.url)
		if got != c.ok {
			t.Fatalf("validPushURL(%q) = %v, want %v", c.url, got, c.ok)
		}
	}
}

func TestPushDomainNormalization(t *testing.T) {
	if got := pushDomain("https://A.Example.com:8080/vod/1"); got != "a.example.com" {
		t.Fatalf("pushDomain = %q, want a.example.com", got)
	}
	if got := pushDomain("not a url"); got != "" {
		t.Fatalf("pushDomain(bad) = %q, want empty", got)
	}
}

func TestCodeMapping(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{
		{ErrValidationFailed, CodeValidationFailed},
		{ErrTooManyRequests, CodeTooManyRequests},
		{&QuotaExhaustedError{RetryAfter: time.Second}, CodeTooManyRequests},
		{ErrNotFound, CodeNotFound},
		{errors.New("other"), ""},
	} {
		if got := Code(c.err); got != c.code {
			t.Fatalf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
	}
}

func TestFormatNullableColumns(t *testing.T) {
	code := "timeout"
	msg := "boom"
	status := 200
	row := Task{
		ID:             9,
		Endpoint:       EndpointBaidu,
		URL:            "https://a.example/x",
		Domain:         "a.example",
		Status:         StatusFailed,
		ResponseStatus: &status,
		ErrorCode:      code,
		ErrorMessage:   &msg,
		CreatedAt:      testNow,
		UpdatedAt:      testNow,
	}
	v := format(row)
	if v.Status != "failed" || v.ErrorCode == nil || *v.ErrorCode != "timeout" || v.ErrorMessage == nil || *v.ErrorMessage != "boom" {
		t.Fatalf("format = %+v", v)
	}
	if v.ResponseStatus == nil || *v.ResponseStatus != 200 {
		t.Fatalf("response_status = %v, want 200", v.ResponseStatus)
	}
	// Empty error_code maps to nil (v11 format).
	row.ErrorCode = ""
	row.ErrorMessage = nil
	v = format(row)
	if v.ErrorCode != nil || v.ErrorMessage != nil {
		t.Fatalf("empty error fields should be nil: code=%v msg=%v", v.ErrorCode, v.ErrorMessage)
	}
}

func int64Ptr(v int64) *int64 { return &v }
