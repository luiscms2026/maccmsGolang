package statrolluphour

import (
	"context"
	"testing"
	"time"
)

// TestD15 is the domain-15 entry for this slice. It groups the v11
// stat:rollup-hour acceptance under a stable sub-test name so
// `go test -run '^TestD15$'` selects the cases instead of silently matching
// zero tests. stat:rollup-hour is a cron command (commands.tsv:56), not an
// HTTP route, so it has no trace.tsv V id; the observable contract it pins is
// the v11 StatRollupService::rollupHour idempotency (15-ops.md §B「统计回滚
// StatRollupService 同理」DELETE+INSERT in one transaction) plus the
// fail-closed negative: a malformed --at must surface an error (exit 1), never
// a silent no-op or fake success.
func TestD15(t *testing.T) {
	t.Run("rollup_hour_replay_idempotent", func(t *testing.T) {
		m := NewMemoryStore()
		seedRollupFixtures(m)
		svc := New(m, WithClock(func() time.Time {
			return time.Date(2026, 9, 20, 14, 0, 0, 0, time.Local)
		}))
		for i := 0; i < 2; i++ {
			if _, err := svc.RollupHour(context.Background(), "2026-09-20 13:00"); err != nil {
				t.Fatalf("RollupHour pass %d: %v", i+1, err)
			}
		}
		if m.HourBucketCount() != 1 {
			t.Fatalf("hour buckets = %d, want exactly 1 after replay", m.HourBucketCount())
		}
		if dims := m.HourDimsAt("2026-09-20 13:00:00"); len(dims) != 3 {
			t.Fatalf("dim rows after replay = %d, want 3", len(dims))
		}
	})

	t.Run("rollup_hour_invalid_at_fails_closed", func(t *testing.T) {
		h := NewHandler(NewMemoryStore())
		if _, err := h.Run(context.Background(), "not-a-time"); err != ErrInvalidReference {
			t.Fatalf("Run(invalid --at) err = %v, want ErrInvalidReference", err)
		}
	})
}
