package metricrollup

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// dateTimeLayout mirrors v11 date('Y-m-d H:i:s'); dateLayout mirrors
// date('Y-m-d').
const (
	dateTimeLayout = "2006-01-02 15:04:05"
	dateLayout     = "2006-01-02"
)

// dayRollupPageSize is the per-page (metric, tag) group count when aggregating
// metric_hour into metric_day (v11 MetricRollupService::DAY_ROLLUP_PAGE_SIZE).
// A day can hold hundreds of thousands of hour rows; paging by tag keeps memory
// bounded regardless of data volume.
const dayRollupPageSize = 1000

// HourRow is one row to write into metric_hour. SumValue/MaxValue/MinValue are
// nil when the underlying column is NULL (a pure counter has NULL sum/max/min;
// a duration histogram has NULL max/min). MinuteCount is the number of minutes
// in the hour where the group had at least one observation (v10 sample_cnt,
// always >= 1 for rows this package writes).
type HourRow struct {
	Metric      string
	Tag         string
	EventCount  int64
	SumValue    *float64
	MaxValue    *float64
	MinValue    *float64
	MinuteCount int64
}

// MinuteRow is one row to write into metric_minute (the per-minute backfill
// the rollup performs after the hour aggregation, v11 persistMinutes).
type MinuteRow struct {
	Metric      string
	Tag         string
	BucketStart string // "Y-m-d H:i:s", seconds always 00
	EventCount  int64
	SumValue    *float64
	MaxValue    *float64
	MinValue    *float64
}

// DayRow is one aggregated metric_day row (the result of grouping metric_hour
// by tag). Metric is assigned by the store's day-replace path (it is the same
// for every row of a page). MinuteCount is SUM(minute_count) and is nil when
// every source hour row had a NULL minute_count (rows written before the
// column existed).
type DayRow struct {
	Metric      string   `gorm:"column:metric"`
	Tag         string   `gorm:"column:tag"`
	EventCount  int64    `gorm:"column:event_count"`
	SumValue    *float64 `gorm:"column:sum_value"`
	MaxValue    *float64 `gorm:"column:max_value"`
	MinValue    *float64 `gorm:"column:min_value"`
	MinuteCount *int64   `gorm:"column:minute_count"`
}

// Store is the persistence boundary for the metric_minute / metric_hour /
// metric_day tables. A GORM adapter writes the real v11 tables in production;
// MemoryStore backs tests and local development only (not shared across
// processes).
type Store interface {
	// ReplaceHour replaces every metric_hour row whose bucket_start equals
	// bucketStart with rows, inside one transaction (v11 rollupHour: DELETE the
	// bucket's rows then INSERT ... ON DUPLICATE KEY UPDATE on the (metric, tag,
	// bucket_start) unique key). It is idempotent — re-running the same hour
	// overwrites, never duplicates.
	ReplaceHour(ctx context.Context, bucketStart string, rows []HourRow) error

	// ReplaceBucket replaces every metric_minute row whose bucket_start equals
	// bucketStart with rows, inside one transaction (v11 persistMinutes). It is
	// idempotent.
	ReplaceBucket(ctx context.Context, bucketStart string, rows []MinuteRow) error

	// ReplaceDayFromHours rebuilds metric_day for bucketDate from metric_hour
	// rows in [from, to) in one transaction (v11 rollupDay): DELETE the day's
	// rows then INSERT the per-(metric, tag) aggregates (SUM event_count /
	// SUM sum_value / MAX max_value / MIN min_value / SUM minute_count, grouped
	// by tag, paged). It returns the number of (metric, tag) groups written.
	ReplaceDayFromHours(ctx context.Context, bucketDate, from, to string) (int64, error)
}

