package roles

import (
	"context"
	"errors"
	"testing"
)

func absent() ID { return ID{State: StateAbsent} }
func nullID() ID { return ID{State: StateNull} }
func setID(v uint32) ID {
	return ID{State: StateSet, Value: v}
}

func ctx() context.Context { return context.Background() }

// vodOK / actorOK are synthetic existence hooks. All ids are synthetic.
func vodOK(id uint32) VodExists {
	return func(_ context.Context, got uint32) (bool, error) { return got == id, nil }
}

func actorOK(id uint32) ActorExists {
	return func(_ context.Context, got uint32) (bool, error) { return got == id, nil }
}

func neverExists() (VodExists, ActorExists) {
	none := func(_ context.Context, _ uint32) (bool, error) { return false, nil }
	return none, none
}

func TestResolveVodIDCreateAbsentFails(t *testing.T) {
	svc := New(nil, nil)
	_, err := svc.ResolveVodID(ctx(), absent(), nil)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("ResolveVodID() err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeValidationFailed)
	}
}

func TestResolveVodIDCreateNullFails(t *testing.T) {
	svc := New(nil, nil)
	_, err := svc.ResolveVodID(ctx(), nullID(), nil)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("ResolveVodID() err = %v, want ErrValidationFailed", err)
	}
}

func TestResolveVodIDCreateZeroFails(t *testing.T) {
	svc := New(nil, nil)
	_, err := svc.ResolveVodID(ctx(), setID(0), nil)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("ResolveVodID() err = %v, want ErrValidationFailed", err)
	}
}

func TestResolveVodIDCreateValid(t *testing.T) {
	svc := New(vodOK(42), nil)
	got, err := svc.ResolveVodID(ctx(), setID(42), nil)
	if err != nil {
		t.Fatalf("ResolveVodID() err = %v, want nil", err)
	}
	if got != 42 {
		t.Fatalf("ResolveVodID() = %d, want 42", got)
	}
}

func TestResolveVodIDCreateMissingRow(t *testing.T) {
	vod, _ := neverExists()
	svc := New(vod, nil)
	_, err := svc.ResolveVodID(ctx(), setID(42), nil)
	if !errors.Is(err, ErrVodInvalid) {
		t.Fatalf("ResolveVodID() err = %v, want ErrVodInvalid", err)
	}
	if Code(err) != CodeRoleVodInvalid {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeRoleVodInvalid)
	}
}

func TestResolveVodIDNilHookSkipsLookup(t *testing.T) {
	// Contract/pure-test mode: without a DB adapter the existence check is
	// skipped, matching the relations package's nil Exists hook.
	svc := New(nil, nil)
	got, err := svc.ResolveVodID(ctx(), setID(7), nil)
	if err != nil {
		t.Fatalf("ResolveVodID() err = %v, want nil", err)
	}
	if got != 7 {
		t.Fatalf("ResolveVodID() = %d, want 7", got)
	}
}

func TestResolveVodIDUpdateAbsentKeepsExisting(t *testing.T) {
	svc := New(nil, nil)
	existing := &Links{VodID: 42, ActorID: 3}
	got, err := svc.ResolveVodID(ctx(), absent(), existing)
	if err != nil {
		t.Fatalf("ResolveVodID() err = %v, want nil", err)
	}
	if got != 42 {
		t.Fatalf("ResolveVodID() = %d, want keep existing 42", got)
	}
}

func TestResolveVodIDUpdateNullFails(t *testing.T) {
	svc := New(nil, nil)
	existing := &Links{VodID: 42, ActorID: 3}
	if _, err := svc.ResolveVodID(ctx(), nullID(), existing); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("ResolveVodID() err = %v, want ErrValidationFailed", err)
	}
}

func TestResolveVodIDHookErrorPropagated(t *testing.T) {
	sentinel := errors.New("db down")
	svc := New(func(_ context.Context, _ uint32) (bool, error) { return false, sentinel }, nil)
	if _, err := svc.ResolveVodID(ctx(), setID(1), nil); !errors.Is(err, sentinel) {
		t.Fatalf("ResolveVodID() err = %v, want sentinel", err)
	}
}

