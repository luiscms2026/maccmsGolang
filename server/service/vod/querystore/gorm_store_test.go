// GormStore adapter tests. They exercise the production querystore.GormStore
// (the vod-table replacement for query.MemoryStore) against an isolated
// temp-file SQLite database whose vod + seven split tables are created from the
// shared entity models (AutoMigrate), so the test runs the same column/unique
// contracts the adapter reads. All data is synthetic and lives in t.TempDir() —
// no MySQL, network or real data is involved.
//
// The acceptance surface mirrors the query.MemoryStore TestD02 (the D02 admin
// read slice service tests) over the GORM adapter: the same V12062 (list),
// V12376 (posters) and V12539 (detail) cases run unchanged with the store backed
// by SQLite instead of memory, so filtering / pagination / sorting and the
// recycled-row visibility are asserted over the real table shape:
//
//   - V12062 GET /admin/vods: default list excludes recycle-bin rows, the status
//     filter narrows, recycle=true reads the bin, order desc + id desc tiebreak,
//     repeat name-grouping, and the 422 negative cases (unknown filter key,
//     out-of-bounds pagination, invalid order).
//   - V12376 GET /admin/vods/posters: status=1 && pic<>"" && not recycled,
//     level scope, level desc / hits desc, recommended_count summary.
//   - V12539 GET /admin/vods/{id}: main row + assembled split tables, empty
//     groups serialise as [], an unknown id is not_found, a recycled row is
//     still readable.
package querystore

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/query"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database whose schema mirrors the v11 vod
// tables via the entity models (AutoMigrate). The soft delete is the physical
// recycled_at column, not GORM's deleted_at.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "querystore.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.AutoMigrate(
		&entity.Vod{},
		&entity.VodPlaySource{},
		&entity.VodPlayURL{},
		&entity.VodDownSource{},
		&entity.VodDownURL{},
		&entity.VodPerson{},
		&entity.VodPlot{},
		&entity.VodI18n{},
	); err != nil {
		t.Fatalf("automigrate vod tables: %v", err)
	}
	return db
}

// newService returns a query.VodService backed by the GormStore over db.
func newService(db *gorm.DB) *query.VodService {
	return query.New(NewGormStore(db))
}

func recycleTime() *time.Time {
	t := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &t
}

func seedVod(t *testing.T, db *gorm.DB, v entity.Vod) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed vod %d: %v", v.ID, err)
	}
}

func seedPlaySource(t *testing.T, db *gorm.DB, v entity.VodPlaySource) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed play source %d: %v", v.VodID, err)
	}
}

func seedPlayURL(t *testing.T, db *gorm.DB, v entity.VodPlayURL) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed play url %d: %v", v.VodID, err)
	}
}

func seedDownSource(t *testing.T, db *gorm.DB, v entity.VodDownSource) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed down source %d: %v", v.VodID, err)
	}
}

func seedDownURL(t *testing.T, db *gorm.DB, v entity.VodDownURL) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed down url %d: %v", v.VodID, err)
	}
}

func seedPerson(t *testing.T, db *gorm.DB, v entity.VodPerson) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed person %d: %v", v.VodID, err)
	}
}

func seedPlot(t *testing.T, db *gorm.DB, v entity.VodPlot) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed plot %d: %v", v.VodID, err)
	}
}

func seedI18n(t *testing.T, db *gorm.DB, v entity.VodI18n) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed i18n %d/%s: %v", v.VodID, v.Lang, err)
	}
}

// seedListStore seeds the three vods the query.MemoryStore seedListStore uses:
// id=1 (status=1), id=2 (status=0), id=3 (status=1 but recycled).
func seedListStore(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedVod(t, db, entity.Vod{ID: 1, Name: "A片", TypeID: 1, Status: 1, Hits: 5, Pic: "p1"})
	seedVod(t, db, entity.Vod{ID: 2, Name: "B片", TypeID: 1, Status: 0, Hits: 100, Pic: "p2"})
	seedVod(t, db, entity.Vod{ID: 3, Name: "C片", TypeID: 1, Status: 1, Hits: 50, Pic: "p3", RecycledAt: recycleTime()})
}

