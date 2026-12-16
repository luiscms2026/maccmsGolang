package i18n

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// The tests in this file exercise the D03 catalog multi-language slice with
// synthetic values only. The two acceptance assertions of the slice are:
//
//   - 单语不发布未启用语言链接 (a single-language site never publishes
//     un-enabled language alternates) — TestHreflangLangs / TestServiceHreflang.
//   - 缺译回退默认语言且 name_fallback=true (a missing translation falls back
//     to the default language with name_fallback=true) — TestPickName /
//     TestServiceResolve.
//
// Plus the un-enabled-language 404 guard (no silent fallback) and the admin
// 9-language read/write ceiling. The domain-level TestD03 umbrella lives in
// d03_test.go.

func TestPickName(t *testing.T) {
	cases := []struct {
		name        string
		lang        string
		defaultLang string
		base        string
		translated  string
		wantName    string
		wantFB      bool
	}{
		{
			name: "default language never falls back",
			lang: "zh-Hans", defaultLang: "zh-Hans",
			base: "电影", translated: "Movies",
			wantName: "电影", wantFB: false,
		},
		{
			name: "default language with empty base",
			lang: "zh-Hans", defaultLang: "zh-Hans",
			base: "", translated: "Movies",
			wantName: "", wantFB: false,
		},
		{
			name: "non-default with translation",
			lang: "en", defaultLang: "zh-Hans",
			base: "电影", translated: "Movies",
			wantName: "Movies", wantFB: false,
		},
		{
			name: "non-default missing translation falls back",
			lang: "en", defaultLang: "zh-Hans",
			base: "电影", translated: "",
			wantName: "电影", wantFB: true,
		},
		{
			name: "non-default empty translation falls back",
			lang: "ja", defaultLang: "zh-Hans",
			base: "电影", translated: "",
			wantName: "电影", wantFB: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotName, gotFB := PickName(tc.lang, tc.defaultLang, tc.base, tc.translated)
			if gotName != tc.wantName || gotFB != tc.wantFB {
				t.Fatalf("PickName(%q,%q,%q,%q) = (%q,%v), want (%q,%v)",
					tc.lang, tc.defaultLang, tc.base, tc.translated,
					gotName, gotFB, tc.wantName, tc.wantFB)
			}
		})
	}
}

func TestTranslatedLangs(t *testing.T) {
	got := TranslatedLangs("zh-Hans", map[string]string{
		"en": "Movies",
		"ja": "",
		"de": "Filme",
		// zh-Hans in the map must be ignored (default language content is the
		// main table, always "present", never read from translations).
		"zh-Hans": "ignored",
	})
	want := []string{"zh-Hans", "de", "en"} // default first, then ascending
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TranslatedLangs = %v, want %v", got, want)
	}

	// No translations at all still yields the default language.
	if got := TranslatedLangs("zh-Hans", nil); !reflect.DeepEqual(got, []string{"zh-Hans"}) {
		t.Fatalf("TranslatedLangs(nil) = %v, want [zh-Hans]", got)
	}
}

func TestHreflangLangs(t *testing.T) {
	translated := []string{"zh-Hans", "de", "en", "ja"}

	t.Run("single language publishes only default", func(t *testing.T) {
		// 单语站点：仅默认语言启用，en/de/ja 译文存在但不得发布其链接。
		got := HreflangLangs(translated, []string{"zh-Hans"})
		if !reflect.DeepEqual(got, []string{"zh-Hans"}) {
			t.Fatalf("single-language hreflang = %v, want [zh-Hans]", got)
		}
	})

	t.Run("multilingual publishes enabled translations", func(t *testing.T) {
		got := HreflangLangs(translated, []string{"zh-Hans", "en", "ja"})
		if !reflect.DeepEqual(got, []string{"zh-Hans", "en", "ja"}) {
			t.Fatalf("hreflang = %v, want [zh-Hans en ja]", got)
		}
	})

	t.Run("un-enabled language never published", func(t *testing.T) {
		// de has a translation but is not enabled -> must be dropped.
		got := HreflangLangs(translated, []string{"zh-Hans", "en"})
		if !reflect.DeepEqual(got, []string{"zh-Hans", "en"}) {
			t.Fatalf("hreflang = %v, want [zh-Hans en]", got)
		}
	})

	t.Run("default always published even absent from enabled", func(t *testing.T) {
		// The default language is always servable, so it stays first even when
		// the caller's enabled set omits it.
		got := HreflangLangs(translated, []string{"fr"})
		if !reflect.DeepEqual(got, []string{"zh-Hans"}) {
			t.Fatalf("hreflang with default absent from enabled = %v, want [zh-Hans]", got)
		}
	})
}

