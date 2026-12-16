package meilisync

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// ——— test fakes ———

type fakeTaxonomy struct {
	tags    map[int][]string
	classes map[int][]string
}

func (f *fakeTaxonomy) TagNames(_ context.Context, mid, rid int) ([]string, error) {
	return f.tags[mid*1000+rid], nil
}

func (f *fakeTaxonomy) ClassNames(_ context.Context, mid, rid int) ([]string, error) {
	return f.classes[mid*1000+rid], nil
}

type fakePersons struct {
	byVod map[int][]Person
}

func (f *fakePersons) Persons(_ context.Context, vodID int) ([]Person, error) {
	return f.byVod[vodID], nil
}

// testVariants converts 软↔軟 in both directions.
func testVariants(text string, toSimplified bool) string {
	if toSimplified {
		return strings.ReplaceAll(text, "軟", "软")
	}
	return strings.ReplaceAll(text, "软", "軟")
}

var testPinyinTable = map[rune]string{
	'电': "dian", '影': "ying", '动': "dong", '画': "hua", '漫': "man", '番': "fan", '剧': "ju",
}

func testPinyin(text string, full bool) string {
	var out []rune
	for _, r := range strings.Trim(text, " \t\n\r") {
		if r < utf8.RuneSelf {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == ' ' {
				out = append(out, r)
			}
			continue
		}
		if p, ok := testPinyinTable[r]; ok {
			if full {
				out = append(out, []rune(p)...)
			} else {
				out = append(out, []rune(p)[0])
			}
		}
	}
	return strings.NewReplacer(" ", "").Replace(string(out))
}

func newTestMapper() *MeiliDocumentMapper {
	return NewDocumentMapper(
		WithTaxonomy(&fakeTaxonomy{
			tags:    map[int][]string{1*1000 + 1: {"动画", "热血"}},
			classes: map[int][]string{1*1000 + 1: {"连载"}},
		}),
		WithPersons(&fakePersons{byVod: map[int][]Person{
			1: {
				{Role: 1, Name: "张三"},
				{Role: 2, Name: "李四"},
				{Role: 3, Name: "王五"},
				{Role: 4, Name: "赵六"},
			},
		}}),
		WithVariants(testVariants),
		WithPinyin(testPinyin),
	)
}

func TestMapperIsVisible(t *testing.T) {
	m := NewDocumentMapper()

	recycled := time.Now()
	cases := []struct {
		name string
		row  Row
		want bool
	}{
		{"visible", Row{"status": 1, "recycled_at": nil}, true},
		{"status_zero", Row{"status": 0, "recycled_at": nil}, false},
		{"status_four", Row{"status": 4, "recycled_at": nil}, false},
		{"recycled", Row{"status": 1, "recycled_at": recycled}, false},
		{"recycled_pointer", Row{"status": 1, "recycled_at": &recycled}, false},
		{"missing_status", Row{"recycled_at": nil}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := m.IsVisible(c.row); got != c.want {
				t.Fatalf("IsVisible(%v) = %v, want %v", c.row, got, c.want)
			}
		})
	}
}

