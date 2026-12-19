package securityprune

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedNow is the injected clock for deterministic thresholds.
var fixedNow = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

func newTestService(store Store) *Service {
	return New(store, WithNow(func() time.Time { return fixedNow }))
}

// before formats the "Y-m-d H:i:s" datetime days days before fixedNow using the
// same epoch-second arithmetic Prune uses.
func before(days int) string {
	return fixedNow.Add(-time.Duration(days) * daySeconds * time.Second).Format(DateTimeLayout)
}

// after formats the "Y-m-d H:i:s" datetime days days after fixedNow.
func after(days int) string {
	return fixedNow.Add(time.Duration(days) * daySeconds * time.Second).Format(DateTimeLayout)
}

func TestPruneRejectsOutOfRangeDays(t *testing.T) {
	for _, days := range []int{MinDays - 1, 0, -1, MaxDays + 1} {
		t.Run("days_"+itoa(days), func(t *testing.T) {
			store := NewMemoryStore()
			store.SeedAccessAnomaly(before(200))
			store.SeedMonitorAbnormalAccess(1)
			store.SeedIPBlock(before(200), after(1), nil)
			svc := newTestService(store)

			_, err := svc.Prune(context.Background(), days, nil)
			if !errors.Is(err, ErrInvalidDays) {
				t.Fatalf("Prune(%d) err = %v, want ErrInvalidDays", days, err)
			}
			// Fail-closed: nothing may be removed on invalid input.
			if got := store.AccessAnomalyCreatedAts(); len(got) != 1 {
				t.Fatalf("access_anomaly rows after invalid prune = %d, want 1", len(got))
			}
			if got := store.MonitorAbnormalAccessStatMins(); len(got) != 1 {
				t.Fatalf("monitor_abnormal_access rows after invalid prune = %d, want 1", len(got))
			}
			if got := store.IPBlockCreatedAts(); len(got) != 1 {
				t.Fatalf("ip_block rows after invalid prune = %d, want 1", len(got))
			}
		})
	}
}

func TestPruneAnomalySameWindowAsDays(t *testing.T) {
	// anomalyDays=nil → all three tables use the same `days` window.
	store := NewMemoryStore()
	store.SeedAccessAnomaly(before(31))                                                  // older than 30d → deleted
	store.SeedAccessAnomaly(before(29))                                                  // newer than 30d → kept
	store.SeedMonitorAbnormalAccess(fixedNow.Add(-31 * daySeconds * time.Second).Unix()) // deleted
	store.SeedMonitorAbnormalAccess(fixedNow.Add(-29 * daySeconds * time.Second).Unix()) // kept
	svc := newTestService(store)

	res, err := svc.Prune(context.Background(), 30, nil)
	if err != nil {
		t.Fatalf("Prune(30, nil) err = %v", err)
	}
	if res.AccessAnomaly != 1 || res.MonitorAbnormalAccess != 1 {
		t.Fatalf("counts = access_anomaly %d / monitor_abnormal_access %d, want 1/1", res.AccessAnomaly, res.MonitorAbnormalAccess)
	}
	if got := store.AccessAnomalyCreatedAts(); len(got) != 1 || got[0] != before(29) {
		t.Fatalf("remaining access_anomaly = %v, want [%s]", got, before(29))
	}
	if got := store.MonitorAbnormalAccessStatMins(); len(got) != 1 || got[0] != fixedNow.Add(-29*daySeconds*time.Second).Unix() {
		t.Fatalf("remaining monitor_abnormal_access = %v, want the -29d row", got)
	}
}

