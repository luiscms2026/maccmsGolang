// Package dashboardrefresh implements the `dashboard:refresh` command body
// (D15 ops, v11 app/common/command/DashboardRefresh.php): recompute the admin
// dashboard aggregates (summary + welcome-page trends) and overwrite the two
// Valkey snapshot keys per block, so the HTTP read endpoints
// GET /admin/dashboard/summary|trends can consume them with zero in-request
// computation.
//
// It mirrors v11 DashboardSummaryService::refresh and DashboardTrendsService::
// refresh and the same degradation contract:
//
//   - The MySQL-backed core metrics (summary content_counts / member /
//     collect_running, and the six trends blocks) are computed here. A database
//     failure that affects every statistic is NOT swallowed into a "partial
//     fault-state snapshot": summary's content_counts/member/collect_running
//     are fail-closed (a DB error aborts the refresh and returns an error, so
//     the command exits non-zero and the scheduler marks the run failed) and
//     the final Valkey write of each block is also fail-closed — a failed
//     snapshot write is an error, never a false success.
//   - The external dependencies (queue backlog via 12B, Meilisearch status,
//     object-storage usage) are bypass-degraded exactly like v11: a failure
//     marks only that field available=false and does not fail the whole
//     refresh.
//   - The trends blocks degrade per-block (available=false) so one block's
//     failure never poisons the other five, matching v11 block().
//
// The package is self-contained: the data reads go through a Store interface
// (GormStore adapts to the real v11 tables), the snapshot writes go through a
// Cache interface (ValkeyCache adapts to go-redis), and the three external
// probes are injectable seams whose production adapters are wired by the
// integrator. Tests run against synthetic in-memory stores/caches/probes only;
// no external database, network or real data is involved.
//
// The schedule registration (the dashboard_refresh entry already exists in
// jobs/schedule.DefaultRegistry) and the scheduleCommandRunner dispatch in
// initialize/schedule_worker.go are the integrator's serial wiring; this
// package only provides the command body.
package dashboardrefresh

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"
)

// Snapshot keys (v11 DashboardSummaryService::FRESH_KEY/LAST_KEY and
// DashboardTrendsService::FRESH_KEY/LAST_KEY, without the framework cache
// prefix). The HTTP read endpoints read these exact keys.
const (
	SummaryFreshKey = "dashboard:summary:fresh"
	SummaryLastKey  = "dashboard:summary:last"
	TrendsFreshKey  = "dashboard:trends:fresh"
	TrendsLastKey   = "dashboard:trends:last"
)

// FreshTTL is the TTL applied to the "fresh" snapshots (3× the hourly refresh
// period, tolerating 2 consecutive refresh failures; v11 FRESH_TTL). The "last"
// snapshots are written with no TTL so a stopped refresh degrades to
// stale=true instead of silently losing the last real value.
const FreshTTL = 10800 * time.Second

// WindowDays is the fixed 31-day trends window (v11 DashboardTrendsService::
// WINDOW_DAYS). The snapshot always holds the full 31 days; the read side
// slices it by its `days` parameter.
const WindowDays = 31

// DateLayout / DateTimeLayout mirror v11 date('Y-m-d') / date('Y-m-d H:i:s').
const (
	DateLayout     = "2006-01-02"
	DateTimeLayout = "2006-01-02 15:04:05"
)

// summaryContentTables are the five content tables whose non-recycled row count
// feeds summary content_counts (v11 DashboardSummaryService::CONTENT_TABLES).
var summaryContentTables = []string{"vod", "art", "manga", "actor", "topic"}

// trendsContentTables are the three content tables with an idx_created index
// that feed trends content_added (v11 DashboardTrendsService::CONTENT_TABLES;
// actor/topic/website/live are excluded because they have no created_at index).
var trendsContentTables = []string{"vod", "art", "manga"}

