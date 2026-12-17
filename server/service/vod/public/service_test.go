package public

import (
	"context"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
)

const (
	defaultLang = "zh-Hans"
	enLang      = "en"
)

func recycled() *time.Time {
	t := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	return &t
}

func ts(y, mo, d int) *time.Time {
	t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
	return &t
}

// seedVod inserts a visible vod row (status=1, not recycled).
func seedVod(m *MemoryStore, id uint32, name, sub, remarks, content, blurb string) {
	m.SeedVod(entity.Vod{
		ID: id, Status: int(publish.StatusApproved), Name: name, Sub: sub,
		Remarks: remarks, Content: content, Blurb: blurb,
	})
}

func seedI18n(m *MemoryStore, id uint32, lang, name, sub, remarks, content, blurb string) {
	m.SeedI18n(entity.VodI18n{
		VodID: id, Lang: lang, Name: name, Sub: sub, Remarks: remarks,
		Content: content, Blurb: blurb,
	})
}

// wantValidation asserts err is ErrValidationFailed with the machine code.
func wantValidation(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want ErrValidationFailed (422 validation_failed)")
	}
	if code := Code(err); code != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", code, CodeValidationFailed, err)
	}
}

// wantNotFound asserts err is ErrNotFound with the not_found machine code.
func wantNotFound(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want ErrNotFound (404 not_found)")
	}
	if code := Code(err); code != CodeNotFound {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", code, CodeNotFound, err)
	}
}

// TestD02 is the domain-02 entry for this slice, grouping the two public-read
// trace acceptances under stable sub-test names so `go test -run '^TestD02$'`
// selects every case below, never a zero match.
func TestD02(t *testing.T) {
	t.Run("V15498", testV15498PublicList)
	t.Run("V15716", testV15716PublicDetail)
}

// testV15498PublicList is V15498 GET /api/vods (影片分页列表·公开): a visible
// film (status=1, not recycled) is listed with the requested-language name and
// the name_fallback flag, pagination and total are correct, an invisible film
// is never listed, and an unknown key / out-of-range page fail 422.
func testV15498PublicList(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryStore()
	seedVod(m, 1, "测试片甲", "别名甲", "备注甲", "正文甲", "简介甲")
	seedVod(m, 2, "测试片乙", "别名乙", "备注乙", "正文乙", "简介乙")
	// Invisible: status=0 (待审) and a recycled row must never be listed.
	m.SeedVod(entity.Vod{ID: 3, Status: int(publish.StatusPending), Name: "待审片"})
	m.SeedVod(entity.Vod{ID: 4, Status: int(publish.StatusApproved), Name: "回收片", RecycledAt: recycled()})

	svc := New(m)

	// Positive: default language lists exactly the two visible films.
	res, err := svc.List(ctx, map[string]any{}, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("List default err = %v, want nil", err)
	}
	if res.Total != 2 || len(res.Items) != 2 {
		t.Fatalf("List default total/items = %d/%d, want 2/2", res.Total, len(res.Items))
	}
	if res.Page != 1 || res.PerPage != 20 {
		t.Fatalf("List default page/per_page = %d/%d, want 1/20", res.Page, res.PerPage)
	}
	for _, it := range res.Items {
		if it.NameFall {
			t.Fatalf("default-language item %d has name_fallback=true, want false", it.ID)
		}
	}

	// Non-default language without a translation: fallback + name_fallback=true.
	res, err = svc.List(ctx, map[string]any{"per_page": 1, "order": "id", "sort": "asc"}, enLang, defaultLang)
	if err != nil {
		t.Fatalf("List en err = %v, want nil", err)
	}
	if res.Total != 2 || len(res.Items) != 1 {
		t.Fatalf("List en total/items = %d/%d, want 2/1 (per_page=1)", res.Total, len(res.Items))
	}
	if !res.Items[0].NameFall || res.Items[0].Name != "测试片甲" {
		t.Fatalf("en item[0] = name %q fallback %v, want name 测试片甲 fallback true", res.Items[0].Name, res.Items[0].NameFall)
	}

	// Non-default language WITH a translation: translation used, no fallback.
	seedI18n(m, 2, enLang, "Film B", "Sub B", "Rem B", "Body B", "Blurb B")
	res, err = svc.List(ctx, map[string]any{"order": "id", "sort": "asc", "per_page": 100}, enLang, defaultLang)
	if err != nil {
		t.Fatalf("List en+tr err = %v, want nil", err)
	}
	byID := map[uint32]ListItem{}
	for _, it := range res.Items {
		byID[it.ID] = it
	}
	if byID[2].Name != "Film B" || byID[2].NameFall {
		t.Fatalf("translated item 2 = name %q fallback %v, want name Film B fallback false", byID[2].Name, byID[2].NameFall)
	}
	// Item 1 still falls back (no en translation) while item 2 is translated.
	if byID[1].Name != "测试片甲" || !byID[1].NameFall {
		t.Fatalf("untranslated item 1 = name %q fallback %v, want fallback true", byID[1].Name, byID[1].NameFall)
	}

	// Negative: unknown key -> 422.
	if _, err := svc.List(ctx, map[string]any{"nope": "1"}, defaultLang, defaultLang); Code(err) != CodeValidationFailed {
		t.Fatalf("unknown key err = %v, want validation_failed", err)
	}
	// Negative: per_page out of range -> 422.
	if _, err := svc.List(ctx, map[string]any{"per_page": 101}, defaultLang, defaultLang); Code(err) != CodeValidationFailed {
		t.Fatalf("per_page=101 err = %v, want validation_failed", err)
	}
	// Negative: type_id=0 -> 422 (phase-7A P3: 0 is not a real category).
	if _, err := svc.List(ctx, map[string]any{"type_id": 0}, defaultLang, defaultLang); Code(err) != CodeValidationFailed {
		t.Fatalf("type_id=0 err = %v, want validation_failed", err)
	}
}

