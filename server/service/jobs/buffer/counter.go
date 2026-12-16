package buffer

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// CounterBuffer is the write side of the async counter buffer (v11
// app/common/buffer/CounterBuffer.php): Incr accumulates a delta into the live
// Valkey counter hash (HINCRBY) and bumps the per-name pending approximation
// (INCR); Peek reads the not-yet-flushed increment (HGET). Business code calls
// only Incr/Peek and never touches the Valkey keys directly; the flush half
// (RENAME drain → chunk → business upsert) lives in service/jobs/bufferflush.
//
// name/field must be registered (AssertKnownField) — an unregistered pair is a
// coding error and is returned, never silently spliced into a key. The registry
// list is the one place the supported buffers are declared; anything not listed
// is deliberately unsupported, so a caller cannot fake a flush for a buffer
// that has no real Flusher.
type CounterBuffer struct {
	registry *Registry
	rdb      redis.Cmdable
	prefix   string
}

// errNilRedis is returned when the go-redis command surface is nil (missing
// dependency), so a mis-wired CounterBuffer fails closed instead of panicking.
var errNilRedis = errors.New("buffer: counter buffer: nil redis client")

// NewCounterBuffer returns a CounterBuffer over rdb. prefix is the
// project/environment key prefix applied uniformly to every key
// (01-boundaries.md §4); an empty prefix yields the bare v11 keys.
func NewCounterBuffer(registry *Registry, rdb redis.Cmdable, prefix string) *CounterBuffer {
	return &CounterBuffer{registry: registry, rdb: rdb, prefix: prefix}
}

// Incr adds by to the pending increment for (name, member, field). It does
// HINCRBY on the counter hash and INCR on the pending approximation. A Valkey
// failure is returned (never silently swallowed here) so the caller decides the
// degradation policy — the v11 CounterBuffer swallows at this exact point, but
// the Go slices (vod/counter, live/counter) already surface Buffer errors to
// their callers, so surfacing keeps one honest contract.
func (b *CounterBuffer) Incr(ctx context.Context, name, member, field string, by uint32) error {
	if err := b.registry.AssertKnownField(name, field); err != nil {
		return err
	}
	if b.rdb == nil {
		return errNilRedis
	}
	key := b.prefix + CounterKey(name, field)
	if err := b.rdb.HIncrBy(ctx, key, member, int64(by)).Err(); err != nil {
		return fmt.Errorf("buffer: incr %s %s: %w", key, member, err)
	}
	if err := b.rdb.Incr(ctx, b.prefix+PendingKey(name)).Err(); err != nil {
		return fmt.Errorf("buffer: incr pending %s: %w", name, err)
	}
	return nil
}

// Peek returns the pending increment for (name, member, field) without
// consuming it (v11 CounterBuffer::peek; 0 when nothing is pending). A missing
// member yields 0; only a real Valkey failure or an unregistered field yields an
// error.
func (b *CounterBuffer) Peek(ctx context.Context, name, member, field string) (uint32, error) {
	if err := b.registry.AssertKnownField(name, field); err != nil {
		return 0, err
	}
	if b.rdb == nil {
		return 0, errNilRedis
	}
	key := b.prefix + CounterKey(name, field)
	raw, err := b.rdb.HGet(ctx, key, member).Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("buffer: peek %s %s: %w", key, member, err)
	}
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("buffer: peek %s %s: malformed increment %q", key, member, raw)
	}
	return uint32(n), nil
}