// hourRowModel is the GORM model for the v11 metric_hour table (migration
// 20260921000201 + 20261003000301 + 20261010743001). The unique key
// uk_metric_tag_bucket is (metric, tag, bucket_start); no soft delete.
// computed_at/created_at/updated_at are DATETIME columns rendered as
// "Y-m-d H:i:s" text.
type hourRowModel struct {
	ID          uint64   `gorm:"column:id;primaryKey;autoIncrement"`
	Metric      string   `gorm:"column:metric;type:varchar(64);not null"`
	Tag         string   `gorm:"column:tag;type:varchar(191);not null;default:''"`
	BucketStart string   `gorm:"column:bucket_start;type:datetime;not null"`
	EventCount  int64    `gorm:"column:event_count;type:bigint unsigned;not null;default:0"`
	SumValue    *float64 `gorm:"column:sum_value;type:double"`
	MaxValue    *float64 `gorm:"column:max_value;type:double"`
	MinValue    *float64 `gorm:"column:min_value;type:double"`
	MinuteCount *int64   `gorm:"column:minute_count;type:int unsigned"`
	ComputedAt  string   `gorm:"column:computed_at;type:datetime;not null"`
	CreatedAt   string   `gorm:"column:created_at;type:datetime;not null"`
	UpdatedAt   string   `gorm:"column:updated_at;type:datetime;not null"`
}

// TableName pins the model to v11's metric_hour table.
func (hourRowModel) TableName() string { return "metric_hour" }

// minuteRowModel is the GORM model for the v11 metric_minute table (migration
// 20261008605001 + 20261010743001). It carries created_at only (no
// computed_at/updated_at), like the v11 schema.
type minuteRowModel struct {
	ID          uint64   `gorm:"column:id;primaryKey;autoIncrement"`
	Metric      string   `gorm:"column:metric;type:varchar(64);not null"`
	Tag         string   `gorm:"column:tag;type:varchar(191);not null;default:''"`
	BucketStart string   `gorm:"column:bucket_start;type:datetime;not null"`
	EventCount  int64    `gorm:"column:event_count;type:bigint unsigned;not null;default:0"`
	SumValue    *float64 `gorm:"column:sum_value;type:double"`
	MaxValue    *float64 `gorm:"column:max_value;type:double"`
	MinValue    *float64 `gorm:"column:min_value;type:double"`
	CreatedAt   string   `gorm:"column:created_at;type:datetime;not null"`
}

// TableName pins the model to v11's metric_minute table.
func (minuteRowModel) TableName() string { return "metric_minute" }

// dayRowModel is the GORM model for the v11 metric_day table (migration
// 20260921000202 + 20261003000301 + 20261010743001). The unique key
// uk_metric_tag_bucket_date is (metric, tag, bucket_date).
type dayRowModel struct {
	ID          uint64   `gorm:"column:id;primaryKey;autoIncrement"`
	Metric      string   `gorm:"column:metric;type:varchar(64);not null"`
	Tag         string   `gorm:"column:tag;type:varchar(191);not null;default:''"`
	BucketDate  string   `gorm:"column:bucket_date;type:date;not null"`
	EventCount  int64    `gorm:"column:event_count;type:bigint unsigned;not null;default:0"`
	SumValue    *float64 `gorm:"column:sum_value;type:double"`
	MaxValue    *float64 `gorm:"column:max_value;type:double"`
	MinValue    *float64 `gorm:"column:min_value;type:double"`
	MinuteCount *int64   `gorm:"column:minute_count;type:int unsigned"`
	ComputedAt  string   `gorm:"column:computed_at;type:datetime;not null"`
	CreatedAt   string   `gorm:"column:created_at;type:datetime;not null"`
	UpdatedAt   string   `gorm:"column:updated_at;type:datetime;not null"`
}

// TableName pins the model to v11's metric_day table.
func (dayRowModel) TableName() string { return "metric_day" }