// TestD02 is the domain-02 entry for this adapter, grouping the three v11 admin
// read endpoints under the same stable sub-test names as the query.MemoryStore
// TestD02, so `go test -run '^TestD02$'` selects every case below rather than a
// zero match — and proves the GORM adapter yields the same results as the
// in-memory store.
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
	db := newTestDB(t)
	seedListStore(t, db)
	svc := newService(db)
	ctx := context.Background()

	res, err := svc.List(ctx, query.Filter{}, 1, 20, "id", false)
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

	f, err := query.NewFilter(map[string]any{"status": 1})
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

	fb, err := query.NewFilter(map[string]any{"recycle": 1})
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

	res, err = svc.List(ctx, query.Filter{}, 2, 1, "id", false)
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
	db := newTestDB(t)
	seedListStore(t, db)
	svc := newService(db)
	ctx := context.Background()

	res, err := svc.List(ctx, query.Filter{}, 1, 20, "hits", false)
	if err != nil {
		t.Fatalf("List(order=hits) = %v", err)
	}
	if len(res.Items) != 2 || res.Items[0].ID != 2 || res.Items[1].ID != 1 {
		t.Fatalf("List(order=hits) order = %v, want [2 1]", itemIDs(res.Items))
	}

	db2 := newTestDB(t)
	seedVod(t, db2, entity.Vod{ID: 1, Name: "dup", TypeID: 1, Status: 1})
	seedVod(t, db2, entity.Vod{ID: 2, Name: "dup", TypeID: 1, Status: 1})
	seedVod(t, db2, entity.Vod{ID: 3, Name: "uniq", TypeID: 1, Status: 1})
	rep := newService(db2)
	res, err = rep.List(ctx, query.Filter{}, 1, 20, "id", true)
	if err != nil {
		t.Fatalf("List(repeat=true) = %v", err)
	}
	if res.Total != 2 || res.Items[0].ID != 1 || res.Items[1].ID != 2 {
		t.Fatalf("List(repeat=true) = total %d items %v, want [1 2]", res.Total, itemIDs(res.Items))
	}
}

