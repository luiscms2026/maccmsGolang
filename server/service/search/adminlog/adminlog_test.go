package adminlog

import (
	"context"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// memRepo is an in-memory Repository double. It models the filter/order/page
// semantics the real adapter pushes to SQL, so the Service tests focus on
// normalization, offset computation and the total/items assembly.
type memRepo struct {
	rows []LogRow
}

func (m *memRepo) Count(_ context.Context, f LogFilter) (int64, error) {
	return int64(len(filterRows(m.rows, f))), nil
}

func (m *memRepo) List(_ context.Context, f LogFilter, offset, limit int) ([]LogRow, error) {
	rows := filterRows(m.rows, f)
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	if offset >= len(rows) {
		return []LogRow{}, nil
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	return rows[offset:end], nil
}

// filterRows applies the keyword/mid exact-match filters (the adapter-side
// mirror of applyFilter), returning a new slice.
func filterRows(rows []LogRow, f LogFilter) []LogRow {
	out := make([]LogRow, 0, len(rows))
	for _, r := range rows {
		if f.Keyword != "" && r.Keyword != f.Keyword {
			continue
		}
		if f.Mid != nil && r.Mid != *f.Mid {
			continue
		}
		out = append(out, r)
	}
	return out
}

func TestNormalizePage(t *testing.T) {
	cases := []struct {
		name          string
		page, perPage int
		wantPage      int
		wantPerPage   int
	}{
		{"zero_page_defaults", 0, 0, 1, 20},
		{"negative_clamped", -3, -1, 1, 20},
		{"per_page_over_cap", 1, 1000, 1, 100},
		{"normal_passthrough", 3, 25, 3, 25},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			page, perPage := NormalizePage(c.page, c.perPage)
			if page != c.wantPage || perPage != c.wantPerPage {
				t.Fatalf("NormalizePage(%d,%d) = (%d,%d), want (%d,%d)",
					c.page, c.perPage, page, perPage, c.wantPage, c.wantPerPage)
			}
		})
	}
}

func TestAdminListLogPaginationAndFilter(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	mk := func(id int64, uid int64, mid int, kw, lang string) LogRow {
		return LogRow{ID: id, UserID: uid, Mid: mid, Keyword: kw, Lang: lang, CreatedAt: &now}
	}
	repo := &memRepo{rows: []LogRow{
		mk(5, 100, 1, "hello", "zh-Hans"),
		mk(4, 0, 0, "world", "en"),
		mk(3, 101, 1, "hello", "zh-Hans"),
		mk(2, 102, 12, "manga", "ja"),
		mk(1, 103, 2, "art", "en"),
	}}
	svc := New(repo)

	t.Run("unfiltered_total_and_id_desc_order", func(t *testing.T) {
		got, err := svc.AdminListLog(ctx, LogFilter{}, 1, 100)
		if err != nil {
			t.Fatalf("AdminListLog: %v", err)
		}
		if got.Total != 5 {
			t.Fatalf("total = %d, want 5", got.Total)
		}
		if len(got.Items) != 5 {
			t.Fatalf("items = %d, want 5", len(got.Items))
		}
		for i, item := range got.Items {
			if item.ID != int64(5-i) {
				t.Fatalf("item[%d].id = %d, want %d (id DESC)", i, item.ID, 5-i)
			}
		}
	})

	t.Run("keyword_exact_filter", func(t *testing.T) {
		got, err := svc.AdminListLog(ctx, LogFilter{Keyword: "hello"}, 1, 100)
		if err != nil {
			t.Fatalf("AdminListLog: %v", err)
		}
		if got.Total != 2 {
			t.Fatalf("total = %d, want 2", got.Total)
		}
		for _, item := range got.Items {
			if item.Keyword != "hello" {
				t.Fatalf("unexpected keyword %q", item.Keyword)
			}
		}
		if got.Items[0].ID != 5 || got.Items[1].ID != 3 {
			t.Fatalf("keyword filter order = %v, want [5 3]", []int64{got.Items[0].ID, got.Items[1].ID})
		}
	})

	t.Run("mid_exact_filter_including_zero", func(t *testing.T) {
		mid0 := 0
		got, err := svc.AdminListLog(ctx, LogFilter{Mid: &mid0}, 1, 100)
		if err != nil {
			t.Fatalf("AdminListLog: %v", err)
		}
		if got.Total != 1 || got.Items[0].ID != 4 {
			t.Fatalf("mid=0 filter: total=%d items=%v, want total=1 id=4", got.Total, got.Items)
		}
	})

	t.Run("pagination_page2", func(t *testing.T) {
		got, err := svc.AdminListLog(ctx, LogFilter{}, 2, 2)
		if err != nil {
			t.Fatalf("AdminListLog: %v", err)
		}
		if got.Total != 5 {
			t.Fatalf("total = %d, want 5 (total is independent of page)", got.Total)
		}
		if len(got.Items) != 2 || got.Items[0].ID != 3 || got.Items[1].ID != 2 {
			t.Fatalf("page2 items = %v, want [3 2]", []int64{got.Items[0].ID, got.Items[1].ID})
		}
	})

	t.Run("page_past_end_empty_non_nil", func(t *testing.T) {
		got, err := svc.AdminListLog(ctx, LogFilter{}, 99, 20)
		if err != nil {
			t.Fatalf("AdminListLog: %v", err)
		}
		if got.Total != 5 {
			t.Fatalf("total = %d, want 5", got.Total)
		}
		if got.Items == nil || len(got.Items) != 0 {
			t.Fatalf("items = %#v, want non-nil empty slice", got.Items)
		}
	})
}

