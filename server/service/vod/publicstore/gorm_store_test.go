// GormStore adapter tests. They exercise the production publicstore.GormStore
// (the vod-table replacement for public.MemoryStore) against an isolated
// temp-file SQLite database whose vod / vod_person / vod_plot / vod_i18n tables
// are created from the shared entity models (AutoMigrate), so the test runs the
// same column/unique contracts the adapter reads. All data is synthetic and
// lives in t.TempDir() — no MySQL, network or real data is involved.
//
// The acceptance surface is the D02 public read slice over the GORM adapter:
//
//   - V15498 GET /api/vods: a down (status!=1) or recycled row is never listed;
//     a non-default language without a usable translation falls back to the
//     default language with the matching *_fallback flag true.
//   - V15716 GET /api/vods/{id}: an unknown id and an invisible row (status!=1
//     or recycled) both yield ErrNotFound (not_found).
//   - The adapter keeps the visibility predicate OUT of List/Find so
//     public.Service.visible stays the single source of truth (public/doc.go).
package publicstore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/public"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	defaultLang = "zh-Hans"
	enLang      = "en"
)

// newTestDB opens a temp-file SQLite database whose schema mirrors the v11 vod
// tables via the entity models (AutoMigrate). The soft delete is the physical
// recycled_at column, not GORM's deleted_at.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "publicstore.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		&entity.Vod{}, &entity.VodPerson{}, &entity.VodPlot{}, &entity.VodI18n{},
	); err != nil {
		t.Fatalf("automigrate vod tables: %v", err)
	}
	return db
}

// seedVod inserts one synthetic vod main-table row.
func seedVod(t *testing.T, db *gorm.DB, v entity.Vod) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed vod %d: %v", v.ID, err)
	}
}

// seedI18n inserts one synthetic vod_i18n row.
func seedI18n(t *testing.T, db *gorm.DB, v entity.VodI18n) {
	t.Helper()
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("seed i18n %d/%s: %v", v.VodID, v.Lang, err)
	}
}

func recycled() *time.Time {
	t := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	return &t
}

// TestD02 is the domain-02 entry for this adapter, grouping the two public-read
// trace acceptances under stable sub-test names so `go test -run '^TestD02$'`
// selects every case below, never a zero match.
func TestD02(t *testing.T) {
	t.Run("V15498", testV15498PublicListGorm)
	t.Run("V15716", testV15716PublicDetailGorm)
}

// testV15498PublicListGorm is V15498 GET /api/vods (影片分页列表·公开) over the
// GORM adapter: only visible films (status=1, not recycled) are listed, a
// non-default language missing a translation falls back to the default language
// with name_fallback=true, and a translated row is returned untranslated.
func testV15498PublicListGorm(t *testing.T) {
	db := newTestDB(t)
	svc := public.New(NewGormStore(db))
	ctx := context.Background()

	seedVod(t, db, entity.Vod{ID: 1, Status: int(publish.StatusApproved), Name: "测试片甲", Sub: "别名甲", Remarks: "备注甲"})
	seedVod(t, db, entity.Vod{ID: 2, Status: int(publish.StatusApproved), Name: "测试片乙", Sub: "别名乙", Remarks: "备注乙"})
	// Down (status=0 待审) and recycled rows must never be listed.
	seedVod(t, db, entity.Vod{ID: 3, Status: int(publish.StatusPending), Name: "待审片"})
	seedVod(t, db, entity.Vod{ID: 4, Status: int(publish.StatusApproved), Name: "回收片", RecycledAt: recycled()})
	// en translation only for vod 2 (vod 1 lacks one -> fallback).
	seedI18n(t, db, entity.VodI18n{VodID: 2, Lang: enLang, Name: "Film B", Sub: "Sub B", Remarks: "Rem B"})

	// Default language lists exactly the two visible films (3 and 4 excluded).
	res, err := svc.List(ctx, map[string]any{}, defaultLang, defaultLang)
	if err != nil {
		t.Fatalf("List default err = %v, want nil", err)
	}
	if res.Total != 2 || len(res.Items) != 2 {
		t.Fatalf("List default total/items = %d/%d, want 2/2 (down & recycled invisible)", res.Total, len(res.Items))
	}
	ids := map[uint32]bool{}
	for _, it := range res.Items {
		ids[it.ID] = true
		if it.NameFall {
			t.Fatalf("default-language item %d has name_fallback=true, want false", it.ID)
		}
	}
	if ids[3] || ids[4] {
		t.Fatalf("down/recycled rows leaked into the list: %v", ids)
	}

	// Non-default language: vod 1 falls back to default (fallback=true), vod 2
	// is translated (fallback=false).
	res, err = svc.List(ctx, map[string]any{"order": "id", "sort": "asc", "per_page": 100}, enLang, defaultLang)
	if err != nil {
		t.Fatalf("List en err = %v, want nil", err)
	}
	if res.Total != 2 || len(res.Items) != 2 {
		t.Fatalf("List en total/items = %d/%d, want 2/2", res.Total, len(res.Items))
	}
	byID := map[uint32]public.ListItem{}
	for _, it := range res.Items {
		byID[it.ID] = it
	}
	if byID[1].Name != "测试片甲" || !byID[1].NameFall {
		t.Fatalf("en item 1 = name %q fallback %v, want name 测试片甲 fallback true", byID[1].Name, byID[1].NameFall)
	}
	if byID[2].Name != "Film B" || byID[2].NameFall {
		t.Fatalf("en item 2 = name %q fallback %v, want name Film B fallback false", byID[2].Name, byID[2].NameFall)
	}
}

