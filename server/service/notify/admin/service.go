package admin

import (
	"context"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/inbox"
)

// DefaultPerPage is the list page size used when perPage < 1, mirroring v11
// adminList's `per_page` default of 20.
const DefaultPerPage = 20

// MaxPerPage caps perPage, mirroring v11 NotifyAdminListValidate's
// per_page.between:1,100 bound.
const MaxPerPage = 100

// Filter is the GET /admin/notifications filter set (v11 adminList: user_id /
// type / is_read / keyword). A nil pointer field means "no filter".
type Filter struct {
	UserID  *int64 // notify.user_id (>= 0; 0 selects broadcasts)
	Type    string // notify.type, matched verbatim; empty = no filter
	IsRead  *bool  // notify.is_read (0/1)
	Keyword string // notify.title contains this literal substring; empty = no filter
}

// Store is the persistence boundary for the admin slice. The integrator
// implements it against the `notify`/`notify_read` tables; MemoryStore backs
// tests and local development.
//
// The list methods must return rows ordered created_at DESC, id DESC. The
// delete-all operations must chunk (v11 BatchDeleteTarget::ALL_CHUNK = 5000) so
// one statement never locks the whole table. The notify_read cascade deletes
// must express the composite-PK orphan cleanup: notify_read only serves
// broadcasts (user_id=0), so deleting a broadcast must remove every read mark
// for that notify id, and deleting every broadcast leaves only orphan read
// marks that must be cleared too.
type Store interface {
	// ListCount returns the number of notify rows matching f.
	ListCount(ctx context.Context, f Filter) (int, error)
	// ListItems returns the matching rows ordered created_at DESC, id DESC,
	// paginated by offset/limit.
	ListItems(ctx context.Context, f Filter, offset, limit int) ([]Notify, error)

	// Find returns the row by id, or found=false when it does not exist.
	Find(ctx context.Context, id int64) (Notify, bool, error)
	// FindByIDs returns the rows for the given ids (the id → user_id routing
	// the batch cascade and cache invalidation needs).
	FindByIDs(ctx context.Context, ids []int64) ([]Notify, error)

	// Delete physically removes one notify row and returns the rows affected
	// (0 or 1).
	Delete(ctx context.Context, id int64) (int64, error)
	// DeleteByIDs physically removes the rows with the given ids and returns
	// the rows affected.
	DeleteByIDs(ctx context.Context, ids []int64) (int64, error)
	// DeleteAllBroadcasts physically removes every broadcast row (user_id=0)
	// and returns the rows affected. It must chunk (v11 ALL_CHUNK=5000).
	DeleteAllBroadcasts(ctx context.Context) (int64, error)

	// DeleteReadsByNotify removes every notify_read row for one notify id
	// (single-broadcast cascade).
	DeleteReadsByNotify(ctx context.Context, notifyID int64) error
	// DeleteReadsByNotifies removes every notify_read row for the given notify
	// ids (batch broadcast cascade).
	DeleteReadsByNotifies(ctx context.Context, notifyIDs []int64) error
	// DeleteAllReads removes every notify_read row (the orphan cleanup after
	// DeleteAllBroadcasts). It must chunk (v11 ALL_CHUNK=5000).
	DeleteAllReads(ctx context.Context) error

	// SetRead sets notify.is_read on one row (scoped UPDATE id=id). It is a
	// no-op when the row is absent (the service resolves existence first).
	SetRead(ctx context.Context, id int64, read bool) error
}

// Cache is the unread-count cache invalidation boundary. The integrator
// implements it against Valkey key notify:unread:<uid> (see
// inbox.UnreadCacheKey). Only Delete is needed: the admin slice invalidates the
// cache of a targeted member whose row was deleted or whose read flag changed;
// broadcast deletes and whole-site read changes do NOT invalidate (v11 known
// limitation).
type Cache interface {
	Delete(ctx context.Context, key string) error
}

