package t50

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cj"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database with the minimal cj_node column
// shape this slice touches (id, source_type, url_page, pagesize_start,
// pagesize_end, par_num). All data is synthetic; the file lives in t.TempDir()
// and is removed automatically.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cjnode.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	if err := db.Exec(`
		CREATE TABLE cj_node (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source_type INTEGER NOT NULL DEFAULT 0,
			url_page TEXT,
			pagesize_start INTEGER NOT NULL DEFAULT 0,
			pagesize_end INTEGER NOT NULL DEFAULT 0,
			par_num INTEGER NOT NULL DEFAULT 1
		)
	`).Error; err != nil {
		t.Fatalf("create table cj_node: %v", err)
	}
	return db
}

func newService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db := newTestDB(t)
	return New(db), db
}

// seedNode inserts one synthetic cj_node row directly, bypassing Service.Create
// validation — this is how a migrated historical over-limit node exists before
// the "touched" re-check is exercised.
func seedNode(t *testing.T, db *gorm.DB, sourceType uint8, urlPage string, start, end uint32, parNum uint8) uint16 {
	t.Helper()
	var id uint16
	if err := db.Raw(
		`INSERT INTO cj_node (source_type, url_page, pagesize_start, pagesize_end, par_num)
		 VALUES (?, ?, ?, ?, ?) RETURNING id`,
		sourceType, urlPage, start, end, parNum,
	).Scan(&id).Error; err != nil {
		t.Fatalf("seed cj_node: %v", err)
	}
	return id
}

// countNodes returns the number of cj_node rows.
func countNodes(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Table("cj_node").Count(&n).Error; err != nil {
		t.Fatalf("count cj_node: %v", err)
	}
	return n
}

func intPtr(v int) *int                     { return &v }
func srcPtr(v cj.SourceType) *cj.SourceType { return &v }
func strPtr(v string) *string               { return &v }

// TestD10 is the D10 (collect) domain entry. It runs the acceptance slice this
// integration package owns: G06's list-page range/count boundary for CJ —
// source_type=1 序号页区间超 10000 页保存时拒绝（MAX_LIST_PAGES），以及该边界在
// 保存/预览调用点的接线和持久化往返。
func TestD10(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("create_numbered_over_limit_rejected", testCreateNumberedOverLimitRejected)
		t.Run("create_at_limit_persists", testCreateAtLimitPersists)
		t.Run("preview_over_limit_rejected", testPreviewOverLimitRejected)
		t.Run("update_rechecks_only_when_range_touched", testUpdateRechecksOnlyWhenRangeTouched)
		t.Run("list_page_urls_round_trip", testListPageURLsRoundTrip)
		t.Run("range_boundaries_survive_persistence", testRangeBoundariesSurvivePersistence)
		t.Run("config_bounds_rejected", testConfigBoundsRejected)
	})
}

// testCreateNumberedOverLimitRejected pins the MAX_LIST_PAGES count boundary at
// the save call point: a numbered node whose [start,end]/step range exceeds
// 10000 pages is rejected with cj.ErrListPagesOverLimit and never lands.
func testCreateNumberedOverLimitRejected(t *testing.T) {
	svc, db := newService(t)
	ctx := context.Background()

	// 10001 pages > MaxListPages(10000).
	_, err := svc.Create(ctx, cj.ListPageConfig{
		SourceType:    cj.SourceTypeNumbered,
		URLPage:       "http://src.example/(*)",
		PagesizeStart: 1,
		PagesizeEnd:   cj.MaxListPages + 1,
		ParNum:        1,
	})
	if !errors.Is(err, cj.ErrListPagesOverLimit) {
		t.Fatalf("Create(over limit) err = %v, want cj.ErrListPagesOverLimit", err)
	}
	if got := countNodes(t, db); got != 0 {
		t.Fatalf("over-limit create persisted %d row(s), want 0", got)
	}
}

// testCreateAtLimitPersists pins the inclusive boundary: exactly 10000 pages is
// allowed and persisted.
func testCreateAtLimitPersists(t *testing.T) {
	svc, _ := newService(t)
	ctx := context.Background()

	n, err := svc.Create(ctx, cj.ListPageConfig{
		SourceType:    cj.SourceTypeNumbered,
		URLPage:       "http://src.example/(*)",
		PagesizeStart: 1,
		PagesizeEnd:   cj.MaxListPages,
		ParNum:        1,
	})
	if err != nil {
		t.Fatalf("Create(at limit) err = %v, want nil", err)
	}
	if n == nil || n.ID == 0 {
		t.Fatalf("Create(at limit) returned %+v, want non-zero id", n)
	}
}

// testPreviewOverLimitRejected pins the same count boundary at the offline
// preview call point (no database write), while the at-limit preview returns
// the full URL set.
func testPreviewOverLimitRejected(t *testing.T) {
	svc, _ := newService(t)

	if _, err := svc.PreviewListPageUrls(cj.ListPageConfig{
		SourceType:    cj.SourceTypeNumbered,
		URLPage:       "http://src.example/(*)",
		PagesizeStart: 1,
		PagesizeEnd:   cj.MaxListPages + 1,
		ParNum:        1,
	}); !errors.Is(err, cj.ErrListPagesOverLimit) {
		t.Fatalf("Preview(over limit) err = %v, want cj.ErrListPagesOverLimit", err)
	}

	urls, err := svc.PreviewListPageUrls(cj.ListPageConfig{
		SourceType:    cj.SourceTypeNumbered,
		URLPage:       "http://src.example/(*)",
		PagesizeStart: 1,
		PagesizeEnd:   cj.MaxListPages,
		ParNum:        1,
	})
	if err != nil {
		t.Fatalf("Preview(at limit) err = %v, want nil", err)
	}
	if len(urls) != cj.MaxListPages {
		t.Fatalf("Preview(at limit) returned %d URLs, want %d", len(urls), cj.MaxListPages)
	}
}

// testUpdateRechecksOnlyWhenRangeTouched pins v11's "只在本次提交触及区间/步长/
// 类型时校验上限" rule across the persistence boundary: a migrated historical
// node whose range already exceeds the limit is re-checked only when the patch
// touches source_type/pagesize_start/pagesize_end/par_num.
func testUpdateRechecksOnlyWhenRangeTouched(t *testing.T) {
	svc, db := newService(t)
	ctx := context.Background()

	// A migrated over-limit node inserted directly (bypasses Create).
	id := seedNode(t, db, uint8(cj.SourceTypeNumbered), "http://src.example/(*)", 1, cj.MaxListPages+1, 1)

	// Rename only (url_page is NOT in the re-check key set): allowed.
	n, err := svc.Update(ctx, id, NodePatch{URLPage: strPtr("http://src.example/renamed/(*)")})
	if err != nil {
		t.Fatalf("Update(url_page only) err = %v, want nil (no re-check)", err)
	}
	if n.URLPage != "http://src.example/renamed/(*)" || n.PagesizeEnd != cj.MaxListPages+1 {
		t.Fatalf("Update(url_page only) = %+v, want url_page renamed and range untouched", n)
	}

	// Touch par_num (even to the same value): re-checked and rejected.
	if _, err := svc.Update(ctx, id, NodePatch{ParNum: intPtr(1)}); !errors.Is(err, cj.ErrListPagesOverLimit) {
		t.Fatalf("Update(par_num) err = %v, want cj.ErrListPagesOverLimit", err)
	}

	// The rejected update left the row unchanged (still over-limit, renamed).
	got, err := svc.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get after rejected update: %v", err)
	}
	if got.PagesizeEnd != cj.MaxListPages+1 || got.ParNum != 1 {
		t.Fatalf("rejected update mutated row: %+v", got)
	}

	// Touch pagesize_end down to within limit: re-checked and applied.
	n, err = svc.Update(ctx, id, NodePatch{PagesizeEnd: intPtr(cj.MaxListPages)})
	if err != nil {
		t.Fatalf("Update(pagesize_end within limit) err = %v, want nil", err)
	}
	if n.PagesizeEnd != cj.MaxListPages {
		t.Fatalf("Update(pagesize_end) = %+v, want pagesize_end=%d", n, cj.MaxListPages)
	}
}

// testListPageURLsRoundTrip drives each supported source_type through
// Create → ListPageUrls, proving the persisted row is read back and fanned out
// by the real cj.BuildListPageURLs (the startUrlFetch job set).
func testListPageURLsRoundTrip(t *testing.T) {
	svc, _ := newService(t)
	ctx := context.Background()

	cases := []struct {
		name string
		cfg  cj.ListPageConfig
		want []string
	}{
		{
			name: "numbered",
			cfg: cj.ListPageConfig{
				SourceType: cj.SourceTypeNumbered, URLPage: "http://src.example/list/(*).html",
				PagesizeStart: 1, PagesizeEnd: 3, ParNum: 1,
			},
			want: []string{
				"http://src.example/list/1.html",
				"http://src.example/list/2.html",
				"http://src.example/list/3.html",
			},
		},
		{
			name: "multi_url",
			cfg: cj.ListPageConfig{
				SourceType: cj.SourceTypeMultiURL,
				URLPage:    "http://a.example\r\nhttp://b.example\r\n\r\n  http://c.example  \r\n",
			},
			want: []string{"http://a.example", "http://b.example", "http://c.example"},
		},
		{
			name: "single_url",
			cfg:  cj.ListPageConfig{SourceType: cj.SourceTypeSingleURL, URLPage: "http://only.example/list"},
			want: []string{"http://only.example/list"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n, err := svc.Create(ctx, c.cfg)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			got, err := svc.ListPageUrls(ctx, n.ID)
			if err != nil {
				t.Fatalf("ListPageUrls: %v", err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ListPageUrls = %q, want %q", got, c.want)
			}
		})
	}

	// A missing node reports ErrNodeNotFound (not a panic or empty set).
	if _, err := svc.ListPageUrls(ctx, 9999); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("ListPageUrls(missing) err = %v, want ErrNodeNotFound", err)
	}
}

// testRangeBoundariesSurvivePersistence proves the degenerate ranges (end<start
// collapses to one page, step<1 clamps to 1) hold through the persisted uint
// round-trip — i.e. the boundary is preserved across the DB, not just in the
// pure function.
func testRangeBoundariesSurvivePersistence(t *testing.T) {
	svc, _ := newService(t)
	ctx := context.Background()

	// end<start collapses to a single page.
	n1, err := svc.Create(ctx, cj.ListPageConfig{
		SourceType: cj.SourceTypeNumbered, URLPage: "http://src.example/(*)",
		PagesizeStart: 5, PagesizeEnd: 1, ParNum: 1,
	})
	if err != nil {
		t.Fatalf("Create(end<start): %v", err)
	}
	if got, _ := svc.ListPageUrls(ctx, n1.ID); !reflect.DeepEqual(got, []string{"http://src.example/5"}) {
		t.Fatalf("end<start URLs = %q, want single page [5]", got)
	}

	// par_num=0 clamps the step to 1 (v10 would loop forever).
	n2, err := svc.Create(ctx, cj.ListPageConfig{
		SourceType: cj.SourceTypeNumbered, URLPage: "http://src.example/(*)",
		PagesizeStart: 1, PagesizeEnd: 2, ParNum: 0,
	})
	if err != nil {
		t.Fatalf("Create(par_num=0): %v", err)
	}
	if got, _ := svc.ListPageUrls(ctx, n2.ID); !reflect.DeepEqual(got, []string{"http://src.example/1", "http://src.example/2"}) {
		t.Fatalf("par_num=0 URLs = %q, want [1 2]", got)
	}
}

// testConfigBoundsRejected pins the call-point bounds validation that the pure
// module leaves to save/preview: source_type allow-list, pagesize ≤ 65535,
// par_num ≤ 255.
func testConfigBoundsRejected(t *testing.T) {
	svc, _ := newService(t)

	valid := cj.ListPageConfig{
		SourceType: cj.SourceTypeNumbered, URLPage: "http://src.example/(*)",
		PagesizeStart: 1, PagesizeEnd: 3, ParNum: 1,
	}
	cases := []struct {
		name   string
		mutate func(*cj.ListPageConfig)
		want   error
	}{
		{"source_type_zero", func(c *cj.ListPageConfig) { c.SourceType = 0 }, ErrInvalidSourceType},
		{"source_type_rss", func(c *cj.ListPageConfig) { c.SourceType = 4 }, ErrInvalidSourceType},
		{"pagesize_start_over", func(c *cj.ListPageConfig) { c.PagesizeStart = cj.PagesizeMax + 1 }, ErrPagesizeOutOfRange},
		{"pagesize_end_over", func(c *cj.ListPageConfig) { c.PagesizeEnd = cj.PagesizeMax + 1 }, ErrPagesizeOutOfRange},
		{"par_num_over", func(c *cj.ListPageConfig) { c.ParNum = cj.ParNumMax + 1 }, ErrParNumOutOfRange},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := valid
			c.mutate(&cfg)
			if _, err := svc.PreviewListPageUrls(cfg); !errors.Is(err, c.want) {
				t.Fatalf("PreviewListPageUrls err = %v, want %v", err, c.want)
			}
		})
	}
}
