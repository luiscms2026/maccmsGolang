package webpush

import (
	"context"
	"errors"
	"testing"
	"time"
)

func ctx() context.Context { return context.Background() }

// stubAuthorizer is a deterministic Authorizer: it grants the permissions in
// allowed and denies everything else, recording every Assert call so tests can
// assert ordering (permission before store) and that exactly the expected
// permission point was consulted.
type stubAuthorizer struct {
	allowed map[Permission]bool
	calls   []Permission
}

func newStubAuthorizer(allowed ...Permission) *stubAuthorizer {
	a := &stubAuthorizer{allowed: make(map[Permission]bool, len(allowed))}
	for _, p := range allowed {
		a.allowed[p] = true
	}
	return a
}

func (a *stubAuthorizer) Assert(_ context.Context, perm Permission) error {
	a.calls = append(a.calls, perm)
	if a.allowed[perm] {
		return nil
	}
	return ErrForbidden
}

// spyStore wraps a MemoryStore and counts each persistence call, so tests can
// assert that a denied request never reaches the store (the "permission before
// sensitive read/write" invariant) and that a create performs exactly one
// write (the "single row, no other side effect" invariant).
type spyStore struct {
	*MemoryStore
	createCalls int
	listCalls   int
	findCalls   int
}

func newSpyStore(seed ...Queue) *spyStore {
	return &spyStore{MemoryStore: NewMemoryStore(seed...)}
}

func (s *spyStore) Create(c context.Context, q Queue) (int64, error) {
	s.createCalls++
	return s.MemoryStore.Create(c, q)
}

func (s *spyStore) List(c context.Context, o, l int) ([]Queue, int64, error) {
	s.listCalls++
	return s.MemoryStore.List(c, o, l)
}

func (s *spyStore) Find(c context.Context, id int64) (*Queue, bool, error) {
	s.findCalls++
	return s.MemoryStore.Find(c, id)
}

// newQueueService builds a PushQueueService over the store with a fixed clock.
func newQueueService(store Store, a Authorizer, now time.Time) *PushQueueService {
	svc := NewQueueService(store, a)
	svc.now = func() time.Time { return now }
	return svc
}

var testNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func TestStatusString(t *testing.T) {
	cases := map[Status]string{
		StatusPending:   "pending",
		StatusSending:   "sending",
		StatusCompleted: "completed",
		StatusFailed:    "failed",
		Status(99):      "invalid",
	}
	for s, want := range cases {
		if got := s.String(); got != want {
			t.Fatalf("Status(%d).String() = %q, want %q", s, got, want)
		}
	}
}

func TestCodeAndHTTPStatus(t *testing.T) {
	if Code(ErrForbidden) != "forbidden" {
		t.Fatalf("Code(ErrForbidden) = %q, want forbidden", Code(ErrForbidden))
	}
	if HTTPStatus(ErrForbidden) != 403 {
		t.Fatalf("HTTPStatus(ErrForbidden) = %d, want 403", HTTPStatus(ErrForbidden))
	}
	if Code(ErrNotFound) != "not_found" {
		t.Fatalf("Code(ErrNotFound) = %q, want not_found", Code(ErrNotFound))
	}
	if HTTPStatus(ErrNotFound) != 404 {
		t.Fatalf("HTTPStatus(ErrNotFound) = %d, want 404", HTTPStatus(ErrNotFound))
	}
	if Code(nil) != "" || HTTPStatus(nil) != 0 {
		t.Fatalf("nil error must map to empty code / 0 status")
	}
	if Code(errors.New("boom")) != "" || HTTPStatus(errors.New("boom")) != 0 {
		t.Fatalf("unknown error must map to empty code / 0 status")
	}
}

// --- 验收：AdminCreate 后 push_queue 仅新增 1 行 status=0 且无任何出站 ---

