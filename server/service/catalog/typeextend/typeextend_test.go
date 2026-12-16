package typeextend

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// defaultLang is the site default used across the tests (v11 lang.default).
const defaultLang = "zh-Hans"

// TestD03 is the effective-extend acceptance umbrella (reference/raw/
// trace.tsv V08908 — GET /admin/types/{id}/extend). It drives the four
// explicit acceptance assertions of S20302 plus the per-mid key-set and
// fallback-flag boundaries, so `go test -run '^TestD03$'` runs real
// assertions instead of an empty run.
func TestD03(t *testing.T) {
	t.Run("V08908", func(t *testing.T) {
		t.Run("translation_hit_returns_fallback_false", testTranslationHit)
		t.Run("no_translation_three_level_fallback", testThreeLevelFallback)
		t.Run("missing_id_not_found", testMissingID)
		t.Run("invalid_lang_validation_failed", testInvalidLang)
		t.Run("art_mid_single_class_key", testArtKeys)
		t.Run("non_art_mid_six_vod_keys", testVodLikeKeys)
		t.Run("default_and_empty_lang_no_fallback_flag", testDefaultLangNoFlag)
		t.Run("comma_string_extend_split", testCommaString)
	})
}

// newService returns a Service over a fresh MemoryStore.
func newService() (*Service, *MemoryStore) {
	store := NewMemoryStore()
	return New(store), store
}

// mustExtend calls EffectiveExtend and fails the test on error.
func mustExtend(t *testing.T, svc *Service, id int32, lang string) *Result {
	t.Helper()
	got, err := svc.EffectiveExtend(context.Background(), id, lang, defaultLang)
	if err != nil {
		t.Fatalf("EffectiveExtend(%d, %q) error: %v", id, lang, err)
	}
	return got
}

// assertFallback asserts the Fallback pointer's presence and value.
func assertFallback(t *testing.T, got *Result, wantPresent bool, want bool) {
	t.Helper()
	if wantPresent {
		if got.Fallback == nil {
			t.Fatalf("EffectiveExtend().Fallback = nil, want %v", want)
		}
		if *got.Fallback != want {
			t.Fatalf("EffectiveExtend().Fallback = %v, want %v", *got.Fallback, want)
		}
		return
	}
	if got.Fallback != nil {
		t.Fatalf("EffectiveExtend().Fallback = %v, want nil (flag absent)", *got.Fallback)
	}
}

// testTranslationHit covers 有翻译 extend 返回 fallback=false: a non-default
// language with a non-empty type_i18n.extend returns that translation verbatim
// (string and []string values preserved) with fallback=false, and does not
// touch the base-language three-level fallback.
func testTranslationHit(t *testing.T) {
	svc, store := newService()
	parent := TypeRow{ID: 1, Mid: 1, Pid: 0, Extend: map[string]any{"area": []string{"Parent"}, "lang": []string{"Original"}}}
	child := TypeRow{ID: 2, Mid: 1, Pid: 1, Extend: map[string]any{"class": []string{"Action", "Comedy"}}}
	store.SetType(parent)
	store.SetType(child)
	store.SetTranslationExtend(2, "en", map[string]any{"class": []string{"Drama"}, "area": "US,UK"})

	got := mustExtend(t, svc, 2, "en")

	if got.Mid != 1 {
		t.Fatalf("Mid = %d, want 1", got.Mid)
	}
	want := map[string]any{"class": []string{"Drama"}, "area": "US,UK"}
	if !reflect.DeepEqual(got.Extend, want) {
		t.Fatalf("Extend = %#v, want %#v", got.Extend, want)
	}
	assertFallback(t, got, true, false)
}

// testThreeLevelFallback covers 无翻译按 自身→父级→选项字典 顺序回退且结果
// 正确: the six vod-like keys resolve key-by-key — a key present in the type's
// own extend wins over both the parent and the dictionary (area, class), a key
// only in the parent wins over the dictionary (lang), and the remaining keys
// fall through to the options dictionary (year/state/version) — with
// fallback=true for a translated request.
func testThreeLevelFallback(t *testing.T) {
	svc, store := newService()
	store.SetType(TypeRow{ID: 1, Mid: 1, Pid: 0, Extend: map[string]any{"area": []string{"Parent"}, "lang": []string{"Original"}}})
	store.SetType(TypeRow{ID: 2, Mid: 1, Pid: 1, Extend: map[string]any{"area": []string{"OwnArea"}, "class": []string{"Action", "Comedy"}}})
	store.SetOption("vod_area", []string{"DictArea"})
	store.SetOption("vod_lang", []string{"DictLang"})
	store.SetOption("vod_class", []string{"DictClass"})
	store.SetOption("vod_year", []string{"2026"})
	store.SetOption("vod_state", []string{"Complete"})
	store.SetOption("vod_version", []string{"HD"})

	got := mustExtend(t, svc, 2, "en")

	want := map[string]any{
		"area":    []string{"OwnArea"},
		"lang":    []string{"Original"},
		"year":    []string{"2026"},
		"class":   []string{"Action", "Comedy"},
		"state":   []string{"Complete"},
		"version": []string{"HD"},
	}
	if !reflect.DeepEqual(got.Extend, want) {
		t.Fatalf("Extend = %#v, want %#v", got.Extend, want)
	}
	assertFallback(t, got, true, true)
}

// testMissingID covers 不存在 id→not_found.
func testMissingID(t *testing.T) {
	svc, _ := newService()

	_, err := svc.EffectiveExtend(context.Background(), 65000, "en", defaultLang)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("EffectiveExtend(65000) err = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeNotFound)
	}
}