func TestEnabled(t *testing.T) {
	enabled := []string{"zh-Hans", "en"}

	if !Enabled("", "zh-Hans", enabled) {
		t.Fatal("empty lang (no prefix, default language) must be servable")
	}
	if !Enabled("zh-Hans", "zh-Hans", enabled) {
		t.Fatal("the default language code must be servable")
	}
	if !Enabled("en", "zh-Hans", enabled) {
		t.Fatal("enabled language must be servable")
	}
	// ja is a supported 9-language but not enabled -> 404, never a silent
	// fallback to the default language.
	if Enabled("ja", "zh-Hans", enabled) {
		t.Fatal("un-enabled language must be rejected (404), not silently fallen back")
	}
	if Enabled("de", "zh-Hans", nil) {
		t.Fatal("no enabled languages must reject any non-default lang")
	}
	// The default language is servable even when the enabled set omits it.
	if !Enabled("zh-Hans", "zh-Hans", nil) {
		t.Fatal("default language must be servable even with an empty enabled set")
	}
}

func TestSupportedLangs(t *testing.T) {
	got := SupportedLangs()
	want := []string{"zh-Hans", "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SupportedLangs = %v, want %v", got, want)
	}
	for _, l := range want {
		if !IsSupported(l) {
			t.Fatalf("IsSupported(%q) = false, want true", l)
		}
	}
	for _, bad := range []string{"", "zh", "cn", "en-US", "zh-CN", "pt-BR"} {
		if IsSupported(bad) {
			t.Fatalf("IsSupported(%q) = true, want false", bad)
		}
	}
}

func TestKindModel(t *testing.T) {
	want := []struct {
		kind  Kind
		table string
		fk    string
	}{
		{KindType, "type_i18n", "type_id"},
		{KindArt, "art_i18n", "art_id"},
		{KindManga, "manga_i18n", "manga_id"},
		{KindActor, "actor_i18n", "actor_id"},
		{KindRole, "role_i18n", "role_id"},
		{KindTopic, "topic_i18n", "topic_id"},
		{KindWebsite, "website_i18n", "website_id"},
	}
	kinds := AllKinds()
	if len(kinds) != len(want) {
		t.Fatalf("AllKinds = %v, want %d kinds", kinds, len(want))
	}
	for i, w := range want {
		if kinds[i] != w.kind {
			t.Fatalf("AllKinds[%d] = %q, want %q", i, kinds[i], w.kind)
		}
		if !w.kind.Valid() {
			t.Fatalf("kind %q should be Valid", w.kind)
		}
		if w.kind.Table() != w.table {
			t.Fatalf("kind %q Table = %q, want %q", w.kind, w.kind.Table(), w.table)
		}
		if w.kind.FKColumn() != w.fk {
			t.Fatalf("kind %q FKColumn = %q, want %q", w.kind, w.kind.FKColumn(), w.fk)
		}
	}
	if Kind("vod").Valid() {
		t.Fatal("Kind(vod) should not be Valid (not one of the seven)")
	}
}

