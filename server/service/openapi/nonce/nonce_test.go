package nonce

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// memoryStore is a Store backed by a map, recording each SetNXEX call's key
// and TTL so tests can assert the guard emits the correct key and TTL. It is
// safe for concurrent use, matching the guard's contract that the underlying
// SET NX EX is atomic.
type memoryStore struct {
	mu        sync.Mutex
	set       map[string]string
	ttl       map[string]time.Duration
	callCount int
	failWith  error
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		set: make(map[string]string),
		ttl: make(map[string]time.Duration),
	}
}

func (m *memoryStore) SetNXEX(_ context.Context, key, value string, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.callCount++
	if m.failWith != nil {
		return false, m.failWith
	}
	if _, exists := m.set[key]; exists {
		return false, nil
	}
	m.set[key] = value
	m.ttl[key] = ttl
	return true, nil
}

func (m *memoryStore) snapshot() (callCount int, keys int, ttlFor map[string]time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ttlFor = make(map[string]time.Duration, len(m.ttl))
	for k, v := range m.ttl {
		ttlFor[k] = v
	}
	return m.callCount, len(m.set), ttlFor
}

// TestTTLAtLeastTwoTimesWindow locks the replay-gap invariant argued in
// OpenApiAuthMiddleware.php:52-78 and spec §D: the nonce TTL must be ≥ 2× the
// ±timestamp window, otherwise a nonce consumed near one edge of the window
// could expire before a replay near the opposite edge is checked.
func TestTTLAtLeastTwoTimesWindow(t *testing.T) {
	if TTL < 2*TimeWindow {
		t.Fatalf("nonce TTL invariant broken: TTL=%v < 2×TimeWindow=%v (replay gap)", TTL, 2*TimeWindow)
	}
	if TTL != 600*time.Second {
		t.Fatalf("TTL = %v, want 600s", TTL)
	}
	if TimeWindow != 300*time.Second {
		t.Fatalf("TimeWindow = %v, want 300s", TimeWindow)
	}
}

func TestConsumeFirstPasses(t *testing.T) {
	store := newMemoryStore()
	g := New(store)

	if err := g.Consume(context.Background(), "app-key", "nonce-1"); err != nil {
		t.Fatalf("first Consume = %v, want nil", err)
	}

	callCount, keys, ttlFor := store.snapshot()
	if callCount != 1 || keys != 1 {
		t.Fatalf("store calls=%d keys=%d, want 1/1", callCount, keys)
	}
	if got := ttlFor["openapi:nonce:app-key:nonce-1"]; got != TTL {
		t.Fatalf("stored TTL = %v, want %v", got, TTL)
	}
}

func TestConsumeReplayRejected(t *testing.T) {
	store := newMemoryStore()
	g := New(store)
	ctx := context.Background()

	if err := g.Consume(ctx, "app-key", "nonce-1"); err != nil {
		t.Fatalf("first Consume = %v, want nil", err)
	}
	err := g.Consume(ctx, "app-key", "nonce-1")
	if !errors.Is(err, ErrNonceReplayed) {
		t.Fatalf("second Consume = %v, want ErrNonceReplayed", err)
	}
	if got := Code(err); got != CodeNonceReplayed {
		t.Fatalf("Code(second Consume) = %q, want %q", got, CodeNonceReplayed)
	}
	if got := Code(fmt.Errorf("auth: %w", err)); got != CodeNonceReplayed {
		t.Fatalf("Code(%%w-wrapped) = %q, want %q", got, CodeNonceReplayed)
	}
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(other) = %q, want empty", got)
	}

	// The replay still issued exactly one more SET to learn the key exists,
	// and did not create a second key or alter the stored TTL.
	callCount, keys, ttlFor := store.snapshot()
	if callCount != 2 || keys != 1 {
		t.Fatalf("after replay: calls=%d keys=%d, want 2/1", callCount, keys)
	}
	if got := ttlFor["openapi:nonce:app-key:nonce-1"]; got != TTL {
		t.Fatalf("stored TTL after replay = %v, want %v", got, TTL)
	}
}

func TestConsumeKeyFormat(t *testing.T) {
	cases := []struct{ appKey, nonce, want string }{
		{"ak", "n", "openapi:nonce:ak:n"},
		{"app_key", "nonce-1", "openapi:nonce:app_key:nonce-1"},
	}
	for _, c := range cases {
		if got := Key(c.appKey, c.nonce); got != c.want {
			t.Errorf("Key(%q, %q) = %q, want %q", c.appKey, c.nonce, got, c.want)
		}
	}
}

func TestConsumeNamespacesAreIsolated(t *testing.T) {
	g := New(newMemoryStore())
	ctx := context.Background()

	// Same nonce under a different app_key is independent.
	if err := g.Consume(ctx, "app-a", "n"); err != nil {
		t.Fatalf("Consume(app-a, n) = %v, want nil", err)
	}
	if err := g.Consume(ctx, "app-b", "n"); err != nil {
		t.Fatalf("Consume(app-b, n) = %v, want nil", err)
	}
	// Replaying the first pair is still rejected.
	if err := g.Consume(ctx, "app-a", "n"); !errors.Is(err, ErrNonceReplayed) {
		t.Fatalf("Consume(app-a, n) replay = %v, want ErrNonceReplayed", err)
	}
	// Different nonce under the same app_key is independent.
	if err := g.Consume(ctx, "app-a", "n2"); err != nil {
		t.Fatalf("Consume(app-a, n2) = %v, want nil", err)
	}
}

func TestConsumePropagatesStoreError(t *testing.T) {
	store := newMemoryStore()
	sentinel := errors.New("valkey unavailable")
	store.failWith = sentinel
	g := New(store)

	err := g.Consume(context.Background(), "app-key", "nonce-1")
	if !errors.Is(err, sentinel) {
		t.Fatalf("Consume = %v, want the store error unchanged", err)
	}
	if got := Code(err); got != "" {
		t.Fatalf("Code(store error) = %q, want empty", got)
	}
}

// TestConsumeConcurrentSingleWinner asserts the atomic-consumption guarantee:
// with many goroutines consuming the same (app_key, nonce) exactly one wins
// and the rest get ErrNonceReplayed.
func TestConsumeConcurrentSingleWinner(t *testing.T) {
	store := newMemoryStore()
	g := New(store)
	ctx := context.Background()

	const n = 64
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.Consume(ctx, "app-key", "nonce-1")
		}()
	}
	wg.Wait()
	close(errs)

	var wins, replays int
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrNonceReplayed):
			replays++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("winners = %d, want 1", wins)
	}
	if replays != n-1 {
		t.Fatalf("replays = %d, want %d", replays, n-1)
	}
}
