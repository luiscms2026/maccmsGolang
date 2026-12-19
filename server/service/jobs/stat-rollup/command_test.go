package statrollup

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestParseArgs locks the --granularity / --at option parser (the v11 CLI
// form `stat:rollup --granularity=hour|day [--at=]`). --granularity is a
// required enum: a missing or invalid value is a fail-closed parse error.
func TestParseArgs(t *testing.T) {
	t.Run("hour", func(t *testing.T) {
		a, err := ParseArgs([]string{"--granularity=hour"})
		if err != nil || a.Granularity != GranularityHour || a.At != "" {
			t.Fatalf("ParseArgs(hour) = %+v/%v, want hour/\"\"/nil", a, err)
		}
	})
	t.Run("day", func(t *testing.T) {
		a, err := ParseArgs([]string{"--granularity=day"})
		if err != nil || a.Granularity != GranularityDay {
			t.Fatalf("ParseArgs(day) = %+v/%v, want day/nil", a, err)
		}
	})
	t.Run("with_at", func(t *testing.T) {
		a, err := ParseArgs([]string{"--granularity=hour", "--at=2026-09-20 13:00"})
		if err != nil || a.Granularity != GranularityHour || a.At != "2026-09-20 13:00" {
			t.Fatalf("ParseArgs(with at) = %+v/%v", a, err)
		}
	})
	t.Run("missing_granularity", func(t *testing.T) {
		if _, err := ParseArgs(nil); !errors.Is(err, ErrInvalidGranularity) {
			t.Fatalf("ParseArgs(nil) err = %v, want ErrInvalidGranularity", err)
		}
	})
	t.Run("invalid_granularity", func(t *testing.T) {
		if _, err := ParseArgs([]string{"--granularity=week"}); !errors.Is(err, ErrInvalidGranularity) {
			t.Fatalf("ParseArgs(week) err = %v, want ErrInvalidGranularity", err)
		}
	})
	t.Run("bare_granularity_missing_value", func(t *testing.T) {
		if _, err := ParseArgs([]string{"--granularity"}); err == nil {
			t.Fatal("ParseArgs(--granularity) err = nil, want missing-value error")
		}
	})
	t.Run("at_bare_means_omitted", func(t *testing.T) {
		a, err := ParseArgs([]string{"--granularity=day", "--at"})
		if err != nil || a.At != "" {
			t.Fatalf("ParseArgs(--at) = %+v/%v, want At=\"\"", a, err)
		}
	})
	t.Run("unknown_arg", func(t *testing.T) {
		if _, err := ParseArgs([]string{"--granularity=hour", "--bogus"}); err == nil {
			t.Fatal("ParseArgs(--bogus) err = nil, want unknown-argument error")
		}
	})
}

// TestRunHourAndDay renders the v11 summary line for both granularities through
// the real Handler + Service over a MemoryStore.
func TestRunHourAndDay(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("sA", "v1", "2026-09-20 13:05:00")
	store.SeedPV("sA", "2026-09-20 13:06:00")
	store.SeedPV("sA", "2026-09-20 13:06:30")
	store.SeedEvent("vod_play_start", "2026-09-20 13:07:00")

	h := NewHandler(store, WithClock(fixedNow))

	out, err := h.Run(ctx, GranularityHour, "2026-09-20 13:00")
	if err != nil {
		t.Fatalf("Run(hour): %v", err)
	}
	wantHour := "已计算 hour 聚合（bucket=2026-09-20 13:00:00）：pv=2 uv=1 session=1 bounce=0 events=1"
	if out != wantHour {
		t.Fatalf("Run(hour) = %q, want %q", out, wantHour)
	}

	out, err = h.Run(ctx, GranularityDay, "2026-09-20")
	if err != nil {
		t.Fatalf("Run(day): %v", err)
	}
	wantDay := "已计算 day 聚合（bucket=2026-09-20）：pv=2 uv=1 session=1 bounce=0 events=1"
	if out != wantDay {
		t.Fatalf("Run(day) = %q, want %q", out, wantDay)
	}
	if store.HourCount() != 1 || store.DayCount() != 1 {
		t.Fatalf("hours=%d days=%d, want 1/1", store.HourCount(), store.DayCount())
	}
}

// TestRunInvalidGranularityFailsClosed locks that an invalid granularity makes
// Run fail closed without writing anything.
func TestRunInvalidGranularityFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession("sA", "v1", "2026-09-20 09:05:00")
	store.SeedPV("sA", "2026-09-20 09:06:00")

	h := NewHandler(store, WithClock(fixedNow))
	out, err := h.Run(context.Background(), "week", "")
	if !errors.Is(err, ErrInvalidGranularity) {
		t.Fatalf("Run(week) err = %v, want ErrInvalidGranularity", err)
	}
	if out != "" {
		t.Fatalf("Run(week) output = %q, want empty", out)
	}
	if store.HourCount() != 0 || store.DayCount() != 0 {
		t.Fatalf("after invalid granularity: hours=%d days=%d, want 0/0", store.HourCount(), store.DayCount())
	}
}

