package i18n

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// TestD03 is the multi-language-slice acceptance umbrella (reference/domains/
// 03-catalog.md G5 plus the admin 9-language read/write rule). The two explicit
// acceptance assertions of T28 live here as G05 subtests:
//
//   - 单语不发布未启用语言链接 (a single-language site never publishes
//     un-enabled language alternates);
//   - 缺译回退默认语言且 name_fallback=true (a missing translation falls back
//     to the default language with name_fallback=true).
//
// The umbrella must actually RUN and PASS; a missing entry would let the domain
// acceptance gate (`go test -run '^TestD03$'`) pass with zero tests (空跑).
func TestD03(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("single_language_does_not_publish_unenabled_links", testD03SingleLanguageHreflang)
		t.Run("missing_translation_falls_back_with_name_fallback", testD03Fallback)
		t.Run("un-enabled_language_is_404_not_silent_fallback", testD03Unenabled404)
	})
	t.Run("admin", func(t *testing.T) {
		t.Run("reads_and_writes_full_9_language_set", testD03AdminNineLanguages)
		t.Run("composite_key_upsert_overwrites_not_duplicates", testD03CompositeKeyOverwrite)
	})
}

func newFixture() (*Service, *MemoryStore) {
	store := NewMemoryStore()
	return New(store), store
}

// testD03SingleLanguageHreflang covers 单语不发布未启用语言链接: with the
// default language alone enabled, translations for en/ja/de exist but no
// un-enabled language alternate is ever emitted.
func testD03SingleLanguageHreflang(t *testing.T) {
	ctx := context.Background()
	svc, store := newFixture()
	store.SetDefaultName(KindTopic, 1, "专题")
	store.SetTranslation(KindTopic, 1, "en", "Topic")
	store.SetTranslation(KindTopic, 1, "ja", "特集")
	store.SetTranslation(KindTopic, 1, "de", "Thema")

	got, err := svc.Hreflang(ctx, KindTopic, 1, "zh-Hans", []string{"zh-Hans"})
	if err != nil {
		t.Fatalf("Hreflang error: %v", err)
	}
	if want := []string{"zh-Hans"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("single-language Hreflang = %v, want %v", got, want)
	}
}

// testD03Fallback covers 缺译回退默认语言且 name_fallback=true: a non-default
// language with no i18n row (or an empty name) resolves to the default-language
// name with Fallback=true.
func testD03Fallback(t *testing.T) {
	ctx := context.Background()
	svc, store := newFixture()
	store.SetDefaultName(KindArt, 2, "文章")
	store.SetTranslation(KindArt, 2, "en", "Article")

	for _, lang := range []string{"ja", "de"} {
		got, err := svc.Resolve(ctx, KindArt, 2, lang, "zh-Hans", []string{"zh-Hans", "en", "ja", "de"})
		if err != nil {
			t.Fatalf("Resolve(%s) error: %v", lang, err)
		}
		if got.Value != "文章" || !got.Fallback {
			t.Fatalf("Resolve(%s) = %+v, want {文章 true}", lang, got)
		}
	}
}

// testD03Unenabled404 covers 未启用语言 404 不静默回退: a supported but
// un-enabled language prefix must yield ErrNotFound (404), never the
// default-language name with a fallback flag.
func testD03Unenabled404(t *testing.T) {
	ctx := context.Background()
	svc, store := newFixture()
	store.SetDefaultName(KindType, 3, "电影")
	store.SetTranslation(KindType, 3, "en", "Movies")

	_, err := svc.Resolve(ctx, KindType, 3, "ja", "zh-Hans", []string{"zh-Hans", "en"})
	if !errors.Is(err, ErrNotFound) || Code(err) != CodeNotFound {
		t.Fatalf("Resolve(un-enabled) err = %v, want ErrNotFound (code not_found)", err)
	}
}

// testD03AdminNineLanguages covers 后台编辑读写走 9 语言全集: the admin edit
// read returns all 9 cells and the write path accepts every one of the 8
// non-default languages (the default language is edited via the main table, not
// an i18n row), regardless of the front-site enabled set.
func testD03AdminNineLanguages(t *testing.T) {
	ctx := context.Background()
	svc, store := newFixture()
	store.SetDefaultName(KindManga, 4, "漫画")

	cells, err := svc.AdminTranslations(ctx, KindManga, 4, "zh-Hans")
	if err != nil {
		t.Fatalf("AdminTranslations error: %v", err)
	}
	if len(cells) != 9 {
		t.Fatalf("AdminTranslations returned %d cells, want 9", len(cells))
	}
	for i, cell := range cells {
		if cell.Lang != SupportedLangs()[i] {
			t.Fatalf("cells[%d].Lang = %q, want %q", i, cell.Lang, SupportedLangs()[i])
		}
	}

	// Write every non-default language of the 9-language set.
	for _, lang := range SupportedLangs() {
		if lang == "zh-Hans" {
			continue
		}
		if _, err := svc.Upsert(ctx, KindManga, 4, lang, "zh-Hans", "漫画-"+lang); err != nil {
			t.Fatalf("Upsert(%s) error: %v", lang, err)
		}
	}

	// The 9-language read now reflects the 8 written translations; the default
	// cell stays empty (default-language name is the main-table field).
	cells, err = svc.AdminTranslations(ctx, KindManga, 4, "zh-Hans")
	if err != nil {
		t.Fatalf("AdminTranslations after writes error: %v", err)
	}
	byLang := make(map[string]AdminLang, len(cells))
	for _, c := range cells {
		byLang[c.Lang] = c
	}
	for _, lang := range SupportedLangs() {
		if lang == "zh-Hans" {
			if byLang[lang].Translated {
				t.Fatalf("default cell must be Translated=false, got %+v", byLang[lang])
			}
			continue
		}
		if !byLang[lang].Translated || byLang[lang].Name != "漫画-"+lang {
			t.Fatalf("cell %q = %+v, want Name=%q Translated=true", lang, byLang[lang], "漫画-"+lang)
		}
	}
}

// testD03CompositeKeyOverwrite covers the (entity_id, lang) composite primary
// key semantics: a second write for the same key overwrites the row instead of
// appending a duplicate.
func testD03CompositeKeyOverwrite(t *testing.T) {
	ctx := context.Background()
	svc, store := newFixture()
	store.SetDefaultName(KindRole, 5, "角色")

	if _, err := svc.Upsert(ctx, KindRole, 5, "en", "zh-Hans", "Role"); err != nil {
		t.Fatalf("first Upsert error: %v", err)
	}
	if _, err := svc.Upsert(ctx, KindRole, 5, "en", "zh-Hans", "Role v2"); err != nil {
		t.Fatalf("second Upsert error: %v", err)
	}

	rows, err := store.Translations(ctx, KindRole, 5)
	if err != nil {
		t.Fatalf("Translations error: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("translations count = %d, want 1 (composite-key overwrite)", len(rows))
	}
	if rows["en"] == nil || rows["en"].Name != "Role v2" {
		t.Fatalf("en row = %+v, want Name=Role v2", rows["en"])
	}

	got, err := svc.Resolve(ctx, KindRole, 5, "en", "zh-Hans", []string{"zh-Hans", "en"})
	if err != nil || got.Value != "Role v2" || got.Fallback {
		t.Fatalf("Resolve(en) = %+v err=%v, want {Role v2 false}", got, err)
	}
}