func TestMapperMapVod(t *testing.T) {
	m := newTestMapper()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	row := Row{
		"id": 1, "name": "软件", "sub": "测试副题", "en": "Software",
		"blurb": "简介", "content": "<p>正文内容 <b>加粗</b></p>", "letter": "R",
		"level": 3, "status": 1, "score": 8.5, "hits": 100, "hits_day": 1,
		"hits_week": 7, "hits_month": 30,
		"created_at": now, "updated_at": now,
		"type_id": 5, "type_id_1": 6, "is_locked": 1,
		"year": 2024, "area": "大陆", "lang": "zh-Hans", "state": "完结",
		"version": "HD", "serial": "1", "weekday": "3", "is_end": 1,
		"copyright": 0, "total": 12,
	}

	doc, err := m.Map(context.Background(), MidVod, row)
	if err != nil {
		t.Fatalf("Map: %v", err)
	}

	if got := doc["id"]; got != "1_1" {
		t.Fatalf("id = %v, want 1_1", got)
	}
	if got := doc["mid"]; got != MidVod {
		t.Fatalf("mid = %v, want %d", got, MidVod)
	}
	if got := doc["rid"]; got != 1 {
		t.Fatalf("rid = %v, want 1", got)
	}
	if got := doc["name"]; got != "软件" {
		t.Fatalf("name = %v, want 软件", got)
	}
	if got := doc["content_text"]; got != "正文内容 加粗" {
		t.Fatalf("content_text = %q, want %q", got, "正文内容 加粗")
	}
	if got := doc["tags"]; !reflect.DeepEqual(got, []string{"动画", "热血"}) {
		t.Fatalf("tags = %v, want [动画 热血]", got)
	}
	if got := doc["classes"]; !reflect.DeepEqual(got, []string{"连载"}) {
		t.Fatalf("classes = %v, want [连载]", got)
	}
	if got := doc["created_at"]; got != now.Unix() {
		t.Fatalf("created_at = %v, want %d", got, now.Unix())
	}

	// simplified/traditional variants: name "软件" has no 軟, so t2s is a no-op
	// (empty), while s2t converts 软→軟.
	if got := doc["name_t2s"]; got != "" {
		t.Fatalf("name_t2s = %q, want empty (no-op conversion)", got)
	}
	if got := doc["name_s2t"]; got != "軟件" {
		t.Fatalf("name_s2t = %q, want 軟件", got)
	}
	// tags 动画/热血 do not convert (no 软/軟), so variantOf yields "" and they
	// are dropped — the negative case for the issue #250 tag variant fields.
	if got := doc["tags_t2s"]; !reflect.DeepEqual(got, []string{}) {
		t.Fatalf("tags_t2s = %v, want empty (no-op conversions dropped)", got)
	}
	if got := doc["tags_s2t"]; !reflect.DeepEqual(got, []string{}) {
		t.Fatalf("tags_s2t = %v, want empty (no-op conversions dropped)", got)
	}

	// pinyin fields: name "软件" → 软/件 not in the table, so empty; sub "测试副题"
	// has no table hits either; but "extra" is vod actors+directors (张三 李四, no
	// table hits). Use a name with table hits instead via a focused assertion below.
	if got := doc["name_py"]; got != "" {
		t.Fatalf("name_py = %q, want empty for 软件 (not in table)", got)
	}

	// per-type / type columns
	if got := doc["type_id"]; got != 5 {
		t.Fatalf("type_id = %v, want 5", got)
	}
	if got := doc["type_id_1"]; got != 6 {
		t.Fatalf("type_id_1 = %v, want 6", got)
	}
	if got := doc["is_locked"]; got != 1 {
		t.Fatalf("is_locked = %v, want 1", got)
	}
	if got := doc["year"]; got != 2024 {
		t.Fatalf("year = %v, want 2024", got)
	}
	if got := doc["content_lang"]; got != "zh-Hans" {
		t.Fatalf("content_lang = %v, want zh-Hans", got)
	}
	if got := doc["actors"]; !reflect.DeepEqual(got, []string{"张三"}) {
		t.Fatalf("actors = %v, want [张三]", got)
	}
	if got := doc["directors"]; !reflect.DeepEqual(got, []string{"李四"}) {
		t.Fatalf("directors = %v, want [李四]", got)
	}
	if got := doc["writers"]; !reflect.DeepEqual(got, []string{"王五"}) {
		t.Fatalf("writers = %v, want [王五]", got)
	}
	if got := doc["crew"]; !reflect.DeepEqual(got, []string{"赵六"}) {
		t.Fatalf("crew = %v, want [赵六]", got)
	}
}

