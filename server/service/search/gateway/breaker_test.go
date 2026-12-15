package gateway

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRecordFailureLuaIsVerbatimPort(t *testing.T) {
	// Guard against accidental drift of the production Lua string: it must stay
	// the verbatim port of v11 MeiliBreaker.php RECORD_FAILURE_LUA.
	const want = `
local failures = redis.call('INCR', KEYS[1])
if failures == 1 then
    redis.call('EXPIRE', KEYS[1], ARGV[2])
end
if failures >= tonumber(ARGV[1]) then
    redis.call('SET', KEYS[2], '1', 'EX', ARGV[2])
    redis.call('DEL', KEYS[1])
    return 1
end
return 0
`
	if RecordFailureLua != want {
		t.Fatalf("RecordFailureLua drifted from the v11 port:\n got %q\nwant %q", RecordFailureLua, want)
	}
}

func TestBreakerTripsAtThreshold(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	store := newFakeStore(clock)
	b := NewBreaker(store, BreakerConfig{Threshold: 3, Cooldown: 60 * time.Second})

	for i := 0; i < 2; i++ {
		tripped, err := b.RecordFailure(ctx)
		if err != nil {
			t.Fatalf("RecordFailure #%d = %v, want nil", i+1, err)
		}
		if tripped {
			t.Fatalf("RecordFailure #%d tripped early, want false", i+1)
		}
		if open, _ := b.IsOpen(ctx); open {
			t.Fatalf("IsOpen = true after %d failures, want false", i+1)
		}
	}

	tripped, err := b.RecordFailure(ctx)
	if err != nil {
		t.Fatalf("RecordFailure #3 = %v, want nil", err)
	}
	if !tripped {
		t.Fatalf("RecordFailure #3 = false, want true (threshold 3)")
	}
	if open, _ := b.IsOpen(ctx); !open {
		t.Fatalf("IsOpen = false after tripping, want true")
	}

	// The trip Lua must pass the verbatim script, the two keys, and the clamped
	// threshold/cooldown arguments.
	if store.evalScript != RecordFailureLua {
		t.Fatalf("Eval script = %q, want RecordFailureLua", store.evalScript)
	}
	if len(store.evalKeys) != 2 || store.evalKeys[0] != failuresKey || store.evalKeys[1] != openKey {
		t.Fatalf("Eval keys = %v, want [%s %s]", store.evalKeys, failuresKey, openKey)
	}
	if len(store.evalArgs) != 2 || intArg(store.evalArgs[0]) != 3 || secondArg(store.evalArgs[1]) != 60 {
		t.Fatalf("Eval args = %v, want [3 60]", store.evalArgs)
	}

	// The open flag is armed with the cooldown TTL and the counter is cleared.
	if e, ok := store.get(openKey); !ok || e.val != "1" || !e.expiry.Equal(clock.Now().Add(60*time.Second)) {
		t.Fatalf("open key after trip = %+v (ok=%v), want val=1 expiry=+60s", e, ok)
	}
	if _, ok := store.get(failuresKey); ok {
		t.Fatalf("failures key still present after trip, want cleared")
	}
}

func TestBreakerStaysOpenDuringCooldownAndRecovers(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	store := newFakeStore(clock)
	b := NewBreaker(store, BreakerConfig{Threshold: 1, Cooldown: 30 * time.Second})

	if tripped, _ := b.RecordFailure(ctx); !tripped {
		t.Fatalf("RecordFailure = false, want true (threshold 1)")
	}

	// Throughout the cooldown the open flag exists → IsOpen stays true.
	clock.Advance(29 * time.Second)
	if open, _ := b.IsOpen(ctx); !open {
		t.Fatalf("IsOpen = false 29s into a 30s cooldown, want true")
	}

	// Once the cooldown TTL lapses the flag expires → auto recovery.
	clock.Advance(2 * time.Second) // now 31s
	if open, _ := b.IsOpen(ctx); open {
		t.Fatalf("IsOpen = true after cooldown expiry, want false (auto recovery)")
	}
}

