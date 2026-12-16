package coupon

import (
	"errors"
	"reflect"
	"sync"
	"testing"
)

func TestNextSeqClaim(t *testing.T) {
	t.Run("fresh user starts at 1", func(t *testing.T) {
		seq, ok := nextSeq(nil, 3)
		if !ok || seq != 1 {
			t.Fatalf("nextSeq(nil, 3) = (%d, %v), want (1, true)", seq, ok)
		}
	})
	t.Run("continues after max", func(t *testing.T) {
		seq, ok := nextSeq([]int{1}, 3)
		if !ok || seq != 2 {
			t.Fatalf("nextSeq([1], 3) = (%d, %v), want (2, true)", seq, ok)
		}
	})
	t.Run("skips gap left by a concurrent writer", func(t *testing.T) {
		seq, ok := nextSeq([]int{1, 2}, 4)
		if !ok || seq != 3 {
			t.Fatalf("nextSeq([1 2], 4) = (%d, %v), want (3, true)", seq, ok)
		}
	})
	t.Run("exhausted at per_user", func(t *testing.T) {
		if seq, ok := nextSeq([]int{1, 2, 3}, 3); ok || seq != 0 {
			t.Fatalf("nextSeq([1 2 3], 3) = (%d, %v), want (0, false)", seq, ok)
		}
	})
	t.Run("per_user zero yields none", func(t *testing.T) {
		if seq, ok := nextSeq(nil, 0); ok || seq != 0 {
			t.Fatalf("nextSeq(nil, 0) = (%d, %v), want (0, false)", seq, ok)
		}
	})
}

func TestClaimErrorCodes(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{ErrCouponNotFound, CodeCouponNotFound},
		{ErrCouponNotAvailable, CodeCouponNotAvailable},
		{ErrCouponLimitExceeded, CodeCouponLimitExceeded},
	}
	for _, c := range cases {
		if Code(c.err) != c.code {
			t.Fatalf("Code(%v) = %q, want %q", c.err, Code(c.err), c.code)
		}
	}
}

func TestClaimNotFound(t *testing.T) {
	svc := New(NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, Total: 10, PerUser: 1},
	))
	_, err := svc.Claim(ctx(), 1, 999, now())
	if !errors.Is(err, ErrCouponNotFound) {
		t.Fatalf("err = %v, want ErrCouponNotFound", err)
	}
}

func TestClaimNotAvailable(t *testing.T) {
	cases := []struct {
		name string
		c    Coupon
	}{
		{"disabled", Coupon{ID: 1, Status: StatusDisabled, Total: 10, PerUser: 1}},
		{"not started", Coupon{ID: 1, Status: StatusEnabled, Total: 10, PerUser: 1, StartAt: ts("2026-12-16 00:00:00")}},
		{"expired", Coupon{ID: 1, Status: StatusEnabled, Total: 10, PerUser: 1, EndAt: ts("2026-12-14 23:59:59")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := NewMemoryStore(c.c)
			svc := New(store)
			_, err := svc.Claim(ctx(), 1, 1, now())
			if !errors.Is(err, ErrCouponNotAvailable) {
				t.Fatalf("err = %v, want ErrCouponNotAvailable", err)
			}
			if got, _ := store.Received(1); got != 0 {
				t.Fatalf("received = %d, want 0 (no stock moved on unavailable)", got)
			}
		})
	}
}

func TestClaimSuccess(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, Total: 2, PerUser: 1},
	)
	svc := New(store)

	got, err := svc.Claim(ctx(), 42, 1, now())
	if err != nil {
		t.Fatalf("Claim = %v, want nil", err)
	}
	if got.CouponID != 1 || got.UserID != 42 || got.Seq != 1 || got.Status != 0 {
		t.Fatalf("issued = %+v, want coupon 1, user 42, seq 1, status 0", got)
	}
	if !got.CreatedAt.Equal(now()) {
		t.Fatalf("CreatedAt = %v, want %v", got.CreatedAt, now())
	}
	if received, _ := store.Received(1); received != 1 {
		t.Fatalf("received = %d, want 1", received)
	}
	if seqs := store.Issued(1, 42); !reflect.DeepEqual(seqs, []int{1}) {
		t.Fatalf("Issued(1, 42) = %v, want [1]", seqs)
	}
}

func TestClaimPerUserGreaterThanOne(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, Total: 10, PerUser: 2},
	)
	svc := New(store)

	first, err := svc.Claim(ctx(), 1, 1, now())
	if err != nil {
		t.Fatalf("first Claim = %v, want nil", err)
	}
	second, err := svc.Claim(ctx(), 1, 1, now())
	if err != nil {
		t.Fatalf("second Claim = %v, want nil", err)
	}
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("seqs = (%d, %d), want (1, 2)", first.Seq, second.Seq)
	}
	// Third claim must now fail the limit without moving inventory.
	_, err = svc.Claim(ctx(), 1, 1, now())
	if !errors.Is(err, ErrCouponLimitExceeded) {
		t.Fatalf("third err = %v, want ErrCouponLimitExceeded", err)
	}
	if received, _ := store.Received(1); received != 2 {
		t.Fatalf("received = %d, want 2", received)
	}
}

