package seckill

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func at(s string) *time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestCanSell(t *testing.T) {
	cases := []struct {
		sold, total int64
		want        bool
	}{
		{0, 1, true},
		{0, 10, true},
		{9, 10, true},
		{10, 10, false}, // sold == total
		{11, 10, false}, // over
	}
	for _, c := range cases {
		if got := CanSell(c.sold, c.total); got != c.want {
			t.Errorf("CanSell(%d, %d) = %v, want %v", c.sold, c.total, got, c.want)
		}
	}
}

func TestNextSeq(t *testing.T) {
	t.Run("fresh user starts at 1", func(t *testing.T) {
		seq, ok := NextSeq(nil, 3)
		if !ok || seq != 1 {
			t.Fatalf("NextSeq(nil, 3) = (%d, %v), want (1, true)", seq, ok)
		}
	})
	t.Run("continues after max", func(t *testing.T) {
		seq, ok := NextSeq([]int{1}, 3)
		if !ok || seq != 2 {
			t.Fatalf("NextSeq([1], 3) = (%d, %v), want (2, true)", seq, ok)
		}
	})
	t.Run("skips gaps", func(t *testing.T) {
		// A concurrent writer left seq=1,2 taken but freed 3's window is a
		// gap; the retry loop must walk past taken slots.
		seq, ok := NextSeq([]int{1, 2}, 4)
		if !ok || seq != 3 {
			t.Fatalf("NextSeq([1 2], 4) = (%d, %v), want (3, true)", seq, ok)
		}
	})
	t.Run("exhausted at per_user", func(t *testing.T) {
		if seq, ok := NextSeq([]int{1, 2, 3}, 3); ok || seq != 0 {
			t.Fatalf("NextSeq([1 2 3], 3) = (%d, %v), want (0, false)", seq, ok)
		}
	})
	t.Run("per_user zero yields none", func(t *testing.T) {
		if seq, ok := NextSeq(nil, 0); ok || seq != 0 {
			t.Fatalf("NextSeq(nil, 0) = (%d, %v), want (0, false)", seq, ok)
		}
	})
}

func TestLimitReached(t *testing.T) {
	cases := []struct {
		purchased, perUser int
		want               bool
	}{
		{0, 1, false},
		{1, 1, true},
		{1, 2, false},
		{2, 2, true},
		{0, 0, false}, // max(1, 0) = 1, purchased 0 < 1
	}
	for _, c := range cases {
		if got := LimitReached(c.purchased, c.perUser); got != c.want {
			t.Errorf("LimitReached(%d, %d) = %v, want %v", c.purchased, c.perUser, got, c.want)
		}
	}
}

func TestWithinWindow(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	nowFrac := time.Date(2026, 12, 17, 12, 0, 0, 500_000_000, time.UTC)
	cases := []struct {
		name           string
		now            time.Time
		startAt, endAt *time.Time
		want           bool
	}{
		{"unbounded", now, nil, nil, true},
		{"inside", now, at("2026-12-17 00:00:00"), at("2026-12-17 23:59:59"), true},
		{"not started", now, at("2026-12-17 13:00:00"), nil, false},
		{"ended", now, nil, at("2026-12-17 11:00:00"), false},
		{"inclusive start", now, at("2026-12-17 12:00:00"), nil, true},
		{"inclusive end", now, nil, at("2026-12-17 12:00:00"), true},
		// v11 compares date('Y-m-d H:i:s') strings: any sub-second instant
		// within the end second still satisfies now <= end_at.
		{"inclusive end within second", nowFrac, nil, at("2026-12-17 12:00:00"), true},
		{"inclusive start within second", nowFrac, at("2026-12-17 12:00:00"), nil, true},
		{"start and end same second, sub-second now", nowFrac, at("2026-12-17 12:00:00"), at("2026-12-17 12:00:00"), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := WithinWindow(c.startAt, c.endAt, c.now); got != c.want {
				t.Fatalf("WithinWindow = %v, want %v", got, c.want)
			}
		})
	}
}

func TestActive(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	if !Active(StatusOnline, nil, nil, now) {
		t.Fatal("Active(online, unbounded) = false, want true")
	}
	if Active(StatusOffline, nil, nil, now) {
		t.Fatal("Active(offline) = true, want false")
	}
}

