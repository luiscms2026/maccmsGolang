package groups

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
)

// ts parses a `Y-m-d H:i:s` value in UTC into a second-precision time.Time.
func ts(v string) time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", v)
	if err != nil {
		panic(err)
	}
	return t
}

// tsPtr returns a pointer to ts(v).
func tsPtr(v string) *time.Time {
	t := ts(v)
	return &t
}

// wantGroupIDs asserts got matches want using reflect.DeepEqual and prints a
// clear message on failure.
func wantGroupIDs(t *testing.T, got, want []uint16) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("group ids = %v, want %v", got, want)
	}
}

func TestHasPaidGroup(t *testing.T) {
	tests := []struct {
		name     string
		groupIDs []uint16
		want     bool
	}{
		{"empty has no paid group", nil, false},
		{"guest only", []uint16{vip.GuestGroupID}, false},
		{"default member only", []uint16{vip.DefaultGroupID}, false},
		{"free mix has no paid group", []uint16{1, 2}, false},
		{"paid group id 3", []uint16{3}, true},
		{"mixed free and paid", []uint16{2, 3}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HasPaidGroup(tt.groupIDs); got != tt.want {
				t.Fatalf("HasPaidGroup(%v) = %v, want %v", tt.groupIDs, got, tt.want)
			}
		})
	}
}

func TestRequireFutureVIPEndAt(t *testing.T) {
	now := ts("2026-12-15 12:00:00")

	tests := []struct {
		name     string
		groupIDs []uint16
		vipEndAt *time.Time
		wantErr  bool
	}{
		{"empty assignment passes", nil, nil, false},
		{"free-only passes with null vip", []uint16{2}, nil, false},
		{"free-only passes regardless of stale vip", []uint16{1, 2}, tsPtr("2000-01-01 00:00:00"), false},
		{"paid with null vip fails", []uint16{3}, nil, true},
		{"paid at exactly now fails (exclusive)", []uint16{3}, tsPtr("2026-12-15 12:00:00"), true},
		{"paid before now fails", []uint16{2, 3}, tsPtr("2026-12-15 11:59:59"), true},
		{"paid after now passes", []uint16{3}, tsPtr("2026-12-15 12:00:01"), false},
		{"mixed free and future paid passes", []uint16{2, 3}, tsPtr("2026-12-16 00:00:00"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := RequireFutureVIPEndAt(tt.groupIDs, tt.vipEndAt, now)
			if tt.wantErr != (err != nil) {
				t.Fatalf("RequireFutureVIPEndAt(%v, %v, %v) err = %v, wantErr %v", tt.groupIDs, tt.vipEndAt, now, err, tt.wantErr)
			}
			if tt.wantErr && Code(err) != CodeVIPEndAtMustFuture {
				t.Fatalf("Code(err) = %q, want %q", Code(err), CodeVIPEndAtMustFuture)
			}
		})
	}
}

func TestCodeUnknownError(t *testing.T) {
	if got := Code(context.Canceled); got != "" {
		t.Fatalf("Code(context.Canceled) = %q, want empty", got)
	}
}