func TestServiceResolve(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SetDefaultName(KindType, 7, "电影")
	store.SetTranslation(KindType, 7, "en", "Movies")
	svc := New(store)
	enabled := []string{"zh-Hans", "en"}

	t.Run("default language reads main table", func(t *testing.T) {
		got, err := svc.Resolve(ctx, KindType, 7, "zh-Hans", "zh-Hans", enabled)
		if err != nil {
			t.Fatalf("Resolve error: %v", err)
		}
		if got.Value != "电影" || got.Fallback {
			t.Fatalf("Resolve(default) = %+v, want {电影 false}", got)
		}
	})

	t.Run("empty lang means default language", func(t *testing.T) {
		got, err := svc.Resolve(ctx, KindType, 7, "", "zh-Hans", enabled)
		if err != nil {
			t.Fatalf("Resolve error: %v", err)
		}
		if got.Value != "电影" || got.Fallback {
			t.Fatalf("Resolve(empty) = %+v, want {电影 false}", got)
		}
	})

	t.Run("translated language reads i18n", func(t *testing.T) {
		got, err := svc.Resolve(ctx, KindType, 7, "en", "zh-Hans", enabled)
		if err != nil {
			t.Fatalf("Resolve error: %v", err)
		}
		if got.Value != "Movies" || got.Fallback {
			t.Fatalf("Resolve(en) = %+v, want {Movies false}", got)
		}
	})

	t.Run("missing translation falls back with name_fallback", func(t *testing.T) {
		// 缺译回退默认语言且 name_fallback=true
		got, err := svc.Resolve(ctx, KindType, 7, "ja", "zh-Hans", []string{"zh-Hans", "en", "ja"})
		if err != nil {
			t.Fatalf("Resolve error: %v", err)
		}
		if got.Value != "电影" || !got.Fallback {
			t.Fatalf("Resolve(ja) = %+v, want {电影 true}", got)
		}
	})

	t.Run("un-enabled language is not_found not silent fallback", func(t *testing.T) {
		// ja is a supported language but not enabled -> 404 (ErrNotFound),
		// never a silent fallback to the default-language name.
		_, err := svc.Resolve(ctx, KindType, 7, "ja", "zh-Hans", enabled)
		if !errors.Is(err, ErrNotFound) || Code(err) != CodeNotFound {
			t.Fatalf("Resolve(un-enabled) err = %v, want ErrNotFound (code not_found)", err)
		}
	})

	t.Run("missing entity is not_found", func(t *testing.T) {
		_, err := svc.Resolve(ctx, KindType, 999, "en", "zh-Hans", enabled)
		if !errors.Is(err, ErrNotFound) || Code(err) != CodeNotFound {
			t.Fatalf("Resolve(missing) err = %v, want ErrNotFound (code not_found)", err)
		}
	})

	t.Run("invalid kind is validation_failed", func(t *testing.T) {
		_, err := svc.Resolve(ctx, Kind("vod"), 7, "en", "zh-Hans", enabled)
		if !errors.Is(err, ErrValidationFailed) || Code(err) != CodeValidationFailed {
			t.Fatalf("Resolve(invalid kind) err = %v, want ErrValidationFailed", err)
		}
	})
}

