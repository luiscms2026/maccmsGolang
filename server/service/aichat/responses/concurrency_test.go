package responses

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

// TestClientActionConsumeConcurrentSingleWinner verifies the conditional
// pending→consumed claim: of N concurrent resume requests for the same action,
// exactly one wins and the other N-1 get ai_client_action_consumed (409).
func TestClientActionConsumeConcurrentSingleWinner(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, err := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	actionID := seedAction(mem, turn.ThreadID, turn.ResponseID, "open_player")
	body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"open_player","ok":true}`, turn.ResponseID, actionID)

	const n = 20
	results := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.ClientToolResults(ctx, owner, []byte(body))
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	success, consumed := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case Code(err) == CodeClientActionConsumed:
			consumed++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("success = %d, want exactly 1", success)
	}
	if consumed != n-1 {
		t.Fatalf("consumed-409 = %d, want %d", consumed, n-1)
	}
}

// refundFailingQuota wraps a Quota and makes Refund fail, to prove rollback is
// best-effort: the refund failure must not prevent response.failed from being
// streamed nor cause a panic.
type refundFailingQuota struct {
	inner Quota
	err   error
}

func (q refundFailingQuota) AssertCanSpend(ctx context.Context, userID int64) error {
	return q.inner.AssertCanSpend(ctx, userID)
}
func (q refundFailingQuota) Charge(ctx context.Context, userID int64, purpose string, amount int, refType, refID string) (int64, error) {
	return q.inner.Charge(ctx, userID, purpose, amount, refType, refID)
}
func (q refundFailingQuota) Refund(context.Context, int64) error { return q.err }

// TestRollbackRefundFailureStillStreamsFailed injects a refund failure into the
// rollback path and asserts the failure is swallowed (best-effort) while
// response.failed is still emitted.
func TestRollbackRefundFailureStillStreamsFailed(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	mem.SetQuota(9, 5)
	cfg := fixedConfig(func(c *Config) { c.Provider = "anthropic" }) // → ai_chat_unavailable
	svc := New(Deps{
		Config: cfg, Threads: mem, Actions: mem, Feedback: mem,
		Quota:  refundFailingQuota{inner: mem, err: errors.New("ledger down")},
		Recall: &fakeRecall{}, Expand: &fakeExpander{}, Rerank: &fakeReranker{},
		Federation: &fakeFederation{}, Image: &fakeImage{}, Driver: &fakeDriver{},
		Variants: &fakeVariants{},
	})

	turn, err := svc.Prepare(ctx, ThreadOwner{UserID: 9}, Request{Input: "x", SearchMode: ModeThinking})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if mem.UsedQuota(9) != 1 {
		t.Fatalf("used quota = %d, want 1", mem.UsedQuota(9))
	}

	cw := &captureWriter{}
	svc.Run(ctx, turn, cw) // must not panic

	failed := mustFind(t, cw, EventFailed)
	errMap := asMapVal(t, asMapVal(t, failed, "response"), "error")
	if strFieldVal(t, errMap, "code") != CodeUnavailable {
		t.Fatalf("code = %q, want ai_chat_unavailable", strFieldVal(t, errMap, "code"))
	}
}
