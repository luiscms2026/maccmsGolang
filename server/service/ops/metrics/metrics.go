// Package metrics implements the D15「统计、监控、审计与告警」write/read
// contract for minute-level monitoring metrics: MetricsService (v11
// app/common/service/metric/MetricsService.php).
//
// It is the single writer/reader of the Valkey minute buckets — a "metric" +
// a bounded-cardinality "tag" observed in one minute is stored in one Valkey
// hash key per minute (`metric:m:<分钟纪元>`), with one hash field per
// `<metric>|<tag>|<kind>` where kind is c (count), s (sum), m (max) or n (min).
// Each minute key carries a fixed 7200s TTL (取舍 3: state lives only in
// Valkey, self-expiring, never on node-local disk — a classic-mode per-request
// process-local counter is not a usable data source).
//
// Write methods never panic and never return an error: any Valkey failure (or
// a WRONGTYPE-style false from a dirty key) is logged once and the observation
// is dropped, so the metrics pipeline can never turn an unrelated request into
// a 500 (取舍 4「告警/采集不能放大故障」). The read entry point
// SumRecentMinutes instead surfaces Valkey failure as ErrMetricsUnavailable:
// 17C (alert evaluation) and 17D (anomaly detection) must catch it and skip the
// round, never treat it as "read zero" (which would misfire a "骤降" alert or
// suppress one forever).
//
// The KNOWN_METRICS whitelist is the authoritative set of metric names the
// `GET /admin/metrics/timeseries` query layer accepts; GAUGE_METRICS and
// DURATION_METRICS are the single sources of truth for which metrics are
// gauge / duration-histogram typed (used by AlertRuleService's aggregate
// binding and by static call-site scans).
package metrics

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// Metric name constants (v11 MetricsService constants). Names use the exact
// v11 literals, including the dot in custom_schedule.task_failed.
const (
	MetricHTTPRequest              = "http_request"
	MetricHTTPError                = "http_error"
	MetricCollectRunSuccess        = "collect_run_success"
	MetricCollectRunFailure        = "collect_run_failure"
	MetricAICall                   = "ai_call"
	MetricAICallFailure            = "ai_call_failure"
	MetricQueueJobDuration         = "queue_job_duration"
	MetricHTTPRateLimited          = "http_rate_limited"
	MetricHTTPSlow                 = "http_slow"
	MetricPluginHookDuration       = "plugin_hook_duration"
	MetricCustomScheduleTaskFailed = "custom_schedule.task_failed"
	MetricHostCPUPercent           = "host_cpu_percent"
	MetricHostMemPercent           = "host_mem_percent"
	MetricHostDiskPercent          = "host_disk_percent"
	MetricMySQLThreadsRunning      = "mysql_threads_running"
	MetricMySQLQPS                 = "mysql_qps"
	MetricValkeyUsedMemoryPercent  = "valkey_used_memory_percent"
)

// KNOWN_METRICS is the explicit whitelist validated by
// GET /admin/metrics/timeseries (unknown metric names are rejected with 422).
// Order mirrors v11 MetricsService::KNOWN_METRICS.
var KNOWN_METRICS = []string{
	MetricHTTPRequest,
	MetricHTTPError,
	MetricCollectRunSuccess,
	MetricCollectRunFailure,
	MetricAICall,
	MetricAICallFailure,
	MetricQueueJobDuration,
	MetricHTTPRateLimited,
	MetricHTTPSlow,
	MetricPluginHookDuration,
	MetricCustomScheduleTaskFailed,
	MetricHostCPUPercent,
	MetricHostMemPercent,
	MetricHostDiskPercent,
	MetricMySQLThreadsRunning,
	MetricMySQLQPS,
	MetricValkeyUsedMemoryPercent,
}

// GAUGE_METRICS is the single source of truth for "this metric is a gauge"
// (instantaneous value, minute bucket keeps c/s/m/n). It does not imply the
// metric may be selected as an alert rule metric (AlertRuleService excludes
// them separately).
var GAUGE_METRICS = []string{
	MetricHostCPUPercent,
	MetricHostMemPercent,
	MetricHostDiskPercent,
	MetricMySQLThreadsRunning,
	MetricMySQLQPS,
	MetricValkeyUsedMemoryPercent,
}

// DURATION_METRICS is the single source of truth for "this metric is a
// duration histogram" (both count and sum fields). Again independent of
// whether the metric is allowed as an alert rule metric.
var DURATION_METRICS = []string{
	MetricQueueJobDuration,
	MetricPluginHookDuration,
}

const (
	// keyPrefix is the Valkey minute-bucket key prefix (v11 KEY_PREFIX).
	keyPrefix = "metric:m:"
	// minuteTTLSeconds is the minute-bucket TTL in seconds (2 hours), consumed
	// by both the Expire calls and the gauge Lua script.
	minuteTTLSeconds = 7200
	// minuteTTL is the TTL as a time.Duration for the go-redis Expire calls.
	minuteTTL = minuteTTLSeconds * time.Second

	// Hash field kind suffixes (v11 field(): `<metric>|<tag>|<kind>`).
	kindCount = "c"
	kindSum   = "s"
	kindMax   = "m"
	kindMin   = "n"
)

