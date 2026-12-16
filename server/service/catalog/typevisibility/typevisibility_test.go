package typevisibility

import (
	"context"
	"testing"
)

const defaultLang = "zh-Hans"

// ctx returns a background context for tests.
func ctx() context.Context { return context.Background() }

// mustWebPage drives WebPage and fails the test on a store error, returning the
// page (nil means 404).
func mustWebPage(t *testing.T, svc *Service, en, lang, defaultLang string) *WebPage {
	t.Helper()
	page, err := svc.WebPage(ctx(), en, lang, defaultLang)
	if err != nil {
		t.Fatalf("WebPage(%q, %q): %v", en, lang, err)
	}
	return page
}

// mustTranslatedLangs drives TranslatedLangs and fails the test on error.
func mustTranslatedLangs(t *testing.T, svc *Service, id int32) []string {
	t.Helper()
	langs, err := svc.TranslatedLangs(ctx(), id, defaultLang)
	if err != nil {
		t.Fatalf("TranslatedLangs(%d): %v", id, err)
	}
	return langs
}

// TestD03 is the D03 domain entry for the type web-page slice. G05 mirrors the
// spec (reference/domains/03-catalog.md G5 / WebTypeHttpTest.php:100,127,135,
// 149): a missing or disabled type 404s, a child of a disabled parent 404s, a
// missing translation falls back to the default language with name_fallback,
// and a language without a translation is never published as an alternate.
func TestD03(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("not_found_for_missing_en", testG05MissingEn)
		t.Run("not_found_for_disabled_type", testG05DisabledType)
		t.Run("not_found_when_parent_disabled", testG05ParentDisabled)
		t.Run("fallback_and_no_untranslated_alternate", testG05FallbackAndNoUntranslatedAlternate)
	})
}

// testG05MissingEn: WebPage for a non-existent `en` returns a nil page (404).
func testG05MissingEn(t *testing.T) {
	svc := New(NewMemoryStore())
	if page := mustWebPage(t, svc, "no-such-type-slug", defaultLang, defaultLang); page != nil {
		t.Fatalf("WebPage for missing en = %+v, want nil (404)", page)
	}
}

// testG05DisabledType: WebPage for an existing but disabled (status=0) type
// returns a nil page (404) — v11 `where('status', 1)`.
func testG05DisabledType(t *testing.T) {
	svc := New(NewMemoryStore(TypeRow{ID: 1, Name: "隐藏", En: "hidden", Mid: 1, Status: 0}))
	if page := mustWebPage(t, svc, "hidden", defaultLang, defaultLang); page != nil {
		t.Fatalf("WebPage for disabled type = %+v, want nil (404)", page)
	}
}

// testG05ParentDisabled: a child whose parent is disabled (status=0) returns a
// nil page (404), even though the child itself is enabled — v11 P2.6.
func testG05ParentDisabled(t *testing.T) {
	svc := New(NewMemoryStore(
		TypeRow{ID: 1, Name: "隐藏父", En: "hidden-top", Mid: 1, Status: 0},
		TypeRow{ID: 2, Name: "子分类", En: "child", Mid: 1, Pid: 1, Status: 1},
	))
	if page := mustWebPage(t, svc, "child", defaultLang, defaultLang); page != nil {
		t.Fatalf("WebPage for child of disabled parent = %+v, want nil (404)", page)
	}
}

// testG05FallbackAndNoUntranslatedAlternate: a non-default language with no
// translation falls back to the default name with name_fallback=true, and the
// translated-language set excludes that untranslated language (WebTypeHttpTest
// 「缺日文译文时 name_fallback=true 且 alternates 不含 ja」).
func testG05FallbackAndNoUntranslatedAlternate(t *testing.T) {
	svc := New(NewMemoryStore(TypeRow{ID: 1, Name: "电影", En: "movies", Mid: 1, Status: 1}))

	page := mustWebPage(t, svc, "movies", "ja", defaultLang)
	if page == nil {
		t.Fatalf("WebPage(ja) = nil, want page")
	}
	if page.Type.Name != "电影" {
		t.Fatalf("type.name = %q, want 电影 (fallback)", page.Type.Name)
	}
	if !page.Type.NameFallback {
		t.Fatalf("type.name_fallback = false, want true")
	}

	langs := mustTranslatedLangs(t, svc, 1)
	if len(langs) != 1 || langs[0] != defaultLang {
		t.Fatalf("TranslatedLangs = %v, want [zh-Hans] (no ja alternate)", langs)
	}
	for _, l := range langs {
		if l == "ja" {
			t.Fatalf("TranslatedLangs contains untranslated ja, want excluded")
		}
	}
}

