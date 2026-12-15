package dispatch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestStatusString(t *testing.T) {
	cases := map[Status]string{
		StatusPending:   "pending",
		StatusSending:   "sending",
		StatusCompleted: "completed",
		StatusFailed:    "failed",
		Status(99):      "invalid",
	}
	for s, want := range cases {
		if got := s.String(); got != want {
			t.Fatalf("Status(%d).String() = %q, want %q", s, got, want)
		}
	}
}

func TestPayload(t *testing.T) {
	q := Queue{Title: "t", Body: "b", URL: "/x", Icon: "i"}
	p := q.Payload()
	if p.Title != "t" || p.Body != "b" || p.URL != "/x" || p.Icon != "i" {
		t.Fatalf("Payload() = %+v, want t/b//x/i", p)
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name              string
		r                 SendResult
		attempts          int
		sent, failed      int64
		gone, retry       bool
		retryDelaySeconds int
	}{
		{"sent", ResultSent, 1, 1, 0, false, false, 0},
		{"gone", ResultGone, 1, 0, 1, true, false, 0},
		{"failed", ResultFailed, 1, 0, 1, false, false, 0},
		{"retryable attempt1", ResultRetryable, 1, 0, 0, false, true, 30},
		{"retryable attempt2", ResultRetryable, 2, 0, 0, false, true, 60},
		{"retryable exhausted", ResultRetryable, 3, 0, 1, false, false, 0},
		{"retryable over-exhausted", ResultRetryable, 5, 0, 1, false, false, 0},
		{"unknown", SendResult(9), 1, 0, 0, false, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sent, failed, gone, retry, delay := classify(tc.r, tc.attempts)
			if sent != tc.sent || failed != tc.failed || gone != tc.gone || retry != tc.retry {
				t.Fatalf("classify(%v,%d) = sent=%d failed=%d gone=%v retry=%v, want %d/%d/%v/%v",
					tc.r, tc.attempts, sent, failed, gone, retry, tc.sent, tc.failed, tc.gone, tc.retry)
			}
			if retry && delay != time.Duration(tc.retryDelaySeconds)*time.Second {
				t.Fatalf("retry delay = %v, want %ds", delay, tc.retryDelaySeconds)
			}
			if !retry && delay != 0 {
				t.Fatalf("non-retry delay = %v, want 0", delay)
			}
		})
	}
}

// ---- in-memory Repository ----

type memRepo struct {
	mu     sync.Mutex
	nextID int64
	queues map[int64]*Queue
	subs   map[int64]*Subscription
}

func newMemRepo() *memRepo {
	return &memRepo{nextID: 1, queues: map[int64]*Queue{}, subs: map[int64]*Subscription{}}
}

func (m *memRepo) addQueue(q Queue) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if q.ID == 0 {
		q.ID = m.nextID
		m.nextID++
	}
	cp := q
	m.queues[q.ID] = &cp
	return q.ID
}

func (m *memRepo) addSub(s Subscription) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.ID == 0 {
		s.ID = m.nextID
		m.nextID++
	}
	cp := s
	m.subs[s.ID] = &cp
	return s.ID
}

func (m *memRepo) queue(id int64) *Queue {
	m.mu.Lock()
	defer m.mu.Unlock()
	if q, ok := m.queues[id]; ok {
		cp := *q
		return &cp
	}
	return nil
}

func (m *memRepo) sub(id int64) (*Subscription, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.subs[id]; ok {
		cp := *s
		return &cp, true
	}
	return nil, false
}

func (m *memRepo) FindQueue(_ context.Context, id int64) (*Queue, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if q, ok := m.queues[id]; ok {
		cp := *q
		return &cp, true, nil
	}
	return nil, false, nil
}

func (m *memRepo) NextSubscription(_ context.Context, lastID int64) (*Subscription, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *Subscription
	for _, s := range m.subs {
		if s.ID > lastID && (best == nil || s.ID < best.ID) {
			best = s
		}
	}
	if best == nil {
		return nil, false, nil
	}
	cp := *best
	return &cp, true, nil
}

func (m *memRepo) DeleteSubscription(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.subs, id)
	return nil
}

