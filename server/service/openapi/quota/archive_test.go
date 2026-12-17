package quota

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openQuotaDB opens a temp-file SQLite database with the open_app_quota_daily
// table (mirroring the logging package's archive writer shape: UK (app_id, date),
// date is the Ymd integer, used/rejected default 0).
func openQuotaDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "quota.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	if err := db.Exec(`
		CREATE TABLE open_app_quota_daily (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			app_id     INTEGER NOT NULL,
			date       INTEGER NOT NULL,
			used       INTEGER NOT NULL DEFAULT 0,
			rejected   INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME,
			updated_at DATETIME,
			UNIQUE (app_id, date)
		)
	`).Error; err != nil {
		t.Fatalf("create open_app_quota_daily: %v", err)
	}
	return db
}

func TestGORMArchiveReaderFind(t *testing.T) {
	ctx := context.Background()
	db := openQuotaDB(t)
	r := NewGORMArchiveReader(db)

	// Seed one archived row.
	if err := db.Exec(`INSERT INTO open_app_quota_daily (app_id, date, used, rejected) VALUES (?, ?, ?, ?)`,
		uint64(42), 20260919, 5, 2).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Found: exact snapshot with the Ymd date.
	snap, found, err := r.Find(ctx, 42, 20260919)
	if err != nil || !found {
		t.Fatalf("Find(42, 20260919) = %+v, %v, %v; want found", snap, found, err)
	}
	if snap.Date != "20260919" || snap.Used != 5 || snap.Rejected != 2 {
		t.Fatalf("Find = %+v, want date=20260919 used=5 rejected=2", snap)
	}

	// Missing (same app, different day; and different app): found=false, nil error.
	for _, ymd := range []int{20260920, 20260918} {
		if _, found, err := r.Find(ctx, 42, ymd); err != nil || found {
			t.Fatalf("Find(42, %d) = found=%v err=%v, want not-found nil", ymd, found, err)
		}
	}
	if _, found, err := r.Find(ctx, 7, 20260919); err != nil || found {
		t.Fatalf("Find(7, 20260919) = found=%v err=%v, want not-found nil", found, err)
	}
}

// TestGORMArchiveReaderErrorPropagates verifies a DB failure surfaces unchanged
// rather than being masked as a "not found" fallback.
func TestGORMArchiveReaderErrorPropagates(t *testing.T) {
	ctx := context.Background()
	db := openQuotaDB(t)
	r := NewGORMArchiveReader(db)

	// Drop the table: every subsequent Find must error, not report not-found.
	if err := db.Exec(`DROP TABLE open_app_quota_daily`).Error; err != nil {
		t.Fatalf("drop: %v", err)
	}
	_, _, err := r.Find(ctx, 42, 20260919)
	if err == nil {
		t.Fatal("Find after table drop = nil error, want a propagated DB error")
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("Find after table drop returned ErrRecordNotFound, want a real error")
	}
}

// TestD17 is the D17 domain acceptance entry for the quota slice (docs/AGENTS.md
// requires a TestDxx entry per slice; run with
// `go test ./service/openapi/quota/... -run '^TestD17$' -count=1 -v`). It locks
// the card assertions from inventory.json#D17.gaps[4] and 17-open.md §G4, plus
// the two behaviour fixes this slice owns:
//
//  1. G04 quota/limit counting: daily_quota=5 app makes 6 in-window signed
//     requests → the first 5 pass, the 6th is open_app_quota_exceeded (429),
//     and usage reads used=6/rejected=1; a daily_quota=0 app always reads 0/0.
//  2. past-day archive fallback (v11 usageOnWithArchiveFallback): a past day
//     with an archived open_app_quota_daily row reads the archive; a day with
//     no row falls back to the live Valkey peek.
//  3. mount-order refusal (17-open.md §H): NewMiddleware(nil, …) panics at
//     startup instead of failing on the first request.
//
// The granular TestXxx tests cover the individual rules; this entry re-runs the
// real assertions through the in-memory store + GORM archive adapter so a
// `-run '^TestD17$'` run is never empty.
func TestD17(t *testing.T) {
	ctx := context.Background()

	t.Run("G04/quota_limit_counting", func(t *testing.T) {
		svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

		for i := 0; i < 5; i++ {
			if err := svc.AssertWithinLimits(ctx, testAppID, 5, 1000, 60); err != nil {
				t.Fatalf("call %d = %v, want nil", i+1, err)
			}
		}
		err := svc.AssertWithinLimits(ctx, testAppID, 5, 1000, 60)
		if !errors.Is(err, ErrQuotaExceeded) {
			t.Fatalf("6th call = %v, want ErrQuotaExceeded", err)
		}
		snap, err := svc.UsageOn(ctx, testAppID, 20260920)
		if err != nil {
			t.Fatalf("UsageOn = %v", err)
		}
		if snap.Used != 6 || snap.Rejected != 1 {
			t.Fatalf("usage = %+v, want used=6 rejected=1", snap)
		}

		// daily_quota=0: always 0/0.
		svc0, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
		for i := 0; i < 10; i++ {
			if err := svc0.AssertWithinLimits(ctx, testAppID, 0, 1000, 60); err != nil {
				t.Fatalf("unlimited call %d = %v, want nil", i+1, err)
			}
		}
		snap0, err := svc0.UsageOn(ctx, testAppID, 20260920)
		if err != nil {
			t.Fatalf("UsageOn unlimited = %v", err)
		}
		if snap0.Used != 0 || snap0.Rejected != 0 {
			t.Fatalf("unlimited usage = %+v, want 0/0", snap0)
		}
	})

	t.Run("G07/archive_fallback", func(t *testing.T) {
		db := openQuotaDB(t)
		if err := db.Exec(`INSERT INTO open_app_quota_daily (app_id, date, used, rejected) VALUES (?, ?, ?, ?)`,
			uint64(testAppID), 20260919, 5, 2).Error; err != nil {
			t.Fatalf("seed archive: %v", err)
		}

		ms := newMemoryStore()
		svc := New(ms, WithClock(fixedClock(2026, 9, 20, 12, 0, 0)), WithArchive(NewGORMArchiveReader(db)))
		// Seed live usage for yesterday so the archive path is observable as
		// distinct from the live peek.
		ms.counts[quotaKey(strconv.Itoa(int(testAppID))+":20260919")] = 1
		ms.counts[rejectedKey(strconv.Itoa(int(testAppID))+":20260919")] = 0

		items, err := svc.UsageReport(ctx, testAppID, 2)
		if err != nil {
			t.Fatalf("UsageReport = %v", err)
		}
		if len(items) != 2 {
			t.Fatalf("items = %d, want 2", len(items))
		}
		if items[1].Date != "20260919" || items[1].Used != 5 || items[1].Rejected != 2 {
			t.Fatalf("items[1] = %+v, want archived 20260919 5/2 (not the live 1/0)", items[1])
		}
	})

	t.Run("H/mount_order_refuses_startup", func(t *testing.T) {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("NewMiddleware(nil, …) = no panic, want refuse-startup panic")
			}
		}()
		NewMiddleware(nil, 1000, 60)
	})
}
