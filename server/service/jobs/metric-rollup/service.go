// Package metricrollup implements the D15 command body for `metric:rollup`
// (v11 app/common/command/MetricRollup.php + MetricRollupService::rollupHour /
// rollupDay / persistMinutes). It reads the minute buckets written by the
// metrics package into Valkey and pre-computes the metric_hour (hour) and
// metric_day (day) aggregation tables, so GET /admin/metrics/timeseries
// (metricquery) and GET /admin/metrics/series (metricseries) can serve
// granularity data without computing it in the request path.
//
// Command contract (v11 MetricRollup::execute):
//
//   - monitor.enabled == false → output "monitor disabled", exit 0, no read and
//     no write (the switch is the integrator's config wiring, injected here as
//     MonitorSwitch; nil means enabled).
//   - --at invalid → error, exit 1 (the same failure class as any other
//     "this pass did not succeed").
//   - Valkey unavailable → error, exit 1 (fail-closed: a read failure is never
//     reported as a successful empty rollup — 15-ops.md G05).
//   - metric_hour / metric_minute / metric_day write failure → error, exit 1.
//   - success → "已计算指标聚合：hour bucket=%s（%d 组），day bucket=%s（%d 组）",
//     exit 0.
//
// The two stages must run in order within one pass (v11 MetricRollup guarantees
// it): rollupDay aggregates only the metric_hour rows that already exist, so it
// must follow rollupHour. This package exposes RollupHour / RollupDay for the
// integrator and tests, but the command body is Run, which runs both.
//
// Idempotency: both stages rewrite their target bucket in place
// (delete-then-upsert on the unique key), so a re-run for the same hour/day
// overwrites, never duplicates. The --at option (hour bucket) is supported for
// manual backfill/idempotency verification, mirroring v11's --at; when empty
// the most recently completed hour is used. A minute bucket that reads empty
// is skipped without deleting previously persisted metric_minute rows (the
// Valkey bucket only lives 2 hours; deleting would erase flushed data).
//
// The schedule registry entry (key metric_rollup, command "metric:rollup",
// hourly_at :10) and the scheduleCommandRunner dispatch are the integrator's
// serial wiring; this package only supplies the command body.
package metricrollup

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
)

// DisabledMessage is the command output when monitor.enabled is off (v11
// MonitorSwitch::DISABLED_MESSAGE).
const DisabledMessage = "monitor disabled"

// HourResult reports one rollupHour pass (v11 rollupHour return shape plus the
// per-minute backfill counters).
type HourResult struct {
	// BucketStart is the hour window start ("Y-m-d H:i:s", minutes/seconds 00).
	BucketStart string
	// Groups is the number of (metric, tag) groups written to metric_hour.
	Groups int
	// Minutes is the number of non-empty minute buckets backfilled into
	// metric_minute this pass (v11 persistMinutes minutes).
	Minutes int
	// MinuteRows is the number of (metric, tag) rows written to metric_minute.
	MinuteRows int
}

// DayResult reports one rollupDay pass (v11 rollupDay return shape).
type DayResult struct {
	// BucketDate is the day window start ("Y-m-d").
	BucketDate string
	// Groups is the number of (metric, tag) groups written to metric_day.
	Groups int
}

// MonitorSwitch reports whether monitoring is enabled (v11
// app/common/service/monitor/MonitorSwitch: config.monitor.enabled, default
// true). The integrator wires the config-backed implementation; nil means
// enabled.
type MonitorSwitch interface {
	Enabled() bool
}