// TestWebPageDefaultLangNoFallback: the default language always uses the
// main-table name and never sets name_fallback.
func TestWebPageDefaultLangNoFallback(t *testing.T) {
	svc := New(NewMemoryStore(TypeRow{ID: 1, Name: "电影", En: "movies", Mid: 1, Status: 1}))
	page := mustWebPage(t, svc, "movies", defaultLang, defaultLang)
	if page == nil {
		t.Fatalf("WebPage = nil, want page")
	}
	if page.Type.Name != "电影" || page.Type.NameFallback {
		t.Fatalf("type = %+v, want name=电影 fallback=false", page.Type.TypePublic)
	}
	if page.Parent != nil {
		t.Fatalf("top-level type parent = %+v, want nil", page.Parent)
	}
}

// TestWebPageWithTranslationNoFallback: a non-default language with a
// translation uses it and does not fall back.
func TestWebPageWithTranslationNoFallback(t *testing.T) {
	store := NewMemoryStore(TypeRow{ID: 1, Name: "电影", En: "movies", Mid: 1, Status: 1})
	store.SetTranslation(1, "en", Translation{Name: "Movies"})
	svc := New(store)

	page := mustWebPage(t, svc, "movies", "en", defaultLang)
	if page.Type.Name != "Movies" || page.Type.NameFallback {
		t.Fatalf("type = %+v, want name=Movies fallback=false", page.Type.TypePublic)
	}

	langs := mustTranslatedLangs(t, svc, 1)
	if len(langs) != 2 || langs[0] != defaultLang || langs[1] != "en" {
		t.Fatalf("TranslatedLangs = %v, want [zh-Hans en]", langs)
	}
}

// TestWebPageEnCaseInsensitiveAndTrimmed: the en lookup is case-insensitive and
// trims surrounding whitespace, mirroring v11 strtolower(trim($en)) + the
// case-insensitive column collation.
func TestWebPageEnCaseInsensitiveAndTrimmed(t *testing.T) {
	svc := New(NewMemoryStore(TypeRow{ID: 1, Name: "电影", En: "Movies", Mid: 1, Status: 1}))
	for _, en := range []string{"Movies", "movies", "MOVIES", "  Movies  ", "\tmovies\n"} {
		if page := mustWebPage(t, svc, en, defaultLang, defaultLang); page == nil || page.Type.ID != 1 {
			t.Fatalf("WebPage(%q) = %+v, want type id=1", en, page)
		}
	}
}

// TestWebPageChildrenFlattened: the "category" row is every enabled same-mid
// type flattened to one dimension — top-level (sort ASC) each followed by its
// own children (sort ASC) — matching v11 flattenCatalogRows.
func TestWebPageChildrenFlattened(t *testing.T) {
	svc := New(NewMemoryStore(
		TypeRow{ID: 1, Name: "电影", En: "movies", Mid: 1, Sort: 0, Status: 1},
		TypeRow{ID: 2, Name: "动作片", En: "action", Mid: 1, Sort: 0, Pid: 1, Status: 1},
		TypeRow{ID: 3, Name: "剧集", En: "series", Mid: 1, Sort: 1, Status: 1},
		TypeRow{ID: 4, Name: "禁用", En: "off", Mid: 1, Sort: 0, Status: 0},
	))

	page := mustWebPage(t, svc, "movies", defaultLang, defaultLang)
	got := make([]int32, 0, len(page.Children))
	for _, c := range page.Children {
		got = append(got, c.ID)
	}
	// 禁用分类不出现；顶级按 sort（电影→剧集），电影后紧跟其子分类动作片。
	want := []int32{1, 2, 3}
	if len(got) != len(want) {
		t.Fatalf("children ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("children ids = %v, want %v", got, want)
		}
	}
}

