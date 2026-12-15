package sign

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedClock returns a clock pinned to the given UTC instant, so tests drive
// "today" deterministically through the service's now field.
func fixedClock(y, mo, d, h, mi int) func() time.Time {
	return func() time.Time { return time.Date(y, time.Month(mo), d, h, mi, 0, 0, time.UTC) }
}

// newTestService builds a Service over a MemoryStore with the clock pinned to
// the given date (midnight UTC).
func newTestService(st *MemoryStore, y, mo, d int) *Service {
	svc := NewService(st)
	svc.now = fixedClock(y, mo, d, 0, 0)
	return svc
}

func TestCode(t *testing.T) {
	if Code(ErrAlreadySigned) != CodeAlreadySigned {
		t.Fatalf("Code(ErrAlreadySigned) = %q, want %q", Code(ErrAlreadySigned), CodeAlreadySigned)
	}
	if Code(errors.New("db down")) != "" {
		t.Fatalf("Code(non-sign error) = %q, want empty", Code(errors.New("db down")))
	}
	if Code(nil) != "" {
		t.Fatalf("Code(nil) = %q, want empty", Code(nil))
	}
}

// TestCheckinFresh asserts the first sign-in of a user writes one row with
// serial_days=1 (no yesterday row → 断签归 1).
func TestCheckinFresh(t *testing.T) {
	st := NewMemoryStore()
	svc := newTestService(st, 2026, 12, 17)

	res, err := svc.Checkin(context.Background(), 1)
	if err != nil {
		t.Fatalf("Checkin() error = %v, want nil", err)
	}
	if !res.SignedToday || res.SerialDays != 1 || res.SignDate != "2026-12-17" {
		t.Fatalf("Checkin() = %+v, want signed_today / serial_days 1 / 2026-12-17", res)
	}
	if st.SignRowCount() != 1 {
		t.Fatalf("sign_log rows = %d, want 1", st.SignRowCount())
	}
	if sd := st.SignRows()[signRowKey{userID: 1, signDate: "2026-12-17"}]; sd != 1 {
		t.Fatalf("stored serial_days = %d, want 1", sd)
	}
}

// TestCheckinSameDayDuplicate asserts the acceptance case: a same-day repeat is
// rejected with sign_already_signed (422), leaves exactly one sign_log row and
// does not advance the stored serial_days.
func TestCheckinSameDayDuplicate(t *testing.T) {
	st := NewMemoryStore()
	svc := newTestService(st, 2026, 12, 17)

	first, err := svc.Checkin(context.Background(), 1)
	if err != nil {
		t.Fatalf("first Checkin() error = %v, want nil", err)
	}
	if first.SerialDays != 1 {
		t.Fatalf("first Checkin() serial_days = %d, want 1", first.SerialDays)
	}

	_, err = svc.Checkin(context.Background(), 1)
	if Code(err) != CodeAlreadySigned {
		t.Fatalf("second Checkin() error = %v, want sign_already_signed", err)
	}
	if st.SignRowCount() != 1 {
		t.Fatalf("sign_log rows = %d, want 1 (no second row)", st.SignRowCount())
	}
	if sd := st.SignRows()[signRowKey{userID: 1, signDate: "2026-12-17"}]; sd != 1 {
		t.Fatalf("stored serial_days after duplicate = %d, want 1 (unchanged)", sd)
	}
}

// TestCheckinContinuesStreak asserts consecutive check-ins advance serial_days
// from yesterday.serial_days + 1.
func TestCheckinContinuesStreak(t *testing.T) {
	st := NewMemoryStore()
	for i, day := range []int{17, 18, 19, 20} {
		svc := newTestService(st, 2026, 12, day)
		res, err := svc.Checkin(context.Background(), 1)
		if err != nil {
			t.Fatalf("Checkin(day %d) error = %v, want nil", day, err)
		}
		if res.SerialDays != i+1 {
			t.Fatalf("Checkin(day %d) serial_days = %d, want %d", day, res.SerialDays, i+1)
		}
	}
	if st.SignRowCount() != 4 {
		t.Fatalf("sign_log rows = %d, want 4", st.SignRowCount())
	}
}

