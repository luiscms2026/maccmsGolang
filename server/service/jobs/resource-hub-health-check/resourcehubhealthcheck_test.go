package resourcehubhealthcheck

import (
	"context"
	"errors"
	"testing"
)

// errEnqueue is the fixed failure injected through the Enqueuer for the
// enqueue-failure negative case.
var errEnqueue = errors.New("resourcehubhealthcheck: synthetic enqueue failure")

// recordingEnqueuer records every invocation and succeeds.
func recordingEnqueuer(calls *int) Enqueuer {
	return func(_ context.Context) error {
		*calls++
		return nil
	}
}

// failingEnqueuer returns errEnqueue on every invocation.
func failingEnqueuer(calls *int) Enqueuer {
	return func(_ context.Context) error {
		*calls++
		return errEnqueue
	}
}

// TestRunEnqueuesExactlyOneDispatchJob covers the positive path: one pass
// dispatches exactly one dispatch job, reports Dispatched=1, and returns a nil
// error (exit 0), matching v11's fixed "已投递 1 个" (ResourceHubHealthCheck.php
// pushes exactly one DispatchJob regardless of how many sites the worker later
// discovers).
func TestRunEnqueuesExactlyOneDispatchJob(t *testing.T) {
	var calls int
	svc := New(recordingEnqueuer(&calls))

	res, err := svc.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	if calls != 1 {
		t.Fatalf("enqueuer calls = %d, want exactly 1", calls)
	}
	if res.Dispatched != 1 {
		t.Fatalf("Dispatched = %d, want 1", res.Dispatched)
	}
}

// TestRunPassesContextThrough locks the context pass-through: the enqueuer must
// receive the caller's context so a production adapter can honour cancellation
// during the push.
func TestRunPassesContextThrough(t *testing.T) {
	var got context.Context
	svc := New(func(ctx context.Context) error {
		got = ctx
		return nil
	})

	type ctxKey struct{}
	want := context.WithValue(context.Background(), ctxKey{}, "marker")
	if _, err := svc.Run(want); err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	if got != want {
		t.Fatalf("enqueuer received ctx %v, want the caller's ctx", got)
	}
}

// TestRunSummaryMatchesV11Output locks the output verbatim against
// ResourceHubHealthCheck.php execute() — the schedule.run worker records this
// text into run.output, so any drift would be a visible contract change.
func TestRunSummaryMatchesV11Output(t *testing.T) {
	res := Result{Dispatched: 1}
	want := "已投递 1 个资源站健康检测调度任务（命令自身不出站，具体检测站点数由 worker 取到目录后决定）"
	if got := res.Summary(); got != want {
		t.Fatalf("Summary() = %q, want %q", got, want)
	}
}

// TestRunNilEnqueuerFailsClosed covers the missing-enqueuer negative case: a
// nil enqueuer means the dispatch job would never be delivered, so Run must
// return ErrEnqueueUnavailable (non-zero exit) rather than a false success.
func TestRunNilEnqueuerFailsClosed(t *testing.T) {
	svc := New(nil)

	res, err := svc.Run(context.Background())
	if !errors.Is(err, ErrEnqueueUnavailable) {
		t.Fatalf("Run() error = %v, want ErrEnqueueUnavailable", err)
	}
	if res.Dispatched != 0 {
		t.Fatalf("Dispatched = %d, want 0 on failure", res.Dispatched)
	}
}

// TestRunEnqueueFailureFailsClosed covers the enqueue-failure negative case: a
// failing push is surfaced as a wrapped error (errors.Is reaches the cause) and
// reports Dispatched=0, never a silent "已投递 1 个".
func TestRunEnqueueFailureFailsClosed(t *testing.T) {
	var calls int
	svc := New(failingEnqueuer(&calls))

	res, err := svc.Run(context.Background())
	if err == nil {
		t.Fatal("Run() error = nil, want non-nil on enqueue failure")
	}
	if !errors.Is(err, errEnqueue) {
		t.Fatalf("Run() error = %v, want wrapped %v", err, errEnqueue)
	}
	if calls != 1 {
		t.Fatalf("enqueuer calls = %d, want 1", calls)
	}
	if res.Dispatched != 0 {
		t.Fatalf("Dispatched = %d, want 0 on failure", res.Dispatched)
	}
}