// testV15716PublicDetailGorm is V15716 GET /api/vods/{id} (影片详情·公开) over
// the GORM adapter: a visible film returns the enriched detail (i18n + persons
// + plots), and an unknown id, a down row and a recycled row all yield
// not_found.
func testV15716PublicDetailGorm(t *testing.T) {
	db := newTestDB(t)
	svc := public.New(NewGormStore(db))
	ctx := context.Background()

	seedVod(t, db, entity.Vod{ID: 1, Status: int(publish.StatusApproved), Name: "测试片甲", Content: "正文甲", Blurb: "简介甲"})
	if err := db.Create(&entity.VodPerson{VodID: 1, Role: 1, Name: "演员甲", Sort: 1}).Error; err != nil {
		t.Fatalf("seed person 1: %v", err)
	}
	if err := db.Create(&entity.VodPerson{VodID: 1, Role: 2, Name: "导演乙", Sort: 1}).Error; err != nil {
		t.Fatalf("seed person 2: %v", err)
	}
	if err := db.Create(&entity.VodPlot{VodID: 1, NID: 1, Name: "第一集", Detail: "剧情一"}).Error; err != nil {
		t.Fatalf("seed plot 1: %v", err)
	}
	seedI18n(t, db, entity.VodI18n{VodID: 1, Lang: enLang, Name: "Film A", Content: "Body A", Blurb: "Blurb A"})

	// Visible, non-default language WITH translation: translated, no fallback,
	// persons grouped and plots ordered.
	d, err := svc.Detail(ctx, 1, enLang, defaultLang)
	if err != nil {
		t.Fatalf("Detail(1) en err = %v, want nil", err)
	}
	if d.Name != "Film A" || d.NameFall || d.Content != "Body A" || d.ContentFall || d.Blurb != "Blurb A" || d.BlurbFall {
		t.Fatalf("Detail(1) en = name %q content %q blurb %q fall %v/%v/%v, want translated no-fallback", d.Name, d.Content, d.Blurb, d.NameFall, d.ContentFall, d.BlurbFall)
	}
	if len(d.Persons.Actor) != 1 || d.Persons.Actor[0] != "演员甲" ||
		len(d.Persons.Director) != 1 || d.Persons.Director[0] != "导演乙" {
		t.Fatalf("Detail(1) persons = %+v, want actor 演员甲 + director 导演乙", d.Persons)
	}
	if len(d.Plots) != 1 || d.Plots[0].NID != 1 || d.Plots[0].Name != "第一集" {
		t.Fatalf("Detail(1) plots = %+v, want one plot nid 1", d.Plots)
	}

	// Non-default language WITHOUT a translation (vod 5): fallback + fallback=true.
	seedVod(t, db, entity.Vod{ID: 5, Status: int(publish.StatusApproved), Name: "无译片", Content: "正文五", Blurb: "简介五"})
	d, err = svc.Detail(ctx, 5, enLang, defaultLang)
	if err != nil {
		t.Fatalf("Detail(5) en err = %v, want nil", err)
	}
	if d.Name != "无译片" || !d.NameFall || d.Content != "正文五" || !d.ContentFall {
		t.Fatalf("Detail(5) en = name %q fallback %v content %q fallback %v, want fallback true", d.Name, d.NameFall, d.Content, d.ContentFall)
	}

	// Negative: status=0 (待审) -> not_found.
	seedVod(t, db, entity.Vod{ID: 3, Status: int(publish.StatusPending), Name: "待审片"})
	if _, err := svc.Detail(ctx, 3, defaultLang, defaultLang); public.Code(err) != public.CodeNotFound {
		t.Fatalf("Detail(status=0) err = %v, want not_found", err)
	}
	// Negative: recycled -> not_found.
	seedVod(t, db, entity.Vod{ID: 4, Status: int(publish.StatusApproved), Name: "回收片", RecycledAt: recycled()})
	if _, err := svc.Detail(ctx, 4, defaultLang, defaultLang); public.Code(err) != public.CodeNotFound {
		t.Fatalf("Detail(recycled) err = %v, want not_found", err)
	}
	// Negative: nonexistent -> not_found.
	if _, err := svc.Detail(ctx, 999, defaultLang, defaultLang); public.Code(err) != public.CodeNotFound {
		t.Fatalf("Detail(999) err = %v, want not_found", err)
	}
}