// hourUpsertCols / dayUpsertCols are the columns overwritten when the unique
// key is already present (v11 UPSERT_HOUR_FIELDS / UPSERT_DAY_FIELDS). created_at
// is deliberately excluded — the upsert is only the second line of defense
// against a concurrent writer in the DELETE→INSERT window, and the first-write
// timestamp is preserved (v11 comment「created_at 故意不覆盖」).
var (
	hourUpsertCols = []string{"event_count", "sum_value", "max_value", "min_value", "minute_count", "computed_at", "updated_at"}
	dayUpsertCols  = []string{"event_count", "sum_value", "max_value", "min_value", "minute_count", "computed_at", "updated_at"}
)

// GormStore adapts Store to a *gorm.DB over the v11 metric_minute / metric_hour
// / metric_day tables. The tables themselves are created by migrations (not
// here). The delete-then-upsert mirrors v11 MetricRollupService; the
// ON DUPLICATE KEY UPDATE on the unique key is the second line of defense so a
// concurrent writer (e.g. the every-minute metric:flush-minute) that inserts
// the same bucket between our DELETE and INSERT is overwritten instead of
// raising a duplicate-key error. The v11 MySQL named-lock serialization
// (GET_LOCK, issue #1751) is a wiring concern left to the integrator; the
// unique-key upsert alone keeps single-writer and rolling-deploy behaviour
// idempotent.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db. A nil db is fail-closed:
// writes return an error rather than panicking.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var _ Store = (*GormStore)(nil)

// ReplaceHour implements Store.
func (s *GormStore) ReplaceHour(ctx context.Context, bucketStart string, rows []HourRow) error {
	if s.db == nil {
		return fmt.Errorf("%w: nil database (not wired)", ErrStoreUnavailable)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bucket_start = ?", bucketStart).Delete(&hourRowModel{}).Error; err != nil {
			return fmt.Errorf("%w: delete hour bucket %s: %v", ErrStoreUnavailable, bucketStart, err)
		}
		now := time.Now().Format(dateTimeLayout)
		for _, r := range rows {
			m := hourRowModel{
				Metric:      r.Metric,
				Tag:         r.Tag,
				BucketStart: bucketStart,
				EventCount:  r.EventCount,
				SumValue:    r.SumValue,
				MaxValue:    r.MaxValue,
				MinValue:    r.MinValue,
				MinuteCount: intPtr(r.MinuteCount),
				ComputedAt:  now,
				CreatedAt:   now,
				UpdatedAt:   now,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "metric"}, {Name: "tag"}, {Name: "bucket_start"}},
				DoUpdates: clause.AssignmentColumns(hourUpsertCols),
			}).Create(&m).Error; err != nil {
				return fmt.Errorf("%w: upsert hour bucket %s: %v", ErrStoreUnavailable, bucketStart, err)
			}
		}
		return nil
	})
}

// ReplaceBucket implements Store.
func (s *GormStore) ReplaceBucket(ctx context.Context, bucketStart string, rows []MinuteRow) error {
	if s.db == nil {
		return fmt.Errorf("%w: nil database (not wired)", ErrStoreUnavailable)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bucket_start = ?", bucketStart).Delete(&minuteRowModel{}).Error; err != nil {
			return fmt.Errorf("%w: delete minute bucket %s: %v", ErrStoreUnavailable, bucketStart, err)
		}
		now := time.Now().Format(dateTimeLayout)
		for _, r := range rows {
			m := minuteRowModel{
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
				return fmt.Errorf("%w: upsert minute bucket %s: %v", ErrStoreUnavailable, bucketStart, err)
			}
		}
		return nil
	})
}

