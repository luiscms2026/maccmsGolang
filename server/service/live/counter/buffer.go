package counter

import (
	"context"
	"sync"
)

// MemoryBuffer is an in-memory Buffer for tests and local development only. It
// mirrors the v11 CounterBuffer contract for the live_hits counter: Peek
// returns the not-yet-flushed increment, Incr accumulates a delta, and
// DrainAll returns and atomically clears every pending id→n chunk. It is not
// shared across processes and must not be used to persist real data.
type MemoryBuffer struct {
	mu      sync.Mutex
	pending map[uint32]uint32
}

// NewMemoryBuffer returns an empty MemoryBuffer.
func NewMemoryBuffer() *MemoryBuffer {
	return &MemoryBuffer{pending: make(map[uint32]uint32)}
}

// Peek implements Buffer: the buffered increment for id (0 when absent). v11
// CounterBuffer::peek returns 0 for a missing member and on Valkey failure.
func (b *MemoryBuffer) Peek(_ context.Context, id uint32) uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pending[id]
}

// Incr implements Buffer: accumulates by into the buffered increment for id.
// v11 CounterBuffer::incr('live_hits', id, 'hits', by) does a Redis HINCRBY;
// the column cap is applied later by hits.Merge at flush time, not here.
func (b *MemoryBuffer) Incr(_ context.Context, id uint32, by uint32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending[id] += by
}

// DrainAll implements Buffer: it returns every pending id→n increment and
// resets the buffer to empty, atomically. This mirrors the v11 flush flow that
// RENAMEs the counter hash into a flushing batch and then reads it, so a
// concurrent hit lands in a fresh buffer and is never lost or double-flushed.
func (b *MemoryBuffer) DrainAll(_ context.Context) (map[uint32]uint32, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.pending
	b.pending = make(map[uint32]uint32)
	return out, nil
}

// Restore implements Buffer: it merges the given chunks back into the pending
// buffer by addition. This is the recovery half of a failed flush — the chunks
// drained before the write are put back so a retry persists them, and any
// concurrent increments that landed after DrainAll are preserved (add, not
// overwrite), matching v11's "a concurrent hit lands in a fresh buffer" RENAME
// semantics.
func (b *MemoryBuffer) Restore(_ context.Context, chunks map[uint32]uint32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, n := range chunks {
		b.pending[id] += n
	}
}
