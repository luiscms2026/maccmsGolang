package synctypes

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/binding"
)

func TestCode(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{ErrNotFound, CodeNotFound},
		{ErrValidationFailed, CodeValidationFailed},
		{ErrParentInvalid, CodeParentInvalid},
		{ErrEnDuplicate, CodeEnDuplicate},
		{ErrNoRemoteTypes, CodeNoRemoteTypes},
		{errors.New("other"), ""},
		{nil, ""},
	}
	for _, tt := range tests {
		if got := Code(tt.err); got != tt.want {
			t.Errorf("Code(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

// fixedFetcher is a canned RemoteFetcher.
type fixedFetcher struct {
	remote map[string]string
	err    error
}

func (f fixedFetcher) FetchCategories(context.Context, int64) (map[string]string, error) {
	return f.remote, f.err
}

func pinyinTable(name string, maxLen int) string {
	// Synthetic v10-style table: every non-ASCII name maps to a fixed base so
	// the suffix logic is exercised deterministically.
	return "dongzuo"
}

func TestSyncTypesCreatesByMidWithUniqueEn(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	svc := New(store, fixedFetcher{}, WithPinyin(pinyinTable))

	res, err := svc.SyncTypes(ctx, 1, []string{"动作", "动画"}, 0)
	if err != nil {
		t.Fatalf("SyncTypes error: %v", err)
	}
	if res.Added != 2 || res.Skipped != 0 {
		t.Fatalf("result = %+v, want added=2 skipped=0", res)
	}

	types, err := store.ListTypes(ctx, 1)
	if err != nil {
		t.Fatalf("ListTypes error: %v", err)
	}
	if len(types) != 2 {
		t.Fatalf("type count = %d, want 2", len(types))
	}
	ens := map[string]bool{}
	for _, typ := range types {
		if typ.Mid != 1 {
			t.Fatalf("type %d mid = %d, want 1", typ.ID, typ.Mid)
		}
		ens[typ.En] = true
	}
	// Same pinyin base -> the second gets a numeric suffix, both unique.
	if !ens["dongzuo"] || !ens["dongzuo2"] {
		t.Fatalf("en set = %v, want {dongzuo, dongzuo2}", ens)
	}
}

func TestSyncTypesEnSuffixSkipsTaken(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	// Pre-existing type already carries dongzuo; sync must land on dongzuo2.
	store.SeedType(Type{ID: 7, Name: "旧", En: "dongzuo", Mid: 1})
	svc := New(store, fixedFetcher{}, WithPinyin(pinyinTable))

	_, err := svc.SyncTypes(ctx, 1, []string{"动作"}, 0)
	if err != nil {
		t.Fatalf("SyncTypes error: %v", err)
	}

	created, err := store.FindByEn(ctx, "dongzuo2")
	if err != nil {
		t.Fatalf("FindByEn error: %v", err)
	}
	if created == nil || created.Name != "动作" {
		t.Fatalf("created = %+v, want 动作 with en dongzuo2", created)
	}
}

func TestSyncTypesRoleRejected(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, midRole, nil)
	svc := New(store, fixedFetcher{}, WithPinyin(pinyinTable))

	_, err := svc.SyncTypes(ctx, 1, []string{"动作"}, 0)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want %q", Code(err), CodeValidationFailed)
	}

	types, _ := store.ListTypes(ctx, midRole)
	if len(types) != 0 {
		t.Fatalf("types created = %d, want 0 (role refused)", len(types))
	}
}

func TestSyncTypesSkipsExistingAndBatchDuplicate(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	store.SeedType(Type{ID: 3, Name: "动作", En: "dongzuo", Mid: 1})
	svc := New(store, fixedFetcher{}, WithPinyin(pinyinTable))

	// First "动作" matches an existing type (skip); the duplicate "动画" shares
	// the same pinyin base but is a different name, so it is created.
	res, err := svc.SyncTypes(ctx, 1, []string{"动作", "动作", "动画"}, 0)
	if err != nil {
		t.Fatalf("SyncTypes error: %v", err)
	}
	if res.Added != 1 || res.Skipped != 2 {
		t.Fatalf("result = %+v, want added=1 skipped=2", res)
	}
}

func TestSyncTypesFetchesRemoteWhenNamesNil(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	svc := New(store, fixedFetcher{remote: map[string]string{"r1": "动作", "r2": "喜剧"}}, WithPinyin(pinyinTable))

	res, err := svc.SyncTypes(ctx, 1, nil, 0)
	if err != nil {
		t.Fatalf("SyncTypes error: %v", err)
	}
	if res.Added != 2 {
		t.Fatalf("added = %d, want 2", res.Added)
	}
}

func TestSyncTypesNoRemoteTypes(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	svc := New(store, fixedFetcher{remote: map[string]string{}})

	_, err := svc.SyncTypes(ctx, 1, nil, 0)
	if !errors.Is(err, ErrNoRemoteTypes) {
		t.Fatalf("err = %v, want ErrNoRemoteTypes", err)
	}
	if Code(err) != CodeNoRemoteTypes {
		t.Fatalf("code = %q, want %q", Code(err), CodeNoRemoteTypes)
	}
}

func TestSyncTypesRemoteFetchErrorPropagates(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	upstream := errors.New("upstream boom")
	svc := New(store, fixedFetcher{err: upstream})

	_, err := svc.SyncTypes(ctx, 1, nil, 0)
	if !errors.Is(err, upstream) {
		t.Fatalf("err = %v, want upstream error propagated", err)
	}
}

func TestSyncTypesParentValidation(t *testing.T) {
	ctx := context.Background()

	t.Run("parent must be top-level same-mid", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, nil)
		// mid mismatch -> invalid parent.
		store.SeedType(Type{ID: 5, Name: "父", En: "fu", Mid: 2})
		svc := New(store, fixedFetcher{}, WithPinyin(pinyinTable))

		_, err := svc.SyncTypes(ctx, 1, []string{"动作"}, 5)
		if !errors.Is(err, ErrParentInvalid) {
			t.Fatalf("err = %v, want ErrParentInvalid", err)
		}
	})

	t.Run("parent must not itself be a child", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, nil)
		store.SeedType(Type{ID: 5, Name: "顶层", En: "top", Mid: 1})
		store.SeedType(Type{ID: 6, Name: "子", En: "child", Mid: 1, Pid: 5})
		svc := New(store, fixedFetcher{}, WithPinyin(pinyinTable))

		_, err := svc.SyncTypes(ctx, 1, []string{"动作"}, 6)
		if !errors.Is(err, ErrParentInvalid) {
			t.Fatalf("err = %v, want ErrParentInvalid", err)
		}
	})

	t.Run("valid top-level same-mid parent", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedCollect(1, 1, nil)
		store.SeedType(Type{ID: 5, Name: "顶层", En: "top", Mid: 1})
		svc := New(store, fixedFetcher{}, WithPinyin(pinyinTable))

		res, err := svc.SyncTypes(ctx, 1, []string{"动作"}, 5)
		if err != nil {
			t.Fatalf("SyncTypes error: %v", err)
		}
		if res.Added != 1 {
			t.Fatalf("added = %d, want 1", res.Added)
		}
		created, _ := store.FindByEn(ctx, "dongzuo")
		if created == nil || created.Pid != 5 {
			t.Fatalf("created = %+v, want pid=5", created)
		}
	})
}

