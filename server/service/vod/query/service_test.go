package query

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
)

// recycleTime is a fixed past timestamp for recycle-bin rows.
func recycleTime() *time.Time {
	t := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &t
}

// vodRow builds a minimal synthetic vod main-table row.
func vodRow(id uint32, name string, status int) entity.Vod {
	return entity.Vod{ID: id, Name: name, TypeID: 1, Status: status}
}

// seedListStore seeds three vods: id=1 (status=1), id=2 (status=0), id=3
// (status=1 but recycled). It returns the store.
func seedListStore() *MemoryStore {
	s := NewMemoryStore()
	s.SeedVod(entity.Vod{ID: 1, Name: "A片", TypeID: 1, Status: 1, Hits: 5, Pic: "p1"})
	s.SeedVod(entity.Vod{ID: 2, Name: "B片", TypeID: 1, Status: 0, Hits: 100, Pic: "p2"})
	recycled := entity.Vod{ID: 3, Name: "C片", TypeID: 1, Status: 1, Hits: 50, Pic: "p3"}
	recycled.RecycledAt = recycleTime()
	s.SeedVod(recycled)
	return s
}

// TestD02 is the domain-02 entry for this slice, grouping the three v11
// endpoints under their trace method-line ids so `go test -run '^TestD02$'`
// selects them rather than silently matching zero tests.
func TestD02(t *testing.T) {
	t.Run("V12062", func(t *testing.T) {
		t.Run("list_paginates_filters_and_excludes_recycled", testListPaginatesFiltersExcludesRecycled)
		t.Run("list_sort_desc_and_repeat_grouping", testListSortAndRepeat)
		t.Run("list_repeat_combines_with_filter_and_recycle", testListRepeatCombinesWithFilter)
		t.Run("unknown_filter_key_422", testUnknownFilterKey)
		t.Run("out_of_bounds_pagination_422", testOutOfBoundsPagination)
		t.Run("invalid_order_422", testInvalidOrder)
	})
	t.Run("V12376", func(t *testing.T) {
		t.Run("posters_scopes_and_recommended_count", testPostersScopes)
		t.Run("posters_invalid_filter_and_per_page_422", testPostersInvalid)
	})
	t.Run("V12539", func(t *testing.T) {
		t.Run("detail_assembles_split_tables", testDetailAssembles)
		t.Run("detail_empty_slices_serialize_as_arrays", testDetailEmptySlices)
		t.Run("detail_missing_id_404", testDetailMissing)
		t.Run("detail_recycled_still_readable", testDetailRecycled)
	})
}

