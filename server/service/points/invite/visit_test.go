package invite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

func newVisitService(t *testing.T, cfg Config, now time.Time) (*InviteVisitService, *ledger.MemoryStore, *MemoryInviterResolver, *MemoryFixedWindowCounter) {
	t.Helper()
	svc, store := newLedgerSvc()
	resolver := NewMemoryInviterResolver()
	counter := NewMemoryFixedWindowCounter()
	s := NewVisitService(svc, resolver, counter, func() Config { return cfg })
	s.now = func() time.Time { return now }
	return s, store, resolver, counter
}

func TestTrackVisitWithinLimit(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, store, resolver, _ := newVisitService(t, Config{InviteVisitPoints: 5, InviteVisitDailyLimit: 2}, now)
	resolver.SeedActiveCode("CODE1", 7)
	store.SeedUser(7, 0, 0)

	if err := s.TrackVisit(ctx, "code1", "10.0.0.1", ""); err != nil {
		t.Fatalf("TrackVisit: %v", err)
	}
	if err := s.TrackVisit(ctx, "code1", "10.0.0.1", ""); err != nil {
		t.Fatalf("TrackVisit 2: %v", err)
	}

	// Two distinct rows within the cap (idempotency key embeds the count).
	if store.RowCount() != 2 {
		t.Fatalf("ledger rows = %d, want 2 (within daily limit)", store.RowCount())
	}
	points, _, _ := store.Account(7)
	if points != 10 {
		t.Fatalf("inviter points = %d, want 10", points)
	}
	for _, r := range store.Rows() {
		if r.BizType != ledger.BizInviteVisit || r.BizID != "10.0.0.1" {
			t.Fatalf("row = %+v, want invite_visit biz_id=10.0.0.1", r)
		}
	}
}

func TestTrackVisitOverDailyLimit(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, store, resolver, _ := newVisitService(t, Config{InviteVisitPoints: 5, InviteVisitDailyLimit: 1}, now)
	resolver.SeedActiveCode("CODE1", 7)
	store.SeedUser(7, 0, 0)

	if err := s.TrackVisit(ctx, "code1", "10.0.0.2", ""); err != nil {
		t.Fatalf("TrackVisit: %v", err)
	}
	if err := s.TrackVisit(ctx, "code1", "10.0.0.2", ""); err != nil {
		t.Fatalf("TrackVisit 2: %v", err)
	}

	// Over the cap: the second visit writes no ledger row.
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 (daily cap reached)", store.RowCount())
	}
	points, _, _ := store.Account(7)
	if points != 5 {
		t.Fatalf("inviter points = %d, want 5", points)
	}
}

func TestTrackVisitDistinctIPsIndependent(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, store, resolver, _ := newVisitService(t, Config{InviteVisitPoints: 5, InviteVisitDailyLimit: 1}, now)
	resolver.SeedActiveCode("CODE1", 7)
	store.SeedUser(7, 0, 0)

	if err := s.TrackVisit(ctx, "code1", "10.0.0.3", ""); err != nil {
		t.Fatalf("TrackVisit: %v", err)
	}
	if err := s.TrackVisit(ctx, "code1", "10.0.0.4", ""); err != nil {
		t.Fatalf("TrackVisit 2: %v", err)
	}

	if store.RowCount() != 2 {
		t.Fatalf("ledger rows = %d, want 2 (different IPs each within cap)", store.RowCount())
	}
}

func TestTrackVisitEmptyAndUnknownCode(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, store, resolver, _ := newVisitService(t, Config{InviteVisitPoints: 5, InviteVisitDailyLimit: 5}, now)
	resolver.SeedActiveCode("CODE1", 7)
	store.SeedUser(7, 0, 0)

	// Empty code (and one that trims to empty) → no-op.
	for _, code := range []string{"", "   ", "\t"} {
		if err := s.TrackVisit(ctx, code, "10.0.0.5", ""); err != nil {
			t.Fatalf("TrackVisit(%q): %v", code, err)
		}
	}
	// Unknown code → no-op.
	if err := s.TrackVisit(ctx, "ZZZZZZZZ", "10.0.0.5", ""); err != nil {
		t.Fatalf("TrackVisit(unknown): %v", err)
	}

	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0", store.RowCount())
	}
}

func TestTrackVisitByUserID(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, store, resolver, _ := newVisitService(t, Config{InviteVisitPoints: 5, InviteVisitDailyLimit: 5}, now)
	resolver.SeedID(7)
	store.SeedUser(7, 0, 0)

	if err := s.TrackVisitByUserID(ctx, 7, "10.0.0.6", ""); err != nil {
		t.Fatalf("TrackVisitByUserID: %v", err)
	}
	// Non-positive id and missing id → no-op.
	if err := s.TrackVisitByUserID(ctx, 0, "10.0.0.6", ""); err != nil {
		t.Fatalf("TrackVisitByUserID(0): %v", err)
	}
	if err := s.TrackVisitByUserID(ctx, 404, "10.0.0.6", ""); err != nil {
		t.Fatalf("TrackVisitByUserID(missing): %v", err)
	}

	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}
}

func TestTrackVisitZeroPoints(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s, store, resolver, counter := newVisitService(t, Config{InviteVisitPoints: 0, InviteVisitDailyLimit: 2}, now)
	resolver.SeedActiveCode("CODE1", 7)
	store.SeedUser(7, 0, 0)

	if err := s.TrackVisit(ctx, "code1", "10.0.0.7", ""); err != nil {
		t.Fatalf("TrackVisit: %v", err)
	}

	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 when points=0", store.RowCount())
	}
	// The visit was still counted (v11 counts even when points==0).
	if got := counter.Count("invite_visit", "7:10.0.0.7:2026-12-17"); got != 1 {
		t.Fatalf("visit count = %d, want 1", got)
	}
}

func TestTrackVisitPropagatesLimiterError(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	svc, store := newLedgerSvc()
	resolver := NewMemoryInviterResolver()
	resolver.SeedActiveCode("CODE1", 7)
	store.SeedUser(7, 0, 0)

	boom := errors.New("valkey down")
	s := NewVisitService(svc, resolver, errCounter{err: boom}, func() Config {
		return Config{InviteVisitPoints: 5, InviteVisitDailyLimit: 5}
	})
	s.now = func() time.Time { return now }

	if err := s.TrackVisit(ctx, "code1", "10.0.0.8", ""); !errors.Is(err, boom) {
		t.Fatalf("TrackVisit err = %v, want %v (limiter failure propagates)", err, boom)
	}
}

type errCounter struct{ err error }

func (e errCounter) IncrementFixedWindow(context.Context, string, string, int) (int, error) {
	return 0, e.err
}

var _ FixedWindowCounter = errCounter{}