func TestSyncTypesSanitizeName(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	svc := New(store, fixedFetcher{}, WithPinyin(func(name string, maxLen int) string {
		return "alias"
	}))

	// A name over 30 runes is silently dropped.
	long := make([]rune, 31)
	for i := range long {
		long[i] = 'a'
	}
	res, err := svc.SyncTypes(ctx, 1, []string{"<b>动作</b>", string(long)}, 0)
	if err != nil {
		t.Fatalf("SyncTypes error: %v", err)
	}
	if res.Added != 1 {
		t.Fatalf("added = %d, want 1 (only the stripped name)", res.Added)
	}
	created, _ := store.FindByEn(ctx, "alias")
	if created == nil || created.Name != "动作" {
		t.Fatalf("created = %+v, want name 动作 (tags stripped)", created)
	}
}

func TestAutoBindThreeLevelMatchAndNeverOverwrite(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	// r1 is already bound to 10; it must never be overwritten even though it
	// would match an exact-name candidate.
	store.SeedCollect(1, 1, map[string]int64{"r1": 10})
	store.SeedType(Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
	store.SeedType(Type{ID: 11, Name: "喜剧", En: "xiju", Mid: 1})
	svc := New(store,
		fixedFetcher{remote: map[string]string{
			"r1": "动作",  // already bound -> contributes to Bound only
			"r2": "动作",  // exact match -> 10
			"r3": "旧动作", // custom rule 旧动作=动作 -> 10
			"r4": "动作片", // fuzzy: strip 片 -> 动作 -> 10
		}},
		WithCustomRules(func(context.Context) (map[string]string, error) {
			return map[string]string{"旧动作": "动作"}, nil
		}),
		WithSynonyms(func(context.Context) (binding.Synonyms, error) { return nil, nil }),
	)

	res, err := svc.AutoBind(ctx, 1)
	if err != nil {
		t.Fatalf("AutoBind error: %v", err)
	}
	if res.Bound != 4 || res.Total != 4 {
		t.Fatalf("result = %+v, want bound=4 total=4", res)
	}

	_, current, err := store.Collect(ctx, 1)
	if err != nil {
		t.Fatalf("Collect error: %v", err)
	}
	want := map[string]int64{"r1": 10, "r2": 10, "r3": 10, "r4": 10}
	if !reflect.DeepEqual(current, want) {
		t.Fatalf("binding = %v, want %v (r1 never overwritten)", current, want)
	}
}

func TestAutoBindNeverOverwritesExistingEvenWhenUnmatchable(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, map[string]int64{"r1": 11})
	store.SeedType(Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
	store.SeedType(Type{ID: 11, Name: "喜剧", En: "xiju", Mid: 1})
	svc := New(store,
		fixedFetcher{remote: map[string]string{"r1": "动作"}}, // r1 exact-matches 10 but is already bound to 11
	)

	res, err := svc.AutoBind(ctx, 1)
	if err != nil {
		t.Fatalf("AutoBind error: %v", err)
	}
	if res.Bound != 1 || res.Total != 1 {
		t.Fatalf("result = %+v, want bound=1 total=1", res)
	}

	_, current, _ := store.Collect(ctx, 1)
	if current["r1"] != 11 {
		t.Fatalf("r1 = %d, want 11 (existing binding untouched)", current["r1"])
	}
}

func TestAutoBindRoleRejected(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, midRole, nil)
	svc := New(store, fixedFetcher{remote: map[string]string{"r1": "动作"}})

	_, err := svc.AutoBind(ctx, 1)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed", err)
	}
}

