package task

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStatusValues(t *testing.T) {
	for _, s := range []Status{StatusQueued, StatusProcessing, StatusDone, StatusFailed} {
		if !s.Valid() {
			t.Fatalf("Status(%d).Valid() = false, want true", s)
		}
	}
	for _, s := range []Status{-1, 4} {
		if s.Valid() {
			t.Fatalf("Status(%d).Valid() = true, want false", s)
		}
	}
	if !StatusDone.Terminal() || !StatusFailed.Terminal() {
		t.Fatal("done/failed must be terminal")
	}
	if StatusQueued.Terminal() || StatusProcessing.Terminal() {
		t.Fatal("queued/processing must not be terminal")
	}
	want := map[Status]string{
		StatusQueued: "queued", StatusProcessing: "processing",
		StatusDone: "done", StatusFailed: "failed",
	}
	for s, name := range want {
		if s.String() != name {
			t.Fatalf("Status(%d).String() = %q, want %q", s, s.String(), name)
		}
	}
}

func TestErrorKindRetryable(t *testing.T) {
	retryable := []ErrorKind{KindTimeout, KindServerError, KindConnectionFailed}
	for _, k := range retryable {
		if !k.Retryable() {
			t.Fatalf("ErrorKind(%q).Retryable() = false, want true", k)
		}
	}
	if KindClientError.Retryable() {
		t.Fatal("KindClientError must not be retryable")
	}
}

func TestRetryDelay(t *testing.T) {
	for attempt, want := range map[int]time.Duration{1: 30 * time.Second, 2: 60 * time.Second, 3: 90 * time.Second} {
		if got := RetryDelay(attempt); got != want {
			t.Fatalf("RetryDelay(%d) = %v, want %v", attempt, got, want)
		}
	}
}

func TestClassifiedReason(t *testing.T) {
	if got := classifiedReason(&NetworkError{Kind: KindTimeout, Err: errors.New("boom")}); got != "timeout: boom" {
		t.Fatalf("classifiedReason(network) = %q, want %q", got, "timeout: boom")
	}
	if got := classifiedReason(errors.New("plain")); got != "plain" {
		t.Fatalf("classifiedReason(plain) = %q, want %q", got, "plain")
	}
}

func fixedClockNow(y, mo, d, h, mi, s int) func() time.Time {
	return func() time.Time { return time.Date(y, time.Month(mo), d, h, mi, s, 0, time.UTC) }
}

// fakeExec is an in-memory Executor that counts calls and records requests. It
// returns a programmed result/error; errFn, when set, computes the error per
// call index (for retry sequences).
type fakeExec struct {
	mu       sync.Mutex
	calls    int
	requests []Request
	result   Result
	errFn    func(call int) error
}

func (f *fakeExec) Complete(_ context.Context, req Request) (Result, error) {
	f.mu.Lock()
	f.calls++
	n := f.calls
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	if f.errFn != nil {
		return f.result, f.errFn(n)
	}
	return f.result, nil
}

func (f *fakeExec) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func newService(t *testing.T) (*Service, *MemoryRepository, *fakeExec) {
	t.Helper()
	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 12, 15, 10, 0, 0)
	exec := &fakeExec{result: Result{Text: "ok", OutputTokens: 7}}
	return New(repo, exec), repo, exec
}

func TestEnqueueValidation(t *testing.T) {
	svc, _, _ := newService(t)

	if _, err := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "  ", PromptVersion: "v1"}); Code(err) != CodeValidationFailed {
		t.Fatalf("empty prompt code = %q, want %q", Code(err), CodeValidationFailed)
	}
	if _, err := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "hi", PromptVersion: " "}); Code(err) != CodeValidationFailed {
		t.Fatalf("empty version code = %q, want %q", Code(err), CodeValidationFailed)
	}
}

func TestEnqueueWritesQueued(t *testing.T) {
	svc, repo, _ := newService(t)

	id, err := svc.Enqueue(context.Background(), EnqueueInput{
		Prompt: "  hello  ", PromptVersion: " v2 ", Scope: " ", Driver: "openai_compatible", Model: "m1",
		MaxOutputTokens: 100, Context: "c", SystemPrompt: "sys", TaskKind: "", Params: `{"a":1}`,
	})
	if err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}
	row, ok := repo.snapshot(id)
	if !ok {
		t.Fatalf("task %d not found", id)
	}
	if row.Status != StatusQueued || row.Attempts != 0 {
		t.Fatalf("status=%d attempts=%d, want queued/0", row.Status, row.Attempts)
	}
	if row.Prompt != "hello" || row.PromptVersion != "v2" {
		t.Fatalf("prompt=%q version=%q, want trimmed hello/v2", row.Prompt, row.PromptVersion)
	}
	if row.Scope != "ai" {
		t.Fatalf("scope=%q, want default ai", row.Scope)
	}
	if row.CreatedAt != "2026-12-15 10:00:00" || row.UpdatedAt != "2026-12-15 10:00:00" {
		t.Fatalf("timestamps=%q/%q, want fixed clock", row.CreatedAt, row.UpdatedAt)
	}
}