// TestCheckinBrokenStreakResets asserts the acceptance case: after a gap the
// next day's serial_days resets to 1 (断签归 1), without reading older history.
func TestCheckinBrokenStreakResets(t *testing.T) {
	st := NewMemoryStore()
	// 17th and 18th signed (serial 1, 2), then 19th skipped.
	if res, err := newTestService(st, 2026, 12, 17).Checkin(context.Background(), 1); err != nil || res.SerialDays != 1 {
		t.Fatalf("Checkin(17) = %+v, %v; want serial 1", res, err)
	}
	if res, err := newTestService(st, 2026, 12, 18).Checkin(context.Background(), 1); err != nil || res.SerialDays != 2 {
		t.Fatalf("Checkin(18) = %+v, %v; want serial 2", res, err)
	}
	// The 20th sees no yesterday (19th) row → resets to 1.
	res, err := newTestService(st, 2026, 12, 20).Checkin(context.Background(), 1)
	if err != nil {
		t.Fatalf("Checkin(20) error = %v, want nil", err)
	}
	if res.SerialDays != 1 {
		t.Fatalf("Checkin(20) serial_days = %d, want 1 (断签归 1)", res.SerialDays)
	}
}

// TestCheckinAcrossMonthBoundary asserts the serial-day arithmetic through a
// month boundary (Dec 31 → Jan 1 continues the streak), exercised by the real
// NextSerialDays this service calls.
func TestCheckinAcrossMonthBoundary(t *testing.T) {
	st := NewMemoryStore()
	if res, err := newTestService(st, 2026, 12, 31).Checkin(context.Background(), 1); err != nil || res.SerialDays != 1 {
		t.Fatalf("Checkin(12-31) = %+v, %v; want serial 1", res, err)
	}
	res, err := newTestService(st, 2027, 1, 1).Checkin(context.Background(), 1)
	if err != nil {
		t.Fatalf("Checkin(01-01) error = %v, want nil", err)
	}
	if res.SerialDays != 2 {
		t.Fatalf("Checkin(01-01) serial_days = %d, want 2", res.SerialDays)
	}
}

// TestInfo returns the acceptance case: the current streak and the current
// month's signed dates.
func TestInfo(t *testing.T) {
	st := NewMemoryStore()
	// Seed a streak: 2026-12-15..17 signed (serial 1..3).
	for i, d := range []string{"2026-12-15", "2026-12-16", "2026-12-17"} {
		st.SeedSign(1, d, i+1)
	}

	// On the 17th (signed today), info sees today's row → serial 3.
	info, err := newTestService(st, 2026, 12, 17).Info(context.Background(), 1)
	if err != nil {
		t.Fatalf("Info() error = %v, want nil", err)
	}
	if !info.SignedToday {
		t.Fatal("Info().SignedToday = false, want true (signed on 17th)")
	}
	if info.SerialDays != 3 {
		t.Fatalf("Info().SerialDays = %d, want 3", info.SerialDays)
	}
	wantDates := []string{"2026-12-15", "2026-12-16", "2026-12-17"}
	if len(info.SignedDates) != len(wantDates) {
		t.Fatalf("Info().SignedDates = %v, want %v", info.SignedDates, wantDates)
	}
	for i, d := range wantDates {
		if info.SignedDates[i] != d {
			t.Fatalf("Info().SignedDates[%d] = %q, want %q", i, info.SignedDates[i], d)
		}
	}

	// On the 18th (unsigned today) info falls back to yesterday → still 3.
	info2, err := newTestService(st, 2026, 12, 18).Info(context.Background(), 1)
	if err != nil {
		t.Fatalf("Info(18th) error = %v, want nil", err)
	}
	if info2.SignedToday {
		t.Fatal("Info(18th).SignedToday = true, want false")
	}
	if info2.SerialDays != 3 {
		t.Fatalf("Info(18th).SerialDays = %d, want 3 (yesterday fallback)", info2.SerialDays)
	}
}

