package dashboardrefresh

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// Store is the persistence boundary for the dashboard:refresh command body:
// the read side of the v11 content/member/collect_run/payment_order/metric_day
// tables. A GORM adapter implements it in production; MemoryStore backs tests
// and local development. The metric reads return values keyed by metric then
// "Y-m-d" date, omitting dates that have no aggregated row (so the service can
// render them as null, not zero).
type Store interface {
	// ContentCount returns the non-recycled row count of table
	// (recycled_at IS NULL). table is one of the summary content tables.
	ContentCount(ctx context.Context, table string) (int64, error)

	// MemberTotal returns the total user row count (no status filter).
	MemberTotal(ctx context.Context) (int64, error)

	// MemberNewToday returns the user count with created_at >= since
	// ("Y-m-d 00:00:00", local day start).
	MemberNewToday(ctx context.Context, since string) (int64, error)

	// MemberActive returns the active user count (status = 1).
	MemberActive(ctx context.Context) (int64, error)

	// CollectRunning returns the collect_run count with status = 1 (running).
	CollectRunning(ctx context.Context) (int64, error)

	// RegistrationsByDay returns user signups grouped by DATE(created_at)
	// within [start, end) ("Y-m-d H:i:s" bounds).
	RegistrationsByDay(ctx context.Context, start, end string) (map[string]int64, error)

	// PaymentsByDay returns SUM(price) for paid orders (status = 1) grouped by
	// DATE(created_at) within [start, end).
	PaymentsByDay(ctx context.Context, start, end string) (map[string]float64, error)

	// ContentAddedByDay returns non-recycled created rows of table grouped by
	// DATE(created_at) within [start, end).
	ContentAddedByDay(ctx context.Context, table, start, end string) (map[string]int64, error)

	// MetricSeriesByDay returns per-metric SUM(event_count) over metric_day
	// within bucket_date [startDate, endDate] (both "Y-m-d", inclusive).
	MetricSeriesByDay(ctx context.Context, metrics []string, startDate, endDate string) (map[string]map[string]int64, error)

	// MetricMaximaByDay returns per-metric MAX(max_value) over metric_day
	// within bucket_date [startDate, endDate] (both "Y-m-d", inclusive).
	MetricMaximaByDay(ctx context.Context, metrics []string, startDate, endDate string) (map[string]map[string]float64, error)
}

// GormStore adapts Store to a *gorm.DB over the v11 tables using raw SQL (the
// tables are created by migrations, not here). The grouped queries use
// DATE(created_at) so the returned day key is a plain "Y-m-d"; the metric_day
// reads group by (metric, bucket_date) and normalise the bucket back to the
// fixed-width "Y-m-d" (the same parseTime-normalisation concern as
// ops/metricquery: under parseTime=true the driver re-renders a DATE column as
// RFC3339 when scanned into a string).
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var _ Store = (*GormStore)(nil)

// knownContentTable reports whether table is one of the whitelisted content
// table literals. The table name is always a compile-time literal from the
// service, but the Store is public so a defensive whitelist keeps an arbitrary
// caller from ever reaching an injection-shaped table name.
func knownContentTable(table string) bool {
	for _, t := range summaryContentTables {
		if t == table {
			return true
		}
	}
	for _, t := range trendsContentTables {
		if t == table {
			return true
		}
	}
	return false
}

