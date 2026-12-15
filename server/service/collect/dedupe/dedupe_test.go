package dedupe

import (
	"context"
	"reflect"
	"testing"
)

func TestRuleLetterTables(t *testing.T) {
	wantIn := map[Mid][]string{
		MidVod:     {"a", "b", "c", "d", "e", "f", "g", "h"},
		MidArt:     {"a", "b"},
		MidManga:   {"a", "b"},
		MidActor:   {"a", "b", "c"},
		MidRole:    {"a", "b", "c", "d"},
		MidWebsite: {"a", "b", "c"},
		MidComment: {"a", "b", "c"},
	}
	wantUp := map[Mid][]string{
		MidVod:     {"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t", "u", "v", "w"},
		MidArt:     {"a", "b", "c", "d", "e", "f"},
		MidManga:   {"a"},
		MidActor:   {"a", "b", "c", "d", "e"},
		MidRole:    {"a", "b", "c"},
		MidWebsite: {"a", "b", "c", "d", "e"},
		MidComment: {"a"},
	}
	for mid, want := range wantIn {
		if got := InruleLetters(mid); !reflect.DeepEqual(got, want) {
			t.Errorf("InruleLetters(%d) = %v, want %v", mid, got, want)
		}
	}
	for mid, want := range wantUp {
		if got := UpruleLetters(mid); !reflect.DeepEqual(got, want) {
			t.Errorf("UpruleLetters(%d) = %v, want %v", mid, got, want)
		}
	}
	if got := InruleLetters(Mid(999)); got != nil {
		t.Errorf("InruleLetters(unknown) = %v, want nil", got)
	}
}