func TestMapperMapPinyinAndPerType(t *testing.T) {
	m := newTestMapper()

	t.Run("vod_pinyin_extra_is_actors_and_directors", func(t *testing.T) {
		row := Row{"id": 1, "name": "电影", "sub": "动漫", "status": 1}
		doc, err := m.Map(context.Background(), MidVod, row)
		if err != nil {
			t.Fatalf("Map: %v", err)
		}
		// name "电影" → dianying; extra = 张三 李四 (not in pinyin table) → "".
		if got := doc["name_py"]; got != "dianying" {
			t.Fatalf("name_py = %q, want dianying", got)
		}
		if got := doc["name_initials"]; got != "dy" {
			t.Fatalf("name_initials = %q, want dy", got)
		}
		if got := doc["sub_py"]; got != "dongman" {
			t.Fatalf("sub_py = %q, want dongman", got)
		}
		if got := doc["sub_initials"]; got != "dm" {
			t.Fatalf("sub_initials = %q, want dm", got)
		}
	})

	t.Run("art_extra_is_author", func(t *testing.T) {
		row := Row{"id": 2, "name": "漫画", "author": "作者", "status": 1}
		doc, err := m.Map(context.Background(), MidArt, row)
		if err != nil {
			t.Fatalf("Map: %v", err)
		}
		if got := doc["name_py"]; got != "manhua" {
			t.Fatalf("name_py = %q, want manhua", got)
		}
		if got := doc["extra_py"]; got != "" {
			t.Fatalf("extra_py = %q, want empty (作者 not in table)", got)
		}
		// art has type_id/type_id_1 and is_locked.
		if _, ok := doc["type_id"]; !ok {
			t.Fatalf("art doc missing type_id")
		}
		if _, ok := doc["is_locked"]; !ok {
			t.Fatalf("art doc missing is_locked")
		}
	})

	t.Run("topic_has_no_is_locked_but_has_sort_mid_scope", func(t *testing.T) {
		row := Row{"id": 3, "name": "专题", "sort": 2, "mid_scope": "vod", "status": 1}
		doc, err := m.Map(context.Background(), MidTopic, row)
		if err != nil {
			t.Fatalf("Map: %v", err)
		}
		if _, ok := doc["is_locked"]; ok {
			t.Fatalf("topic doc must not carry is_locked")
		}
		if got := doc["sort"]; got != 2 {
			t.Fatalf("sort = %v, want 2", got)
		}
		if got := doc["mid_scope"]; got != "vod" {
			t.Fatalf("mid_scope = %v, want vod", got)
		}
	})

	t.Run("role_extra", func(t *testing.T) {
		row := Row{"id": 4, "name": "角色", "en": "Role", "actor_name": "演员", "vod_id": 7, "actor_id": 8, "status": 1}
		doc, err := m.Map(context.Background(), MidRole, row)
		if err != nil {
			t.Fatalf("Map: %v", err)
		}
		if got := doc["vod_id"]; got != 7 {
			t.Fatalf("vod_id = %v, want 7", got)
		}
		if got := doc["actor_id"]; got != 8 {
			t.Fatalf("actor_id = %v, want 8", got)
		}
	})

	t.Run("actor_extra_area_sex", func(t *testing.T) {
		row := Row{"id": 5, "name": "演员", "area": "大陆", "sex": "男", "status": 1}
		doc, err := m.Map(context.Background(), MidActor, row)
		if err != nil {
			t.Fatalf("Map: %v", err)
		}
		if got := doc["area"]; got != "大陆" {
			t.Fatalf("area = %v, want 大陆", got)
		}
		if got := doc["sex"]; got != "男" {
			t.Fatalf("sex = %v, want 男", got)
		}
	})

	t.Run("manga_extra", func(t *testing.T) {
		row := Row{"id": 6, "name": "番剧", "age_rating": 12, "orientation": 1, "is_vip": 1, "total": 24, "status": 1}
		doc, err := m.Map(context.Background(), MidManga, row)
		if err != nil {
			t.Fatalf("Map: %v", err)
		}
		if got := doc["age_rating"]; got != 12 {
			t.Fatalf("age_rating = %v, want 12", got)
		}
		if got := doc["is_vip"]; got != 1 {
			t.Fatalf("is_vip = %v, want 1", got)
		}
		if got := doc["name_py"]; got != "fanju" {
			t.Fatalf("name_py = %q, want fanju", got)
		}
	})

	t.Run("website_extra", func(t *testing.T) {
		row := Row{"id": 7, "name": "网站", "area": "海外", "lang": "en", "status": 1}
		doc, err := m.Map(context.Background(), MidWebsite, row)
		if err != nil {
			t.Fatalf("Map: %v", err)
		}
		if got := doc["content_lang"]; got != "en" {
			t.Fatalf("content_lang = %v, want en", got)
		}
	})

	t.Run("unknown_mid_has_envelope_only", func(t *testing.T) {
		row := Row{"id": 99, "name": "未知", "status": 1}
		doc, err := m.Map(context.Background(), 999, row)
		if err != nil {
			t.Fatalf("Map: %v", err)
		}
		if got := doc["id"]; got != "999_99" {
			t.Fatalf("id = %v, want 999_99", got)
		}
		if _, ok := doc["type_id"]; ok {
			t.Fatalf("unknown mid must not carry type_id")
		}
		if _, ok := doc["is_locked"]; ok {
			t.Fatalf("unknown mid must not carry is_locked")
		}
	})
}

