package seopush

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database and auto-migrates the
// seo_push_task / seo_push_quota_lock tables from the GORM models. All data is
// synthetic and the file lives in t.TempDir().
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "seopush.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Task{}, &QuotaLock{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestGormStoreRegisterTaskQuota(t *testing.T) {
	store := NewStore(newTestDB(t))
	ctx := context.Background()
	now := testNow

	first, err := store.RegisterTask(ctx, NewTask{Endpoint: EndpointBaidu, URL: "https://a.example/1", Domain: "a.example", AdminID: int64Ptr(1)}, 1, now)
	if err != nil {
		t.Fatalf("first register: %v", err)
	}
	if first.ID != 1 || first.Status != StatusQueued || first.Domain != "a.example" {
		t.Fatalf("first = %+v, want id=1 queued domain=a.example", first)
	}

	_, err = store.RegisterTask(ctx, NewTask{Endpoint: EndpointBaidu, URL: "https://a.example/2", Domain: "a.example"}, 1, now)
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("quota-exhausted err = %v, want too_many_requests", err)
	}
	var qee *QuotaExhaustedError
	if !errors.As(err, &qee) || qee.RetryAfter != time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC).Sub(now) {
		t.Fatalf("retry-after = %v, want next-day delta", qee)
	}
}

func TestGormStoreRegisterBatchSkipped(t *testing.T) {
	store := NewStore(newTestDB(t))
	ctx := context.Background()
	now := testNow

	targets := []BatchTarget{{SiteID: nil, Domain: "main.example", URLs: []string{
		"https://main.example/vod/1.html",
		"https://main.example/vod/2.html",
		"https://main.example/vod/3.html",
	}}}
	accepted, sites, err := store.RegisterBatch(ctx, targets, EndpointBaidu, nil, 2, now)
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if len(accepted) != 2 {
		t.Fatalf("accepted = %d, want 2", len(accepted))
	}
	if len(sites) != 1 || sites[0].Accepted != 2 || sites[0].Skipped != 1 || sites[0].QuotaLeft != 0 {
		t.Fatalf("sites = %+v, want accepted=2 skipped=1 quota_left=0", sites)
	}
}

func TestGormStoreFindAndList(t *testing.T) {
	store := NewStore(newTestDB(t))
	ctx := context.Background()
	now := testNow

	if _, err := store.RegisterTask(ctx, NewTask{Endpoint: EndpointBaidu, URL: "https://a.example/1", Domain: "a.example"}, 10, now); err != nil {
		t.Fatalf("register 1: %v", err)
	}
	if _, err := store.RegisterTask(ctx, NewTask{Endpoint: EndpointBing, URL: "https://a.example/2", Domain: "a.example"}, 10, now); err != nil {
		t.Fatalf("register 2: %v", err)
	}

	row, err := store.FindTask(ctx, 2)
	if err != nil || row == nil || row.Endpoint != EndpointBing {
		t.Fatalf("find id=2 = (%+v, %v), want bing row", row, err)
	}
	if got, err := store.FindTask(ctx, 99); err != nil || got != nil {
		t.Fatalf("find id=99 = (%+v, %v), want nil,nil", got, err)
	}

	rows, total, err := store.ListTasks(ctx, 1, 1, nil, "")
	if err != nil || total != 2 || len(rows) != 1 || rows[0].ID != 2 {
		t.Fatalf("list = (%d rows, %d total, %v), want id desc first page id=2", len(rows), total, err)
	}

	// CountToday / CountTodayAll read paths.
	from, to := todayRange(now)
	n, err := store.CountToday(ctx, "a.example", from, to)
	if err != nil || n != 2 {
		t.Fatalf("count today a.example = %d, %v; want 2", n, err)
	}
	n, err = store.CountTodayAll(ctx, from, to)
	if err != nil || n != 2 {
		t.Fatalf("count today all = %d, %v; want 2", n, err)
	}
}
