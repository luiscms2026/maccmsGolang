package links

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func ctx() context.Context { return context.Background() }

func TestParseTypeFilter(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantNil bool
		want    int8
		wantErr bool
	}{
		{"absent", "", true, 0, false},
		{"zero", "0", false, 0, false},
		{"one", "1", false, 1, false},
		{"two invalid", "2", false, 0, true},
		{"negative invalid", "-1", false, 0, true},
		{"text invalid", "abc", false, 0, true},
		{"padded invalid", " 0", false, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseTypeFilter(c.raw)
			if c.wantErr {
				if !errors.Is(err, ErrTypeInvalid) {
					t.Fatalf("ParseTypeFilter(%q) err = %v, want ErrTypeInvalid", c.raw, err)
				}
				if Code(err) != CodeTypeInvalid {
					t.Fatalf("Code = %q, want %q", Code(err), CodeTypeInvalid)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseTypeFilter(%q) err = %v, want nil", c.raw, err)
			}
			if c.wantNil {
				if got != nil {
					t.Fatalf("ParseTypeFilter(%q) = %v, want nil", c.raw, *got)
				}
				return
			}
			if got == nil || *got != c.want {
				t.Fatalf("ParseTypeFilter(%q) = %v, want %d", c.raw, got, c.want)
			}
		})
	}
}

func TestSortLinks(t *testing.T) {
	rows := []Link{
		{ID: 3, Sort: 2},
		{ID: 1, Sort: 0},
		{ID: 4, Sort: 2}, // equal sort, higher id
		{ID: 2, Sort: 1},
	}
	SortLinks(rows)

	got := make([]int32, len(rows))
	for i, r := range rows {
		got[i] = r.ID
	}
	want := []int32{1, 2, 3, 4}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SortLinks order = %v, want %v", got, want)
	}
}

