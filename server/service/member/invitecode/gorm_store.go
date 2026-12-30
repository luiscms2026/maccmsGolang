package invitecode

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type GormStore struct{ db *gorm.DB }

func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

func (store *GormStore) CurrentCode(ctx context.Context, userID uint32) (string, bool, error) {
	var code string
	result := store.db.WithContext(ctx).Table("user").Select("invite_code").Where("id = ?", userID).Scan(&code)
	return code, result.RowsAffected == 1, result.Error
}

func (store *GormStore) CodeTaken(ctx context.Context, candidate string) (bool, error) {
	var count int64
	err := store.db.WithContext(ctx).Table("user").Where("invite_code = ?", candidate).Count(&count).Error
	return count > 0, err
}

func (store *GormStore) AssignIfEmpty(ctx context.Context, userID uint32, candidate string) (int64, error) {
	var affected int64
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing []uint32
		if err := tx.Table("user").Clauses(clause.Locking{Strength: "UPDATE"}).Where("invite_code = ?", candidate).Pluck("id", &existing).Error; err != nil || len(existing) > 0 {
			return err
		}
		result := tx.Table("user").Where("id = ? AND invite_code = ''", userID).Updates(map[string]any{"invite_code": candidate, "updated_at": gorm.Expr("CURRENT_TIMESTAMP")})
		affected = result.RowsAffected
		return result.Error
	})
	return affected, err
}

func (store *GormStore) downline(ctx context.Context, userID uint32, level int) (*gorm.DB, error) {
	if level < 1 || level > 3 {
		return nil, errors.New("invitecode: invalid level")
	}
	column := []string{"pid", "pid_2", "pid_3"}[level-1]
	return store.db.WithContext(ctx).Table("user").Where(column+" = ?", userID), nil
}

func (store *GormStore) CountDownline(ctx context.Context, userID uint32, level int) (int64, error) {
	query, err := store.downline(ctx, userID, level)
	if err != nil {
		return 0, err
	}
	var total int64
	err = query.Count(&total).Error
	return total, err
}

func (store *GormStore) ListDownline(ctx context.Context, userID uint32, level, offset, limit int) ([]Invitee, error) {
	query, err := store.downline(ctx, userID, level)
	if err != nil {
		return nil, err
	}
	var rows []Invitee
	err = query.Select("id, nick_name, created_at").Order("created_at DESC, id DESC").Offset(offset).Limit(limit).Scan(&rows).Error
	return rows, err
}