// TestGormStoreKeepsVisibilityPredicateOut pins the doc.go contract that the
// adapter does NOT apply the visibility predicate: List returns down and
// recycled rows too, and Find returns them too (nil only for a truly missing
// id). public.Service.visible is the single source of truth.
func TestGormStoreKeepsVisibilityPredicateOut(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedVod(t, db, entity.Vod{ID: 1, Status: int(publish.StatusApproved), Name: "可见片"})
	seedVod(t, db, entity.Vod{ID: 2, Status: int(publish.StatusPending), Name: "待审片"})
	seedVod(t, db, entity.Vod{ID: 3, Status: int(publish.StatusApproved), Name: "回收片", RecycledAt: recycled()})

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

	// Find returns down and recycled rows too; nil only for a missing id.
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

// TestGormStorePartsBatchedAndEmpty exercises the Parts read directly: three
// split tables are returned keyed by vod id (one query per table), and an empty
// id list performs no query and returns empty maps.
func TestGormStorePartsBatchedAndEmpty(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedVod(t, db, entity.Vod{ID: 1, Status: int(publish.StatusApproved), Name: "片甲"})
	if err := db.Create(&entity.VodPerson{VodID: 1, Role: 1, Name: "演员甲"}).Error; err != nil {
		t.Fatalf("seed person: %v", err)
	}
	if err := db.Create(&entity.VodPlot{VodID: 1, NID: 1, Name: "第1集"}).Error; err != nil {
		t.Fatalf("seed plot: %v", err)
	}
	seedI18n(t, db, entity.VodI18n{VodID: 1, Lang: enLang, Name: "Film A"})

	parts, err := store.Parts(ctx, []uint32{1})
	if err != nil {
		t.Fatalf("Parts err = %v, want nil", err)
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

	// Empty id list: no query, empty maps.
	empty, err := store.Parts(ctx, nil)
	if err != nil {
		t.Fatalf("Parts(nil) err = %v, want nil", err)
	}
	if len(empty.Persons) != 0 || len(empty.Plots) != 0 || len(empty.I18n) != 0 {
		t.Fatalf("Parts(nil) = %+v, want empty maps", empty)
	}
}
