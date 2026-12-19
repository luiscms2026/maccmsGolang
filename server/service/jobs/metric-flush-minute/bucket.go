package metricflushminute

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// BucketReader reads the raw Valkey minute-bucket hashes written by the metrics
// package (server/service/ops/metrics). The on-wire contract is the v11
// MetricsService layout: the minute bucket is one hash per minute at key
// `metric:m:<epoch>` (2h TTL), and each hash field is `<metric>|<tag>|<kind>`
// where kind is one of c (count), s (sum), m (max), n (min). This package only
// reads the buckets — it never writes to them, so it cannot corrupt the live
// metric pipeline.
type BucketReader interface {
	// ReadMinute returns the raw hash fields of the minute bucket at epoch, or
	// an empty map when the bucket does not exist. A Valkey read failure
	// returns an error (the command must fail-closed, never treat it as empty).
	ReadMinute(ctx context.Context, minuteEpoch int64) (map[string]string, error)
}

// redisBucketReader adapts a go-redis command surface to BucketReader.
type redisBucketReader struct {
	cmd redis.Cmdable
}

// NewRedisBucketReader returns a BucketReader over cmd. redis.UniversalClient
// (global.GVA_REDIS) satisfies redis.Cmdable; the integrator passes it at
// wiring time. A nil cmd is fail-closed: reads return an error rather than
// panic or fabricate an empty bucket.
func NewRedisBucketReader(cmd redis.Cmdable) BucketReader {
	return redisBucketReader{cmd: cmd}
}

// ReadMinute implements BucketReader.
func (r redisBucketReader) ReadMinute(ctx context.Context, minuteEpoch int64) (map[string]string, error) {
	if r.cmd == nil {
		return nil, fmt.Errorf("%w: nil valkey client", ErrMetricsUnavailable)
	}
	raw, err := r.cmd.HGetAll(ctx, minuteKey(minuteEpoch)).Result()
	if err != nil {
		return nil, fmt.Errorf("%w: reading minute bucket (minuteEpoch=%d): %v", ErrMetricsUnavailable, minuteEpoch, err)
	}
	if raw == nil {
		raw = map[string]string{}
	}
	return raw, nil
}

// minuteKey builds the Valkey minute-bucket key (v11 MetricsService::minuteKey,
// minus the framework cache prefix the PHP driver layers on top). It must stay
// byte-identical to the metrics package's writer key or the flush would read a
// different (empty) key and silently drop every observation.
func minuteKey(minuteEpoch int64) string {
	return "metric:m:" + strconv.FormatInt(minuteEpoch, 10)
}

// bucketValue is one metric+tag group's count/sum/max/min within one minute.
// Sum/Max/Min are nil only when the corresponding field was absent (a pure
// counter has no s/m/n field; a duration histogram has no m/n field).
type bucketValue struct {
	Count int
	Sum   *float64
	Max   *float64
	Min   *float64
}

// parseMinuteBucket converts a raw minute-bucket hash into `<metric>|<tag>`
// groups (v11 MetricsService::readMinuteBucket). A field that does not split
// into exactly three `|`-separated parts is skipped (v11 behavior — it is not a
// valid observation); a group's count defaults to 0 and its sum/max/min stay
// nil until the corresponding field is seen.
func parseMinuteBucket(raw map[string]string) map[string]bucketValue {
	result := make(map[string]bucketValue, len(raw))
	for f, v := range raw {
		parts := strings.Split(f, "|")
		if len(parts) != 3 {
			continue
		}
		metric, tag, kind := parts[0], parts[1], parts[2]
		gk := metric + "|" + tag
		bv := result[gk]
		switch kind {
		case "c":
			bv.Count, _ = strconv.Atoi(v)
		case "s":
			bv.Sum = floatField(v)
		case "m":
			bv.Max = floatField(v)
		case "n":
			bv.Min = floatField(v)
		}
		result[gk] = bv
	}
	return result
}

// floatField parses a sum/max/min field value the way v11's `(float) $value`
// cast does: a present-but-malformed value becomes 0.0, never nil — only an
// absent field is nil (the null-vs-zero distinction is meaningful downstream).
func floatField(s string) *float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		f = 0
	}
	return &f
}