// Service is the metric:rollup command body.
type Service struct {
	buckets BucketReader
	store   Store
	monitor MonitorSwitch
	now     func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the time source (tests freeze it to make hour-window
// assertions deterministic).
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithMonitor sets the monitor switch; nil leaves it enabled.
func WithMonitor(m MonitorSwitch) Option {
	return func(s *Service) { s.monitor = m }
}

// New builds a Service over buckets (the Valkey minute-bucket reader) and store
// (the metric_hour / metric_minute / metric_day writer). Both must be non-nil;
// a nil dependency is fail-closed at Run/RollupHour/RollupDay time, never a
// panic.
func New(buckets BucketReader, store Store, opts ...Option) *Service {
	s := &Service{
		buckets: buckets,
		store:   store,
		now:     time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Run performs one command pass and returns the command output (v11
// MetricRollup::execute). at is the optional --at hour bucket ("Y-m-d H:i" or
// "Y-m-d H:i:s"); empty means the most recently completed hour. It returns
// DisabledMessage with a nil error when monitoring is off (exit 0, no
// read/write); any --at / Valkey / store failure is returned as an error (exit
// 1, fail-closed); success returns the hour/day summary line.
func (s *Service) Run(ctx context.Context, at string) (string, error) {
	if !s.monitorEnabled() {
		return DisabledMessage, nil
	}
	hour, err := s.RollupHour(ctx, at)
	if err != nil {
		return "", err
	}
	// The day bucket is derived from the hour bucket that was just computed
	// (same day), not re-resolved from at — at is hour-granularity while
	// rollupDay expects day-granularity (v11 MetricRollup::execute).
	dayAt := hour.BucketStart[:10] + " 00:00"
	day, err := s.RollupDay(ctx, dayAt)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("已计算指标聚合：hour bucket=%s（%d 组），day bucket=%s（%d 组）",
		hour.BucketStart, hour.Groups, day.BucketDate, day.Groups), nil
}

// RollupHour rolls up the 60 minute buckets of one hour into metric_hour and
// backfills those minutes into metric_minute (v11 rollupHour). at is the
// optional --at hour bucket; empty means the most recently completed hour.
// It reads the hour's minute buckets once, writes metric_hour first, then the
// per-minute metric_minute rows.
func (s *Service) RollupHour(ctx context.Context, at string) (HourResult, error) {
	if s.buckets == nil || s.store == nil {
		return HourResult{}, fmt.Errorf("%w: nil bucket reader or store (not wired)", ErrStoreUnavailable)
	}
	bucketStart, startMinute, err := resolveHourBucket(s.now(), at)
	if err != nil {
		return HourResult{}, err
	}

	groups := make(map[string]hourGroup)
	type minuteData struct {
		start  string
		bucket map[string]bucketValue
	}
	var minuteBuckets []minuteData

	for i := 0; i < 60; i++ {
		minute := startMinute + int64(i)
		raw, err := s.buckets.ReadMinute(ctx, minute)
		if err != nil {
			return HourResult{}, err
		}
		bucket := parseMinuteBucket(raw)
		if len(bucket) == 0 {
			continue
		}
		ms := bucketStartOf(minute)
		minuteBuckets = append(minuteBuckets, minuteData{start: ms, bucket: bucket})

		for gk, bv := range bucket {
			hg := groups[gk]
			hg.count += int64(bv.Count)
			hg.minutes++
			if bv.Min != nil {
				if hg.min == nil || *bv.Min < *hg.min {
					hg.min = bv.Min
				}
			}
			if bv.Sum != nil {
				if hg.sum == nil {
					z := 0.0
					hg.sum = &z
				}
				*hg.sum += *bv.Sum
			}
			if bv.Max != nil {
				if hg.max == nil || *bv.Max > *hg.max {
					hg.max = bv.Max
				}
			}
			groups[gk] = hg
		}
	}

	if err := s.store.ReplaceHour(ctx, bucketStart, buildHourRows(groups)); err != nil {
		return HourResult{}, err
	}

	var res HourResult
	res.BucketStart = bucketStart
	res.Groups = len(groups)
	for _, mb := range minuteBuckets {
		rows := buildMinuteRows(mb.bucket, mb.start)
		if err := s.store.ReplaceBucket(ctx, mb.start, rows); err != nil {
			return HourResult{}, err
		}
		res.Minutes++
		res.MinuteRows += len(rows)
	}
	return res, nil
}

// RollupDay rebuilds metric_day for one day from the metric_hour rows already
// present (v11 rollupDay). at is the optional day/hours reference; empty means
// yesterday. It must run after RollupHour for the same window — it never reads
// Valkey, only the hour table.
func (s *Service) RollupDay(ctx context.Context, at string) (DayResult, error) {
	if s.store == nil {
		return DayResult{}, fmt.Errorf("%w: nil store (not wired)", ErrStoreUnavailable)
	}
	bucketDate, err := resolveDayBucket(s.now(), at)
	if err != nil {
		return DayResult{}, err
	}
	from := bucketDate + " 00:00:00"
	to := nextDay(bucketDate) + " 00:00:00"

	groups, err := s.store.ReplaceDayFromHours(ctx, bucketDate, from, to)
	if err != nil {
		return DayResult{}, err
	}
	return DayResult{BucketDate: bucketDate, Groups: int(groups)}, nil
}

func (s *Service) monitorEnabled() bool {
	return s.monitor == nil || s.monitor.Enabled()
}

// hourGroup is the in-flight aggregation of one metric|tag over the hour's
// minute buckets (v11 MetricsService::readHourBuckets result element).
type hourGroup struct {
	count   int64
	sum     *float64
	max     *float64
	min     *float64
	minutes int
}

// buildHourRows converts aggregated hour groups into metric_hour rows ordered
// by (metric, tag) for deterministic output. It splits the group key on the
// first `|`; tag never contains `|` because parseMinuteBucket rejects fields
// with more than two pipes.
func buildHourRows(groups map[string]hourGroup) []HourRow {
	rows := make([]HourRow, 0, len(groups))
	for gk, hg := range groups {
		metric, tag, _ := strings.Cut(gk, "|")
		rows = append(rows, HourRow{
			Metric:      metric,
			Tag:         tag,
			EventCount:  hg.count,
			SumValue:    hg.sum,
			MaxValue:    hg.max,
			MinValue:    hg.min,
			MinuteCount: int64(hg.minutes),
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Metric != rows[j].Metric {
			return rows[i].Metric < rows[j].Metric
		}
		return rows[i].Tag < rows[j].Tag
	})
	return rows
}

// buildMinuteRows converts parsed minute-bucket groups into metric_minute rows
// ordered by (metric, tag), mirroring v11 persistMinutes.
func buildMinuteRows(bucket map[string]bucketValue, bucketStart string) []MinuteRow {
	rows := make([]MinuteRow, 0, len(bucket))
	for gk, bv := range bucket {
		metric, tag, _ := strings.Cut(gk, "|")
		rows = append(rows, MinuteRow{
			Metric:      metric,
			Tag:         tag,
			BucketStart: bucketStart,
			EventCount:  int64(bv.Count),
			SumValue:    bv.Sum,
			MaxValue:    bv.Max,
			MinValue:    bv.Min,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Metric != rows[j].Metric {
			return rows[i].Metric < rows[j].Metric
		}
		return rows[i].Tag < rows[j].Tag
	})
	return rows
}

// resolveHourBucket returns the hour window ("Y-m-d H:i:s", minutes/seconds 00)
// and its minute epoch: the most recently completed hour when at is empty
// (v11 resolveHourBucket: now − 1 hour, floored), otherwise at itself floored
// to the hour. Flooring is done on the wall-clock components (not
// time.Truncate) so the boundary stays on a local :00:00 regardless of the
// server's UTC offset.
func resolveHourBucket(now time.Time, at string) (bucketStart string, startMinute int64, err error) {
	var t time.Time
	if at == "" {
		t = now.Add(-time.Hour)
	} else {
		t, err = parseAt(at)
		if err != nil {
			return "", 0, ErrInvalidAt
		}
	}
	floored := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location())
	return floored.Format(dateTimeLayout), metrics.MinuteEpoch(floored), nil
}

// resolveDayBucket returns the day ("Y-m-d") for the rollup: yesterday when at
// is empty (v11 resolveDayBucket), otherwise the date part of at.
func resolveDayBucket(now time.Time, at string) (string, error) {
	if at == "" {
		return now.AddDate(0, 0, -1).Format(dateLayout), nil
	}
	t, err := parseAt(at)
	if err != nil {
		return "", ErrInvalidAt
	}
	return t.Format(dateLayout), nil
}

// parseAt parses the --at option in server-local time (v11
// DateTime::createFromFormat('Y-m-d H:i' | 'Y-m-d H:i:s')). Only those two
// widths are accepted; anything else is ErrInvalidAt.
func parseAt(at string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, at, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, ErrInvalidAt
}

// bucketStartOf renders a minute epoch as the v11 metric_minute.bucket_start
// text ("Y-m-d H:i:s" with seconds 00) in server-local time, matching PHP
// date('Y-m-d H:i:00', $minute * 60).
func bucketStartOf(minuteEpoch int64) string {
	return time.Unix(minuteEpoch*60, 0).In(time.Local).Format(dateTimeLayout)
}

// nextDay returns the "Y-m-d" date one day after d. It is a pure date shift, so
// it cannot cross a DST boundary the way a 24h-duration add would.
func nextDay(d string) string {
	t, err := time.ParseInLocation(dateLayout, d, time.Local)
	if err != nil {
		return d
	}
	return t.AddDate(0, 0, 1).Format(dateLayout)
}
