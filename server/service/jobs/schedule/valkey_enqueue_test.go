package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// fakeQueueClient simulates the narrow Valkey surface the enqueuer uses (a
// single RPush). It records the key and payloads and can inject a failure, so
// the enqueuer's key shape, payload shape and fail-closed behaviour are
// asserted without a Valkey instance.
type fakeQueueClient struct {
	keys    []string
	values  [][]byte
	fail    bool
	failErr error
}

func (f *fakeQueueClient) RPush(_ context.Context, key string, values ...any) error {
	if f.fail {
		return f.failErr
	}
	f.keys = append(f.keys, key)
	for _, v := range values {
		b, ok := v.([]byte)
		if !ok {
			return errors.New("fakeQueueClient: non-[]byte value")
		}
		f.values = append(f.values, b)
	}
	return nil
}

// TestValkeyEnqueuerPushShapeAndKey asserts the producer writes the v11
// `{queues:schedule.run}` list key (under the configured prefix) with the
// {run_id, key} payload shape — the exact contract the Go worker consumes.
func TestValkeyEnqueuerPushShapeAndKey(t *testing.T) {
	client := &fakeQueueClient{}
	enq := NewValkeyEnqueuer(client, "proj:")

	if err := enq.Enqueue(context.Background(), 42, "buffer_flush"); err != nil {
		t.Fatalf("Enqueue error = %v", err)
	}
	if len(client.keys) != 1 || client.keys[0] != "proj:{queues:schedule.run}" {
		t.Fatalf("pushed key = %v, want [proj:{queues:schedule.run}]", client.keys)
	}
	if len(client.values) != 1 {
		t.Fatalf("pushed values = %d, want 1", len(client.values))
	}
	var p scheduleRunPayload
	if err := json.Unmarshal(client.values[0], &p); err != nil {
		t.Fatalf("payload %q is not {run_id, key} JSON: %v", client.values[0], err)
	}
	if p.RunID != 42 || p.Key != "buffer_flush" {
		t.Fatalf("payload = %+v, want run_id=42 key=buffer_flush", p)
	}
}

// TestValkeyEnqueuerNilClientFailsClosed asserts a nil client is an error
// (never a silent no-op) — the missing-dependency branch that Trigger maps to
// run recovery + 500.
func TestValkeyEnqueuerNilClientFailsClosed(t *testing.T) {
	enq := NewValkeyEnqueuer(nil, "")
	if err := enq.Enqueue(context.Background(), 1, "buffer_flush"); err == nil {
		t.Fatal("Enqueue(nil client) error = nil, want error")
	}
}

// TestValkeyEnqueuerFromRedisNilFailsClosed pins the exported production
// constructor: NewValkeyEnqueuerFromRedis(nil, prefix) must fail closed —
// return a non-nil Enqueuer that surfaces an error on Enqueue — rather than
// panic on a nil go-redis command surface. A mis-wired integrator therefore
// gets a recovered run + 500 (never a crash, never a false success).
func TestValkeyEnqueuerFromRedisNilFailsClosed(t *testing.T) {
	enq := NewValkeyEnqueuerFromRedis(nil, "")
	if enq == nil {
		t.Fatal("NewValkeyEnqueuerFromRedis(nil) returned nil Enqueuer")
	}
	if err := enq(context.Background(), 1, "buffer_flush"); err == nil {
		t.Fatal("Enqueue(nil redis client) error = nil, want error (fail closed)")
	}
}

// TestValkeyEnqueuerPushFailureReturnsError asserts a Valkey failure is
// surfaced as an error (so Trigger recovers the run and never reports false
// success).
func TestValkeyEnqueuerPushFailureReturnsError(t *testing.T) {
	client := &fakeQueueClient{fail: true, failErr: errors.New("valkey down")}
	enq := NewValkeyEnqueuer(client, "")
	if err := enq.Enqueue(context.Background(), 1, "buffer_flush"); err == nil {
		t.Fatal("Enqueue(failing client) error = nil, want error")
	}
	if len(client.keys) != 0 {
		t.Fatalf("failing client must not record a push, got %v", client.keys)
	}
}