func TestAdminCreateWritesSinglePendingRow(t *testing.T) {
	store := newSpyStore()
	auth := newStubAuthorizer(PermPushCreate)
	svc := newQueueService(store, auth, testNow)

	id, err := svc.AdminCreate(ctx(), PushQueueCreateRequest{
		Title: "合成推送", Body: "body", URL: "https://example.com/x", Icon: "icon",
	})
	if err != nil {
		t.Fatalf("AdminCreate error = %v", err)
	}
	if id != 1 {
		t.Fatalf("AdminCreate id = %d, want 1", id)
	}

	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("push_queue rows after AdminCreate = %d, want exactly 1", len(rows))
	}
	r := rows[0]
	if r.Status != StatusPending {
		t.Fatalf("status = %v, want StatusPending (0)", r.Status)
	}
	if r.Sent != 0 || r.Failed != 0 || r.LastID != 0 {
		t.Fatalf("counts/cursor = sent %d failed %d last_id %d, want 0/0/0", r.Sent, r.Failed, r.LastID)
	}
	if r.Title != "合成推送" || r.Body != "body" || r.URL != "https://example.com/x" || r.Icon != "icon" {
		t.Fatalf("payload fields wrong: %+v", r)
	}
	if !r.CreatedAt.Equal(testNow) || !r.UpdatedAt.Equal(testNow) {
		t.Fatalf("timestamps = %v/%v, want %v", r.CreatedAt, r.UpdatedAt, testNow)
	}

	// Zero outbound by construction: the slice has no Sender/network boundary.
	// The only side effects of AdminCreate are one permission check and one
	// store write — asserted here so a future added boundary cannot slip in
	// silently.
	if store.createCalls != 1 || store.listCalls != 0 || store.findCalls != 0 {
		t.Fatalf("store calls = create %d list %d find %d, want create=1 only", store.createCalls, store.listCalls, store.findCalls)
	}
	if len(auth.calls) != 1 || auth.calls[0] != PermPushCreate {
		t.Fatalf("authorizer calls = %v, want exactly [push.create]", auth.calls)
	}
}

func TestAdminCreateOptionalURLAndIconDefaultEmpty(t *testing.T) {
	store := newSpyStore()
	svc := newQueueService(store, newStubAuthorizer(PermPushCreate), testNow)

	if _, err := svc.AdminCreate(ctx(), PushQueueCreateRequest{Title: "t", Body: "b"}); err != nil {
		t.Fatalf("AdminCreate error = %v", err)
	}
	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].URL != "" || rows[0].Icon != "" {
		t.Fatalf("url/icon = %q/%q, want empty", rows[0].URL, rows[0].Icon)
	}
}

// --- 验收：缺 push.create → 403，且拒绝不落库 ---

func TestAdminCreateRequiresPushCreate(t *testing.T) {
	store := newSpyStore()
	svc := newQueueService(store, newStubAuthorizer(), testNow) // no push.create granted

	_, err := svc.AdminCreate(ctx(), PushQueueCreateRequest{Title: "t", Body: "b"})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("AdminCreate error = %v, want ErrForbidden", err)
	}
	if Code(err) != "forbidden" || HTTPStatus(err) != 403 {
		t.Fatalf("denied code/status = %q/%d, want forbidden/403", Code(err), HTTPStatus(err))
	}
	if store.createCalls != 0 {
		t.Fatalf("denied AdminCreate reached the store (%d create calls), want 0", store.createCalls)
	}
	if got := len(store.Snapshot()); got != 0 {
		t.Fatalf("denied AdminCreate wrote %d row(s), want 0", got)
	}
}

func TestAdminCreateNilAuthorizerDenies(t *testing.T) {
	store := newSpyStore()
	svc := newQueueService(store, nil, testNow) // default deny

	_, err := svc.AdminCreate(ctx(), PushQueueCreateRequest{Title: "t", Body: "b"})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("AdminCreate(nil authorizer) error = %v, want ErrForbidden", err)
	}
	if store.createCalls != 0 || len(store.Snapshot()) != 0 {
		t.Fatalf("nil authorizer must write nothing")
	}
}

