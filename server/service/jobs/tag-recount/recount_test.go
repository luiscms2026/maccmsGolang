package tagrecount

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tags"
)

// TestRunRecountsUseCountsFromReferences locks the command surface over the
// authoritative tags.Service.Recount: a referenced tag gets its exact reference
// count (overwriting a stale value) and an unreferenced tag is zeroed. It also
// asserts the command output is the v11 success line and the error is nil.
func TestRunRecountsUseCountsFromReferences(t *testing.T) {
	ctx := context.Background()
	store := tags.NewMemoryStore(
		tags.Tag{ID: 1, Name: "A", Slug: "a", UseCount: 999},
		tags.Tag{ID: 2, Name: "B", Slug: "b", UseCount: 7},
	)
	store.AttachN(1, 3) // A: three references; B: none.

	p, err := NewProcessor(store)
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	out, err := p.Run(ctx)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != SuccessMessage {
		t.Fatalf("output = %q, want %q", out, SuccessMessage)
	}

	a, _, err := store.FindByID(ctx, 1)
	if err != nil {
		t.Fatalf("FindByID(1): %v", err)
	}
	if a.UseCount != 3 {
		t.Fatalf("A use_count = %d, want 3", a.UseCount)
	}
	b, _, err := store.FindByID(ctx, 2)
	if err != nil {
		t.Fatalf("FindByID(2): %v", err)
	}
	if b.UseCount != 0 {
		t.Fatalf("B use_count = %d, want 0 (unreferenced tags must be zeroed)", b.UseCount)
	}
}

// TestRunZeroesStaleCounts pins the zero-out-then-apply ordering through the
// command: a tag whose previous use_count was stale must be zeroed, not left at
// the old value.
func TestRunZeroesStaleCounts(t *testing.T) {
	ctx := context.Background()
	store := tags.NewMemoryStore(tags.Tag{ID: 1, Name: "曾热门", Slug: "ceng-re-men", UseCount: 42})

	p, err := NewProcessor(store)
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	if _, err := p.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	got, found, err := store.FindByID(ctx, 1)
	if err != nil || !found {
		t.Fatalf("FindByID(1): found=%v err=%v", found, err)
	}
	if got.UseCount != 0 {
		t.Fatalf("unreferenced tag use_count = %d, want 0", got.UseCount)
	}
}

// TestRunIdempotent pins that a second run over unchanged references yields the
// same use_count (no drift, no double counting).
func TestRunIdempotent(t *testing.T) {
	ctx := context.Background()
	store := tags.NewMemoryStore(
		tags.Tag{ID: 1, Name: "A", Slug: "a", UseCount: 0},
		tags.Tag{ID: 2, Name: "B", Slug: "b", UseCount: 99},
	)
	store.AttachN(1, 4)
	store.AttachN(2, 1)

	p, err := NewProcessor(store)
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	first, err := p.Run(ctx)
	if err != nil {
		t.Fatalf("first Run: %v", err)
	}
	second, err := p.Run(ctx)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if first != second {
		t.Fatalf("outputs differ: first=%q second=%q", first, second)
	}
	for _, tc := range []struct {
		id   int32
		want int32
	}{{1, 4}, {2, 1}} {
		got, _, err := store.FindByID(ctx, tc.id)
		if err != nil {
			t.Fatalf("FindByID(%d): %v", tc.id, err)
		}
		if got.UseCount != tc.want {
			t.Fatalf("tag %d use_count = %d after two runs, want %d", tc.id, got.UseCount, tc.want)
		}
	}
}