// Authorizer is the authorization boundary for the admin endpoints. The service
// consults it BEFORE any Store access: AdminList checks PermNotifyRead,
// AdminSetRead checks PermNotifyUpdate, AdminDelete/AdminBatchDelete check
// PermNotifyDelete first, so a request without the permission never reads (or
// writes) a sensitive notify row.
//
// Assert returns nil to grant the permission, or a non-nil error to deny it.
// The integrator wires the real admin permission lookup (GVA Casbin / v11
// AdminPermission); tests use a deterministic stub. The service treats every
// non-nil result — including an authorizer that errors out — as a deny, so a
// broken permission lookup fails closed (403), never open.
type Authorizer interface {
	Assert(ctx context.Context, perm Permission) error
}

// Service implements the D12 后台通知管理 slice.
type Service struct {
	store      Store
	cache      Cache
	authorizer Authorizer
}

// New returns a Service backed by store, with permission checks delegated to
// authorizer and cache invalidation delegated to cache. A nil authorizer denies
// everything (default deny); a nil cache disables cache invalidation (best
// effort, matching v11's ignored delete failure).
func New(store Store, cache Cache, authorizer Authorizer) *Service {
	return &Service{store: store, cache: cache, authorizer: authorizer}
}

// AdminListQuery is the GET /admin/notifications query (validated by the
// adapter; the service normalises page/per_page and applies the filters).
type AdminListQuery struct {
	Page    int
	PerPage int
	UserID  *int64
	Type    string
	IsRead  *bool
	Keyword string
}