func TestSplitList(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"single", "张三", []string{"张三"}},
		{"comma", "张三,李四", []string{"张三", "李四"}},
		{"fullwidth comma", "张三，李四", []string{"张三", "李四"}},
		{"slash", "张三/李四", []string{"张三", "李四"}},
		{"pipe", "张三|李四", []string{"张三", "李四"}},
		{"ideographic comma", "张三、李四", []string{"张三", "李四"}},
		{"mixed dedup keeps order", " 张三 ,李四,张三、王五 ", []string{"张三", "李四", "王五"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SplitList(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("SplitList(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

func TestFilled(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"   ", false},
		{"0", false},
		{" 0 ", false},
		{"a", true},
		{"0a", true},
		{"00", true},
	}
	for _, c := range cases {
		if got := Filled(c.in); got != c.want {
			t.Errorf("Filled(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestParseYearAndDouban(t *testing.T) {
	for _, s := range []string{"", "abc", "2024abc", " 2024"} {
		if got := ParseYear(s); got != 0 {
			t.Errorf("ParseYear(%q) = %d, want 0", s, got)
		}
	}
	if got := ParseYear("2024"); got != 2024 {
		t.Errorf("ParseYear(%q) = %d, want 2024", "2024", got)
	}
	if got := ParseYear("0"); got != 0 {
		t.Errorf("ParseYear(%q) = %d, want 0", "0", got)
	}

	if got := ParseDoubanID("123"); got != 123 {
		t.Errorf("ParseDoubanID(%q) = %d, want 123", "123", got)
	}
	if got := ParseDoubanID("123abc"); got != 123 {
		t.Errorf("ParseDoubanID(%q) = %d, want 123", "123abc", got)
	}
	if got := ParseDoubanID("abc"); got != 0 {
		t.Errorf("ParseDoubanID(%q) = %d, want 0", "abc", got)
	}
	if got := ParseDoubanID(""); got != 0 {
		t.Errorf("ParseDoubanID(%q) = %d, want 0", "", got)
	}
}

// TestParseDoubanID covers the PHP (int) cast fidelity edge cases the previous
// hand-written approximation missed: exponent/decimal prefixes, overflow
// saturation at the int64 boundaries and NaN/Inf handling.
func TestParseDoubanID(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"", 0},
		{"abc", 0},
		{"123", 123},
		{"123abc", 123},
		{" 123 ", 123},
		{"+123", 123},
		{"-123", -123},
		{"1e3", 1000},
		{"1E3", 1000},
		{"1.5e2", 150},
		{"9.9e2", 990},
		{"1.5", 1},
		{"0.5", 0},
		{"1.", 1},
		{".5", 0},
		{".5e2", 50},
		{"0x1A", 0},
		{"0123", 123},
		{"1_000", 1},
		{"1e", 1},
		{"e3", 0},
		{"inf", 0},
		{"nan", 0},
		{"9223372036854775807", 9223372036854775807},
		{"9223372036854775808", 9223372036854775807},
		{"999999999999999999999999", 9223372036854775807},
		{"-9223372036854775808", -9223372036854775808},
		{"-9223372036854775809", -9223372036854775808},
		{"1e999999", 0},
		{"1e-999999", 0},
		{"1e19", 9223372036854775807},
		{"2e63", 9223372036854775807},
		{"9223372036854775807.0", 9223372036854775807},
	}
	for _, c := range cases {
		if got := ParseDoubanID(c.in); got != c.want {
			t.Errorf("ParseDoubanID(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestBuildMatchVodFallback(t *testing.T) {
	item := Item{Area: "大陆", Lang: "国语", Actor: "张三,李四", Director: "王五", DoubanID: "123"}
	// Empty inrule: no condition forms -> name fallback.
	m := BuildMatch(MidVod, nil, 7, "片名", 2024, item)
	if !m.hasName || m.name != "片名" {
		t.Fatalf("empty inrule should fall back to name, got %+v", m)
	}
	if m.hasType || m.hasYear || m.hasArea || m.hasLang || m.hasActor || m.hasDirector || m.hasDouban {
		t.Fatalf("fallback match must be name-only, got %+v", m)
	}

	// Selected letters whose values are all empty -> name fallback too.
	m = BuildMatch(MidVod, []string{"c", "d", "e"}, 7, "片名", 0, Item{})
	if !m.hasName || m.hasType || m.hasYear || m.hasArea || m.hasLang {
		t.Fatalf("all-empty values should fall back to name, got %+v", m)
	}
}

func TestBuildMatchVodConditions(t *testing.T) {
	item := Item{Area: "大陆", Lang: "国语", Actor: "张三,李四", Director: "王五", DoubanID: "123"}

	// Full letter set a-h: every condition forms.
	m := BuildMatch(MidVod, []string{"a", "b", "c", "d", "e", "f", "g", "h"}, 7, "片名", 2024, item)
	if !m.hasName || m.name != "片名" {
		t.Errorf("a should set name, got %+v", m)
	}
	if !m.hasType || m.typeID != 7 {
		t.Errorf("b should set type_id=7, got %+v", m)
	}
	if !m.hasYear || m.year != 2024 {
		t.Errorf("c should set year=2024, got %+v", m)
	}
	if !m.hasArea || m.area != "大陆" {
		t.Errorf("d should set area, got %+v", m)
	}
	if !m.hasLang || m.lang != "国语" {
		t.Errorf("e should set lang, got %+v", m)
	}
	if !m.hasActor || !reflect.DeepEqual(m.actor, []string{"张三", "李四"}) {
		t.Errorf("f should set actor, got %+v", m)
	}
	if !m.hasDirector || !reflect.DeepEqual(m.director, []string{"王五"}) {
		t.Errorf("g should set director, got %+v", m)
	}
	if !m.hasDouban || m.doubanID != 123 {
		t.Errorf("h should set douban_id=123, got %+v", m)
	}

	// c with year 0 does not form; h with douban 0 does not form.
	m = BuildMatch(MidVod, []string{"c", "h"}, 7, "片名", 0, Item{DoubanID: "0"})
	if m.hasYear || m.hasDouban {
		t.Errorf("zero year/douban must not form conditions, got %+v", m)
	}

	// d/e with "0" treated as empty (filled semantics) -> no condition.
	m = BuildMatch(MidVod, []string{"d", "e"}, 7, "片名", 0, Item{Area: "0", Lang: "0"})
	if m.hasArea || m.hasLang {
		t.Errorf("area/lang \"0\" must not form conditions, got %+v", m)
	}
}

func TestBuildMatchPersonLetters(t *testing.T) {
	// f alone with empty actor: no condition -> fallback name.
	m := BuildMatch(MidVod, []string{"f"}, 7, "片名", 0, Item{Actor: ""})
	if m.hasActor || m.hasDirector {
		t.Errorf("f with empty actor must not form person condition, got %+v", m)
	}
	if !m.hasName {
		t.Errorf("empty f should fall back to name, got %+v", m)
	}

	// f alone with actors: actor-any only, no director.
	m = BuildMatch(MidVod, []string{"f"}, 7, "片名", 0, Item{Actor: "张三"})
	if !m.hasActor || m.hasDirector {
		t.Errorf("f alone should set actor only, got %+v", m)
	}

	// g alone with directors: director-exact only.
	m = BuildMatch(MidVod, []string{"g"}, 7, "片名", 0, Item{Director: "王五"})
	if m.hasActor || !m.hasDirector {
		t.Errorf("g alone should set director only, got %+v", m)
	}

	// f+g both: both conditions set (OR in Matches).
	m = BuildMatch(MidVod, []string{"f", "g"}, 7, "片名", 0, Item{Actor: "张三", Director: "王五"})
	if !m.hasActor || !m.hasDirector {
		t.Errorf("f+g should set both, got %+v", m)
	}
}

func TestBuildMatchArtMangaAlwaysName(t *testing.T) {
	for _, mid := range []Mid{MidArt, MidManga} {
		m := BuildMatch(mid, nil, 7, "文章", 0, Item{})
		if !m.hasName || m.name != "文章" {
			t.Errorf("mid %d must always match by name, got %+v", mid, m)
		}
		if m.hasType {
			t.Errorf("mid %d with empty inrule must not set type, got %+v", mid, m)
		}

		// b adds type_id; a is accepted but has no extra effect.
		m = BuildMatch(mid, []string{"a", "b"}, 7, "文章", 0, Item{})
		if !m.hasName || m.name != "文章" {
			t.Errorf("mid %d name must hold, got %+v", mid, m)
		}
		if !m.hasType || m.typeID != 7 {
			t.Errorf("mid %d b should set type_id=7, got %+v", mid, m)
		}

		// Invalid letters are silently dropped.
		m = BuildMatch(mid, []string{"z"}, 7, "文章", 0, Item{})
		if !m.hasName || m.hasType {
			t.Errorf("mid %d invalid letter must be dropped, got %+v", mid, m)
		}
	}
}

func TestMatchMatches(t *testing.T) {
	row := Row{ID: 1, Name: "片名", TypeID: 7, Year: 2024, Area: "大陆", Lang: "国语", DoubanID: 123,
		Actors: []string{"张三", "李四"}, Directors: []string{"王五", "赵六"}}

	// Exact full match.
	m := BuildMatch(MidVod, []string{"a", "b", "c", "d", "e", "f", "g", "h"}, 7, "片名", 2024,
		Item{Area: "大陆", Lang: "国语", Actor: "张三,李四", Director: "王五,赵六", DoubanID: "123"})
	if !m.Matches(row) {
		t.Fatalf("expected full match to pass, got %+v", m)
	}

	// Name mismatch.
	bad := row
	bad.Name = "别的"
	if m.Matches(bad) {
		t.Error("name mismatch must fail")
	}

	// Year mismatch.
	bad = row
	bad.Year = 2025
	if m.Matches(bad) {
		t.Error("year mismatch must fail")
	}

	// Actor-any: candidate has one wanted actor.
	m = BuildMatch(MidVod, []string{"f"}, 0, "", 0, Item{Actor: "李四"})
	if !m.Matches(row) {
		t.Error("actor-any should match when candidate has any wanted actor")
	}
	m = BuildMatch(MidVod, []string{"f"}, 0, "", 0, Item{Actor: "王五"})
	if m.Matches(row) {
		t.Error("actor-any should not match a non-actor name")
	}

	// Director-exact: order-insensitive exact set.
	m = BuildMatch(MidVod, []string{"g"}, 0, "", 0, Item{Director: "赵六,王五"})
	if !m.Matches(row) {
		t.Error("director-exact should match order-insensitively")
	}
	m = BuildMatch(MidVod, []string{"g"}, 0, "", 0, Item{Director: "王五"})
	if m.Matches(row) {
		t.Error("director-exact must not match a subset")
	}
	m = BuildMatch(MidVod, []string{"g"}, 0, "", 0, Item{Director: "王五,赵六,钱七"})
	if m.Matches(row) {
		t.Error("director-exact must not match a superset")
	}

	// f+g: OR semantics — director differs but actor hits -> match.
	m = BuildMatch(MidVod, []string{"f", "g"}, 0, "", 0, Item{Actor: "张三", Director: "钱七"})
	if !m.Matches(row) {
		t.Error("f+g should match via actor even when director set differs")
	}
	// f+g: actor misses but director set equal -> match.
	m = BuildMatch(MidVod, []string{"f", "g"}, 0, "", 0, Item{Actor: "钱七", Director: "赵六,王五"})
	if !m.Matches(row) {
		t.Error("f+g should match via director even when actor misses")
	}
	// f+g: both miss -> fail.
	m = BuildMatch(MidVod, []string{"f", "g"}, 0, "", 0, Item{Actor: "钱七", Director: "钱七"})
	if m.Matches(row) {
		t.Error("f+g should fail when both director and actor miss")
	}
}

// memRepo is an in-memory Repository double for tests.
type memRepo struct {
	rows map[Mid][]Row
}

func (r *memRepo) Candidates(_ context.Context, mid Mid) ([]Row, error) {
	return r.rows[mid], nil
}

func TestFindExistingLowestID(t *testing.T) {
	repo := &memRepo{rows: map[Mid][]Row{
		MidVod: {
			{ID: 5, Name: "片名", TypeID: 7},
			{ID: 2, Name: "片名", TypeID: 7},
			{ID: 9, Name: "片名", TypeID: 7},
		},
	}}
	got, found, err := FindExisting(context.Background(), repo, MidVod, []string{"a", "b"}, 7, "片名", 0, Item{})
	if err != nil {
		t.Fatalf("FindExisting error: %v", err)
	}
	if !found || got.ID != 2 {
		t.Fatalf("FindExisting = (%v, %v), want id 2 (lowest)", got, found)
	}

	// Name fallback when inrule empty: still finds the lowest id by name.
	got, found, _ = FindExisting(context.Background(), repo, MidVod, nil, 7, "片名", 0, Item{})
	if !found || got.ID != 2 {
		t.Fatalf("fallback FindExisting = (%v, %v), want id 2", got, found)
	}

	// No match.
	_, found, _ = FindExisting(context.Background(), repo, MidVod, []string{"a"}, 7, "不存在", 0, Item{})
	if found {
		t.Fatal("expected no match")
	}
}

func TestFindExistingArtManga(t *testing.T) {
	repo := &memRepo{rows: map[Mid][]Row{
		MidArt: {
			{ID: 1, Name: "文章A", TypeID: 3},
			{ID: 2, Name: "文章A", TypeID: 4},
		},
	}}
	// art always by name; with `b` additionally by type_id.
	got, found, _ := FindExisting(context.Background(), repo, MidArt, []string{"a", "b"}, 4, "文章A", 0, Item{})
	if !found || got.ID != 2 {
		t.Fatalf("art name+type = (%v, %v), want id 2", got, found)
	}
	got, found, _ = FindExisting(context.Background(), repo, MidArt, []string{"a"}, 4, "文章A", 0, Item{})
	if !found || got.ID != 1 {
		t.Fatalf("art name-only = (%v, %v), want id 1 (lowest)", got, found)
	}
}

func TestFindExistingSkipsRecycled(t *testing.T) {
	// Recycled rows are excluded by the repository contract; the double models
	// that by simply not returning them. A row that is present but does not
	// satisfy the match is also correctly skipped.
	repo := &memRepo{rows: map[Mid][]Row{
		MidVod: {
			{ID: 1, Name: "其他", TypeID: 7},
			{ID: 2, Name: "片名", TypeID: 7},
		},
	}}
	got, found, _ := FindExisting(context.Background(), repo, MidVod, []string{"a", "b"}, 7, "片名", 0, Item{})
	if !found || got.ID != 2 {
		t.Fatalf("FindExisting = (%v, %v), want id 2", got, found)
	}
}