func TestServiceEffectiveGroupIDs(t *testing.T) {
	ctx := context.Background()
	now := ts("2026-12-15 12:00:00")

	t.Run("free-only does not need vip_end_at", func(t *testing.T) {
		s := New(NewMemoryStore())
		// No vip_end_at recorded at all: the lazy load must not be required.
		got, err := s.EffectiveGroupIDs(ctx, 7, now)
		if err != nil {
			t.Fatalf("EffectiveGroupIDs = %v", err)
		}
		wantGroupIDs(t, got, []uint16{vip.DefaultGroupID})
	})

	t.Run("guest and no-mapping fallbacks", func(t *testing.T) {
		s := New(NewMemoryStore())
		got, err := s.EffectiveGroupIDs(ctx, 0, now)
		if err != nil {
			t.Fatalf("EffectiveGroupIDs(guest) = %v", err)
		}
		wantGroupIDs(t, got, []uint16{vip.GuestGroupID})
	})

	s := New(NewMemoryStore())
	store := s.store.(*MemoryStore)
	store.SetMapping(7, []uint16{2, 3})
	store.SetVipEndAt(7, ts("2026-12-15 12:00:00"))

	got, err := s.EffectiveGroupIDs(ctx, 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantGroupIDs(t, got, []uint16{2}) // paid group exactly at now is expired

	store.SetVipEndAt(7, ts("2026-12-15 12:00:01"))
	got, err = s.EffectiveGroupIDs(ctx, 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantGroupIDs(t, got, []uint16{2, 3})
}

// errorStore fails every read so a guest short-circuit can be observed: the
// guest path must not depend on any storage lookup (v11 returns [1] first).
type errorStore struct{}

func (errorStore) MappedGroupIDs(context.Context, uint32) ([]uint16, error) {
	return nil, context.DeadlineExceeded
}
func (errorStore) VipEndAt(context.Context, uint32) (*time.Time, error) {
	return nil, context.DeadlineExceeded
}
func (errorStore) PaidMappedUserIDs(context.Context) ([]uint32, error) {
	return nil, context.DeadlineExceeded
}
func (errorStore) DeletePaidMappings(context.Context, []uint32) (int64, error) {
	return 0, context.DeadlineExceeded
}

func TestServiceEffectiveGroupIDsGuestSkipsStore(t *testing.T) {
	s := New(errorStore{})
	got, err := s.EffectiveGroupIDs(context.Background(), 0, ts("2026-12-15 12:00:00"))
	if err != nil {
		t.Fatalf("guest EffectiveGroupIDs returned error: %v", err)
	}
	wantGroupIDs(t, got, []uint16{vip.GuestGroupID})
}

// failingStore wraps a MemoryStore and fails only the methods named in fail.
// It exercises the storage error-propagation paths (v11 lets a DB error
// propagate rather than silently returning an empty effective set or a zero
// delete count) without re-modeling the full Store contract.
type failingStore struct {
	*MemoryStore
	fail map[string]error
}

func (f *failingStore) MappedGroupIDs(ctx context.Context, userID uint32) ([]uint16, error) {
	if err, ok := f.fail["MappedGroupIDs"]; ok {
		return nil, err
	}
	return f.MemoryStore.MappedGroupIDs(ctx, userID)
}

func (f *failingStore) VipEndAt(ctx context.Context, userID uint32) (*time.Time, error) {
	if err, ok := f.fail["VipEndAt"]; ok {
		return nil, err
	}
	return f.MemoryStore.VipEndAt(ctx, userID)
}

func (f *failingStore) PaidMappedUserIDs(ctx context.Context) ([]uint32, error) {
	if err, ok := f.fail["PaidMappedUserIDs"]; ok {
		return nil, err
	}
	return f.MemoryStore.PaidMappedUserIDs(ctx)
}

func (f *failingStore) DeletePaidMappings(ctx context.Context, userIDs []uint32) (int64, error) {
	if err, ok := f.fail["DeletePaidMappings"]; ok {
		return 0, err
	}
	return f.MemoryStore.DeletePaidMappings(ctx, userIDs)
}

func (f *failingStore) UserExists(ctx context.Context, userID uint32) (bool, error) {
	if err, ok := f.fail["UserExists"]; ok {
		return false, err
	}
	return f.MemoryStore.UserExists(ctx, userID)
}

// TestServiceEffectiveGroupIDsErrorPropagation covers the failure paths the
// read slice must not swallow: a MappedGroupIDs or (paid-user) VipEndAt error
// must reach the caller so the HTTP/command adapter can map it, mirroring the
// v11 exception propagation.
func TestServiceEffectiveGroupIDsErrorPropagation(t *testing.T) {
	ctx := context.Background()
	now := ts("2026-12-15 12:00:00")

	t.Run("mapped_group_ids error propagates", func(t *testing.T) {
		s := New(&failingStore{
			MemoryStore: NewMemoryStore(),
			fail:        map[string]error{"MappedGroupIDs": context.DeadlineExceeded},
		})
		if _, err := s.EffectiveGroupIDs(ctx, 7, now); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("EffectiveGroupIDs err = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("vip_end_at error propagates for paid user", func(t *testing.T) {
		store := NewMemoryStore()
		store.SetMapping(7, []uint16{3}) // paid mapping triggers the lazy load
		s := New(&failingStore{
			MemoryStore: store,
			fail:        map[string]error{"VipEndAt": context.DeadlineExceeded},
		})
		if _, err := s.EffectiveGroupIDs(ctx, 7, now); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("EffectiveGroupIDs err = %v, want context.DeadlineExceeded", err)
		}
	})
}

// TestServiceExpireVIPErrorPropagation covers the cleanup failure paths that
// must not be silently converted into "nothing deleted": PaidMappedUserIDs,
// UserExists (when the store implements the capability), VipEndAt and
// DeletePaidMappings errors all propagate, matching v11's thrown exceptions.
func TestServiceExpireVIPErrorPropagation(t *testing.T) {
	ctx := context.Background()
	now := ts("2026-12-15 12:00:00")

	t.Run("paid_mapped_user_ids error propagates", func(t *testing.T) {
		s := New(&failingStore{
			MemoryStore: NewMemoryStore(),
			fail:        map[string]error{"PaidMappedUserIDs": context.DeadlineExceeded},
		})
		if _, err := s.ExpireVIP(ctx, now); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ExpireVIP err = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("user_exists error propagates", func(t *testing.T) {
		store := NewMemoryStore()
		store.SetMapping(7, []uint16{3}) // paid candidate forces the existence check
		s := New(&failingStore{
			MemoryStore: store,
			fail:        map[string]error{"UserExists": context.DeadlineExceeded},
		})
		if _, err := s.ExpireVIP(ctx, now); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ExpireVIP err = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("vip_end_at error propagates", func(t *testing.T) {
		store := NewMemoryStore()
		store.SetUser(7, true)
		store.SetMapping(7, []uint16{3})
		s := New(&failingStore{
			MemoryStore: store,
			fail:        map[string]error{"VipEndAt": context.DeadlineExceeded},
		})
		if _, err := s.ExpireVIP(ctx, now); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ExpireVIP err = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("delete_paid_mappings error propagates", func(t *testing.T) {
		store := NewMemoryStore()
		store.SetUser(7, true)
		store.SetMapping(7, []uint16{3}) // nil vip -> expired -> triggers delete
		s := New(&failingStore{
			MemoryStore: store,
			fail:        map[string]error{"DeletePaidMappings": context.DeadlineExceeded},
		})
		if _, err := s.ExpireVIP(ctx, now); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ExpireVIP err = %v, want context.DeadlineExceeded", err)
		}
	})
}

func TestServiceExpireVIP(t *testing.T) {
	ctx := context.Background()
	now := ts("2026-12-15 12:00:00")

	t.Run("no paid mappings deletes nothing", func(t *testing.T) {
		s := New(NewMemoryStore())
		store := s.store.(*MemoryStore)
		store.SetMapping(1, []uint16{2})
		store.SetMapping(2, []uint16{1, 2})

		n, err := s.ExpireVIP(ctx, now)
		if err != nil {
			t.Fatalf("ExpireVIP = %v", err)
		}
		if n != 0 {
			t.Fatalf("ExpireVIP deleted %d rows, want 0", n)
		}
	})

	t.Run("future vip is not deleted", func(t *testing.T) {
		s := New(NewMemoryStore())
		store := s.store.(*MemoryStore)
		store.SetMapping(1, []uint16{2, 3})
		store.SetVipEndAt(1, ts("2026-12-15 12:00:01"))

		n, err := s.ExpireVIP(ctx, now)
		if err != nil {
			t.Fatalf("ExpireVIP = %v", err)
		}
		if n != 0 {
			t.Fatalf("ExpireVIP deleted %d rows, want 0", n)
		}
		got, _ := store.MappedGroupIDs(ctx, 1)
		wantGroupIDs(t, got, []uint16{2, 3})
	})

	t.Run("expired paid mappings deleted, free kept, idempotent", func(t *testing.T) {
		s := New(NewMemoryStore())
		store := s.store.(*MemoryStore)
		// user 1: free only, must be untouched.
		store.SetMapping(1, []uint16{2})
		// user 2: paid with null vip -> paid rows deleted, free kept.
		store.SetUser(2, true)
		store.SetMapping(2, []uint16{2, 3, 4})
		// user 3: paid exactly at now -> expired (exclusive), deleted.
		store.SetMapping(3, []uint16{5})
		store.SetVipEndAt(3, now)
		// user 4: paid before now -> deleted.
		store.SetMapping(4, []uint16{6})
		store.SetVipEndAt(4, ts("2026-12-15 11:00:00"))
		// user 5: paid future -> kept.
		store.SetMapping(5, []uint16{7})
		store.SetVipEndAt(5, ts("2026-12-16 00:00:00"))

		n, err := s.ExpireVIP(ctx, now)
		if err != nil {
			t.Fatalf("ExpireVIP = %v", err)
		}
		// user 2 loses 2 paid rows (3,4), user 3 loses 1, user 4 loses 1 = 4.
		if n != 4 {
			t.Fatalf("ExpireVIP deleted %d rows, want 4", n)
		}

		got1, _ := store.MappedGroupIDs(ctx, 1)
		wantGroupIDs(t, got1, []uint16{2})
		got2, _ := store.MappedGroupIDs(ctx, 2)
		wantGroupIDs(t, got2, []uint16{2})
		got3, _ := store.MappedGroupIDs(ctx, 3)
		if len(got3) != 0 {
			t.Fatalf("user 3 mappings = %v, want empty", got3)
		}
		got4, _ := store.MappedGroupIDs(ctx, 4)
		if len(got4) != 0 {
			t.Fatalf("user 4 mappings = %v, want empty", got4)
		}
		got5, _ := store.MappedGroupIDs(ctx, 5)
		wantGroupIDs(t, got5, []uint16{7})

		// Second run is idempotent and deletes nothing.
		n, err = s.ExpireVIP(ctx, now)
		if err != nil {
			t.Fatalf("ExpireVIP (2nd) = %v", err)
		}
		if n != 0 {
			t.Fatalf("ExpireVIP (2nd) deleted %d rows, want 0", n)
		}
	})

	t.Run("orphan paid mapping is skipped, not deleted", func(t *testing.T) {
		s := New(NewMemoryStore())
		store := s.store.(*MemoryStore)
		// user 9: paid mappings with NO user row (orphan). v11's expire-vip
		// join against the `user` table skips it, so its paid rows survive.
		store.SetMapping(9, []uint16{3, 4})
		// user 10: paid mapping with an existing user whose vip is NULL ->
		// expired, deleted.
		store.SetUser(10, true)
		store.SetMapping(10, []uint16{5})

		n, err := s.ExpireVIP(ctx, now)
		if err != nil {
			t.Fatalf("ExpireVIP = %v", err)
		}
		// Only user 10's single paid row is deleted; the orphan is untouched.
		if n != 1 {
			t.Fatalf("ExpireVIP deleted %d rows, want 1", n)
		}
		got9, _ := store.MappedGroupIDs(ctx, 9)
		wantGroupIDs(t, got9, []uint16{3, 4})
		got10, _ := store.MappedGroupIDs(ctx, 10)
		if len(got10) != 0 {
			t.Fatalf("user 10 mappings = %v, want empty", got10)
		}
	})
}