func (m *memRepo) AdvanceCursor(_ context.Context, id, before, subID, sent, failed int64, now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q, ok := m.queues[id]
	if !ok || q.Status != StatusSending || q.LastID != before {
		return 0, nil
	}
	q.LastID = subID
	q.Sent += sent
	q.Failed += failed
	q.UpdatedAt = now
	return 1, nil
}

func (m *memRepo) CompleteQueue(_ context.Context, id, lastID int64, now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q, ok := m.queues[id]
	if !ok || q.Status != StatusSending || q.LastID != lastID {
		return 0, nil
	}
	q.Status = StatusCompleted
	q.UpdatedAt = now
	return 1, nil
}

func (m *memRepo) FailQueue(_ context.Context, id int64, now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q, ok := m.queues[id]
	if !ok || q.Status != StatusSending {
		return 0, nil
	}
	q.Status = StatusFailed
	q.UpdatedAt = now
	return 1, nil
}

func (m *memRepo) ListPending(_ context.Context, limit int) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]int64, 0)
	for _, q := range m.queues {
		if q.Status == StatusPending {
			ids = append(ids, q.ID)
		}
	}
	sortInt64s(ids)
	if limit >= 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	return ids, nil
}

func (m *memRepo) ClaimQueue(_ context.Context, id int64, now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q, ok := m.queues[id]
	if !ok || q.Status != StatusPending {
		return 0, nil
	}
	q.Status = StatusSending
	q.UpdatedAt = now
	return 1, nil
}

func (m *memRepo) ResetStuck(_ context.Context, threshold, now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := int64(0)
	for _, q := range m.queues {
		if q.Status == StatusSending && q.UpdatedAt.Before(threshold) {
			q.Status = StatusPending
			q.UpdatedAt = now
			n++
		}
	}
	return n, nil
}

func sortInt64s(s []int64) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// ---- fake Sender ----

type fakeSender struct {
	mu        sync.Mutex
	results   map[int64]SendResult // per subscription id; default ResultSent
	configErr error                // returned by AssertConfigured (batch-level config failure)
	err       error                // returned by every Send (unexpected batch-level failure)
	seen      []int64              // subscription ids delivered, in order
	onSend    func(sub Subscription)
}

func newFakeSender() *fakeSender {
	return &fakeSender{results: map[int64]SendResult{}}
}

func (f *fakeSender) AssertConfigured(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configErr
}

func (f *fakeSender) Send(_ context.Context, sub Subscription, _ Payload) (SendResult, error) {
	f.mu.Lock()
	f.seen = append(f.seen, sub.ID)
	onSend := f.onSend
	f.mu.Unlock()

	if onSend != nil {
		onSend(sub)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return ResultSent, f.err
	}
	if r, ok := f.results[sub.ID]; ok {
		return r, nil
	}
	return ResultSent, nil
}

func (f *fakeSender) seenIDs() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int64, len(f.seen))
	copy(out, f.seen)
	return out
}

var errBatchConfig = errors.New("config.webpush 未配置 VAPID 密钥")

// ---- service tests ----

func TestSendBatchReplayIsIdempotent(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	qid := repo.addQueue(Queue{Status: StatusSending, LastID: 0, UpdatedAt: now})
	s1 := repo.addSub(Subscription{Endpoint: "https://a.example/p"})
	s2 := repo.addSub(Subscription{Endpoint: "https://b.example/p"})
	s3 := repo.addSub(Subscription{Endpoint: "https://c.example/p"})
	_ = s1
	_ = s2
	_ = s3

	d := New(repo, sender)
	ctx := context.Background()

	// Batch 1: batch_size=2 -> processes s1,s2, more remain.
	res, err := d.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("SendBatch #1 error = %v", err)
	}
	if res.Outcome != OutcomeNextBatch || res.Processed != 2 {
		t.Fatalf("batch #1 = %+v, want OutcomeNextBatch processed=2", res)
	}
	if q := repo.queue(qid); q.Sent != 2 || q.Failed != 0 || q.LastID != s2 {
		t.Fatalf("queue after batch #1 = sent %d failed %d lastID %d, want 2/0/%d", q.Sent, q.Failed, q.LastID, s2)
	}

	// Replay of the SAME job (queue still StatusSending): cursor is read fresh,
	// already-advanced s1/s2 are skipped, only s3 remains.
	res, err = d.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("replay error = %v", err)
	}
	if res.Outcome != OutcomeCompleted || res.Processed != 1 {
		t.Fatalf("replay = %+v, want OutcomeCompleted processed=1", res)
	}
	if q := repo.queue(qid); q.Sent != 3 || q.Failed != 0 || q.LastID != s3 || q.Status != StatusCompleted {
		t.Fatalf("queue after replay = sent %d failed %d lastID %d status %v, want 3/0/%d/completed",
			q.Sent, q.Failed, q.LastID, q.Status, s3)
	}
	if got := sender.seenIDs(); len(got) != 3 || got[0] != s1 || got[1] != s2 || got[2] != s3 {
		t.Fatalf("sent order = %v, want [%d %d %d] each exactly once", got, s1, s2, s3)
	}

	// Replay after completion: not StatusSending -> dropped, no double count.
	res, err = d.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("post-complete replay error = %v", err)
	}
	if res.Outcome != OutcomeDrop {
		t.Fatalf("post-complete replay = %+v, want OutcomeDrop", res)
	}
	if q := repo.queue(qid); q.Sent != 3 || q.Failed != 0 {
		t.Fatalf("post-complete replay mutated queue: sent %d failed %d, want 3/0", q.Sent, q.Failed)
	}
}