// TestInfoMilestoneClaimStatus asserts the milestone claim-status slice of
// info(): achieved / claimed / claimable computed from CurrentSerialDays.
func TestInfoMilestoneClaimStatus(t *testing.T) {
	st := NewMemoryStore()
	st.SeedMilestone(Milestone{ID: 1, Name: "连签 3 天", Days: 3, Points: 30})
	st.SeedMilestone(Milestone{ID: 2, Name: "连签 7 天", Days: 7, Points: 100})

	// Streak of 4 (2026-12-14..17, serial 1..4): milestone 1 achieved,
	// milestone 2 not.
	for i, d := range []string{"2026-12-14", "2026-12-15", "2026-12-16", "2026-12-17"} {
		st.SeedSign(1, d, i+1)
	}
	// Milestone 1 was already claimed.
	st.SeedClaimed(1, 1)

	info, err := newTestService(st, 2026, 12, 17).Info(context.Background(), 1)
	if err != nil {
		t.Fatalf("Info() error = %v, want nil", err)
	}
	if len(info.Milestones) != 2 {
		t.Fatalf("Info().Milestones = %+v, want 2", info.Milestones)
	}
	m1, m2 := info.Milestones[0], info.Milestones[1]
	if m1.ID != 1 || !m1.Achieved || !m1.Claimed || m1.Claimable {
		t.Fatalf("milestone 1 = %+v, want achieved+claimed, not claimable", m1)
	}
	if m2.ID != 2 || m2.Achieved || m2.Claimed || m2.Claimable {
		t.Fatalf("milestone 2 = %+v, want not achieved/claimed/claimable", m2)
	}

	// With a 7-day streak, milestone 2 becomes achieved and claimable.
	for i, d := range []string{"2026-12-18", "2026-12-19", "2026-12-20"} {
		st.SeedSign(1, d, 5+i) // serial 5, 6, 7
	}
	info7, err := newTestService(st, 2026, 12, 20).Info(context.Background(), 1)
	if err != nil {
		t.Fatalf("Info(7-day) error = %v, want nil", err)
	}
	m2 = info7.Milestones[1]
	if m2.ID != 2 || !m2.Achieved || m2.Claimed || !m2.Claimable {
		t.Fatalf("milestone 2 (7-day) = %+v, want achieved+claimable, not claimed", m2)
	}
}

// TestInfoBrokenStreakZero asserts info() returns serial 0 when neither today
// nor yesterday is signed (streak truly broken).
func TestInfoBrokenStreakZero(t *testing.T) {
	st := NewMemoryStore()
	st.SeedSign(1, "2026-12-15", 1) // gap after 15th

	info, err := newTestService(st, 2026, 12, 18).Info(context.Background(), 1)
	if err != nil {
		t.Fatalf("Info() error = %v, want nil", err)
	}
	if info.SerialDays != 0 {
		t.Fatalf("Info().SerialDays = %d, want 0", info.SerialDays)
	}
}

// TestCheckinStoreErrorPropagates asserts a store read/write failure is
// surfaced unchanged (no silent "no row" that would fabricate a reset).
func TestCheckinStoreErrorPropagates(t *testing.T) {
	st := NewMemoryStore()
	sentinel := errors.New("serial read down")
	st.serialErr = sentinel

	_, err := newTestService(st, 2026, 12, 17).Checkin(context.Background(), 1)
	if !errors.Is(err, sentinel) {
		t.Fatalf("Checkin() error = %v, want sentinel", err)
	}
	if st.SignRowCount() != 0 {
		t.Fatalf("sign_log rows = %d, want 0 (no write on read failure)", st.SignRowCount())
	}
}

// TestInfoStoreErrorPropagates asserts a failed milestone read is surfaced.
func TestInfoStoreErrorPropagates(t *testing.T) {
	st := NewMemoryStore()
	sentinel := errors.New("milestone read down")
	st.milestonesErr = sentinel

	_, err := newTestService(st, 2026, 12, 17).Info(context.Background(), 1)
	if !errors.Is(err, sentinel) {
		t.Fatalf("Info() error = %v, want sentinel", err)
	}
}
