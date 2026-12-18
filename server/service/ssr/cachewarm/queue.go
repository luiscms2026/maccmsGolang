package cachewarm

import (
	"context"
	"sync"
)

// QueueName is the v11 queue name the static.warm jobs are delivered on. 05
// defines the enqueue contract; the worker that consumes it is provided by D16.
const QueueName = "static.warm"

// Queue is the queue boundary the register path enqueues through. Register
// calls Push after the task row is committed and the lock taken, exactly as v11
// Queue::push(..., 'static.warm'). The production implementation is the shared
// queue registry + enqueuer; this package never performs outbound I/O itself,
// so "失败不产生真实外发" holds regardless of the injected implementation. A
// missing boundary (nil) or a Push error is fail-closed: Register marks the
// task failed, releases the lock and returns an error — never a fake success.
type Queue interface {
	// Push enqueues one job on queue with the JSON payload. queue is always
	// QueueName ("static.warm") from this package. A non-nil error is
	// propagated to the caller.
	Push(ctx context.Context, queue string, payload []byte) error
}

// WarmPayload is the static.warm job payload for one warm task (v11 WarmJob
// data {task_id}). The worker reads the task row (URLs, force_refresh,
// total_planned) via Detail and updates progress itself.
type WarmPayload struct {
	TaskID int64 `json:"task_id"`
}

// RecordingQueue is a Queue stand-in for tests and local development: it
// records every Push call verbatim (queue name + raw payload) and never sends
// any traffic. It is the "替身" the acceptance uses to prove the enqueue
// contract without real outbound.
type RecordingQueue struct {
	mu       sync.Mutex
	pushes   []RecordedPush
	pushErr  error
	failNext bool
}

// RecordedPush is one recorded enqueue: the queue name and the exact JSON
// payload bytes.
type RecordedPush struct {
	Queue   string
	Payload []byte
}

// NewRecordingQueue returns an empty RecordingQueue.
func NewRecordingQueue() *RecordingQueue { return &RecordingQueue{} }

// SetError makes every subsequent Push return err.
func (q *RecordingQueue) SetError(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pushErr = err
}

// FailNext makes only the next Push return err (then clears the failure).
func (q *RecordingQueue) FailNext(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pushErr = err
	q.failNext = true
}

// Push implements Queue.
func (q *RecordingQueue) Push(_ context.Context, queue string, payload []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pushErr != nil {
		err := q.pushErr
		if q.failNext {
			q.pushErr = nil
			q.failNext = false
		}
		return err
	}
	q.pushes = append(q.pushes, RecordedPush{Queue: queue, Payload: append([]byte(nil), payload...)})
	return nil
}

// Pushes returns a defensive copy of every recorded push in order.
func (q *RecordingQueue) Pushes() []RecordedPush {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]RecordedPush, len(q.pushes))
	copy(out, q.pushes)
	return out
}

// Count returns the number of recorded pushes.
func (q *RecordingQueue) Count() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pushes)
}
