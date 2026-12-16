package seopush

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// gormStore is the GORM-backed Store over the `seo_push_task` and
// `seo_push_quota_lock` tables. RegisterTask/RegisterBatch reproduce v11's
// quota-serialization: they first upsert the "today" quota_date lock row
// (INSERT ... ON DUPLICATE KEY UPDATE quota_date = quota_date) so a certainly-
// existing row can be locked, then SELECT ... FOR UPDATE that row, then count
// the domain's today-rows with a locked read (COUNT ... FOR UPDATE) so the
// count always reflects the latest committed data, then insert.
type gormStore struct{ db *gorm.DB }

// NewStore returns a Store backed by db.
func NewStore(db *gorm.DB) Store { return &gormStore{db: db} }

// RegisterTask implements Store.
func (s *gormStore) RegisterTask(ctx context.Context, p NewTask, quota int, now time.Time) (Task, error) {
	var row Task
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		from, to := todayRange(now)
		used, err := lockQuotaAndCount(tx, p.Domain, from, to, now)
		if err != nil {
			return err
		}
		if used >= int64(quota) {
			return &QuotaExhaustedError{RetryAfter: to.Sub(now)}
		}
		row = Task{
			Endpoint:  p.Endpoint,
			URL:       p.URL,
			Domain:    p.Domain,
			Status:    StatusQueued,
			AdminID:   p.AdminID,
			CreatedAt: now,
			UpdatedAt: now,
		}
		return tx.Create(&row).Error
	})
	if err != nil {
		return Task{}, err
	}
	return row, nil
}

// RegisterBatch implements Store.
func (s *gormStore) RegisterBatch(ctx context.Context, targets []BatchTarget, endpoint string, adminID *int64, quota int, now time.Time) ([]Task, []BatchSite, error) {
	var accepted []Task
	sites := make([]BatchSite, len(targets))

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		from, to := todayRange(now)
		for i, t := range targets {
			used, err := lockQuotaAndCount(tx, t.Domain, from, to, now)
			if err != nil {
				return err
			}
			site := BatchSite{QuotaLeft: maxInt(0, quota-int(used))}
			for _, url := range t.URLs {
				if used+int64(site.Accepted) >= int64(quota) {
					site.Skipped++
					continue
				}
				row := Task{
					Endpoint:  endpoint,
					URL:       url,
					Domain:    t.Domain,
					Status:    StatusQueued,
					AdminID:   adminID,
					CreatedAt: now,
					UpdatedAt: now,
				}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
				accepted = append(accepted, row)
				site.Accepted++
				site.QuotaLeft = maxInt(0, quota-int(used)-site.Accepted)
			}
			sites[i] = site
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return accepted, sites, nil
}

// lockQuotaAndCount upserts and locks the "today" quota_date row, then counts
// the domain's today-rows with a locked read (v11 lockQuotaAndCountToday).
// Both statements use clause.Locking{Strength: "UPDATE"}; on MySQL the locked
// read is what guarantees the count reflects the latest committed rows despite
// REPEATABLE READ's consistent-read snapshot, and the row lock (not a range
// gap lock) is what avoids the empty-range deadlock.
func lockQuotaAndCount(tx *gorm.DB, domain string, from, to time.Time, now time.Time) (int64, error) {
	lock := QuotaLock{QuotaDate: quotaDate(now)}
	// INSERT ... ON DUPLICATE KEY UPDATE quota_date = quota_date: ensure the
	// row exists (idempotent; the update is a no-op on the primary key).
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "quota_date"}},
		DoUpdates: clause.AssignmentColumns([]string{"quota_date"}),
	}).Create(&lock).Error; err != nil {
		return 0, err
	}

	// Lock the certainly-existing row (row lock, serializes today's registers).
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("quota_date = ?", quotaDate(now)).
		First(&QuotaLock{}).Error; err != nil {
		return 0, err
	}

	// Locked read of the domain's today-rows (always latest committed data).
	var used int64
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Model(&Task{}).
		Where("domain = ? AND created_at >= ? AND created_at < ?", domain, from, to).
		Count(&used).Error; err != nil {
		return 0, err
	}
	return used, nil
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
func (s *gormStore) ListTasks(ctx context.Context, page, perPage int, status *Status, endpoint string) ([]Task, int64, error) {
	q := s.db.WithContext(ctx).Model(&Task{})
	if status != nil {
		q = q.Where("status = ?", *status)
	}
	if endpoint != "" {
		q = q.Where("endpoint = ?", endpoint)
	}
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

// CountToday implements Store.
func (s *gormStore) CountToday(ctx context.Context, domain string, from, to time.Time) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Task{}).
		Where("domain = ? AND created_at >= ? AND created_at < ?", domain, from, to).
		Count(&n).Error
	return n, err
}

// CountTodayAll implements Store.
func (s *gormStore) CountTodayAll(ctx context.Context, from, to time.Time) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Task{}).
		Where("created_at >= ? AND created_at < ?", from, to).
		Count(&n).Error
	return n, err
}
