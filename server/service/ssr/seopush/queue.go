package seopush

import (
	"context"
	"sync"
)

// QueueName is the v11 queue name the seo.push jobs are delivered on. 05
// defines the enqueue contract; the worker that consumes it (and the registry
// entry) is provided by D16.
const QueueName = "seo.push"

// Queue is the queue boundary the register paths enqueue through. Register and
// RegisterBatch call Push after the task row(s) are committed, exactly as v11
// Queue::push(..., 'seo.push'). The production implementation is the shared
// queue registry + enqueuer; this package never performs outbound I/O itself,
// so "失败不产生真实外发" holds regardless of the injected implementation.
type Queue interface {
	// Push enqueues one job on queue with the JSON payload. queue is always
	// QueueName ("seo.push") from this package. A non-nil error is propagated
	// to the caller (the task row remains committed, mirroring v11's
	// queue-push-after-transaction-commit ordering).
	Push(ctx context.Context, queue string, payload []byte) error
}

// PushPayload is the seo.push job payload for a single task push (v11 PushJob
// data {task_id}).
type PushPayload struct {
	TaskID int64 `json:"task_id"`
}

// BatchPagePayload is the seo.push job payload for the all_pages relay (v11
// BatchPageJob data {batch, admin_id}). The nested BatchInput has page already
// set to the next page and AllPages=true.
type BatchPagePayload struct {
	Batch   BatchInput `json:"batch"`
	AdminID *int64     `json:"admin_id,omitempty"`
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
