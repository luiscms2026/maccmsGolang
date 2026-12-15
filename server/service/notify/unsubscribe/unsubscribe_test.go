package unsubscribe

import (
	"context"
	"errors"
	"testing"
)

func TestUnsubscribeRemovesExisting(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Subscription{UserID: 0, Endpoint: "https://push.example/ep/1"},
		Subscription{UserID: 7, Endpoint: "https://push.example/ep/2"},
	)
	svc := New(store)

	if err := svc.Unsubscribe(ctx, 0, "https://push.example/ep/1"); err != nil {
		t.Fatalf("Unsubscribe() err = %v, want nil", err)
	}

	got := store.Snapshot()
	if len(got) != 1 {
		t.Fatalf("after unsubscribe Snapshot() len = %d, want 1 (rows=%v)", len(got), got)
	}
	if got[0].UserID != 7 || got[0].Endpoint != "https://push.example/ep/2" {
		t.Fatalf("remaining row = %+v, want user 7 endpoint ep/2", got[0])
	}
}

func TestUnsubscribeMissingIsSuccess(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Subscription{UserID: 0, Endpoint: "https://push.example/ep/1"},
	)
	svc := New(store)

	// Deleting a non-existent endpoint is success (204), not an error (v11).
	if err := svc.Unsubscribe(ctx, 0, "https://push.example/ep/absent"); err != nil {
		t.Fatalf("Unsubscribe(missing) err = %v, want nil", err)
	}
	if got := len(store.Snapshot()); got != 1 {
		t.Fatalf("Snapshot() len = %d, want 1 (missing delete must not touch others)", got)
	}
}

func TestUnsubscribeTwiceIsIdempotent(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Subscription{UserID: 0, Endpoint: "https://push.example/ep/1"},
	)
	svc := New(store)

	if err := svc.Unsubscribe(ctx, 0, "https://push.example/ep/1"); err != nil {
		t.Fatalf("first Unsubscribe() err = %v, want nil", err)
	}
	if err := svc.Unsubscribe(ctx, 0, "https://push.example/ep/1"); err != nil {
		t.Fatalf("second Unsubscribe() err = %v, want nil", err)
	}
	if got := len(store.Snapshot()); got != 0 {
		t.Fatalf("Snapshot() len = %d, want 0", got)
	}
}

func TestUnsubscribeScopedByUser(t *testing.T) {
	ctx := context.Background()
	endpoint := "https://push.example/ep/shared"
	store := NewMemoryStore(
		Subscription{UserID: 0, Endpoint: endpoint}, // guest
		Subscription{UserID: 7, Endpoint: endpoint}, // member
	)
	svc := New(store)

	// Guest unsubscribe must not remove the member's separate row.
	if err := svc.Unsubscribe(ctx, 0, endpoint); err != nil {
		t.Fatalf("Unsubscribe(guest) err = %v, want nil", err)
	}

	got := store.Snapshot()
	if len(got) != 1 {
		t.Fatalf("Snapshot() len = %d, want 1 (rows=%v)", len(got), got)
	}
	if got[0].UserID != 7 || got[0].Endpoint != endpoint {
		t.Fatalf("remaining row = %+v, want member row", got[0])
	}
}

func TestUnsubscribeGuestOwner(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Subscription{UserID: 0, Endpoint: "https://push.example/ep/guest"},
	)
	svc := New(store)

	// user_id=0 is a valid owner (anonymous); unsubscribe on it works.
	if err := svc.Unsubscribe(ctx, 0, "https://push.example/ep/guest"); err != nil {
		t.Fatalf("Unsubscribe(guest) err = %v, want nil", err)
	}
	if got := len(store.Snapshot()); got != 0 {
		t.Fatalf("Snapshot() len = %d, want 0", got)
	}
}

func TestUnsubscribeExactEndpointMatch(t *testing.T) {
	ctx := context.Background()
	short := "https://push.example/ep/prefix"
	long := "https://push.example/ep/prefix-extra"
	store := NewMemoryStore(
		Subscription{UserID: 0, Endpoint: short},
		Subscription{UserID: 0, Endpoint: long},
	)
	svc := New(store)

	// Deleting `short` must not delete `long` (exact whole-string match; the
	// uk 191-byte prefix truncation is a storage concern, not a delete concern).
	if err := svc.Unsubscribe(ctx, 0, short); err != nil {
		t.Fatalf("Unsubscribe(short) err = %v, want nil", err)
	}
	got := store.Snapshot()
	if len(got) != 1 {
		t.Fatalf("Snapshot() len = %d, want 1 (rows=%v)", len(got), got)
	}
	if got[0].Endpoint != long {
		t.Fatalf("remaining endpoint = %q, want %q", got[0].Endpoint, long)
	}
}

func TestUnsubscribePropagatesStoreError(t *testing.T) {
	ctx := context.Background()
	svc := New(failingStore{err: errors.New("store down")})

	if err := svc.Unsubscribe(ctx, 0, "https://push.example/ep/1"); err == nil {
		t.Fatalf("Unsubscribe() err = nil, want store error")
	}
}

func TestMemoryStoreDeleteCount(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Subscription{UserID: 0, Endpoint: "https://push.example/ep/1"},
	)

	if n, err := store.Delete(ctx, 0, "https://push.example/ep/1"); err != nil || n != 1 {
		t.Fatalf("Delete(existing) = (%d, %v), want (1, nil)", n, err)
	}
	if n, err := store.Delete(ctx, 0, "https://push.example/ep/1"); err != nil || n != 0 {
		t.Fatalf("Delete(missing) = (%d, %v), want (0, nil)", n, err)
	}
}

// failingStore is a Store double whose Delete always returns err.
type failingStore struct {
	err error
}

func (f failingStore) Delete(_ context.Context, _ int64, _ string) (int64, error) {
	return 0, f.err
}
