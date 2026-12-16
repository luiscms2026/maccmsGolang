package adminlog

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
)

// ---- in-memory doubles ----

type memCollectRow struct {
	word string
	ids  []l2cache.ResultID
}

type memCollectStore struct {
	order    []string
	rows     map[string]*memCollectRow
	topCalls int
	putCalls int
}

func newMemCollectStore() *memCollectStore {
	return &memCollectStore{rows: map[string]*memCollectRow{}}
}

func (s *memCollectStore) add(key, word string, ids ...l2cache.ResultID) {
	s.rows[key] = &memCollectRow{word: word, ids: append([]l2cache.ResultID(nil), ids...)}
	s.order = append(s.order, key)
}

func (s *memCollectStore) TopRows(_ context.Context, limit int) ([]CacheRow, error) {
	s.topCalls++
	out := make([]CacheRow, 0, len(s.order))
	for _, k := range s.order {
		if limit > 0 && len(out) >= limit {
			break
		}
		r := s.rows[k]
		out = append(out, CacheRow{SearchKey: k, Word: r.word})
	}
	return out, nil
}

func (s *memCollectStore) ResultIDs(_ context.Context, key string) ([]l2cache.ResultID, bool, error) {
	r, ok := s.rows[key]
	if !ok {
		return nil, false, nil
	}
	return append([]l2cache.ResultID(nil), r.ids...), true, nil
}

func (s *memCollectStore) PutResultIDs(_ context.Context, key string, ids []l2cache.ResultID) error {
	s.putCalls++
	s.rows[key].ids = append([]l2cache.ResultID(nil), ids...)
	return nil
}

func (s *memCollectStore) ids(key string) []l2cache.ResultID {
	return s.rows[key].ids
}

type memInvalidator struct {
	calls int
	err   error
}

func (m *memInvalidator) Bump(_ context.Context) error {
	m.calls++
	return m.err
}

func nativeKey(word string) string { return l2cache.Key(word, l2cache.ProfileNative, "") }
func indexKey(word string) string  { return l2cache.Key(word, l2cache.ProfileLegacyIndex, "") }
func suggestKey(word string) string {
	return l2cache.Key(word, l2cache.ProfileLegacySuggest, "")
}

// ---- pure helpers ----

