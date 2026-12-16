package guard

import (
	"testing"
	"time"
)

// TestD04 is the domain acceptance entry for the D04 search guard slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD04$'). It
// aggregates the card assertions owned by this slice (inventory.json
// #D04.gaps[4]): the rate limit 429 with Retry-After, the enabled switch 403,
// the verify gate 403, and the Valkey-failure pass-through (no 500).
func TestD04(t *testing.T) {
	t.Run("G06/rate_limit_429_with_retry_after", func(t *testing.T) {
		clock := newFakeClock(time.Unix(1_700_000_000, 0))
		store := newFakeStore(clock)
		g := newTestGuard(Config{Enabled: true, RateMax: 2, RateWindowSec: 60, DedupeSec: 0}, nil, store, clock)

		ip := "203.0.113.21"
		for _, wd := range []string{"a", "b"} {
			mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": wd, "module": "vod"}})
		}
		err := mustReject(t, g, Input{IP: ip, Query: map[string]string{"wd": "c", "module": "vod"}}, CodeTooManyRequests)
		if ra := RetryAfterSeconds(err); ra < 1 || ra > 60 {
			t.Fatalf("RetryAfterSeconds() = %d, want [1,60]", ra)
		}
	})

	t.Run("G06/dedupe_same_params_second_429", func(t *testing.T) {
		clock := newFakeClock(time.Unix(1_700_000_000, 0))
		store := newFakeStore(clock)
		g := newTestGuard(Config{Enabled: true, RateMax: 0, RateWindowSec: 60, DedupeSec: 1}, nil, store, clock)

		ip := "203.0.113.28"
		mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": "dup", "module": "vod"}})
		mustReject(t, g, Input{IP: ip, Query: map[string]string{"wd": "dup", "module": "vod"}}, CodeTooManyRequests)
	})

	t.Run("G02/switch_disabled_403", func(t *testing.T) {
		clock := newFakeClock(time.Unix(1_700_000_000, 0))
		g := newTestGuard(Config{Enabled: false, RateMax: 0, RateWindowSec: 60, DedupeSec: 0}, nil, newFakeStore(clock), clock)
		mustReject(t, g, Input{IP: "203.0.113.30", Query: map[string]string{"wd": "x"}}, CodeSearchDisabled)
	})

	t.Run("G02/verify_on_without_token_403", func(t *testing.T) {
		clock := newFakeClock(time.Unix(1_700_000_000, 0))
		g := newTestGuard(Config{Enabled: true, Verify: true, RateMax: 0, RateWindowSec: 60, DedupeSec: 0}, newMemoryVerify(), newFakeStore(clock), clock)
		mustReject(t, g, Input{IP: "203.0.113.32", Query: map[string]string{"wd": "x"}}, CodeSearchVerificationRequired)
	})

	t.Run("fault/limiter_failure_does_not_500", func(t *testing.T) {
		clock := newFakeClock(time.Unix(1_700_000_000, 0))
		g := newTestGuard(Config{Enabled: true, RateMax: 2, RateWindowSec: 60, DedupeSec: 1}, nil, errStore{}, clock)
		mustAllowed(t, g, Input{IP: "203.0.113.35", Query: map[string]string{"wd": "x"}})
	})
}