// ReplaceDayFromHours implements Store.
func (s *GormStore) ReplaceDayFromHours(ctx context.Context, bucketDate, from, to string) (int64, error) {
	if s.db == nil {
		return 0, fmt.Errorf("%w: nil database (not wired)", ErrStoreUnavailable)
	}
	var groups int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bucket_date = ?", bucketDate).Delete(&dayRowModel{}).Error; err != nil {
			return fmt.Errorf("%w: delete day bucket %s: %v", ErrStoreUnavailable, bucketDate, err)
		}

		var metrics []string
		if err := tx.Raw(
			"SELECT DISTINCT metric FROM metric_hour WHERE bucket_start >= ? AND bucket_start < ? ORDER BY metric ASC",
			from, to,
		).Scan(&metrics).Error; err != nil {
			return fmt.Errorf("%w: distinct day metrics: %v", ErrStoreUnavailable, err)
		}

		now := time.Now().Format(dateTimeLayout)
		for _, metric := range metrics {
			var lastTag *string
			for {
				page, err := aggregateHourPage(tx, metric, from, to, lastTag)
				if err != nil {
					return err
				}
				if len(page) == 0 {
					break
				}
				for i := range page {
					page[i].Metric = metric
					m := dayRowModel{
						Metric:      page[i].Metric,
						Tag:         page[i].Tag,
						BucketDate:  bucketDate,
						EventCount:  page[i].EventCount,
						SumValue:    page[i].SumValue,
						MaxValue:    page[i].MaxValue,
						MinValue:    page[i].MinValue,
						MinuteCount: page[i].MinuteCount,
						ComputedAt:  now,
						CreatedAt:   now,
						UpdatedAt:   now,
					}
					if err := tx.Clauses(clause.OnConflict{
						Columns:   []clause.Column{{Name: "metric"}, {Name: "tag"}, {Name: "bucket_date"}},
						DoUpdates: clause.AssignmentColumns(dayUpsertCols),
					}).Create(&m).Error; err != nil {
						return fmt.Errorf("%w: upsert day bucket %s: %v", ErrStoreUnavailable, bucketDate, err)
					}
				}
				groups += int64(len(page))
				t := page[len(page)-1].Tag
				lastTag = &t
				if len(page) < dayRollupPageSize {
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return groups, nil
}

// aggregateHourPage returns one page of (metric, tag) day aggregates from
// metric_hour for metric in [from, to), grouped by tag, ordered by tag. afterTag
// is nil on the first page (no tag lower-bound — an empty-string tag is a valid
// tag and must not be excluded); on later pages the tag is strictly greater
// than the last tag of the previous page (v11 rollupDayMetric: the `WHERE tag >
// ?` clause is added only after the first page). The SQL mirrors v11: SUM
// event_count / SUM sum_value / MAX max_value / MIN min_value /
// SUM minute_count. SUM over an all-NULL column stays NULL (the v11 NULL
// semantics, not 0).
func aggregateHourPage(tx *gorm.DB, metric, from, to string, afterTag *string) ([]DayRow, error) {
	query := `SELECT tag,
		SUM(event_count) AS event_count,
		SUM(sum_value) AS sum_value,
		MAX(max_value) AS max_value,
		MIN(min_value) AS min_value,
		SUM(minute_count) AS minute_count
	FROM metric_hour
	WHERE metric = ? AND bucket_start >= ? AND bucket_start < ?`
	args := []interface{}{metric, from, to}
	if afterTag != nil {
		query += ` AND tag > ?`
		args = append(args, *afterTag)
	}
	query += ` GROUP BY tag ORDER BY tag ASC LIMIT ?`
	args = append(args, dayRollupPageSize)

	var rows []DayRow
	if err := tx.Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("%w: aggregate day page: %v", ErrStoreUnavailable, err)
	}
	return rows, nil
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data. It
// faithfully emulates the replace semantics and the hour→day aggregation the
// GORM adapter provides.
type MemoryStore struct {
	mu      sync.Mutex
	hours   map[string][]HourRow   // bucket_start → rows
	minutes map[string][]MinuteRow // bucket_start → rows
	days    map[string][]DayRow    // bucket_date → rows
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		hours:   make(map[string][]HourRow),
		minutes: make(map[string][]MinuteRow),
		days:    make(map[string][]DayRow),
	}
}

var _ Store = (*MemoryStore)(nil)

// ReplaceHour implements Store.
func (m *MemoryStore) ReplaceHour(_ context.Context, bucketStart string, rows []HourRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hours[bucketStart] = cloneHourRows(rows)
	return nil
}

// ReplaceBucket implements Store.
func (m *MemoryStore) ReplaceBucket(_ context.Context, bucketStart string, rows []MinuteRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.minutes[bucketStart] = cloneMinuteRows(rows)
	return nil
}

// ReplaceDayFromHours implements Store: it deletes the day's rows and rebuilds
// them by aggregating the in-memory hour rows in [from, to), mirroring the SQL
// GROUP BY tag with SUM/MAX/MIN/SUM and NULL-preserving aggregation.
func (m *MemoryStore) ReplaceDayFromHours(_ context.Context, bucketDate, from, to string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.days[bucketDate] = nil

	// Aggregate hour rows in [from, to) grouped by metric|tag.
	type acc struct {
		metric      string
		tag         string
		eventCount  int64
		sumValue    *float64
		maxValue    *float64
		minValue    *float64
		minuteCount *int64
	}
	accs := make(map[string]*acc)
	for bs, rows := range m.hours {
		if bs < from || bs >= to {
			continue
		}
		for _, r := range rows {
			key := r.Metric + "|" + r.Tag
			a := accs[key]
			if a == nil {
				a = &acc{metric: r.Metric, tag: r.Tag}
				accs[key] = a
			}
			a.eventCount += r.EventCount
			if r.SumValue != nil {
				if a.sumValue == nil {
					z := 0.0
					a.sumValue = &z
				}
				*a.sumValue += *r.SumValue
			}
			if r.MaxValue != nil {
				if a.maxValue == nil || *r.MaxValue > *a.maxValue {
					a.maxValue = r.MaxValue
				}
			}
			if r.MinValue != nil {
				if a.minValue == nil || *r.MinValue < *a.minValue {
					a.minValue = r.MinValue
				}
			}
			if a.minuteCount == nil {
				z := int64(0)
				a.minuteCount = &z
			}
			*a.minuteCount += r.MinuteCount
		}
	}

	rows := make([]DayRow, 0, len(accs))
	for _, a := range accs {
		rows = append(rows, DayRow{
			Metric:      a.metric,
			Tag:         a.tag,
			EventCount:  a.eventCount,
			SumValue:    a.sumValue,
			MaxValue:    a.maxValue,
			MinValue:    a.minValue,
			MinuteCount: a.minuteCount,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Metric != rows[j].Metric {
			return rows[i].Metric < rows[j].Metric
		}
		return rows[i].Tag < rows[j].Tag
	})
	m.days[bucketDate] = rows
	return int64(len(rows)), nil
}

// SeedHour pre-loads an hour bucket's rows (test helper). It mirrors ReplaceHour
// without the replace semantics (append-friendly for test setup).
func (m *MemoryStore) SeedHour(bucketStart string, rows []HourRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hours[bucketStart] = cloneHourRows(rows)
}

// SeedMinute pre-loads a minute bucket's rows (test helper).
func (m *MemoryStore) SeedMinute(bucketStart string, rows []MinuteRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.minutes[bucketStart] = cloneMinuteRows(rows)
}

// HourRows returns the currently-stored hour rows for a bucket (test helper).
func (m *MemoryStore) HourRows(bucketStart string) []HourRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneHourRows(m.hours[bucketStart])
}

// MinuteRows returns the currently-stored minute rows for a bucket (test helper).
func (m *MemoryStore) MinuteRows(bucketStart string) []MinuteRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneMinuteRows(m.minutes[bucketStart])
}

// DayRows returns the currently-stored day rows for a bucket (test helper).
func (m *MemoryStore) DayRows(bucketDate string) []DayRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]DayRow, len(m.days[bucketDate]))
	copy(out, m.days[bucketDate])
	return out
}

func cloneHourRows(rows []HourRow) []HourRow {
	out := make([]HourRow, len(rows))
	copy(out, rows)
	return out
}

func cloneMinuteRows(rows []MinuteRow) []MinuteRow {
	out := make([]MinuteRow, len(rows))
	copy(out, rows)
	return out
}

func intPtr(v int64) *int64 { return &v }
