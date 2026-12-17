package logging

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"
)

// TestPruneDaysZeroSkips locks the --days=0 contract: no delete, Skipped=true.
func TestPruneDaysZeroSkips(t *testing.T) {
	db := openLogDB(t)
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	insertLog(t, db, 1, now.Add(-10*24*time.Hour))
	insertLog(t, db, 2, now)

	p := NewLogPruner(db)
	p.now = func() time.Time { return now }

	res, err := p.Prune(context.Background(), 0)
	if err != nil {
		t.Fatalf("Prune(0) = %v, want nil", err)
	}
	if !res.Skipped || res.Deleted != 0 {
		t.Fatalf("Prune(0) = %+v, want Skipped=true Deleted=0", res)
	}
	if got := countLogRows(t, db); got != 2 {
		t.Fatalf("rows after Prune(0) = %d, want 2 (nothing deleted)", got)
	}
}

// TestPruneNegativeDaysErrors locks the --days=-1 contract: a non-nil error
// (the command layer maps it to exit code 1). A negative days would otherwise
// move the cutoff into the future and DELETE the whole table.
func TestPruneNegativeDaysErrors(t *testing.T) {
	db := openLogDB(t)
	p := NewLogPruner(db)
	if _, err := p.Prune(context.Background(), -1); !errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Prune(-1) err = %v, want ErrInvalidDays", err)
	}
}

// TestPruneDaysTooLarge locks the upper bound.
func TestPruneDaysTooLarge(t *testing.T) {
	db := openLogDB(t)
	p := NewLogPruner(db)
	if _, err := p.Prune(context.Background(), LogRetainDaysMax+1); !errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Prune(%d) err = %v, want ErrInvalidDays", LogRetainDaysMax+1, err)
	}
}

// TestPruneDeletesOlderThanThreshold locks the created_at cutoff: rows strictly
// older than now-days*86400s are deleted; rows at or inside the window survive.
func TestPruneDeletesOlderThanThreshold(t *testing.T) {
	db := openLogDB(t)
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)

	old := now.Add(-3 * 24 * time.Hour)      // older than 2 days → deleted
	boundary := now.Add(-2 * 24 * time.Hour) // exactly the cutoff → survives (<, not <=)
	fresh := now.Add(-time.Hour)             // inside window → survives

	insertLog(t, db, 1, old)
	insertLog(t, db, 2, boundary)
	insertLog(t, db, 3, fresh)

	p := NewLogPruner(db)
	p.now = func() time.Time { return now }

	res, err := p.Prune(context.Background(), 2)
	if err != nil {
		t.Fatalf("Prune(2) = %v", err)
	}
	if res.Skipped || res.Deleted != 1 {
		t.Fatalf("Prune(2) = %+v, want Skipped=false Deleted=1", res)
	}

	rows := readLogRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("rows after Prune(2) = %d, want 2", len(rows))
	}
	for _, r := range rows {
		if r.AppID == 1 {
			t.Fatalf("app_id 1 (3 days old) must be deleted")
		}
	}
}

// TestPruneMissingDependency locks the wiring precondition.
func TestPruneMissingDependency(t *testing.T) {
	if _, err := NewLogPruner(nil).Prune(context.Background(), 90); !errors.Is(err, errMissingDependency) {
		t.Fatalf("Prune(nil db) err = %v, want errMissingDependency", err)
	}
}

// insertLog writes one synthetic open_app_log row.
func insertLog(t *testing.T, db *gorm.DB, appID uint64, createdAt time.Time) {
	t.Helper()
	if err := db.Create(&openAppLogRow{AppID: appID, AppKey: "k", Method: "GET", Path: "/", StatusCode: 200, IP: "127.0.0.1", CreatedAt: createdAt}).Error; err != nil {
		t.Fatalf("insert open_app_log: %v", err)
	}
}

func countLogRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM open_app_log").Scan(&n).Error; err != nil {
		t.Fatalf("count open_app_log: %v", err)
	}
	return n
}

func readLogRows(t *testing.T, db *gorm.DB) []openAppLogRow {
	t.Helper()
	var rows []openAppLogRow
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("find open_app_log: %v", err)
	}
	return rows
}