func TestIdempotencyKey(t *testing.T) {
	got := IdempotencyKey(7, 42, 2)
	if want := "seckill:7:42:2"; got != want {
		t.Fatalf("IdempotencyKey = %q, want %q", got, want)
	}
}

func newStore(t *testing.T, now time.Time, sk *Seckill) (*Service, *MemoryStore) {
	t.Helper()
	store := NewMemoryStore(sk)
	s := New(store)
	s.now = func() time.Time { return now }
	return s, store
}

func TestPurchaseNotFound(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, _ := newStore(t, now, &Seckill{ID: 1, Status: StatusOnline, Total: 10, PerUser: 1})
	_, err := s.Purchase(context.Background(), 1, 999, "S-1")
	if !errors.Is(err, ErrSeckillNotFound) {
		t.Fatalf("err = %v, want ErrSeckillNotFound", err)
	}
}

func TestPurchaseNotActive(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		sk   *Seckill
	}{
		{"offline", &Seckill{ID: 1, Status: StatusOffline, Total: 10, PerUser: 1}},
		{"not started", &Seckill{ID: 1, Status: StatusOnline, StartAt: at("2026-12-17 13:00:00"), Total: 10, PerUser: 1}},
		{"ended", &Seckill{ID: 1, Status: StatusOnline, EndAt: at("2026-12-17 11:00:00"), Total: 10, PerUser: 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, store := newStore(t, now, c.sk)
			_, err := s.Purchase(context.Background(), 1, 1, "S-1")
			if !errors.Is(err, ErrSeckillNotActive) {
				t.Fatalf("err = %v, want ErrSeckillNotActive", err)
			}
			if sold, _ := store.Sold(1); sold != 0 {
				t.Fatalf("sold = %d, want 0 (no stock moved on inactive)", sold)
			}
		})
	}
}

func TestPurchaseSuccess(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, store := newStore(t, now, &Seckill{
		ID: 1, Status: StatusOnline, Total: 10, Sold: 3, PerUser: 1, PricePoints: 500,
	})
	p, err := s.Purchase(context.Background(), 42, 1, "S-42")
	if err != nil {
		t.Fatalf("Purchase = %v, want nil", err)
	}
	if p.Seq != 1 {
		t.Fatalf("Seq = %d, want 1", p.Seq)
	}
	if p.Key != "seckill:1:42:1" {
		t.Fatalf("Key = %q, want seckill:1:42:1", p.Key)
	}
	if p.PricePoints != 500 {
		t.Fatalf("PricePoints = %d, want 500", p.PricePoints)
	}
	if sold, _ := store.Sold(1); sold != 4 {
		t.Fatalf("sold = %d, want 4", sold)
	}
	if got := store.Seq(1, 42, 1); got != "S-42" {
		t.Fatalf("order code = %q, want S-42", got)
	}
}

func TestPurchaseSoldOut(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	// total == sold: the conditional update would affect 0 rows.
	s, store := newStore(t, now, &Seckill{ID: 1, Status: StatusOnline, Total: 1, Sold: 1, PerUser: 1})
	_, err := s.Purchase(context.Background(), 1, 1, "S-1")
	if !errors.Is(err, ErrSeckillSoldOut) {
		t.Fatalf("err = %v, want ErrSeckillSoldOut", err)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1 (unchanged)", sold)
	}
}

func TestPurchaseLimitExceededQuickFail(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, store := newStore(t, now, &Seckill{ID: 1, Status: StatusOnline, Total: 10, PerUser: 1})
	if _, err := s.Purchase(context.Background(), 1, 1, "S-1"); err != nil {
		t.Fatalf("first Purchase = %v, want nil", err)
	}
	// Second purchase by the same user hits the quick-fail pre-check before
	// any stock is reserved.
	_, err := s.Purchase(context.Background(), 1, 1, "S-2")
	if !errors.Is(err, ErrSeckillLimitExceeded) {
		t.Fatalf("err = %v, want ErrSeckillLimitExceeded", err)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1 (no extra stock moved)", sold)
	}
}