func TestClaimLimitExceededQuickFail(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, Total: 10, PerUser: 1},
	)
	svc := New(store)

	if _, err := svc.Claim(ctx(), 1, 1, now()); err != nil {
		t.Fatalf("first Claim = %v, want nil", err)
	}
	// Second claim by the same user hits the quick-fail pre-check before any
	// inventory is reserved.
	_, err := svc.Claim(ctx(), 1, 1, now())
	if !errors.Is(err, ErrCouponLimitExceeded) {
		t.Fatalf("err = %v, want ErrCouponLimitExceeded", err)
	}
	if received, _ := store.Received(1); received != 1 {
		t.Fatalf("received = %d, want 1 (no extra stock moved)", received)
	}
}

func TestClaimSoldOut(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, Total: 1, PerUser: 1},
	)
	svc := New(store)

	if _, err := svc.Claim(ctx(), 1, 1, now()); err != nil {
		t.Fatalf("first Claim = %v, want nil", err)
	}
	// total=1 is exhausted: a second user must be rejected with not_available,
	// and received must never exceed total.
	_, err := svc.Claim(ctx(), 2, 1, now())
	if !errors.Is(err, ErrCouponNotAvailable) {
		t.Fatalf("err = %v, want ErrCouponNotAvailable", err)
	}
	if received, _ := store.Received(1); received != 1 {
		t.Fatalf("received = %d, want 1 (never exceeds total)", received)
	}
}

// TestClaimConcurrentTwoUsers is the acceptance case "total=2 并发两用户各领
// 1 张": two distinct users race to claim the last two units; both must
// succeed and received must land exactly at 2.
func TestClaimConcurrentTwoUsers(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, Total: 2, PerUser: 1},
	)
	svc := New(store)

	const users = 2
	results := make([]error, users)
	var wg sync.WaitGroup
	for i := 0; i < users; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = svc.Claim(ctx(), int64(i+1), 1, now())
		}(i)
	}
	wg.Wait()

	success := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if success != 2 {
		t.Fatalf("success count = %d, want 2 (results: %v)", success, results)
	}
	if received, _ := store.Received(1); received != 2 {
		t.Fatalf("received = %d, want 2", received)
	}
}

// TestClaimConcurrentPerUserLimit is the acceptance case "同用户 per_user=1
// 并发两次仅 1 张且第二次 422": the same user races two claims against
// per_user=1; exactly one wins, the other coupon_limit_exceeded, and received
// lands at 1 (the loser's increment is rolled back).
func TestClaimConcurrentPerUserLimit(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, Total: 10, PerUser: 1},
	)
	svc := New(store)

	const attempts = 2
	results := make([]error, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = svc.Claim(ctx(), 1, 1, now())
		}(i)
	}
	wg.Wait()

	success := 0
	limitExceeded := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrCouponLimitExceeded):
			limitExceeded++
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if success != 1 || limitExceeded != 1 {
		t.Fatalf("(success, limitExceeded) = (%d, %d), want (1, 1) (results: %v)",
			success, limitExceeded, results)
	}
	if received, _ := store.Received(1); received != 1 {
		t.Fatalf("received = %d, want 1", received)
	}
}

// TestClaimConcurrentInventoryExhausted is the acceptance case "库存耗尽拒绝
// 且 received 不超 total": three users race for total=2; exactly two succeed,
// the third is rejected coupon_not_available, and received never exceeds 2.
func TestClaimConcurrentInventoryExhausted(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, Total: 2, PerUser: 1},
	)
	svc := New(store)

	const users = 3
	results := make([]error, users)
	var wg sync.WaitGroup
	for i := 0; i < users; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = svc.Claim(ctx(), int64(i+1), 1, now())
		}(i)
	}
	wg.Wait()

	success := 0
	notAvailable := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrCouponNotAvailable):
			notAvailable++
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if success != 2 || notAvailable != 1 {
		t.Fatalf("(success, notAvailable) = (%d, %d), want (2, 1) (results: %v)",
			success, notAvailable, results)
	}
	if received, _ := store.Received(1); received != 2 {
		t.Fatalf("received = %d, want 2 (never exceeds total)", received)
	}
}

// TestD18 is the D18 domain entry for the coupon claim slice. It aggregates
// the A5 acceptance assertions (conditional inventory update, three-column
// unique-key seq allocation, per_user limit, coupon_limit_exceeded) so
// `go test -run '^TestD18$'` never passes with zero tests.
func TestD18(t *testing.T) {
	t.Run("A5", func(t *testing.T) {
		t.Run("NextSeqClaim", TestNextSeqClaim)
		t.Run("ClaimErrorCodes", TestClaimErrorCodes)
		t.Run("ClaimNotFound", TestClaimNotFound)
		t.Run("ClaimNotAvailable", TestClaimNotAvailable)
		t.Run("ClaimSuccess", TestClaimSuccess)
		t.Run("ClaimPerUserGreaterThanOne", TestClaimPerUserGreaterThanOne)
		t.Run("ClaimLimitExceededQuickFail", TestClaimLimitExceededQuickFail)
		t.Run("ClaimSoldOut", TestClaimSoldOut)
		t.Run("ClaimConcurrentTwoUsers", TestClaimConcurrentTwoUsers)
		t.Run("ClaimConcurrentPerUserLimit", TestClaimConcurrentPerUserLimit)
		t.Run("ClaimConcurrentInventoryExhausted", TestClaimConcurrentInventoryExhausted)
		t.Run("Mine", TestListMineDomain)
	})
}
