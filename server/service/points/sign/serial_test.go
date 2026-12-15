package sign

import (
	"errors"
	"testing"
)

// lookupFrom builds a RowLookup over a map of sign_date -> stored serial_days.
// Absent dates report "no row", exactly like a DB read returning nothing.
func lookupFrom(rows map[string]int) RowLookup {
	return func(date string) (int, bool) {
		sd, ok := rows[date]
		return sd, ok
	}
}

func TestPreviousDate(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "ordinary day", in: "2026-12-17", want: "2026-12-16"},
		{name: "month boundary", in: "2026-12-01", want: "2026-11-30"},
		{name: "year boundary", in: "2026-01-01", want: "2025-12-31"},
		{name: "leap year feb 29", in: "2024-02-29", want: "2024-02-28"},
		{name: "leap year mar 01", in: "2024-03-01", want: "2024-02-29"},
		{name: "non-leap year mar 01", in: "2023-03-01", want: "2023-02-28"},
		{name: "year 2028 leap feb 29", in: "2028-02-29", want: "2028-02-28"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := PreviousDate(tt.in)
			if err != nil {
				t.Fatalf("PreviousDate(%q) error = %v, want nil", tt.in, err)
			}
			if got != tt.want {
				t.Fatalf("PreviousDate(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestPreviousDateInvalid(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{name: "non-padded", in: "2026-2-3"},
		{name: "garbage", in: "not-a-date"},
		{name: "empty", in: ""},
		{name: "month out of range", in: "2026-13-01"},
		{name: "day out of range", in: "2026-02-30"},
		{name: "non-leap feb 29", in: "2023-02-29"},
		{name: "trailing junk", in: "2026-12-17x"},
		{name: "datetime shape", in: "2026-12-17 00:00:00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := PreviousDate(tt.in)
			if !errors.Is(err, ErrInvalidDate) {
				t.Fatalf("PreviousDate(%q) error = %v, want ErrInvalidDate", tt.in, err)
			}
			if got != "" {
				t.Fatalf("PreviousDate(%q) = %q, want empty on error", tt.in, got)
			}
		})
	}
}

func TestNextSerialDays(t *testing.T) {
	tests := []struct {
		name  string
		today string
		rows  map[string]int
		want  int
	}{
		{
			name:  "yesterday present continues streak",
			today: "2026-12-17",
			rows:  map[string]int{"2026-12-16": 3},
			want:  4,
		},
		{
			name:  "no yesterday resets to one",
			today: "2026-12-17",
			rows:  map[string]int{"2026-12-14": 5}, // gap: 12-15/12-16 missing
			want:  1,
		},
		{
			name:  "empty history resets to one",
			today: "2026-12-17",
			rows:  map[string]int{},
			want:  1,
		},
		{
			name:  "today row is ignored",
			today: "2026-12-17",
			rows:  map[string]int{"2026-12-17": 9, "2026-12-16": 2},
			want:  3, // only yesterday (2) + 1 is read
		},
		{
			name:  "across year boundary",
			today: "2026-01-01",
			rows:  map[string]int{"2025-12-31": 7},
			want:  8,
		},
		{
			name:  "leap day boundary",
			today: "2024-02-29",
			rows:  map[string]int{"2024-02-28": 2},
			want:  3,
		},
		{
			name:  "stored zero still becomes one",
			today: "2026-12-17",
			rows:  map[string]int{"2026-12-16": 0},
			want:  1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NextSerialDays(tt.today, lookupFrom(tt.rows))
			if err != nil {
				t.Fatalf("NextSerialDays(%q) error = %v, want nil", tt.today, err)
			}
			if got != tt.want {
				t.Fatalf("NextSerialDays(%q) = %d, want %d", tt.today, got, tt.want)
			}
		})
	}
}

func TestNextSerialDaysNilLookup(t *testing.T) {
	got, err := NextSerialDays("2026-12-17", nil)
	if err != nil {
		t.Fatalf("NextSerialDays(nil lookup) error = %v, want nil", err)
	}
	if got != 1 {
		t.Fatalf("NextSerialDays(nil lookup) = %d, want 1", got)
	}
}

