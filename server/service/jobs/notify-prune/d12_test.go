package notifyprune

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/prune"
)

// TestD12 is the D12 domain acceptance entry for the notify:prune command slice
// (docs/AGENTS.md requires a real TestDxx entry per slice; run with
// `go test ./service/jobs/notify-prune/... -run '^TestD12$' -count=1 -v`). It
// exercises the real Handler over the real GormStore (SQLite) — not the in-memory
// store — so a `-run '^TestD12$'` run is never empty and proves the command is
// the "real handler", not a stub. It locks the G08 assertions from
// inventory.json#D12.gaps and 12-notify.md §G8:
//
//  1. --days=1 prunes only created_at-over-age rows and cascade-deletes the
//     expired broadcasts' notify_read marks;
//  2. --days=0 skips (deletes nothing);
//  3. --days=99999 returns a non-nil error (→ non-zero exit) and deletes nothing;
//  4. omitted --days resolves config.notify.retain_days.
func TestD12(t *testing.T) {
	t.Run("G08/days1_prunes_over_age_and_cascades", testD12DaysOnePrunesAndCascades)
	t.Run("G08/days0_skips", testD12DaysZeroSkips)
	t.Run("G08/days99999_nonzero_exit_no_delete", testD12DaysOutOfRange)
	t.Run("G08/config_retain_days_resolves", testD12ConfigResolves)
}

// relNow returns a created_at string age before the current wall clock.
func relNow(age time.Duration) string { return time.Now().Add(-age).Format(timeLayout) }

func testD12DaysOnePrunesAndCascades(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()

	seedNotify(t, db, 1, 0, relNow(48*time.Hour)) // expired broadcast
	seedNotify(t, db, 2, 7, relNow(48*time.Hour)) // expired targeted
	seedNotify(t, db, 3, 0, relNow(time.Hour))    // fresh broadcast
	seedRead(t, db, 7, 1)
	seedRead(t, db, 8, 1)
	seedRead(t, db, 7, 3) // fresh broadcast's mark (survives)

	h := New(NewGormStore(db), &fixedConfig{days: 90})
	out, err := h.Run(ctx, intPtr(1))
	if err != nil {
		t.Fatalf("Run(--days=1) = %v, want nil", err)
	}
	if out != "已清理 2 条超过 1 天的通知" {
		t.Fatalf("Run output = %q, want %q", out, "已清理 2 条超过 1 天的通知")
	}

	ids := notifIDs(t, db)
	if len(ids) != 1 || !ids[3] {
		t.Fatalf("surviving notify ids = %v, want only {3}", ids)
	}
	var uid, nid int64
	if err := db.Raw("SELECT user_id, notify_id FROM notify_read").Row().Scan(&uid, &nid); err != nil {
		t.Fatalf("read surviving notify_read: %v", err)
	}
	if uid != 7 || nid != 3 {
		t.Fatalf("surviving notify_read = (%d,%d), want (7,3)", uid, nid)
	}
	if n := countRows(t, db, "notify_read"); n != 1 {
		t.Fatalf("notify_read rows = %d, want 1 (expired broadcasts' marks cascade-deleted)", n)
	}
}

func testD12DaysZeroSkips(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	seedNotify(t, db, 1, 0, relNow(100*24*time.Hour))
	seedNotify(t, db, 2, 7, relNow(time.Hour))

	h := New(NewGormStore(db), &fixedConfig{days: 90})
	out, err := h.Run(ctx, intPtr(0))
	if err != nil {
		t.Fatalf("Run(--days=0) = %v, want nil", err)
	}
	if out != "保留天数为 0，跳过清理" {
		t.Fatalf("Run output = %q, want skip message", out)
	}
	if n := countRows(t, db, "notify"); n != 2 {
		t.Fatalf("notify rows after --days=0 = %d, want 2 (no delete)", n)
	}
}

func testD12DaysOutOfRange(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	seedNotify(t, db, 1, 0, relNow(100*24*time.Hour))

	h := New(NewGormStore(db), &fixedConfig{days: 90})
	if _, err := h.Run(ctx, intPtr(99999)); !errors.Is(err, prune.ErrInvalidDays) {
		t.Fatalf("Run(--days=99999) err = %v, want ErrInvalidDays (non-zero exit)", err)
	}
	if n := countRows(t, db, "notify"); n != 1 {
		t.Fatalf("notify rows after --days=99999 = %d, want 1 (no delete)", n)
	}
}

func testD12ConfigResolves(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	seedNotify(t, db, 1, 0, relNow(10*24*time.Hour)) // older than config 5 days
	seedNotify(t, db, 2, 7, relNow(24*time.Hour))    // inside 5 days

	cfg := &fixedConfig{days: 5}
	h := New(NewGormStore(db), cfg)
	out, err := h.Run(ctx, nil)
	if err != nil {
		t.Fatalf("Run(nil) = %v, want nil", err)
	}
	if cfg.called != 1 {
		t.Fatalf("config.RetainDays calls = %d, want 1", cfg.called)
	}
	if out != "已清理 1 条超过 5 天的通知" {
		t.Fatalf("Run output = %q, want %q", out, "已清理 1 条超过 5 天的通知")
	}
	ids := notifIDs(t, db)
	if len(ids) != 1 || !ids[2] {
		t.Fatalf("surviving notify ids = %v, want only {2}", ids)
	}
}
