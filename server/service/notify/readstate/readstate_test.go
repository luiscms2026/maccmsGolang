package readstate

import (
	"context"
	"errors"
	"testing"
	"time"
)

func broadcast(id int64) Notify {
	return Notify{ID: id, UserID: 0, IsRead: false}
}

func targeted(id, userID int64) Notify {
	return Notify{ID: id, UserID: userID, IsRead: false}
}

func TestBroadcastRead(t *testing.T) {
	cases := []struct {
		name       string
		globalRead bool
		hasRow     bool
		want       bool
	}{
		{"neither", false, false, false},
		{"admin-set-global-read", true, false, true},
		{"member-has-row", false, true, true},
		{"both", true, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := BroadcastRead(c.globalRead, c.hasRow); got != c.want {
				t.Fatalf("BroadcastRead(%v,%v) = %v, want %v", c.globalRead, c.hasRow, got, c.want)
			}
		})
	}
}

func TestCodeHelper(t *testing.T) {
	if got := Code(&Error{Code: CodeNotFound}); got != CodeNotFound {
		t.Fatalf("Code() = %q, want %q", got, CodeNotFound)
	}
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want empty", got)
	}
	if got := Code(context.Canceled); got != "" {
		t.Fatalf("Code(non-Error) = %q, want empty", got)
	}
}

func TestMarkReadTargeted(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(targeted(10, 7))
	svc := New(store)

	if err := svc.MarkRead(ctx, 7, 10); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	ns, _ := store.Snapshot()
	if !ns[0].IsRead {
		t.Fatal("targeted notify.is_read should be set to true")
	}
}

func TestMarkReadBroadcastIdempotent(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(broadcast(10))
	svc := New(store)

	if err := svc.MarkRead(ctx, 7, 10); err != nil {
		t.Fatalf("MarkRead(1): %v", err)
	}
	if err := svc.MarkRead(ctx, 7, 10); err != nil {
		t.Fatalf("MarkRead(2): %v", err)
	}

	ns, rs := store.Snapshot()
	if len(ns) != 1 {
		t.Fatalf("broadcast must stay one notify row, got %d", len(ns))
	}
	if len(rs) != 1 {
		t.Fatalf("repeated mark must not create a second notify_read row, got %d", len(rs))
	}
	if rs[0].UserID != 7 || rs[0].NotifyID != 10 {
		t.Fatalf("unexpected read row: %+v", rs[0])
	}
}

func TestMarkReadNotFound(t *testing.T) {
	ctx := context.Background()

	t.Run("missing id", func(t *testing.T) {
		svc := New(NewMemoryStore(broadcast(1)))
		if err := svc.MarkRead(ctx, 7, 999); Code(err) != CodeNotFound {
			t.Fatalf("MarkRead(missing) err=%v, want code %q", err, CodeNotFound)
		}
	})

	t.Run("someone else's targeted", func(t *testing.T) {
		svc := New(NewMemoryStore(targeted(10, 8)))
		if err := svc.MarkRead(ctx, 7, 10); Code(err) != CodeNotFound {
			t.Fatalf("MarkRead(other's) err=%v, want code %q", err, CodeNotFound)
		}
	})
}

func TestMarkAllRead(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		targeted(1, 7),
		targeted(2, 7),
		broadcast(3),
		broadcast(4),
	)
	svc := New(store)

	// Pre-read one broadcast so MarkAllRead must not touch it.
	if err := svc.MarkRead(ctx, 7, 3); err != nil {
		t.Fatalf("seed MarkRead: %v", err)
	}

	if err := svc.MarkAllRead(ctx, 7); err != nil {
		t.Fatalf("MarkAllRead: %v", err)
	}

	ns, rs := store.Snapshot()
	for _, n := range ns {
		if n.UserID == 7 && !n.IsRead {
			t.Fatalf("targeted notify %d should be read", n.ID)
		}
	}
	// Reads: broadcast 3 (seeded) + broadcast 4 (MarkAllRead) = 2 rows, no dup.
	if len(rs) != 2 {
		t.Fatalf("expected 2 notify_read rows, got %d: %+v", len(rs), rs)
	}

	// Repeated MarkAllRead stays idempotent.
	if err := svc.MarkAllRead(ctx, 7); err != nil {
		t.Fatalf("MarkAllRead(2): %v", err)
	}
	_, rs = store.Snapshot()
	if len(rs) != 2 {
		t.Fatalf("repeated MarkAllRead must not duplicate rows, got %d", len(rs))
	}
}

