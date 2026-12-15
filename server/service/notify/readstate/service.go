package readstate

import (
	"context"
	"time"
)

// Store is the persistence boundary for the read-state slice. The integrator
// implements it against the `notify`/`notify_read` tables; tests use
// MemoryStore. The broadcast-unread operations must express the v11 NOT EXISTS
// predicate (is_read=0 AND no notify_read row for the member), and the read
// writes must be idempotent under the notify_read composite primary key.
type Store interface {
	// FindAccessible returns the notify row visible to the member (user_id =
	// userID targeted, or user_id = 0 broadcast), or found=false. It encodes the
	// single-query v11 ownership/404 gate `where id = ? AND user_id IN (uid, 0)`.
	FindAccessible(ctx context.Context, userID, id int64) (*Notify, bool, error)

	// MarkTargetedRead sets notify.is_read=1 on the member's own targeted row
	// (user_id=userID AND id=id). It must be a no-op when the row is not the
	// member's own targeted row (not an error), matching v11's scoped UPDATE.
	MarkTargetedRead(ctx context.Context, userID, id int64) error

	// MarkAllTargetedRead sets is_read=1 on every unread targeted row of the
	// member (user_id=userID AND is_read=0).
	MarkAllTargetedRead(ctx context.Context, userID int64) error

	// UpsertRead inserts a notify_read row for the member/notify pair, or
	// refreshes read_at on an existing row, idempotent under the composite PK
	// (v11 duplicate(['read_at'])->insert()).
	UpsertRead(ctx context.Context, userID, id int64, readAt string) error

	// InsertReads bulk-inserts notify_read rows for the given broadcast ids in
	// one batch, idempotent under the composite PK (v11
	// duplicate(['read_at'])->insertAll()). ids are already unread broadcasts.
	InsertReads(ctx context.Context, userID int64, ids []int64, readAt string) error

	// UnreadBroadcastIDs returns the ids of broadcasts the member has not read
	// (user_id=0 AND is_read=0 AND NOT EXISTS notify_read), ascending by id.
	UnreadBroadcastIDs(ctx context.Context, userID int64) ([]int64, error)

	// CountTargetedUnread counts the member's unread targeted rows
	// (user_id=userID AND is_read=0).
	CountTargetedUnread(ctx context.Context, userID int64) (int, error)

	// CountBroadcastUnread counts broadcasts the member has not read
	// (user_id=0 AND is_read=0 AND NOT EXISTS notify_read).
	CountBroadcastUnread(ctx context.Context, userID int64) (int, error)
}

// Service implements the D12 broadcast read-state slice.
type Service struct {
	store Store
	now   func() time.Time
}

// New returns a Service backed by store. now defaults to time.Now.
func New(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// MarkRead marks a single notification as read, mirroring v11 markRead(). The
// id may be a targeted notification (notify.user_id = member) or a broadcast
// (notify.user_id = 0) — they share one notify.id namespace, so the caller does
// not need to distinguish. A broadcast is recorded as a notify_read row via an
// idempotent upsert; a targeted row has its own notify.is_read set to 1. An id
// that does not exist or belongs to another member returns CodeNotFound.
func (s *Service) MarkRead(ctx context.Context, userID, id int64) error {
	n, found, err := s.store.FindAccessible(ctx, userID, id)
	if err != nil {
		return err
	}
	if !found {
		return &Error{Code: CodeNotFound}
	}

	if n.UserID == 0 {
		return s.store.UpsertRead(ctx, userID, id, s.readAt())
	}
	return s.store.MarkTargetedRead(ctx, userID, id)
}

// MarkAllRead marks every unread notification as read, mirroring v11
// markAllRead(). Unread targeted rows are set to is_read=1 in one UPDATE;
// broadcasts get notify_read rows only for those the member has not read yet,
// in one idempotent batch. Repeated calls are idempotent and do not duplicate
// notify_read rows.
func (s *Service) MarkAllRead(ctx context.Context, userID int64) error {
	if err := s.store.MarkAllTargetedRead(ctx, userID); err != nil {
		return err
	}
	ids, err := s.store.UnreadBroadcastIDs(ctx, userID)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	return s.store.InsertReads(ctx, userID, ids, s.readAt())
}

// UnreadCount returns the member's unread total: unread targeted rows plus
// unread broadcasts. It mirrors v11 computeUnreadCount(); caching is applied by
// the adapter, not here.
func (s *Service) UnreadCount(ctx context.Context, userID int64) (int, error) {
	targeted, err := s.store.CountTargetedUnread(ctx, userID)
	if err != nil {
		return 0, err
	}
	broadcast, err := s.store.CountBroadcastUnread(ctx, userID)
	if err != nil {
		return 0, err
	}
	return targeted + broadcast, nil
}

// readAt renders the current timestamp in v11's datetime format.
func (s *Service) readAt() string {
	return s.now().Format(TimeLayout)
}