// testListRepeatCombinesWithFilter pins the v11 repeat semantics: the duplicate
// name set is computed over the whole non-recycled scope (independent of the
// filter), then applied on top of the filtered rows.
func testListRepeatCombinesWithFilter(t *testing.T) {
	ctx := context.Background()

	db := newTestDB(t)
	seedVod(t, db, entity.Vod{ID: 1, Name: "dup", TypeID: 1, Status: 1})
	seedVod(t, db, entity.Vod{ID: 2, Name: "dup", TypeID: 1, Status: 0})
	svc := newService(db)

	f, err := query.NewFilter(map[string]any{"status": 1})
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

	db2 := newTestDB(t)
	seedVod(t, db2, entity.Vod{ID: 1, Name: "dup", TypeID: 1, Status: 1})
	seedVod(t, db2, entity.Vod{ID: 2, Name: "dup", TypeID: 1, Status: 1})
	seedVod(t, db2, entity.Vod{ID: 3, Name: "dup", TypeID: 1, Status: 1, RecycledAt: recycleTime()})
	svc2 := newService(db2)

	fr, err := query.NewFilter(map[string]any{"recycle": 1})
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
// 422 validation_failed (v11 VodListFilter::fromArray). It exercises the pure
// filter value object, shared verbatim with query.MemoryStore.
func testUnknownFilterKey(t *testing.T) {
	if _, err := query.NewFilter(map[string]any{"bogus": 1}); err == nil {
		t.Fatal("NewFilter(bogus) = nil error, want validation_failed")
	} else if query.Code(err) != query.CodeValidationFailed {
		t.Fatalf("NewFilter(bogus) code = %q, want validation_failed", query.Code(err))
	}
	if _, err := query.NewFilter(map[string]any{"role": 1}); err == nil {
		t.Fatal("NewFilter(role) = nil error, want validation_failed (deferred D03 key)")
	}
	for _, v := range []any{true, false, "true", "false", 2, "2", "01"} {
		if _, err := query.NewFilter(map[string]any{"recycle": v}); err == nil {
			t.Fatalf("NewFilter(recycle=%v) = nil error, want validation_failed", v)
		} else if query.Code(err) != query.CodeValidationFailed {
			t.Fatalf("NewFilter(recycle=%v) code = %q, want validation_failed", v, query.Code(err))
		}
	}
	for v, want := range map[string]bool{"1": true, "0": false} {
		f, err := query.NewFilter(map[string]any{"recycle": v})
		if err != nil || f.Recycle != want {
			t.Fatalf("NewFilter(recycle=%q) = (%+v, %v), want recycle=%v", v, f, err, want)
		}
	}
}

// testOutOfBoundsPagination is the negative acceptance: out-of-range page or
// per_page fails 422.
func testOutOfBoundsPagination(t *testing.T) {
	db := newTestDB(t)
	seedListStore(t, db)
	svc := newService(db)
	ctx := context.Background()
	for _, tc := range []struct {
		page, perPage int
	}{
		{0, 20}, {1, 0}, {1, 101}, {1_000_000_001, 20}, {-1, 20},
	} {
		if _, err := svc.List(ctx, query.Filter{}, tc.page, tc.perPage, "id", false); err == nil {
			t.Fatalf("List(page=%d,per_page=%d) = nil error, want validation_failed", tc.page, tc.perPage)
		} else if query.Code(err) != query.CodeValidationFailed {
			t.Fatalf("List(page=%d,per_page=%d) code = %q, want validation_failed", tc.page, tc.perPage, query.Code(err))
		}
	}
}

// testInvalidOrder is the negative acceptance: an order outside the whitelist
// fails 422.
func testInvalidOrder(t *testing.T) {
	db := newTestDB(t)
	seedListStore(t, db)
	svc := newService(db)
	if _, err := svc.List(context.Background(), query.Filter{}, 1, 20, "bogus", false); err == nil {
		t.Fatal("List(order=bogus) = nil error, want validation_failed")
	} else if query.Code(err) != query.CodeValidationFailed {
		t.Fatalf("List(order=bogus) code = %q, want validation_failed", query.Code(err))
	}
}

// testPostersScopes is the V12376 positive acceptance: status=1 && pic<>” &&
// not recycled, scoped by level, ordered level desc/hits desc, with the
// recommended_count summary.
func testPostersScopes(t *testing.T) {
	db := newTestDB(t)
	seedVod(t, db, entity.Vod{ID: 1, Name: "推荐片", TypeID: 1, Status: 1, Pic: "p1", Level: 1, Hits: 10})
	seedVod(t, db, entity.Vod{ID: 2, Name: "普通片", TypeID: 1, Status: 1, Pic: "p2", Level: 0, Hits: 20})
	seedVod(t, db, entity.Vod{ID: 3, Name: "未审", TypeID: 1, Status: 0, Pic: "p3", Level: 1})
	seedVod(t, db, entity.Vod{ID: 4, Name: "无海报", TypeID: 1, Status: 1, Pic: "", Level: 1})
	seedVod(t, db, entity.Vod{ID: 5, Name: "回收", TypeID: 1, Status: 1, Pic: "p5", Level: 1, RecycledAt: recycleTime()})

	svc := newService(db)
	ctx := context.Background()

	res, err := svc.Posters(ctx, "all", 1, 20)
	if err != nil {
		t.Fatalf("Posters(all) = %v", err)
	}
	if res.Total != 2 || len(res.Items) != 2 || res.RecommendedCount != 1 {
		t.Fatalf("Posters(all) = total %d items %v rec %d, want 2/2/1", res.Total, itemIDs(res.Items), res.RecommendedCount)
	}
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
	db := newTestDB(t)
	seedListStore(t, db)
	svc := newService(db)
	ctx := context.Background()
	if _, err := svc.Posters(ctx, "bogus", 1, 20); err == nil || query.Code(err) != query.CodeValidationFailed {
		t.Fatalf("Posters(filter=bogus) = %v, want validation_failed", err)
	}
	if _, err := svc.Posters(ctx, "all", 1, 201); err == nil || query.Code(err) != query.CodeValidationFailed {
		t.Fatalf("Posters(per_page=201) = %v, want validation_failed", err)
	}
}

// testDetailAssembles is the V12539 positive acceptance: the detail returns the
// main row plus the assembled play/down sources, persons, plots and i18n.
func testDetailAssembles(t *testing.T) {
	db := newTestDB(t)
	seedVod(t, db, entity.Vod{ID: 1, Name: "主片", TypeID: 1, Status: 1, HasPlot: 1})
	seedPlaySource(t, db, entity.VodPlaySource{ID: 10, VodID: 1, SID: 1, Flag: "m3u8", Server: "s1", Note: "高清"})
	seedPlayURL(t, db, entity.VodPlayURL{ID: 100, VodID: 1, SourceID: 10, SID: 1, NID: 2, Name: "第2集", URL: "https://s.example/2.m3u8"})
	seedPlayURL(t, db, entity.VodPlayURL{ID: 101, VodID: 1, SourceID: 10, SID: 1, NID: 1, Name: "第1集", URL: "https://s.example/1.m3u8"})
	seedDownSource(t, db, entity.VodDownSource{ID: 20, VodID: 1, SID: 1, Flag: "http"})
	seedDownURL(t, db, entity.VodDownURL{ID: 200, VodID: 1, SourceID: 20, SID: 1, NID: 1, Name: "第1集", URL: "https://s.example/1.mp4"})
	seedPerson(t, db, entity.VodPerson{VodID: 1, Role: 2, Name: "导演乙", Sort: 1})
	seedPerson(t, db, entity.VodPerson{VodID: 1, Role: 1, Name: "演员甲", Sort: 1})
	seedPlot(t, db, entity.VodPlot{VodID: 1, NID: 2, Name: "第2集", Detail: "二"})
	seedPlot(t, db, entity.VodPlot{VodID: 1, NID: 1, Name: "第1集", Detail: "一"})
	seedI18n(t, db, entity.VodI18n{VodID: 1, Lang: "en", Name: "Film", Status: 1, Source: "manual"})

	svc := newService(db)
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

// testDetailEmptySlices pins that empty groups serialize as [] rather than null.
func testDetailEmptySlices(t *testing.T) {
	db := newTestDB(t)
	seedVod(t, db, entity.Vod{ID: 1, Name: "主片", TypeID: 1, Status: 1})
	seedPlaySource(t, db, entity.VodPlaySource{ID: 10, VodID: 1, SID: 1, Flag: "m3u8", Server: "s1"})

	svc := newService(db)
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
	db := newTestDB(t)
	seedListStore(t, db)
	svc := newService(db)
	if _, err := svc.Detail(context.Background(), 999); err == nil {
		t.Fatal("Detail(999) = nil error, want not_found")
	} else if query.Code(err) != query.CodeNotFound {
		t.Fatalf("Detail(999) code = %q, want not_found", query.Code(err))
	}
}

// testDetailRecycled pins that a recycled row is still readable by detail (v11:
// 回收站内也可读).
func testDetailRecycled(t *testing.T) {
	db := newTestDB(t)
	seedVod(t, db, entity.Vod{ID: 7, Name: "回收片", TypeID: 1, Status: 1, RecycledAt: recycleTime()})

	svc := newService(db)
	d, err := svc.Detail(context.Background(), 7)
	if err != nil {
		t.Fatalf("Detail(7) = %v, want nil (recycled row is readable)", err)
	}
	if d.RecycledAt == nil {
		t.Fatal("Detail(7).RecycledAt = nil, want the recycle timestamp")
	}
}

// itemIDs is a test helper extracting the ids from a list item slice.
func itemIDs(items []query.ListItem) []uint32 {
	ids := make([]uint32, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	return ids
}

// TestGormStoreKeepsRecycleScopeOut pins the doc.go/store.go contract that the
// adapter does NOT apply the recycle scope: List returns recycled rows too and
// Find returns a recycled row (nil only for a truly missing id).
// query.VodService.list is the single source of truth.
func TestGormStoreKeepsRecycleScopeOut(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedVod(t, db, entity.Vod{ID: 1, Name: "上架片", TypeID: 1, Status: 1})
	seedVod(t, db, entity.Vod{ID: 2, Name: "待审片", TypeID: 1, Status: 0})
	seedVod(t, db, entity.Vod{ID: 3, Name: "回收片", TypeID: 1, Status: 1, RecycledAt: recycleTime()})

	rows, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List err = %v, want nil", err)
	}
	if len(rows) != 3 {
		t.Fatalf("List rows = %d, want 3 (adapter must NOT filter status/recycled)", len(rows))
	}
	seen := map[uint32]bool{}
	for _, r := range rows {
		seen[r.ID] = true
	}
	if !seen[1] || !seen[2] || !seen[3] {
		t.Fatalf("List omitted a row: %v, want ids 1,2,3 all present", seen)
	}

	for _, id := range []uint32{1, 2, 3} {
		row, err := store.Find(ctx, id)
		if err != nil {
			t.Fatalf("Find(%d) err = %v, want nil", id, err)
		}
		if row == nil || row.ID != id {
			t.Fatalf("Find(%d) = %+v, want row %d", id, row, id)
		}
	}
	row, err := store.Find(ctx, 999)
	if err != nil {
		t.Fatalf("Find(999) err = %v, want nil", err)
	}
	if row != nil {
		t.Fatalf("Find(999) = %+v, want nil", row)
	}
}

// TestGormStorePartsBatchedAndPresent exercises the Parts read directly: seven
// split tables are returned keyed by vod id (one query per table), every
// requested id has a present entry (nil when it has no rows), and an empty id
// list performs no query and returns empty maps.
func TestGormStorePartsBatchedAndPresent(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedVod(t, db, entity.Vod{ID: 1, Name: "片甲", TypeID: 1, Status: 1})
	seedVod(t, db, entity.Vod{ID: 2, Name: "空片", TypeID: 1, Status: 1})
	seedPlaySource(t, db, entity.VodPlaySource{ID: 10, VodID: 1, SID: 1, Flag: "m3u8"})
	seedPerson(t, db, entity.VodPerson{VodID: 1, Role: 1, Name: "演员甲"})
	seedPlot(t, db, entity.VodPlot{VodID: 1, NID: 1, Name: "第1集"})
	seedI18n(t, db, entity.VodI18n{VodID: 1, Lang: "en", Name: "Film A"})

	parts, err := store.Parts(ctx, []uint32{1, 2})
	if err != nil {
		t.Fatalf("Parts err = %v, want nil", err)
	}
	if len(parts.PlaySources[1]) != 1 || parts.PlaySources[1][0].Flag != "m3u8" {
		t.Fatalf("Parts play_sources[1] = %+v, want one m3u8", parts.PlaySources[1])
	}
	if len(parts.Persons[1]) != 1 || parts.Persons[1][0].Name != "演员甲" {
		t.Fatalf("Parts persons[1] = %+v, want one 演员甲", parts.Persons[1])
	}
	if len(parts.Plots[1]) != 1 || parts.Plots[1][0].Name != "第1集" {
		t.Fatalf("Parts plots[1] = %+v, want one 第1集", parts.Plots[1])
	}
	if len(parts.I18n[1]) != 1 || parts.I18n[1][0].Name != "Film A" {
		t.Fatalf("Parts i18n[1] = %+v, want one Film A", parts.I18n[1])
	}
	// id=2 has no rows anywhere: every map still holds a present (nil) entry,
	// mirroring MemoryStore.Parts.
	if v, ok := parts.PlaySources[2]; !ok || v != nil {
		t.Fatalf("Parts play_sources[2] = %v (present=%v), want present nil entry", v, ok)
	}
	if v, ok := parts.PlayURLs[2]; !ok || v != nil {
		t.Fatalf("Parts play_urls[2] = %v (present=%v), want present nil entry", v, ok)
	}
	if v, ok := parts.DownSources[2]; !ok || v != nil {
		t.Fatalf("Parts down_sources[2] = %v (present=%v), want present nil entry", v, ok)
	}
	if v, ok := parts.DownURLs[2]; !ok || v != nil {
		t.Fatalf("Parts down_urls[2] = %v (present=%v), want present nil entry", v, ok)
	}
	if v, ok := parts.Persons[2]; !ok || v != nil {
		t.Fatalf("Parts persons[2] = %v (present=%v), want present nil entry", v, ok)
	}
	if v, ok := parts.Plots[2]; !ok || v != nil {
		t.Fatalf("Parts plots[2] = %v (present=%v), want present nil entry", v, ok)
	}
	if v, ok := parts.I18n[2]; !ok || v != nil {
		t.Fatalf("Parts i18n[2] = %v (present=%v), want present nil entry", v, ok)
	}

	empty, err := store.Parts(ctx, nil)
	if err != nil {
		t.Fatalf("Parts(nil) err = %v, want nil", err)
	}
	if len(empty.PlaySources) != 0 || len(empty.Persons) != 0 || len(empty.I18n) != 0 {
		t.Fatalf("Parts(nil) = %+v, want empty maps", empty)
	}
}