func TestUnreadCount(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		targeted(1, 7),
		targeted(2, 7),
		broadcast(3),
		broadcast(4),
	)
	svc := New(store)

	if got, err := svc.UnreadCount(ctx, 7); err != nil || got != 4 {
		t.Fatalf("UnreadCount = %d, %v; want 4", got, err)
	}

	if err := svc.MarkRead(ctx, 7, 1); err != nil {
		t.Fatalf("MarkRead targeted: %v", err)
	}
	if got, _ := svc.UnreadCount(ctx, 7); got != 3 {
		t.Fatalf("after targeted read UnreadCount = %d, want 3", got)
	}

	if err := svc.MarkRead(ctx, 7, 3); err != nil {
		t.Fatalf("MarkRead broadcast: %v", err)
	}
	if got, _ := svc.UnreadCount(ctx, 7); got != 2 {
		t.Fatalf("after broadcast read UnreadCount = %d, want 2", got)
	}

	// Admin sets broadcast 4 as whole-site read: is_read=1 -> unread drops.
	store.mu.Lock()
	n := store.notifies[4]
	n.IsRead = true
	store.notifies[4] = n
	store.mu.Unlock()
	if got, _ := svc.UnreadCount(ctx, 7); got != 1 {
		t.Fatalf("after admin whole-site read UnreadCount = %d, want 1", got)
	}
}

// TestUnreadBroadcastIDsInterleaved reproduces the v11 P1-1 regression: with
// recent broadcasts read and earlier ones unread, the unread set must still
// contain exactly the earlier broadcasts (NOT EXISTS must be applied at the
// store level, not by skipping already-read rows after taking a time window).
func TestUnreadBroadcastIDsInterleaved(t *testing.T) {
	ctx := context.Background()
	notifies := make([]Notify, 0, 15)
	for i := int64(1); i <= 15; i++ {
		notifies = append(notifies, broadcast(i))
	}
	store := NewMemoryStore(notifies...)
	svc := New(store)

	// Recent 10 (ids 6..15) read, earliest 5 (ids 1..5) left unread.
	for i := int64(6); i <= 15; i++ {
		if err := svc.MarkRead(ctx, 7, i); err != nil {
			t.Fatalf("MarkRead(%d): %v", i, err)
		}
	}

	ids, err := store.UnreadBroadcastIDs(ctx, 7)
	if err != nil {
		t.Fatalf("UnreadBroadcastIDs: %v", err)
	}
	if len(ids) != 5 {
		t.Fatalf("unread broadcast ids = %v, want exactly 5", ids)
	}
	for i, id := range ids {
		if id != int64(i+1) {
			t.Fatalf("unread ids = %v, want [1 2 3 4 5]", ids)
		}
	}

	if got, _ := svc.UnreadCount(ctx, 7); got != 5 {
		t.Fatalf("UnreadCount = %d, want 5", got)
	}
}

// errStore is a Store stub whose every method fails with the same error. It
// pins the failure-path contract of the slice: a persistence error is returned
// verbatim and never rewritten into the not_found machine code, so the HTTP
// adapter maps it to 500 (not 404), exactly like v11's non-404 catch.
type errStore struct{ err error }

func (e *errStore) FindAccessible(context.Context, int64, int64) (*Notify, bool, error) {
	return nil, false, e.err
}
func (e *errStore) MarkTargetedRead(context.Context, int64, int64) error { return e.err }
func (e *errStore) MarkAllTargetedRead(context.Context, int64) error     { return e.err }
func (e *errStore) UpsertRead(context.Context, int64, int64, string) error {
	return e.err
}
func (e *errStore) InsertReads(context.Context, int64, []int64, string) error {
	return e.err
}
func (e *errStore) UnreadBroadcastIDs(context.Context, int64) ([]int64, error) {
	return nil, e.err
}
func (e *errStore) CountTargetedUnread(context.Context, int64) (int, error)  { return 0, e.err }
func (e *errStore) CountBroadcastUnread(context.Context, int64) (int, error) { return 0, e.err }

// TestServicePropagatesStoreErrors regresses the failure path where the store
// fails: MarkRead/MarkAllRead/UnreadCount must surface the underlying error as
// a non-not_found failure (v11 distinguishes "no row" 404 from a store 500).
func TestServicePropagatesStoreErrors(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(&errStore{err: boom})
	ctx := context.Background()

	if err := svc.MarkRead(ctx, 7, 10); err != boom {
		t.Fatalf("MarkRead store error = %v, want the raw error (not a machine code)", err)
	}
	if err := svc.MarkAllRead(ctx, 7); err != boom {
		t.Fatalf("MarkAllRead store error = %v, want the raw error (not a machine code)", err)
	}
	if _, err := svc.UnreadCount(ctx, 7); err != boom {
		t.Fatalf("UnreadCount store error = %v, want the raw error (not a machine code)", err)
	}
}

// TestReadAtFormat pins the persisted datetime format to v11's.
func TestReadAtFormat(t *testing.T) {
	fixed := time.Date(2026, 12, 15, 20, 30, 45, 0, time.UTC)
	svc := New(NewMemoryStore(broadcast(1)))
	svc.now = func() time.Time { return fixed }

	if got := svc.readAt(); got != "2026-12-15 20:30:45" {
		t.Fatalf("readAt() = %q, want v11 format", got)
	}
}