func TestPurchasePerUserGreaterThanOne(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, _ := newStore(t, now, &Seckill{ID: 1, Status: StatusOnline, Total: 10, PerUser: 2})
	first, err := s.Purchase(context.Background(), 1, 1, "S-1")
	if err != nil {
		t.Fatalf("first Purchase = %v, want nil", err)
	}
	second, err := s.Purchase(context.Background(), 1, 1, "S-2")
	if err != nil {
		t.Fatalf("second Purchase = %v, want nil", err)
	}
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("seqs = (%d, %d), want (1, 2)", first.Seq, second.Seq)
	}
	if first.Key == second.Key {
		t.Fatalf("idempotency keys collide: %q", first.Key)
	}
	// Third purchase must now fail the limit.
	if _, err := s.Purchase(context.Background(), 1, 1, "S-3"); !errors.Is(err, ErrSeckillLimitExceeded) {
		t.Fatalf("third err = %v, want ErrSeckillLimitExceeded", err)
	}
}

func TestPurchaseConcurrentAntiOversell(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	// total=1 with two users: exactly one must win, the other sold_out, and
	// sold must end at 1 (never negative).
	s, store := newStore(t, now, &Seckill{ID: 1, Status: StatusOnline, Total: 1, PerUser: 1})

	const users = 2
	results := make([]error, users)
	var wg sync.WaitGroup
	for i := 0; i < users; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = s.Purchase(context.Background(), int64(i+1), 1, "S")
		}(i)
	}
	wg.Wait()

	success := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrSeckillSoldOut):
			// expected loser
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("success count = %d, want 1 (results: %v)", success, results)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1", sold)
	}
}

func TestMemoryStoreDefensiveCopy(t *testing.T) {
	// The store must deep-copy the nullable StartAt/EndAt pointers: mutating
	// the seed pointer after seeding, or the *Seckill returned by Find, must
	// not change the stored row's time window (wave5/6/7 R14 P2「浅拷贝」).
	start := at("2026-12-17 00:00:00")
	end := at("2026-12-17 23:59:59")
	seed := &Seckill{ID: 1, Status: StatusOnline, Total: 10, PerUser: 1, StartAt: start, EndAt: end}

	store := NewMemoryStore(seed)

	// Mutate the seed's pointed-to times after seeding; the stored row must be
	// unaffected.
	*start = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	*end = time.Date(2030, 1, 1, 23, 59, 59, 0, time.UTC)

	got, found, err := store.Find(context.Background(), 1)
	if err != nil || !found {
		t.Fatalf("Find = (%v, %v, %v), want (row, true, nil)", got, found, err)
	}
	if got.StartAt == nil || got.StartAt.Format(dateTimeLayout) != "2026-12-17 00:00:00" {
		t.Fatalf("Find StartAt = %v, want 2026-12-17 00:00:00 (seed mutation must not leak)", got.StartAt)
	}
	if got.EndAt == nil || got.EndAt.Format(dateTimeLayout) != "2026-12-17 23:59:59" {
		t.Fatalf("Find EndAt = %v, want 2026-12-17 23:59:59 (seed mutation must not leak)", got.EndAt)
	}

	// Mutate the Find-returned pointer; the stored row must remain unchanged on
	// the next read.
	*got.StartAt = time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)
	again, _, err := store.Find(context.Background(), 1)
	if err != nil {
		t.Fatalf("second Find: %v", err)
	}
	if again.StartAt == nil || again.StartAt.Format(dateTimeLayout) != "2026-12-17 00:00:00" {
		t.Fatalf("second Find StartAt = %v, want 2026-12-17 00:00:00 (caller mutation must not leak)", again.StartAt)
	}
}

func TestPurchaseConcurrentPerUserLimit(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	// Same user fires two concurrent purchases against per_user=1: exactly one
	// wins, the other limit_exceeded, and sold must end at 1.
	s, store := newStore(t, now, &Seckill{ID: 1, Status: StatusOnline, Total: 10, PerUser: 1})

	const attempts = 2
	results := make([]error, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = s.Purchase(context.Background(), 1, 1, "S")
		}(i)
	}
	wg.Wait()

	success := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrSeckillLimitExceeded):
			// expected loser
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("success count = %d, want 1 (results: %v)", success, results)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1", sold)
	}
}