// testV15716PublicDetail is V15716 GET /api/vods/{id} (影片详情·公开): a
// visible film returns the enriched detail (main row + persons + plots + i18n),
// and an invisible or missing film returns 404 not_found.
func testV15716PublicDetail(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryStore()
	seedVod(m, 1, "测试片甲", "别名甲", "备注甲", "正文甲", "简介甲")
	// persons across all four roles, out of order.
	m.SeedPerson(entity.VodPerson{VodID: 1, Role: 2, Name: "导演乙", Sort: 2})
	m.SeedPerson(entity.VodPerson{VodID: 1, Role: 1, Name: "演员甲", Sort: 1})
	m.SeedPerson(entity.VodPerson{VodID: 1, Role: 3, Name: "编剧丙", Sort: 1})
	m.SeedPerson(entity.VodPerson{VodID: 1, Role: 4, Name: "幕后丁", Sort: 1})
	m.SeedPlot(entity.VodPlot{VodID: 1, NID: 2, Name: "第二集", Detail: "剧情二"})
	m.SeedPlot(entity.VodPlot{VodID: 1, NID: 1, Name: "第一集", Detail: "剧情一"})
	seedI18n(m, 1, enLang, "Film A", "Sub A", "Rem A", "Body A", "Blurb A")

	svc := New(m)

	// Positive: default language, raw columns, persons grouped.
	d, err := svc.Detail(ctx, 1, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("Detail(1) err = %v, want nil", err)
	}
	if d.Name != "测试片甲" || d.NameFall {
		t.Fatalf("Detail(1) name = %q fallback %v, want raw name fallback false", d.Name, d.NameFall)
	}
	if d.Content != "正文甲" || d.ContentFall || d.Blurb != "简介甲" || d.BlurbFall {
		t.Fatalf("Detail(1) content/blurb = %q/%q fall %v/%v, want raw no-fallback", d.Content, d.Blurb, d.ContentFall, d.BlurbFall)
	}
	if len(d.Persons.Actor) != 1 || d.Persons.Actor[0] != "演员甲" ||
		len(d.Persons.Director) != 1 || d.Persons.Director[0] != "导演乙" ||
		len(d.Persons.Writer) != 1 || d.Persons.Writer[0] != "编剧丙" ||
		len(d.Persons.Behind) != 1 || d.Persons.Behind[0] != "幕后丁" {
		t.Fatalf("Detail(1) persons = %+v, want all four roles", d.Persons)
	}
	if len(d.Plots) != 2 || d.Plots[0].NID != 1 || d.Plots[1].NID != 2 {
		t.Fatalf("Detail(1) plots = %+v, want nid 1 then 2", d.Plots)
	}

	// Non-default language WITH translation: translated, no fallback.
	d, err = svc.Detail(ctx, 1, enLang, defaultLang)
	if err != nil {
		t.Fatalf("Detail(1) en err = %v, want nil", err)
	}
	if d.Name != "Film A" || d.NameFall || d.Content != "Body A" || d.ContentFall || d.Blurb != "Blurb A" || d.BlurbFall {
		t.Fatalf("Detail(1) en = name %q content %q blurb %q fall %v/%v/%v, want translated no-fallback", d.Name, d.Content, d.Blurb, d.NameFall, d.ContentFall, d.BlurbFall)
	}

	// Non-default language WITHOUT translation (vod 1 has en, so use a fresh
	// vod that lacks the requested language): fallback + name_fallback=true.
	seedVod(m, 5, "无译片", "别名五", "备注五", "正文五", "简介五")
	d, err = svc.Detail(ctx, 5, enLang, defaultLang)
	if err != nil {
		t.Fatalf("Detail(5) en err = %v, want nil", err)
	}
	if d.Name != "无译片" || !d.NameFall {
		t.Fatalf("Detail(5) en name = %q fallback %v, want 无译片 fallback true", d.Name, d.NameFall)
	}
	if d.Content != "正文五" || !d.ContentFall {
		t.Fatalf("Detail(5) en content = %q fallback %v, want fallback true", d.Content, d.ContentFall)
	}

	// Empty translation (row exists but name is ""): still fallback.
	seedVod(m, 6, "空译片", "别名六", "备注六", "正文六", "简介六")
	seedI18n(m, 6, enLang, "", "", "", "", "")
	d, err = svc.Detail(ctx, 6, enLang, defaultLang)
	if err != nil {
		t.Fatalf("Detail(6) en err = %v, want nil", err)
	}
	if d.Name != "空译片" || !d.NameFall {
		t.Fatalf("Detail(6) empty-translation name = %q fallback %v, want 空译片 fallback true", d.Name, d.NameFall)
	}

	// Negative: status=0 (待审) -> 404 not_found.
	m.SeedVod(entity.Vod{ID: 3, Status: int(publish.StatusPending), Name: "待审片"})
	if _, err := svc.Detail(ctx, 3, defaultLang, defaultLang); Code(err) != CodeNotFound {
		t.Fatalf("Detail(status=0) err = %v, want not_found", err)
	}
	// Negative: recycled -> 404 not_found.
	m.SeedVod(entity.Vod{ID: 4, Status: int(publish.StatusApproved), Name: "回收片", RecycledAt: recycled()})
	if _, err := svc.Detail(ctx, 4, defaultLang, defaultLang); Code(err) != CodeNotFound {
		t.Fatalf("Detail(recycled) err = %v, want not_found", err)
	}
	// Negative: nonexistent -> 404 not_found.
	if _, err := svc.Detail(ctx, 999, defaultLang, defaultLang); Code(err) != CodeNotFound {
		t.Fatalf("Detail(999) err = %v, want not_found", err)
	}
}