func TestServiceTranslatedLangsAndHreflang(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SetDefaultName(KindArt, 1, "文章")
	store.SetTranslation(KindArt, 1, "en", "Article")
	store.SetTranslation(KindArt, 1, "ja", "記事") // has translation but will not be enabled
	svc := New(store)

	translated, err := svc.TranslatedLangs(ctx, KindArt, 1, "zh-Hans")
	if err != nil {
		t.Fatalf("TranslatedLangs error: %v", err)
	}
	if want := []string{"zh-Hans", "en", "ja"}; !reflect.DeepEqual(translated, want) {
		t.Fatalf("TranslatedLangs = %v, want %v", translated, want)
	}

	// 单语站点：en/ja 有译文但未启用 -> hreflang 只发布默认语言。
	got, err := svc.Hreflang(ctx, KindArt, 1, "zh-Hans", []string{"zh-Hans"})
	if err != nil {
		t.Fatalf("Hreflang error: %v", err)
	}
	if want := []string{"zh-Hans"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("single-language Hreflang = %v, want %v", got, want)
	}

	// 启用 en 后 hreflang 发布默认 + en，ja 仍未启用故不发布。
	got, err = svc.Hreflang(ctx, KindArt, 1, "zh-Hans", []string{"zh-Hans", "en"})
	if err != nil {
		t.Fatalf("Hreflang error: %v", err)
	}
	if want := []string{"zh-Hans", "en"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Hreflang = %v, want %v", got, want)
	}

	// 缺实体 -> not_found。
	if _, err := svc.Hreflang(ctx, KindArt, 999, "zh-Hans", []string{"zh-Hans"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Hreflang(missing) err = %v, want ErrNotFound", err)
	}

	// 非七实体 Kind -> validation_failed。
	if _, err := svc.TranslatedLangs(ctx, Kind("vod"), 1, "zh-Hans"); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("TranslatedLangs(invalid kind) err = %v, want ErrValidationFailed", err)
	}
}