func TestBreakerSuccessClearsCountNotOpen(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	// Before tripping: one failure leaves a live counter, a success clears it.
	{
		store := newFakeStore(clock)
		b := NewBreaker(store, BreakerConfig{Threshold: 3, Cooldown: 60 * time.Second})
		if tripped, _ := b.RecordFailure(ctx); tripped {
			t.Fatalf("RecordFailure tripped early, want false")
		}
		if _, ok := store.get(failuresKey); !ok {
			t.Fatalf("failures key absent after 1 failure, want present")
		}
		if err := b.RecordSuccess(ctx); err != nil {
			t.Fatalf("RecordSuccess = %v, want nil", err)
		}
		if _, ok := store.get(failuresKey); ok {
			t.Fatalf("failures key still present after success, want cleared")
		}
	}

	// During the open window: a success must NOT release the circuit early.
	{
		store := newFakeStore(clock)
		b := NewBreaker(store, BreakerConfig{Threshold: 1, Cooldown: 60 * time.Second})
		if tripped, _ := b.RecordFailure(ctx); !tripped {
			t.Fatalf("RecordFailure = false, want true")
		}
		if err := b.RecordSuccess(ctx); err != nil {
			t.Fatalf("RecordSuccess = %v, want nil", err)
		}
		if open, _ := b.IsOpen(ctx); !open {
			t.Fatalf("IsOpen = false after success during cooldown, want true (success must not release early)")
		}
	}
}

func TestBreakerSuccessResetsCounterBeforeTrip(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	store := newFakeStore(clock)
	b := NewBreaker(store, BreakerConfig{Threshold: 3, Cooldown: 60 * time.Second})

	// fail, fail, success, fail, fail → still below threshold (counter was reset).
	for _, step := range []string{"fail", "fail", "success", "fail", "fail"} {
		switch step {
		case "success":
			if err := b.RecordSuccess(ctx); err != nil {
				t.Fatalf("RecordSuccess = %v", err)
			}
		default:
			if tripped, err := b.RecordFailure(ctx); err != nil || tripped {
				t.Fatalf("RecordFailure(%s) = %v,%v want false,nil", step, tripped, err)
			}
		}
	}
	if open, _ := b.IsOpen(ctx); open {
		t.Fatalf("IsOpen = true, want false (success reset the counter)")
	}
}

func TestBreakerFailureWindowExpires(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	store := newFakeStore(clock)
	b := NewBreaker(store, BreakerConfig{Threshold: 3, Cooldown: 60 * time.Second})

	// First failure arms the 60s counting window.
	if tripped, _ := b.RecordFailure(ctx); tripped {
		t.Fatalf("RecordFailure tripped early, want false")
	}
	// The window lapses without reaching the threshold: the stale count expires.
	clock.Advance(61 * time.Second)
	// A new failure starts a fresh window at 1, not 2.
	if tripped, _ := b.RecordFailure(ctx); tripped {
		t.Fatalf("RecordFailure tripped from a stale count, want false")
	}
	if e, ok := store.get(failuresKey); !ok || e.val != "1" {
		t.Fatalf("failures key = %+v (ok=%v), want val=1 (fresh window)", e, ok)
	}
}

func TestBreakerClampsConfig(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	store := newFakeStore(clock)

	// threshold=0 → 1, cooldown=0 → 1s.
	b := NewBreaker(store, BreakerConfig{Threshold: 0, Cooldown: 0})
	if tripped, err := b.RecordFailure(ctx); err != nil || !tripped {
		t.Fatalf("RecordFailure with clamped config = %v,%v want true,nil", tripped, err)
	}
	if secondArg(store.evalArgs[1]) != 1 {
		t.Fatalf("cooldown arg = %d, want 1 (clamped)", secondArg(store.evalArgs[1]))
	}
}

// errStore returns errors from every operation, used to verify the breaker
// surfaces store failures to the gateway (which is what swallows them).
type errStore struct{}

func (errStore) Eval(context.Context, string, []string, ...any) (int64, error) {
	return 0, errors.New("valkey down")
}
func (errStore) Exists(context.Context, string) (bool, error) {
	return false, errors.New("valkey down")
}
func (errStore) Del(context.Context, string) error { return errors.New("valkey down") }

func TestBreakerPropagatesStoreErrors(t *testing.T) {
	ctx := context.Background()
	b := NewBreaker(errStore{}, BreakerConfig{Threshold: 2, Cooldown: 60 * time.Second})

	if _, err := b.IsOpen(ctx); err == nil {
		t.Fatalf("IsOpen = nil error, want valkey error")
	}
	if _, err := b.RecordFailure(ctx); err == nil {
		t.Fatalf("RecordFailure = nil error, want valkey error")
	}
	if err := b.RecordSuccess(ctx); err == nil {
		t.Fatalf("RecordSuccess = nil error, want valkey error")
	}
}