// TestRunInvalidAtFailsClosed locks that an invalid --at surfaces a non-nil
// error and writes nothing.
func TestRunInvalidAtFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession("sA", "v1", "2026-09-20 09:05:00")
	store.SeedPV("sA", "2026-09-20 09:06:00")

	h := NewHandler(store, WithClock(fixedNow))
	out, err := h.Run(context.Background(), GranularityDay, "2026/09/20")
	if !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("Run(invalid at) err = %v, want ErrInvalidAt", err)
	}
	if out != "" {
		t.Fatalf("Run(invalid at) output = %q, want empty", out)
	}
	if store.DayCount() != 0 {
		t.Fatalf("stat_day rows after invalid at = %d, want 0", store.DayCount())
	}
}

// TestRunStoreErrorPropagates locks that a store failure surfaces verbatim.
func TestRunStoreErrorPropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	h := NewHandler(&errorStore{err: boom}, WithClock(fixedNow))
	if out, err := h.Run(context.Background(), GranularityHour, "2026-09-20 13:00"); !errors.Is(err, boom) {
		t.Fatalf("Run(store error) = (%q, %v), want the raw error", out, err)
	}
}

// TestRunMissingDependencyFailsClosed locks the wiring precondition: a nil
// store is a fail-closed error, never a panic and never a fake success.
func TestRunMissingDependencyFailsClosed(t *testing.T) {
	h := NewHandler(nil)
	if out, err := h.Run(context.Background(), GranularityHour, "2026-09-20 13:00"); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("Run(nil store) = (%q, %v), want ErrStoreNotWired", out, err)
	}
}

// TestRenderOutput locks the exact v11 summary line rendering.
func TestRenderOutput(t *testing.T) {
	m := Metrics{PvCount: 4, UvCount: 2, SessionCount: 3, BounceSessionCount: 2, EventCounts: map[string]int{"a": 1, "b": 1}}
	want := "已计算 hour 聚合（bucket=2026-09-20 13:00:00）：pv=4 uv=2 session=3 bounce=2 events=2"
	if got := renderOutput("hour", "2026-09-20 13:00:00", m); got != want {
		t.Fatalf("renderOutput = %q, want %q", got, want)
	}
}

// TestRunRerunIdempotent locks the command-level replay: the same command run
// twice converges to one row with stable output.
func TestRunRerunIdempotent(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession("sA", "v1", "2026-09-20 09:05:00")
	store.SeedPV("sA", "2026-09-20 09:06:00")

	h := NewHandler(store, WithClock(fixedNow))
	first, err := h.Run(context.Background(), GranularityHour, "2026-09-20 09:00")
	if err != nil {
		t.Fatalf("first Run: %v", err)
	}
	second, err := h.Run(context.Background(), GranularityHour, "2026-09-20 09:00")
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if first != second {
		t.Fatalf("replay output drifted:\nfirst =%q\nsecond=%q", first, second)
	}
	if store.HourCount() != 1 {
		t.Fatalf("stat_hour rows = %d, want 1", store.HourCount())
	}
	if !strings.HasPrefix(first, "已计算 hour 聚合（bucket=2026-09-20 09:00:00）") {
		t.Fatalf("output = %q, want the summary prefix", first)
	}
}