func TestSendBatchConfigErrorFailsEvenWhenCursorExhausted(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	// Cursor already past every subscription: the loop would complete if it ran.
	qid := repo.addQueue(Queue{Status: StatusSending, LastID: 1000, UpdatedAt: now})
	sender.configErr = errBatchConfig

	d := New(repo, sender)
	res, err := d.SendBatch(context.Background(), qid, 1, 2, now)
	if err != errBatchConfig {
		t.Fatalf("SendBatch error = %v, want the batch-level error", err)
	}
	if res.Outcome != OutcomeFailed {
		t.Fatalf("SendBatch = %+v, want OutcomeFailed (config checked before the loop)", res)
	}
	if q := repo.queue(qid); q.Status != StatusFailed {
		t.Fatalf("queue status = %v, want StatusFailed", q.Status)
	}
}

func TestSendBatchMissingQueueIsDrop(t *testing.T) {
	d := New(newMemRepo(), newFakeSender())
	res, err := d.SendBatch(context.Background(), 999, 1, 2, time.Now())
	if err != nil {
		t.Fatalf("SendBatch(missing) error = %v", err)
	}
	if res.Outcome != OutcomeDrop {
		t.Fatalf("SendBatch(missing) = %+v, want OutcomeDrop", res)
	}
}

func TestSendBatchQueueNotSendingIsDrop(t *testing.T) {
	// v11 PushJobTest「status 不是 1（如已被看门狗复位为 0）时 fire() 直接
	// 退出，不发起任何请求」：queue 存在但不是 StatusSending（待推送 0 /
	// 已完成 2 / 已失败 -1）时丢弃消息，不改动批次、不向任何订阅发送。
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)
	for _, status := range []Status{StatusPending, StatusCompleted, StatusFailed} {
		t.Run(status.String(), func(t *testing.T) {
			repo := newMemRepo()
			sender := newFakeSender()
			qid := repo.addQueue(Queue{Status: status, LastID: 7, Sent: 3, Failed: 2, UpdatedAt: now})
			subID := repo.addSub(Subscription{Endpoint: "https://x.example/p"})

			d := New(repo, sender)
			res, err := d.SendBatch(context.Background(), qid, 1, 2, now)
			if err != nil {
				t.Fatalf("SendBatch(%v) error = %v", status, err)
			}
			if res.Outcome != OutcomeDrop {
				t.Fatalf("SendBatch(%v) = %+v, want OutcomeDrop", status, res)
			}
			if got := sender.seenIDs(); len(got) != 0 {
				t.Fatalf("SendBatch(%v) sent to %v, want no sends", status, got)
			}
			if _, ok := repo.sub(subID); !ok {
				t.Fatalf("SendBatch(%v) deleted subscription %d", status, subID)
			}
			if q := repo.queue(qid); q.Status != status || q.LastID != 7 || q.Sent != 3 || q.Failed != 2 {
				t.Fatalf("SendBatch(%v) mutated queue = %+v, want status=%v lastID=7 sent=3 failed=2",
					status, q, status)
			}
		})
	}
}

