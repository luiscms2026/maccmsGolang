// Package buffer implements the D16 async-count-buffer registry and write
// side (v11 app/common/buffer/BufferRegistry.php + CounterBuffer.php +
// BufferKeys.php). It is the read-mostly half of the 16-domain "异步批量写入"
// machinery: business code only calls CounterBuffer.Incr/Peek and never touches
// the Valkey keys directly; the flush orchestration (lock, RENAME drain,
// chunking, buffer_flush_log, crash recovery) lives in the sibling
// service/jobs/bufferflush package, which drives the Flusher interface declared
// here. The two packages together mirror v11's BufferRegistry / CounterBuffer /
// BufferFlushService split.
package buffer

// BufferKeys mirrors v11 app/common/buffer/BufferKeys.php: the raw (unprefixed)
// Valkey key shapes for the async counter buffer. Production applies the
// project/environment key prefix uniformly before sending (01-boundaries.md
// §4); an empty prefix yields the bare v11 keys.
//
// counter(name, field) is the live accumulation hash (HINCRBY side);
// counterFlushing(name, field, batchId) is the RENAME target that a flush
// drains; the remaining keys are the pending/trigger/lock/last_flush bookkeeping.
func CounterKey(name, field string) string {
	return "buffer:counter:" + name + ":" + field
}

// CounterFlushingKey returns the flushing hash key for one batch.
func CounterFlushingKey(name, field, batchID string) string {
	return "buffer:counter:" + name + ":" + field + ":flushing:" + batchID
}

// CounterFlushingPattern matches every flushing hash of one (name, field)
// regardless of batch id — used by findLeftoverBatchId to locate the batch a
// crashed flush left behind.
func CounterFlushingPattern(name, field string) string {
	return "buffer:counter:" + name + ":" + field + ":flushing:*"
}

// PendingKey is the per-name pending-approximation counter (v11
// BufferKeys::pending). It only influences early-flush triggers, never
// correctness.
func PendingKey(name string) string { return "buffer:pending:" + name }

// TriggerKey is the per-name early-flush trigger lock (v11
// BufferKeys::trigger).
func TriggerKey(name string) string { return "buffer:trigger:" + name }

// LockKey is the per-name flush lock (v11 BufferKeys::lock).
func LockKey(name string) string { return "buffer:lock:" + name }

// LastFlushKey is the per-name last-flush timestamp (v11
// BufferKeys::lastFlush).
func LastFlushKey(name string) string { return "buffer:last_flush:" + name }
