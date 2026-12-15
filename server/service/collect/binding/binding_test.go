package binding

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestCode(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{ErrNotFound, CodeNotFound},
		{ErrBindingTypeInvalid, CodeBindingTypeInvalid},
		{errors.New("other"), ""},
		{nil, ""},
	}
	for _, tt := range tests {
		if got := Code(tt.err); got != tt.want {
			t.Errorf("Code(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestBindMany(t *testing.T) {
	ctx := context.Background()

	t.Run("valid target binds and overwrites", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, map[string]int64{"r1": 5})
		store.SeedType(10, 1)
		store.SeedType(11, 1)
		svc := New(store)

		got, err := svc.BindMany(ctx, 1, map[string]int64{"r1": 10, "r2": 11})
		if err != nil {
			t.Fatalf("BindMany error: %v", err)
		}
		want := map[string]int64{"r1": 10, "r2": 11}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("BindMany = %v, want %v", got, want)
		}
	})

	t.Run("rejects missing type", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, nil)
		store.SeedType(10, 1)
		svc := New(store)

		_, err := svc.BindMany(ctx, 1, map[string]int64{"r1": 99})
		if !errors.Is(err, ErrBindingTypeInvalid) {
			t.Fatalf("BindMany err = %v, want ErrBindingTypeInvalid", err)
		}
	})

	t.Run("rejects wrong mid", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, nil)
		store.SeedType(10, 2) // type belongs to mid 2, collect mid 1
		svc := New(store)

		_, err := svc.BindMany(ctx, 1, map[string]int64{"r1": 10})
		if !errors.Is(err, ErrBindingTypeInvalid) {
			t.Fatalf("BindMany err = %v, want ErrBindingTypeInvalid", err)
		}
	})

	t.Run("collect not found", func(t *testing.T) {
		store := NewMemoryStore()
		svc := New(store)

		_, err := svc.BindMany(ctx, 999, map[string]int64{"r1": 10})
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("BindMany err = %v, want ErrNotFound", err)
		}
	})

	t.Run("rejects before persisting any binding", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, map[string]int64{"r0": 1})
		store.SeedType(10, 1)
		svc := New(store)

		// r1 valid, r2 invalid: whole call fails and no partial write persists.
		_, err := svc.BindMany(ctx, 1, map[string]int64{"r1": 10, "r2": 99})
		if !errors.Is(err, ErrBindingTypeInvalid) {
			t.Fatalf("BindMany err = %v, want ErrBindingTypeInvalid", err)
		}
		if _, got, _ := store.Collect(ctx, 1); !reflect.DeepEqual(got, map[string]int64{"r0": 1}) {
			t.Fatalf("binding after failed BindMany = %v, want unchanged {r0:1}", got)
		}
	})
}

func TestBindMissing(t *testing.T) {
	ctx := context.Background()

	t.Run("fills only unbound", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, map[string]int64{"r1": 5})
		svc := New(store)

		if err := svc.BindMissing(ctx, 1, map[string]int64{"r1": 10, "r2": 20}); err != nil {
			t.Fatalf("BindMissing error: %v", err)
		}
		_, got, _ := store.Collect(ctx, 1)
		want := map[string]int64{"r1": 5, "r2": 20}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("binding = %v, want %v", got, want)
		}
	})

	t.Run("empty bindings is no-op", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, map[string]int64{"r1": 5})
		svc := New(store)

		if err := svc.BindMissing(ctx, 1, map[string]int64{}); err != nil {
			t.Fatalf("BindMissing error: %v", err)
		}
		_, got, _ := store.Collect(ctx, 1)
		if !reflect.DeepEqual(got, map[string]int64{"r1": 5}) {
			t.Fatalf("binding = %v, want unchanged {r1:5}", got)
		}
	})

	t.Run("collect not found", func(t *testing.T) {
		store := NewMemoryStore()
		svc := New(store)

		err := svc.BindMissing(ctx, 999, map[string]int64{"r1": 10})
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("BindMissing err = %v, want ErrNotFound", err)
		}
	})

	t.Run("non-positive existing treated as unbound", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, map[string]int64{"r1": 0})
		svc := New(store)

		if err := svc.BindMissing(ctx, 1, map[string]int64{"r1": 10}); err != nil {
			t.Fatalf("BindMissing error: %v", err)
		}
		_, got, _ := store.Collect(ctx, 1)
		if !reflect.DeepEqual(got, map[string]int64{"r1": 10}) {
			t.Fatalf("binding = %v, want {r1:10}", got)
		}
	})
}

func TestUnbind(t *testing.T) {
	ctx := context.Background()

	t.Run("removes specific remote ids", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, map[string]int64{"r1": 5, "r2": 20})
		svc := New(store)

		got, err := svc.Unbind(ctx, 1, []string{"r1"}, false)
		if err != nil {
			t.Fatalf("Unbind error: %v", err)
		}
		if !reflect.DeepEqual(got, map[string]int64{"r2": 20}) {
			t.Fatalf("Unbind = %v, want {r2:20}", got)
		}
	})

	t.Run("all clears everything", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, map[string]int64{"r1": 5, "r2": 20})
		svc := New(store)

		got, err := svc.Unbind(ctx, 1, []string{"r1"}, true)
		if err != nil {
			t.Fatalf("Unbind error: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("Unbind all = %v, want empty", got)
		}
	})

	t.Run("empty remote ids with all=false keeps binding", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, map[string]int64{"r1": 5})
		svc := New(store)

		got, err := svc.Unbind(ctx, 1, nil, false)
		if err != nil {
			t.Fatalf("Unbind error: %v", err)
		}
		if !reflect.DeepEqual(got, map[string]int64{"r1": 5}) {
			t.Fatalf("Unbind = %v, want {r1:5}", got)
		}
	})

	t.Run("collect not found", func(t *testing.T) {
		store := NewMemoryStore()
		svc := New(store)

		_, err := svc.Unbind(ctx, 999, nil, true)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("Unbind err = %v, want ErrNotFound", err)
		}
	})
}