func countWhere(ctx context.Context, db *gorm.DB, table, where string, args ...any) (int64, error) {
	var n int64
	if err := db.WithContext(ctx).Table(table).Where(where, args...).Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

// ContentCount implements Store.
func (s *GormStore) ContentCount(ctx context.Context, table string) (int64, error) {
	if !knownContentTable(table) {
		return 0, fmt.Errorf("dashboardrefresh: unknown content table %q", table)
	}
	return countWhere(ctx, s.db, table, "recycled_at IS NULL")
}

// MemberTotal implements Store.
func (s *GormStore) MemberTotal(ctx context.Context) (int64, error) {
	return countWhere(ctx, s.db, "user", "1 = 1")
}

// MemberNewToday implements Store.
func (s *GormStore) MemberNewToday(ctx context.Context, since string) (int64, error) {
	return countWhere(ctx, s.db, "user", "created_at >= ?", since)
}

// MemberActive implements Store.
func (s *GormStore) MemberActive(ctx context.Context) (int64, error) {
	return countWhere(ctx, s.db, "user", "status = ?", 1)
}

// CollectRunning implements Store.
func (s *GormStore) CollectRunning(ctx context.Context) (int64, error) {
	return countWhere(ctx, s.db, "collect_run", "status = ?", 1)
}

type countByDayRow struct {
	D string `gorm:"column:d"`
	C int64  `gorm:"column:c"`
}

type sumByDayRow struct {
	D string   `gorm:"column:d"`
	S *float64 `gorm:"column:s"`
}

// RegistrationsByDay implements Store.
func (s *GormStore) RegistrationsByDay(ctx context.Context, start, end string) (map[string]int64, error) {
	var rows []countByDayRow
	err := s.db.WithContext(ctx).Raw(
		"SELECT DATE(created_at) AS d, COUNT(*) AS c FROM user WHERE created_at >= ? AND created_at < ? GROUP BY DATE(created_at)",
		start, end,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[normalizeDate(r.D)] = r.C
	}
	return out, nil
}

// PaymentsByDay implements Store.
func (s *GormStore) PaymentsByDay(ctx context.Context, start, end string) (map[string]float64, error) {
	var rows []sumByDayRow
	err := s.db.WithContext(ctx).Raw(
		"SELECT DATE(created_at) AS d, SUM(price) AS s FROM payment_order WHERE status = 1 AND created_at >= ? AND created_at < ? GROUP BY DATE(created_at)",
		start, end,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		v := 0.0
		if r.S != nil {
			v = *r.S
		}
		out[normalizeDate(r.D)] = v
	}
	return out, nil
}

// ContentAddedByDay implements Store.
func (s *GormStore) ContentAddedByDay(ctx context.Context, table, start, end string) (map[string]int64, error) {
	if !knownContentTable(table) {
		return nil, fmt.Errorf("dashboardrefresh: unknown content table %q", table)
	}
	var rows []countByDayRow
	err := s.db.WithContext(ctx).Raw(
		"SELECT DATE(created_at) AS d, COUNT(*) AS c FROM "+table+
			" WHERE recycled_at IS NULL AND created_at >= ? AND created_at < ? GROUP BY DATE(created_at)",
		start, end,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[normalizeDate(r.D)] = r.C
	}
	return out, nil
}

type metricSumRow struct {
	Metric string `gorm:"column:metric"`
	Bucket string `gorm:"column:bucket_date"`
	S      int64  `gorm:"column:s"`
}

type metricMaxRow struct {
	Metric string   `gorm:"column:metric"`
	Bucket string   `gorm:"column:bucket_date"`
	M      *float64 `gorm:"column:m"`
}

// MetricSeriesByDay implements Store.
func (s *GormStore) MetricSeriesByDay(ctx context.Context, metrics []string, startDate, endDate string) (map[string]map[string]int64, error) {
	if len(metrics) == 0 {
		return map[string]map[string]int64{}, nil
	}
	sql := "SELECT metric, bucket_date, SUM(event_count) AS s FROM metric_day WHERE metric IN (" +
		inPlaceholders(len(metrics)) +
		") AND bucket_date >= ? AND bucket_date <= ? GROUP BY metric, bucket_date"
	args := make([]any, 0, len(metrics)+2)
	for _, m := range metrics {
		args = append(args, m)
	}
	args = append(args, startDate, endDate)

	var rows []metricSumRow
	if err := s.db.WithContext(ctx).Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]map[string]int64)
	for _, r := range rows {
		if out[r.Metric] == nil {
			out[r.Metric] = make(map[string]int64)
		}
		out[r.Metric][normalizeDate(r.Bucket)] = r.S
	}
	return out, nil
}

// MetricMaximaByDay implements Store.
func (s *GormStore) MetricMaximaByDay(ctx context.Context, metrics []string, startDate, endDate string) (map[string]map[string]float64, error) {
	if len(metrics) == 0 {
		return map[string]map[string]float64{}, nil
	}
	sql := "SELECT metric, bucket_date, MAX(max_value) AS m FROM metric_day WHERE metric IN (" +
		inPlaceholders(len(metrics)) +
		") AND bucket_date >= ? AND bucket_date <= ? GROUP BY metric, bucket_date"
	args := make([]any, 0, len(metrics)+2)
	for _, m := range metrics {
		args = append(args, m)
	}
	args = append(args, startDate, endDate)

	var rows []metricMaxRow
	if err := s.db.WithContext(ctx).Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]map[string]float64)
	for _, r := range rows {
		if r.M == nil {
			// MAX(max_value) is NULL when every row in the group has a NULL
			// max_value; treat it as "no sample" (null in the output), never 0.
			continue
		}
		if out[r.Metric] == nil {
			out[r.Metric] = make(map[string]float64)
		}
		out[r.Metric][normalizeDate(r.Bucket)] = *r.M
	}
	return out, nil
}