// AdminList returns the notify timeline (targeted + broadcast) ordered
// created_at DESC, id DESC with total/page/per_page, mirroring v11
// NotifyService::adminList. It is NOT gated by config.notify.enabled. page < 1
// is normalized to 1, perPage < 1 to DefaultPerPage and perPage > MaxPerPage to
// MaxPerPage. The permission check runs before the store read.
func (s *Service) AdminList(ctx context.Context, q AdminListQuery) (*PageResult, error) {
	if err := s.authorize(ctx, PermNotifyRead); err != nil {
		return nil, err
	}
	page := normalizePage(q.Page)
	perPage := normalizePerPage(q.PerPage)

	filter := Filter{
		UserID:  q.UserID,
		Type:    strings.TrimSpace(q.Type),
		IsRead:  q.IsRead,
		Keyword: strings.TrimSpace(q.Keyword),
	}
	total, err := s.store.ListCount(ctx, filter)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.ListItems(ctx, filter, (page-1)*perPage, perPage)
	if err != nil {
		return nil, err
	}
	items := make([]AdminView, 0, len(rows))
	for _, r := range rows {
		items = append(items, viewOf(r))
	}
	return &PageResult{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// AdminDelete physically deletes one notify row, mirroring v11
// NotifyService::adminDelete. Deleting a broadcast (user_id=0) also
// cascade-deletes every notify_read row for that notify id; deleting a targeted
// row invalidates that member's unread-count cache. It returns the rows
// affected (0 when the id does not exist, 1 otherwise). The permission check
// runs before the store read.
func (s *Service) AdminDelete(ctx context.Context, id int64) (int64, error) {
	if err := s.authorize(ctx, PermNotifyDelete); err != nil {
		return 0, err
	}
	row, found, err := s.store.Find(ctx, id)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, nil
	}
	deleted, err := s.store.Delete(ctx, id)
	if err != nil {
		return 0, err
	}
	if row.UserID == 0 {
		if err := s.store.DeleteReadsByNotify(ctx, id); err != nil {
			return 0, err
		}
	} else {
		s.invalidateCache(ctx, row.UserID)
	}
	return deleted, nil
}

// AdminSetRead sets notify.is_read on one row and returns the updated
// admin-facing view, mirroring v11 NotifyService::adminSetRead. For a broadcast
// (user_id=0) this is the whole-site read flag every member inherits; for a
// targeted row it is that member's own read flag (and its cache is
// invalidated). A missing id is ErrNotFound (404). The permission check runs
// before the store read.
func (s *Service) AdminSetRead(ctx context.Context, id int64, read bool) (AdminView, error) {
	if err := s.authorize(ctx, PermNotifyUpdate); err != nil {
		return AdminView{}, err
	}
	row, found, err := s.store.Find(ctx, id)
	if err != nil {
		return AdminView{}, err
	}
	if !found {
		return AdminView{}, ErrNotFound
	}
	if err := s.store.SetRead(ctx, id, read); err != nil {
		return AdminView{}, err
	}
	if row.UserID > 0 {
		s.invalidateCache(ctx, row.UserID)
	}
	row.IsRead = read
	return viewOf(row), nil
}

// AdminBatchDelete physically deletes notifications in bulk, mirroring v11
// NotifyService::adminBatchDelete. When all is true it deletes every broadcast
// (user_id=0) and then clears every notify_read row (orphan cleanup); ids is
// ignored. Otherwise it deletes the rows with the given ids, cascade-deletes
// notify_read for the broadcast ids among them, and invalidates the unread
// cache of each targeted member. It returns the notify rows affected. The
// permission check runs before any store access.
func (s *Service) AdminBatchDelete(ctx context.Context, ids []int64, all bool) (int64, error) {
	if err := s.authorize(ctx, PermNotifyDelete); err != nil {
		return 0, err
	}
	if all {
		deleted, err := s.store.DeleteAllBroadcasts(ctx)
		if err != nil {
			return 0, err
		}
		if err := s.store.DeleteAllReads(ctx); err != nil {
			return 0, err
		}
		return deleted, nil
	}

	rows, err := s.store.FindByIDs(ctx, ids)
	if err != nil {
		return 0, err
	}
	deleted, err := s.store.DeleteByIDs(ctx, ids)
	if err != nil {
		return 0, err
	}

	broadcastIDs := make([]int64, 0)
	targeted := make(map[int64]struct{})
	for _, r := range rows {
		if r.UserID == 0 {
			broadcastIDs = append(broadcastIDs, r.ID)
		} else {
			targeted[r.UserID] = struct{}{}
		}
	}
	if len(broadcastIDs) > 0 {
		if err := s.store.DeleteReadsByNotifies(ctx, broadcastIDs); err != nil {
			return 0, err
		}
	}
	for uid := range targeted {
		s.invalidateCache(ctx, uid)
	}
	return deleted, nil
}

// authorize resolves the permission boundary first. A nil authorizer or any
// non-nil Assert result (denial, or a broken permission lookup) is treated as a
// deny — ErrForbidden — so the slice always fails closed.
func (s *Service) authorize(ctx context.Context, perm Permission) error {
	if s.authorizer == nil || s.authorizer.Assert(ctx, perm) != nil {
		return ErrForbidden
	}
	return nil
}

// invalidateCache best-effort deletes the member's unread-count cache key. A
// failure (or a nil cache) is ignored, matching v11's void
// invalidateUnreadCache: the stale count survives at most the TTL.
func (s *Service) invalidateCache(ctx context.Context, userID int64) {
	if s.cache == nil {
		return
	}
	_ = s.cache.Delete(ctx, inbox.UnreadCacheKey(userID))
}

// viewOf renders one notify row into the admin-facing view (v11 formatAdmin).
func viewOf(n Notify) AdminView {
	return AdminView{
		ID:          n.ID,
		UserID:      n.UserID,
		Type:        n.Type,
		Title:       n.Title,
		Content:     n.Content,
		Link:        n.Link,
		IsRead:      n.IsRead,
		IsBroadcast: n.UserID == 0,
		CreatedAt:   n.CreatedAt,
	}
}

// normalizePage coerces page to at least 1 (v11 defaults page to 1).
func normalizePage(page int) int {
	if page < 1 {
		return 1
	}
	return page
}

// normalizePerPage coerces perPage into [DefaultPerPage, MaxPerPage] (v11
// defaults per_page to 20 and caps it at 100).
func normalizePerPage(perPage int) int {
	if perPage < 1 {
		return DefaultPerPage
	}
	if perPage > MaxPerPage {
		return MaxPerPage
	}
	return perPage
}
