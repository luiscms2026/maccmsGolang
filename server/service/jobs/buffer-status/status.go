// Package bufferstatus implements the v11 `php think buffer:status` command
// (D16, 2026-09-11 plan「异步批量写入」/「阶段 2D」2D1「组件」): a read-only
// report over the registered async-count buffers' Valkey accumulation state.
//
// For every name in the buffer.Registry it reports the pending approximation,
// each registered field's counter-hash length, whether a crashed flush left a
// flushing key behind, and the last successful flush time; a buffer whose last
// flush is older than interval×10 seconds is reported with a warning and an
// error log line (v11 BufferStatus.php). A buffer that never flushed is
// informational, not a warning (a freshly started deployment has not had its
// first buffer:flush round yet).
//
// The command is read-only: it never writes business data and never mutates the
// Valkey counters. It is fail-closed: a missing registry/Valkey client or any
// real Valkey read failure returns an error (non-zero exit) instead of printing
// a partial or fabricated success. Registering the command into the schedule
// registry is the integrator's serial wiring, not this package's concern.
package bufferstatus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"github.com/redis/go-redis/v9"
)

// DefaultInterval is the v11 config/buffer.php `interval` default (seconds).
// It feeds the stale-flush threshold `interval × 10` (v11 ConfigService
// `buffer.interval`, default 60).
const DefaultInterval = 60

// statusClient is the narrow read-only Valkey command surface the status
// command needs: GET (pending / last-flush), HLEN (counter hash length) and
// SCAN (leftover flushing keys). It is deliberately read-only — no DEL/FLUSH/
// SET — so a mis-wired status command can never mutate the buffers it reports.
type statusClient interface {
	get(ctx context.Context, key string) (string, error)
	hlen(ctx context.Context, key string) (int64, error)
	scanMatch(ctx context.Context, pattern string) ([]string, error)
}

// FieldLength pairs a registered field with its counter-hash length, preserving
// the registry's field order (v11 iterates fieldLengths in insertion order).
type FieldLength struct {
	Field  string
	Length int64
}

// EntryStatus is one registered buffer's reported state.
type EntryStatus struct {
	Name        string
	Pending     int64
	Fields      []FieldLength
	HasLeftover bool
	// LastFlush is nil when the buffer never flushed successfully.
	LastFlush *time.Time
	// StaleAge is the seconds since the last successful flush when it exceeds
	// interval×10, and 0 otherwise (a never-flushed buffer is 0, not stale).
	StaleAge int64
}

// Report is the full buffer:status outcome: the threshold in effect and one
// entry per registered buffer in registry order.
type Report struct {
	Interval int
	Entries  []EntryStatus
}

// Summary renders the report as the v11 command output text (the Symfony
// <info>/<error> tags are dropped, matching the plain-text rendering used by
// the sibling bufferflush.Summary). Each name is followed by its pending
// approximation, per-field hash lengths, leftover-flushing flag and last-flush
// time; a stale buffer appends the 警告 line. The output is stable and
// substring-assertable (v11 BufferStatusCommandTest).
func (r Report) Summary() string {
	var b strings.Builder
	limit := int64(r.Interval) * 10
	for _, e := range r.Entries {
		b.WriteString(e.Name)
		b.WriteByte('\n')
		fmt.Fprintf(&b, "  pending(近似): %d\n", e.Pending)
		for _, f := range e.Fields {
			fmt.Fprintf(&b, "  hash[%s]: %d\n", f.Field, f.Length)
		}
		if e.HasLeftover {
			b.WriteString("  遗留 flushing key: 是\n")
		} else {
			b.WriteString("  遗留 flushing key: 否\n")
		}
		if e.LastFlush == nil {
			b.WriteString("  最近刷写时间: 从未刷写\n")
			continue
		}
		b.WriteString("  最近刷写时间: " + e.LastFlush.Format("2006-01-02 15:04:05") + "\n")
		if e.StaleAge > 0 {
			fmt.Fprintf(&b, "  警告：距上次成功刷写已 %d 秒，超过 interval×10（%d 秒）\n", e.StaleAge, limit)
		}
	}
	return b.String()
}

// Command is the buffer:status command. It holds the explicit registry (the
// Go equivalent of v11 config/buffer.php — the single place the supported
// buffers are declared), the read-only Valkey command surface, the project key
// prefix, the buffer interval and an optional error logger for the stale
// warning. It never fabricates names: it reports exactly the names the
// registry declares and nothing else.
type Command struct {
	registry *buffer.Registry
	rdb      statusClient
	prefix   string
	interval int
	now      func() time.Time
	logf     func(format string, args ...any)
}

// New returns the production buffer:status command over rdb (a go-redis command
// surface) and the explicit buffer registry. prefix is the project/environment
// key prefix (01-boundaries.md §4); an empty prefix yields the bare v11 keys.
// interval is the buffer interval in seconds (v11 buffer.interval); a value <= 0
// falls back to DefaultInterval. The stale-warning error log is a no-op unless
// WithLogger is used.
func New(registry *buffer.Registry, rdb redis.Cmdable, prefix string, interval int) *Command {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Command{
		registry: registry,
		rdb:      redisStatus{cmd: rdb},
		prefix:   prefix,
		interval: interval,
		now:      time.Now,
	}
}

// newCommand is the test constructor over the narrow statusClient with an
// injectable clock and logger.
func newCommand(registry *buffer.Registry, rdb statusClient, prefix string, interval int, now func() time.Time, logf func(format string, args ...any)) *Command {
	if interval <= 0 {
		interval = DefaultInterval
	}
	if now == nil {
		now = time.Now
	}
	return &Command{registry: registry, rdb: rdb, prefix: prefix, interval: interval, now: now, logf: logf}
}