func TestServiceUpsert(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SetDefaultName(KindTopic, 3, "专题")
	svc := New(store)

	t.Run("supported non-default language writes", func(t *testing.T) {
		tr, err := svc.Upsert(ctx, KindTopic, 3, "en", "zh-Hans", "Topic")
		if err != nil {
			t.Fatalf("Upsert error: %v", err)
		}
		if tr == nil || tr.Name != "Topic" || tr.Status != 1 || tr.Source != "manual" {
			t.Fatalf("Upsert = %+v, want name=Topic status=1 source=manual", tr)
		}
		if tr.UpdatedAt.IsZero() {
			t.Fatalf("Upsert.UpdatedAt must be non-zero (v11 sets updated_at on write)")
		}
		// The write is readable back through Resolve.
		got, err := svc.Resolve(ctx, KindTopic, 3, "en", "zh-Hans", []string{"zh-Hans", "en"})
		if err != nil || got.Value != "Topic" || got.Fallback {
			t.Fatalf("Resolve after upsert = %+v err=%v, want {Topic false}", got, err)
		}
	})

	t.Run("second upsert overwrites same composite key", func(t *testing.T) {
		// 同一 (entity_id, lang) 二次写是覆盖不是新增行。
		tr, err := svc.Upsert(ctx, KindTopic, 3, "en", "zh-Hans", "Topic v2")
		if err != nil {
			t.Fatalf("second Upsert error: %v", err)
		}
		if tr.Name != "Topic v2" {
			t.Fatalf("second Upsert name = %q, want %q", tr.Name, "Topic v2")
		}
		rows, err := store.Translations(ctx, KindTopic, 3)
		if err != nil {
			t.Fatalf("Translations error: %v", err)
		}
		if len(rows) != 1 {
			t.Fatalf("translations count after overwrite = %d, want 1 (composite key overwrite)", len(rows))
		}
		if rows["en"] == nil || rows["en"].Name != "Topic v2" {
			t.Fatalf("en row after overwrite = %+v, want name=Topic v2", rows["en"])
		}
	})

	t.Run("unsupported language rejected", func(t *testing.T) {
		_, err := svc.Upsert(ctx, KindTopic, 3, "cn", "zh-Hans", "X")
		if !errors.Is(err, ErrValidationFailed) || Code(err) != CodeValidationFailed {
			t.Fatalf("Upsert(cn) err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("default language rejected", func(t *testing.T) {
		_, err := svc.Upsert(ctx, KindTopic, 3, "zh-Hans", "zh-Hans", "X")
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Upsert(default) err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("missing entity rejected", func(t *testing.T) {
		_, err := svc.Upsert(ctx, KindTopic, 999, "en", "zh-Hans", "X")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("Upsert(missing) err = %v, want ErrNotFound", err)
		}
	})

	t.Run("invalid kind rejected", func(t *testing.T) {
		_, err := svc.Upsert(ctx, Kind("vod"), 3, "en", "zh-Hans", "X")
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Upsert(invalid kind) err = %v, want ErrValidationFailed", err)
		}
	})
}

func TestServiceSevenKindsReadWrite(t *testing.T) {
	// 七实体逐一读写：每种 Kind 都能建默认名、写译文、回退读取。
	ctx := context.Background()
	store := NewMemoryStore()
	svc := New(store)

	for i, kind := range AllKinds() {
		id := int32(100 + i)
		store.SetDefaultName(kind, id, kind.Table()+"-default")
		tr, err := svc.Upsert(ctx, kind, id, "en", "zh-Hans", kind.Table()+"-en")
		if err != nil {
			t.Fatalf("Upsert(%s) error: %v", kind, err)
		}
		if tr.Name != kind.Table()+"-en" {
			t.Fatalf("Upsert(%s).Name = %q", kind, tr.Name)
		}
		got, err := svc.Resolve(ctx, kind, id, "en", "zh-Hans", []string{"zh-Hans", "en"})
		if err != nil || got.Value != kind.Table()+"-en" || got.Fallback {
			t.Fatalf("Resolve(%s, en) = %+v err=%v", kind, got, err)
		}
		// 未译语言回退默认名，name_fallback=true。
		gotJa, err := svc.Resolve(ctx, kind, id, "ja", "zh-Hans", []string{"zh-Hans", "en", "ja"})
		if err != nil || gotJa.Value != kind.Table()+"-default" || !gotJa.Fallback {
			t.Fatalf("Resolve(%s, ja) = %+v err=%v, want default with fallback", kind, gotJa, err)
		}
	}
}

func TestServiceAdminTranslations(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SetDefaultName(KindWebsite, 11, "官网")
	store.SetTranslation(KindWebsite, 11, "en", "Official site")
	svc := New(store)

	cells, err := svc.AdminTranslations(ctx, KindWebsite, 11, "zh-Hans")
	if err != nil {
		t.Fatalf("AdminTranslations error: %v", err)
	}

	// 后台编辑读写走 9 语言全集：即使前台只启用 1 种语言，也返回全部 9 格。
	if len(cells) != 9 {
		t.Fatalf("AdminTranslations returned %d cells, want 9 (full set)", len(cells))
	}
	wantLangs := SupportedLangs()
	for i, cell := range cells {
		if cell.Lang != wantLangs[i] {
			t.Fatalf("cells[%d].Lang = %q, want %q (canonical order)", i, cell.Lang, wantLangs[i])
		}
	}

	byLang := map[string]AdminLang{}
	for _, c := range cells {
		byLang[c.Lang] = c
	}

	// 默认语言：i18n 网格无默认语言行（v11 detail() 读 i18n 表，默认语言无行），
	// 所以该格 Name 为空、translated=false；默认语言名字在主表，由实体 detail
	// 单独返回。
	if d := byLang["zh-Hans"]; d.Name != "" || d.Translated {
		t.Fatalf("default cell = %+v, want {Name= Translated=false}", d)
	}
	// 已译语言。
	if e := byLang["en"]; e.Name != "Official site" || !e.Translated {
		t.Fatalf("en cell = %+v, want {Name=Official site Translated=true}", e)
	}
	// 未译语言仍出现（9 语言全集），只是 translated=false 且名字为空。
	if ja := byLang["ja"]; ja.Name != "" || ja.Translated {
		t.Fatalf("ja cell = %+v, want {Name= Translated=false}", ja)
	}

	// 缺实体 -> not_found。
	if _, err := svc.AdminTranslations(ctx, KindWebsite, 999, "zh-Hans"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AdminTranslations(missing) err = %v, want ErrNotFound", err)
	}
	// 非七实体 -> validation_failed。
	if _, err := svc.AdminTranslations(ctx, Kind("vod"), 11, "zh-Hans"); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("AdminTranslations(invalid kind) err = %v, want ErrValidationFailed", err)
	}
}
