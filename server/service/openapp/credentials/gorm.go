package credentials

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// openAppRow is the GORM scan/write shape of the `open_app` table, mirroring
// database/migrations/20260920000101_create_open_app_table.php: PK `id`
// (unsigned bigint, identity), UK `idx_app_key` on app_key, status index
// idx_status. There is deliberately no DeletedAt field — delete is a hard
// delete (v11: open_app has no soft delete). Scope is stored as a JSON-array
// TEXT and (de)serialized by toRow/fromRow.
type openAppRow struct {
	ID           uint64  `gorm:"column:id;primaryKey"`
	Name         string  `gorm:"column:name"`
	AppKey       string  `gorm:"column:app_key;uniqueIndex:idx_app_key"`
	AppSecret    string  `gorm:"column:app_secret"`
	Status       int8    `gorm:"column:status;index:idx_status"`
	Scope        string  `gorm:"column:scope"`
	DailyQuota   int     `gorm:"column:daily_quota"`
	Remark       string  `gorm:"column:remark"`
	LastCalledAt *string `gorm:"column:last_called_at"`
	CreatedAt    string  `gorm:"column:created_at"`
	UpdatedAt    string  `gorm:"column:updated_at"`
}

// TableName pins the model to v11's open_app table name.
func (openAppRow) TableName() string { return "open_app" }

// Store is the GORM Store adapter: it binds Service to the real open_app table
// and owns the three persistence concerns the slice leaves to the adapter:
//  1. the app_key unique insert (v11 insertGetId, MySQL 1062 → ErrDuplicateKey);
//  2. each write's SELECT ... FOR UPDATE of the target row (v11 ->lock(true));
//  3. the DeadlockRetry wrapper around the whole transaction (v11
//     DeadlockRetry::run, up to 3 attempts on MySQL 1213 / SQLSTATE 40001).
//
// FOR UPDATE is emitted on MySQL; the SQLite dialector strips it (SQLite has no
// row-level locking) while still serializing writers through its own write lock
// — the same convention as service/cmsadmin/superadmin and service/social/follow.
type GormStore struct {
	db *gorm.DB
}

// NewStore returns a Store backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time assertion that Store satisfies the Store interface.
var _ Store = (*GormStore)(nil)