// TestAdminListLogReadOnly proves AdminListLog never writes: the Repository
// interface has no write method, and a run over the SQLite-backed GormRepository
// leaves every row untouched.
func TestAdminListLogReadOnly(t *testing.T) {
	ctx := context.Background()
	db := openAdminLogDB(t)
	seedAdminLogDB(t, db)

	svc := New(NewGormRepository(db))
	if _, err := svc.AdminListLog(ctx, LogFilter{}, 1, 10); err != nil {
		t.Fatalf("AdminListLog: %v", err)
	}

	var after int64
	if err := db.Raw("SELECT COUNT(*) FROM search_query_log").Scan(&after).Error; err != nil {
		t.Fatalf("count after: %v", err)
	}
	if after != 5 {
		t.Fatalf("row count after AdminListLog = %d, want 5 (unchanged)", after)
	}
}

func TestGormRepositoryCountListFilterOrderPage(t *testing.T) {
	ctx := context.Background()
	db := openAdminLogDB(t)
	seedAdminLogDB(t, db)
	repo := NewGormRepository(db)

	t.Run("count_and_order_by_id_desc", func(t *testing.T) {
		n, err := repo.Count(ctx, LogFilter{})
		if err != nil {
			t.Fatalf("Count: %v", err)
		}
		if n != 5 {
			t.Fatalf("count = %d, want 5", n)
		}
		rows, err := repo.List(ctx, LogFilter{}, 0, 100)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(rows) != 5 || rows[0].ID != 5 || rows[4].ID != 1 {
			t.Fatalf("order = %v, want id DESC [5..1]", rowIDs(rows))
		}
	})

	t.Run("keyword_filter_sql", func(t *testing.T) {
		n, err := repo.Count(ctx, LogFilter{Keyword: "hello"})
		if err != nil {
			t.Fatalf("Count: %v", err)
		}
		if n != 2 {
			t.Fatalf("count(keyword=hello) = %d, want 2", n)
		}
	})

	t.Run("mid_filter_sql", func(t *testing.T) {
		mid := 1
		rows, err := repo.List(ctx, LogFilter{Mid: &mid}, 0, 100)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(rows) != 2 {
			t.Fatalf("mid=1 rows = %d, want 2", len(rows))
		}
	})

	t.Run("offset_limit_page", func(t *testing.T) {
		rows, err := repo.List(ctx, LogFilter{}, 1, 2)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(rows) != 2 || rows[0].ID != 4 || rows[1].ID != 3 {
			t.Fatalf("offset=1 limit=2 = %v, want [4 3]", rowIDs(rows))
		}
	})
}

// openAdminLogDB opens a temp-file SQLite database with the search_query_log
// table shape (mirroring the migration and querylog's test schema).
func openAdminLogDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "adminlog.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE search_query_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		mid INTEGER NOT NULL DEFAULT 1,
		keyword TEXT NOT NULL DEFAULT '',
		lang TEXT NOT NULL DEFAULT '',
		created_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create search_query_log: %v", err)
	}
	return db
}

// seedAdminLogDB inserts five synthetic rows (ids 1..5, unsorted insertion so
// id DESC ordering is actually exercised).
func seedAdminLogDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now()
	rows := []gormLogRow{
		{ID: 2, UserID: 102, Mid: 12, Keyword: "manga", Lang: "ja", CreatedAt: &now},
		{ID: 5, UserID: 100, Mid: 1, Keyword: "hello", Lang: "zh-Hans", CreatedAt: &now},
		{ID: 1, UserID: 103, Mid: 2, Keyword: "art", Lang: "en", CreatedAt: &now},
		{ID: 4, UserID: 0, Mid: 0, Keyword: "world", Lang: "en", CreatedAt: nil},
		{ID: 3, UserID: 101, Mid: 1, Keyword: "hello", Lang: "zh-Hans", CreatedAt: &now},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed search_query_log: %v", err)
	}
}

func rowIDs(rows []LogRow) []int64 {
	out := make([]int64, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}