func TestSendBatchGoneDeletesSubscriptionAndContinues(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	qid := repo.addQueue(Queue{Status: StatusSending, LastID: 0, UpdatedAt: now})
	goneID := repo.addSub(Subscription{Endpoint: "https://gone.example/p"})
	okID := repo.addSub(Subscription{Endpoint: "https://ok.example/p"})
	sender.results[goneID] = ResultGone

	d := New(repo, sender)
	ctx := context.Background()

	// First call processes both subscriptions and fills the batch.
	res, err := d.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("SendBatch error = %v", err)
	}
	if res.Outcome != OutcomeNextBatch || res.Processed != 2 {
		t.Fatalf("SendBatch = %+v, want OutcomeNextBatch processed=2", res)
	}
	if _, ok := repo.sub(goneID); ok {
		t.Fatalf("gone subscription %d still present after delivery", goneID)
	}
	if _, ok := repo.sub(okID); !ok {
		t.Fatalf("healthy subscription %d was wrongly deleted", okID)
	}
	if q := repo.queue(qid); q.Sent != 1 || q.Failed != 1 || q.LastID != okID {
		t.Fatalf("queue = sent %d failed %d lastID %d, want 1/1/%d", q.Sent, q.Failed, q.LastID, okID)
	}

	// Follow-up call finds no more subscriptions and completes the batch.
	res, err = d.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("follow-up error = %v", err)
	}
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("follow-up = %+v, want OutcomeCompleted", res)
	}
}

func TestSendBatchFailedNoDelete(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	qid := repo.addQueue(Queue{Status: StatusSending, LastID: 0, UpdatedAt: now})
	badID := repo.addSub(Subscription{Endpoint: "https://bad.example/p"})
	sender.results[badID] = ResultFailed

	d := New(repo, sender)
	ctx := context.Background()

	// First call processes the single subscription and fills the batch.
	res, err := d.SendBatch(ctx, qid, 1, 1, now)
	if err != nil {
		t.Fatalf("SendBatch error = %v", err)
	}
	if res.Outcome != OutcomeNextBatch || res.Processed != 1 {
		t.Fatalf("SendBatch = %+v, want OutcomeNextBatch processed=1", res)
	}
	if _, ok := repo.sub(badID); !ok {
		t.Fatalf("client-error subscription %d should not be deleted", badID)
	}
	if q := repo.queue(qid); q.Sent != 0 || q.Failed != 1 || q.LastID != badID {
		t.Fatalf("queue = sent %d failed %d lastID %d, want 0/1/%d", q.Sent, q.Failed, q.LastID, badID)
	}

	// Follow-up call finds no more subscriptions and completes the batch.
	res, err = d.SendBatch(ctx, qid, 1, 1, now)
	if err != nil {
		t.Fatalf("follow-up error = %v", err)
	}
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("follow-up = %+v, want OutcomeCompleted", res)
	}
}

func TestSendBatchRetryableReleaseThenExhaust(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	qid := repo.addQueue(Queue{Status: StatusSending, LastID: 0, UpdatedAt: now})
	stuckID := repo.addSub(Subscription{Endpoint: "https://stuck.example/p"})
	nextID := repo.addSub(Subscription{Endpoint: "https://next.example/p"})
	sender.results[stuckID] = ResultRetryable

	d := New(repo, sender)
	ctx := context.Background()

	// attempt 1: retryable -> release, cursor NOT advanced.
	res, err := d.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("attempt1 error = %v", err)
	}
	if res.Outcome != OutcomeRetry || res.RetryDelay != 30*time.Second || res.Processed != 0 {
		t.Fatalf("attempt1 = %+v, want OutcomeRetry 30s processed=0", res)
	}
	if q := repo.queue(qid); q.LastID != 0 || q.Sent != 0 || q.Failed != 0 {
		t.Fatalf("attempt1 mutated cursor: %+v", q)
	}

	// attempt 2: still retryable -> release 60s.
	res, err = d.SendBatch(ctx, qid, 2, 2, now)
	if err != nil {
		t.Fatalf("attempt2 error = %v", err)
	}
	if res.Outcome != OutcomeRetry || res.RetryDelay != 60*time.Second {
		t.Fatalf("attempt2 = %+v, want OutcomeRetry 60s", res)
	}

	// attempt 3 (MaxAttempts): give up on this one subscription -> failed++, no
	// delete, cursor advances past it, then next subscription is delivered,
	// filling the batch.
	res, err = d.SendBatch(ctx, qid, 3, 2, now)
	if err != nil {
		t.Fatalf("attempt3 error = %v", err)
	}
	if res.Outcome != OutcomeNextBatch || res.Processed != 2 {
		t.Fatalf("attempt3 = %+v, want OutcomeNextBatch processed=2", res)
	}
	if _, ok := repo.sub(stuckID); !ok {
		t.Fatalf("retryable-exhausted subscription %d should not be deleted", stuckID)
	}
	if q := repo.queue(qid); q.Sent != 1 || q.Failed != 1 || q.LastID != nextID {
		t.Fatalf("queue after exhaust = sent %d failed %d lastID %d, want 1/1/%d", q.Sent, q.Failed, q.LastID, nextID)
	}

	// Follow-up call finds no more subscriptions and completes the batch.
	res, err = d.SendBatch(ctx, qid, 3, 2, now)
	if err != nil {
		t.Fatalf("follow-up error = %v", err)
	}
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("follow-up = %+v, want OutcomeCompleted", res)
	}
}