// TestWebPageChildReturnsParent: a child page carries the parent reference
// (id/en/name) and the same flattened category row.
func TestWebPageChildReturnsParent(t *testing.T) {
	svc := New(NewMemoryStore(
		TypeRow{ID: 1, Name: "电影", En: "movies", Mid: 1, Sort: 0, Status: 1},
		TypeRow{ID: 2, Name: "动作片", En: "action", Mid: 1, Sort: 0, Pid: 1, Status: 1},
	))

	page := mustWebPage(t, svc, "action", defaultLang, defaultLang)
	if page.Parent == nil {
		t.Fatalf("child page parent = nil, want parent id=1")
	}
	if page.Parent.ID != 1 || page.Parent.En != "movies" || page.Parent.Name != "电影" || page.Parent.NameFallback {
		t.Fatalf("parent = %+v, want {id=1 en=movies name=电影 fallback=false}", page.Parent)
	}
	if len(page.Children) != 2 {
		t.Fatalf("children count = %d, want 2 (flattened, not level-dependent)", len(page.Children))
	}
}

// TestWebPageMissingParentNo404: a pid pointing at a missing row leaves parent
// nil and still returns a page, reproduced from v11 buildWebPage (only an
// existing-but-disabled parent 404s).
func TestWebPageMissingParentNo404(t *testing.T) {
	svc := New(NewMemoryStore(TypeRow{ID: 2, Name: "孤儿", En: "orphan", Mid: 1, Pid: 999, Status: 1}))
	page := mustWebPage(t, svc, "orphan", defaultLang, defaultLang)
	if page == nil {
		t.Fatalf("WebPage = nil, want page (missing parent is not a 404)")
	}
	if page.Parent != nil {
		t.Fatalf("parent = %+v, want nil", page.Parent)
	}
}

// TestWebPageSeoFallback: SEO fields fall back per-field with their own flags,
// mirroring formatPublic (name and seo_* each pick independently).
func TestWebPageSeoFallback(t *testing.T) {
	store := NewMemoryStore(TypeRow{
		ID: 1, Name: "电影", En: "movies", Mid: 1, Status: 1,
		SeoTitle: "默认标题", SeoKey: "默认关键词", SeoDes: "默认描述",
	})
	// 只译了 name 与 seo_title，未译 seo_key/seo_des。
	store.SetTranslation(1, "en", Translation{Name: "Movies", SeoTitle: "English Title"})
	svc := New(store)

	page := mustWebPage(t, svc, "movies", "en", defaultLang)
	p := page.Type
	if p.Name != "Movies" || p.NameFallback {
		t.Fatalf("name = %q fallback=%v, want Movies/false", p.Name, p.NameFallback)
	}
	if p.SeoTitle != "English Title" || p.SeoTitleFallback {
		t.Fatalf("seo_title = %q fallback=%v, want English Title/false", p.SeoTitle, p.SeoTitleFallback)
	}
	if p.SeoKey != "默认关键词" || !p.SeoKeyFallback {
		t.Fatalf("seo_key = %q fallback=%v, want 默认关键词/true", p.SeoKey, p.SeoKeyFallback)
	}
	if p.SeoDes != "默认描述" || !p.SeoDesFallback {
		t.Fatalf("seo_des = %q fallback=%v, want 默认描述/true", p.SeoDes, p.SeoDesFallback)
	}
}

// TestTranslatedLangsDefaultFirstAndSorted: the default language comes first
// and the extra translated languages are ascending, with empty-name rows
// excluded.
func TestTranslatedLangsDefaultFirstAndSorted(t *testing.T) {
	store := NewMemoryStore(TypeRow{ID: 1, Name: "电影", En: "movies", Mid: 1, Status: 1})
	store.SetTranslation(1, "ja", Translation{Name: "映画"})
	store.SetTranslation(1, "en", Translation{Name: "Movies"})
	store.SetTranslation(1, "ko", Translation{Name: ""}) // 空译文 → 不发布
	svc := New(store)

	langs := mustTranslatedLangs(t, svc, 1)
	want := []string{defaultLang, "en", "ja"}
	if len(langs) != len(want) {
		t.Fatalf("TranslatedLangs = %v, want %v", langs, want)
	}
	for i := range want {
		if langs[i] != want[i] {
			t.Fatalf("TranslatedLangs = %v, want %v", langs, want)
		}
	}
}
