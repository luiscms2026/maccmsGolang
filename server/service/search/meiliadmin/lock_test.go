package meiliadmin

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestMeiliOperationLock covers the v11 MeiliOperationLock contract: SET NX EX
// acquire, token compare-and-delete release, TTL 600s, and the release-not-mine
// guard against deleting a re-acquired lock.
func TestMeiliOperationLock(t *testing.T) {
	t.Run("acquire_when_free_returns_token_and_marks_locked", func(t *testing.T) {
		store := newMemLockStore(time.Now)
		lock := NewLock(store)

		token, err := lock.Acquire(context.Background())
		if err != nil {
			t.Fatalf("Acquire error = %v, want nil", err)
		}
		if token == "" {
			t.Fatalf("Acquire token = %q, want non-empty", token)
		}
		if len(token) != 32 {
			t.Fatalf("token length = %d, want 32 (hex of 16 bytes)", len(token))
		}

		locked, err := lock.IsLocked(context.Background())
		if err != nil || !locked {
			t.Fatalf("IsLocked = %v, %v want true, nil", locked, err)
		}
	})

	t.Run("acquire_when_held_returns_empty_no_error", func(t *testing.T) {
		store := newMemLockStore(time.Now)
		lock := NewLock(store)

		first, err := lock.Acquire(context.Background())
		if err != nil || first == "" {
			t.Fatalf("first Acquire = %q, %v want token, nil", first, err)
		}
		second, err := lock.Acquire(context.Background())
		if err != nil {
			t.Fatalf("second Acquire error = %v, want nil (contention is not an error)", err)
		}
		if second != "" {
			t.Fatalf("second Acquire = %q, want empty (lock held)", second)
		}
	})

	t.Run("release_with_own_token_clears_lock", func(t *testing.T) {
		store := newMemLockStore(time.Now)
		lock := NewLock(store)

		token, _ := lock.Acquire(context.Background())
		released, err := lock.Release(context.Background(), token)
		if err != nil || !released {
			t.Fatalf("Release = %v, %v want true, nil", released, err)
		}
		locked, _ := lock.IsLocked(context.Background())
		if locked {
			t.Fatalf("IsLocked after release = true, want false")
		}
	})

	t.Run("release_with_wrong_token_does_not_clear", func(t *testing.T) {
		store := newMemLockStore(time.Now)
		lock := NewLock(store)

		if token, err := lock.Acquire(context.Background()); err != nil || token == "" {
			t.Fatalf("Acquire = %q, %v want token, nil", token, err)
		}
		released, err := lock.Release(context.Background(), "deadbeef")
		if err != nil || released {
			t.Fatalf("Release(wrong token) = %v, %v want false, nil", released, err)
		}
		locked, _ := lock.IsLocked(context.Background())
		if !locked {
			t.Fatalf("IsLocked after wrong-token release = false, want true (lock preserved)")
		}
	})

	t.Run("ttl_expiry_allows_reacquire", func(t *testing.T) {
		now := time.Unix(0, 0)
		store := newMemLockStore(func() time.Time { return now })
		lock := NewLock(store, WithLockTTL(100*time.Millisecond))

		first, err := lock.Acquire(context.Background())
		if err != nil || first == "" {
			t.Fatalf("Acquire = %q, %v want token, nil", first, err)
		}

		// Before expiry: contended.
		again, _ := lock.Acquire(context.Background())
		if again != "" {
			t.Fatalf("Acquire before expiry = %q, want empty", again)
		}

		// After expiry: re-acquirable without a release (the 600s fallback path).
		now = now.Add(101 * time.Millisecond)
		third, err := lock.Acquire(context.Background())
		if err != nil || third == "" {
			t.Fatalf("Acquire after expiry = %q, %v want token, nil", third, err)
		}
	})

	t.Run("default_ttl_is_600_seconds", func(t *testing.T) {
		now := time.Unix(0, 0)
		store := newMemLockStore(func() time.Time { return now })
		lock := NewLock(store)
		_ = lock

		// Probe the TTL the default lock would pass by acquiring and inspecting
		// the stored expiry.
		if _, err := lock.Acquire(context.Background()); err != nil {
			t.Fatalf("Acquire: %v", err)
		}
		v := store.keys[LockKey]
		if got := v.expire.Sub(now); got != LockTTL {
			t.Fatalf("lock TTL = %v, want %v", got, LockTTL)
		}
	})
}

// TestMeiliOperationLockConcurrent exercises many goroutines contending for the
// lock: exactly one wins, the rest get an empty token.
func TestMeiliOperationLockConcurrent(t *testing.T) {
	store := newMemLockStore(time.Now)
	lock := NewLock(store)

	const n = 32
	var mu sync.Mutex
	acquired := 0
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			token, err := lock.Acquire(context.Background())
			if err != nil {
				t.Errorf("Acquire error = %v", err)
				return
			}
			if token != "" {
				mu.Lock()
				acquired++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if acquired != 1 {
		t.Fatalf("concurrent Acquire winners = %d, want exactly 1", acquired)
	}
}

// TestLockStoreValKeyFailureSurfacesError: a Valkey failure on acquire is an
// error (not silently treated as contention → 409).
type errLockStore struct{}

func (errLockStore) SetNX(context.Context, string, string, time.Duration) (bool, error) {
	return false, errors.New("valkey down")
}
func (errLockStore) CompareAndDelete(context.Context, string, string) (bool, error) {
	return false, nil
}
func (errLockStore) Exists(context.Context, string) (bool, error) {
	return false, nil
}

func TestLockAcquireValKeyFailureIsError(t *testing.T) {
	lock := NewLock(errLockStore{})
	_, err := lock.Acquire(context.Background())
	if err == nil {
		t.Fatalf("Acquire error = nil, want non-nil (Valkey failure ≠ contention)")
	}
}