// TestValkeyEnqueuerRealValkey exercises the production enqueuer against a real
// isolated Valkey, proving the observable enqueue over the wire: after
// Enqueue, the {queues:schedule.run} list holds exactly one {run_id,key}
// payload, and a second push appends (至少一次投递, list semantics).
//
// It needs a standalone synthetic Valkey: set VALKEY_ADDR=host:port (the test
// uses DB 13 and FlushDB at the start to isolate itself). Unset → skip; set but
// unreachable → fail (a mis-configured run cannot masquerade as a pass).
func TestValkeyEnqueuerRealValkey(t *testing.T) {
	addr := os.Getenv("VALKEY_ADDR")
	if addr == "" {
		t.Skip("VALKEY_ADDR not set; needs a standalone synthetic Valkey instance")
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 13})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("Valkey flushdb: %v", err)
	}

	const prefix = "repair9-queue:"
	enq := NewValkeyEnqueuerFromRedis(rdb, prefix)
	key := prefix + "{queues:" + ScheduleRunQueueName + "}"

	if err := enq(ctx, 7, "buffer_flush"); err != nil {
		t.Fatalf("Enqueue error = %v", err)
	}

	vals, err := rdb.LRange(ctx, key, 0, -1).Result()
	if err != nil {
		t.Fatalf("LRange %s: %v", key, err)
	}
	if len(vals) != 1 {
		t.Fatalf("queue length = %d, want 1 (values %v)", len(vals), vals)
	}
	var p scheduleRunPayload
	if err := json.Unmarshal([]byte(vals[0]), &p); err != nil {
		t.Fatalf("queued value %q is not {run_id,key} JSON: %v", vals[0], err)
	}
	if p.RunID != 7 || p.Key != "buffer_flush" {
		t.Fatalf("queued payload = %+v, want run_id=7 key=buffer_flush", p)
	}

	// A second push appends (list tail), preserving the first — observable
	// at-least-once delivery, with the consumer driving dedupe via the run row.
	if err := enq(ctx, 8, "buffer_flush"); err != nil {
		t.Fatalf("second Enqueue error = %v", err)
	}
	vals, err = rdb.LRange(ctx, key, 0, -1).Result()
	if err != nil {
		t.Fatalf("LRange after second push: %v", err)
	}
	if len(vals) != 2 {
		t.Fatalf("queue length after second push = %d, want 2", len(vals))
	}

	if err := rdb.Del(ctx, key).Err(); err != nil {
		t.Fatalf("cleanup del: %v", err)
	}
}

// TestScheduleTriggerRealValkey drives the full trigger path over a real
// GormStore (SQLite) and a real Valkey enqueuer: the trigger commits the
// running run and observably lands one job on the {queues:schedule.run} list,
// and a duplicate trigger is rejected 422 without a second enqueue.
func TestScheduleTriggerRealValkey(t *testing.T) {
	addr := os.Getenv("VALKEY_ADDR")
	if addr == "" {
		t.Skip("VALKEY_ADDR not set; needs a standalone synthetic Valkey instance")
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 13})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("Valkey flushdb: %v", err)
	}

	const prefix = "repair9-queue:"
	db := openTestDB(t)
	seedLockRow(t, db, "buffer_flush", "idle", 1)
	seedLockRow(t, db, "update_check", "idle", 1)

	svc := NewService(DefaultRegistry(), NewGormStore(db), NewValkeyEnqueuerFromRedis(rdb, prefix))

	run, err := svc.Trigger(ctx, "buffer_flush", 42)
	if err != nil {
		t.Fatalf("Trigger error = %v", err)
	}

	key := prefix + "{queues:" + ScheduleRunQueueName + "}"
	vals, err := rdb.LRange(ctx, key, 0, -1).Result()
	if err != nil {
		t.Fatalf("LRange %s: %v", key, err)
	}
	if len(vals) != 1 {
		t.Fatalf("queue length = %d, want 1", len(vals))
	}
	var p scheduleRunPayload
	if err := json.Unmarshal([]byte(vals[0]), &p); err != nil {
		t.Fatalf("queued value %q is not {run_id,key} JSON: %v", vals[0], err)
	}
	if p.RunID != run.ID || p.Key != "buffer_flush" {
		t.Fatalf("queued payload = %+v, want run_id=%d key=buffer_flush", p, run.ID)
	}

	// Duplicate trigger: already running → 422, no second enqueue.
	if _, err := svc.Trigger(ctx, "buffer_flush", 43); Code(err) != CodeScheduleAlreadyRunning {
		t.Fatalf("duplicate Trigger code = %q, want %q (err=%v)", Code(err), CodeScheduleAlreadyRunning, err)
	}
	vals, _ = rdb.LRange(ctx, key, 0, -1).Result()
	if len(vals) != 1 {
		t.Fatalf("queue length after duplicate = %d, want still 1", len(vals))
	}

	if err := rdb.Del(ctx, key).Err(); err != nil {
		t.Fatalf("cleanup del: %v", err)
	}
}

// TestValkeyEnqueuerQueueNameRegistered cross-checks the single literal the
// enqueuer pushes is the one the task registry declares (schedule.run), so the
// producer and the worker's `--queue=` list cannot drift.
func TestValkeyEnqueuerQueueNameRegistered(t *testing.T) {
	if ScheduleRunQueueName != "schedule.run" {
		t.Fatalf("ScheduleRunQueueName = %q, want schedule.run", ScheduleRunQueueName)
	}
	if strings.Contains(ScheduleRunQueueName, " ") {
		t.Fatalf("queue name must not contain spaces")
	}
}

var _ Enqueuer = NewValkeyEnqueuerFromRedis(nil, "")