// failStore wraps a Store to inject failures at the Collect/TypeExists/SaveBinding
// boundaries and count SaveBinding calls. It exercises the failure paths that map
// to v11's Db exception propagation: a Store error must surface unchanged (never
// misclassified as ErrNotFound / ErrBindingTypeInvalid) and a rejected write must
// never persist a partial binding.
type failStore struct {
	Store
	collectErr    error
	typeExistsErr error
	saveErr       error
	saveCalls     int
}

func (f *failStore) Collect(ctx context.Context, id int64) (int8, map[string]int64, error) {
	if f.collectErr != nil {
		return 0, nil, f.collectErr
	}
	return f.Store.Collect(ctx, id)
}

func (f *failStore) TypeExists(ctx context.Context, typeID int64, mid int8) (bool, error) {
	if f.typeExistsErr != nil {
		return false, f.typeExistsErr
	}
	return f.Store.TypeExists(ctx, typeID, mid)
}

func (f *failStore) SaveBinding(ctx context.Context, id int64, binding map[string]int64) error {
	f.saveCalls++
	if f.saveErr != nil {
		return f.saveErr
	}
	return f.Store.SaveBinding(ctx, id, binding)
}

func TestStoreErrorPropagation(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("db unavailable")

	newBase := func() *MemoryStore {
		s := NewMemoryStore()
		s.SeedCollect(1, 1, map[string]int64{"r0": 1})
		s.SeedType(10, 1)
		return s
	}
	assertUnchanged := func(t *testing.T, s *MemoryStore) {
		t.Helper()
		_, got, _ := s.Collect(ctx, 1)
		if !reflect.DeepEqual(got, map[string]int64{"r0": 1}) {
			t.Fatalf("binding mutated on store error = %v, want {r0:1}", got)
		}
	}

	t.Run("BindMany Collect error", func(t *testing.T) {
		base := newBase()
		svc := New(&failStore{Store: base, collectErr: boom})
		_, err := svc.BindMany(ctx, 1, map[string]int64{"r1": 10})
		if !errors.Is(err, boom) || errors.Is(err, ErrBindingTypeInvalid) {
			t.Fatalf("err = %v, want boom and not ErrBindingTypeInvalid", err)
		}
		if code := Code(err); code != "" {
			t.Fatalf("Code(%v) = %q, want empty", err, code)
		}
		assertUnchanged(t, base)
	})

	t.Run("BindMany TypeExists error no partial write", func(t *testing.T) {
		base := newBase()
		svc := New(&failStore{Store: base, typeExistsErr: boom})
		_, err := svc.BindMany(ctx, 1, map[string]int64{"r1": 10, "r2": 99})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
		assertUnchanged(t, base)
	})

	t.Run("BindMany SaveBinding error", func(t *testing.T) {
		base := newBase()
		svc := New(&failStore{Store: base, saveErr: boom})
		if _, err := svc.BindMany(ctx, 1, map[string]int64{"r1": 10}); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
	})

	t.Run("BindMissing Collect error", func(t *testing.T) {
		base := newBase()
		svc := New(&failStore{Store: base, collectErr: boom})
		if err := svc.BindMissing(ctx, 1, map[string]int64{"r1": 10}); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
	})

	t.Run("BindMissing SaveBinding error", func(t *testing.T) {
		base := newBase()
		svc := New(&failStore{Store: base, saveErr: boom})
		if err := svc.BindMissing(ctx, 1, map[string]int64{"r1": 10}); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
	})

	t.Run("Unbind Collect error", func(t *testing.T) {
		base := newBase()
		svc := New(&failStore{Store: base, collectErr: boom})
		if _, err := svc.Unbind(ctx, 1, nil, true); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
	})

	t.Run("Unbind SaveBinding error", func(t *testing.T) {
		base := newBase()
		svc := New(&failStore{Store: base, saveErr: boom})
		if _, err := svc.Unbind(ctx, 1, []string{"r0"}, false); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
	})
}

func TestBindMissingNoChangeSkipsSave(t *testing.T) {
	ctx := context.Background()
	base := NewMemoryStore()
	base.SeedCollect(1, 1, map[string]int64{"r1": 5, "r2": 20})
	fail := &failStore{Store: base}
	svc := New(fail)

	// All remote ids are already bound to a positive type id: v11 bindMissing
	// leaves $changed=false and skips the UPDATE, so no store write happens and
	// the existing bindings stay put.
	if err := svc.BindMissing(ctx, 1, map[string]int64{"r1": 99, "r2": 88}); err != nil {
		t.Fatalf("BindMissing error: %v", err)
	}
	if fail.saveCalls != 0 {
		t.Fatalf("SaveBinding calls = %d, want 0 (no change)", fail.saveCalls)
	}
	_, got, _ := base.Collect(ctx, 1)
	if !reflect.DeepEqual(got, map[string]int64{"r1": 5, "r2": 20}) {
		t.Fatalf("binding = %v, want unchanged {r1:5,r2:20}", got)
	}
}
