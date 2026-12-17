package logging

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestD17 is the D17 domain acceptance entry for the open_app_log /
// open_app_quota_daily slice (docs/AGENTS.md requires a TestDxx entry per
// slice; run with `go test ./service/openapp/logging/... -run '^TestD17$'
// -count=1 -v`). It locks the card assertions from inventory.json#D17.gaps and
// 17-open.md §G7 owned by this slice:
//
//  1. open-app-quota:archive --days=2 run twice overwrites the same
//     (app_id, date) rows (idempotent), never accumulating used/rejected;
//  2. open-app-log:prune --days=0 skips (deletes nothing);
//  3. open-app-log:prune --days=-1 returns ErrInvalidDays (the command layer
//     maps a non-nil error to exit code 1).
//
// The granular TestXxx tests cover the individual rules; this entry runs the
// real Archive/Prune through the GORM adapters against SQLite, so a
// `-run '^TestD17$'` run is never empty.
func TestD17(t *testing.T) {
	ctx := context.Background()

	t.Run("G07/archive_overwrite_not_accumulate", func(t *testing.T) {
		db := openQuotaDB(t)
		ids := seedApps(t, db, 2)
		usage := newMemUsage()
		arch := NewQuotaArchiver(db, usage)

		now := time.Date(2026, 9, 22, 15, 0, 0, 0, time.UTC)
		arch.clock = func() time.Time { return now }
		arch.now = func() time.Time { return now }
		today, yesterday := ymdInt(now), ymdInt(now.Add(-24*time.Hour))

		usage.set(ids[0], today, Usage{Used: 10, Rejected: 2})
		usage.set(ids[0], yesterday, Usage{Used: 5, Rejected: 1})
		usage.set(ids[1], today, Usage{Used: 7, Rejected: 0})
		usage.set(ids[1], yesterday, Usage{Used: 3, Rejected: 1})

		for i := 0; i < 2; i++ { // archive --days=2 twice
			res, err := arch.Archive(ctx, 2)
			if err != nil {
				t.Fatalf("Archive pass %d: %v", i+1, err)
			}
			if res.Rows != 4 {
				t.Fatalf("Archive pass %d rows = %d, want 4", i+1, res.Rows)
			}
		}

		if got := countQuotaRows(t, db); got != 4 {
			t.Fatalf("rows after two archives = %d, want 4 (overwrite, not accumulate)", got)
		}
		rows := readQuotaRows(t, db)
		want := map[usageKey]Usage{
			{appID: ids[0], ymd: today}:     {Used: 10, Rejected: 2},
			{appID: ids[0], ymd: yesterday}: {Used: 5, Rejected: 1},
			{appID: ids[1], ymd: today}:     {Used: 7, Rejected: 0},
			{appID: ids[1], ymd: yesterday}: {Used: 3, Rejected: 1},
		}
		for _, r := range rows {
			w, ok := want[usageKey{appID: r.AppID, ymd: r.Date}]
			if !ok {
				t.Fatalf("unexpected row %+v", r)
			}
			if r.Used != w.Used || r.Rejected != w.Rejected {
				t.Fatalf("(app=%d,date=%d) = %d/%d, want %d/%d (idempotent overwrite)",
					r.AppID, r.Date, r.Used, r.Rejected, w.Used, w.Rejected)
			}
		}
	})

	t.Run("G07/prune_days_zero_skips_and_negative_errors", func(t *testing.T) {
		db := openLogDB(t)
		now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
		insertLog(t, db, 1, now.Add(-10*24*time.Hour))
		insertLog(t, db, 2, now.Add(-time.Hour))

		p := NewLogPruner(db)
		p.now = func() time.Time { return now }

		// --days=0: skip, delete nothing.
		res, err := p.Prune(ctx, 0)
		if err != nil {
			t.Fatalf("Prune(0) = %v, want nil", err)
		}
		if !res.Skipped || res.Deleted != 0 {
			t.Fatalf("Prune(0) = %+v, want Skipped=true Deleted=0", res)
		}
		if got := countLogRows(t, db); got != 2 {
			t.Fatalf("rows after Prune(0) = %d, want 2 (no delete)", got)
		}

		// --days=-1: non-nil error → command layer exit code 1.
		if _, err := p.Prune(ctx, -1); !errors.Is(err, ErrInvalidDays) {
			t.Fatalf("Prune(-1) err = %v, want ErrInvalidDays (exit 1)", err)
		}
		if got := countLogRows(t, db); got != 2 {
			t.Fatalf("rows after Prune(-1) = %d, want 2 (error must not delete)", got)
		}
	})
}