// WithLogger sets the error logger invoked once per stale buffer (v11
// Log::record(..., 'error')). It returns the command for chaining. A nil logger
// silences the warning log (the summary line is still emitted).
func (c *Command) WithLogger(logf func(format string, args ...any)) *Command {
	c.logf = logf
	return c
}

// errNilRedis is returned when the go-redis command surface is nil, so a
// mis-wired Command fails closed instead of panicking.
var errNilRedis = errors.New("bufferstatus: nil redis client")

// Run walks the registered buffers and reports each one's Valkey state. It
// returns an error only for a fail-closed precondition (missing registry or
// Valkey client) or a real Valkey read failure — never for a missing key, which
// is the normal "nothing pending / never flushed" state. The overall command
// always succeeds (nil error) when it can read the state, matching v11's exit-0
// contract even when stale warnings are emitted.
func (c *Command) Run(ctx context.Context) (Report, error) {
	if c.registry == nil {
		return Report{}, errors.New("bufferstatus: registry not wired (missing dependency)")
	}
	if c.rdb == nil {
		return Report{}, errNilRedis
	}

	limit := int64(c.interval) * 10
	report := Report{Interval: c.interval}
	for _, name := range c.registry.Names() {
		fields, err := c.registry.Fields(name)
		if err != nil {
			return Report{}, err
		}

		entry := EntryStatus{Name: name, Fields: make([]FieldLength, 0, len(fields))}

		pending, err := c.readPending(ctx, name)
		if err != nil {
			return Report{}, err
		}
		entry.Pending = pending

		for _, field := range fields {
			length, err := c.rdb.hlen(ctx, c.prefix+buffer.CounterKey(name, field))
			if err != nil {
				return Report{}, fmt.Errorf("bufferstatus: %s: read counter hash length %s: %w", name, field, err)
			}
			entry.Fields = append(entry.Fields, FieldLength{Field: field, Length: length})
		}

		hasLeftover, err := c.hasLeftover(ctx, name, fields)
		if err != nil {
			return Report{}, err
		}
		entry.HasLeftover = hasLeftover

		lastFlush, err := c.readLastFlush(ctx, name)
		if err != nil {
			return Report{}, err
		}
		if lastFlush != nil {
			age := c.now().Unix() - lastFlush.Unix()
			if age > limit {
				entry.StaleAge = age
				if c.logf != nil {
					c.logf("buffer:status 检测到 %s 超过 interval×10 未成功刷写（距今 %d 秒）", name, age)
				}
			}
			entry.LastFlush = lastFlush
		}

		report.Entries = append(report.Entries, entry)
	}
	return report, nil
}

// readPending reads the per-name pending approximation (v11
// BufferKeys::pending). A missing key is the normal "nothing pending" state and
// yields 0; a real Valkey failure is returned. A malformed (non-integer) value
// yields 0, matching PHP's `(int)` cast in v11.
func (c *Command) readPending(ctx context.Context, name string) (int64, error) {
	raw, err := c.rdb.get(ctx, c.prefix+buffer.PendingKey(name))
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("bufferstatus: %s: read pending: %w", name, err)
	}
	return parseNonNegative(raw), nil
}

// readLastFlush reads the per-name last-flush timestamp (v11
// BufferKeys::lastFlush). A missing key is the normal "never flushed" state and
// yields (nil, nil); a real Valkey failure is returned. A malformed value is
// coerced to 0 (PHP `(int)` cast), which makes the buffer appear maximally
// stale and thus surface the anomaly instead of hiding it.
func (c *Command) readLastFlush(ctx context.Context, name string) (*time.Time, error) {
	raw, err := c.rdb.get(ctx, c.prefix+buffer.LastFlushKey(name))
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("bufferstatus: %s: read last flush: %w", name, err)
	}
	ts := parseNonNegative(raw)
	t := time.Unix(ts, 0)
	return &t, nil
}

// hasLeftover reports whether any field of name has a leftover flushing hash
// (v11 hasLeftoverFlushingKey: SCAN for buffer:counter:<name>:<field>:flushing:*).
// The first match short-circuits the remaining fields.
func (c *Command) hasLeftover(ctx context.Context, name string, fields []string) (bool, error) {
	for _, field := range fields {
		keys, err := c.rdb.scanMatch(ctx, c.prefix+buffer.CounterFlushingPattern(name, field))
		if err != nil {
			return false, fmt.Errorf("bufferstatus: %s: scan leftover flushing keys %s: %w", name, field, err)
		}
		if len(keys) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// parseNonNegative parses a Valkey integer string, returning 0 for a missing
// value, an empty string or a malformed one — matching v11's `(int)` cast.
func parseNonNegative(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// redisStatus adapts a go-redis command surface to the narrow statusClient. A
// nil command surface fails closed with errNilRedis instead of panicking.
type redisStatus struct {
	cmd redis.Cmdable
}

func (r redisStatus) get(ctx context.Context, key string) (string, error) {
	if r.cmd == nil {
		return "", errNilRedis
	}
	return r.cmd.Get(ctx, key).Result()
}

func (r redisStatus) hlen(ctx context.Context, key string) (int64, error) {
	if r.cmd == nil {
		return 0, errNilRedis
	}
	return r.cmd.HLen(ctx, key).Result()
}

func (r redisStatus) scanMatch(ctx context.Context, pattern string) ([]string, error) {
	if r.cmd == nil {
		return nil, errNilRedis
	}
	var out []string
	var cursor uint64
	for {
		keys, next, err := r.cmd.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return nil, err
		}
		out = append(out, keys...)
		cursor = next
		if cursor == 0 {
			return out, nil
		}
	}
}
