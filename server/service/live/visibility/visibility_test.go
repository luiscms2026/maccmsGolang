package visibility

import (
	"context"
	"errors"
	"testing"
)

func TestStatusValid(t *testing.T) {
	cases := []struct {
		s    Status
		want bool
	}{
		{StatusDisabled, true},
		{StatusEnabled, true},
		{Status(2), false},
		{Status(-1), false},
	}
	for _, c := range cases {
		if got := c.s.Valid(); got != c.want {
			t.Errorf("Status(%d).Valid() = %v, want %v", c.s, got, c.want)
		}
	}
}

// TestVisibleSingleCondition locks the core v11 rule: visibility is exactly
// status==1 — a single condition with no dependence on cate_id, the owning
// category's status, or is_locked. The predicate only accepts Status, so none
// of those columns can leak into the decision.
func TestVisibleSingleCondition(t *testing.T) {
	if !Visible(StatusEnabled) {
		t.Errorf("Visible(StatusEnabled) = false, want true")
	}
	if Visible(StatusDisabled) {
		t.Errorf("Visible(StatusDisabled) = true, want false")
	}
	// Any value outside the two states is not visible (never a fail-open).
	if Visible(Status(2)) {
		t.Errorf("Visible(2) = true, want false")
	}
}

func TestServiceVisibleFoldsMissingAndDisabled(t *testing.T) {
	svc := New(NewMemoryStore(map[uint32]Status{
		1: StatusEnabled,
		2: StatusDisabled,
	}))
	ctx := context.Background()

	// On-shelf channel is visible.
	if got, err := svc.Visible(ctx, 1); err != nil || !got {
		t.Errorf("Visible(1) = (%v, %v), want (true, nil)", got, err)
	}
	// Off-shelf channel is invisible, with no error.
	if got, err := svc.Visible(ctx, 2); err != nil || got {
		t.Errorf("Visible(2) = (%v, %v), want (false, nil)", got, err)
	}
	// A non-existent id is invisible, with no error — v11 does not tell
	// "not exists" apart from "disabled" on the counter path.
	if got, err := svc.Visible(ctx, 999999); err != nil || got {
		t.Errorf("Visible(999999) = (%v, %v), want (false, nil)", got, err)
	}
}

// TestServiceResolveNotFound covers the public detail/hit 404 semantics:
// missing and off-shelf both yield ErrNotFound and are indistinguishable.
func TestServiceResolveNotFound(t *testing.T) {
	svc := New(NewMemoryStore(map[uint32]Status{
		1: StatusEnabled,
		2: StatusDisabled,
	}))
	ctx := context.Background()

	if status, err := svc.Resolve(ctx, 1); err != nil || status != StatusEnabled {
		t.Errorf("Resolve(1) = (%v, %v), want (StatusEnabled, nil)", status, err)
	}
	// Off-shelf → ErrNotFound.
	if _, err := svc.Resolve(ctx, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("Resolve(2) err = %v, want ErrNotFound", err)
	}
	// Missing → ErrNotFound (same as off-shelf).
	if _, err := svc.Resolve(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Errorf("Resolve(999999) err = %v, want ErrNotFound", err)
	}

	if got := Code(ErrNotFound); got != CodeNotFound {
		t.Errorf("Code(ErrNotFound) = %q, want %q", got, CodeNotFound)
	}
	if got := Code(errors.New("other")); got != "" {
		t.Errorf("Code(other) = %q, want empty", got)
	}
}

// errStore always fails, to assert storage failures are passed through and never
// folded into a visibility answer.
type errStore struct{ err error }

func (e errStore) FindStatus(context.Context, uint32) (Status, bool, error) {
	return 0, false, e.err
}

func TestServicePassesThroughStorageErrors(t *testing.T) {
	boom := errors.New("boom")
	svc := New(errStore{err: boom})
	ctx := context.Background()

	if _, err := svc.Visible(ctx, 1); !errors.Is(err, boom) {
		t.Errorf("Visible storage error = %v, want boom", err)
	}
	if _, err := svc.Resolve(ctx, 1); !errors.Is(err, boom) {
		t.Errorf("Resolve storage error = %v, want boom", err)
	}
}
