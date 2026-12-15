package tokens

import (
	"context"
	"testing"
	"time"
)

// TestD08 is the domain acceptance entry for the member token storage slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the D08 §D storage contract assertions so an empty or skipped
// run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	ctx := context.Background()

	t.Run("G03/set_get_and_ttl_7200", func(t *testing.T) {
		if TokenTTL != 7200*time.Second {
			t.Fatalf("TokenTTL = %v, want 7200s", TokenTTL)
		}
		s := NewMemoryStore()
		if err := s.Set(ctx, "tok-a", 7); err != nil {
			t.Fatalf("Set: %v", err)
		}
		got, ok, err := s.Get(ctx, "tok-a")
		if err != nil || !ok || got != 7 {
			t.Fatalf("Get(tok-a) = (%d, %v, %v), want (7, true, nil)", got, ok, err)
		}
		if want := "auth:user:" + TokenHash("tok-a"); TokenKey("tok-a") != want {
			t.Fatalf("TokenKey(tok-a) = %q, want %q", TokenKey("tok-a"), want)
		}
		if want := "auth:user:idx:7"; IndexKey(7) != want {
			t.Fatalf("IndexKey(7) = %q, want %q", IndexKey(7), want)
		}
		ttl, err := s.TTL(ctx, "tok-a")
		if err != nil || ttl <= 0 || ttl > TokenTTL {
			t.Fatalf("TTL(tok-a) = %v, err=%v, want (0, 7200s]", ttl, err)
		}
	})

	t.Run("G03/sliding_renewal_increases_remaining_ttl", func(t *testing.T) {
		now := time.Unix(1_700_000_000, 0)
		clock := &fakeClock{t: now}
		s := NewMemoryStore().WithClock(clock.Now)

		if err := s.Set(ctx, "tok-r", 1); err != nil {
			t.Fatalf("Set: %v", err)
		}
		clock.Advance(120 * time.Second)
		before, err := s.TTL(ctx, "tok-r")
		if err != nil || before != TokenTTL-120*time.Second {
			t.Fatalf("TTL before renewal = %v, err=%v, want %v", before, err, TokenTTL-120*time.Second)
		}
		if got, ok, err := s.Get(ctx, "tok-r"); err != nil || !ok || got != 1 {
			t.Fatalf("Get renewal = (%d, %v, %v), want (1, true, nil)", got, ok, err)
		}
		after, err := s.TTL(ctx, "tok-r")
		if err != nil || after != TokenTTL {
			t.Fatalf("TTL after renewal = %v, err=%v, want %v", after, err, TokenTTL)
		}
		if after <= before {
			t.Fatalf("remaining TTL did not increase: before=%v after=%v", before, after)
		}
	})

	t.Run("G03/invalidate_all_tokens_makes_every_token_miss", func(t *testing.T) {
		s := NewMemoryStore()
		for _, tok := range []string{"tok-1", "tok-2", "tok-3"} {
			if err := s.Set(ctx, tok, 9); err != nil {
				t.Fatalf("Set(%s): %v", tok, err)
			}
		}
		if err := s.Set(ctx, "tok-other", 10); err != nil {
			t.Fatalf("Set(other): %v", err)
		}
		n, err := s.InvalidateAllTokens(ctx, 9)
		if err != nil || n != 3 {
			t.Fatalf("InvalidateAllTokens = (%d, %v), want (3, nil)", n, err)
		}
		for _, tok := range []string{"tok-1", "tok-2", "tok-3"} {
			if _, ok, err := s.Get(ctx, tok); err != nil || ok {
				t.Fatalf("Get(%s) after invalidate = (ok=%v, err=%v), want miss", tok, ok, err)
			}
		}
		if _, ok, err := s.Get(ctx, "tok-other"); err != nil || !ok {
			t.Fatalf("other user's token = (ok=%v, err=%v), want hit", ok, err)
		}
		if n2, err := s.InvalidateAllTokens(ctx, 9); err != nil || n2 != 0 {
			t.Fatalf("second InvalidateAllTokens = (%d, %v), want (0, nil)", n2, err)
		}
	})
}