// trafficMetrics are the metric_day counters summed into trends traffic
// (v11 DashboardTrendsService::TRAFFIC_METRICS). queue_job_duration is surfaced
// under the key "queue_job" (its observation count, not its duration sum).
var trafficMetrics = []string{"http_request", "http_error", "queue_job_duration"}

// gaugeMetrics are the metric_day gauge maxima read into trends resource_peaks
// (v11 DashboardTrendsService::GAUGE_METRICS), using MAX(max_value) across all
// node tags.
var gaugeMetrics = []string{"host_cpu_percent", "host_mem_percent", "host_disk_percent"}

// Service is the dashboard:refresh command body. Construct with New; the zero
// value is not usable (store and cache must be non-nil).
type Service struct {
	store         Store
	cache         Cache
	backlog       BacklogProbe
	meili         MeiliProbe
	objectStorage ObjectStorageProbe
	now           func() time.Time
}

// Config carries the dependencies of Service. Store and Cache are required;
// the three probes may be nil (a nil probe reports that field unavailable,
// never a fake value).
type Config struct {
	Store         Store
	Cache         Cache
	Backlog       BacklogProbe
	Meili         MeiliProbe
	ObjectStorage ObjectStorageProbe
	// Now is the clock; nil defaults to time.Now.
	Now func() time.Time
}

// New builds a Service. A nil Cache makes every refresh fail closed at the
// snapshot-write step (a refresh can never report success without writing its
// snapshots); a nil Store fails closed at the first DB read.
func New(cfg Config) *Service {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		store:         cfg.Store,
		cache:         cfg.Cache,
		backlog:       cfg.Backlog,
		meili:         cfg.Meili,
		objectStorage: cfg.ObjectStorage,
		now:           now,
	}
}

func (s *Service) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// RefreshResult is the command's summary output (v11 DashboardRefresh::execute
// prints generated_at).
type RefreshResult struct {
	GeneratedAt string
}

// Output renders the command stdout line (v11 `仪表板数据已刷新：generated_at=…`).
func (r *RefreshResult) Output() string {
	return "dashboard refreshed: generated_at=" + r.GeneratedAt
}