func TestDeliverHappyPath(t *testing.T) {
	svc, repo, exec := newService(t)
	svc.SetCostFor(func(scope string, tokens int) int { return tokens * 2 })

	id, err := svc.Enqueue(context.Background(), EnqueueInput{
		Prompt: "hello", PromptVersion: "v1", Driver: "openai_compatible", Model: "m1",
		MaxOutputTokens: 100, SystemPrompt: "sys",
	})
	if err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}

	if err := svc.Deliver(context.Background(), id); err != nil {
		t.Fatalf("Deliver() error = %v", err)
	}

	row, _ := repo.snapshot(id)
	if row.Status != StatusDone {
		t.Fatalf("status=%d, want done", row.Status)
	}
	if row.Output != "ok" || row.OutputTokens != 7 || row.CostCents != 14 {
		t.Fatalf("output=%q tokens=%d cost=%d, want ok/7/14", row.Output, row.OutputTokens, row.CostCents)
	}
	if exec.callCount() != 1 {
		t.Fatalf("executor calls = %d, want 1", exec.callCount())
	}
	// The request carries the task's columns, including the system prompt.
	exec.mu.Lock()
	req := exec.requests[0]
	exec.mu.Unlock()
	if req.Prompt != "hello" || req.Model != "m1" || req.MaxOutputTokens != 100 || req.SystemPrompt != "sys" {
		t.Fatalf("request = %+v, want prompt/model/tokens/sys", req)
	}
}

func TestDeliverLateDeliveryTerminal(t *testing.T) {
	for _, terminal := range []Status{StatusDone, StatusFailed} {
		t.Run(terminal.String(), func(t *testing.T) {
			svc, repo, exec := newService(t)
			id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1"})
			// Force the task into a terminal state without an executor call.
			repo.mu.Lock()
			repo.rows[id].Status = terminal
			repo.mu.Unlock()

			if err := svc.Deliver(context.Background(), id); err != nil {
				t.Fatalf("Deliver() error = %v", err)
			}
			if exec.callCount() != 0 {
				t.Fatalf("executor calls = %d, want 0 (late delivery)", exec.callCount())
			}
			row, _ := repo.snapshot(id)
			if row.Status != terminal {
				t.Fatalf("status=%d, want unchanged terminal %d", row.Status, terminal)
			}
		})
	}
}

func TestDeliverMissingTask(t *testing.T) {
	svc, _, exec := newService(t)
	if err := svc.Deliver(context.Background(), 999); err != nil {
		t.Fatalf("Deliver(missing) error = %v, want nil no-op", err)
	}
	if exec.callCount() != 0 {
		t.Fatalf("executor calls = %d, want 0", exec.callCount())
	}
}

func TestDeliverConcurrentClaim(t *testing.T) {
	svc, repo, exec := newService(t)
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1"})

	const n = 2
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() { errs <- svc.Deliver(context.Background(), id) }()
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("Deliver() error = %v", err)
		}
	}
	if exec.callCount() != 1 {
		t.Fatalf("executor calls = %d, want exactly 1 (one worker claims)", exec.callCount())
	}
	row, _ := repo.snapshot(id)
	if row.Status != StatusDone {
		t.Fatalf("status=%d, want done", row.Status)
	}
}

