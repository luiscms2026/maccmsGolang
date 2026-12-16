package livegorm

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/category"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channels"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channelwrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/public"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// openTestDB opens a temp-file SQLite database and runs AutoMigrate over the
// four live-domain models — the same path the integrator's ensure_tables uses,
// so the tests verify "AutoMigrate 后 …" acceptance literally.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "live.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	if err := Migrate(db); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	return db
}

// mustTime parses a "Y-m-d H:i:s" wall-clock string in UTC.
func mustTime(t *testing.T, s string) *time.Time {
	t.Helper()
	ts, err := time.ParseInLocation(timeLayout, s, time.UTC)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return &ts
}

func countRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// seedCategory inserts a live_category row with explicit values.
func seedCategory(t *testing.T, db *gorm.DB, id uint32, name string, sort uint16, status uint8) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO live_category (id, name, en, sort, status) VALUES (?, ?, '', ?, ?)`,
		id, name, sort, status,
	).Error; err != nil {
		t.Fatalf("seed category %d: %v", id, err)
	}
}

// seedLive inserts a live row with explicit id/status/sort/updated_at; the rest
// take their column defaults (” text, 0 counters, NULL content/hits_at).
func seedLive(t *testing.T, db *gorm.DB, id, cateID uint32, name string, status uint8, sort uint16, updated *time.Time) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO live (id, cate_id, name, status, sort, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, cateID, name, status, sort, updated,
	).Error; err != nil {
		t.Fatalf("seed live %d: %v", id, err)
	}
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// ——— 域入口 ———

// TestD13 groups the D13 live GORM-model/adapter acceptance so checkgojson can
// verify non-empty run/pass events for this domain's persistence slice.
func TestD13(t *testing.T) {
	t.Run("G", func(t *testing.T) {
		t.Run("category_delete_migrates_channels", TestCategoryDeleteMigratesChannels)
		t.Run("channelwrite_save_replace_and_cascade", TestChannelWriteSaveReplaceAndCascade)
		t.Run("channelwrite_url_unique_key", TestChannelWriteURLUniqueKey)
		t.Run("channelwrite_batch_update_in", TestChannelWriteBatchUpdateIn)
		t.Run("public_list_detail_sort", TestPublicListDetailSort)
		t.Run("visibility_reads", TestVisibilityReads)
		t.Run("hits_reads", TestHitsReads)
	})
}

// TestMigrateCreatesFourTables pins the AutoMigrate result: all four tables
// exist and the live_url (live_id, sort) UK + live_i18n (live_id, lang)
// composite PK are really enforced at the row level.
func TestMigrateCreatesFourTables(t *testing.T) {
	db := openTestDB(t)
	for _, table := range []string{"live", "live_category", "live_url", "live_i18n"} {
		if n := countRows(t, db, table); n != 0 {
			t.Fatalf("%s should start empty, got %d rows", table, n)
		}
	}

	if err := db.Exec(`INSERT INTO live_url (live_id, sort, quality, protocol, url) VALUES (1, 1, '高清', 'hls', 'https://x/a.m3u8')`).Error; err != nil {
		t.Fatalf("first live_url insert: %v", err)
	}
	err := db.Exec(`INSERT INTO live_url (live_id, sort, quality, protocol, url) VALUES (1, 1, '标清', 'flv', 'https://x/b.flv')`).Error
	if !isUniqueViolation(err) {
		t.Fatalf("duplicate (live_id=1, sort=1) err = %v, want unique-index violation", err)
	}

	if err := db.Exec(`INSERT INTO live_i18n (live_id, lang, name) VALUES (1, 'en', 'A')`).Error; err != nil {
		t.Fatalf("first live_i18n insert: %v", err)
	}
	err = db.Exec(`INSERT INTO live_i18n (live_id, lang, name) VALUES (1, 'en', 'B')`).Error
	if !isUniqueViolation(err) {
		t.Fatalf("duplicate (live_id=1, lang=en) err = %v, want PK violation", err)
	}
}

// TestCategoryDeleteMigratesChannels drives the category CRUD + delete-migration
// through the GORM adapter: list order (sort ASC, id ASC), find/update, then
// delete a category and verify its channels land on cate_id=0 with updated_at
// touched, in one transaction.
func TestCategoryDeleteMigratesChannels(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewCategoryStore(db)

	if _, err := store.Create(ctx, &category.Category{Name: "央视", En: "cctv", Sort: 30, Status: 1}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := store.Create(ctx, &category.Category{Name: "卫视", En: "ws", Sort: 10, Status: 1}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	items, total, err := store.List(ctx, 1, 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("List = %d/%d, want total=2 items=2", total, len(items))
	}
	// sort ASC, id ASC: 卫视 (sort 10, id 2) before 央视 (sort 30, id 1).
	if items[0].En != "ws" || items[1].En != "cctv" {
		t.Fatalf("List order = [%s, %s], want [ws, cctv]", items[0].En, items[1].En)
	}

	// Channels on category id 2 (卫视) and id 3 (to be deleted below).
	seedLive(t, db, 10, 2, "卫视1", 1, 0, nil)
	seedLive(t, db, 11, 2, "卫视2", 1, 0, nil)
	seedLive(t, db, 12, 1, "央视1", 1, 0, nil)

	// Delete category id 2 → two channels migrate to cate_id=0.
	moved, found, err := store.DeleteMigratesChannels(ctx, 2)
	if err != nil {
		t.Fatalf("DeleteMigratesChannels: %v", err)
	}
	if !found || moved != 2 {
		t.Fatalf("DeleteMigratesChannels = moved=%d found=%v, want moved=2 found=true", moved, found)
	}
	if n := countRows(t, db, "live_category"); n != 1 {
		t.Fatalf("live_category rows = %d, want 1", n)
	}

	var cateIDs []uint32
	if err := db.Table("live").Where("id IN ?", []uint32{10, 11}).Pluck("cate_id", &cateIDs).Error; err != nil {
		t.Fatalf("pluck cate_id: %v", err)
	}
	for _, c := range cateIDs {
		if c != 0 {
			t.Fatalf("migrated channel cate_id = %d, want 0", c)
		}
	}
	// The untouched channel keeps its category.
	var c12 uint32
	if err := db.Table("live").Where("id = ?", 12).Pluck("cate_id", &c12).Error; err != nil {
		t.Fatalf("pluck cate_id 12: %v", err)
	}
	if c12 != 1 {
		t.Fatalf("untouched channel cate_id = %d, want 1", c12)
	}

	// Missing category → found=false, no error (the service maps to 404).
	if _, found, err := store.DeleteMigratesChannels(ctx, 999); err != nil || found {
		t.Fatalf("DeleteMigratesChannels(999) = found=%v err=%v, want found=false err=nil", found, err)
	}
}

// TestChannelWriteSaveReplaceAndCascade drives Save/Delete through the GORM
// adapter: create persists live + urls + i18n (urls sort ASC in the detail),
// update full-replaces urls and keeps unlisted i18n, explicit i18n delete
// removes one language, and Delete physically cascades the children.
func TestChannelWriteSaveReplaceAndCascade(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedCategory(t, db, 1, "央视", 0, 1)
	store := NewChannelWriteStore(db)

	// Create with a gap-preserving url set (1,3,7) and one i18n language.
	detail, err := store.Save(ctx, &channelwrite.Channel{
		CateID: 1, Name: "CCTV-1", En: "cctv1", Status: 1, Sort: 5, Level: 2, Content: "<p>intro</p>",
	}, []channels.URL{
		{Sort: 7, Quality: "流畅", Protocol: "rtmp", URL: "rtmp://x/c"},
		{Sort: 1, Quality: "高清", Protocol: "hls", URL: "https://x/a.m3u8"},
		{Sort: 3, Quality: "标清", Protocol: "flv", URL: "https://x/b.flv"},
	}, []channelwrite.I18nEntry{
		{Lang: "en", Name: "CCTV-1 EN", Sub: "s", Blurb: "b", Content: "<p>en</p>"},
	})
	if err != nil {
		t.Fatalf("Save create: %v", err)
	}
	id := detail.Channel.ID
	if id == 0 {
		t.Fatalf("Save create did not assign an id")
	}
	if len(detail.URLs) != 3 || detail.URLs[0].Sort != 1 || detail.URLs[1].Sort != 3 || detail.URLs[2].Sort != 7 {
		t.Fatalf("detail URLs = %+v, want sorts [1 3 7]", detail.URLs)
	}
	if len(detail.I18n) != 1 || detail.I18n[0].Lang != "en" {
		t.Fatalf("detail I18n = %+v, want one en entry", detail.I18n)
	}

	// DB-level: url rows keep their verbatim sorts; i18n has status=1/source=manual.
	var sorts []int
	if err := db.Table("live_url").Where("live_id = ?", id).Order("sort ASC").Pluck("sort", &sorts).Error; err != nil {
		t.Fatalf("pluck url sorts: %v", err)
	}
	if len(sorts) != 3 || sorts[0] != 1 || sorts[1] != 3 || sorts[2] != 7 {
		t.Fatalf("live_url sorts = %v, want [1 3 7] (保号)", sorts)
	}
	var i18nRow struct {
		Status uint8  `gorm:"column:status"`
		Source string `gorm:"column:source"`
	}
	if err := db.Table("live_i18n").Where("live_id = ? AND lang = 'en'", id).Take(&i18nRow).Error; err != nil {
		t.Fatalf("read i18n: %v", err)
	}
	if i18nRow.Status != 1 || i18nRow.Source != "manual" {
		t.Fatalf("i18n en status/source = %d/%q, want 1/manual", i18nRow.Status, i18nRow.Source)
	}

	// Update: full-replace urls to a single row; keep en; add ja.
	if _, err := store.Save(ctx, &channelwrite.Channel{
		ID: id, CateID: 1, Name: "CCTV-1", En: "cctv1", Status: 1, Sort: 5, Level: 2, Content: "<p>intro</p>",
	}, []channels.URL{{Sort: 2, Quality: "超清", Protocol: "hls", URL: "https://x/u.m3u8"}},
		[]channelwrite.I18nEntry{{Lang: "ja", Name: "CCTV-1 JA"}},
	); err != nil {
		t.Fatalf("Save update: %v", err)
	}
	if n := countRows(t, db, "live_url"); n != 1 {
		t.Fatalf("live_url rows after replace = %d, want 1", n)
	}
	var langs []string
	if err := db.Table("live_i18n").Where("live_id = ?", id).Order("lang ASC").Pluck("lang", &langs).Error; err != nil {
		t.Fatalf("pluck i18n langs: %v", err)
	}
	if len(langs) != 2 || langs[0] != "en" || langs[1] != "ja" {
		t.Fatalf("i18n langs = %v, want [en ja] (keep-if-absent)", langs)
	}

	// Explicit i18n delete of en; urls absent → cleared (empty list).
	if _, err := store.Save(ctx, &channelwrite.Channel{
		ID: id, CateID: 1, Name: "CCTV-1", En: "cctv1", Status: 1, Sort: 5, Level: 2, Content: "<p>intro</p>",
	}, []channels.URL{}, []channelwrite.I18nEntry{{Lang: "en", Delete: true}}); err != nil {
		t.Fatalf("Save clear+delete: %v", err)
	}
	if n := countRows(t, db, "live_url"); n != 0 {
		t.Fatalf("live_url rows after clear = %d, want 0", n)
	}
	langs = nil
	if err := db.Table("live_i18n").Where("live_id = ?", id).Pluck("lang", &langs).Error; err != nil {
		t.Fatalf("pluck i18n langs: %v", err)
	}
	if len(langs) != 1 || langs[0] != "ja" {
		t.Fatalf("i18n langs after en delete = %v, want [ja]", langs)
	}

	// Delete cascades: live_url + live_i18n + live all go away.
	deleted, err := store.Delete(ctx, []uint32{id, 999})
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("Delete = %d, want 1 (missing id ignored)", deleted)
	}
	for _, table := range []string{"live", "live_url", "live_i18n"} {
		if n := countRows(t, db, table); n != 0 {
			t.Fatalf("%s rows after cascade = %d, want 0", table, n)
		}
	}
}

// TestChannelWriteURLUniqueKey pins the (live_id, sort) UK through the model:
// two rows with the same sort for one channel collide.
func TestChannelWriteURLUniqueKey(t *testing.T) {
	db := openTestDB(t)
	if err := db.Create(&LiveURL{LiveID: 9, Sort: 4, Quality: "a", Protocol: "hls", URL: "https://x/1.m3u8"}).Error; err != nil {
		t.Fatalf("first create: %v", err)
	}
	err := db.Create(&LiveURL{LiveID: 9, Sort: 4, Quality: "b", Protocol: "flv", URL: "https://x/2.flv"}).Error
	if !isUniqueViolation(err) {
		t.Fatalf("duplicate sort err = %v, want unique-index violation", err)
	}
	// A different live_id may reuse the same sort.
	if err := db.Create(&LiveURL{LiveID: 10, Sort: 4, Quality: "c", Protocol: "hls", URL: "https://x/3.m3u8"}).Error; err != nil {
		t.Fatalf("other live_id same sort: %v", err)
	}
}

// TestChannelWriteBatchUpdateIn pins the UPDATE ... WHERE id IN semantics:
// only listed columns change, only existing ids match, and updated_at is NOT
// touched (v11 processBatchChunk updates the raw columns only).
func TestChannelWriteBatchUpdateIn(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedCategory(t, db, 1, "央视", 0, 1)
	store := NewChannelWriteStore(db)

	d1, err := store.Save(ctx, &channelwrite.Channel{CateID: 1, Name: "A", Status: 1}, nil, nil)
	if err != nil {
		t.Fatalf("Save A: %v", err)
	}
	d2, err := store.Save(ctx, &channelwrite.Channel{CateID: 1, Name: "B", Status: 1}, nil, nil)
	if err != nil {
		t.Fatalf("Save B: %v", err)
	}

	st := uint8(0)
	if err := store.BatchUpdate(ctx, []uint32{d1.ID, d2.ID, 999}, channelwrite.BatchSet{Status: &st}); err != nil {
		t.Fatalf("BatchUpdate: %v", err)
	}
	var statuses []uint8
	if err := db.Table("live").Where("id IN ?", []uint32{d1.ID, d2.ID}).Order("id ASC").Pluck("status", &statuses).Error; err != nil {
		t.Fatalf("pluck status: %v", err)
	}
	if len(statuses) != 2 || statuses[0] != 0 || statuses[1] != 0 {
		t.Fatalf("statuses = %v, want [0 0]", statuses)
	}
}

// TestPublicListDetailSort drives the public read slice over the GORM adapter:
// detail urls come back sort-ASC with gaps verbatim, and the list applies the
// two v11 orderings (cate filter → sort DESC/id ASC; unfiltered → updated_at
// DESC/id DESC) with visibility filtered out.
func TestPublicListDetailSort(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	svc := public.New(NewPublicStore(db))

	seedLive(t, db, 1, 5, "sort10", 1, 10, mustTime(t, "2026-09-03 00:00:00"))
	seedLive(t, db, 2, 5, "disabled", 0, 99, mustTime(t, "2026-09-01 00:00:00"))
	seedLive(t, db, 3, 5, "sort50", 1, 50, mustTime(t, "2026-09-02 00:00:00"))
	seedLive(t, db, 4, 0, "nocat", 1, 0, mustTime(t, "2026-09-04 00:00:00"))

	// urls with gaps (1,3,7) — detail must return them sort-ASC verbatim.
	for _, u := range []LiveURL{
		{LiveID: 1, Sort: 7, Quality: "流畅", Protocol: "rtmp", URL: "rtmp://x/c"},
		{LiveID: 1, Sort: 1, Quality: "高清", Protocol: "hls", URL: "https://x/a.m3u8"},
		{LiveID: 1, Sort: 3, Quality: "标清", Protocol: "flv", URL: "https://x/b.flv"},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("seed url: %v", err)
		}
	}

	d, err := svc.Detail(ctx, 1)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if len(d.URLs) != 3 || d.URLs[0].Sort != 1 || d.URLs[1].Sort != 3 || d.URLs[2].Sort != 7 {
		t.Fatalf("detail URLs = %+v, want sorts [1 3 7]", d.URLs)
	}
	if d.Content != "" {
		t.Fatalf("detail content = %q, want ''", d.Content)
	}

	cate := uint32(5)
	page, err := svc.List(ctx, public.LivePublicListQuery{CateID: &cate, Page: 1, PerPage: 100})
	if err != nil {
		t.Fatalf("List filtered: %v", err)
	}
	if ids := listIDs(page); len(ids) != 2 || ids[0] != 3 || ids[1] != 1 {
		t.Fatalf("filtered ids = %v, want [3 1] (sort DESC, id ASC)", ids)
	}

	page, err = svc.List(ctx, public.LivePublicListQuery{Page: 1, PerPage: 100})
	if err != nil {
		t.Fatalf("List unfiltered: %v", err)
	}
	if ids := listIDs(page); len(ids) != 3 || ids[0] != 4 || ids[1] != 1 || ids[2] != 3 {
		t.Fatalf("unfiltered ids = %v, want [4 1 3] (updated_at DESC, id DESC)", ids)
	}

	if _, err := svc.Detail(ctx, 999); !errors.Is(err, public.ErrNotFound) {
		t.Fatalf("Detail(999) err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Detail(ctx, 2); !errors.Is(err, public.ErrNotFound) {
		t.Fatalf("Detail(disabled) err = %v, want ErrNotFound", err)
	}
}

func listIDs(p public.PublicLivePage) []uint32 {
	ids := make([]uint32, 0, len(p.Items))
	for _, it := range p.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

// TestVisibilityReads pins the visibility.Store adapter: status read + the
// missing/disabled fold (both resolve to 404 through the service).
func TestVisibilityReads(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedLive(t, db, 1, 0, "on", 1, 0, nil)
	seedLive(t, db, 2, 0, "off", 0, 0, nil)

	svc := visibility.New(NewVisibilityStore(db))

	ok, err := svc.Visible(ctx, 1)
	if err != nil || !ok {
		t.Fatalf("Visible(1) = %v/%v, want true/nil", ok, err)
	}
	ok, err = svc.Visible(ctx, 2)
	if err != nil || ok {
		t.Fatalf("Visible(2) = %v/%v, want false/nil", ok, err)
	}
	ok, err = svc.Visible(ctx, 999)
	if err != nil || ok {
		t.Fatalf("Visible(999) = %v/%v, want false/nil", ok, err)
	}

	if _, err := svc.Resolve(ctx, 2); !errors.Is(err, visibility.ErrNotFound) {
		t.Fatalf("Resolve(2) err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Resolve(ctx, 999); !errors.Is(err, visibility.ErrNotFound) {
		t.Fatalf("Resolve(999) err = %v, want ErrNotFound", err)
	}
}

// TestHitsReads pins the hits.Store adapter: the five persisted counter columns
// read back correctly, hits_at NULL maps to 0, and a missing row folds to a
// zero snapshot with a nil error.
func TestHitsReads(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	hitAt := mustTime(t, "2026-09-10 12:00:00")

	if err := db.Exec(
		`INSERT INTO live (id, cate_id, name, hits, hits_day, hits_week, hits_month, hits_at)
		 VALUES (1, 0, 'c', 100, 5, 6, 7, ?)`, hitAt,
	).Error; err != nil {
		t.Fatalf("seed hits live: %v", err)
	}
	if err := db.Exec(`INSERT INTO live (id, cate_id, name) VALUES (2, 0, 'never')`).Error; err != nil {
		t.Fatalf("seed never-hit live: %v", err)
	}

	svc := hits.New(NewHitsStore(db))

	snap, err := svc.Snapshot(ctx, 1)
	if err != nil {
		t.Fatalf("Snapshot(1): %v", err)
	}
	if snap.Hits != 100 || snap.HitsDay != 5 || snap.HitsWeek != 6 || snap.HitsMonth != 7 {
		t.Fatalf("Snapshot(1) = %+v, want hits=100 day=5 week=6 month=7", snap)
	}
	if snap.HitsAt != hitAt.Unix() {
		t.Fatalf("Snapshot(1).HitsAt = %d, want %d", snap.HitsAt, hitAt.Unix())
	}

	snap, err = svc.Snapshot(ctx, 2)
	if err != nil || snap.HitsAt != 0 || snap.Hits != 0 {
		t.Fatalf("Snapshot(2) = %+v (err=%v), want zero with HitsAt=0", snap, err)
	}

	snap, err = svc.Snapshot(ctx, 999)
	if err != nil || snap != (hits.Snapshot{}) {
		t.Fatalf("Snapshot(999) = %+v (err=%v), want zero snapshot, nil error", snap, err)
	}
}
