package chatroomclean

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// chatMessageRow is the GORM delete shape of the `chat_message` table for the
// clean slice: identity and the retention timestamp (created_at). It mirrors
// database/migrations/20260910000011_create_social_tables.php (biginteger id,
// datetime created_at). The table carries no GORM deleted_at soft-delete column
// (01-boundaries: the domain recycles via the real status column, not a
// synthetic tombstone), and chatroom:clean is a physical delete, so the row
// maps the migration literally.
type chatMessageRow struct {
	ID        int64     `gorm:"column:id;primaryKey"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// TableName pins the model to v11's chat_message table name.
func (chatMessageRow) TableName() string { return "chat_message" }

// GormStore is the GORM Store adapter: it binds Cleaner to the real
// chat_message table.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a Store backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time assertion that GormStore satisfies Store.
var _ Store = (*GormStore)(nil)

// DeleteOlderThan implements Store: DELETE ... WHERE created_at < threshold,
// returning the rows affected. A nil db fails closed with errMissingDependency
// rather than panicking or reporting a fake success.
func (s *GormStore) DeleteOlderThan(ctx context.Context, threshold time.Time) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errMissingDependency
	}
	res := s.db.WithContext(ctx).
		Where("created_at < ?", threshold).
		Delete(&chatMessageRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