// testInvalidLang covers 非法 lang→validation_failed: any non-empty lang
// outside the 9-language supported ceiling is rejected before any store read.
func testInvalidLang(t *testing.T) {
	svc, store := newService()
	store.SetType(TypeRow{ID: 1, Mid: 1, Pid: 0})

	for _, lang := range []string{"xx", "en-US", "中文", "EN"} {
		_, err := svc.EffectiveExtend(context.Background(), 1, lang, defaultLang)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("EffectiveExtend(lang=%q) err = %v, want ErrValidationFailed", lang, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeValidationFailed)
		}
	}
}

// testArtKeys covers mid=2 (art): the key set is the single `class` key whose
// dictionary fallback is art_class.
func testArtKeys(t *testing.T) {
	svc, store := newService()
	store.SetType(TypeRow{ID: 1, Mid: 2, Pid: 0, Extend: map[string]any{}})
	store.SetOption("art_class", []string{"娱乐", "科技"})

	got := mustExtend(t, svc, 1, "")

	if got.Mid != 2 {
		t.Fatalf("Mid = %d, want 2", got.Mid)
	}
	want := map[string]any{"class": []string{"娱乐", "科技"}}
	if !reflect.DeepEqual(got.Extend, want) {
		t.Fatalf("Extend = %#v, want %#v", got.Extend, want)
	}
}

// testVodLikeKeys covers the non-art mids (topic mid=3 here): all six vod-like
// keys are always present, falling back to the vod_* options dictionary, even
// though topic has no `area`/`lang` of its own (v10 applied the six keys to
// every non-art mid without distinction).
func testVodLikeKeys(t *testing.T) {
	svc, store := newService()
	store.SetType(TypeRow{ID: 1, Mid: 3, Pid: 0, Extend: map[string]any{}})
	store.SetOption("vod_area", []string{"字典地区"})
	store.SetOption("vod_class", []string{"字典分类"})
	store.SetOption("vod_lang", []string{"国语", "英语"})
	store.SetOption("vod_state", []string{"正片"})
	store.SetOption("vod_version", []string{"高清版"})
	store.SetOption("vod_year", []string{"2024", "2025"})

	got := mustExtend(t, svc, 1, "")

	want := map[string]any{
		"area":    []string{"字典地区"},
		"lang":    []string{"国语", "英语"},
		"year":    []string{"2024", "2025"},
		"class":   []string{"字典分类"},
		"state":   []string{"正片"},
		"version": []string{"高清版"},
	}
	if !reflect.DeepEqual(got.Extend, want) {
		t.Fatalf("Extend = %#v, want %#v", got.Extend, want)
	}
}

// testDefaultLangNoFlag covers the default-language / empty-lang boundary: the
// resolved extend equals the translated-request fallback result, but no
// fallback flag is carried (v11 omits the key).
func testDefaultLangNoFlag(t *testing.T) {
	svc, store := newService()
	store.SetType(TypeRow{ID: 1, Mid: 1, Pid: 0, Extend: map[string]any{"area": []string{"Parent"}}})
	store.SetType(TypeRow{ID: 2, Mid: 1, Pid: 1, Extend: map[string]any{}})
	store.SetOption("vod_area", []string{"字典"})

	want := map[string]any{
		"area":    []string{"Parent"},
		"lang":    nil,
		"year":    nil,
		"class":   nil,
		"state":   nil,
		"version": nil,
	}

	for _, lang := range []string{"", defaultLang} {
		got := mustExtend(t, svc, 2, lang)
		assertFallback(t, got, false, false)
		if got.Extend["area"] == nil {
			t.Fatalf("lang=%q: Extend[area] = nil, want [Parent]", lang)
		}
		if !reflect.DeepEqual(got.Extend["area"], want["area"]) {
			t.Fatalf("lang=%q: Extend[area] = %#v, want %#v", lang, got.Extend["area"], want["area"])
		}
		// The unseeded vod_* option keys resolve to an empty list, not nil.
		for _, k := range []string{"lang", "year", "class", "state", "version"} {
			if v, ok := got.Extend[k]; !ok || v == nil {
				t.Fatalf("lang=%q: Extend[%s] = %#v, want present non-nil", lang, k, v)
			}
		}
	}
}

// testCommaString covers the v10 comma-separated string form of an extend
// value: it is split on ',', each element trimmed, empty elements dropped.
func testCommaString(t *testing.T) {
	svc, store := newService()
	store.SetType(TypeRow{ID: 1, Mid: 1, Pid: 0, Extend: map[string]any{"area": " 大陆, 香港,,火星 ,\n日本"}})

	got := mustExtend(t, svc, 1, "")

	want := []string{"大陆", "香港", "火星", "日本"}
	if !reflect.DeepEqual(got.Extend["area"], want) {
		t.Fatalf("Extend[area] = %#v, want %#v", got.Extend["area"], want)
	}
}

// TestExtendValueList locks the value-normalization edge cases of v11
// extendValueList: strings split/trim, []string and []any trimmed/filtered,
// and non-string-non-list values yielding an empty list.
func TestExtendValueList(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want []string
	}{
		{"plain_string", "a,b", []string{"a", "b"}},
		{"string_trims_and_drops_empty", " a, ,b ,,c ", []string{"a", "b", "c"}},
		{"string_list", []string{" a ", "", "b"}, []string{"a", "b"}},
		{"any_list", []any{" a ", 0, nil, "b"}, []string{"a", "0", "b"}},
		{"nil", nil, nil},
		{"number", 1, nil},
		{"bool", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extendValueList(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("extendValueList(%#v) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}