// List implements Store.
func (s *GormStore) List(ctx context.Context) ([]Row, error) {
	var rows []openAppRow
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Row, 0, len(rows))
	for i := range rows {
		r, err := toRow(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, nil
}

// Find implements Store.
func (s *GormStore) Find(ctx context.Context, id uint64) (*Row, error) {
	var row openAppRow
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error
	switch {
	case err == nil:
		return toRow(&row)
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

// Insert implements Store.
func (s *GormStore) Insert(ctx context.Context, r Row) (uint64, error) {
	row, err := fromRow(r)
	if err != nil {
		return 0, err
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		if isDuplicateKey(err) {
			return 0, ErrDuplicateKey
		}
		return 0, err
	}
	return row.ID, nil
}

// LockAndUpdate implements Store.
func (s *GormStore) LockAndUpdate(ctx context.Context, id uint64, patch Patch) error {
	return s.lockAndMutate(ctx, id, func(tx *gorm.DB, _ *openAppRow) error {
		if patch.Empty() {
			return nil
		}
		updates := map[string]any{"updated_at": patch.UpdatedAt}
		if patch.Name != nil {
			updates["name"] = *patch.Name
		}
		if patch.Scope != nil {
			v, err := marshalScope(*patch.Scope)
			if err != nil {
				return err
			}
			updates["scope"] = v
		}
		if patch.DailyQuota != nil {
			updates["daily_quota"] = *patch.DailyQuota
		}
		if patch.Remark != nil {
			updates["remark"] = *patch.Remark
		}
		return tx.Model(&openAppRow{}).Where("id = ?", id).Updates(updates).Error
	})
}

// LockAndUpdateStatus implements Store.
func (s *GormStore) LockAndUpdateStatus(ctx context.Context, id uint64, status int8, updatedAt string) error {
	return s.lockAndMutate(ctx, id, func(tx *gorm.DB, _ *openAppRow) error {
		return tx.Model(&openAppRow{}).Where("id = ?", id).
			Updates(map[string]any{"status": status, "updated_at": updatedAt}).Error
	})
}

// LockAndResetSecret implements Store.
func (s *GormStore) LockAndResetSecret(ctx context.Context, id uint64, protected, updatedAt string) error {
	return s.lockAndMutate(ctx, id, func(tx *gorm.DB, _ *openAppRow) error {
		return tx.Model(&openAppRow{}).Where("id = ?", id).
			Updates(map[string]any{"app_secret": protected, "updated_at": updatedAt}).Error
	})
}

// LockAndDelete implements Store.
func (s *GormStore) LockAndDelete(ctx context.Context, id uint64) error {
	return s.lockAndMutate(ctx, id, func(tx *gorm.DB, _ *openAppRow) error {
		return tx.Where("id = ?", id).Delete(&openAppRow{}).Error
	})
}

// lockAndMutate runs mutate inside one transaction that first locks the row
// with SELECT ... FOR UPDATE (v11 ->lock(true)), folding gorm.ErrRecordNotFound
// into ErrNotFound. The whole transaction is wrapped in the shared deadlock
// retry (v11 DeadlockRetry::run).
func (s *GormStore) lockAndMutate(ctx context.Context, id uint64, mutate func(tx *gorm.DB, row *openAppRow) error) error {
	return runWithDeadlockRetry(ctx, s.db, func(tx *gorm.DB) error {
		var row openAppRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).
			Take(&row).Error
		switch {
		case err == nil:
			return mutate(tx, &row)
		case errors.Is(err, gorm.ErrRecordNotFound):
			return ErrNotFound
		default:
			return err
		}
	})
}

// toRow projects a stored openAppRow into the domain Row, decoding the JSON
// scope column.
func toRow(r *openAppRow) (*Row, error) {
	scope, err := unmarshalScope(r.Scope)
	if err != nil {
		return nil, err
	}
	return &Row{
		ID:           r.ID,
		Name:         r.Name,
		AppKey:       r.AppKey,
		AppSecret:    r.AppSecret,
		Status:       r.Status,
		Scope:        scope,
		DailyQuota:   r.DailyQuota,
		Remark:       r.Remark,
		LastCalledAt: r.LastCalledAt,
		CreatedAt:    r.CreatedAt,
		UpdatedAt:    r.UpdatedAt,
	}, nil
}

// fromRow projects a domain Row into the stored openAppRow shape, encoding the
// JSON scope column.
func fromRow(r Row) (*openAppRow, error) {
	scope, err := marshalScope(r.Scope)
	if err != nil {
		return nil, err
	}
	return &openAppRow{
		ID:           r.ID,
		Name:         r.Name,
		AppKey:       r.AppKey,
		AppSecret:    r.AppSecret,
		Status:       r.Status,
		Scope:        scope,
		DailyQuota:   r.DailyQuota,
		Remark:       r.Remark,
		LastCalledAt: r.LastCalledAt,
		CreatedAt:    r.CreatedAt,
		UpdatedAt:    r.UpdatedAt,
	}, nil
}

// marshalScope encodes the scope list as a JSON array text (v11 json_encode).
func marshalScope(scope []string) (string, error) {
	if scope == nil {
		scope = []string{}
	}
	b, err := json.Marshal(scope)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// unmarshalScope decodes the scope JSON array text; empty/null yields an empty
// slice.
func unmarshalScope(s string) ([]string, error) {
	if s == "" || s == "null" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// isDuplicateKey reports whether err is a MySQL unique-key violation (error
// 1062), mirroring the v11 DuplicateException the app_key insert path catches.
// SQLite (tests) surfaces a different constraint error and is not routed here —
// the app_key unique-conflict retry is exercised through MemoryStore instead.
func isDuplicateKey(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1062
	}
	return false
}

// deadlockRetryLimit mirrors v11 DeadlockRetry::RETRY_LIMIT.
const deadlockRetryLimit = 3

// runWithDeadlockRetry runs work inside a single transaction and retries the
// whole transaction up to deadlockRetryLimit times when it fails with a
// retryable deadlock / serialization failure (MySQL 1213 / SQLSTATE 40001),
// mirroring v11 app/common/util/DeadlockRetry::run. This adapter always owns
// the outermost transaction (Store is constructed from a plain *gorm.DB, never
// from an in-flight tx), so the retry is always safe.
func runWithDeadlockRetry(ctx context.Context, db *gorm.DB, work func(tx *gorm.DB) error) error {
	for attempt := 1; ; attempt++ {
		err := db.WithContext(ctx).Transaction(work)
		if err == nil || !isDeadlock(err) || attempt >= deadlockRetryLimit {
			return err
		}
		time.Sleep(deadlockBackoff(attempt))
	}
}

// isDeadlock reports whether err is a retryable InnoDB deadlock (MySQL error
// 1213) or serialization failure (SQLSTATE 40001), mirroring v11
// DeadlockRetry::isDeadlock.
func isDeadlock(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1213 || string(me.SQLState[:]) == "40001"
	}
	return false
}

// deadlockBackoff returns the v11 retry backoff: a random 5-20ms sleep scaled
// by the attempt number (v11 usleep(random_int(5000, 20000) * attempt)).
func deadlockBackoff(attempt int) time.Duration {
	us := (5000 + rand.IntN(15001)) * attempt
	return time.Duration(us) * time.Microsecond
}
