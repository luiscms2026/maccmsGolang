package tokens

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTokenHash(t *testing.T) {
	// sha256("abc") is a fixed, well-known 64-char lowercase hex digest.
	const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got := TokenHash("abc"); got != want {
		t.Fatalf("TokenHash(abc) = %q, want %q", got, want)
	}
	if got := TokenHash(""); len(got) != 64 {
		t.Fatalf("TokenHash(\"\") length = %d, want 64", len(got))
	}
}

func TestTokenKeyAndIndexKey(t *testing.T) {
	if got := TokenKey("abc"); got != "auth:user:"+TokenHash("abc") {
		t.Fatalf("TokenKey(abc) = %q", got)
	}
	if got, want := IndexKey(42), "auth:user:idx:42"; got != want {
		t.Fatalf("IndexKey(42) = %q, want %q", got, want)
	}
	if got, want := IndexKey(0), "auth:user:idx:0"; got != want {
		t.Fatalf("IndexKey(0) = %q, want %q", got, want)
	}
}

// RunContractTests runs the acceptance assertions of the member token storage
// contract against any Store, so the integrator's real Valkey adapter can run
// the very same assertions. newStore must return a fresh, empty Store per call.
func RunContractTests(t *testing.T, newStore func() Store) {
	t.Helper()
	ctx := context.Background()

	t.Run("SetThenGetHits", func(t *testing.T) {
		s := newStore()
		if err := s.Set(ctx, "tok-a", 7); err != nil {
			t.Fatalf("Set: %v", err)
		}
		got, ok, err := s.Get(ctx, "tok-a")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if !ok || got != 7 {
			t.Fatalf("Get(tok-a) = (%d, %v), want (7, true)", got, ok)
		}

		// A second token of the same user resolves to the same id.
		if err := s.Set(ctx, "tok-b", 7); err != nil {
			t.Fatalf("Set tok-b: %v", err)
		}
		if got, ok, _ := s.Get(ctx, "tok-b"); !ok || got != 7 {
			t.Fatalf("Get(tok-b) = (%d, %v), want (7, true)", got, ok)
		}
	})

	t.Run("GetMissesUnknownToken", func(t *testing.T) {
		s := newStore()
		if _, ok, err := s.Get(ctx, "never-issued"); err != nil || ok {
			t.Fatalf("Get(unknown) = (_, %v, %v), want ok=false err=nil", ok, err)
		}
	})

	t.Run("SlidingRenewalIncreasesTTL", func(t *testing.T) {
		s := newStore()
		if err := s.Set(ctx, "tok-r", 1); err != nil {
			t.Fatalf("Set: %v", err)
		}
		// Let some of the token's life elapse, then measure before renewal.
		time.Sleep(50 * time.Millisecond)
		before, err := s.TTL(ctx, "tok-r")
		if err != nil {
			t.Fatalf("TTL before: %v", err)
		}
		if before <= 0 {
			t.Fatalf("TTL before = %v, want > 0", before)
		}
		// A successful Get is the sliding renewal.
		if _, ok, err := s.Get(ctx, "tok-r"); err != nil || !ok {
			t.Fatalf("Get for renewal = (ok=%v, err=%v)", ok, err)
		}
		after, err := s.TTL(ctx, "tok-r")
		if err != nil {
			t.Fatalf("TTL after: %v", err)
		}
		if after <= before {
			t.Fatalf("TTL did not increase after renewal: before=%v after=%v", before, after)
		}
	})

	t.Run("InvalidateAllMisses", func(t *testing.T) {
		s := newStore()
		for _, tok := range []string{"tok-1", "tok-2", "tok-3"} {
			if err := s.Set(ctx, tok, 9); err != nil {
				t.Fatalf("Set %s: %v", tok, err)
			}
		}
		// A token belonging to a different user must survive.
		if err := s.Set(ctx, "tok-other", 10); err != nil {
			t.Fatalf("Set tok-other: %v", err)
		}

		n, err := s.InvalidateAllTokens(ctx, 9)
		if err != nil {
			t.Fatalf("InvalidateAllTokens: %v", err)
		}
		if n != 3 {
			t.Fatalf("InvalidateAllTokens revoked %d, want 3", n)
		}
		for _, tok := range []string{"tok-1", "tok-2", "tok-3"} {
			if _, ok, err := s.Get(ctx, tok); err != nil || ok {
				t.Fatalf("Get(%s) after invalidate = (ok=%v, err=%v), want miss", tok, ok, err)
			}
		}
		if _, ok, _ := s.Get(ctx, "tok-other"); !ok {
			t.Fatalf("Get(tok-other) missed; another user's token must survive")
		}

		// Idempotent: invalidating an already-cleared user revokes nothing.
		if n2, err := s.InvalidateAllTokens(ctx, 9); err != nil || n2 != 0 {
			t.Fatalf("second InvalidateAllTokens = (%d, %v), want (0, nil)", n2, err)
		}
	})

	t.Run("RemoveSingleToken", func(t *testing.T) {
		s := newStore()
		if err := s.Set(ctx, "tok-a", 9); err != nil {
			t.Fatalf("Set tok-a: %v", err)
		}
		if err := s.Set(ctx, "tok-b", 9); err != nil {
			t.Fatalf("Set tok-b: %v", err)
		}
		if err := s.Remove(ctx, "tok-a"); err != nil {
			t.Fatalf("Remove: %v", err)
		}
		if _, ok, _ := s.Get(ctx, "tok-a"); ok {
			t.Fatalf("Get(tok-a) after Remove = hit, want miss")
		}
		if got, ok, _ := s.Get(ctx, "tok-b"); !ok || got != 9 {
			t.Fatalf("Get(tok-b) = (%d, %v), want (9, true)", got, ok)
		}
		// Removing an already-absent token is a no-op, not an error.
		if err := s.Remove(ctx, "tok-a"); err != nil {
			t.Fatalf("Remove(absent) = %v, want nil", err)
		}
	})

	t.Run("RejectsEmptyInputs", func(t *testing.T) {
		s := newStore()
		if err := s.Set(ctx, "", 1); !errors.Is(err, ErrEmptyToken) {
			t.Fatalf("Set(\"\") = %v, want ErrEmptyToken", err)
		}
		if err := s.Set(ctx, "tok", 0); !errors.Is(err, ErrEmptyUserID) {
			t.Fatalf("Set(tok, 0) = %v, want ErrEmptyUserID", err)
		}
		if _, _, err := s.Get(ctx, ""); !errors.Is(err, ErrEmptyToken) {
			t.Fatalf("Get(\"\") err = %v, want ErrEmptyToken", err)
		}
		if err := s.Remove(ctx, ""); !errors.Is(err, ErrEmptyToken) {
			t.Fatalf("Remove(\"\") = %v, want ErrEmptyToken", err)
		}
		if _, err := s.InvalidateAllTokens(ctx, 0); !errors.Is(err, ErrEmptyUserID) {
			t.Fatalf("InvalidateAllTokens(0) = %v, want ErrEmptyUserID", err)
		}
	})
}

