package customschedule

import (
	"testing"
	"time"
)

// The expected values below are hand-written fixed instants transcribed from
// v11 tests/Unit/Schedule/CustomScheduleNextRunCalculatorTest.php (real
// calendar dates, independently verified: 2026-09-24 is Thursday dow=4). They
// are not produced by calling the function under test. Weekday mapping is
// 0=Sunday … 6=Saturday, identical in PHP date('w') and Go time.Weekday().
func TestNextRunAtInterval(t *testing.T) {
	now := time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC)
	got, err := NextRunAt(ScheduleTypeInterval, 3600, "", "", now)
	if err != nil {
		t.Fatalf("NextRunAt(interval) error = %v", err)
	}
	want := time.Date(2026, 9, 24, 11, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("NextRunAt(interval) = %v, want %v", got, want)
	}
}

func TestNextRunAtIntervalCrossDay(t *testing.T) {
	now := time.Date(2026, 9, 24, 23, 30, 0, 0, time.UTC)
	got, err := NextRunAt(ScheduleTypeInterval, 3600, "", "", now)
	if err != nil {
		t.Fatalf("NextRunAt(interval cross-day) error = %v", err)
	}
	want := time.Date(2026, 9, 25, 0, 30, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("NextRunAt(interval cross-day) = %v, want %v", got, want)
	}
}

func TestNextRunAtWeeklyHourlySkipsCurrentHour(t *testing.T) {
	// Thursday 14:35 already inside hours=14 window but past the hour; only
	// Thursday matches, so the next hit is next Thursday 14:00.
	now := time.Date(2026, 9, 24, 14, 35, 0, 0, time.UTC)
	got, err := NextRunAt(ScheduleTypeWeeklyHourly, 0, "4", "14", now)
	if err != nil {
		t.Fatalf("NextRunAt(weekly_hourly) error = %v", err)
	}
	want := time.Date(2026, 10, 1, 14, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("NextRunAt(weekly_hourly) = %v, want %v", got, want)
	}
}

func TestNextRunAtWeeklyHourlyCrossWeekBoundary(t *testing.T) {
	// Saturday 23:30; weeks=0,6 (Sun+Sat), hours=23. This Saturday's 23:00 has
	// passed, so the nearest hit is tomorrow (Sunday) 23:00.
	now := time.Date(2026, 9, 26, 23, 30, 0, 0, time.UTC)
	got, err := NextRunAt(ScheduleTypeWeeklyHourly, 0, "0,6", "23", now)
	if err != nil {
		t.Fatalf("NextRunAt(weekly_hourly boundary) error = %v", err)
	}
	want := time.Date(2026, 9, 27, 23, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("NextRunAt(weekly_hourly boundary) = %v, want %v", got, want)
	}
}

func TestNextRunAtWeeklyHourlySingleElement(t *testing.T) {
	// Monday 08:00; weeks=2 (Tue only), hours=09.
	now := time.Date(2026, 9, 21, 8, 0, 0, 0, time.UTC)
	got, err := NextRunAt(ScheduleTypeWeeklyHourly, 0, "2", "09", now)
	if err != nil {
		t.Fatalf("NextRunAt(weekly_hourly single) error = %v", err)
	}
	want := time.Date(2026, 9, 22, 9, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("NextRunAt(weekly_hourly single) = %v, want %v", got, want)
	}
}

func TestNextRunAtWeeklyHourlySameDayEarliest(t *testing.T) {
	// Thursday 07:00, hours=08,20 → same-day 08:00 (not 20:00).
	now := time.Date(2026, 9, 24, 7, 0, 0, 0, time.UTC)
	got, err := NextRunAt(ScheduleTypeWeeklyHourly, 0, "4", "08,20", now)
	if err != nil {
		t.Fatalf("NextRunAt(weekly_hourly earliest) error = %v", err)
	}
	want := time.Date(2026, 9, 24, 8, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("NextRunAt(weekly_hourly earliest) = %v, want %v", got, want)
	}
}

func TestNextRunAtWeeklyHourlySameDayLater(t *testing.T) {
	// Thursday 10:00, hours=08,20 → 08:00 passed, pick 20:00.
	now := time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC)
	got, err := NextRunAt(ScheduleTypeWeeklyHourly, 0, "4", "08,20", now)
	if err != nil {
		t.Fatalf("NextRunAt(weekly_hourly later) error = %v", err)
	}
	want := time.Date(2026, 9, 24, 20, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("NextRunAt(weekly_hourly later) = %v, want %v", got, want)
	}
}

func TestNextRunAtUnknownType(t *testing.T) {
	if _, err := NextRunAt("not_a_real_type", 0, "", "", time.Now()); err == nil {
		t.Fatal("NextRunAt(unknown type) = nil error, want error")
	}
}

// issue #767: interval + weeks.
func TestNextRunAtIntervalWithWeeks(t *testing.T) {
	cases := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{
			name: "monday 10:00 → monday 11:00",
			now:  time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC),
			want: time.Date(2026, 10, 5, 11, 0, 0, 0, time.UTC),
		},
		{
			name: "monday 23:30 skips tuesday → wednesday 00:00",
			now:  time.Date(2026, 10, 5, 23, 30, 0, 0, time.UTC),
			want: time.Date(2026, 10, 7, 0, 0, 0, 0, time.UTC),
		},
		{
			name: "wednesday 23:30 → next monday 00:00",
			now:  time.Date(2026, 10, 7, 23, 30, 0, 0, time.UTC),
			want: time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := NextRunAt(ScheduleTypeInterval, 3600, "1,3", "", c.now)
			if err != nil {
				t.Fatalf("NextRunAt(interval+weeks) error = %v", err)
			}
			if !got.Equal(c.want) {
				t.Fatalf("NextRunAt(interval+weeks) = %v, want %v", got, c.want)
			}
		})
	}
}

func TestNextRunAtIntervalNoWeeks(t *testing.T) {
	now := time.Date(2026, 10, 5, 23, 30, 0, 0, time.UTC)
	got, err := NextRunAt(ScheduleTypeInterval, 3600, "", "", now)
	if err != nil {
		t.Fatalf("NextRunAt(interval no weeks) error = %v", err)
	}
	want := time.Date(2026, 10, 6, 0, 30, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("NextRunAt(interval no weeks) = %v, want %v", got, want)
	}
}

func TestFirstDueFrom(t *testing.T) {
	cases := []struct {
		name  string
		weeks string
		ts    time.Time
		want  time.Time
	}{
		{
			name:  "today matches returns same instant",
			weeks: "1,3",
			ts:    time.Date(2026, 10, 5, 15, 20, 0, 0, time.UTC),
			want:  time.Date(2026, 10, 5, 15, 20, 0, 0, time.UTC),
		},
		{
			name:  "tuesday not matched → wednesday 00:00",
			weeks: "1,3",
			ts:    time.Date(2026, 10, 6, 15, 20, 0, 0, time.UTC),
			want:  time.Date(2026, 10, 7, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "sunday only → next sunday 00:00",
			weeks: "0",
			ts:    time.Date(2026, 10, 5, 15, 20, 0, 0, time.UTC),
			want:  time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "empty weeks returns unchanged",
			weeks: "",
			ts:    time.Date(2026, 10, 5, 15, 20, 0, 0, time.UTC),
			want:  time.Date(2026, 10, 5, 15, 20, 0, 0, time.UTC),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FirstDueFrom(c.weeks, c.ts); !got.Equal(c.want) {
				t.Fatalf("FirstDueFrom(%q, %v) = %v, want %v", c.weeks, c.ts, got, c.want)
			}
		})
	}
}