func TestPrependVodID(t *testing.T) {
	t.Run("prepends_when_absent", func(t *testing.T) {
		ids := []l2cache.ResultID{{Mid: 1, ID: 10}, {Mid: 2, ID: 5}}
		got, changed := PrependVodID(ids, 1)
		if !changed {
			t.Fatal("changed = false, want true")
		}
		want := []l2cache.ResultID{{Mid: 1, ID: 1}, {Mid: 1, ID: 10}, {Mid: 2, ID: 5}}
		if !equalIDs(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("already_present_no_change", func(t *testing.T) {
		ids := []l2cache.ResultID{{Mid: 1, ID: 1}, {Mid: 1, ID: 10}}
		got, changed := PrependVodID(ids, 1)
		if changed {
			t.Fatal("changed = true, want false (replay idempotent)")
		}
		if len(got) != 2 {
			t.Fatalf("len = %d, want 2 (unchanged)", len(got))
		}
	})

	t.Run("does_not_confuse_other_mid_same_id", func(t *testing.T) {
		ids := []l2cache.ResultID{{Mid: 2, ID: 1}} // same id, different mid
		got, changed := PrependVodID(ids, 1)
		if !changed {
			t.Fatal("changed = false, want true (mid must equal 1)")
		}
		want := []l2cache.ResultID{{Mid: 1, ID: 1}, {Mid: 2, ID: 1}}
		if !equalIDs(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("truncates_to_max_cached_ids", func(t *testing.T) {
		ids := make([]l2cache.ResultID, l2cache.MaxCachedIDs)
		for i := range ids {
			ids[i] = l2cache.ResultID{Mid: 1, ID: int32(1000 + i)}
		}
		got, changed := PrependVodID(ids, 1)
		if !changed {
			t.Fatal("changed = false, want true")
		}
		if len(got) != l2cache.MaxCachedIDs {
			t.Fatalf("len = %d, want %d (truncated)", len(got), l2cache.MaxCachedIDs)
		}
		if got[0] != (l2cache.ResultID{Mid: 1, ID: 1}) {
			t.Fatalf("head = %v, want {1 1}", got[0])
		}
		if got[len(got)-1] != (l2cache.ResultID{Mid: 1, ID: int32(1000 + l2cache.MaxCachedIDs - 2)}) {
			t.Fatalf("tail = %v, want the second-to-last original entry", got[len(got)-1])
		}
	})
}

func TestProfileForSearchKey(t *testing.T) {
	cases := []struct {
		name      string
		searchKey string
		want      l2cache.Profile
		wantOK    bool
	}{
		{"native_default_identity", nativeKey("hello"), l2cache.ProfileNative, true},
		{"native_custom_identity", l2cache.Key("hello", l2cache.ProfileNative, ":abc"), l2cache.ProfileNative, true},
		{"legacy_index", indexKey("hello"), l2cache.ProfileLegacyIndex, true},
		{"legacy_suggest", suggestKey("hello"), l2cache.ProfileLegacySuggest, true},
		{"unknown", "deadbeef", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			identity := ""
			if c.searchKey == l2cache.Key("hello", l2cache.ProfileNative, ":abc") {
				identity = ":abc"
			}
			got, ok := profileForSearchKey("hello", identity, c.searchKey)
			if ok != c.wantOK || got != c.want {
				t.Fatalf("profileForSearchKey = (%q,%v), want (%q,%v)", got, ok, c.want, c.wantOK)
			}
		})
	}
}

func TestVodMatchColumns(t *testing.T) {
	cases := []struct {
		name     string
		profile  l2cache.Profile
		matchVod []string
		want     []string
	}{
		{"native_default", l2cache.ProfileNative, nil, []string{"name", "en", "sub"}},
		{"native_empty_name_only", l2cache.ProfileNative, []string{}, []string{"name"}},
		{"native_en", l2cache.ProfileNative, []string{"en"}, []string{"name", "en"}},
		{"native_order_preserved", l2cache.ProfileNative, []string{"sub", "en"}, []string{"name", "sub", "en"}},
		{"native_dedup", l2cache.ProfileNative, []string{"en", "en"}, []string{"name", "en"}},
		{"legacy_index", l2cache.ProfileLegacyIndex, nil, []string{"name", "en"}},
		{"legacy_suggest", l2cache.ProfileLegacySuggest, nil, []string{"name", "en"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := vodMatchColumns(c.profile, c.matchVod)
			if !equalStrings(got, c.want) {
				t.Fatalf("vodMatchColumns = %v, want %v", got, c.want)
			}
		})
	}
}

func TestVodMatchesWord(t *testing.T) {
	cases := []struct {
		name     string
		vod      VodRow
		word     string
		profile  l2cache.Profile
		matchVod []string
		want     bool
	}{
		{"name_case_insensitive", VodRow{Name: "Hello World"}, "hello", l2cache.ProfileNative, nil, true},
		{"en_column_native", VodRow{En: "hello"}, "hello", l2cache.ProfileNative, nil, true},
		{"sub_column_native_default", VodRow{Sub: "hello"}, "hello", l2cache.ProfileNative, nil, true},
		{"sub_not_matched_when_empty_match_vod", VodRow{Sub: "hello"}, "hello", l2cache.ProfileNative, []string{}, false},
		{"legacy_uses_name_en_only", VodRow{Sub: "hello"}, "hello", l2cache.ProfileLegacyIndex, nil, false},
		{"legacy_en", VodRow{En: "hello"}, "hello", l2cache.ProfileLegacyIndex, nil, true},
		{"no_match", VodRow{Name: "Bye"}, "hello", l2cache.ProfileNative, nil, false},
		{"compact_variant_matches", VodRow{Name: "HelloWorld"}, "hello world", l2cache.ProfileNative, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := vodMatchesWord(c.vod, c.word, c.profile, c.matchVod, nil)
			if got != c.want {
				t.Fatalf("vodMatchesWord = %v, want %v", got, c.want)
			}
		})
	}
}

func TestOptimiseContainsCollect(t *testing.T) {
	cases := []struct {
		name     string
		optimise []string
		want     bool
	}{
		{"nil_default_enabled", nil, true},
		{"explicit_collect", []string{"frontend", "collect"}, true},
		{"no_collect", []string{"frontend"}, false},
		{"empty_disabled", []string{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := optimiseContainsCollect(c.optimise); got != c.want {
				t.Fatalf("optimiseContainsCollect(%v) = %v, want %v", c.optimise, got, c.want)
			}
		})
	}
}

func TestDefaultVariants(t *testing.T) {
	cases := []struct {
		word string
		want []string
	}{
		{"hello", []string{"hello"}},
		{"hello world", []string{"hello world", "helloworld"}},
		{"  ", nil},
		{" 你好 ", []string{"你好"}},
	}
	for _, c := range cases {
		got := defaultVariants(c.word)
		if !equalStrings(got, c.want) {
			t.Fatalf("defaultVariants(%q) = %v, want %v", c.word, got, c.want)
		}
	}
}

// ---- end-to-end AppendCollectedVod ----

func TestAppendCollectedVodPrependsOnlyMatchingRows(t *testing.T) {
	ctx := context.Background()
	store := newMemCollectStore()
	store.add(nativeKey("hello"), "hello",
		l2cache.ResultID{Mid: 1, ID: 10}, l2cache.ResultID{Mid: 2, ID: 5})
	store.add(nativeKey("world"), "world", l2cache.ResultID{Mid: 1, ID: 20})
	store.add(nativeKey("nothing"), "nothing", l2cache.ResultID{Mid: 1, ID: 30})

	inv := &memInvalidator{}
	c := NewCollector(store, inv, CollectConfig{})

	if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err != nil {
		t.Fatalf("AppendCollectedVod: %v", err)
	}

	wantHello := []l2cache.ResultID{{Mid: 1, ID: 1}, {Mid: 1, ID: 10}, {Mid: 2, ID: 5}}
	if !equalIDs(store.ids(nativeKey("hello")), wantHello) {
		t.Fatalf("hello ids = %v, want %v", store.ids(nativeKey("hello")), wantHello)
	}
	// world / nothing do not contain "hello" → untouched.
	if !equalIDs(store.ids(nativeKey("world")), []l2cache.ResultID{{Mid: 1, ID: 20}}) {
		t.Fatalf("world ids = %v, want unchanged", store.ids(nativeKey("world")))
	}
	if !equalIDs(store.ids(nativeKey("nothing")), []l2cache.ResultID{{Mid: 1, ID: 30}}) {
		t.Fatalf("nothing ids = %v, want unchanged", store.ids(nativeKey("nothing")))
	}
	if inv.calls != 1 {
		t.Fatalf("Bump calls = %d, want 1", inv.calls)
	}
}

func TestAppendCollectedVodMatchesAllProfiles(t *testing.T) {
	ctx := context.Background()
	store := newMemCollectStore()
	store.add(nativeKey("hello"), "hello", l2cache.ResultID{Mid: 1, ID: 10})
	store.add(indexKey("hello"), "hello", l2cache.ResultID{Mid: 1, ID: 11})
	store.add(suggestKey("hello"), "hello", l2cache.ResultID{Mid: 1, ID: 12})

	inv := &memInvalidator{}
	c := NewCollector(store, inv, CollectConfig{})
	if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err != nil {
		t.Fatalf("AppendCollectedVod: %v", err)
	}

	for _, key := range []string{nativeKey("hello"), indexKey("hello"), suggestKey("hello")} {
		ids := store.ids(key)
		if len(ids) != 2 || ids[0] != (l2cache.ResultID{Mid: 1, ID: 1}) {
			t.Fatalf("key %s ids = %v, want prepended {1 1}", key, ids)
		}
	}
	if inv.calls != 1 {
		t.Fatalf("Bump calls = %d, want 1", inv.calls)
	}
}

func TestAppendCollectedVodReplayIdempotent(t *testing.T) {
	ctx := context.Background()
	store := newMemCollectStore()
	store.add(nativeKey("hello"), "hello", l2cache.ResultID{Mid: 1, ID: 10})

	inv := &memInvalidator{}
	c := NewCollector(store, inv, CollectConfig{})

	for i := 0; i < 2; i++ {
		if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err != nil {
			t.Fatalf("AppendCollectedVod #%d: %v", i+1, err)
		}
	}

	want := []l2cache.ResultID{{Mid: 1, ID: 1}, {Mid: 1, ID: 10}}
	if !equalIDs(store.ids(nativeKey("hello")), want) {
		t.Fatalf("ids after replay = %v, want %v (no duplicate)", store.ids(nativeKey("hello")), want)
	}
	if inv.calls != 1 {
		t.Fatalf("Bump calls = %d, want 1 (second replay is a no-op)", inv.calls)
	}
	if store.putCalls != 1 {
		t.Fatalf("PutResultIDs calls = %d, want 1 (second replay writes nothing)", store.putCalls)
	}
}

func TestAppendCollectedVodNoMatchNoBump(t *testing.T) {
	ctx := context.Background()
	store := newMemCollectStore()
	store.add(nativeKey("world"), "world", l2cache.ResultID{Mid: 1, ID: 20})

	inv := &memInvalidator{}
	c := NewCollector(store, inv, CollectConfig{})
	if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err != nil {
		t.Fatalf("AppendCollectedVod: %v", err)
	}
	if inv.calls != 0 {
		t.Fatalf("Bump calls = %d, want 0 (no row changed)", inv.calls)
	}
	if store.putCalls != 0 {
		t.Fatalf("PutResultIDs calls = %d, want 0", store.putCalls)
	}
}

func TestAppendCollectedVodDisabledAndInvalidVodID(t *testing.T) {
	ctx := context.Background()

	t.Run("optimise_without_collect_skips", func(t *testing.T) {
		store := newMemCollectStore()
		store.add(nativeKey("hello"), "hello", l2cache.ResultID{Mid: 1, ID: 10})
		inv := &memInvalidator{}
		c := NewCollector(store, inv, CollectConfig{Optimise: []string{"frontend"}})
		if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err != nil {
			t.Fatalf("AppendCollectedVod: %v", err)
		}
		if store.topCalls != 0 {
			t.Fatalf("TopRows calls = %d, want 0 (disabled)", store.topCalls)
		}
		if inv.calls != 0 {
			t.Fatalf("Bump calls = %d, want 0", inv.calls)
		}
	})

	t.Run("empty_optimise_disables", func(t *testing.T) {
		store := newMemCollectStore()
		store.add(nativeKey("hello"), "hello", l2cache.ResultID{Mid: 1, ID: 10})
		inv := &memInvalidator{}
		c := NewCollector(store, inv, CollectConfig{Optimise: []string{}})
		if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err != nil {
			t.Fatalf("AppendCollectedVod: %v", err)
		}
		if store.topCalls != 0 {
			t.Fatalf("TopRows calls = %d, want 0 (empty optimise disables)", store.topCalls)
		}
	})

	t.Run("invalid_vod_id_skips", func(t *testing.T) {
		store := newMemCollectStore()
		store.add(nativeKey("hello"), "hello", l2cache.ResultID{Mid: 1, ID: 10})
		inv := &memInvalidator{}
		c := NewCollector(store, inv, CollectConfig{})
		if err := c.AppendCollectedVod(ctx, 0, VodRow{Name: "Hello"}); err != nil {
			t.Fatalf("AppendCollectedVod: %v", err)
		}
		if store.topCalls != 0 {
			t.Fatalf("TopRows calls = %d, want 0 (vodID < 1)", store.topCalls)
		}
	})
}

func TestAppendCollectedVodBumpErrorPropagates(t *testing.T) {
	ctx := context.Background()
	store := newMemCollectStore()
	store.add(nativeKey("hello"), "hello", l2cache.ResultID{Mid: 1, ID: 10})

	inv := &memInvalidator{err: errors.New("valkey down")}
	c := NewCollector(store, inv, CollectConfig{})
	if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err == nil {
		t.Fatal("AppendCollectedVod = nil, want the Bump error propagated")
	}
	// The write still happened; only the invalidation failed.
	if !equalIDs(store.ids(nativeKey("hello")), []l2cache.ResultID{{Mid: 1, ID: 1}, {Mid: 1, ID: 10}}) {
		t.Fatalf("ids = %v, want the prepend still committed", store.ids(nativeKey("hello")))
	}
}

func TestAppendCollectedVodStoreErrorPropagates(t *testing.T) {
	ctx := context.Background()
	store := newMemCollectStore()
	store.add(nativeKey("hello"), "hello", l2cache.ResultID{Mid: 1, ID: 10})

	inv := &memInvalidator{}
	c := NewCollector(&errTopStore{store}, inv, CollectConfig{})
	if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err == nil {
		t.Fatal("AppendCollectedVod = nil, want the TopRows error propagated")
	}
}

type errTopStore struct{ *memCollectStore }

func (e *errTopStore) TopRows(context.Context, int) ([]CacheRow, error) {
	return nil, errors.New("db down")
}

// ---- helpers ----

func equalIDs(a, b []l2cache.ResultID) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
