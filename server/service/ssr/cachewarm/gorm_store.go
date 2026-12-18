package cachewarm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// gormStore is the GORM-backed Store over the `static_warm_task` and
// `static_warm_lock` tables. RegisterTask reproduces v11's single-run
// serialization: SELECT ... FOR UPDATE the certainly-existing lock row, reject
// when running, otherwise insert the queued task and flip the lock to running
// in the same transaction.
type gormStore struct{ db *gorm.DB }

// NewStore returns a Store backed by db.
func NewStore(db *gorm.DB) Store { return &gormStore{db: db} }

// RegisterTask implements Store.
func (s *gormStore) RegisterTask(ctx context.Context, p NewTask, now time.Time) (Task, error) {
	var row Task
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lock Lock
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("lock_key = ?", lockKey).
			First(&lock).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			// v11 throws RuntimeException when the seeded lock row is missing.
			return fmt.Errorf("cachewarm: static_warm_lock 缺少唯一一行，迁移未正确执行")
		} else if err != nil {
			return err
		}
		if lock.Status == lockStatusRunning {
			return ErrStaticWarmAlreadyRunning
		}

		tp := p.TotalPlanned
		row = Task{
			Status:       StatusQueued,
			RequestedBy:  p.AdminID,
			URLs:         datatypes.JSONSlice[string](p.URLs),
			ForceRefresh: p.ForceRefresh,
			TotalPlanned: &tp,
			SuccessCount: 0,
			FailedCount:  0,
			CreatedAt:    now,
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}

		id := row.ID
		return tx.Model(&Lock{}).Where("lock_key = ?", lockKey).Updates(map[string]any{
			"status":          lockStatusRunning,
			"current_task_id": &id,
			"updated_at":      now,
		}).Error
	})
	if err != nil {
		return Task{}, err
	}
	return row, nil
}

// MarkRegisterFailed implements Store.
func (s *gormStore) MarkRegisterFailed(ctx context.Context, id int64, message string, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&Task{}).Where("id = ?", id).Updates(map[string]any{
			"status":        StatusFailed,
			"error_message": message,
			"finished_at":   now,
		}).Error; err != nil {
			return err
		}
		// Release the lock only if it still points at this task (mirrors v11
		// releaseLock's current_task_id guard).
		return tx.Model(&Lock{}).
			Where("lock_key = ? AND current_task_id = ?", lockKey, id).
			Updates(map[string]any{
				"status":          lockStatusIdle,
				"current_task_id": nil,
				"updated_at":      now,
			}).Error
	})
}

// FindTask implements Store.
func (s *gormStore) FindTask(ctx context.Context, id int64) (*Task, error) {
	var row Task
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// ListTasks implements Store.
func (s *gormStore) ListTasks(ctx context.Context, page, perPage int) ([]Task, int64, error) {
	q := s.db.WithContext(ctx).Model(&Task{})
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, perPage = normalizePage(page, perPage)
	var rows []Task
	if err := q.Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