// --- 验收：缺 push.read → 403，且读取前校验 ---

func TestAdminListRequiresPushRead(t *testing.T) {
	store := newSpyStore(Queue{ID: 1, Title: "seed", Status: StatusPending})
	svc := newQueueService(store, newStubAuthorizer(), testNow) // no push.read

	_, err := svc.AdminList(ctx(), 1, 20)
	if !errors.Is(err, ErrForbidden) || Code(err) != "forbidden" || HTTPStatus(err) != 403 {
		t.Fatalf("AdminList denied = %v code %q status %d, want forbidden/403", err, Code(err), HTTPStatus(err))
	}
	if store.listCalls != 0 {
		t.Fatalf("denied AdminList reached the store (%d list calls), want 0", store.listCalls)
	}
}

func TestAdminShowRequiresPushRead(t *testing.T) {
	store := newSpyStore(Queue{ID: 1, Title: "seed", Status: StatusPending})
	svc := newQueueService(store, newStubAuthorizer(), testNow) // no push.read

	_, err := svc.AdminShow(ctx(), 1)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("AdminShow denied = %v, want ErrForbidden", err)
	}
	if store.findCalls != 0 {
		t.Fatalf("denied AdminShow reached the store (%d find calls), want 0", store.findCalls)
	}
}

// --- AdminList 语义 ---

func TestAdminListOrdersNewestFirst(t *testing.T) {
	store := newSpyStore(
		Queue{ID: 1, Title: "oldest", Status: StatusPending},
		Queue{ID: 2, Title: "mid", Status: StatusSending},
		Queue{ID: 3, Title: "newest", Status: StatusCompleted},
	)
	svc := newQueueService(store, newStubAuthorizer(PermPushRead), testNow)

	res, err := svc.AdminList(ctx(), 1, 20)
	if err != nil {
		t.Fatalf("AdminList error = %v", err)
	}
	if res.Total != 3 || res.Page != 1 || res.PerPage != 20 {
		t.Fatalf("envelope = total %d page %d perPage %d, want 3/1/20", res.Total, res.Page, res.PerPage)
	}
	if len(res.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(res.Items))
	}
	for i, wantID := range []int64{3, 2, 1} {
		if res.Items[i].ID != wantID {
			t.Fatalf("items[%d].ID = %d, want %d (id DESC)", i, res.Items[i].ID, wantID)
		}
	}
}

func TestAdminListPagination(t *testing.T) {
	seed := make([]Queue, 0, 5)
	for i := 1; i <= 5; i++ {
		seed = append(seed, Queue{ID: int64(i), Title: "t", Status: StatusPending})
	}
	store := newSpyStore(seed...)
	svc := newQueueService(store, newStubAuthorizer(PermPushRead), testNow)

	res, err := svc.AdminList(ctx(), 2, 2) // page 2, 2 per page -> ids 3,2
	if err != nil {
		t.Fatalf("AdminList error = %v", err)
	}
	if res.Total != 5 || res.Page != 2 || res.PerPage != 2 {
		t.Fatalf("envelope = total %d page %d perPage %d, want 5/2/2", res.Total, res.Page, res.PerPage)
	}
	if len(res.Items) != 2 || res.Items[0].ID != 3 || res.Items[1].ID != 2 {
		t.Fatalf("page 2 items = %+v, want ids [3 2]", res.Items)
	}
}

func TestAdminListNormalizesDefaults(t *testing.T) {
	store := newSpyStore(Queue{ID: 1, Title: "t", Status: StatusPending})
	svc := newQueueService(store, newStubAuthorizer(PermPushRead), testNow)

	res, err := svc.AdminList(ctx(), 0, 0) // page < 1 -> 1, perPage < 1 -> 20
	if err != nil {
		t.Fatalf("AdminList error = %v", err)
	}
	if res.Page != 1 || res.PerPage != DefaultPerPage {
		t.Fatalf("normalized page/perPage = %d/%d, want 1/%d", res.Page, res.PerPage, DefaultPerPage)
	}
}