func TestSendBatchBatchLevelErrorFailsWholeQueue(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	qid := repo.addQueue(Queue{Status: StatusSending, LastID: 0, UpdatedAt: now})
	s1 := repo.addSub(Subscription{Endpoint: "https://a.example/p"})
	_ = repo.addSub(Subscription{Endpoint: "https://b.example/p"})
	sender.configErr = errBatchConfig

	d := New(repo, sender)
	res, err := d.SendBatch(context.Background(), qid, 1, 2, now)
	if err != errBatchConfig {
		t.Fatalf("SendBatch error = %v, want the batch-level error", err)
	}
	if res.Outcome != OutcomeFailed || res.Processed != 0 {
		t.Fatalf("SendBatch = %+v, want OutcomeFailed processed=0", res)
	}
	if q := repo.queue(qid); q.Status != StatusFailed {
		t.Fatalf("queue status = %v, want StatusFailed", q.Status)
	}
	// The misconfigured batch must NOT have deleted the healthy subscription.
	if _, ok := repo.sub(s1); !ok {
		t.Fatalf("healthy subscription %d deleted on batch-level error", s1)
	}
}

func TestSendBatchUnexpectedSendErrorFailsWholeQueue(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	qid := repo.addQueue(Queue{Status: StatusSending, LastID: 0, UpdatedAt: now})
	s1 := repo.addSub(Subscription{Endpoint: "https://a.example/p"})
	_ = repo.addSub(Subscription{Endpoint: "https://b.example/p"})
	sender.err = errBatchConfig

	d := New(repo, sender)
	res, err := d.SendBatch(context.Background(), qid, 1, 2, now)
	if err != errBatchConfig {
		t.Fatalf("SendBatch error = %v, want the batch-level error", err)
	}
	if res.Outcome != OutcomeFailed {
		t.Fatalf("SendBatch = %+v, want OutcomeFailed", res)
	}
	if q := repo.queue(qid); q.Status != StatusFailed {
		t.Fatalf("queue status = %v, want StatusFailed", q.Status)
	}
	// The unexpected error must NOT have deleted the healthy subscription or
	// advanced the cursor.
	if _, ok := repo.sub(s1); !ok {
		t.Fatalf("healthy subscription %d deleted on unexpected error", s1)
	}
	if q := repo.queue(qid); q.LastID != 0 {
		t.Fatalf("cursor advanced on unexpected error: lastID=%d, want 0", q.LastID)
	}
}

