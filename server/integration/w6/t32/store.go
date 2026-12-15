// Package w6t32 is the wave-6 cross-package integration slice for the
// readstate module (12 广播已读状态). It wires the persistence-agnostic
// service/service/notify/readstate.Service onto a real *gorm.DB adapter over
// the `notify`/`notify_read` tables, and drives it through the exact call
// surface an integrator would use. This closes wave-5 待联调 item #1 for
// readstate: the GORM adapter, the NOT EXISTS broadcast-unread predicate and
// the composite-primary-key idempotent upsert.
//
// The only production-grade code here is GormStore. No read-state rule is
// re-modeled: readstate.Service owns MarkRead/MarkAllRead/UnreadCount and their
// machine code (not_found), while this package owns the SQL mapping.
//
// Scope / 待联调 (still pending for the HTTP adapter or other slices):
//   - config.notify.enabled -> notify_disabled (403), SocialRateLimiter windows
//     notify_mark_read/notify_read_all (429), the unread-count Valkey cache and
//     its precise invalidation, HTTP auth and error mapping, SSE fan-out and
//     the mail-copy side effects are all outside this slice and not mounted.
//   - The tables are modeled with only the columns the read-state rules touch
//     (notify.id/user_id/is_read, notify_read.user_id/notify_id/read_at),
//     mirroring the minimal view in readstate.Notify/Read. type/title/content/
//     link/created_at are intentionally omitted: MarkRead/MarkAllRead/UnreadCount
//     never read or write them.
package w6t32

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// notifyRow is the projection of the `notify` columns the read-state rules
// touch (id, user_id, is_read). user_id=0 is a broadcast, >0 a targeted row.
type notifyRow struct {
	ID     int64 `gorm:"column:id;primaryKey;autoIncrement"`
	UserID int64 `gorm:"column:user_id"`
	IsRead bool  `gorm:"column:is_read"`
}

// TableName pins the `notify` table name.
func (notifyRow) TableName() string { return "notify" }

// notifyReadRow is one `notify_read` row, keyed by the composite primary key
// (user_id, notify_id) exactly as the v11 migration defines it.
type notifyReadRow struct {
	UserID   int64  `gorm:"column:user_id;primaryKey"`
	NotifyID int64  `gorm:"column:notify_id;primaryKey"`
	ReadAt   string `gorm:"column:read_at"`
}

// TableName pins the `notify_read` table name.
func (notifyReadRow) TableName() string { return "notify_read" }

// GormStore adapts readstate.Store to a *gorm.DB over the real `notify` and
// `notify_read` tables. It expresses the two SQL semantics the v11 slice
// depends on and that an in-memory store can only approximate:
//
//   - the broadcast-unread predicate is a NOT EXISTS subquery on the composite
//     primary key (notify_read.user_id, notify_read.notify_id), never an IN list
//     (v11 whereBroadcastUnreadBy, 独立审核 10A 返工 P1-1);
//   - the read writes are idempotent under the composite primary key via an
//     upsert (v11 duplicate(['read_at'])->insert()/insertAll()), so repeated
//     MarkRead/MarkAllRead never produce a second row.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// FindAccessible implements readstate.Store. It encodes the single-query v11
// ownership/404 gate `where id = ? AND user_id IN (uid, 0)`: a row is visible
// to the member when it is their own targeted row or a broadcast. Missing rows
// and rows owned by another member both yield found=false (the service maps
// that to readstate.CodeNotFound).
func (s *GormStore) FindAccessible(ctx context.Context, userID, id int64) (*readstate.Notify, bool, error) {
	var row notifyRow
	err := s.db.WithContext(ctx).
		Where("id = ? AND user_id IN ?", id, []int64{userID, 0}).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return toNotify(row), true, nil
}

// MarkTargetedRead implements readstate.Store as a scoped UPDATE
// (id=id AND user_id=userID), matching v11's `where(['id'=>$id,
// 'user_id'=>$uid])->update(['is_read'=>1])`. A row that is not the member's
// own targeted row is a no-op, not an error.
func (s *GormStore) MarkTargetedRead(ctx context.Context, userID, id int64) error {
	return s.db.WithContext(ctx).
		Model(&notifyRow{}).
		Where("id = ? AND user_id = ?", id, userID).
		Update("is_read", true).Error
}

// MarkAllTargetedRead implements readstate.Store (user_id=userID AND is_read=0
// -> is_read=1 in one UPDATE).
func (s *GormStore) MarkAllTargetedRead(ctx context.Context, userID int64) error {
	return s.db.WithContext(ctx).
		Model(&notifyRow{}).
		Where("user_id = ? AND is_read = ?", userID, false).
		Update("is_read", true).Error
}

// UpsertRead implements readstate.Store. It inserts a notify_read row or, on a
// composite-primary-key conflict, refreshes read_at on the existing row — the
// v11 duplicate(['read_at']) idempotency. clause.OnConflict renders
// ON CONFLICT (user_id, notify_id) DO UPDATE on SQLite and
// ON DUPLICATE KEY UPDATE on MySQL, so the same adapter is portable.
func (s *GormStore) UpsertRead(ctx context.Context, userID, id int64, readAt string) error {
	row := notifyReadRow{UserID: userID, NotifyID: id, ReadAt: readAt}
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "notify_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"read_at"}),
		}).
		Create(&row).Error
}

// InsertReads implements readstate.Store as one idempotent batch insert
// (v11 duplicate(['read_at'])->insertAll()).
func (s *GormStore) InsertReads(ctx context.Context, userID int64, ids []int64, readAt string) error {
	if len(ids) == 0 {
		return nil
	}
	rows := make([]notifyReadRow, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, notifyReadRow{UserID: userID, NotifyID: id, ReadAt: readAt})
	}
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "notify_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"read_at"}),
		}).
		Create(&rows).Error
}

// UnreadBroadcastIDs implements readstate.Store with the v11 NOT EXISTS
// predicate: broadcasts the member has not read are user_id=0 AND is_read=0
// AND no notify_read row, ascending by id.
func (s *GormStore) UnreadBroadcastIDs(ctx context.Context, userID int64) ([]int64, error) {
	var ids []int64
	err := s.db.WithContext(ctx).
		Model(&notifyRow{}).
		Where("user_id = 0 AND is_read = ?", false).
		Where("NOT EXISTS (SELECT 1 FROM notify_read WHERE notify_read.notify_id = notify.id AND notify_read.user_id = ?)", userID).
		Order("id ASC").
		Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// CountTargetedUnread implements readstate.Store (user_id=userID AND is_read=0).
func (s *GormStore) CountTargetedUnread(ctx context.Context, userID int64) (int, error) {
	var n int64
	err := s.db.WithContext(ctx).
		Model(&notifyRow{}).
		Where("user_id = ? AND is_read = ?", userID, false).
		Count(&n).Error
	return int(n), err
}

// CountBroadcastUnread implements readstate.Store with the same NOT EXISTS
// predicate as UnreadBroadcastIDs.
func (s *GormStore) CountBroadcastUnread(ctx context.Context, userID int64) (int, error) {
	var n int64
	err := s.db.WithContext(ctx).
		Model(&notifyRow{}).
		Where("user_id = 0 AND is_read = ?", false).
		Where("NOT EXISTS (SELECT 1 FROM notify_read WHERE notify_read.notify_id = notify.id AND notify_read.user_id = ?)", userID).
		Count(&n).Error
	return int(n), err
}

// toNotify converts a persisted notify row into the readstate view.
func toNotify(r notifyRow) *readstate.Notify {
	return &readstate.Notify{ID: r.ID, UserID: r.UserID, IsRead: r.IsRead}
}