func TestDeliverRetryableThenSuccess(t *testing.T) {
	svc, repo, exec := newService(t)
	exec.errFn = func(call int) error {
		if call == 1 {
			return &NetworkError{Kind: KindTimeout, Err: errors.New("upstream slow")}
		}
		return nil
	}
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1"})

	// Attempt 1: retryable failure → retry signal, still processing.
	err := svc.Deliver(context.Background(), id)
	var re *RetryableError
	if !errors.As(err, &re) {
		t.Fatalf("Deliver() error = %v, want *RetryableError", err)
	}
	if re.Attempt != 1 || re.Delay() != 30*time.Second || re.Kind != KindTimeout {
		t.Fatalf("RetryableError = {attempt=%d delay=%v kind=%q}, want attempt 1/30s/timeout", re.Attempt, re.Delay(), re.Kind)
	}
	row, _ := repo.snapshot(id)
	if row.Status != StatusProcessing || row.Attempts != 1 || row.Error != "timeout: upstream slow" {
		t.Fatalf("after attempt 1: status=%d attempts=%d error=%q, want processing/1/timeout: upstream slow", row.Status, row.Attempts, row.Error)
	}

	// Attempt 2 (re-delivery of a processing task): succeeds.
	if err := svc.Deliver(context.Background(), id); err != nil {
		t.Fatalf("Deliver() attempt 2 error = %v", err)
	}
	row, _ = repo.snapshot(id)
	if row.Status != StatusDone || row.Output != "ok" {
		t.Fatalf("after attempt 2: status=%d output=%q, want done/ok", row.Status, row.Output)
	}
	if exec.callCount() != 2 {
		t.Fatalf("executor calls = %d, want 2", exec.callCount())
	}
}

func TestDeliverRetryExhausted(t *testing.T) {
	svc, repo, exec := newService(t)
	exec.errFn = func(int) error { return &NetworkError{Kind: KindConnectionFailed, Err: errors.New("dial refused")} }
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1"})

	// Attempts 1 and 2 retry, attempt 3 fails terminally.
	for wantAttempt := 1; wantAttempt <= 2; wantAttempt++ {
		err := svc.Deliver(context.Background(), id)
		var re *RetryableError
		if !errors.As(err, &re) {
			t.Fatalf("attempt %d: Deliver() error = %v, want *RetryableError", wantAttempt, err)
		}
		if re.Attempt != wantAttempt {
			t.Fatalf("attempt %d: RetryableError.Attempt = %d", wantAttempt, re.Attempt)
		}
	}

	// Third delivery: retryable error but attempts exhausted → terminal failed.
	if err := svc.Deliver(context.Background(), id); err != nil {
		t.Fatalf("final Deliver() error = %v, want nil (terminal)", err)
	}
	row, _ := repo.snapshot(id)
	if row.Status != StatusFailed {
		t.Fatalf("status=%d, want failed", row.Status)
	}
	if row.Error != "connection_failed: dial refused" {
		t.Fatalf("error=%q, want connection_failed: dial refused", row.Error)
	}
	if row.Attempts != 2 {
		t.Fatalf("attempts=%d, want 2 (two transient errors recorded)", row.Attempts)
	}
	if exec.callCount() != 3 {
		t.Fatalf("executor calls = %d, want 3 (max attempts)", exec.callCount())
	}
}

func TestDeliverNonRetryableFails(t *testing.T) {
	svc, repo, _ := newService(t)
	// A non-retryable NetworkError kind.
	svc.exec.(*fakeExec).errFn = func(int) error { return &NetworkError{Kind: KindClientError, Err: errors.New("bad request")} }
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1"})

	if err := svc.Deliver(context.Background(), id); err != nil {
		t.Fatalf("Deliver() error = %v, want nil (terminal)", err)
	}
	row, _ := repo.snapshot(id)
	if row.Status != StatusFailed || row.Error != "client_error: bad request" {
		t.Fatalf("status=%d error=%q, want failed/client_error: bad request", row.Status, row.Error)
	}
}

func TestDeliverPlainErrorFails(t *testing.T) {
	svc, repo, _ := newService(t)
	svc.exec.(*fakeExec).errFn = func(int) error { return errors.New("invalid response") }
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1"})

	if err := svc.Deliver(context.Background(), id); err != nil {
		t.Fatalf("Deliver() error = %v, want nil (terminal)", err)
	}
	row, _ := repo.snapshot(id)
	if row.Status != StatusFailed || row.Error != "invalid response" {
		t.Fatalf("status=%d error=%q, want failed/invalid response", row.Status, row.Error)
	}
}