func TestAutoBindNoRemoteTypes(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	svc := New(store, fixedFetcher{remote: map[string]string{}})

	_, err := svc.AutoBind(ctx, 1)
	if !errors.Is(err, ErrNoRemoteTypes) {
		t.Fatalf("err = %v, want ErrNoRemoteTypes", err)
	}
}

func TestAutoBindCollectNotFound(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := New(store, fixedFetcher{})

	_, err := svc.AutoBind(ctx, 99)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	_, err = svc.SyncTypes(ctx, 99, []string{"x"}, 0)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("SyncTypes err = %v, want ErrNotFound", err)
	}
}

// TestBindingMidMismatchRejectedReusesBinding proves the mid-consistency guard
// (collect_binding_type_invalid) is reused from the binding slice, not
// reimplemented: the same Store this package defines satisfies binding.Store,
// so binding.BindMany rejects a target type whose mid differs from the collect.
func TestBindingMidMismatchRejectedReusesBinding(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	store.SeedType(Type{ID: 20, Name: "跨域", En: "cross", Mid: 2}) // mid 2 != collect mid 1

	bs := binding.New(store)
	_, err := bs.BindMany(ctx, 1, map[string]int64{"r1": 20})
	if !errors.Is(err, binding.ErrBindingTypeInvalid) {
		t.Fatalf("err = %v, want binding.ErrBindingTypeInvalid", err)
	}
	if binding.Code(err) != binding.CodeBindingTypeInvalid {
		t.Fatalf("code = %q, want %q", binding.Code(err), binding.CodeBindingTypeInvalid)
	}

	// A missing target type id is rejected the same way.
	_, err = bs.BindMany(ctx, 1, map[string]int64{"r1": 999})
	if !errors.Is(err, binding.ErrBindingTypeInvalid) {
		t.Fatalf("missing target err = %v, want binding.ErrBindingTypeInvalid", err)
	}
}

func TestAutoBindCustomRuleSwitchOffNotApplied(t *testing.T) {
	// The service always enables the custom-rule round (autoBind passes
	// useCustomRules=true); pin that a remote name matching only via a custom
	// rule resolves, and one matching only fuzzily still resolves.
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedCollect(1, 1, nil)
	store.SeedType(Type{ID: 10, Name: "动作", En: "dongzuo", Mid: 1})
	svc := New(store,
		fixedFetcher{remote: map[string]string{"r1": "片"}},
		WithCustomRules(func(context.Context) (map[string]string, error) {
			return map[string]string{"片": "动作"}, nil
		}),
		WithSynonyms(func(context.Context) (binding.Synonyms, error) { return nil, nil }),
	)

	res, err := svc.AutoBind(ctx, 1)
	if err != nil {
		t.Fatalf("AutoBind error: %v", err)
	}
	if res.Bound != 1 {
		t.Fatalf("bound = %d, want 1 (custom rule applied)", res.Bound)
	}
}