// gaugeLua reproduces v11 MetricsService::observeGauge's single Lua script:
// count +1, sum += value, max = max(max, value), min = min(min, value), then
// refresh the TTL — all in one atomic script so concurrent same-minute gauge
// observations cannot lose a max/min update (a read-then-write split across
// two commands would). ARGV mapping: 1=c field, 2=s field, 3=m field, 4=value,
// 5=ttl seconds, 6=n field; KEYS[1] is the minute key.
const gaugeLua = `redis.call('HINCRBY', KEYS[1], ARGV[1], 1)
redis.call('HINCRBYFLOAT', KEYS[1], ARGV[2], ARGV[4])
local current = redis.call('HGET', KEYS[1], ARGV[3])
if (not current) or (tonumber(current) < tonumber(ARGV[4])) then
    redis.call('HSET', KEYS[1], ARGV[3], ARGV[4])
end
local low = redis.call('HGET', KEYS[1], ARGV[6])
if (not low) or (tonumber(low) > tonumber(ARGV[4])) then
    redis.call('HSET', KEYS[1], ARGV[6], ARGV[4])
end
redis.call('EXPIRE', KEYS[1], ARGV[5])
return 1`

// ErrMetricsUnavailable is returned by SumRecentMinutes when the minute
// buckets could not be read (Valkey unreachable / timeout / command error).
// Callers must catch it (errors.Is) and skip this round, never treat it as a
// zero observation.
var ErrMetricsUnavailable = errors.New("metrics: valkey unavailable")

// RedisClient is the narrow slice of the go-redis client MetricsService needs.
// redis.UniversalClient (global.GVA_REDIS) satisfies it directly; tests use an
// in-memory double.
type RedisClient interface {
	HIncrBy(ctx context.Context, key, field string, incr int64) *redis.IntCmd
	HIncrByFloat(ctx context.Context, key, field string, incr float64) *redis.FloatCmd
	HGetAll(ctx context.Context, key string) *redis.MapStringStringCmd
	Expire(ctx context.Context, key string, expiration time.Duration) *redis.BoolCmd
	Eval(ctx context.Context, script string, keys []string, args ...interface{}) *redis.Cmd
}

// MetricSum is the aggregate of count and sum over recent minute buckets.
type MetricSum struct {
	Count int
	Sum   float64
}

// MetricsService is the write/read contract for minute metrics. Construct with
// NewMetricsService; the zero value is not usable (client must be non-nil).
type MetricsService struct {
	client RedisClient
	now    func() time.Time
	log    *zap.Logger
}

// Option configures a MetricsService.
type Option func(*MetricsService)

// WithClock overrides the time source (used by tests and by the rollup command
// when writing into a specified minute epoch).
func WithClock(now func() time.Time) Option {
	return func(s *MetricsService) { s.now = now }
}

// WithLogger overrides the failure logger (default zap.NewNop).
func WithLogger(log *zap.Logger) Option {
	return func(s *MetricsService) { s.log = log }
}

