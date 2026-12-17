package logging

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestArchiveOverwriteNotAccumulate is the core G07 assertion: archive the same
// window twice and the (app_id, date) rows are overwritten, never accumulated;
// a third pass with a grown snapshot overwrites the previous value (not adds to
// it).
func TestArchiveOverwriteNotAccumulate(t *testing.T) {
	db := openQuotaDB(t)
	ids := seedApps(t, db, 2) // app ids [1, 2]
	usage := newMemUsage()
	arch := NewQuotaArchiver(db, usage)

	now := time.Date(2026, 9, 22, 15, 0, 0, 0, time.UTC)
	arch.clock = func() time.Time { return now }
	arch.now = func() time.Time { return now }

	today := ymdInt(now)
	yesterday := ymdInt(now.Add(-24 * time.Hour))

	// Pass 1: snapshot app1 {today: 10/2, yesterday: 5/1}, app2 {today: 7/0,
	// yesterday: 3/1}.
	usage.set(ids[0], today, Usage{Used: 10, Rejected: 2})
	usage.set(ids[0], yesterday, Usage{Used: 5, Rejected: 1})
	usage.set(ids[1], today, Usage{Used: 7, Rejected: 0})
	usage.set(ids[1], yesterday, Usage{Used: 3, Rejected: 1})

	res1, err := arch.Archive(context.Background(), 2)
	if err != nil {
		t.Fatalf("Archive pass 1: %v", err)
	}
	if res1.Days != 2 || res1.Apps != 2 || res1.Rows != 4 {
		t.Fatalf("Archive pass 1 result = %+v, want days=2 apps=2 rows=4", res1)
	}

	// Pass 2: identical snapshot — idempotent, values unchanged (not doubled).
	res2, err := arch.Archive(context.Background(), 2)
	if err != nil {
		t.Fatalf("Archive pass 2: %v", err)
	}
	if res2.Rows != 4 {
		t.Fatalf("Archive pass 2 rows = %d, want 4", res2.Rows)
	}
	if got := countQuotaRows(t, db); got != 4 {
		t.Fatalf("rows after two passes = %d, want 4 (overwrite, not accumulate)", got)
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
			t.Fatalf("row (app=%d,date=%d) = used %d rejected %d, want used %d rejected %d (overwrite, not accumulate)",
				r.AppID, r.Date, r.Used, r.Rejected, w.Used, w.Rejected)
		}
	}

	// Pass 3: the Valkey counter grew (e.g. "today" still accruing) — the next
	// archive overwrites with the newer snapshot, not the sum.
	usage.set(ids[0], today, Usage{Used: 11, Rejected: 3})
	if _, err := arch.Archive(context.Background(), 2); err != nil {
		t.Fatalf("Archive pass 3: %v", err)
	}
	rows = readQuotaRows(t, db)
	if got := countQuotaRows(t, db); got != 4 {
		t.Fatalf("rows after pass 3 = %d, want 4 (still one row per app/day)", got)
	}
	for _, r := range rows {
		if r.AppID == ids[0] && r.Date == today {
			if r.Used != 11 || r.Rejected != 3 {
				t.Fatalf("grown snapshot not overwritten: used=%d rejected=%d, want 11/3", r.Used, r.Rejected)
			}
		}
	}
}

// TestArchiveYmdWindow locks the Ymd integer derivation: with days=2 the
// archive writes today and yesterday as YYYYMMDD integers (not DATE).
func TestArchiveYmdWindow(t *testing.T) {
	db := openQuotaDB(t)
	seedApps(t, db, 1)
	usage := newMemUsage()
	arch := NewQuotaArchiver(db, usage)

	// 23:30 on a day whose local calendar is 2026-09-22 (the Ymd uses the
	// clock's calendar date components, matching v11 date('Ymd')).
	now := time.Date(2026, 9, 22, 23, 30, 0, 0, time.UTC)
	arch.clock = func() time.Time { return now }
	arch.now = func() time.Time { return now }

	if _, err := arch.Archive(context.Background(), 2); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	rows := readQuotaRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].Date != 20260921 || rows[1].Date != 20260922 {
		t.Fatalf("dates = [%d, %d], want [20260921, 20260922] (yesterday then today)",
			rows[0].Date, rows[1].Date)
	}
}

// TestArchiveDaysValidation locks the [1,31] bound (days<=0 would archive
// nothing and silently "succeed" — v11 rejects it).
func TestArchiveDaysValidation(t *testing.T) {
	db := openQuotaDB(t)
	arch := NewQuotaArchiver(db, newMemUsage())
	for _, days := range []int{0, -1, 32, 100} {
		if _, err := arch.Archive(context.Background(), days); !errors.Is(err, ErrInvalidDays) {
			t.Fatalf("Archive(days=%d) err = %v, want ErrInvalidDays", days, err)
		}
	}
}

// TestArchiveEmptyAppList locks the no-app path: zero apps → zero rows, no
// error.
func TestArchiveEmptyAppList(t *testing.T) {
	db := openQuotaDB(t) // open_app created but empty
	arch := NewQuotaArchiver(db, newMemUsage())
	res, err := arch.Archive(context.Background(), 2)
	if err != nil {
		t.Fatalf("Archive(empty apps) = %v, want nil", err)
	}
	if res.Apps != 0 || res.Rows != 0 {
		t.Fatalf("Archive(empty apps) = %+v, want apps=0 rows=0", res)
	}
	if got := countQuotaRows(t, db); got != 0 {
		t.Fatalf("rows = %d, want 0", got)
	}
}

// TestArchiveUsageErrorPropagates locks the fail-closed path: a Valkey read
// failure surfaces (never silently writes zero).
func TestArchiveUsageErrorPropagates(t *testing.T) {
	db := openQuotaDB(t)
	seedApps(t, db, 1)
	usage := newMemUsage()
	usage.err = errors.New("valkey down")
	arch := NewQuotaArchiver(db, usage)
	if _, err := arch.Archive(context.Background(), 2); err == nil {
		t.Fatal("Archive = nil, want usage error surfaced")
	}
}

// TestArchiveMissingDependency locks the wiring precondition.
func TestArchiveMissingDependency(t *testing.T) {
	if _, err := NewQuotaArchiver(nil, newMemUsage()).Archive(context.Background(), 2); !errors.Is(err, errMissingDependency) {
		t.Fatalf("Archive(nil db) err = %v, want errMissingDependency", err)
	}
	if _, err := NewQuotaArchiver(openQuotaDB(t), nil).Archive(context.Background(), 2); !errors.Is(err, errMissingDependency) {
		t.Fatalf("Archive(nil usage) err = %v, want errMissingDependency", err)
	}
}