func TestMapperTagVariants(t *testing.T) {
	m := NewDocumentMapper(
		WithTaxonomy(&fakeTaxonomy{tags: map[int][]string{1*1000 + 1: {"软体", "热血"}}}),
		WithVariants(testVariants),
	)
	row := Row{"id": 1, "name": "电影", "status": 1}
	doc, err := m.Map(context.Background(), MidVod, row)
	if err != nil {
		t.Fatalf("Map: %v", err)
	}
	// 软体 → t2s no-op (already simplified) → dropped; s2t converts 软→軟 → kept.
	if got := doc["tags_t2s"]; !reflect.DeepEqual(got, []string{}) {
		t.Fatalf("tags_t2s = %v, want empty", got)
	}
	if got := doc["tags_s2t"]; !reflect.DeepEqual(got, []string{"軟体"}) {
		t.Fatalf("tags_s2t = %v, want [軟体]", got)
	}
}

func TestContentText(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"<p>hello</p>", "hello"},
		{"<p>hello</p> <b>world</b>", "hello world"},
		{"  plain  ", "plain"},
		{"<script>alert(1)</script>foo", "alert(1)foo"},
		{"", ""},
	}
	for _, c := range cases {
		if got := contentText(c.in); got != c.want {
			t.Fatalf("contentText(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	long := strings.Repeat("字", maxContentTextLength+10)
	if got := contentText(long); utf8.RuneCountInString(got) != maxContentTextLength {
		t.Fatalf("contentText truncated to %d runes, want %d", utf8.RuneCountInString(got), maxContentTextLength)
	}
}

func TestTimestampOf(t *testing.T) {
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := []struct {
		in   any
		want int64
	}{
		{ts, ts.Unix()},
		{&ts, ts.Unix()},
		{int64(123), 123},
		{int(123), 123},
		{"2026-01-02 03:04:05", ts.Unix()},
		{"123", 123},
		{"", 0},
		{"not-a-date", 0},
		{nil, 0},
	}
	for _, c := range cases {
		if got := timestampOf(c.in); got != c.want {
			t.Fatalf("timestampOf(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestDocumentID(t *testing.T) {
	if got := DocumentID(MidVod, 42); got != "1_42" {
		t.Fatalf("DocumentID(1,42) = %q, want 1_42", got)
	}
	if got := DocumentID(MidRole, 9); got != "9_9" {
		t.Fatalf("DocumentID(9,9) = %q, want 9_9", got)
	}
}

func TestMidMappings(t *testing.T) {
	for _, mid := range []int{MidVod, MidArt, MidTopic, MidActor, MidRole, MidWebsite, MidManga} {
		if !IsKnownMid(mid) {
			t.Fatalf("IsKnownMid(%d) = false, want true", mid)
		}
		table, ok := TableForMid(mid)
		if !ok || table == "" {
			t.Fatalf("TableForMid(%d) = %q,%v", mid, table, ok)
		}
		if got := MidForTable(table); got != mid {
			t.Fatalf("MidForTable(%q) = %d, want %d", table, got, mid)
		}
	}
	if IsKnownMid(0) || IsKnownMid(4) || IsKnownMid(10) || IsKnownMid(13) {
		t.Fatalf("IsKnownMid must reject 0/4/10/13")
	}
	if got := AllMids(); len(got) != 7 {
		t.Fatalf("AllMids() len = %d, want 7", len(got))
	}
}
