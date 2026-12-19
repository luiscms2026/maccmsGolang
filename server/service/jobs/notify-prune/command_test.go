package notifyprune

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/prune"
)

// fixedConfig is a Config stub whose RetainDays returns a fixed value (or a
// fixed error) and counts calls.
type fixedConfig struct {
	days   int
	err    error
	called int
}

func (c *fixedConfig) RetainDays(context.Context) (int, error) {
	c.called++
	return c.days, c.err
}

// errStore is a prune.Store whose every method fails with the same error.
type errStore struct{ err error }

func (e *errStore) ExpiredBroadcastIDs(context.Context, time.Time) ([]int64, error) {
	return nil, e.err
}
func (e *errStore) DeleteReadsByNotifies(context.Context, []int64) (int64, error) {
	return 0, e.err
}
func (e *errStore) DeleteNotifyOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}

// stepFailingStore fails on DeleteReadsByNotifies (the mid-pipeline cascade)
// after ExpiredBroadcastIDs succeeds, and records whether the final
// DeleteNotifyOlderThan was ever reached. It is the fault-injection fixture for
// the fail-closed ordering contract: a cascade failure must abort the pass
// before any notify row is deleted (no partial write, no fake success).
type stepFailingStore struct {
	err             error
	notifyDeleteRun bool
}

func (s *stepFailingStore) ExpiredBroadcastIDs(context.Context, time.Time) ([]int64, error) {
	return []int64{1}, nil
}
func (s *stepFailingStore) DeleteReadsByNotifies(context.Context, []int64) (int64, error) {
	return 0, s.err
}
func (s *stepFailingStore) DeleteNotifyOlderThan(context.Context, time.Time) (int64, error) {
	s.notifyDeleteRun = true
	return 0, nil
}

func intPtr(v int) *int { return &v }

// memoryStore seeds a prune.MemoryStore with the given notify rows. The rows'
// CreatedAt are expressed as offsets from real time.Now(); margins are on the
// order of days so the tests never race the clock.
func memoryStore(rows ...prune.Notify) *prune.MemoryStore { return prune.NewMemoryStore(rows...) }

func notifyAt(id, userID int64, age time.Duration) prune.Notify {
	return prune.Notify{ID: id, UserID: userID, CreatedAt: time.Now().Add(-age)}
}

// TestRunExplicitDaysPrunesOverAgeAndCascades locks the G08 "--days=1 只删
// created_at 超龄行并级联删对应广播 notify_read" contract through the real
// Handler + Pruner: expired broadcast + targeted rows are deleted, the expired
// broadcast's read marks are cascade-deleted, and the fresh broadcast survives.
func TestRunExplicitDaysPrunesOverAgeAndCascades(t *testing.T) {
	ctx := context.Background()
	store := memoryStore(
		notifyAt(1, 0, 48*time.Hour), // expired broadcast
		notifyAt(2, 7, 48*time.Hour), // expired targeted
		notifyAt(3, 0, time.Hour),    // fresh broadcast
	)
	store.AddRead(prune.Read{UserID: 7, NotifyID: 1})
	store.AddRead(prune.Read{UserID: 8, NotifyID: 1})
	store.AddRead(prune.Read{UserID: 7, NotifyID: 3}) // fresh broadcast's mark (survives)

	h := New(store, &fixedConfig{days: 90})
	out, err := h.Run(ctx, intPtr(1))
	if err != nil {
		t.Fatalf("Run(--days=1) = %v, want nil", err)
	}
	if out != "已清理 2 条超过 1 天的通知" {
		t.Fatalf("Run output = %q, want %q", out, "已清理 2 条超过 1 天的通知")
	}

	ns, rs := store.Snapshot()
	if len(ns) != 1 || ns[0].ID != 3 {
		t.Fatalf("surviving notify rows = %+v, want only id 3", ns)
	}
	if len(rs) != 1 || rs[0].UserID != 7 || rs[0].NotifyID != 3 {
		t.Fatalf("surviving read rows = %+v, want only {7,3}", rs)
	}
}