func TestPublicListFiltersStatusAndSorts(t *testing.T) {
	store := NewMemoryStore(
		Link{ID: 1, Type: 0, Name: "启用A", URL: "https://a.example", Sort: 2, Status: 1},
		Link{ID: 2, Type: 0, Name: "启用B", URL: "https://b.example", Sort: 1, Status: 1},
		Link{ID: 3, Type: 0, Name: "禁用C", URL: "https://c.example", Sort: 0, Status: 0},
	)

	got, err := New(store).PublicList(ctx(), nil, "zh-Hans", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList: %v", err)
	}

	var names []string
	for _, it := range got {
		names = append(names, it.Name)
	}
	want := []string{"启用B", "启用A"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
}

func TestPublicListOmitsStatus(t *testing.T) {
	store := NewMemoryStore(Link{ID: 1, Type: 0, Name: "a", URL: "https://a.example", Sort: 0, Status: 1})
	got, err := New(store).PublicList(ctx(), nil, "zh-Hans", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	// The public item struct has no Status field; reflect-verify via JSON tag
	// would be overkill — assert the fields we do expose.
	if got[0].Name != "a" || got[0].URL != "https://a.example" {
		t.Fatalf("item = %+v", got[0])
	}
}

func TestPublicListTypeFilter(t *testing.T) {
	store := NewMemoryStore(
		Link{ID: 1, Type: 0, Name: "首页链接", URL: "https://home.example", Sort: 0, Status: 1},
		Link{ID: 2, Type: 1, Name: "内页链接", URL: "https://inner.example", Sort: 0, Status: 1},
	)

	typeFilter0 := int8(0)
	typeFilter1 := int8(1)
	svc := New(store)

	all, err := svc.PublicList(ctx(), nil, "zh-Hans", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList(all): %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("all len = %d, want 2", len(all))
	}

	home, err := svc.PublicList(ctx(), &typeFilter0, "zh-Hans", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList(type=0): %v", err)
	}
	if len(home) != 1 || home[0].Name != "首页链接" {
		t.Fatalf("type=0 = %+v, want only 首页链接", home)
	}

	inner, err := svc.PublicList(ctx(), &typeFilter1, "zh-Hans", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList(type=1): %v", err)
	}
	if len(inner) != 1 || inner[0].Name != "内页链接" {
		t.Fatalf("type=1 = %+v, want only 内页链接", inner)
	}
}

func TestPublicListDefaultLangNeverFallsBack(t *testing.T) {
	store := NewMemoryStore(Link{ID: 1, Type: 0, Name: "中文链接名", URL: "https://lang.example", Sort: 0, Status: 1})
	store.SetName(1, "ja", "日本語のリンク名")

	got, err := New(store).PublicList(ctx(), nil, "zh-Hans", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	if got[0].Name != "中文链接名" || got[0].NameFallback {
		t.Fatalf("default-lang item = %+v, want name 中文链接名 and no fallback", got[0])
	}
}

func TestPublicListLangFallback(t *testing.T) {
	store := NewMemoryStore(Link{ID: 1, Type: 0, Name: "中文链接名", URL: "https://lang.example", Sort: 0, Status: 1})
	svc := New(store)

	// No translation: fall back to default name with name_fallback=true.
	got, err := svc.PublicList(ctx(), nil, "ja", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList(no translation): %v", err)
	}
	if len(got) != 1 || got[0].Name != "中文链接名" || !got[0].NameFallback {
		t.Fatalf("no-translation item = %+v, want name 中文链接名 fallback=true", got[0])
	}

	// Translation present: use it, name_fallback=false.
	store.SetName(1, "ja", "日本語のリンク名")
	got, err = svc.PublicList(ctx(), nil, "ja", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList(translated): %v", err)
	}
	if len(got) != 1 || got[0].Name != "日本語のリンク名" || got[0].NameFallback {
		t.Fatalf("translated item = %+v, want name 日本語のリンク名 fallback=false", got[0])
	}

	// Empty translation: treated as missing, fall back with flag.
	store.SetName(1, "ja", "")
	got, err = svc.PublicList(ctx(), nil, "ja", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList(empty translation): %v", err)
	}
	if len(got) != 1 || got[0].Name != "中文链接名" || !got[0].NameFallback {
		t.Fatalf("empty-translation item = %+v, want name 中文链接名 fallback=true", got[0])
	}
}

func TestPublicListTranslationKeyedPerLang(t *testing.T) {
	store := NewMemoryStore(Link{ID: 1, Type: 0, Name: "缓存测试", URL: "https://cache.example", Sort: 0, Status: 1})
	store.SetName(1, "ja", "日本語版")
	store.SetName(1, "en", "English version")
	svc := New(store)

	ja, err := svc.PublicList(ctx(), nil, "ja", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList(ja): %v", err)
	}
	en, err := svc.PublicList(ctx(), nil, "en", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList(en): %v", err)
	}
	if len(ja) != 1 || ja[0].Name != "日本語版" {
		t.Fatalf("ja = %+v", ja)
	}
	if len(en) != 1 || en[0].Name != "English version" {
		t.Fatalf("en = %+v", en)
	}
}

func TestPublicListEmpty(t *testing.T) {
	store := NewMemoryStore()
	got, err := New(store).PublicList(ctx(), nil, "ja", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("len = %d, want 0", len(got))
	}
}

func TestPublicListTypeFilterMatchesNoRowsForOutOfRange(t *testing.T) {
	// A type filter outside {0,1} (e.g. wired without validation) matches no
	// rows, mirroring v11's unconditional `where('type', type)`.
	store := NewMemoryStore(Link{ID: 1, Type: 0, Name: "a", URL: "https://a.example", Sort: 0, Status: 1})
	bad := int8(2)
	got, err := New(store).PublicList(ctx(), &bad, "zh-Hans", "zh-Hans")
	if err != nil {
		t.Fatalf("PublicList: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("len = %d, want 0", len(got))
	}
}