func TestResolveActorIDCreateAbsentDefaultsZero(t *testing.T) {
	svc := New(nil, nil)
	got, err := svc.ResolveActorID(ctx(), absent(), nil)
	if err != nil {
		t.Fatalf("ResolveActorID() err = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("ResolveActorID() = %d, want 0", got)
	}
}

func TestResolveActorIDCreateNullDefaultsZero(t *testing.T) {
	svc := New(nil, nil)
	got, err := svc.ResolveActorID(ctx(), nullID(), nil)
	if err != nil {
		t.Fatalf("ResolveActorID() err = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("ResolveActorID() = %d, want 0", got)
	}
}

func TestResolveActorIDCreateZeroFails(t *testing.T) {
	svc := New(nil, nil)
	if _, err := svc.ResolveActorID(ctx(), setID(0), nil); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("ResolveActorID() err = %v, want ErrValidationFailed", err)
	}
}

func TestResolveActorIDCreateValid(t *testing.T) {
	svc := New(nil, actorOK(9))
	got, err := svc.ResolveActorID(ctx(), setID(9), nil)
	if err != nil {
		t.Fatalf("ResolveActorID() err = %v, want nil", err)
	}
	if got != 9 {
		t.Fatalf("ResolveActorID() = %d, want 9", got)
	}
}

func TestResolveActorIDCreateMissingRow(t *testing.T) {
	_, actor := neverExists()
	svc := New(nil, actor)
	_, err := svc.ResolveActorID(ctx(), setID(9), nil)
	if !errors.Is(err, ErrActorInvalid) {
		t.Fatalf("ResolveActorID() err = %v, want ErrActorInvalid", err)
	}
	if Code(err) != CodeRoleActorInvalid {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeRoleActorInvalid)
	}
}

func TestResolveActorIDUpdateAbsentKeepsExisting(t *testing.T) {
	svc := New(nil, nil)
	existing := &Links{VodID: 42, ActorID: 3}
	got, err := svc.ResolveActorID(ctx(), absent(), existing)
	if err != nil {
		t.Fatalf("ResolveActorID() err = %v, want nil", err)
	}
	if got != 3 {
		t.Fatalf("ResolveActorID() = %d, want keep existing 3", got)
	}
}

func TestResolveActorIDUpdateNullResetsZero(t *testing.T) {
	svc := New(nil, nil)
	existing := &Links{VodID: 42, ActorID: 3}
	got, err := svc.ResolveActorID(ctx(), nullID(), existing)
	if err != nil {
		t.Fatalf("ResolveActorID() err = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("ResolveActorID() = %d, want 0 after null reset", got)
	}
}

func TestResolveVodBeforeActor(t *testing.T) {
	// Both links fail; vod_id is resolved first, so its error wins even though
	// actor_id is also invalid (RoleService::persist ordering).
	vod, actor := neverExists()
	svc := New(vod, actor)
	_, err := svc.Resolve(ctx(), Input{VodID: setID(42), ActorID: setID(9)}, nil)
	if !errors.Is(err, ErrVodInvalid) {
		t.Fatalf("Resolve() err = %v, want ErrVodInvalid (vod first)", err)
	}
}

func TestResolveSuccess(t *testing.T) {
	svc := New(vodOK(42), actorOK(9))
	got, err := svc.Resolve(ctx(), Input{VodID: setID(42), ActorID: setID(9)}, nil)
	if err != nil {
		t.Fatalf("Resolve() err = %v, want nil", err)
	}
	if got != (Links{VodID: 42, ActorID: 9}) {
		t.Fatalf("Resolve() = %+v, want {42 9}", got)
	}
}

func TestResolveUpdateDefaultsAndKeep(t *testing.T) {
	// A partial update: vod_id keeps its existing value, actor_id is reset to
	// 0 via explicit null. Both happen without existence lookups.
	svc := New(vodOK(42), actorOK(9))
	existing := &Links{VodID: 42, ActorID: 9}
	got, err := svc.Resolve(ctx(), Input{VodID: absent(), ActorID: nullID()}, existing)
	if err != nil {
		t.Fatalf("Resolve() err = %v, want nil", err)
	}
	if got != (Links{VodID: 42, ActorID: 0}) {
		t.Fatalf("Resolve() = %+v, want {42 0}", got)
	}
}

func TestCodeUnknown(t *testing.T) {
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(unknown) = %q, want empty", got)
	}
}
