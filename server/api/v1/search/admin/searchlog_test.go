package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/adminlog"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/querylog"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// searchLogDDL is the minimal synthetic search_query_log schema for the handler
// tests, mirroring the v11 migration 20260910000013_create_search_seo_ai_tables.php
// (same shape as the adminlog / querylog service tests). SQLite's DATETIME maps
// to the Go *time.Time column the adminlog GormRepository reads.
var searchLogDDL = []string{
	`CREATE TABLE search_query_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		mid INTEGER NOT NULL DEFAULT 1,
		keyword TEXT NOT NULL DEFAULT '',
		lang TEXT NOT NULL DEFAULT '',
		created_at DATETIME
	)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "searchlog.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range searchLogDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedLogRow inserts one search_query_log row with an explicit id so tests can
// assert on deterministic ids. createdAt is nil (NULL) or a "2006-01-02 15:04:05"
// string.
func seedLogRow(t *testing.T, db *gorm.DB, id int64, uid int64, mid int, kw, lang string, createdAt any) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO search_query_log (id, user_id, mid, keyword, lang, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, uid, mid, kw, lang, createdAt,
	).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
}

// fixedActor resolves a fixed identity + permission set (or a fixed error).
type fixedActor struct {
	set *permissions.Set
	err error
}

func (a fixedActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	if a.err != nil {
		return 0, nil, a.err
	}
	return 1, a.set, nil
}

func readSet() *permissions.Set    { return permissions.NewSet(searchLogListAction) }
func refreshSet() *permissions.Set { return permissions.NewSet(searchLogRefreshAction) }
func readRefreshSet() *permissions.Set {
	return permissions.NewSet(searchLogListAction, searchLogRefreshAction)
}

// spyLogs is a controllable AdminLogService fake for the error path.
type spyLogs struct {
	page adminlog.Page
	err  error
}

func (s *spyLogs) AdminListLog(context.Context, adminlog.LogFilter, int, int) (adminlog.Page, error) {
	if s.err != nil {
		return adminlog.Page{}, s.err
	}
	return s.page, nil
}

// fakeFlusher is a controllable FlushService fake (the querylog.Refresher's
// flush boundary); it records calls so tests can assert the handler actually
// drives the refresher with the search_query_log buffer name.
type fakeFlusher struct {
	res   bufferflush.FlushResult
	err   error
	calls int
	names []string
}

func (f *fakeFlusher) Flush(_ context.Context, name string) (bufferflush.FlushResult, error) {
	f.calls++
	f.names = append(f.names, name)
	if f.err != nil {
		return bufferflush.FlushResult{}, f.err
	}
	return f.res, nil
}

// fakeHotCache records the hot-words cache invalidation call.
type fakeHotCache struct {
	called bool
	err    error
}

func (h *fakeHotCache) Invalidate(context.Context) error {
	h.called = true
	return h.err
}

// memBuffer is a minimal in-memory CounterBuffer double for the real refresh
// end-to-end test (mirrors querylog's test fake).
type memBuffer struct {
	mu     sync.Mutex
	counts map[string]uint32
}

func (b *memBuffer) Incr(_ context.Context, member string, by uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.counts == nil {
		b.counts = map[string]uint32{}
	}
	b.counts[member] += by
	return nil
}

func (b *memBuffer) drain() map[string]map[string]uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]map[string]uint32, len(b.counts))
	for m, c := range b.counts {
		out[m] = map[string]uint32{querylog.FieldCount: c}
	}
	return out
}

// memSetNX always claims the dedupe slot (no collapsing) so every Record lands
// a buffer member in the refresh end-to-end test.
type memSetNX struct{}

func (memSetNX) SetNX(context.Context, string, string, time.Duration) (bool, error) {
	return true, nil
}

// flushServiceAdapter drains an in-memory buffer through the real
// querylog.Flusher into SQLite, standing in for the D16 bufferflush.Service.
type flushServiceAdapter struct {
	db  *gorm.DB
	buf *memBuffer
}

func (a *flushServiceAdapter) Flush(ctx context.Context, name string) (bufferflush.FlushResult, error) {
	if name != querylog.BufferName {
		return bufferflush.FlushResult{}, errors.New("adapter: unexpected buffer name")
	}
	rows := a.buf.drain()
	if err := querylog.NewFlusher().UpsertChunk(ctx, a.db, rows); err != nil {
		return bufferflush.FlushResult{}, err
	}
	return bufferflush.FlushResult{Locked: true, Batches: 1, Rows: len(rows)}, nil
}

// newRealListAPI builds the adapter over the real adminlog.Service +
// GormRepository (read-only, SQLite-backed).
func newRealListAPI(t *testing.T) (*SearchLogApi, *gorm.DB) {
	t.Helper()
	db := openTestDB(t)
	svc := adminlog.New(adminlog.NewGormRepository(db))
	return NewSearchLogApi(svc, nil, fixedActor{set: readSet()}), db
}

func newRouter(api *SearchLogApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitSearchLogRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func decodeEnv(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return env
}

func decodeData(t *testing.T, env envelope, target any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, target); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

// ——— 验收入口（TestD04） ———

// TestD04 is the domain-04 entry owned by this package: the admin search-log
// HTTP endpoints (V21496 list / V21550 refresh-hot) over the real
// service/search/adminlog and service/search/querylog slices.
func TestD04(t *testing.T) {
	t.Run("V21496", testV21496List)
	t.Run("V21550", testV21550RefreshHot)
}

func testV21496List(t *testing.T) {
	t.Run("list_observable", testListObservable)
	t.Run("filters", testListFilters)
	t.Run("mid_zero_filter", testListMidZero)
	t.Run("read_only_no_write", testListReadOnly)
	t.Run("bad_page_422", func(t *testing.T) { testBadPage422(t, "page=0") })
	t.Run("per_page_over_422", func(t *testing.T) { testBadPage422(t, "per_page=101") })
	t.Run("keyword_over_422", testKeywordOver)
	t.Run("mid_invalid_422", testMidInvalid)
	t.Run("unauthenticated_401", func(t *testing.T) {
		testNoToken401(t, http.MethodGet, "/admin/search-logs")
	})
	t.Run("no_permission_403", func(t *testing.T) {
		testNoPermission403(t, http.MethodGet, "/admin/search-logs")
	})
}

func testV21550RefreshHot(t *testing.T) {
	t.Run("refresh_observable", testRefreshObservable)
	t.Run("refresh_real_flush", testRefreshRealFlush)
	t.Run("service_error_500", testRefreshServiceError)
	t.Run("unauthenticated_401", func(t *testing.T) {
		testNoToken401(t, http.MethodPost, "/admin/search-logs/refresh-hot")
	})
	t.Run("no_permission_403", func(t *testing.T) {
		testNoPermission403(t, http.MethodPost, "/admin/search-logs/refresh-hot")
	})
}

// testListObservable is the V21496 positive acceptance: seeded rows come back
// id DESC with the v11 `{id,user_id,mid,keyword,lang,created_at}` projection
// and the paginated envelope.
func testListObservable(t *testing.T) {
	api, db := newRealListAPI(t)
	r := newRouter(api)

	seedLogRow(t, db, 1, 103, 2, "art", "en", nil)
	seedLogRow(t, db, 2, 102, 12, "manga", "ja", "2026-06-01 10:00:00")
	seedLogRow(t, db, 3, 101, 1, "hello", "zh-Hans", "2026-06-01 10:00:00")

	w := do(t, r, http.MethodGet, "/admin/search-logs")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	var data struct {
		Items []struct {
			ID        int64   `json:"id"`
			UserID    int64   `json:"user_id"`
			Mid       int     `json:"mid"`
			Keyword   string  `json:"keyword"`
			Lang      string  `json:"lang"`
			CreatedAt *string `json:"created_at"`
		} `json:"items"`
		Pagination struct {
			Page       int   `json:"page"`
			PerPage    int   `json:"per_page"`
			Total      int64 `json:"total"`
			TotalPages int64 `json:"total_pages"`
		} `json:"pagination"`
	}
	decodeData(t, env, &data)
	if data.Pagination.Total != 3 || len(data.Items) != 3 {
		t.Fatalf("total = %d, items = %d, want 3", data.Pagination.Total, len(data.Items))
	}
	if data.Pagination.Page != 1 || data.Pagination.PerPage != 20 || data.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v, want page 1 / per_page 20 / total_pages 1", data.Pagination)
	}
	// id DESC order: 3, 2, 1.
	if data.Items[0].ID != 3 || data.Items[1].ID != 2 || data.Items[2].ID != 1 {
		t.Fatalf("order ids = [%d %d %d], want [3 2 1] (id DESC)",
			data.Items[0].ID, data.Items[1].ID, data.Items[2].ID)
	}
	if data.Items[0].Keyword != "hello" || data.Items[0].Mid != 1 || data.Items[0].Lang != "zh-Hans" || data.Items[0].UserID != 101 {
		t.Fatalf("item[0] = %+v, want keyword=hello mid=1 lang=zh-Hans user_id=101", data.Items[0])
	}
	if data.Items[2].CreatedAt != nil {
		t.Fatalf("item id=1 created_at = %v, want null", *data.Items[2].CreatedAt)
	}
	if data.Items[1].CreatedAt == nil || *data.Items[1].CreatedAt != "2026-06-01 10:00:00" {
		t.Fatalf("item id=2 created_at = %v, want \"2026-06-01 10:00:00\"", data.Items[1].CreatedAt)
	}
}

// testListFilters mirrors v11's keyword/mid exact-match filters over the real
// GormRepository.
func testListFilters(t *testing.T) {
	api, db := newRealListAPI(t)
	r := newRouter(api)

	seedLogRow(t, db, 1, 100, 1, "hello", "zh-Hans", "2026-06-01 10:00:00")
	seedLogRow(t, db, 2, 101, 1, "hello", "zh-Hans", "2026-06-01 10:00:00")
	seedLogRow(t, db, 3, 102, 12, "world", "en", "2026-06-01 10:00:00")

	// keyword exact match.
	w := do(t, r, http.MethodGet, "/admin/search-logs?keyword=hello")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Items      []map[string]any `json:"items"`
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	decodeData(t, env, &data)
	if data.Pagination.Total != 2 || len(data.Items) != 2 {
		t.Fatalf("keyword=hello total = %d, items = %d, want 2", data.Pagination.Total, len(data.Items))
	}

	// mid exact match (mid=1).
	w = do(t, r, http.MethodGet, "/admin/search-logs?mid=1")
	env = decodeEnv(t, w)
	decodeData(t, env, &data)
	if data.Pagination.Total != 2 || len(data.Items) != 2 {
		t.Fatalf("mid=1 total = %d, items = %d, want 2", data.Pagination.Total, len(data.Items))
	}

	// keyword + mid combined.
	w = do(t, r, http.MethodGet, "/admin/search-logs?keyword=hello&mid=12")
	env = decodeEnv(t, w)
	decodeData(t, env, &data)
	if data.Pagination.Total != 0 || len(data.Items) != 0 {
		t.Fatalf("keyword=hello&mid=12 total = %d, items = %d, want 0 (no match)", data.Pagination.Total, len(data.Items))
	}
}

// testListMidZero pins the v11 `mid=0` edge (module=all extension value): an
// explicit mid=0 filter is applied, not treated as "absent".
func testListMidZero(t *testing.T) {
	api, db := newRealListAPI(t)
	r := newRouter(api)

	seedLogRow(t, db, 1, 0, 0, "all", "en", "2026-06-01 10:00:00")
	seedLogRow(t, db, 2, 7, 1, "vod", "zh-Hans", "2026-06-01 10:00:00")

	w := do(t, r, http.MethodGet, "/admin/search-logs?mid=0")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Items []struct {
			Keyword string `json:"keyword"`
			Mid     int    `json:"mid"`
		} `json:"items"`
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	decodeData(t, env, &data)
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].Mid != 0 || data.Items[0].Keyword != "all" {
		t.Fatalf("mid=0 items = %+v total = %d, want single mid=0 'all' row", data.Items, data.Pagination.Total)
	}
}

// testListReadOnly proves the HTTP read layer never writes: a GET over a seeded
// store leaves every row untouched.
func testListReadOnly(t *testing.T) {
	api, db := newRealListAPI(t)
	r := newRouter(api)

	seedLogRow(t, db, 1, 100, 1, "hello", "zh-Hans", "2026-06-01 10:00:00")
	w := do(t, r, http.MethodGet, "/admin/search-logs")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM search_query_log").Scan(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("row count after GET = %d, want 1 (read layer never writes)", n)
	}
}

func testBadPage422(t *testing.T, query string) {
	api := NewSearchLogApi(&spyLogs{}, nil, fixedActor{set: readSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/search-logs?"+query)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("%s status = %d, want 422", query, w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "validation_failed") {
		t.Fatalf("data = %s, want validation_failed", env.Data)
	}
}

func testKeywordOver(t *testing.T) {
	api := NewSearchLogApi(&spyLogs{}, nil, fixedActor{set: readSet()})
	r := newRouter(api)
	// 129 runes exceeds v11 keyword max:128.
	w := do(t, r, http.MethodGet, "/admin/search-logs?keyword="+strings.Repeat("a", 129))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("keyword 129 status = %d, want 422", w.Code)
	}
	// exactly 128 runes is accepted.
	w = do(t, r, http.MethodGet, "/admin/search-logs?keyword="+strings.Repeat("b", 128))
	if w.Code != http.StatusOK {
		t.Fatalf("keyword 128 status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}

func testMidInvalid(t *testing.T) {
	api := NewSearchLogApi(&spyLogs{}, nil, fixedActor{set: readSet()})
	r := newRouter(api)
	for _, q := range []string{"mid=-1", "mid=abc", "mid="} {
		w := do(t, r, http.MethodGet, "/admin/search-logs?"+q)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d, want 422", q, w.Code)
		}
	}
	// mid=0 is valid.
	w := do(t, r, http.MethodGet, "/admin/search-logs?mid=0")
	if w.Code != http.StatusOK {
		t.Fatalf("mid=0 status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}

// testRefreshObservable is the V21550 positive acceptance over a controlled
// refresher: the handler authorizes, drives RefreshHotWords, and serializes the
// v11 `{locked, batches, rows, aborted}` outcome.
func testRefreshObservable(t *testing.T) {
	flusher := &fakeFlusher{res: bufferflush.FlushResult{Locked: true, Batches: 2, Rows: 5, Aborted: false}}
	hot := &fakeHotCache{}
	refresher := querylog.NewRefresher(flusher, hot)
	api := NewSearchLogApi(nil, refresher, fixedActor{set: refreshSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPost, "/admin/search-logs/refresh-hot")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	var data struct {
		Locked  bool `json:"locked"`
		Batches int  `json:"batches"`
		Rows    int  `json:"rows"`
		Aborted bool `json:"aborted"`
	}
	decodeData(t, env, &data)
	if !data.Locked || data.Batches != 2 || data.Rows != 5 || data.Aborted {
		t.Fatalf("refresh result = %+v, want locked=true batches=2 rows=5 aborted=false", data)
	}
	if flusher.calls != 1 || len(flusher.names) != 1 || flusher.names[0] != querylog.BufferName {
		t.Fatalf("flusher calls = %d names = %v, want 1 call of %q", flusher.calls, flusher.names, querylog.BufferName)
	}
	if !hot.called {
		t.Fatal("hot cache not invalidated after refresh")
	}
}

// testRefreshRealFlush proves the handler drives a real querylog.Refresher →
// real querylog.Flusher → real SQLite INSERT (no synthetic success): recorded
// buffer members land in search_query_log and the response rows reflect them.
func testRefreshRealFlush(t *testing.T) {
	db := openTestDB(t)
	buf := &memBuffer{}
	rec := querylog.NewRecorder(buf, memSetNX{})

	// Record three distinct (user_id, mid, wd) tuples.
	for _, in := range []querylog.Input{
		{Wd: "alpha", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 0, Enabled: true, DedupeSec: 120},
		{Wd: "beta", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 1, Enabled: true, DedupeSec: 120},
		{Wd: "gamma", Modules: []string{"art"}, Lang: "en", UserID: 2, Enabled: true, DedupeSec: 120},
	} {
		if err := rec.Record(context.Background(), in); err != nil {
			t.Fatalf("Record(%q): %v", in.Wd, err)
		}
	}

	hot := &fakeHotCache{}
	refresher := querylog.NewRefresher(&flushServiceAdapter{db: db, buf: buf}, hot)
	api := NewSearchLogApi(nil, refresher, fixedActor{set: refreshSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPost, "/admin/search-logs/refresh-hot")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Locked bool `json:"locked"`
		Rows   int  `json:"rows"`
	}
	decodeData(t, env, &data)
	if !data.Locked || data.Rows != 3 {
		t.Fatalf("refresh result = %+v, want locked=true rows=3", data)
	}
	if !hot.called {
		t.Fatal("hot cache not invalidated after refresh")
	}

	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM search_query_log").Scan(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 3 {
		t.Fatalf("rows flushed = %d, want 3", n)
	}
}

// testRefreshServiceError proves a refresh failure maps to 500 internal_error
// without leaking the underlying error text.
func testRefreshServiceError(t *testing.T) {
	flusher := &fakeFlusher{err: errors.New("valkey unreachable")}
	refresher := querylog.NewRefresher(flusher, &fakeHotCache{})
	api := NewSearchLogApi(nil, refresher, fixedActor{set: refreshSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPost, "/admin/search-logs/refresh-hot")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "internal_error") {
		t.Fatalf("data = %s, want internal_error", env.Data)
	}
	if strings.Contains(w.Body.String(), "valkey unreachable") {
		t.Fatalf("internal detail leaked: %s", w.Body.String())
	}
}

// testNoToken401 drives an endpoint with a failing actor resolver (the 401
// path) and asserts 401 unauthorized without touching the service.
func testNoToken401(t *testing.T, method, path string) {
	api := NewSearchLogApi(&spyLogs{}, querylog.NewRefresher(&fakeFlusher{}, &fakeHotCache{}), fixedActor{err: errors.New("expired")})
	r := newRouter(api)
	w := do(t, r, method, path)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("%s %s status = %d, want 401", method, path, w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "unauthorized") {
		t.Fatalf("data = %s, want unauthorized", env.Data)
	}
}

// testNoPermission403 drives an endpoint with an actor lacking the required
// point and asserts 403 forbidden without touching the service.
func testNoPermission403(t *testing.T, method, path string) {
	api := NewSearchLogApi(&spyLogs{}, querylog.NewRefresher(&fakeFlusher{}, &fakeHotCache{}), fixedActor{set: permissions.NewSet()})
	r := newRouter(api)
	w := do(t, r, method, path)
	if w.Code != http.StatusForbidden {
		t.Fatalf("%s %s status = %d, want 403", method, path, w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "forbidden") {
		t.Fatalf("data = %s, want forbidden", env.Data)
	}
}

// ——— 权限分离 / 错误路径 ———

// TestSearchLogPermissionSeparation pins the two coarse permission points:
// search_log.read authorizes the list and nothing else; search_log.refresh
// authorizes the refresh and nothing else; the wildcard super-admin authorizes
// both.
func TestSearchLogPermissionSeparation(t *testing.T) {
	empty := permissions.NewSet()
	wildcard := permissions.NewSet(permissions.Wildcard)

	cases := []struct {
		name string
		path string
		meth string
		set  *permissions.Set
		want int
	}{
		{"read_allows_list", "/admin/search-logs", http.MethodGet, readSet(), http.StatusOK},
		{"read_denies_refresh", "/admin/search-logs/refresh-hot", http.MethodPost, readSet(), http.StatusForbidden},
		{"refresh_allows_refresh", "/admin/search-logs/refresh-hot", http.MethodPost, refreshSet(), http.StatusOK},
		{"refresh_denies_list", "/admin/search-logs", http.MethodGet, refreshSet(), http.StatusForbidden},
		{"empty_denies_list", "/admin/search-logs", http.MethodGet, empty, http.StatusForbidden},
		{"empty_denies_refresh", "/admin/search-logs/refresh-hot", http.MethodPost, empty, http.StatusForbidden},
		{"wildcard_allows_list", "/admin/search-logs", http.MethodGet, wildcard, http.StatusOK},
		{"wildcard_allows_refresh", "/admin/search-logs/refresh-hot", http.MethodPost, wildcard, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := NewSearchLogApi(&spyLogs{}, querylog.NewRefresher(&fakeFlusher{res: bufferflush.FlushResult{Locked: true}}, &fakeHotCache{}), fixedActor{set: tc.set})
			r := newRouter(api)
			w := do(t, r, tc.meth, tc.path)
			if w.Code != tc.want {
				t.Fatalf("%s %s status = %d, want %d (body %s)", tc.meth, tc.path, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// TestSearchLogListServiceErrorMapsInternalError proves a list service failure
// maps to 500 internal_error without leaking the underlying error text.
func TestSearchLogListServiceErrorMapsInternalError(t *testing.T) {
	api := NewSearchLogApi(&spyLogs{err: errors.New("db down")}, nil, fixedActor{set: readSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/search-logs")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "internal_error") {
		t.Fatalf("data = %s, want internal_error", env.Data)
	}
	if strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("internal detail leaked: %s", w.Body.String())
	}
}

// TestSearchLogNilDependencyFailsClosed proves a mis-wired adapter (nil service
// / nil refresher) fails closed with 500 rather than a silent success.
func TestSearchLogNilDependencyFailsClosed(t *testing.T) {
	api := NewSearchLogApi(nil, nil, fixedActor{set: readRefreshSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/search-logs")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("list with nil service status = %d, want 500", w.Code)
	}
	w = do(t, r, http.MethodPost, "/admin/search-logs/refresh-hot")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("refresh with nil refresher status = %d, want 500", w.Code)
	}
}

// TestSearchLogNilActorDenies proves a nil actor resolver denies by default (403).
func TestSearchLogNilActorDenies(t *testing.T) {
	api := NewSearchLogApi(&spyLogs{}, querylog.NewRefresher(&fakeFlusher{}, &fakeHotCache{}), nil)
	r := newRouter(api)
	for _, req := range [][2]string{{http.MethodGet, "/admin/search-logs"}, {http.MethodPost, "/admin/search-logs/refresh-hot"}} {
		w := do(t, r, req[0], req[1])
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s status = %d, want 403", req[0], req[1], w.Code)
		}
	}
}
