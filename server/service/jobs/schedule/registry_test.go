package schedule

import "testing"

// TestRegistryIsExplicit checks the registry is a fixed, duplicate-free list and
// registers the two keys the D16 acceptance assertions depend on.
func TestRegistryIsExplicit(t *testing.T) {
	r := DefaultRegistry()
	keys := r.Keys()
	if len(keys) == 0 {
		t.Fatal("DefaultRegistry returned no entries")
	}
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		if k == "" {
			t.Fatalf("registry entry has empty key")
		}
		if seen[k] {
			t.Fatalf("duplicate registry key %q", k)
		}
		seen[k] = true
	}
	if !r.IsKnown("buffer_flush") || !r.IsKnown("update_check") {
		t.Fatalf("DefaultRegistry must register buffer_flush and update_check, got %v", keys)
	}
}

// TestRegistryGetAndToggleable pins the toggleable invariant (issue #395):
// buffer_flush is a non-toggleable core task, update_check is toggleable, and
// unregistered keys are neither known nor toggleable.
func TestRegistryGetAndToggleable(t *testing.T) {
	r := DefaultRegistry()

	bf, ok := r.Get("buffer_flush")
	if !ok {
		t.Fatal("buffer_flush not registered")
	}
	if r.IsToggleable("buffer_flush") {
		t.Fatal("buffer_flush must be non-toggleable")
	}
	if bf.Command != "buffer:flush-all" {
		t.Fatalf("buffer_flush command = %q, want buffer:flush-all", bf.Command)
	}

	uc, ok := r.Get("update_check")
	if !ok {
		t.Fatal("update_check not registered")
	}
	if !r.IsToggleable("update_check") {
		t.Fatal("update_check must be toggleable")
	}
	if !uc.Toggleable {
		t.Fatal("update_check.Toggleable = false, want true")
	}

	if r.IsKnown("not_a_real_key") {
		t.Fatal("unregistered key reported known")
	}
	if r.IsToggleable("not_a_real_key") {
		t.Fatal("unregistered key reported toggleable")
	}
	if _, ok := r.Get("not_a_real_key"); ok {
		t.Fatal("unregistered key reported present")
	}
}

// TestRegistryFrequencyTypesKnown is the Go equivalent of the v11
// ScheduleTickTest "all registered frequency.types are known" defence: every
// registered entry must carry one of the three known types, or the tick runner
// would fail it.
func TestRegistryFrequencyTypesKnown(t *testing.T) {
	for _, e := range DefaultRegistry().All() {
		switch e.Frequency.Type {
		case TypeEveryCycle, TypeDailyAt, TypeHourlyAt:
		default:
			t.Fatalf("entry %s has unknown frequency.type %q", e.Key, e.Frequency.Type)
		}
	}
}

// TestRegistryNewRegistryCopiesInput ensures NewRegistry does not alias the
// caller's slice (the explicit list must be immutable).
func TestRegistryNewRegistryCopiesInput(t *testing.T) {
	entries := []Entry{{Key: "a", Frequency: Frequency{Type: TypeEveryCycle}}}
	r := NewRegistry(entries)
	entries[0].Key = "mutated"
	if _, ok := r.Get("a"); !ok {
		t.Fatal("NewRegistry aliased the caller's slice")
	}
	if r.IsKnown("mutated") {
		t.Fatal("NewRegistry observed caller mutation")
	}
}