// Refresh runs the full command body: summary first, then trends. It mirrors
// v11 DashboardRefresh::execute — summary is computed and written first (its
// core DB metrics are fail-closed), then trends (each block degrades
// independently). An error from either half returns a non-nil error so the
// scheduler marks the run failed; a successful summary snapshot already written
// before a trends failure stays written (v11 behaviour).
func (s *Service) Refresh(ctx context.Context) (*RefreshResult, error) {
	summary, err := s.RefreshSummary(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.RefreshTrends(ctx); err != nil {
		return nil, err
	}
	return &RefreshResult{GeneratedAt: summary.GeneratedAt}, nil
}

// RefreshSummary recomputes the summary snapshot and overwrites both Valkey
// keys. content_counts / member / collect_running are fail-closed (a DB error
// aborts with no snapshot written); queue_backlog / meili / object_storage
// degrade to available=false on failure.
func (s *Service) RefreshSummary(ctx context.Context) (*Summary, error) {
	generatedAt := s.clock().Format(DateTimeLayout)

	contentCounts := make(map[string]CountMetric, len(summaryContentTables))
	for _, table := range summaryContentTables {
		n, err := s.store.ContentCount(ctx, table)
		if err != nil {
			return nil, fmt.Errorf("dashboard:refresh: content count %s: %w", table, err)
		}
		contentCounts[table] = CountMetric{Value: n, Available: true}
	}

	memberTotal, err := s.store.MemberTotal(ctx)
	if err != nil {
		return nil, fmt.Errorf("dashboard:refresh: member total: %w", err)
	}
	memberNew, err := s.store.MemberNewToday(ctx, s.todayStart())
	if err != nil {
		return nil, fmt.Errorf("dashboard:refresh: member new_today: %w", err)
	}

	collectRunning, err := s.store.CollectRunning(ctx)
	if err != nil {
		return nil, fmt.Errorf("dashboard:refresh: collect running: %w", err)
	}

	summary := &Summary{
		GeneratedAt:   generatedAt,
		ContentCounts: contentCounts,
		Member: MemberSummary{
			Total:    CountMetric{Value: memberTotal, Available: true},
			NewToday: CountMetric{Value: memberNew, Available: true},
		},
		QueueBacklog:   s.collectQueueBacklog(ctx),
		CollectRunning: CountMetric{Value: collectRunning, Available: true},
		Meili:          s.collectMeili(ctx),
		ObjectStorage:  s.collectObjectStorage(ctx),
	}

	if err := s.writeSnapshot(ctx, SummaryFreshKey, summary, FreshTTL); err != nil {
		return nil, err
	}
	if err := s.writeSnapshot(ctx, SummaryLastKey, summary, 0); err != nil {
		return nil, err
	}
	return summary, nil
}

// RefreshTrends recomputes the trends snapshot and overwrites both Valkey keys.
// Each of the six blocks degrades independently (available=false) on a DB
// failure; the final snapshot writes are fail-closed.
func (s *Service) RefreshTrends(ctx context.Context) (*Trends, error) {
	dates := s.windowDates()
	trends := &Trends{
		GeneratedAt:   s.clock().Format(DateTimeLayout),
		WindowDays:    WindowDays,
		Users:         s.collectUsers(ctx),
		Registrations: s.collectRegistrations(ctx, dates),
		Payments:      s.collectPayments(ctx, dates),
		ContentAdded:  s.collectContentAdded(ctx, dates),
		Traffic:       s.collectMetricSeries(ctx, dates),
		ResourcePeaks: s.collectMetricMaxima(ctx, dates),
	}

	if err := s.writeSnapshot(ctx, TrendsFreshKey, trends, FreshTTL); err != nil {
		return nil, err
	}
	if err := s.writeSnapshot(ctx, TrendsLastKey, trends, 0); err != nil {
		return nil, err
	}
	return trends, nil
}

// collectQueueBacklog is v11 DashboardSummaryService::collectQueueBacklog: a
// nil probe (12B not wired) or a probe error marks the block unavailable.
func (s *Service) collectQueueBacklog(ctx context.Context) QueueBacklogSummary {
	if s.backlog == nil {
		return QueueBacklogSummary{Available: false}
	}
	conns, err := s.backlog.Collect(ctx)
	if err != nil {
		return QueueBacklogSummary{Available: false}
	}
	return QueueBacklogSummary{Available: true, Connections: conns}
}

// collectMeili is v11 DashboardSummaryService::collectMeili: a nil probe or an
// error degrades to {"available": false}; otherwise the probe's status fields
// are merged under available=true.
func (s *Service) collectMeili(ctx context.Context) map[string]any {
	if s.meili == nil {
		return map[string]any{"available": false}
	}
	status, err := s.meili.Status(ctx)
	if err != nil {
		return map[string]any{"available": false}
	}
	out := map[string]any{"available": true}
	for k, v := range status {
		out[k] = v
	}
	return out
}

// collectObjectStorage is v11 DashboardSummaryService::collectObjectStorage:
// a nil probe or an error degrades the block.
func (s *Service) collectObjectStorage(ctx context.Context) ObjectStorageSummary {
	if s.objectStorage == nil {
		return ObjectStorageSummary{Available: false}
	}
	u, err := s.objectStorage.Collect(ctx)
	if err != nil {
		return ObjectStorageSummary{Available: false}
	}
	return ObjectStorageSummary{
		Available:   true,
		ObjectCount: &u.ObjectCount,
		Bytes:       &u.Bytes,
		Approximate: &u.Approximate,
	}
}

// collectUsers is v11 DashboardTrendsService::collectUsers (user_count /
// user_active_count where user.status=1).
func (s *Service) collectUsers(ctx context.Context) UsersBlock {
	total, err := s.store.MemberTotal(ctx)
	if err != nil {
		return UsersBlock{Available: false}
	}
	active, err := s.store.MemberActive(ctx)
	if err != nil {
		return UsersBlock{Available: false}
	}
	return UsersBlock{Available: true, Total: &total, Active: &active}
}

// collectRegistrations is v11 collectRegistrations: zero-filled daily counts,
// today_change_percent strictly against yesterday (0.0 when yesterday is 0).
func (s *Service) collectRegistrations(ctx context.Context, dates []string) RegBlock {
	start, end := s.windowBounds(dates)
	byDay, err := s.store.RegistrationsByDay(ctx, start, end)
	if err != nil {
		return RegBlock{Available: false}
	}
	daily := zeroFillCount(dates, byDay)
	today := daily[len(daily)-1].Count
	yesterday := daily[len(daily)-2].Count
	var pct float64
	if yesterday != 0 {
		pct = round2(float64(today-yesterday) / float64(yesterday) * 100)
	}
	return RegBlock{Available: true, TodayChangePercent: &pct, Daily: daily}
}

// collectPayments is v11 collectPayments: SUM(price) where status=1, grouped by
// order date, amount formatted to two decimals (v10 number_format(..., 2)).
func (s *Service) collectPayments(ctx context.Context, dates []string) PaymentsBlock {
	start, end := s.windowBounds(dates)
	byDay, err := s.store.PaymentsByDay(ctx, start, end)
	if err != nil {
		return PaymentsBlock{Available: false}
	}
	daily := zeroFillAmount(dates, byDay)
	today := daily[len(daily)-1].Amount
	return PaymentsBlock{Available: true, TodayAmount: &today, Daily: daily}
}

// collectContentAdded is v11 collectContentAdded: per-table zero-filled daily
// counts for vod/art/manga (recycled rows excluded).
func (s *Service) collectContentAdded(ctx context.Context, dates []string) ContentBlock {
	start, end := s.windowBounds(dates)
	result := make(map[string][]DayCount, len(trendsContentTables))
	for _, table := range trendsContentTables {
		byDay, err := s.store.ContentAddedByDay(ctx, table, start, end)
		if err != nil {
			return ContentBlock{Available: false}
		}
		result[table] = zeroFillCount(dates, byDay)
	}
	return ContentBlock{
		Available: true,
		Vod:       result["vod"],
		Art:       result["art"],
		Manga:     result["manga"],
	}
}

// collectMetricSeries is v11 collectMetricSeries: per-day SUM(event_count) over
// all tags for the traffic metrics; a day with no aggregated row is null.
func (s *Service) collectMetricSeries(ctx context.Context, dates []string) TrafficBlock {
	byMetric, err := s.store.MetricSeriesByDay(ctx, trafficMetrics, dates[0], dates[len(dates)-1])
	if err != nil {
		return TrafficBlock{Available: false}
	}
	daily := make([]TrafficDay, 0, len(dates))
	for _, d := range dates {
		daily = append(daily, TrafficDay{
			Date:        d,
			HTTPRequest: lookupInt(byMetric, "http_request", d),
			HTTPError:   lookupInt(byMetric, "http_error", d),
			QueueJob:    lookupInt(byMetric, "queue_job_duration", d),
		})
	}
	return TrafficBlock{Available: true, Daily: daily}
}

// collectMetricMaxima is v11 collectMetricMaxima: per-day MAX(max_value) across
// all node tags for the gauge metrics; a day with no row is null.
func (s *Service) collectMetricMaxima(ctx context.Context, dates []string) PeakBlock {
	byMetric, err := s.store.MetricMaximaByDay(ctx, gaugeMetrics, dates[0], dates[len(dates)-1])
	if err != nil {
		return PeakBlock{Available: false}
	}
	daily := make([]PeakDay, 0, len(dates))
	for _, d := range dates {
		daily = append(daily, PeakDay{
			Date:            d,
			HostCPUPercent:  lookupFloat(byMetric, "host_cpu_percent", d),
			HostMemPercent:  lookupFloat(byMetric, "host_mem_percent", d),
			HostDiskPercent: lookupFloat(byMetric, "host_disk_percent", d),
		})
	}
	return PeakBlock{Available: true, Daily: daily}
}

// writeSnapshot serializes v and writes it to key under the cache. A nil cache,
// a marshal failure or a cache write failure is returned as an error (fail
// closed): the command body must never report success while its snapshot was
// not actually written.
func (s *Service) writeSnapshot(ctx context.Context, key string, v any, ttl time.Duration) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("dashboard:refresh: marshal %s: %w", key, err)
	}
	if s.cache == nil {
		return fmt.Errorf("dashboard:refresh: cache not wired (cannot write %s)", key)
	}
	if err := s.cache.Set(ctx, key, string(b), ttl); err != nil {
		return fmt.Errorf("dashboard:refresh: write %s: %w", key, err)
	}
	return nil
}

