package sse

import (
	"context"
	"errors"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// Valkey key layout (no additional prefix — the integrator may add one if the
// shared instance uses a namespace; PUBLISH/SUBSCRIBE channel names and regular
// keys are two independent mechanisms and must both be namespaced consistently).
const (
	valkeySeqKey    = "sse:seq"
	valkeyConnKey   = "sse:conns"   // + ":" + node
	valkeyChanKey   = "sse:chan:"   // + channel (pub/sub)
	valkeyWindowKey = "sse:window:" // + idx|data|trim + ":" + channel
)

func seqKey() string                      { return valkeySeqKey }
func leaseKey(node string) string         { return valkeyConnKey + ":" + node }
func pubsubChannel(channel string) string { return valkeyChanKey + channel }
func windowIdxKey(channel string) string  { return valkeyWindowKey + "idx:" + channel }
func windowDataKey(channel string) string { return valkeyWindowKey + "data:" + channel }
func windowTrimKey(channel string) string { return valkeyWindowKey + "trim:" + channel }

// windowAppendLua mirrors v11 EventWindow::APPEND_LUA: add the (id,payload)
// pair, trim the oldest entries past windowSize, advance the trim marker, and
// refresh the three keys' TTL — atomically, so the index, payload and trim
// marker never diverge under concurrent appends.
const windowAppendLua = `
local idxKey, dataKey, trimKey = KEYS[1], KEYS[2], KEYS[3]
local id, payload, windowSize, ttl = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4]

redis.call('ZADD', idxKey, id, id)
redis.call('HSET', dataKey, id, payload)

local total = redis.call('ZCARD', idxKey)
if total > windowSize then
  local overflow = total - windowSize
  local evicted = redis.call('ZRANGE', idxKey, 0, overflow - 1)
  if #evicted > 0 then
    redis.call('ZREM', idxKey, unpack(evicted))
    redis.call('HDEL', dataKey, unpack(evicted))
    local maxEvicted = tonumber(evicted[#evicted])
    local curTrim = redis.call('GET', trimKey)
    if (not curTrim) or maxEvicted > tonumber(curTrim) then
      redis.call('SET', trimKey, maxEvicted)
    end
  end
end

redis.call('EXPIRE', idxKey, ttl)
redis.call('EXPIRE', dataKey, ttl)
redis.call('EXPIRE', trimKey, ttl)
return 1
`

// leaseAcquireLua mirrors v11 SseConnectionLimiter::ACQUIRE_LUA: purge expired
// leases, then reject if at capacity, else add the new lease — atomically.
const leaseAcquireLua = `
local key, member, now, expireAt, maxConnections = KEYS[1], ARGV[1], tonumber(ARGV[2]), ARGV[3], tonumber(ARGV[4])

redis.call('ZREMRANGEBYSCORE', key, '-inf', now)

local current = redis.call('ZCARD', key)
if current >= maxConnections then
  return 0
end

redis.call('ZADD', key, expireAt, member)
return 1
`

// ValkeyStore is the production Store backed by go-redis. It is the only place
// the SSE infrastructure touches Valkey; the Lua scripts above mirror the
// MemStore semantics exactly. This path is not exercised by the synthetic test
// suite (no Valkey instance), but it compiles against the pinned go-redis v9.
type ValkeyStore struct {
	rdb redis.UniversalClient
}

// NewValkeyStore returns a ValkeyStore over rdb.
func NewValkeyStore(rdb redis.UniversalClient) *ValkeyStore {
	return &ValkeyStore{rdb: rdb}
}

func (s *ValkeyStore) Sequence(ctx context.Context) (int64, error) {
	return s.rdb.Incr(ctx, seqKey()).Result()
}

func (s *ValkeyStore) WindowAppend(ctx context.Context, channel string, ev Event, windowSize, ttlSec int) error {
	payload, err := marshalPayload(ev)
	if err != nil {
		return err
	}
	res := s.rdb.Eval(ctx, windowAppendLua,
		[]string{windowIdxKey(channel), windowDataKey(channel), windowTrimKey(channel)},
		strconv.FormatInt(ev.ID, 10), string(payload), strconv.Itoa(windowSize), strconv.Itoa(ttlSec))
	return res.Err()
}

func (s *ValkeyStore) WindowSince(ctx context.Context, channel string, lastID int64) ([]Event, int64, error) {
	ids, err := s.rdb.ZRangeByScore(ctx, windowIdxKey(channel), &redis.ZRangeBy{
		Min: "(" + strconv.FormatInt(lastID, 10),
		Max: "+inf",
	}).Result()
	if err != nil {
		return nil, 0, err
	}

	events := make([]Event, 0, len(ids))
	if len(ids) > 0 {
		rows, err := s.rdb.HMGet(ctx, windowDataKey(channel), ids...).Result()
		if err != nil {
			return nil, 0, err
		}
		for i := range ids {
			raw, ok := rows[i].(string)
			if !ok || raw == "" {
				// Index survives but payload expired/evicted: skip; the caller
				// falls back to resync/full pull.
				continue
			}
			ev, err := unmarshalPayload([]byte(raw))
			if err != nil {
				continue
			}
			events = append(events, ev)
		}
	}

	trimRaw, err := s.rdb.Get(ctx, windowTrimKey(channel)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, 0, err
	}
	var trim int64
	if !errors.Is(err, redis.Nil) {
		trim, _ = strconv.ParseInt(trimRaw, 10, 64)
	}
	return events, trim, nil
}

func (s *ValkeyStore) Publish(ctx context.Context, channel, payload string) error {
	return s.rdb.Publish(ctx, pubsubChannel(channel), payload).Err()
}

func (s *ValkeyStore) LeaseAcquire(ctx context.Context, node, connID string, leaseTTL int64, now, maxConns int64) (bool, error) {
	res := s.rdb.Eval(ctx, leaseAcquireLua,
		[]string{leaseKey(node)},
		connID, strconv.FormatInt(now, 10), strconv.FormatInt(now+leaseTTL, 10), strconv.FormatInt(maxConns, 10))
	if res.Err() != nil {
		return false, res.Err()
	}
	n, err := res.Int()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (s *ValkeyStore) LeaseRenew(ctx context.Context, node, connID string, leaseTTL, now int64) error {
	// XX: only extend an existing member. Re-adding an unknown id (e.g. one
	// whose lease just expired and was swept) would resurrect a dead slot and
	// leak connection capacity, contradicting the Store contract.
	return s.rdb.ZAddArgs(ctx, leaseKey(node), redis.ZAddArgs{
		XX:      true,
		Members: []redis.Z{{Score: float64(now + leaseTTL), Member: connID}},
	}).Err()
}

func (s *ValkeyStore) LeaseRelease(ctx context.Context, node, connID string) error {
	return s.rdb.ZRem(ctx, leaseKey(node), connID).Err()
}

func (s *ValkeyStore) LeaseCount(ctx context.Context, node string, now int64) (int64, error) {
	if err := s.rdb.ZRemRangeByScore(ctx, leaseKey(node), "-inf", strconv.FormatInt(now, 10)).Err(); err != nil {
		return 0, err
	}
	return s.rdb.ZCard(ctx, leaseKey(node)).Result()
}

// ValkeySourceFactory opens a ValkeySubscriptionSource per connection.
type ValkeySourceFactory struct {
	rdb redis.UniversalClient
}

// NewValkeySourceFactory returns a factory backed by rdb.
func NewValkeySourceFactory(rdb redis.UniversalClient) *ValkeySourceFactory {
	return &ValkeySourceFactory{rdb: rdb}
}

// Open returns a fresh subscription source for channels.
func (f *ValkeySourceFactory) Open(channels []string) (SubscriptionSource, error) {
	return &ValkeySubscriptionSource{rdb: f.rdb, channels: channels}, nil
}

// ValkeySubscriptionSource is the production SubscriptionSource: a dedicated
// Valkey connection in subscribe mode (Pub/Sub must not share the command
// connection). It collects one message per poll so a high-rate channel cannot
// starve the heartbeat/lifetime checks.
type ValkeySubscriptionSource struct {
	rdb      redis.UniversalClient
	channels []string
	pubsub   *redis.PubSub
}

func (s *ValkeySubscriptionSource) Poll(ctx context.Context) ([]Event, error) {
	if s.pubsub == nil {
		names := make([]string, len(s.channels))
		for i, c := range s.channels {
			names[i] = pubsubChannel(c)
		}
		s.pubsub = s.rdb.Subscribe(ctx, names...)
		if _, err := s.pubsub.Receive(ctx); err != nil {
			s.pubsub = nil
			return nil, nil
		}
	}

	msg, err := s.pubsub.Receive(ctx)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return []Event{}, nil // timeout: no events this round
		}
		return nil, nil // connection error / cancelled: treat as closed
	}

	m, ok := msg.(*redis.Message)
	if !ok {
		return []Event{}, nil
	}
	ev, err := unmarshalPayload([]byte(m.Payload))
	if err != nil {
		return []Event{}, nil
	}
	return []Event{ev}, nil
}

func (s *ValkeySubscriptionSource) Close() error {
	if s.pubsub == nil {
		return nil
	}
	err := s.pubsub.Close()
	s.pubsub = nil
	return err
}