// TestContractMemoryStore runs the shared contract assertions against the
// in-memory synthetic double. This is the deliverable's self-check; the same
// RunContractTests is reused against the real Valkey adapter when the
// integrator wires it.
func TestContractMemoryStore(t *testing.T) {
	RunContractTests(t, func() Store { return NewMemoryStore() })
}

// TestMemoryStoreExpiry verifies the precise expiry semantics with a short TTL
// and a controllable clock — no sleeping, fully deterministic.
func TestMemoryStoreExpiry(t *testing.T) {
	ctx := context.Background()

	now := time.Unix(1_700_000_000, 0)
	clock := &fakeClock{t: now}
	s := NewMemoryStore().WithTTL(100 * time.Millisecond).WithClock(clock.Now)

	if err := s.Set(ctx, "tok", 5); err != nil {
		t.Fatalf("Set: %v", err)
	}
	// Advance past the TTL: the token expires and Get misses.
	clock.Advance(101 * time.Millisecond)
	if _, ok, err := s.Get(ctx, "tok"); err != nil || ok {
		t.Fatalf("Get after expiry = (ok=%v, err=%v), want miss", ok, err)
	}

	// Renewal also refreshes the reverse-index TTL (v11 7B P1): issue two
	// tokens, renew one past the original index TTL, then invalidate must still
	// revoke the renewed token.
	clock.t = time.Unix(1_700_000_000, 0)
	if err := s.Set(ctx, "a", 9); err != nil {
		t.Fatalf("Set a: %v", err)
	}
	if err := s.Set(ctx, "b", 9); err != nil {
		t.Fatalf("Set b: %v", err)
	}
	// Keep renewing "a" while time passes beyond the 100ms index TTL.
	for i := 0; i < 5; i++ {
		clock.Advance(30 * time.Millisecond)
		if _, ok, err := s.Get(ctx, "a"); err != nil || !ok {
			t.Fatalf("Get(a) during renewal = (ok=%v, err=%v)", ok, err)
		}
	}
	// At this point 150ms have elapsed: "b" has expired, "a" is still alive and
	// its index TTL was renewed alongside it.
	if _, ok, _ := s.Get(ctx, "a"); !ok {
		t.Fatalf("Get(a) = miss, want hit after sliding renewal")
	}
	if _, ok, _ := s.Get(ctx, "b"); ok {
		t.Fatalf("Get(b) = hit, want miss (expired)")
	}
	n, err := s.InvalidateAllTokens(ctx, 9)
	if err != nil {
		t.Fatalf("InvalidateAllTokens: %v", err)
	}
	// The index still holds both hashes: "b" expired and was lazily reaped from
	// the token map on Get, but its index member is only pruned by the next Set
	// (v11 findUserByToken does not prune, only addToTokenIndex does). The Lua
	// DEL of "b" is therefore a no-op but still counted — exactly v11's #hashes.
	if n != 2 {
		t.Fatalf("InvalidateAllTokens revoked %d, want 2 (a live + b stale)", n)
	}
	if _, ok, _ := s.Get(ctx, "a"); ok {
		t.Fatalf("Get(a) after invalidate = hit, want miss")
	}
}

// fakeClock is a manually advanced clock for deterministic expiry tests.
type fakeClock struct {
	t time.Time
}

func (f *fakeClock) Now() time.Time { return f.t }

func (f *fakeClock) Advance(d time.Duration) { f.t = f.t.Add(d) }