// inPlaceholders returns "?,?,…" with n placeholders.
func inPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// normalizeDate converts a date value read from the store into the v11
// fixed-width "Y-m-d" form. Two sources converge on one output:
//
//   - parseTime=false (and the SQLite regression schema) return the bare
//     "Y-m-d" literal — accepted verbatim.
//   - parseTime=true MySQL returns the DATE as a time.Time, which database/sql
//     re-renders as RFC3339 ("2026-01-20T00:00:00Z") when scanned into a string.
//
// Anything else passes through unchanged so a NULL/blank/unexpected value can
// never crash the read path.
func normalizeDate(raw string) string {
	if raw == "" {
		return raw
	}
	if _, err := time.Parse(DateLayout, raw); err == nil {
		return raw
	}
	for _, l := range []string{time.RFC3339Nano, time.RFC3339, DateTimeLayout} {
		if t, err := time.Parse(l, raw); err == nil {
			return t.Format(DateLayout)
		}
	}
	return raw
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. Its
// seed methods insert synthetic facts, and Fail() injects a per-method error
// for fault-injection tests (fail-closed / degraded-block assertions).
type MemoryStore struct {
	mu sync.Mutex

	content        map[string]int64
	userTotal      int64
	userActive     int64
	userByDay      map[string]int64
	collectRunning int64
	paymentsByDay  map[string]float64
	contentByDay   map[string]map[string]int64
	metricSeries   map[string]map[string]int64
	metricMaxima   map[string]map[string]float64

	errs map[string]error
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		content:       map[string]int64{},
		userByDay:     map[string]int64{},
		paymentsByDay: map[string]float64{},
		contentByDay:  map[string]map[string]int64{},
		metricSeries:  map[string]map[string]int64{},
		metricMaxima:  map[string]map[string]float64{},
		errs:          map[string]error{},
	}
}

// Fail makes the named Store method return err. Method names are the Go method
// names ("ContentCount", "MemberTotal", …).
func (m *MemoryStore) Fail(method string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.errs[method] = err
}

func (m *MemoryStore) err(method string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.errs[method]
}

// SeedContent sets the non-recycled row count of table.
func (m *MemoryStore) SeedContent(table string, count int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.content[table] = count
}

// SeedUserTotal sets the total user count.
func (m *MemoryStore) SeedUserTotal(n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.userTotal = n
}

// SeedUserActive sets the active user count.
func (m *MemoryStore) SeedUserActive(n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.userActive = n
}

// SeedUserOnDay sets the number of users created on the given "Y-m-d" day
// (used by both MemberNewToday and RegistrationsByDay).
func (m *MemoryStore) SeedUserOnDay(date string, n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.userByDay[date] = n
}

// SeedCollectRunning sets the running collect_run count.
func (m *MemoryStore) SeedCollectRunning(n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.collectRunning = n
}

// SeedPaymentOnDay sets the paid-order price sum on a "Y-m-d" day.
func (m *MemoryStore) SeedPaymentOnDay(date string, sum float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paymentsByDay[date] = sum
}

// SeedContentOnDay sets the non-recycled created-row count of table on a day.
func (m *MemoryStore) SeedContentOnDay(table, date string, n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.contentByDay[table] == nil {
		m.contentByDay[table] = map[string]int64{}
	}
	m.contentByDay[table][date] = n
}

// SeedMetricSeries sets SUM(event_count) for metric on a "Y-m-d" day.
func (m *MemoryStore) SeedMetricSeries(metric, date string, n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.metricSeries[metric] == nil {
		m.metricSeries[metric] = map[string]int64{}
	}
	m.metricSeries[metric][date] = n
}

// SeedMetricMax sets MAX(max_value) for metric on a "Y-m-d" day.
func (m *MemoryStore) SeedMetricMax(metric, date string, v float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.metricMaxima[metric] == nil {
		m.metricMaxima[metric] = map[string]float64{}
	}
	m.metricMaxima[metric][date] = v
}