// TestRunIgnoresOrphanReferences mirrors v11 recount's UPDATE ... WHERE id
// hitting zero rows: a content_tag reference to a tag_id that no longer exists
// must be ignored — not create a phantom tag, not fail the recount, and not
// affect any existing tag's count.
func TestRunIgnoresOrphanReferences(t *testing.T) {
	ctx := context.Background()
	store := tags.NewMemoryStore(tags.Tag{ID: 1, Name: "A", Slug: "a", UseCount: 0})
	store.AttachN(1, 2)
	store.AttachN(9999, 5) // orphan: no tag with id 9999.

	p, err := NewProcessor(store)
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	if _, err := p.Run(ctx); err != nil {
		t.Fatalf("Run with orphan reference: %v, want nil", err)
	}
	if _, found, err := store.FindByID(ctx, 9999); err != nil || found {
		t.Fatalf("orphan reference must not create a tag: found=%v err=%v", found, err)
	}
	got, _, err := store.FindByID(ctx, 1)
	if err != nil {
		t.Fatalf("FindByID(1): %v", err)
	}
	if got.UseCount != 2 {
		t.Fatalf("tag 1 use_count = %d, want 2 (orphan ignored)", got.UseCount)
	}
}

// errStore wraps a tags.Store and injects configurable failures on the two
// recount methods. It pins the fail-closed contract: a persistence error is
// returned verbatim and never rewritten into a success. The remaining tags.Store
// methods are promoted from the embedded delegate (unused by recount).
type errStore struct {
	tags.Store
	countErr error
	setErr   error
}

func (e *errStore) CountReferences(ctx context.Context) (map[int32]int32, error) {
	if e.countErr != nil {
		return nil, e.countErr
	}
	return e.Store.CountReferences(ctx)
}

func (e *errStore) SetUseCounts(ctx context.Context, counts map[int32]int32) error {
	if e.setErr != nil {
		return e.setErr
	}
	return e.Store.SetUseCounts(ctx, counts)
}

// TestRunPropagatesStoreErrors pins fail-closed: a failure reading the
// reference counts, or writing the use counts, is surfaced verbatim (the
// command layer maps a non-nil error to a non-zero exit code), never swallowed.
func TestRunPropagatesStoreErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("count_references_error", func(t *testing.T) {
		boom := errors.New("content_tag read failed")
		p, err := NewProcessor(&errStore{Store: tags.NewMemoryStore(), countErr: boom})
		if err != nil {
			t.Fatalf("NewProcessor: %v", err)
		}
		_, err = p.Run(ctx)
		if !errors.Is(err, boom) {
			t.Fatalf("Run err = %v, want the raw CountReferences error", err)
		}
	})

	t.Run("set_use_counts_error", func(t *testing.T) {
		boom := errors.New("tag write failed")
		p, err := NewProcessor(&errStore{Store: tags.NewMemoryStore(), setErr: boom})
		if err != nil {
			t.Fatalf("NewProcessor: %v", err)
		}
		_, err = p.Run(ctx)
		if !errors.Is(err, boom) {
			t.Fatalf("Run err = %v, want the raw SetUseCounts error", err)
		}
	})
}

// TestNewProcessorNilStoreFailsClosed pins that a nil/unwired store is a
// visible construction failure (ErrStoreUnsupported → non-zero exit), never a
// silent no-op or a faked success.
func TestNewProcessorNilStoreFailsClosed(t *testing.T) {
	if _, err := NewProcessor(nil); !errors.Is(err, ErrStoreUnsupported) {
		t.Fatalf("NewProcessor(nil) err = %v, want ErrStoreUnsupported", err)
	}
}

// TestRunNilReceiverFailsClosed pins the defensive nil-receiver path so a zero
// Processor can never panic into a false success.
func TestRunNilReceiverFailsClosed(t *testing.T) {
	var p *Processor
	if _, err := p.Run(context.Background()); !errors.Is(err, ErrStoreUnsupported) {
		t.Fatalf("nil Receiver Run err = %v, want ErrStoreUnsupported", err)
	}
}

// TestRunEmptyStoreSucceeds pins that a store with no tags and no references
// runs successfully (the v11 command prints its success line and returns 0 on
// an empty dictionary) rather than erroring.
func TestRunEmptyStoreSucceeds(t *testing.T) {
	ctx := context.Background()
	p, err := NewProcessor(tags.NewMemoryStore())
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	out, err := p.Run(ctx)
	if err != nil {
		t.Fatalf("Run(empty) = %v, want nil", err)
	}
	if out != SuccessMessage {
		t.Fatalf("output = %q, want %q", out, SuccessMessage)
	}
}