// NewMetricsService builds a MetricsService over client. The integrator passes
// global.GVA_REDIS (a redis.UniversalClient) at wiring time.
func NewMetricsService(client RedisClient, opts ...Option) *MetricsService {
	s := &MetricsService{
		client: client,
		now:    time.Now,
		log:    zap.NewNop(),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// IncrementCounter adds by to the count field of metric|tag in the current
// minute bucket (HINCRBY, atomic). tag == "" is the untagged global count.
// Never returns/panics on Valkey failure: the observation is logged and
// dropped.
func (s *MetricsService) IncrementCounter(metric, tag string, by int) {
	minute := MinuteEpoch(s.now())
	key := minuteKey(minute)
	ctx := context.Background()
	if err := s.client.HIncrBy(ctx, key, field(metric, tag, kindCount), int64(by)).Err(); err != nil {
		s.logWriteFailure("IncrementCounter", metric, tag, err)
		return
	}
	if err := s.client.Expire(ctx, key, minuteTTL).Err(); err != nil {
		s.logWriteFailure("IncrementCounter", metric, tag, err)
	}
}

// ObserveDuration records one duration observation: count +1 (HINCRBY) and
// sum += ms (HINCRBYFLOAT). Never returns/panics on Valkey failure.
func (s *MetricsService) ObserveDuration(metric, tag string, ms float64) {
	minute := MinuteEpoch(s.now())
	key := minuteKey(minute)
	ctx := context.Background()
	if err := s.client.HIncrBy(ctx, key, field(metric, tag, kindCount), 1).Err(); err != nil {
		s.logWriteFailure("ObserveDuration", metric, tag, err)
		return
	}
	if err := s.client.HIncrByFloat(ctx, key, field(metric, tag, kindSum), ms).Err(); err != nil {
		s.logWriteFailure("ObserveDuration", metric, tag, err)
		return
	}
	if err := s.client.Expire(ctx, key, minuteTTL).Err(); err != nil {
		s.logWriteFailure("ObserveDuration", metric, tag, err)
	}
}

// ObserveGauge records one gauge observation: count +1, sum += v, max =
// max(max, v), min = min(min, v), all inside one Lua script so concurrent
// same-minute observations cannot lose a max/min update. Non-finite values
// (NaN/±Inf) are dropped without touching Valkey. Never returns/panics on
// Valkey failure.
func (s *MetricsService) ObserveGauge(metric, tag string, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	minute := MinuteEpoch(s.now())
	key := minuteKey(minute)
	value := strconv.FormatFloat(v, 'f', 6, 64)
	args := []interface{}{
		field(metric, tag, kindCount),
		field(metric, tag, kindSum),
		field(metric, tag, kindMax),
		value,
		strconv.Itoa(minuteTTLSeconds),
		field(metric, tag, kindMin),
	}
	if err := s.client.Eval(context.Background(), gaugeLua, []string{key}, args...).Err(); err != nil {
		s.logWriteFailure("ObserveGauge", metric, tag, err)
	}
}

// SumRecentMinutes returns the {count, sum} total over the last minutes minute
// buckets (inclusive of the still-filling current minute) for metric+tag. It
// reads the Valkey minute buckets directly (never metric_hour/metric_day).
//
// tag == "" sums exactly tag == "" observations, not "all tags" — cross-tag
// aggregation is the caller's job. minutes < 1 is clamped to 1.
//
// A Valkey read failure returns ErrMetricsUnavailable (not a zero sum): alert
// evaluation / anomaly detection must catch it and skip this round.
func (s *MetricsService) SumRecentMinutes(ctx context.Context, metric, tag string, minutes int) (*MetricSum, error) {
	nowMinute := MinuteEpoch(s.now())
	if minutes < 1 {
		minutes = 1
	}
	groupKey := metric + "|" + tag
	total := &MetricSum{}
	for i := 0; i < minutes; i++ {
		bucket, err := s.readMinuteBucket(ctx, nowMinute-int64(i))
		if err != nil {
			return nil, err
		}
		if v, ok := bucket[groupKey]; ok {
			total.Count += v.Count
			total.Sum += v.Sum
		}
	}
	return total, nil
}

// readMinuteBucket fetches one minute key and groups its fields by
// `<metric>|<tag>` into {count, sum}. Sum is 0.0 when the group had no s field
// in that minute (a pure counter, or a histogram minute with no observation) —
// the same collapsing SumRecentMinutes performs (v11 `$value['sum'] ?? 0.0`).
// Fields that do not split into exactly three `|`-separated parts are skipped
// (v11 readMinuteBucket behavior).
func (s *MetricsService) readMinuteBucket(ctx context.Context, minuteEpoch int64) (map[string]bucketValue, error) {
	raw, err := s.client.HGetAll(ctx, minuteKey(minuteEpoch)).Result()
	if err != nil {
		return nil, fmt.Errorf("%w: reading minute bucket (minuteEpoch=%d): %v", ErrMetricsUnavailable, minuteEpoch, err)
	}
	result := make(map[string]bucketValue)
	for f, v := range raw {
		parts := strings.Split(f, "|")
		if len(parts) != 3 {
			continue
		}
		metric, tag, kind := parts[0], parts[1], parts[2]
		bv := result[metric+"|"+tag]
		switch kind {
		case kindCount:
			bv.Count, _ = strconv.Atoi(v)
		case kindSum:
			bv.Sum, _ = strconv.ParseFloat(v, 64)
		}
		result[metric+"|"+tag] = bv
	}
	return result, nil
}

// bucketValue is one metric+tag group's count/sum within a minute bucket.
type bucketValue struct {
	Count int
	Sum   float64
}

// logWriteFailure is the single logging point for a dropped write (v11
// MetricsService::logWriteFailure): a Valkey error, or a command that returns
// a false/error on a key dirtied into a non-hash type, would otherwise vanish
// silently.
func (s *MetricsService) logWriteFailure(method, metric, tag string, err error) {
	if s.log == nil {
		return
	}
	s.log.Error("MetricsService write failed, observation dropped",
		zap.String("method", method),
		zap.String("metric", metric),
		zap.String("tag", tag),
		zap.Error(err),
	)
}

// MinuteEpoch maps a timestamp to its minute epoch (whole minutes since the
// Unix epoch): v11 `intdiv((int)floor(timestamp), 60)`.
func MinuteEpoch(t time.Time) int64 {
	return t.Unix() / 60
}

// field builds the hash field `<metric>|<tag>|<kind>` (v11 MetricsService::field).
func field(metric, tag, kind string) string {
	return metric + "|" + tag + "|" + kind
}

// minuteKey builds the Valkey minute-bucket key (v11 MetricsService::minuteKey,
// without the framework cache-prefix the PHP driver adds on top).
func minuteKey(minuteEpoch int64) string {
	return keyPrefix + strconv.FormatInt(minuteEpoch, 10)
}