// TestPick pins the v11 pick() fallback matrix.
func TestPick(t *testing.T) {
	empty := ""
	val := "x"
	cases := []struct {
		name       string
		useDefault bool
		def        string
		tr         *string
		want       string
		wantFall   bool
	}{
		{"default", true, "d", &val, "d", false},
		{"default-no-tr", true, "d", nil, "d", false},
		{"nondefault-with-tr", false, "d", &val, "x", false},
		{"nondefault-no-tr", false, "d", nil, "d", true},
		{"nondefault-empty-tr", false, "d", &empty, "d", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, fall := pick(c.useDefault, c.def, c.tr)
			if got != c.want || fall != c.wantFall {
				t.Fatalf("pick(%v,%q,%v) = (%q,%v), want (%q,%v)", c.useDefault, c.def, c.tr, got, fall, c.want, c.wantFall)
			}
		})
	}
}

// TestFilterCacheKeyStability asserts the list cache key is a stable function of
// the effective filter set + page + per_page, independent of request key order.
func TestFilterCacheKeyStability(t *testing.T) {
	f1, err := NewFilter(map[string]any{"type_id": 1, "area": "大陆"})
	if err != nil {
		t.Fatalf("NewFilter f1 = %v", err)
	}
	f2, err := NewFilter(map[string]any{"area": "大陆", "type_id": 1})
	if err != nil {
		t.Fatalf("NewFilter f2 = %v", err)
	}
	if FilterCacheKey(f1, 1, 20) != FilterCacheKey(f2, 1, 20) {
		t.Fatalf("cache key not stable across map key order")
	}
	if FilterCacheKey(f1, 1, 20) == FilterCacheKey(f1, 2, 20) {
		t.Fatalf("cache key must differ by page")
	}
	f3, err := NewFilter(map[string]any{"type_id": 2, "area": "大陆"})
	if err != nil {
		t.Fatalf("NewFilter f3 = %v", err)
	}
	if FilterCacheKey(f1, 1, 20) == FilterCacheKey(f3, 1, 20) {
		t.Fatalf("cache key must differ by filter value")
	}
}
