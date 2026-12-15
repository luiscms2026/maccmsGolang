package webpush

import (
	"context"
	"time"
)

// Store is the persistence boundary for the admin batch slice. A GORM adapter
// implements it against the `push_queue` table; MemoryStore backs tests and
// local development.
type Store interface {
	// Create inserts one push_queue row and returns its new id. The service
	// assembles the full row (status=StatusPending, sent=failed=last_id=0,
	// timestamps stamped) before calling; the store must persist those values
	// verbatim and never derive or alter them.
	Create(ctx context.Context, q Queue) (int64, error)

	// List returns push_queue rows ordered by id DESC, with offset/limit
	// pagination, plus the total row count (before pagination).
	List(ctx context.Context, offset, limit int) ([]Queue, int64, error)

	// Find returns the row by id, or found=false when it does not exist.
	Find(ctx context.Context, id int64) (*Queue, bool, error)
}

// Authorizer is the authorization boundary for the admin batch endpoints. The
// service consults it BEFORE any Store access: AdminCreate checks
// PermPushCreate and AdminList/AdminShow check PermPushRead first, so a request
// without the permission never reads (or writes) a sensitive push_queue row.
//
// Assert returns nil to grant the permission, or a non-nil error to deny it.
// The integrator wires the real admin permission lookup (GVA Casbin / v11
// AdminPermission); tests use a deterministic stub. The service treats every
// non-nil result — including an authorizer that errors out — as a deny, so a
// broken permission lookup fails closed (403), never open.
type Authorizer interface {
	Assert(ctx context.Context, perm Permission) error
}

// PushQueueService implements the D12 admin batch-management slice.
type PushQueueService struct {
	store      Store
	authorizer Authorizer
	now        func() time.Time
}

// NewQueueService returns a PushQueueService backed by store, with permission
// checks delegated to authorizer. A nil authorizer denies everything (default
// deny); now defaults to time.Now and may be replaced by tests for
// deterministic timestamps.
func NewQueueService(store Store, authorizer Authorizer) *PushQueueService {
	return &PushQueueService{store: store, authorizer: authorizer, now: time.Now}
}

// DefaultPerPage is the list page size used when the caller passes perPage < 1,
// mirroring v11 adminList's `per_page` default of 20.
const DefaultPerPage = 20

// PushQueueCreateRequest is the already-validated request body of
// POST /admin/push-queues (v11 PushQueueCreateValidate runs in the adapter, not
// here). URL and Icon are optional and default to "".
type PushQueueCreateRequest struct {
	Title string
	Body  string
	URL   string
	Icon  string
}

// AdminCreate inserts exactly one push_queue row with status=StatusPending
// (0 待推送), sent=failed=last_id=0 and returns its id. It mirrors v11
// PushQueueService::adminCreate: the batch is only persisted here — no network
// call and no delivery-job enqueue happens in this request; the dispatch slice
// claims and pushes it later. The permission check runs before the write, so a
// denied request writes nothing.
func (s *PushQueueService) AdminCreate(ctx context.Context, req PushQueueCreateRequest) (int64, error) {
	if err := s.authorize(ctx, PermPushCreate); err != nil {
		return 0, err
	}
	now := s.now()
	return s.store.Create(ctx, Queue{
		Title:     req.Title,
		Body:      req.Body,
		URL:       req.URL,
		Icon:      req.Icon,
		Sent:      0,
		Failed:    0,
		LastID:    0,
		Status:    StatusPending,
		CreatedAt: now,
		UpdatedAt: now,
	})
}

// AdminList returns push_queue rows ordered by id DESC with total/page/per_page,
// mirroring v11 PushQueueService::adminList. page < 1 is normalized to 1 and
// perPage < 1 to DefaultPerPage; the full page/per_page bounds validation lives
// in the adapter. The permission check runs before the store read.
func (s *PushQueueService) AdminList(ctx context.Context, page, perPage int) (*PageResult, error) {
	if err := s.authorize(ctx, PermPushRead); err != nil {
		return nil, err
	}
	page = normalizePage(page)
	perPage = normalizePerPage(perPage)

	rows, total, err := s.store.List(ctx, (page-1)*perPage, perPage)
	if err != nil {
		return nil, err
	}
	return &PageResult{Items: rows, Total: total, Page: page, PerPage: perPage}, nil
}

// AdminShow returns one push_queue row, or ErrNotFound when the id does not
// exist, mirroring v11 PushQueueService::adminShow. The permission check runs
// before the store read, so a denied request never looks up the id.
func (s *PushQueueService) AdminShow(ctx context.Context, id int64) (*Queue, error) {
	if err := s.authorize(ctx, PermPushRead); err != nil {
		return nil, err
	}
	q, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return q, nil
}

// authorize resolves the permission boundary first. A nil authorizer or any
// non-nil Assert result (denial, or a broken permission lookup) is treated as a
// deny — ErrForbidden — so the slice always fails closed.
func (s *PushQueueService) authorize(ctx context.Context, perm Permission) error {
	if s.authorizer == nil || s.authorizer.Assert(ctx, perm) != nil {
		return ErrForbidden
	}
	return nil
}

// normalizePage coerces page to at least 1 (v11 defaults page to 1).
func normalizePage(page int) int {
	if page < 1 {
		return 1
	}
	return page
}

// normalizePerPage coerces perPage to at least DefaultPerPage when non-positive
// (v11 defaults per_page to 20).
func normalizePerPage(perPage int) int {
	if perPage < 1 {
		return DefaultPerPage
	}
	return perPage
}
