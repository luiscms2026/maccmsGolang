package metricflushminute

import (
	"context"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MinuteRow is one row to write into metric_minute. SumValue/MaxValue/MinValue
// are nil when the underlying column is NULL (a pure counter has NULL
// sum/max/min; a duration histogram has NULL max/min).
type MinuteRow struct {
	Metric      string
	Tag         string
	BucketStart string // "Y-m-d H:i:s", seconds always 00
	EventCount  int64
	SumValue    *float64
	MaxValue    *float64
	MinValue    *float64
}

// Store is the persistence boundary for the metric_minute table. A GORM adapter
// writes the real v11 table in production; MemoryStore backs tests and local
// development only (it is not shared across processes).
type Store interface {
	// ReplaceBucket replaces every metric_minute row whose bucket_start equals
	// bucketStart with rows, inside one transaction (v11 persistMinutes: DELETE
	// the bucket's rows then INSERT ... ON DUPLICATE KEY UPDATE on the
	// (metric, tag, bucket_start) unique key). It is idempotent — re-running the
	// same minute overwrites, never duplicates.
	ReplaceBucket(ctx context.Context, bucketStart string, rows []MinuteRow) error
}

// minuteRow is the GORM model for the v11 metric_minute table (migration
// 20261008605001 + 20261010743001). The unique key uk_metric_tag_bucket is
// (metric, tag, bucket_start); there is no soft-delete and no updated_at column
// (the minute table carries created_at only), so neither is declared here.
type minuteRow struct {
	ID          uint64    `gorm:"column:id;primaryKey;autoIncrement"`
	Metric      string    `gorm:"column:metric;type:varchar(64);not null"`
	Tag         string    `gorm:"column:tag;type:varchar(191);not null;default:''"`
	BucketStart string    `gorm:"column:bucket_start;type:datetime;not null"`
	EventCount  int64     `gorm:"column:event_count;type:bigint unsigned;not null;default:0"`
	SumValue    *float64  `gorm:"column:sum_value;type:double"`
	MaxValue    *float64  `gorm:"column:max_value;type:double"`
	MinValue    *float64  `gorm:"column:min_value;type:double"`
	CreatedAt   time.Time `gorm:"column:created_at;type:datetime;not null"`
}

// TableName pins the model to v11's metric_minute table.
func (minuteRow) TableName() string { return "metric_minute" }

// GormStore adapts Store to a *gorm.DB over the v11 metric_minute table. The
// table itself is created by migrations (not here). The delete-then-upsert
// mirrors v11 MetricRollupService::persistMinutes; the ON DUPLICATE KEY UPDATE
// on (metric, tag, bucket_start) is the second line of defense so a concurrent
// writer (e.g. the hourly metric:rollup backfill) that inserts the same bucket
// between our DELETE and INSERT is overwritten instead of raising a duplicate
// key error. The v11 MySQL named-lock serialization (GET_LOCK, issue #1751) is
// a wiring concern left to the integrator; the unique-key upsert alone keeps
// single-writer and rolling-deploy behaviour idempotent.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db. A nil db is fail-closed:
// ReplaceBucket returns an error rather than panicking.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var _ Store = (*GormStore)(nil)

// ReplaceBucket implements Store.
func (s *GormStore) ReplaceBucket(ctx context.Context, bucketStart string, rows []MinuteRow) error {
	if s.db == nil {
		return fmt.Errorf("%w: nil database (not wired)", ErrStoreUnavailable)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bucket_start = ?", bucketStart).Delete(&minuteRow{}).Error; err != nil {
			return fmt.Errorf("%w: delete bucket %s: %v", ErrStoreUnavailable, bucketStart, err)
		}
		now := time.Now()
		for _, r := range rows {
			m := minuteRow{
				Metric:      r.Metric,
				Tag:         r.Tag,
				BucketStart: r.BucketStart,
				EventCount:  r.EventCount,
				SumValue:    r.SumValue,
				MaxValue:    r.MaxValue,
				MinValue:    r.MinValue,
				CreatedAt:   now,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "metric"}, {Name: "tag"}, {Name: "bucket_start"}},
				DoUpdates: clause.AssignmentColumns([]string{"event_count", "sum_value", "max_value", "min_value"}),
			}).Create(&m).Error; err != nil {
				return fmt.Errorf("%w: upsert bucket %s: %v", ErrStoreUnavailable, bucketStart, err)
			}
		}
		return nil
	})
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data. It
// faithfully replaces a bucket's rows on each ReplaceBucket call.
type MemoryStore struct {
	mu      sync.Mutex
	buckets map[string][]MinuteRow
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{buckets: make(map[string][]MinuteRow)}
}

var _ Store = (*MemoryStore)(nil)

// ReplaceBucket implements Store.
func (m *MemoryStore) ReplaceBucket(_ context.Context, bucketStart string, rows []MinuteRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]MinuteRow, len(rows))
	copy(cp, rows)
	m.buckets[bucketStart] = cp
	return nil
}

// Seed pre-loads a bucket's rows (test helper; used to assert that an empty
// flush does not delete previously-persisted rows).
func (m *MemoryStore) Seed(bucketStart string, rows []MinuteRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]MinuteRow, len(rows))
	copy(cp, rows)
	m.buckets[bucketStart] = cp
}

// Rows returns the currently-stored rows for a bucket (test helper).
func (m *MemoryStore) Rows(bucketStart string) []MinuteRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]MinuteRow, len(m.buckets[bucketStart]))
	copy(cp, m.buckets[bucketStart])
	return cp
}