// ContentCount implements Store.
func (m *MemoryStore) ContentCount(_ context.Context, table string) (int64, error) {
	if err := m.err("ContentCount"); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.content[table], nil
}

// MemberTotal implements Store.
func (m *MemoryStore) MemberTotal(_ context.Context) (int64, error) {
	if err := m.err("MemberTotal"); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.userTotal, nil
}

// MemberNewToday implements Store.
func (m *MemoryStore) MemberNewToday(_ context.Context, since string) (int64, error) {
	if err := m.err("MemberNewToday"); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	sinceDate := datePart(since)
	for d, c := range m.userByDay {
		if d >= sinceDate {
			n += c
		}
	}
	return n, nil
}

// MemberActive implements Store.
func (m *MemoryStore) MemberActive(_ context.Context) (int64, error) {
	if err := m.err("MemberActive"); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.userActive, nil
}

// CollectRunning implements Store.
func (m *MemoryStore) CollectRunning(_ context.Context) (int64, error) {
	if err := m.err("CollectRunning"); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.collectRunning, nil
}

// RegistrationsByDay implements Store.
func (m *MemoryStore) RegistrationsByDay(_ context.Context, start, end string) (map[string]int64, error) {
	if err := m.err("RegistrationsByDay"); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return filterByDay(m.userByDay, start, end), nil
}

// PaymentsByDay implements Store.
func (m *MemoryStore) PaymentsByDay(_ context.Context, start, end string) (map[string]float64, error) {
	if err := m.err("PaymentsByDay"); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]float64)
	for d, v := range m.paymentsByDay {
		if inDayRange(d, start, end) {
			out[d] = v
		}
	}
	return out, nil
}

// ContentAddedByDay implements Store.
func (m *MemoryStore) ContentAddedByDay(_ context.Context, table, start, end string) (map[string]int64, error) {
	if err := m.err("ContentAddedByDay"); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return filterByDay(m.contentByDay[table], start, end), nil
}

// MetricSeriesByDay implements Store.
func (m *MemoryStore) MetricSeriesByDay(_ context.Context, metrics []string, startDate, endDate string) (map[string]map[string]int64, error) {
	if err := m.err("MetricSeriesByDay"); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]map[string]int64, len(metrics))
	for _, metric := range metrics {
		out[metric] = filterMetricDay(m.metricSeries[metric], startDate, endDate)
	}
	return out, nil
}

// MetricMaximaByDay implements Store.
func (m *MemoryStore) MetricMaximaByDay(_ context.Context, metrics []string, startDate, endDate string) (map[string]map[string]float64, error) {
	if err := m.err("MetricMaximaByDay"); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]map[string]float64, len(metrics))
	for _, metric := range metrics {
		out[metric] = filterMetricDayFloat(m.metricMaxima[metric], startDate, endDate)
	}
	return out, nil
}

// datePart returns the "Y-m-d" prefix of a "Y-m-d H:i:s" string.
func datePart(s string) string {
	if len(s) >= len(DateLayout) {
		return s[:len(DateLayout)]
	}
	return s
}

// inDayRange reports whether date ("Y-m-d") lies in [startDate, endDate) where
// start/end are "Y-m-d H:i:s" bounds.
func inDayRange(date, start, end string) bool {
	return date >= datePart(start) && date < datePart(end)
}

// filterByDay returns the subset of byDay whose date is in [start, end).
func filterByDay(byDay map[string]int64, start, end string) map[string]int64 {
	out := make(map[string]int64)
	for d, c := range byDay {
		if inDayRange(d, start, end) {
			out[d] = c
		}
	}
	return out
}

// filterMetricDay returns the subset of byDate within [startDate, endDate]
// (inclusive), copying so the caller owns the result.
func filterMetricDay(byDate map[string]int64, startDate, endDate string) map[string]int64 {
	out := make(map[string]int64)
	for d, c := range byDate {
		if d >= startDate && d <= endDate {
			out[d] = c
		}
	}
	return out
}

func filterMetricDayFloat(byDate map[string]float64, startDate, endDate string) map[string]float64 {
	out := make(map[string]float64)
	for d, c := range byDate {
		if d >= startDate && d <= endDate {
			out[d] = c
		}
	}
	return out
}