// todayDate returns the clock's local "Y-m-d".
func (s *Service) todayDate() string {
	return s.clock().Format(DateLayout)
}

// todayStart returns today's local "Y-m-d 00:00:00".
func (s *Service) todayStart() string {
	return s.todayDate() + " 00:00:00"
}

// windowDates returns the WindowDays "Y-m-d" dates ending today (ascending).
func (s *Service) windowDates() []string {
	start := s.clock().AddDate(0, 0, -(WindowDays - 1))
	dates := make([]string, 0, WindowDays)
	for i := 0; i < WindowDays; i++ {
		dates = append(dates, start.AddDate(0, 0, i).Format(DateLayout))
	}
	return dates
}

// windowBounds returns the [first-day 00:00:00, today+1 00:00:00) datetime
// bounds used by the created_at-grouped queries (v11 windowBounds).
func (s *Service) windowBounds(dates []string) (string, string) {
	start := dates[0] + " 00:00:00"
	last, err := time.Parse(DateLayout, dates[len(dates)-1])
	if err != nil {
		// dates come from windowDates, always parseable; fall back to a sane bound.
		return start, dates[len(dates)-1] + " 00:00:00"
	}
	end := last.AddDate(0, 0, 1).Format(DateLayout) + " 00:00:00"
	return start, end
}