func TestMarkTransitionsConditional(t *testing.T) {
	svc, repo, _ := newService(t)
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1"})

	// MarkDone on a queued task must not take effect (guard status=1).
	ok, err := svc.MarkDone(context.Background(), id, DoneInput{Output: "x"})
	if err != nil || ok {
		t.Fatalf("MarkDone(queued) = (%v, %v), want (false, nil)", ok, err)
	}
	if row, _ := repo.snapshot(id); row.Status != StatusQueued || row.Output != "" {
		t.Fatalf("MarkDone(queued) mutated the row: %+v", row)
	}

	// MarkProcessing on a queued task takes effect.
	ok, err = svc.MarkProcessing(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("MarkProcessing(queued) = (%v, %v), want (true, nil)", ok, err)
	}
	// A second MarkProcessing must not take effect (already processing).
	ok, _ = svc.MarkProcessing(context.Background(), id)
	if ok {
		t.Fatal("second MarkProcessing must not take effect")
	}

	// MarkFailed on a processing task takes effect.
	if err := svc.MarkFailed(context.Background(), id, "boom"); err != nil {
		t.Fatalf("MarkFailed() error = %v", err)
	}
	row, _ := repo.snapshot(id)
	if row.Status != StatusFailed || row.Error != "boom" {
		t.Fatalf("status=%d error=%q, want failed/boom", row.Status, row.Error)
	}

	// MarkDone / MarkFailed on a terminal task are silent no-ops.
	ok, _ = svc.MarkDone(context.Background(), id, DoneInput{Output: "late"})
	if ok {
		t.Fatal("MarkDone(failed) must not take effect")
	}
	if err := svc.MarkFailed(context.Background(), id, "late"); err != nil {
		t.Fatalf("MarkFailed(failed) error = %v", err)
	}
	row, _ = repo.snapshot(id)
	if row.Status != StatusFailed || row.Error != "boom" || row.Output != "" {
		t.Fatalf("terminal row mutated by late transitions: %+v", row)
	}
}

func TestDeliverExecutorErrorPropagates(t *testing.T) {
	svc, repo, _ := newService(t)
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1"})
	repo.FindErr = context.Canceled

	if err := svc.Deliver(context.Background(), id); err != context.Canceled {
		t.Fatalf("Deliver() error = %v, want context.Canceled", err)
	}
}

func TestEnqueueValidationV11Shape(t *testing.T) {
	svc, _, _ := newService(t)
	base := EnqueueInput{Prompt: "p", PromptVersion: "v1", Driver: "d", Model: "m"}

	cases := []struct {
		name string
		mod  func(*EnqueueInput)
	}{
		{"bad scope", func(in *EnqueueInput) { in.Scope = "other" }},
		{"prompt too long", func(in *EnqueueInput) { in.Prompt = strings.Repeat("x", 8001) }},
		{"prompt bad char", func(in *EnqueueInput) { in.Prompt = "a\x00b" }},
		{"bad task kind", func(in *EnqueueInput) { in.TaskKind = "nope" }},
		{"system prompt blank", func(in *EnqueueInput) { in.SystemPrompt = "   " }},
		{"params too long", func(in *EnqueueInput) { in.Params = strings.Repeat("x", 20001) }},
		{"version too long", func(in *EnqueueInput) { in.PromptVersion = strings.Repeat("v", 41) }},
		{"version bad char", func(in *EnqueueInput) { in.PromptVersion = "v\n1" }},
		{"context too long", func(in *EnqueueInput) { in.Context = strings.Repeat("c", 501) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.mod(&in)
			if _, err := svc.Enqueue(context.Background(), in); Code(err) != CodeValidationFailed {
				t.Fatalf("code = %q, want validation_failed (err=%v)", Code(err), err)
			}
		})
	}

	// theme_a relaxes prompt/params caps but still requires valid kind.
	if _, err := svc.Enqueue(context.Background(), EnqueueInput{
		Prompt: strings.Repeat("x", 9000), PromptVersion: "v1", TaskKind: "theme_a",
	}); err != nil {
		t.Fatalf("theme_a long prompt rejected: %v", err)
	}
}

func TestDeliverConcurrentRetryClaim(t *testing.T) {
	svc, _, exec := newService(t)
	exec.errFn = func(call int) error {
		if call == 1 {
			return &NetworkError{Kind: KindTimeout, Err: errors.New("slow")}
		}
		return nil
	}
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1"})

	var re *RetryableError
	if err := svc.Deliver(context.Background(), id); !errors.As(err, &re) {
		t.Fatalf("first Deliver err = %v, want *RetryableError", err)
	}

	// The task is now processing with a recorded transient error. Racing
	// duplicate re-deliveries must let exactly one worker claim the retry.
	const n = 8
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() { errs <- svc.Deliver(context.Background(), id) }()
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("retry Deliver error = %v", err)
		}
	}
	if got := exec.callCount(); got != 2 {
		t.Fatalf("executor calls = %d, want exactly 2 (first + one retry winner)", got)
	}
}
