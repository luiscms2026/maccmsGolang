package content

import (
	"context"
	"errors"
	"testing"
	"time"
)

// AllEntities is the six catalog content entities the shared service covers, in
// a stable order for table-driven tests.
var AllEntities = []Entity{Art, Manga, Actor, Role, Topic, Website}

func fixedNow() time.Time {
	return time.Date(2026, 12, 15, 21, 17, 0, 0, time.UTC)
}

func at(t time.Time) *time.Time { return &t }

// newSvc returns a service with a deterministic recycle clock plus its store.
func newSvc() (*Service, *MemoryStore) {
	store := NewMemoryStore()
	svc := New(store)
	svc.now = fixedNow
	return svc, store
}

// TestD03 is the D03 domain entry for the shared recycle-bin slice. The
// recycle/restore/delete acceptance is not numbered in the spec's G01–G07
// list (cases.tsv), so it is recorded as supplementary item N01: recycle makes
// a content row invisible to the front end and restore returns it to the exact
// prior state; a physical-delete batch that contains a live (non-recycled)
// row is rejected all-or-nothing with the entity's not_in_recycle code and
// nothing is deleted. It runs the same two acceptance scenarios so
// `-run '^TestD03$'` reports real run/pass events instead of an empty match.
func TestD03(t *testing.T) {
	t.Run("N01", func(t *testing.T) {
		t.Run("recycle_hides_then_restore_shows", TestRecycleThenRestoreFlipsVisibility)
		t.Run("delete_rejects_whole_batch_when_live", TestDeleteRejectsWholeBatchWhenAnyLive)
	})
}

func TestRecycled(t *testing.T) {
	now := fixedNow()
	if Recycled(nil) {
		t.Fatal("Recycled(nil) = true, want false")
	}
	if !Recycled(&now) {
		t.Fatal("Recycled(&now) = false, want true")
	}
}

func TestVisible(t *testing.T) {
	now := fixedNow()
	cases := []struct {
		name       string
		status     int8
		recycledAt *time.Time
		want       bool
	}{
		{"enabled and not recycled", 1, nil, true},
		{"enabled but recycled", 1, &now, false},
		{"disabled and not recycled", 0, nil, false},
		{"disabled and recycled", 0, &now, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Visible(c.status, c.recycledAt); got != c.want {
				t.Fatalf("Visible(%d, %v) = %v, want %v", c.status, c.recycledAt, got, c.want)
			}
		})
	}
}

// TestEntityTable pins the six entity descriptors against the v11 table
// name / MeiliMid / not_in_recycle machine code triples.
func TestEntityTable(t *testing.T) {
	want := []struct {
		e    Entity
		name string
		mid  int8
		code string
	}{
		{Art, "art", MidArt, CodeArtNotInRecycle},
		{Manga, "manga", MidManga, CodeMangaNotInRecycle},
		{Actor, "actor", MidActor, CodeActorNotInRecycle},
		{Role, "role", MidRole, CodeRoleNotInRecycle},
		{Topic, "topic", MidTopic, CodeTopicNotInRecycle},
		{Website, "website", MidWebsite, CodeWebsiteNotInRecycle},
	}
	for _, w := range want {
		if w.e.Name != w.name || w.e.Mid != w.mid || w.e.NotInRecycle != w.code {
			t.Errorf("entity %+v: got (name=%q mid=%d code=%q), want (name=%q mid=%d code=%q)",
				w.e, w.e.Name, w.e.Mid, w.e.NotInRecycle, w.name, w.mid, w.code)
		}
	}
}

func TestRecycleSetsTimestampOnNonRecycledRows(t *testing.T) {
	svc, store := newSvc()
	store.Add("art", Row{ID: 1, Status: 1}, Row{ID: 2, Status: 0})

	got, err := svc.Recycle(context.Background(), Art, []int32{1, 2})
	if err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	if got != 2 {
		t.Fatalf("Recycle count = %d, want 2", got)
	}
	for _, id := range []int32{1, 2} {
		r := store.rows["art"][id]
		if r.RecycledAt == nil {
			t.Fatalf("row %d recycled_at = nil, want set", id)
		}
		if !r.RecycledAt.Equal(fixedNow()) {
			t.Fatalf("row %d recycled_at = %v, want %v", id, r.RecycledAt, fixedNow())
		}
	}
}

func TestRecycleIgnoresAlreadyRecycledAndMissing(t *testing.T) {
	already := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, store := newSvc()
	store.Add("actor",
		Row{ID: 1, Status: 1},
		Row{ID: 2, Status: 1, RecycledAt: at(already)},
	)

	got, err := svc.Recycle(context.Background(), Actor, []int32{1, 2, 99})
	if err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	if got != 1 {
		t.Fatalf("Recycle count = %d, want 1", got)
	}
	if !store.rows["actor"][2].RecycledAt.Equal(already) {
		t.Fatalf("row 2 recycled_at changed to %v, want unchanged %v", store.rows["actor"][2].RecycledAt, already)
	}
}

