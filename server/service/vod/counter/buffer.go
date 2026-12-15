package counter

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Buffer names and field registered for the vod counter slice (v11
// config/buffer.php): vod_hits uses the rolling four-segment flusher, and
// vod_hits_total uses the total-only flusher (issue #7 detail_inc_hits). Both
// buffers carry a single field, "hits".
const (
	NameHits      = "vod_hits"
	NameHitsTotal = "vod_hits_total"
	FieldHits     = "hits"
)

// FlushMode is the merge mode a buffer name is registered with (v11
// ContentHitsFlusher's rolling / totalOnly constructor flags).
type FlushMode int

const (
	// ModeRolling is the rolling four-segment flush (vod_hits): hits_day /
	// hits_week / hits_month reset relative to hits_at, hits_at advances.
	ModeRolling FlushMode = iota
	// ModeTotal is the total-only flush (vod_hits_total): only hits advances.
	ModeTotal
)

// ErrUnknownBuffer is returned for a buffer name not registered in this slice
// (v11 BufferRegistry::assertKnown throws InvalidArgumentException for
// unregistered names).
var ErrUnknownBuffer = errors.New("counter: unknown buffer name")

// ModeForName returns the registered flush mode for a buffer name, or
// ErrUnknownBuffer when name is not one of this slice's buffers.
func ModeForName(name string) (FlushMode, error) {
	switch name {
	case NameHits:
		return ModeRolling, nil
	case NameHitsTotal:
		return ModeTotal, nil
	default:
		return 0, ErrUnknownBuffer
	}
}

// Pending is the drained buffer contents for one name: member → field → delta
// (v11 FlusherInterface::upsertChunk's `$rows: member => [field => 增量]`).
type Pending map[string]map[string]uint32

// Buffer is the counter-accumulation boundary (v11 CounterBuffer). The
// integrator implements it against the Valkey counter hash
// (`buffer:counter:{name}:{field}` → member → value); MemoryBuffer backs tests.
// The buffer only accumulates and reads pending increments; it never writes the
// business table — that is the Flusher's job.
type Buffer interface {
	// Incr adds by to the pending increment for (name, member, field).
	Incr(ctx context.Context, name, member, field string, by uint32) error
	// Peek returns the pending increment for (name, member, field) without
	// consuming it (v11 CounterBuffer::peek; 0 when nothing is pending).
	Peek(ctx context.Context, name, member, field string) (uint32, error)
	// Drain atomically removes and returns all pending increments for name
	// (v11 BufferFlushService's RENAME+HSCAN of the flushing hash). Draining
	// before applying is what makes the subsequent flush idempotent: a replay
	// finds an empty buffer and writes nothing.
	Drain(ctx context.Context, name string) (Pending, error)
}

// MemoryBuffer is an in-memory Buffer for tests and local development only. It
// is not shared across processes and must not be used to persist real data.
type MemoryBuffer struct {
	mu       sync.Mutex
	counters map[string]map[string]map[string]uint32 // name → field → member → delta
}

// NewMemoryBuffer returns an empty in-memory buffer.
func NewMemoryBuffer() *MemoryBuffer {
	return &MemoryBuffer{counters: make(map[string]map[string]map[string]uint32)}
}

// Incr implements Buffer.
func (b *MemoryBuffer) Incr(_ context.Context, name, member, field string, by uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	fields := b.counters[name]
	if fields == nil {
		fields = make(map[string]map[string]uint32)
		b.counters[name] = fields
	}
	members := fields[field]
	if members == nil {
		members = make(map[string]uint32)
		fields[field] = members
	}
	members[member] += by
	return nil
}

// Peek implements Buffer.
func (b *MemoryBuffer) Peek(_ context.Context, name, member, field string) (uint32, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.counters[name][field][member], nil
}

// Drain implements Buffer.
func (b *MemoryBuffer) Drain(_ context.Context, name string) (Pending, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fields := b.counters[name]
	delete(b.counters, name)
	if len(fields) == 0 {
		return Pending{}, nil
	}
	out := make(Pending)
	for field, members := range fields {
		for member, delta := range members {
			if out[member] == nil {
				out[member] = make(map[string]uint32)
			}
			out[member][field] = delta
		}
	}
	return out, nil
}

// FlushResult reports the outcome of one idempotent batch write-back.
type FlushResult struct {
	// Members is the number of distinct members merged into the snapshot store.
	Members int
}

// Flusher applies a drained buffer batch to the snapshot store (v11
// BufferFlushService + ContentHitsFlusher). It is the "Valkey CounterBuffer
// 幂等批量回写" half of the slice: one Flush drains the buffer and merges each
// member's increment into the persisted snapshot exactly once, so a second
// Flush over the same buffer is a no-op (no double count).
//
// The Valkey RENAME/HDEL/buffer_flush_log crash-recovery machinery (the
// precise-once guarantee across a crash between "drained" and "committed") is
// owned by the 16-domain shared flusher and left to the integrator; this slice
// provides the observable idempotency of the batch write-back and the exact
// merge transform.
type Flusher struct {
	store SnapshotStore
	now   func() time.Time
}

// NewFlusher returns a Flusher backed by the given snapshot store. Merge
// timestamps use time.Now; tests may override the unexported now field.
func NewFlusher(store SnapshotStore) *Flusher {
	return &Flusher{store: store, now: time.Now}
}

// Flush drains buf for name and merges the increments into the snapshot store.
// It is idempotent at the observable level: the drain happens before any write,
// so a second Flush over the same buffer finds nothing pending and returns
// FlushResult{Members:0} without touching the store. An unknown name is
// rejected with ErrUnknownBuffer (v11 registry check, before any drain).
func (f *Flusher) Flush(ctx context.Context, buf Buffer, name string) (FlushResult, error) {
	mode, err := ModeForName(name)
	if err != nil {
		return FlushResult{}, err
	}
	pending, err := buf.Drain(ctx, name)
	if err != nil {
		return FlushResult{}, err
	}
	if len(pending) == 0 {
		return FlushResult{}, nil
	}

	// Deterministic member order, matching v11 BufferFlushService's
	// sort($members, SORT_STRING).
	members := make([]string, 0, len(pending))
	for m := range pending {
		members = append(members, m)
	}
	sort.Strings(members)

	now := f.now()
	for _, member := range members {
		n := pending[member][FieldHits]
		id, err := strconv.ParseInt(member, 10, 64)
		if err != nil {
			return FlushResult{}, err
		}
		cur, err := f.store.FindSnapshot(ctx, id)
		if err != nil {
			return FlushResult{}, err
		}
		var next Snapshot
		switch mode {
		case ModeRolling:
			next = Merge(cur, n, now)
		case ModeTotal:
			next = MergeTotal(cur, n)
		}
		if err := f.store.WriteSnapshot(ctx, id, next); err != nil {
			return FlushResult{}, err
		}
	}
	return FlushResult{Members: len(members)}, nil
}