// TestRunDaysZeroSkips locks the G08 "--days=0 不删" contract.
func TestRunDaysZeroSkips(t *testing.T) {
	ctx := context.Background()
	store := memoryStore(
		notifyAt(1, 0, 100*24*time.Hour),
		notifyAt(2, 7, time.Hour),
	)
	store.AddRead(prune.Read{UserID: 7, NotifyID: 1})

	h := New(store, &fixedConfig{days: 90})
	out, err := h.Run(ctx, intPtr(0))
	if err != nil {
		t.Fatalf("Run(--days=0) = %v, want nil", err)
	}
	if out != "保留天数为 0，跳过清理" {
		t.Fatalf("Run output = %q, want skip message", out)
	}
	if ns, rs := store.Snapshot(); len(ns) != 2 || len(rs) != 1 {
		t.Fatalf("after --days=0: notify=%d read=%d, want 2/1 (nothing deleted)", len(ns), len(rs))
	}
}

// TestRunDaysOutOfRangeFailsClosed locks the G08 "--days=99999 非 0 退出且不删"
// contract: a non-nil error (→ non-zero exit) and zero deletion.
func TestRunDaysOutOfRangeFailsClosed(t *testing.T) {
	ctx := context.Background()
	for _, days := range []int{-1, prune.RetainDaysMax + 1, 99999} {
		store := memoryStore(notifyAt(1, 0, 100*24*time.Hour))
		h := New(store, &fixedConfig{days: 90})
		out, err := h.Run(ctx, intPtr(days))
		if err == nil {
			t.Fatalf("Run(--days=%d) err = nil, want non-nil (→ non-zero exit)", days)
		}
		if !errors.Is(err, prune.ErrInvalidDays) {
			t.Fatalf("Run(--days=%d) err = %v, want ErrInvalidDays", days, err)
		}
		if out != "" {
			t.Fatalf("Run(--days=%d) output = %q, want empty on error", days, out)
		}
		if ns, _ := store.Snapshot(); len(ns) != 1 {
			t.Fatalf("after --days=%d: notify=%d, want 1 (no delete)", days, len(ns))
		}
	}
}

// TestRunResolvesDaysFromConfig locks the config-driven path: when --days is
// omitted, the handler reads config.notify.retain_days (here 5) and prunes with
// that window.
func TestRunResolvesDaysFromConfig(t *testing.T) {
	ctx := context.Background()
	store := memoryStore(
		notifyAt(1, 0, 10*24*time.Hour), // older than 5 days → deleted
		notifyAt(2, 7, 24*time.Hour),    // inside 5 days → survives
	)
	cfg := &fixedConfig{days: 5}
	h := New(store, cfg)

	out, err := h.Run(ctx, nil)
	if err != nil {
		t.Fatalf("Run(nil days) = %v, want nil", err)
	}
	if cfg.called != 1 {
		t.Fatalf("config.RetainDays calls = %d, want 1", cfg.called)
	}
	if out != "已清理 1 条超过 5 天的通知" {
		t.Fatalf("Run output = %q, want %q", out, "已清理 1 条超过 5 天的通知")
	}
	if ns, _ := store.Snapshot(); len(ns) != 1 || ns[0].ID != 2 {
		t.Fatalf("surviving rows = %+v, want only id 2", ns)
	}
}

// TestRunConfigOutOfRangeFailsClosed locks that a misconfigured
// retain_days (out of [0, 3650]) is a visible failure, never a silent full
// sweep — the fail-closed requirement applied to the config path.
func TestRunConfigOutOfRangeFailsClosed(t *testing.T) {
	ctx := context.Background()
	store := memoryStore(notifyAt(1, 0, 100*24*time.Hour))
	h := New(store, &fixedConfig{days: 99999})
	if _, err := h.Run(ctx, nil); !errors.Is(err, prune.ErrInvalidDays) {
		t.Fatalf("Run(config=99999) err = %v, want ErrInvalidDays", err)
	}
	if ns, _ := store.Snapshot(); len(ns) != 1 {
		t.Fatalf("after config=99999: notify=%d, want 1 (no delete)", len(ns))
	}
}