func TestRecycleIsIdempotent(t *testing.T) {
	svc, _ := newSvc()
	svc.store.(*MemoryStore).Add("topic", Row{ID: 7, Status: 1})
	ctx := context.Background()

	if n, err := svc.Recycle(ctx, Topic, []int32{7}); err != nil || n != 1 {
		t.Fatalf("first Recycle = (%d, %v), want (1, nil)", n, err)
	}
	if n, err := svc.Recycle(ctx, Topic, []int32{7}); err != nil || n != 0 {
		t.Fatalf("second Recycle = (%d, %v), want (0, nil)", n, err)
	}
}

func TestRecycleEmptyIDs(t *testing.T) {
	svc, _ := newSvc()
	svc.store.(*MemoryStore).Add("art", Row{ID: 1, Status: 1})
	if n, err := svc.Recycle(context.Background(), Art, nil); err != nil || n != 0 {
		t.Fatalf("Recycle(nil) = (%d, %v), want (0, nil)", n, err)
	}
}

func TestRestoreClearsRecycledAt(t *testing.T) {
	now := fixedNow()
	svc, store := newSvc()
	store.Add("role",
		Row{ID: 1, Status: 1, RecycledAt: at(now)},
		Row{ID: 2, Status: 1}, // visible -> untouched
	)

	got, err := svc.Restore(context.Background(), Role, []int32{1, 2, 99})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got != 1 {
		t.Fatalf("Restore count = %d, want 1", got)
	}
	if store.rows["role"][1].RecycledAt != nil {
		t.Fatalf("row 1 recycled_at = %v, want nil", store.rows["role"][1].RecycledAt)
	}
	if store.rows["role"][2].RecycledAt != nil {
		t.Fatalf("row 2 recycled_at = %v, want nil (was already nil)", store.rows["role"][2].RecycledAt)
	}
}

func TestRestoreIsIdempotent(t *testing.T) {
	now := fixedNow()
	svc, _ := newSvc()
	svc.store.(*MemoryStore).Add("manga", Row{ID: 3, Status: 1, RecycledAt: at(now)})
	ctx := context.Background()

	if n, err := svc.Restore(ctx, Manga, []int32{3}); err != nil || n != 1 {
		t.Fatalf("first Restore = (%d, %v), want (1, nil)", n, err)
	}
	if n, err := svc.Restore(ctx, Manga, []int32{3}); err != nil || n != 0 {
		t.Fatalf("second Restore = (%d, %v), want (0, nil)", n, err)
	}
}

func TestRestoreEmptyIDs(t *testing.T) {
	svc, _ := newSvc()
	svc.store.(*MemoryStore).Add("topic", Row{ID: 1, Status: 1, RecycledAt: at(fixedNow())})
	if n, err := svc.Restore(context.Background(), Topic, nil); err != nil || n != 0 {
		t.Fatalf("Restore(nil) = (%d, %v), want (0, nil)", n, err)
	}
}

func TestDeleteRemovesOnlyRecycledRows(t *testing.T) {
	now := fixedNow()
	svc, store := newSvc()
	store.Add("topic",
		Row{ID: 1, Status: 1, RecycledAt: at(now)},
		Row{ID: 2, Status: 1, RecycledAt: at(now)},
	)

	got, err := svc.Delete(context.Background(), Topic, []int32{1, 99})
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got != 1 {
		t.Fatalf("Delete count = %d, want 1", got)
	}
	if _, ok := store.rows["topic"][1]; ok {
		t.Fatalf("row 1 still present, want physically deleted")
	}
	if _, ok := store.rows["topic"][2]; !ok {
		t.Fatalf("row 2 missing, want untouched")
	}
}