func TestSendBatchConcurrentAdvanceStops(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	qid := repo.addQueue(Queue{Status: StatusSending, LastID: 0, UpdatedAt: now})
	s1 := repo.addSub(Subscription{Endpoint: "https://a.example/p"})
	_ = repo.addSub(Subscription{Endpoint: "https://b.example/p"})

	// Simulate a concurrent worker: on the first send, advance the cursor for
	// s1 before this execution's own optimistic update runs.
	sender.onSend = func(sub Subscription) {
		if sub.ID == s1 {
			repo.AdvanceCursor(context.Background(), qid, 0, s1, 1, 0, now)
		}
	}

	d := New(repo, sender)
	res, err := d.SendBatch(context.Background(), qid, 1, 2, now)
	if err != nil {
		t.Fatalf("SendBatch error = %v", err)
	}
	if res.Outcome != OutcomeConcurrent {
		t.Fatalf("SendBatch = %+v, want OutcomeConcurrent", res)
	}
	// Only the concurrent worker's single count is recorded, not a second one.
	if q := repo.queue(qid); q.Sent != 1 || q.Failed != 0 {
		t.Fatalf("queue sent/failed = %d/%d, want 1/0 (no double count)", q.Sent, q.Failed)
	}
}

func TestClaimDueClaimsAndDoesNotDoubleClaim(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	q1 := repo.addQueue(Queue{Status: StatusPending, UpdatedAt: now})
	q2 := repo.addQueue(Queue{Status: StatusPending, UpdatedAt: now})
	q3 := repo.addQueue(Queue{Status: StatusPending, UpdatedAt: now})

	d := New(repo, sender)
	ctx := context.Background()

	res, err := d.ClaimDue(ctx, ClaimOptions{MaxDispatch: 2, StuckTimeout: 60 * time.Second, Now: now})
	if err != nil {
		t.Fatalf("ClaimDue error = %v", err)
	}
	if len(res.Claimed) != 2 || res.Claimed[0] != q1 || res.Claimed[1] != q2 || res.Reset != 0 {
		t.Fatalf("ClaimDue #1 = %+v, want claimed=[%d %d] reset=0", res, q1, q2)
	}
	if repo.queue(q1).Status != StatusSending || repo.queue(q2).Status != StatusSending || repo.queue(q3).Status != StatusPending {
		t.Fatalf("claim states wrong: q1=%v q2=%v q3=%v", repo.queue(q1).Status, repo.queue(q2).Status, repo.queue(q3).Status)
	}

	// Second run: q1/q2 are StatusSending, only q3 remains claimable.
	res, err = d.ClaimDue(ctx, ClaimOptions{MaxDispatch: 2, StuckTimeout: 60 * time.Second, Now: now})
	if err != nil {
		t.Fatalf("ClaimDue #2 error = %v", err)
	}
	if len(res.Claimed) != 1 || res.Claimed[0] != q3 {
		t.Fatalf("ClaimDue #2 = %+v, want claimed=[%d]", res, q3)
	}

	// Third run: nothing pending.
	res, err = d.ClaimDue(ctx, ClaimOptions{MaxDispatch: 2, StuckTimeout: 60 * time.Second, Now: now})
	if err != nil {
		t.Fatalf("ClaimDue #3 error = %v", err)
	}
	if len(res.Claimed) != 0 {
		t.Fatalf("ClaimDue #3 = %+v, want no claims", res)
	}
}

func TestClaimDueWatchdogResetsStuckOnly(t *testing.T) {
	repo := newMemRepo()
	sender := newFakeSender()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)
	stale := now.Add(-2 * time.Minute)
	fresh := now.Add(-10 * time.Second)

	stuck := repo.addQueue(Queue{Status: StatusSending, UpdatedAt: stale})
	running := repo.addQueue(Queue{Status: StatusSending, UpdatedAt: fresh})

	d := New(repo, sender)
	res, err := d.ClaimDue(context.Background(), ClaimOptions{MaxDispatch: 0, StuckTimeout: 60 * time.Second, Now: now})
	if err != nil {
		t.Fatalf("ClaimDue error = %v", err)
	}
	if res.Reset != 1 {
		t.Fatalf("Reset = %d, want 1", res.Reset)
	}
	if repo.queue(stuck).Status != StatusPending {
		t.Fatalf("stuck queue status = %v, want StatusPending", repo.queue(stuck).Status)
	}
	if repo.queue(running).Status != StatusSending {
		t.Fatalf("fresh queue status = %v, want StatusSending (untouched)", repo.queue(running).Status)
	}
	// Watchdog reset does NOT claim: the reset queue stays StatusPending and is
	// only claimed by a later run.
	if len(res.Claimed) != 0 {
		t.Fatalf("Claimed = %v, want empty (reset is not a claim)", res.Claimed)
	}
}