// zeroFillCount renders the daily count sequence, filling missing dates with 0
// (v11 zeroFilled with empty=0).
func zeroFillCount(dates []string, byDay map[string]int64) []DayCount {
	out := make([]DayCount, 0, len(dates))
	for _, d := range dates {
		out = append(out, DayCount{Date: d, Count: byDay[d]})
	}
	return out
}

// zeroFillAmount renders the daily amount sequence, filling missing dates with
// "0.00" (v11 zeroFilled with empty='0.00' + moneyString format).
func zeroFillAmount(dates []string, byDay map[string]float64) []DayAmount {
	out := make([]DayAmount, 0, len(dates))
	for _, d := range dates {
		out = append(out, DayAmount{Date: d, Amount: moneyString(byDay[d])})
	}
	return out
}

// moneyString renders a decimal as a two-decimal string (v11 number_format).
func moneyString(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64)
}

// lookupInt returns a pointer to metric's value on date, or nil when absent.
func lookupInt(byMetric map[string]map[string]int64, metric, date string) *int64 {
	m := byMetric[metric]
	if m == nil {
		return nil
	}
	if v, ok := m[date]; ok {
		return &v
	}
	return nil
}

// lookupFloat returns a pointer to metric's value on date, or nil when absent.
func lookupFloat(byMetric map[string]map[string]float64, metric, date string) *float64 {
	m := byMetric[metric]
	if m == nil {
		return nil
	}
	if v, ok := m[date]; ok {
		return &v
	}
	return nil
}

// round2 mirrors PHP round(..., 2) (PHP_ROUND_HALF_UP). Percentages here can be
// negative but never NaN/Inf, so Go's math.Round (half away from zero) matches.
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