// testListPaginatesFiltersExcludesRecycled is the V12062 positive acceptance:
// the default list excludes recycle-bin rows (recycled_at IS NULL), the status
// filter narrows correctly, recycle=true reads the bin, and pagination slices
// the result.
func testListPaginatesFiltersExcludesRecycled(t *testing.T) {
	svc := New(seedListStore())
	ctx := context.Background()

	// Default list: 2 non-recycled rows, none recycled.
	res, err := svc.List(ctx, Filter{}, 1, 20, "id", false)
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if res.Total != 2 {
		t.Fatalf("List total = %d, want 2 (recycled row excluded)", res.Total)
	}
	for _, it := range res.Items {
		if it.RecycledAt != nil {
			t.Fatalf("List returned recycled row id=%d", it.ID)
		}
	}

	// Status filter narrows to status=1.
	f, err := NewFilter(map[string]any{"status": 1})
	if err != nil {
		t.Fatalf("NewFilter(status=1) = %v", err)
	}
	res, err = svc.List(ctx, f, 1, 20, "id", false)
	if err != nil {
		t.Fatalf("List(status=1) = %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 || res.Items[0].ID != 1 {
		t.Fatalf("List(status=1) = total %d items %+v, want one item id=1", res.Total, res.Items)
	}

	// recycle=true reads only the bin.
	fb, err := NewFilter(map[string]any{"recycle": 1})
	if err != nil {
		t.Fatalf("NewFilter(recycle=1) = %v", err)
	}
	res, err = svc.List(ctx, fb, 1, 20, "id", false)
	if err != nil {
		t.Fatalf("List(recycle=1) = %v", err)
	}
	if res.Total != 1 || res.Items[0].ID != 3 {
		t.Fatalf("List(recycle=1) = total %d items %+v, want one item id=3", res.Total, res.Items)
	}

	// Pagination: page 2 of per_page 1 returns the second row after the id-desc
	// order (id=2 first, id=1 second).
	res, err = svc.List(ctx, Filter{}, 2, 1, "id", false)
	if err != nil {
		t.Fatalf("List(page=2,per_page=1) = %v", err)
	}
	if res.Total != 2 || len(res.Items) != 1 || res.Items[0].ID != 1 {
		t.Fatalf("List(page=2,per_page=1) = total %d items %+v, want id=1", res.Total, res.Items)
	}
}

// testListSortAndRepeat pins the order desc/id-desc sort and the repeat
// name-grouping (name asc/id asc, duplicate names only).
func testListSortAndRepeat(t *testing.T) {
	svc := New(seedListStore())
	ctx := context.Background()

	// order=hits desc: id=2 (hits=100) before id=1 (hits=5).
	res, err := svc.List(ctx, Filter{}, 1, 20, "hits", false)
	if err != nil {
		t.Fatalf("List(order=hits) = %v", err)
	}
	if len(res.Items) != 2 || res.Items[0].ID != 2 || res.Items[1].ID != 1 {
		t.Fatalf("List(order=hits) order = %v, want [2 1]", itemIDs(res.Items))
	}

	// Repeat: seed duplicate names and assert name asc/id asc grouping.
	s := NewMemoryStore()
	s.SeedVod(vodRow(1, "dup", 1))
	s.SeedVod(vodRow(2, "dup", 1))
	s.SeedVod(vodRow(3, "uniq", 1))
	rep := New(s)
	res, err = rep.List(ctx, Filter{}, 1, 20, "id", true)
	if err != nil {
		t.Fatalf("List(repeat=true) = %v", err)
	}
	if res.Total != 2 || res.Items[0].ID != 1 || res.Items[1].ID != 2 {
		t.Fatalf("List(repeat=true) = total %d items %v, want [1 2]", res.Total, itemIDs(res.Items))
	}
}

// testListRepeatCombinesWithFilter pins the v11 repeat semantics: the duplicate
// name set is computed over the whole non-recycled scope (independent of the
// filter), then applied on top of the filtered rows. This locks the regression
// where repeat was computed after filtering, so a lone filtered row whose name
// is duplicated elsewhere was wrongly dropped.
func testListRepeatCombinesWithFilter(t *testing.T) {
	ctx := context.Background()

	// Two same-name non-recycled rows (id1 status=1, id2 status=0). The name is
	// duplicated in the whole non-recycled scope, so status=1 + repeat=true
	// still yields id1.
	s := NewMemoryStore()
	s.SeedVod(entity.Vod{ID: 1, Name: "dup", TypeID: 1, Status: 1})
	s.SeedVod(entity.Vod{ID: 2, Name: "dup", TypeID: 1, Status: 0})
	svc := New(s)

	f, err := NewFilter(map[string]any{"status": 1})
	if err != nil {
		t.Fatalf("NewFilter(status=1) = %v", err)
	}
	res, err := svc.List(ctx, f, 1, 20, "id", true)
	if err != nil {
		t.Fatalf("List(status=1,repeat=true) = %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 || res.Items[0].ID != 1 {
		t.Fatalf("List(status=1,repeat=true) = total %d items %v, want [1]", res.Total, itemIDs(res.Items))
	}

	// Two same-name non-recycled rows plus one same-name recycled row. The name
	// is duplicated among the non-recycled rows, so recycle=true + repeat=true
	// still yields the recycled row id3.
	s2 := NewMemoryStore()
	s2.SeedVod(entity.Vod{ID: 1, Name: "dup", TypeID: 1, Status: 1})
	s2.SeedVod(entity.Vod{ID: 2, Name: "dup", TypeID: 1, Status: 1})
	r3 := entity.Vod{ID: 3, Name: "dup", TypeID: 1, Status: 1}
	r3.RecycledAt = recycleTime()
	s2.SeedVod(r3)
	svc2 := New(s2)

	fr, err := NewFilter(map[string]any{"recycle": 1})
	if err != nil {
		t.Fatalf("NewFilter(recycle=1) = %v", err)
	}
	res, err = svc2.List(ctx, fr, 1, 20, "id", true)
	if err != nil {
		t.Fatalf("List(recycle=1,repeat=true) = %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 || res.Items[0].ID != 3 {
		t.Fatalf("List(recycle=1,repeat=true) = total %d items %v, want [3]", res.Total, itemIDs(res.Items))
	}
}

// testUnknownFilterKey is the negative acceptance: an unknown filter key fails
// 422 validation_failed (v11 VodListFilter::fromArray).
func testUnknownFilterKey(t *testing.T) {
	if _, err := NewFilter(map[string]any{"bogus": 1}); err == nil {
		t.Fatal("NewFilter(bogus) = nil error, want validation_failed")
	} else if Code(err) != CodeValidationFailed {
		t.Fatalf("NewFilter(bogus) code = %q, want validation_failed", Code(err))
	}
	// A known-but-deferred key (role -> D03) is also an unknown key here.
	if _, err := NewFilter(map[string]any{"role": 1}); err == nil {
		t.Fatal("NewFilter(role) = nil error, want validation_failed (deferred D03 key)")
	}
	// recycle is a strict v11 boolFlag: JSON booleans are rejected (v11 only
	// accepts 1/'1'/0/'0').
	for _, v := range []any{true, false, "true", "false", 2, "2", "01"} {
		if _, err := NewFilter(map[string]any{"recycle": v}); err == nil {
			t.Fatalf("NewFilter(recycle=%v) = nil error, want validation_failed", v)
		} else if Code(err) != CodeValidationFailed {
			t.Fatalf("NewFilter(recycle=%v) code = %q, want validation_failed", v, Code(err))
		}
	}
	// The accepted forms still parse.
	for v, want := range map[string]bool{"1": true, "0": false} {
		f, err := NewFilter(map[string]any{"recycle": v})
		if err != nil || f.Recycle != want {
			t.Fatalf("NewFilter(recycle=%q) = (%+v, %v), want recycle=%v", v, f, err, want)
		}
	}
}

// testOutOfBoundsPagination is the negative acceptance: out-of-range page or
// per_page fails 422.
func testOutOfBoundsPagination(t *testing.T) {
	svc := New(seedListStore())
	ctx := context.Background()
	for _, tc := range []struct {
		page, perPage int
	}{
		{0, 20}, {1, 0}, {1, 101}, {pageMax + 1, 20}, {-1, 20},
	} {
		if _, err := svc.List(ctx, Filter{}, tc.page, tc.perPage, "id", false); err == nil {
			t.Fatalf("List(page=%d,per_page=%d) = nil error, want validation_failed", tc.page, tc.perPage)
		} else if Code(err) != CodeValidationFailed {
			t.Fatalf("List(page=%d,per_page=%d) code = %q, want validation_failed", tc.page, tc.perPage, Code(err))
		}
	}
}

// testInvalidOrder is the negative acceptance: an order outside the whitelist
// fails 422.
func testInvalidOrder(t *testing.T) {
	svc := New(seedListStore())
	if _, err := svc.List(context.Background(), Filter{}, 1, 20, "bogus", false); err == nil {
		t.Fatal("List(order=bogus) = nil error, want validation_failed")
	} else if Code(err) != CodeValidationFailed {
		t.Fatalf("List(order=bogus) code = %q, want validation_failed", Code(err))
	}
}

// testPostersScopes is the V12376 positive acceptance: status=1 && pic<>” &&
// not recycled, scoped by level, ordered level desc/hits desc, with the
// recommended_count summary.
func testPostersScopes(t *testing.T) {
	s := NewMemoryStore()
	s.SeedVod(entity.Vod{ID: 1, Name: "推荐片", TypeID: 1, Status: 1, Pic: "p1", Level: 1, Hits: 10})
	s.SeedVod(entity.Vod{ID: 2, Name: "普通片", TypeID: 1, Status: 1, Pic: "p2", Level: 0, Hits: 20})
	s.SeedVod(entity.Vod{ID: 3, Name: "未审", TypeID: 1, Status: 0, Pic: "p3", Level: 1})
	s.SeedVod(entity.Vod{ID: 4, Name: "无海报", TypeID: 1, Status: 1, Pic: "", Level: 1})
	recycled := entity.Vod{ID: 5, Name: "回收", TypeID: 1, Status: 1, Pic: "p5", Level: 1}
	recycled.RecycledAt = recycleTime()
	s.SeedVod(recycled)

	svc := New(s)
	ctx := context.Background()

	res, err := svc.Posters(ctx, "all", 1, 20)
	if err != nil {
		t.Fatalf("Posters(all) = %v", err)
	}
	if res.Total != 2 || len(res.Items) != 2 || res.RecommendedCount != 1 {
		t.Fatalf("Posters(all) = total %d items %v rec %d, want 2/2/1", res.Total, itemIDs(res.Items), res.RecommendedCount)
	}
	// level desc: id=1 (level=1) before id=2 (level=0).
	if res.Items[0].ID != 1 || res.Items[1].ID != 2 {
		t.Fatalf("Posters(all) order = %v, want [1 2]", itemIDs(res.Items))
	}

	res, err = svc.Posters(ctx, "recommended", 1, 20)
	if err != nil {
		t.Fatalf("Posters(recommended) = %v", err)
	}
	if res.Total != 1 || res.Items[0].ID != 1 || res.RecommendedCount != 1 {
		t.Fatalf("Posters(recommended) = total %d rec %d, want 1/1", res.Total, res.RecommendedCount)
	}

	res, err = svc.Posters(ctx, "not_recommended", 1, 20)
	if err != nil {
		t.Fatalf("Posters(not_recommended) = %v", err)
	}
	if res.Total != 1 || res.Items[0].ID != 2 || res.RecommendedCount != 1 {
		t.Fatalf("Posters(not_recommended) = total %d rec %d, want 1/1", res.Total, res.RecommendedCount)
	}
}

// testPostersInvalid is the V12376 negative acceptance: an unknown filter or an
// out-of-range per_page fails 422.
func testPostersInvalid(t *testing.T) {
	svc := New(seedListStore())
	ctx := context.Background()
	if _, err := svc.Posters(ctx, "bogus", 1, 20); err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("Posters(filter=bogus) = %v, want validation_failed", err)
	}
	if _, err := svc.Posters(ctx, "all", 1, 201); err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("Posters(per_page=201) = %v, want validation_failed", err)
	}
}

// testDetailAssembles is the V12539 positive acceptance: the detail returns the
// main row plus the assembled play/down sources, persons, plots and i18n.
func testDetailAssembles(t *testing.T) {
	s := NewMemoryStore()
	s.SeedVod(entity.Vod{ID: 1, Name: "主片", TypeID: 1, Status: 1, HasPlot: 1})
	s.SeedPlaySource(entity.VodPlaySource{ID: 10, VodID: 1, SID: 1, Flag: "m3u8", Server: "s1", Note: "高清"})
	s.SeedPlayURL(entity.VodPlayURL{ID: 100, VodID: 1, SourceID: 10, SID: 1, NID: 2, Name: "第2集", URL: "https://s.example/2.m3u8"})
	s.SeedPlayURL(entity.VodPlayURL{ID: 101, VodID: 1, SourceID: 10, SID: 1, NID: 1, Name: "第1集", URL: "https://s.example/1.m3u8"})
	s.SeedDownSource(entity.VodDownSource{ID: 20, VodID: 1, SID: 1, Flag: "http"})
	s.SeedDownURL(entity.VodDownURL{ID: 200, VodID: 1, SourceID: 20, SID: 1, NID: 1, Name: "第1集", URL: "https://s.example/1.mp4"})
	s.SeedPerson(entity.VodPerson{VodID: 1, Role: 2, Name: "导演乙", Sort: 1})
	s.SeedPerson(entity.VodPerson{VodID: 1, Role: 1, Name: "演员甲", Sort: 1})
	s.SeedPlot(entity.VodPlot{VodID: 1, NID: 2, Name: "第2集", Detail: "二"})
	s.SeedPlot(entity.VodPlot{VodID: 1, NID: 1, Name: "第1集", Detail: "一"})
	s.SeedI18n(entity.VodI18n{VodID: 1, Lang: "en", Name: "Film", Status: 1, Source: "manual"})

	svc := New(s)
	d, err := svc.Detail(context.Background(), 1)
	if err != nil {
		t.Fatalf("Detail(1) = %v, want nil", err)
	}
	if d.ID != 1 || d.Name != "主片" {
		t.Fatalf("Detail(1) main row = id %d name %q, want 1/主片", d.ID, d.Name)
	}

	if len(d.PlaySources) != 1 || d.PlaySources[0].Flag != "m3u8" || d.PlaySources[0].Server != "s1" {
		t.Fatalf("play_sources = %+v, want one m3u8/s1", d.PlaySources)
	}
	// urls ordered by nid asc.
	if len(d.PlaySources[0].URLs) != 2 || d.PlaySources[0].URLs[0].NID != 1 || d.PlaySources[0].URLs[1].NID != 2 {
		t.Fatalf("play urls = %+v, want nid order [1 2]", d.PlaySources[0].URLs)
	}
	if len(d.DownSources) != 1 || d.DownSources[0].Flag != "http" || len(d.DownSources[0].URLs) != 1 {
		t.Fatalf("down_sources = %+v, want one http with one url", d.DownSources)
	}
	if len(d.Persons.Actor) != 1 || d.Persons.Actor[0] != "演员甲" || len(d.Persons.Director) != 1 || d.Persons.Director[0] != "导演乙" {
		t.Fatalf("persons = %+v, want actor=[演员甲] director=[导演乙]", d.Persons)
	}
	if len(d.Plots) != 2 || d.Plots[0].NID != 1 || d.Plots[1].NID != 2 {
		t.Fatalf("plots = %+v, want nid order [1 2]", d.Plots)
	}
	if d.I18n["en"]["name"] != "Film" {
		t.Fatalf("i18n = %+v, want en.name=Film", d.I18n)
	}
}

// testDetailEmptySlices pins that empty groups serialize as [] rather than
// null (v11 groupPersons seeds all four role keys with [] and groupSources
// falls back to [] for a source with no urls).
func testDetailEmptySlices(t *testing.T) {
	s := NewMemoryStore()
	s.SeedVod(entity.Vod{ID: 1, Name: "主片", TypeID: 1, Status: 1})
	s.SeedPlaySource(entity.VodPlaySource{ID: 10, VodID: 1, SID: 1, Flag: "m3u8", Server: "s1"})
	// No persons, no plots, no i18n, and the single play source has no urls.

	svc := New(s)
	d, err := svc.Detail(context.Background(), 1)
	if err != nil {
		t.Fatalf("Detail(1) = %v, want nil", err)
	}

	b, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("json.Marshal(detail) = %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("json.Unmarshal(detail) = %v", err)
	}

	persons, ok := m["persons"].(map[string]any)
	if !ok {
		t.Fatalf("persons = %T, want object", m["persons"])
	}
	for _, k := range []string{"actor", "director", "writer", "behind"} {
		if v, present := persons[k]; !present || v == nil {
			t.Fatalf("persons.%s = %v, want non-nil empty array", k, v)
		}
	}

	ps, ok := m["play_sources"].([]any)
	if !ok || len(ps) != 1 {
		t.Fatalf("play_sources = %T, want one-element array", m["play_sources"])
	}
	urls, ok := ps[0].(map[string]any)["urls"]
	if !ok || urls == nil {
		t.Fatalf("play_sources[0].urls = %v, want non-nil empty array", urls)
	}
}

// testDetailMissing is the V12539 negative acceptance: an unknown id fails 404
// not_found.
func testDetailMissing(t *testing.T) {
	svc := New(seedListStore())
	if _, err := svc.Detail(context.Background(), 999); err == nil {
		t.Fatal("Detail(999) = nil error, want not_found")
	} else if Code(err) != CodeNotFound {
		t.Fatalf("Detail(999) code = %q, want not_found", Code(err))
	}
}

// testDetailRecycled pins that a recycled row is still readable by detail (v11:
// 回收站内也可读).
func testDetailRecycled(t *testing.T) {
	s := NewMemoryStore()
	v := vodRow(7, "回收片", 1)
	v.RecycledAt = recycleTime()
	s.SeedVod(v)

	svc := New(s)
	d, err := svc.Detail(context.Background(), 7)
	if err != nil {
		t.Fatalf("Detail(7) = %v, want nil (recycled row is readable)", err)
	}
	if d.RecycledAt == nil {
		t.Fatal("Detail(7).RecycledAt = nil, want the recycle timestamp")
	}
}

// itemIDs is a test helper extracting the ids from a list item slice.
func itemIDs(items []ListItem) []uint32 {
	ids := make([]uint32, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	return ids
}