func TestDeleteMissingOnlyReturnsZero(t *testing.T) {
	svc, _ := newSvc()
	svc.store.(*MemoryStore).Add("art", Row{ID: 1, Status: 1})
	got, err := svc.Delete(context.Background(), Art, []int32{404, 405})
	if err != nil {
		t.Fatalf("Delete(missing) error = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("Delete(missing) count = %d, want 0", got)
	}
}

func TestDeleteEmptyIDs(t *testing.T) {
	svc, _ := newSvc()
	got, err := svc.Delete(context.Background(), Art, nil)
	if err != nil {
		t.Fatalf("Delete(nil) error = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("Delete(nil) count = %d, want 0", got)
	}
}

// TestDeleteRejectsWholeBatchWhenAnyLive covers the core negative case: a
// physical-delete batch containing a live (non-recycled) row is rejected
// all-or-nothing with the entity's not_in_recycle code, and not even the
// already-recycled rows in the batch are deleted.
func TestDeleteRejectsWholeBatchWhenAnyLive(t *testing.T) {
	now := fixedNow()
	ctx := context.Background()

	for _, e := range AllEntities {
		svc, store := newSvc()
		store.Add(e.Name,
			Row{ID: 1, Status: 1, RecycledAt: at(now)},
			Row{ID: 2, Status: 1}, // live -> triggers all-or-nothing reject
		)

		_, err := svc.Delete(ctx, e, []int32{1, 2})
		if NotInRecycleCode(err) != e.NotInRecycle {
			t.Fatalf("%s: Delete([1,2]) code = %q, err = %v; want %q",
				e.Name, NotInRecycleCode(err), err, e.NotInRecycle)
		}
		if _, ok := store.rows[e.Name][1]; !ok {
			t.Fatalf("%s: row 1 was deleted despite batch reject", e.Name)
		}
		if _, ok := store.rows[e.Name][2]; !ok {
			t.Fatalf("%s: row 2 missing", e.Name)
		}

		// Re-running over only the recycled row still works: nothing was
		// consumed by the rejected batch.
		n, err := svc.Delete(ctx, e, []int32{1})
		if err != nil {
			t.Fatalf("%s: Delete([1]) after reject: %v", e.Name, err)
		}
		if n != 1 {
			t.Fatalf("%s: Delete([1]) = %d, want 1", e.Name, n)
		}
	}
}

// TestRecycleThenRestoreFlipsVisibility covers the acceptance "文章/演员/专题
// 回收后前台不可见、恢复后一致" and extends it to all six entities: after
// Recycle the row is no longer Visible even though status=1; after Restore the
// row is Visible again with its id and status unchanged.
func TestRecycleThenRestoreFlipsVisibility(t *testing.T) {
	ctx := context.Background()

	for _, e := range AllEntities {
		svc, store := newSvc()
		store.Add(e.Name, Row{ID: 10, Status: 1})

		if !Visible(1, nil) {
			t.Fatalf("%s: sanity: enabled+not-recycled must be visible", e.Name)
		}

		if _, err := svc.Recycle(ctx, e, []int32{10}); err != nil {
			t.Fatalf("%s: Recycle: %v", e.Name, err)
		}
		row := store.rows[e.Name][10]
		if row.RecycledAt == nil {
			t.Fatalf("%s: row 10 not recycled after Recycle", e.Name)
		}
		if Visible(row.Status, row.RecycledAt) {
			t.Fatalf("%s: Visible after recycle = true, want false", e.Name)
		}

		if _, err := svc.Restore(ctx, e, []int32{10}); err != nil {
			t.Fatalf("%s: Restore: %v", e.Name, err)
		}
		row = store.rows[e.Name][10]
		if row.RecycledAt != nil {
			t.Fatalf("%s: row 10 recycled_at = %v after Restore, want nil", e.Name, row.RecycledAt)
		}
		if row.ID != 10 || row.Status != 1 {
			t.Fatalf("%s: row after restore = %+v, want id=10 status=1", e.Name, row)
		}
		if !Visible(row.Status, row.RecycledAt) {
			t.Fatalf("%s: Visible after restore = false, want true", e.Name)
		}
	}
}

func TestNotInRecycleCode(t *testing.T) {
	if got := NotInRecycleCode(&NotInRecycleError{Code: CodeArtNotInRecycle}); got != CodeArtNotInRecycle {
		t.Fatalf("NotInRecycleCode(NotInRecycleError) = %q, want %q", got, CodeArtNotInRecycle)
	}
	if got := NotInRecycleCode(errors.New("other")); got != "" {
		t.Fatalf("NotInRecycleCode(other) = %q, want empty", got)
	}
	if got := NotInRecycleCode(nil); got != "" {
		t.Fatalf("NotInRecycleCode(nil) = %q, want empty", got)
	}
}

// failingStore returns a fixed error from every method, simulating a storage
// failure (e.g. DB unreachable) for the error-propagation test.
type failingStore struct {
	err error
}

func (f failingStore) Recycle(context.Context, string, []int32, time.Time) (int64, error) {
	return 0, f.err
}
func (f failingStore) Restore(context.Context, string, []int32) (int64, error) {
	return 0, f.err
}
func (f failingStore) PurgeRecycled(context.Context, string, []int32) ([]Purged, bool, error) {
	return nil, false, f.err
}

func TestStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(failingStore{err: boom})
	ctx := context.Background()

	if _, err := svc.Recycle(ctx, Art, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Recycle error = %v, want %v", err, boom)
	}
	if _, err := svc.Restore(ctx, Art, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Restore error = %v, want %v", err, boom)
	}
	if _, err := svc.Delete(ctx, Art, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Delete error = %v, want %v", err, boom)
	}
}