// --- AdminShow 语义 ---

func TestAdminShowReturnsRow(t *testing.T) {
	store := newSpyStore(Queue{ID: 7, Title: "batch", Status: StatusSending, Sent: 3, LastID: 42})
	svc := newQueueService(store, newStubAuthorizer(PermPushRead), testNow)

	q, err := svc.AdminShow(ctx(), 7)
	if err != nil {
		t.Fatalf("AdminShow error = %v", err)
	}
	if q.ID != 7 || q.Title != "batch" || q.Status != StatusSending || q.Sent != 3 || q.LastID != 42 {
		t.Fatalf("AdminShow = %+v, want id 7 title batch status sending sent 3 lastID 42", q)
	}
}

func TestAdminShowNotFound(t *testing.T) {
	store := newSpyStore(Queue{ID: 1, Title: "t", Status: StatusPending})
	svc := newQueueService(store, newStubAuthorizer(PermPushRead), testNow)

	_, err := svc.AdminShow(ctx(), 999)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("AdminShow(missing) error = %v, want ErrNotFound", err)
	}
	if Code(err) != "not_found" || HTTPStatus(err) != 404 {
		t.Fatalf("missing code/status = %q/%d, want not_found/404", Code(err), HTTPStatus(err))
	}
}

// --- 故障路径：store 错误必须上抛（映射 500），绝不吞错 ---

func TestStoreErrorsPropagate(t *testing.T) {
	sentinel := errors.New("webpush: synthetic store failure")

	t.Run("Create", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(), failCreate: sentinel}
		svc := newQueueService(f, newStubAuthorizer(PermPushCreate), testNow)
		if _, err := svc.AdminCreate(ctx(), PushQueueCreateRequest{Title: "t", Body: "b"}); !errors.Is(err, sentinel) {
			t.Fatalf("AdminCreate error = %v, want sentinel", err)
		}
		if got := len(f.Snapshot()); got != 0 {
			t.Fatalf("wrote %d rows after Create failure, want 0", got)
		}
	})

	t.Run("List", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(), failList: sentinel}
		svc := newQueueService(f, newStubAuthorizer(PermPushRead), testNow)
		if _, err := svc.AdminList(ctx(), 1, 20); !errors.Is(err, sentinel) {
			t.Fatalf("AdminList error = %v, want sentinel", err)
		}
	})

	t.Run("Find", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(Queue{ID: 1, Title: "t"}), failFind: sentinel}
		svc := newQueueService(f, newStubAuthorizer(PermPushRead), testNow)
		if _, err := svc.AdminShow(ctx(), 1); !errors.Is(err, sentinel) {
			t.Fatalf("AdminShow error = %v, want sentinel", err)
		}
	})
}

// failStore wraps a working MemoryStore and injects a failure into one specific
// method, to pin the failure-path contract: a persistence failure must surface
// to the caller (mapped to 500 by the adapter) — never be swallowed.
type failStore struct {
	*MemoryStore
	failCreate error
	failList   error
	failFind   error
}

func (f *failStore) Create(c context.Context, q Queue) (int64, error) {
	if f.failCreate != nil {
		return 0, f.failCreate
	}
	return f.MemoryStore.Create(c, q)
}

func (f *failStore) List(c context.Context, o, l int) ([]Queue, int64, error) {
	if f.failList != nil {
		return nil, 0, f.failList
	}
	return f.MemoryStore.List(c, o, l)
}

func (f *failStore) Find(c context.Context, id int64) (*Queue, bool, error) {
	if f.failFind != nil {
		return nil, false, f.failFind
	}
	return f.MemoryStore.Find(c, id)
}
