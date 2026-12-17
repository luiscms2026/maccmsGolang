package d15

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/alert"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/ipblock"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
	"gorm.io/gorm"
)

// testG05ValkeyUpBlocksAndSums is the positive contrast for G05: with a real
// Valkey reachable, the same three slices behave normally — the metrics service
// reads back what it wrote, and an active block makes IsBlocked report a hit.
func testG05ValkeyUpBlocksAndSums(t *testing.T) {
	db := openMySQL(t).db
	rdb := openValkey(t)
	ctx := t.Context()

	// Fixed clock keeps write and read on the same minute bucket.
	fixed := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	msvc := metrics.NewMetricsService(rdb, metrics.WithClock(func() time.Time { return fixed }))
	msvc.IncrementCounter(metrics.MetricHTTPError, "", 3)

	sum, err := msvc.SumRecentMinutes(ctx, metrics.MetricHTTPError, "", 1)
	if err != nil {
		t.Fatalf("SumRecentMinutes (Valkey up) error = %v, want nil", err)
	}
	// The dedicated Valkey DB is flushed at open, and IncrementCounter is the
	// only writer to this minute bucket, so the read-back is exactly 3.
	if sum.Count != 3 {
		t.Fatalf("SumRecentMinutes count = %d, want exactly 3", sum.Count)
	}
	if sum.Sum != 0 {
		t.Fatalf("SumRecentMinutes sum = %v, want 0 (counter has no sum field)", sum.Sum)
	}

	// An active block, activated through the real service (DB row + Valkey
	// entry), is reported blocked.
	store := ipblock.NewGormStore(db)
	svc := ipblock.New(rdb, store, ipblock.WithClock(func() time.Time { return fixed }))
	row, err := svc.Create(ctx, ipblock.CreateRequest{
		IPOrCIDR:  "203.0.113.9",
		Reason:    "synthetic",
		Source:    ipblock.SourceAuto,
		Permanent: true,
	})
	if err != nil {
		t.Fatalf("ipblock Create: %v", err)
	}
	if row == nil || row.ID == 0 {
		t.Fatalf("ipblock Create returned no row: %+v", row)
	}

	hit := svc.IsBlocked(ctx, "203.0.113.9", nil)
	if hit == nil {
		t.Fatal("IsBlocked(Valkey up, active block) = nil, want a non-nil hit")
	}
	if hit.ID != row.ID {
		t.Fatalf("IsBlocked hit id = %d, want %d", hit.ID, row.ID)
	}

	// A different IP is not blocked.
	if h := svc.IsBlocked(ctx, "198.51.100.7", nil); h != nil {
		t.Fatalf("IsBlocked(different ip) = %+v, want nil", h)
	}
}

// testG05ValkeyDownSkipsAndFailsOpen is the G05 fault injection: with the three
// slices pointing at a dead Valkey (a genuine connection failure) but a real
// MySQL holding an enabled alert rule and an active ip_block row, the failure
// must not be amplified:
//
//   - metrics.MetricsService.SumRecentMinutes returns ErrMetricsUnavailable
//     (never "read zero");
//   - alert.AlertEvaluateService.EvaluateAll skips the round (Skipped ≥ 1,
//     Errored == 0 — the command's exit-0 semantics), no state change;
//   - ipblock.IpBlockService.IsBlocked fails open (nil) despite the active DB
//     row — Valkey is the only decision source, never the database.
func testG05ValkeyDownSkipsAndFailsOpen(t *testing.T) {
	db := openMySQL(t).db
	ctx := t.Context()

	dead := deadValkey(t)

	// Seed an enabled metric rule so EvaluateAll has exactly one rule to
	// evaluate (and must skip it, not error on it).
	seedEnabledMetricRule(t, db)

	// Seed an active permanent ip_block row directly: the DB is the audit
	// record, but the decision must not consult it when Valkey is down.
	if err := db.Exec(
		`INSERT INTO ip_block (ip_or_cidr, reason, source, created_by, expires_at, created_at) VALUES (?, 'synthetic', 'auto', 'system', ?, ?)`,
		"203.0.113.9", ipblock.PermanentExpiresAt, "2026-12-15 10:00:00",
	).Error; err != nil {
		t.Fatalf("seed ip_block row: %v", err)
	}

	// 1. MetricsService: SumRecentMinutes surfaces ErrMetricsUnavailable.
	msvc := metrics.NewMetricsService(dead)
	if _, err := msvc.SumRecentMinutes(ctx, metrics.MetricHTTPError, "", 1); !errors.Is(err, metrics.ErrMetricsUnavailable) {
		t.Fatalf("SumRecentMinutes (Valkey down) error = %v, want ErrMetricsUnavailable", err)
	}

	// 2. AlertEvaluateService: EvaluateAll skips the round, never errors.
	eval := alert.NewEvaluateService(alert.NewGormStore(db), msvc, nil)
	stat := eval.EvaluateAll(ctx, alert.SourceMetric)
	if stat.Errored != 0 {
		t.Fatalf("EvaluateAll errored = %d, want 0 (Valkey down must skip, not error)", stat.Errored)
	}
	if stat.Skipped < 1 {
		t.Fatalf("EvaluateAll skipped = %d, want >= 1 (the enabled rule must be skipped this round)", stat.Skipped)
	}
	if stat.Triggered != 0 || stat.Recovered != 0 {
		t.Fatalf("EvaluateAll triggered/recovered = %d/%d, want 0/0 (no state change on Valkey down)", stat.Triggered, stat.Recovered)
	}

	// 3. IpBlockService: IsBlocked fails open (nil) despite the active DB row.
	ipsvc := ipblock.New(dead, ipblock.NewGormStore(db))
	if hit := ipsvc.IsBlocked(ctx, "203.0.113.9", nil); hit != nil {
		t.Fatalf("IsBlocked (Valkey down, active DB row) = %+v, want nil (fail-open)", hit)
	}
}

// seedEnabledMetricRule inserts one enabled source=metric rule via the real
// alert GormStore, so EvaluateAll's ListEnabledRules returns it.
func seedEnabledMetricRule(t *testing.T, db *gorm.DB) {
	t.Helper()
	store := alert.NewGormStore(db)
	rule := alert.AlertRule{
		Name:           "synthetic-http-error",
		Enabled:        1,
		Source:         alert.SourceMetric,
		Metric:         metrics.MetricHTTPError,
		Tag:            "",
		Aggregate:      "count",
		WindowMinutes:  5,
		Comparator:     alert.ComparatorGte,
		Threshold:      1,
		ForMinutes:     0,
		Severity:       2,
		SilenceMinutes: 30,
		RecoverMinutes: 3,
		Channels:       "",
		ChannelTarget:  "",
		DetectMode:     "threshold",
		DetectParam:    "",
	}
	if _, err := store.CreateRule(context.Background(), &rule); err != nil {
		t.Fatalf("seed alert rule: %v", err)
	}
}
