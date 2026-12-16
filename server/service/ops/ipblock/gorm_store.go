package ipblock

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `ip_block` table. The
// schema itself is created by migrations, not here; this adapter only issues
// the queries the service needs. All active-filtering comparisons use the
// "Y-m-d H:i:s" reference string passed by the service so the permanent
// sentinel (9999-12-31 23:59:59) is handled purely lexicographically.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// Insert implements Store: create the row and let GORM read back the generated
// primary key into row.ID.
func (s *GormStore) Insert(ctx context.Context, row *BlockRow) error {
	return s.db.WithContext(ctx).Table("ip_block").Create(row).Error
}

// FindByID implements Store.
func (s *GormStore) FindByID(ctx context.Context, id int64) (*BlockRow, error) {
	var row BlockRow
	err := s.db.WithContext(ctx).Table("ip_block").Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// FindActiveByTarget implements Store.
func (s *GormStore) FindActiveByTarget(ctx context.Context, ipOrCIDR, source, now string) (*BlockRow, error) {
	var row BlockRow
	err := s.db.WithContext(ctx).Table("ip_block").
		Where("ip_or_cidr = ? AND source = ? AND revoked_at IS NULL AND expires_at > ?", ipOrCIDR, source, now).
		Order("id DESC").
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// MarkRevoked implements Store.
func (s *GormStore) MarkRevoked(ctx context.Context, id int64, revokedAt, revokedBy string) error {
	return s.db.WithContext(ctx).Table("ip_block").Where("id = ?", id).
		Updates(map[string]interface{}{
			"revoked_at": revokedAt,
			"revoked_by": revokedBy,
		}).Error
}

// ActiveTargetIDs implements Store.
func (s *GormStore) ActiveTargetIDs(ctx context.Context, ipOrCIDR, now string) ([]int64, error) {
	var ids []int64
	err := s.db.WithContext(ctx).Table("ip_block").
		Where("ip_or_cidr = ? AND source = ? AND revoked_at IS NULL AND expires_at > ?", ipOrCIDR, SourceManual, now).
		Order("id ASC").
		Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// List implements Store.
func (s *GormStore) List(ctx context.Context, f ListFilter, now string, page, perPage int) ([]BlockRow, int64, error) {
	q := s.db.WithContext(ctx).Table("ip_block")
	if f.Source != nil {
		q = q.Where("source = ?", *f.Source)
	}
	if f.Active != nil {
		if *f.Active {
			q = q.Where("revoked_at IS NULL AND expires_at > ?", now)
		} else {
			q = q.Where("revoked_at IS NOT NULL OR expires_at <= ?", now)
		}
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 1
	}
	var rows []BlockRow
	err := q.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
