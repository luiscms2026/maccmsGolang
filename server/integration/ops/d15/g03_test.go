package d15

import (
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/retention"
	"gorm.io/gorm"
)

// testG03RetentionReplayIdempotent is the cross-package G03 acceptance
// (cases.tsv TestD15/G03): the retention slice's ComputeBatch drives the real
// retention.GormStore over real MySQL stat_session/stat_retention. Replaying
// the same reference day twice must converge to exactly one stat_retention row
// for (cohort_date, cohort_type='visitor', interval_days) — the DELETE+INSERT
// upsert and the uk_cohort_type_interval unique key working together, never a
// conditional update.
//
// Fixture (synthetic, fully-completed days):
//   - reference day 2026-12-15, interval 1 → cohort_date 2026-12-14.
//   - visitor A (203.0.113.0/desktop) first seen on cohort day, returns on
//     2026-12-15; visitor B (198.51.100.0/desktop) first seen on cohort day
//     only. cohort_size=2, returned=1, rate=round(1/2,4)=0.5.
func testG03RetentionReplayIdempotent(t *testing.T) {
	db := openMySQL(t).db
	ctx := t.Context()

	seedRetentionSessions(t, db)

	svc := retention.New(retention.NewGormStore(db))

	first, err := svc.ComputeBatch(ctx, 1, "2026-12-15")
	if err != nil {
		t.Fatalf("first ComputeBatch: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("first ComputeBatch cells = %d, want 1", len(first))
	}
	if first[0].CohortDate != "2026-12-14" || first[0].IntervalDays != 1 || first[0].CohortType != retention.CohortTypeVisitor {
		t.Fatalf("first cell = %+v, want cohort 2026-12-14 visitor interval 1", first[0])
	}
	if first[0].CohortSize != 2 || first[0].ReturnedCount != 1 {
		t.Fatalf("first cell cohort=%d returned=%d, want 2/1", first[0].CohortSize, first[0].ReturnedCount)
	}
	if first[0].RetentionRate != 0.5 {
		t.Fatalf("first cell rate = %v, want 0.5", first[0].RetentionRate)
	}

	// Replay: same reference day → DELETE+INSERT converges to one row with the
	// same stable counts, not a second row.
	second, err := svc.ComputeBatch(ctx, 1, "2026-12-15")
	if err != nil {
		t.Fatalf("second ComputeBatch: %v", err)
	}
	if len(second) != 1 || second[0].CohortSize != 2 || second[0].ReturnedCount != 1 || second[0].RetentionRate != 0.5 {
		t.Fatalf("second cell = %+v, want cohort 2/1 rate 0.5 (replay stable)", second)
	}

	var rows int64
	if err := db.Table("stat_retention").Count(&rows).Error; err != nil {
		t.Fatalf("count stat_retention: %v", err)
	}
	if rows != 1 {
		t.Fatalf("stat_retention rows after replay = %d, want exactly 1 (DELETE+INSERT idempotent)", rows)
	}

	var cohortSize, returned int
	var cohortDate, cohortType string
	var interval int
	if err := db.Raw(
		`SELECT cohort_date, cohort_type, interval_days, cohort_size, returned_count FROM stat_retention`,
	).Row().Scan(&cohortDate, &cohortType, &interval, &cohortSize, &returned); err != nil {
		t.Fatalf("read stat_retention row: %v", err)
	}
	if cohortDate != "2026-12-14" || cohortType != retention.CohortTypeVisitor || interval != 1 {
		t.Fatalf("persisted key = (%q,%q,%d), want (2026-12-14,visitor,1)", cohortDate, cohortType, interval)
	}
	if cohortSize != 2 || returned != 1 {
		t.Fatalf("persisted counts = %d/%d, want 2/1", cohortSize, returned)
	}
}

// seedRetentionSessions inserts the synthetic stat_session fixture for the
// cohort/return windows of G03.
func seedRetentionSessions(t *testing.T, db *gorm.DB) {
	t.Helper()
	rows := []struct{ sessionID, ip, device, startedAt string }{
		{"a0000000000000000000000000001", "203.0.113.0", "desktop", "2026-12-14 08:00:00"},
		{"a0000000000000000000000000002", "203.0.113.0", "desktop", "2026-12-15 09:00:00"},
		{"b0000000000000000000000000001", "198.51.100.0", "desktop", "2026-12-14 10:00:00"},
	}
	for _, r := range rows {
		if err := db.Exec(
			`INSERT INTO stat_session (session_id, first_source, device_category, ip_truncated, started_at, ended_at) VALUES (?, 'direct', ?, ?, ?, ?)`,
			r.sessionID, r.device, r.ip, r.startedAt, r.startedAt,
		).Error; err != nil {
			t.Fatalf("seed session %s: %v", r.sessionID, err)
		}
	}
}