func TestPruneAnomalyClamp(t *testing.T) {
	// anomalyDays out of [1,365] must be clamped, never becoming a future
	// threshold that empties the table (issue #606).
	cases := []struct {
		name      string
		anomaly   int
		wantClamp int
	}{
		{"zero_clamped_to_one", 0, 1},
		{"negative_clamped_to_one", -5, 1},
		{"huge_clamped_to_365", 9999, 365},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := NewMemoryStore()
			// A row exactly tc.wantClamp days old is kept (created_at < threshold
			// is strict); a row one second older is deleted.
			store.SeedAccessAnomaly(before(tc.wantClamp))
			store.SeedAccessAnomaly(before(tc.wantClamp + 1))
			svc := newTestService(store)

			res, err := svc.Prune(context.Background(), 90, intPtr(tc.anomaly))
			if err != nil {
				t.Fatalf("Prune(90, %d) err = %v", tc.anomaly, err)
			}
			if res.AccessAnomaly != 1 {
				t.Fatalf("access_anomaly deleted = %d, want 1 (clamped to %d days)", res.AccessAnomaly, tc.wantClamp)
			}
			if got := store.AccessAnomalyCreatedAts(); len(got) != 1 || got[0] != before(tc.wantClamp) {
				t.Fatalf("remaining access_anomaly = %v, want only the %d-day-old row", got, tc.wantClamp)
			}
		})
	}
}

func TestPruneIPBlockOnlyIneffectiveOldRows(t *testing.T) {
	store := NewMemoryStore()
	revoked := "2025-01-01 00:00:00"
	// Old + revoked → deleted.
	store.SeedIPBlock(before(200), after(100), &revoked)
	// Old + expired (expires_at < now) → deleted.
	store.SeedIPBlock(before(200), before(1), nil)
	// Old + still active (future expiry, not revoked) → kept (never delete an
	// active block).
	store.SeedIPBlock(before(200), after(100), nil)
	// Recent + revoked → kept (created_at >= threshold).
	store.SeedIPBlock(before(1), before(10), &revoked)
	svc := newTestService(store)

	res, err := svc.Prune(context.Background(), 90, nil)
	if err != nil {
		t.Fatalf("Prune(90, nil) err = %v", err)
	}
	if res.IPBlock != 2 {
		t.Fatalf("ip_block deleted = %d, want 2", res.IPBlock)
	}
	if got := store.IPBlockCreatedAts(); len(got) != 2 {
		t.Fatalf("remaining ip_block = %d, want 2 (active old + recent revoked)", len(got))
	}
}

func TestPruneIPBlockPermanentSentinelNotDeleted(t *testing.T) {
	// A permanent, active block (expires_at sentinel 9999-12-31 23:59:59) must
	// never be pruned even when it is far older than the window: the sentinel
	// sorts after any real datetime, so the `expires_at < now` predicate is
	// always false and the row stays active.
	store := NewMemoryStore()
	store.SeedIPBlock(before(400), "9999-12-31 23:59:59", nil)
	svc := newTestService(store)

	res, err := svc.Prune(context.Background(), 90, nil)
	if err != nil {
		t.Fatalf("Prune(90, nil) err = %v", err)
	}
	if res.IPBlock != 0 {
		t.Fatalf("ip_block deleted = %d, want 0", res.IPBlock)
	}
	if got := store.IPBlockCreatedAts(); len(got) != 1 {
		t.Fatalf("permanent active block was deleted")
	}
}

// failingStore returns a fixed error from every delete, for fail-closed tests.
type failingStore struct{ err error }

func (f failingStore) DeleteAccessAnomalyBefore(context.Context, string) (int64, error) {
	return 0, f.err
}
func (f failingStore) DeleteMonitorAbnormalAccessBefore(context.Context, int64) (int64, error) {
	return 0, f.err
}
func (f failingStore) DeleteExpiredIPBlocksBefore(context.Context, string, string) (int64, error) {
	return 0, f.err
}

func TestPruneStoreErrorPropagates(t *testing.T) {
	boom := errors.New("db down")
	svc := newTestService(failingStore{err: boom})

	_, err := svc.Prune(context.Background(), 90, nil)
	if err == nil || !errors.Is(err, boom) {
		t.Fatalf("Prune err = %v, want wrapped db down (fail-closed, no fake success)", err)
	}
}

func intPtr(v int) *int { return &v }

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