func TestNextSerialDaysInvalidToday(t *testing.T) {
	_, err := NextSerialDays("2026-02-30", lookupFrom(nil))
	if !errors.Is(err, ErrInvalidDate) {
		t.Fatalf("NextSerialDays(invalid) error = %v, want ErrInvalidDate", err)
	}
}

func TestCurrentSerialDays(t *testing.T) {
	tests := []struct {
		name  string
		today string
		rows  map[string]int
		want  int
	}{
		{
			name:  "signed today uses today row",
			today: "2026-12-17",
			rows:  map[string]int{"2026-12-17": 4, "2026-12-16": 3},
			want:  4,
		},
		{
			name:  "not signed today falls back to yesterday",
			today: "2026-12-17",
			rows:  map[string]int{"2026-12-16": 4},
			want:  4,
		},
		{
			name:  "neither today nor yesterday signed",
			today: "2026-12-17",
			rows:  map[string]int{"2026-12-15": 4},
			want:  0,
		},
		{
			name:  "no rows at all",
			today: "2026-12-17",
			rows:  map[string]int{},
			want:  0,
		},
		{
			name:  "across year boundary",
			today: "2026-01-01",
			rows:  map[string]int{"2025-12-31": 5},
			want:  5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CurrentSerialDays(tt.today, lookupFrom(tt.rows))
			if err != nil {
				t.Fatalf("CurrentSerialDays(%q) error = %v, want nil", tt.today, err)
			}
			if got != tt.want {
				t.Fatalf("CurrentSerialDays(%q) = %d, want %d", tt.today, got, tt.want)
			}
		})
	}
}

func TestCurrentSerialDaysNilLookup(t *testing.T) {
	got, err := CurrentSerialDays("2026-12-17", nil)
	if err != nil {
		t.Fatalf("CurrentSerialDays(nil lookup) error = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("CurrentSerialDays(nil lookup) = %d, want 0", got)
	}
}

func TestCurrentSerialDaysInvalidToday(t *testing.T) {
	_, err := CurrentSerialDays("not-a-date", lookupFrom(nil))
	if !errors.Is(err, ErrInvalidDate) {
		t.Fatalf("CurrentSerialDays(invalid) error = %v, want ErrInvalidDate", err)
	}
}

// TestSerialStreakFlow drives the slice the way the checkin/info owner will:
// a 10-day streak ending yesterday, then a new checkin today, then the info
// view. It cross-checks NextSerialDays and CurrentSerialDays agree.
func TestSerialStreakFlow(t *testing.T) {
	rows := map[string]int{}
	for i, date := range []string{
		"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05",
		"2026-12-06", "2026-12-07", "2026-12-08", "2026-12-09", "2026-12-10",
	} {
		rows[date] = i + 1
	}

	today := "2026-12-11"
	lookup := lookupFrom(rows)

	// Before signing today: current streak is yesterday's (10).
	if got, err := CurrentSerialDays(today, lookup); err != nil || got != 10 {
		t.Fatalf("before checkin CurrentSerialDays = %d, err %v; want 10, nil", got, err)
	}
	// The new row's serial_days must be 11.
	if got, err := NextSerialDays(today, lookup); err != nil || got != 11 {
		t.Fatalf("NextSerialDays = %d, err %v; want 11, nil", got, err)
	}

	// Simulate the checkin commit: persist today's row with the computed value.
	rows[today] = 11
	lookup = lookupFrom(rows)
	if got, err := CurrentSerialDays(today, lookup); err != nil || got != 11 {
		t.Fatalf("after checkin CurrentSerialDays = %d, err %v; want 11, nil", got, err)
	}

	// A gap breaks the streak: the day after, with no today/yesterday row.
	if got, err := CurrentSerialDays("2026-12-13", lookup); err != nil || got != 0 {
		t.Fatalf("after break CurrentSerialDays = %d, err %v; want 0, nil", got, err)
	}
}