// TestRunMissingDependenciesFailsClosed locks the two wiring preconditions: a
// nil store or a nil config is a fail-closed error, never a fake success.
func TestRunMissingDependenciesFailsClosed(t *testing.T) {
	ctx := context.Background()

	if _, err := New(nil, &fixedConfig{days: 90}).Run(ctx, nil); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("Run(nil store) err = %v, want ErrStoreNotWired", err)
	}
	if _, err := New(memoryStore(), nil).Run(ctx, nil); !errors.Is(err, ErrConfigNotWired) {
		t.Fatalf("Run(nil config) err = %v, want ErrConfigNotWired", err)
	}
}

// TestRunConfigErrorPropagates locks that a config read failure surfaces (never
// silently assumed 90).
func TestRunConfigErrorPropagates(t *testing.T) {
	boom := errors.New("config store unavailable")
	h := New(memoryStore(), &fixedConfig{err: boom})
	if _, err := h.Run(context.Background(), nil); err == nil {
		t.Fatal("Run(config error) err = nil, want propagated config error")
	}
}

// TestRunStoreErrorPropagates locks that a store failure surfaces verbatim
// (never rewritten into a skip or a fake success).
func TestRunStoreErrorPropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	h := New(&errStore{err: boom}, &fixedConfig{days: 90})
	if _, err := h.Run(context.Background(), intPtr(1)); err != boom {
		t.Fatalf("Run(store error) err = %v, want the raw error", err)
	}
}

// TestRunCascadeFailureAbortsBeforeDelete is the fault injection locking the
// fail-closed ordering: when the mid-pipeline notify_read cascade fails, the
// command returns the error and never reaches the notify delete (no partial
// write, no fake success).
func TestRunCascadeFailureAbortsBeforeDelete(t *testing.T) {
	boom := errors.New("cascade delete failed")
	store := &stepFailingStore{err: boom}
	h := New(store, &fixedConfig{days: 90})

	if _, err := h.Run(context.Background(), intPtr(1)); err != boom {
		t.Fatalf("Run(cascade failure) err = %v, want the cascade error verbatim", err)
	}
	if store.notifyDeleteRun {
		t.Fatal("DeleteNotifyOlderThan was reached after the cascade failed — partial write must be impossible")
	}
}

// TestParseDays locks the --days option parser (the G08 CLI form).
func TestParseDays(t *testing.T) {
	t.Run("absent", func(t *testing.T) {
		got, err := ParseDays(nil)
		if err != nil || got != nil {
			t.Fatalf("ParseDays(nil) = %v/%v, want nil/nil", got, err)
		}
	})
	t.Run("valid", func(t *testing.T) {
		got, err := ParseDays([]string{"--days=30"})
		if err != nil || got == nil || *got != 30 {
			t.Fatalf("ParseDays(--days=30) = %v/%v, want 30/nil", got, err)
		}
	})
	t.Run("zero", func(t *testing.T) {
		got, err := ParseDays([]string{"--days=0"})
		if err != nil || got == nil || *got != 0 {
			t.Fatalf("ParseDays(--days=0) = %v/%v, want 0/nil", got, err)
		}
	})
	t.Run("negative_parses_then_prune_rejects", func(t *testing.T) {
		got, err := ParseDays([]string{"--days=-1"})
		if err != nil || got == nil || *got != -1 {
			t.Fatalf("ParseDays(--days=-1) = %v/%v, want -1/nil (range checked by Pruner)", got, err)
		}
	})
	t.Run("non_integer", func(t *testing.T) {
		if _, err := ParseDays([]string{"--days=abc"}); err == nil {
			t.Fatal("ParseDays(--days=abc) err = nil, want parse error")
		}
	})
	t.Run("missing_value", func(t *testing.T) {
		if _, err := ParseDays([]string{"--days"}); err == nil {
			t.Fatal("ParseDays(--days) err = nil, want missing-value error")
		}
	})
	t.Run("unknown_arg", func(t *testing.T) {
		if _, err := ParseDays([]string{"--bogus"}); err == nil {
			t.Fatal("ParseDays(--bogus) err = nil, want unknown-argument error")
		}
	})
}
