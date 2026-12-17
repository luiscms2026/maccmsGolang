// Package contract1104 is the Q1104 cross-package contract regression for the
// D04 search domain: 搜索二级缓存、开关与查询日志联测 (search `vod_search`
// second-level cache, the `search.enabled`/`search.verify` switch, and the
// `search_query_log` query log) across the package boundary. It composes the
// REAL pieces exactly as an integrator would mount `GET /api/search`:
//
//	public.Api (HTTP adapter) → searchsvc.SearchService (three-tier pipeline)
//	→ guard.Guard (enabled/verify/rate gate) → l2cache.Service +
//	l2cache.GormStore (REAL `vod_search` adapter over SQLite) →
//	singleflight.Flight → rebuild.Service (SQLite-backed seven-table provider),
//
// all over ONE shared isolated SQLite database, driven through real HTTP
// requests.
//
// Scope audit (why these tests and not others):
//
//   - 二级缓存 (l2cache.GormStore) was previously proven only in isolation: the
//     l2cache package's store_test.go drives the GORM adapter directly, and the
//     service package's service_test.go drives SearchService with an in-memory
//     l2 Store. No test ever composed the REAL GormStore with the REAL
//     SearchService over a real table — nobody proved that a cold `GET /api/search`
//     writes the `vod_search` row (hit_count=1), that a second search hits it
//     (hit_count=2, no new seven-table UNION), that an expired row rebuilds, and
//     that clearExpiredCache physically deletes it. This package is that first
//     closed loop, plus the stale-cache delist counter-example.
//   - 开关 (guard) was proven at the guard unit level (guard/d04_test.go) and
//     mapped at the HTTP level only through a FAKE search service
//     (public_test.go testV23562Search). Nobody drove the REAL SearchService +
//     REAL guard through the REAL HTTP adapter to show that `enabled=false`
//     yields 403 search_disabled with no side effect (no UNION, no vod_search
//     write), that `verify=true` without a token yields 403, and that the
//     per-identity rate limit yields 429 + Retry-After. This package fills that.
//   - 查询日志 (querylog) is composed here through its EXPORTED API only
//     (NewRecorder/NewFlusher/Entry/Registry) with a real `search_query_log`
//     SQLite table and the real hot.Service aggregation, proving the exported
//     contracts interoperate. NOT re-modelled as unit assertions: the
//     dedupe-window / disabled / empty-lang / nil-buffer rules are owned by
//     querylog/querylog_test.go and querylog/d04_test.go. The single querylog
//     counter-example below re-asserts the disabled/fail-closed branches only
//     through the REAL Flusher + hot.Service chain (0 rows, empty hot words),
//     never by inspecting the Recorder's internal buffer.
//
// 未接线项 (recorded, not silently claimed — component ≠ whole site):
//
//  1. querylog.Recorder is NOT called from searchsvc.SearchService.Search: the
//     delivered search pipeline does not yet log any query, so the "search 后
//     经 CounterBuffer 异步落库" end-to-end path is still unwired. The slice
//     exists and passes its own tests, but no search writes a log.
//  2. querylog.Flusher is NOT registered in bufferflush.DefaultRegistry (only
//     vod_hits / vod_hits_total / live_hits are); the integrator must merge
//     querylog.Entry() into the shared registry for buffer:flush-all to drain
//     search_query_log.
//  3. The admin endpoint slice EXISTS (api/v1/search/admin.SearchLogApi.RefreshHot
//     already calls querylog.Refresher.RefreshHotWords) but the route mounting
//     (InitSearchLogRouter), the search_log.read/search_log.refresh Casbin
//     points, and the concrete querylog.Refresher injection over the D16
//     bufferflush.Service + hot-words cache are the integrator's serial work.
//
// Everything runs with synthetic data only (isolated SQLite in t.TempDir(),
// pinned fake clock, no network, no real credentials), so the whole suite runs
// under `--network none`.
package contract1104

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/search/public"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/guard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hot"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/querylog"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	searchsvc "github.com/flipped-aurora/gin-vue-admin/server/service/search/service"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/singleflight"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// baseTime is the pinned wall clock for the search pipeline (vod_search
// freshness and the guard rate window), so cache expiry is deterministic.
var baseTime = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

// fakeClock is a manually advanced wall clock (shared by the search service and
// the guard), so TTL expiry and rate-window bucketing are deterministic.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{t: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// ——— SQLite schema (synthetic, mirrors the v11 columns these slices touch) ———

var schemaDDL = []string{
	// vod_search (l2cache store): PK search_key, hit_count/result_count/result_ids,
	// nullable last_hit_at/updated_at — the shape l2cache.GormStore writes.
	`CREATE TABLE vod_search (
		search_key   TEXT PRIMARY KEY,
		word         TEXT NOT NULL DEFAULT '',
		field        TEXT NOT NULL DEFAULT '',
		hit_count    INTEGER NOT NULL DEFAULT 0,
		result_count INTEGER NOT NULL DEFAULT 0,
		result_ids   TEXT,
		last_hit_at  DATETIME,
		updated_at   DATETIME
	)`,
	// search_query_log (querylog flusher): append-only log, no soft delete.
	`CREATE TABLE search_query_log (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id    INTEGER NOT NULL DEFAULT 0,
		mid        INTEGER NOT NULL DEFAULT 0,
		keyword    TEXT NOT NULL DEFAULT '',
		lang       TEXT NOT NULL DEFAULT '',
		created_at DATETIME
	)`,
	// vod (rebuild provider, synthetic single-module content table).
	`CREATE TABLE vod (
		id          INTEGER PRIMARY KEY,
		type_id     INTEGER NOT NULL DEFAULT 1,
		name        TEXT NOT NULL DEFAULT '',
		en          TEXT NOT NULL DEFAULT '',
		sub         TEXT NOT NULL DEFAULT '',
		status      INTEGER NOT NULL DEFAULT 1,
		recycled_at DATETIME,
		updated_at  DATETIME,
		pic         TEXT NOT NULL DEFAULT '',
		pic_thumb   TEXT NOT NULL DEFAULT '',
		remarks     TEXT NOT NULL DEFAULT '',
		score       REAL NOT NULL DEFAULT 0,
		hits        INTEGER NOT NULL DEFAULT 0
	)`,
}

// openDB opens an isolated temp-file SQLite database with the schema.
func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "contract1104.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedVod inserts one synthetic visible/delisted/recycled vod row.
func seedVod(t *testing.T, db *gorm.DB, id int32, name string, status int8, recycledAt *time.Time, updatedAt time.Time) {
	t.Helper()
	var rec any
	if recycledAt != nil {
		rec = *recycledAt
	}
	if err := db.Exec(
		`INSERT INTO vod (id, name, status, recycled_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		id, name, status, rec, updatedAt,
	).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

// ——— rebuild.Provider over the synthetic vod table ———

// sqliteProvider is the in-package bridge between rebuild.Provider and the vod
// table the search pipeline queries. It supports mid=vod only; other modules
// return no rows (the UNION still calls every module, as v11 does). It is the
// adapter the integrator must eventually supply per content table.
type sqliteProvider struct {
	db       *gorm.DB
	searches atomic.Int32
	rows     atomic.Int32
}

func (p *sqliteProvider) Search(ctx context.Context, mid int8, columns []string, patterns []string) ([]rebuild.Hit, error) {
	p.searches.Add(1)
	if mid != rebuild.MIDVod || len(columns) == 0 || len(patterns) == 0 {
		return nil, nil
	}
	// columns come from rebuild.MatchColumns (fixed name/en/sub), never caller
	// input; patterns are the escaped LIKE patterns from rebuild.LikePattern.
	var conds []string
	var args []any
	for _, pat := range patterns {
		for _, col := range columns {
			conds = append(conds, col+" LIKE ?")
			args = append(args, pat)
		}
	}
	var raw []struct {
		ID         int32
		Status     int8
		RecycledAt *time.Time
		UpdatedAt  time.Time
	}
	where := "(" + joinOr(conds) + ")"
	if err := p.db.WithContext(ctx).Table("vod").
		Select("id, status, recycled_at, updated_at").
		Where(where, args...).
		Scan(&raw).Error; err != nil {
		return nil, err
	}
	hits := make([]rebuild.Hit, 0, len(raw))
	for _, r := range raw {
		hits = append(hits, rebuild.Hit{Mid: mid, ID: r.ID, Status: r.Status, RecycledAt: r.RecycledAt, UpdatedAt: r.UpdatedAt})
	}
	return hits, nil
}

func (p *sqliteProvider) Rows(ctx context.Context, mid int8, ids []int32) ([]rebuild.Row, error) {
	p.rows.Add(1)
	if mid != rebuild.MIDVod || len(ids) == 0 {
		return nil, nil
	}
	var raw []struct {
		ID         int32
		TypeID     int16
		Name       string
		Pic        string
		PicThumb   string
		Remarks    string
		Score      float64
		Hits       int32
		UpdatedAt  time.Time
		Status     int8
		RecycledAt *time.Time
	}
	if err := p.db.WithContext(ctx).Table("vod").
		Select("id, type_id, name, pic, pic_thumb, remarks, score, hits, updated_at, status, recycled_at").
		Where("id IN ?", ids).
		Scan(&raw).Error; err != nil {
		return nil, err
	}
	out := make([]rebuild.Row, 0, len(raw))
	for _, r := range raw {
		out = append(out, rebuild.Row{
			Mid:        mid,
			ID:         r.ID,
			TypeID:     r.TypeID,
			Name:       r.Name,
			Pic:        r.Pic,
			PicThumb:   r.PicThumb,
			Remarks:    r.Remarks,
			Score:      r.Score,
			Hits:       r.Hits,
			UpdatedAt:  r.UpdatedAt,
			Status:     r.Status,
			RecycledAt: r.RecycledAt,
		})
	}
	return out, nil
}

func (p *sqliteProvider) searchCount() int32 { return p.searches.Load() }

func joinOr(conds []string) string {
	out := ""
	for i, c := range conds {
		if i > 0 {
			out += " OR "
		}
		out += c
	}
	return out
}

// ——— guard.Store (in-memory rateLua semantics) ———

type rateEntry struct {
	val    string
	expiry time.Time
}

// memRateStore reproduces rateLua's SET NX EX / TTL / INCR / EXPIRE semantics
// over a fake clock, so the REAL guard's rate-limit gate runs without Valkey.
type memRateStore struct {
	mu    sync.Mutex
	clock *fakeClock
	keys  map[string]rateEntry
}

func newMemRateStore(clock *fakeClock) *memRateStore {
	return &memRateStore{clock: clock, keys: map[string]rateEntry{}}
}

func (s *memRateStore) Eval(_ context.Context, _ string, keys []string, args ...any) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	dedupe := asInt(args[0])
	window := time.Duration(asInt(args[1])) * time.Second
	limit := asInt(args[2])

	dedupeKey, rateKey := keys[0], keys[1]
	if dedupe > 0 && dedupeKey != "" {
		if !s.setNX(dedupeKey, "1", time.Duration(dedupe)*time.Second) {
			return []int64{1, s.ttl(dedupeKey)}, nil
		}
	}
	if rateKey != "" {
		n := s.incr(rateKey)
		if n == 1 {
			s.expire(rateKey, window)
		}
		if n > limit {
			return []int64{2, s.ttl(rateKey)}, nil
		}
	}
	return []int64{0, 0}, nil
}

func (s *memRateStore) live(key string) (rateEntry, bool) {
	e, ok := s.keys[key]
	if !ok {
		return rateEntry{}, false
	}
	if !e.expiry.IsZero() && !s.clock.Now().Before(e.expiry) {
		delete(s.keys, key)
		return rateEntry{}, false
	}
	return e, true
}

func (s *memRateStore) setNX(key, val string, ttl time.Duration) bool {
	if _, ok := s.live(key); ok {
		return false
	}
	s.keys[key] = rateEntry{val: val, expiry: s.clock.Now().Add(ttl)}
	return true
}

func (s *memRateStore) incr(key string) int {
	e, ok := s.live(key)
	if !ok {
		s.keys[key] = rateEntry{val: "1"}
		return 1
	}
	n := asInt(e.val) + 1
	e.val = strconv.Itoa(n)
	s.keys[key] = e
	return n
}

func (s *memRateStore) expire(key string, d time.Duration) {
	e, ok := s.live(key)
	if !ok {
		return
	}
	e.expiry = s.clock.Now().Add(d)
	s.keys[key] = e
}

// ttl returns the remaining seconds of key's expiry under the FAKE clock (not
// wall time), so Retry-After is deterministic and reflects the real remaining
// window instead of being clamped to 1 by time.Until against a real clock that
// is far past the pinned base time.
func (s *memRateStore) ttl(key string) int64 {
	e, ok := s.live(key)
	if !ok {
		return 1
	}
	ttl := int64(e.expiry.Sub(s.clock.Now()) / time.Second)
	if ttl < 1 {
		ttl = 1
	}
	return ttl
}

func asInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	default:
		return 0
	}
}

// memVerify is an in-memory guard.VerifyChecker: only listed tokens are valid.
type memVerify struct {
	valid map[string]bool
}

func (v *memVerify) Valid(_ context.Context, token string) bool { return v.valid[token] }

// ——— singleflight.Store (in-memory) ———

// memFlightStore is a concurrency-safe in-memory singleflight.Store; only the
// storage is in-memory — the lock/flight logic is the REAL singleflight.Flight.
type memFlightStore struct {
	mu   sync.Mutex
	keys map[string]string
}

func newMemFlightStore() *memFlightStore { return &memFlightStore{keys: map[string]string{}} }

func (s *memFlightStore) SetNX(_ context.Context, key, value string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.keys[key]; ok {
		return false, nil
	}
	s.keys[key] = value
	return true, nil
}

func (s *memFlightStore) Set(_ context.Context, key, value string, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[key] = value
	return nil
}

func (s *memFlightStore) Get(_ context.Context, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.keys[key]
	return v, ok, nil
}

func (s *memFlightStore) Exists(_ context.Context, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.keys[key]
	return ok, nil
}

func (s *memFlightStore) Type(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.keys[key]; ok {
		return "string", nil
	}
	return "none", nil
}

func (s *memFlightStore) CompareAndDelete(_ context.Context, key, expected string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.keys[key]; ok && v == expected {
		delete(s.keys, key)
		return true, nil
	}
	return false, nil
}

func (s *memFlightStore) Del(_ context.Context, keys ...string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, k := range keys {
		if _, ok := s.keys[k]; ok {
			delete(s.keys, k)
			n++
		}
	}
	return n, nil
}

// ——— fixture: the real HTTP → SearchService → guard/l2cache/rebuild pipeline ———

type fixture struct {
	db        *gorm.DB
	clock     *fakeClock
	router    *gin.Engine
	provider  *sqliteProvider
	guardCfg  guard.Config
	verify    *memVerify
	rateStore *memRateStore
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := openDB(t)
	clock := newFakeClock(baseTime)
	provider := &sqliteProvider{db: db}
	f := &fixture{
		db:        db,
		clock:     clock,
		provider:  provider,
		guardCfg:  guard.Config{Enabled: true, RateMax: 0, RateWindowSec: 60, DedupeSec: 0},
		verify:    &memVerify{valid: map[string]bool{}},
		rateStore: newMemRateStore(clock),
	}

	g := guard.New(func() guard.Config { return f.guardCfg }, f.verify, f.rateStore, guard.WithClock(clock.Now))
	l2 := l2cache.New(l2cache.NewGormStore(db))
	flight := singleflight.NewFlight(newMemFlightStore())
	svc := searchsvc.New(searchsvc.Deps{
		Guard:   g,
		Gateway: nil, // Meili not wired: the MySQL fallback path is under test.
		L2:      l2,
		Rebuild: rebuild.New(provider),
		Flight:  flight,
		Cache:   nil, // response cache disabled so the vod_search second-level cache is the only cache under test.
		Config: func() searchsvc.Config {
			return searchsvc.Config{CacheMinutes: 10, L2CacheEnabled: true}
		},
	}, searchsvc.WithClock(clock.Now))

	gin.SetMode(gin.TestMode)
	r := gin.New()
	public.InitPublicRouter(r.Group("/api"), public.NewApi(public.Deps{Search: svc}))
	f.router = r
	return f
}

// ——— HTTP helpers ———

func doSearch(t *testing.T, f *fixture, path string) *httptest.ResponseRecorder {
	return doSearchToken(t, f, path, "")
}

func doSearchToken(t *testing.T, f *fixture, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("X-Verify-Token", token)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

type pubEnvelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	TraceID string          `json:"trace_id"`
}

type searchData struct {
	Items []struct {
		ID     int32  `json:"id"`
		Module string `json:"module"`
		Name   string `json:"name"`
	} `json:"items"`
	Pagination struct {
		Page       int `json:"page"`
		PerPage    int `json:"per_page"`
		Total      int `json:"total"`
		TotalPages int `json:"total_pages"`
	} `json:"pagination"`
}

func decodePub(t *testing.T, w *httptest.ResponseRecorder) pubEnvelope {
	t.Helper()
	var env pubEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return env
}

func decodeSearch(t *testing.T, w *httptest.ResponseRecorder) searchData {
	t.Helper()
	env := decodePub(t, w)
	var data searchData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode search data %q: %v", env.Data, err)
	}
	return data
}

func assertError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	env := decodePub(t, w)
	if env.Status != "error" || env.Error != code {
		t.Fatalf("envelope = %+v, want status=error error=%s", env, code)
	}
}

// vodSearchRow is the raw projection of one vod_search row for assertions.
type vodSearchRow struct {
	SearchKey   string
	Word        string
	HitCount    int64
	ResultCount int
	ResultIDs   string
	UpdatedAt   *time.Time
}

func readVodSearch(t *testing.T, db *gorm.DB, key string) vodSearchRow {
	t.Helper()
	var r vodSearchRow
	if err := db.Raw(
		`SELECT search_key, word, hit_count, result_count, result_ids, updated_at FROM vod_search WHERE search_key = ?`, key,
	).Scan(&r).Error; err != nil {
		t.Fatalf("read vod_search: %v", err)
	}
	return r
}

func countVodSearch(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT COUNT(*) FROM vod_search`).Scan(&n).Error; err != nil {
		t.Fatalf("count vod_search: %v", err)
	}
	return n
}

func l2Key(wd string) string { return l2cache.Key(wd, l2cache.ProfileNative, "") }

// oneUnion is the number of module Search calls one seven-table UNION issues
// (rebuild.QueryOrderedIDs iterates rebuild.Modules).
var oneUnion = int32(len(rebuild.Modules))

// ——— 验收入口 ———

// TestD04 is the D04 domain entry for this contract (the same convention as
// integration/contract1001 TestD01 and contract1003 TestD17): it runs the three
// acceptance slices this package owns — the switch gate, the vod_search
// second-level cache, and the query log — through the REAL composed pipeline.
func TestD04(t *testing.T) {
	t.Run("switch", func(t *testing.T) {
		t.Run("disabled_403_no_side_effect", testSwitchDisabledNoSideEffect)
		t.Run("verify_on_without_token_403", testSwitchVerifyWithoutToken)
		t.Run("verify_on_with_valid_token_200", testSwitchVerifyValidToken)
		t.Run("rate_limit_429_retry_after", testSwitchRateLimit429)
	})
	t.Run("l2cache", func(t *testing.T) {
		t.Run("cold_search_writes_vod_search_row", testL2ColdSearchWritesRow)
		t.Run("second_search_hits_and_increments_without_union", testL2HitIncrementsNoUnion)
		t.Run("expiry_rebuilds_union", testL2ExpiryRebuilds)
		t.Run("clear_expired_physically_deletes", testL2ClearExpiredDeletes)
		t.Run("delisted_from_stale_cache_never_returns", testL2DelistedFromStaleCache)
	})
	t.Run("querylog", func(t *testing.T) {
		t.Run("recorder_flusher_hot_chain", testQueryLogRecorderFlusherHot)
		t.Run("disabled_and_fail_closed_counter_examples", testQueryLogDisabledAndFailClosedCounterExamples)
	})
}

// ——— switch ———

func testSwitchDisabledNoSideEffect(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, "hero", 1, nil, baseTime)

	f.guardCfg.Enabled = false
	w := doSearch(t, f, "/api/search?wd=hero&module=vod")
	assertError(t, w, http.StatusForbidden, "search_disabled")

	// 无副作用：开关在 guard 第一步就拒绝，未执行 UNION，也未写 vod_search。
	if got := f.provider.searchCount(); got != 0 {
		t.Fatalf("UNION calls = %d, want 0 (disabled search must not query)", got)
	}
	if got := countVodSearch(t, f.db); got != 0 {
		t.Fatalf("vod_search rows = %d, want 0 (disabled search must not write the cache)", got)
	}
}

func testSwitchVerifyWithoutToken(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, "hero", 1, nil, baseTime)

	f.guardCfg.Verify = true
	w := doSearch(t, f, "/api/search?wd=hero&module=vod")
	assertError(t, w, http.StatusForbidden, "search_verification_required")

	if got := f.provider.searchCount(); got != 0 {
		t.Fatalf("UNION calls = %d, want 0 (unverified search must not query)", got)
	}
	if got := countVodSearch(t, f.db); got != 0 {
		t.Fatalf("vod_search rows = %d, want 0 (unverified search must not write the cache)", got)
	}
}

func testSwitchVerifyValidToken(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, "hero", 1, nil, baseTime)

	f.guardCfg.Verify = true
	f.verify.valid["good-token"] = true

	w := doSearchToken(t, f, "/api/search?wd=hero&module=vod", "good-token")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	data := decodeSearch(t, w)
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].Name != "hero" {
		t.Fatalf("data = %+v, want total=1 items=[hero]", data)
	}
}

func testSwitchRateLimit429(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, "hero", 1, nil, baseTime)

	f.guardCfg.RateMax = 2
	f.guardCfg.RateWindowSec = 60

	for i := 0; i < 2; i++ {
		w := doSearch(t, f, "/api/search?wd=hero&module=vod&page="+strconv.Itoa(i+1))
		if w.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200 (body %s)", i+1, w.Code, w.Body.String())
		}
	}

	w := doSearch(t, f, "/api/search?wd=hero&module=vod&page=3")
	assertError(t, w, http.StatusTooManyRequests, "too_many_requests")
	ra := w.Header().Get("Retry-After")
	if ra == "" {
		t.Fatal("Retry-After header missing on 429")
	}
	n, err := strconv.Atoi(ra)
	if err != nil {
		t.Fatalf("Retry-After = %q, want an integer", ra)
	}
	// Under the fake clock the Retry-After must be the remaining rate window
	// (in [1, 60]s), not clamped to 1 by a wall clock far past the base time.
	if n < 1 || n > 60 {
		t.Fatalf("Retry-After = %d, want in [1,60] (remaining rate window)", n)
	}
}

// ——— l2cache ———

func testL2ColdSearchWritesRow(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, "hero", 1, nil, baseTime)
	seedVod(t, f.db, 2, "hero-two", 1, nil, baseTime)

	w := doSearch(t, f, "/api/search?wd=hero&module=vod")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	data := decodeSearch(t, w)
	if data.Pagination.Total != 2 || len(data.Items) != 2 {
		t.Fatalf("data = %+v, want total=2 items=2", data)
	}

	row := readVodSearch(t, f.db, l2Key("hero"))
	if row.HitCount != 1 {
		t.Fatalf("hit_count = %d, want 1 (cold search inserts hit_count=1)", row.HitCount)
	}
	if row.ResultCount != 2 {
		t.Fatalf("result_count = %d, want 2", row.ResultCount)
	}
	var ids []struct {
		Mid int8  `json:"mid"`
		ID  int32 `json:"id"`
	}
	if err := json.Unmarshal([]byte(row.ResultIDs), &ids); err != nil {
		t.Fatalf("result_ids %q is not valid JSON: %v", row.ResultIDs, err)
	}
	if len(ids) != 2 {
		t.Fatalf("result_ids = %q, want two {mid,id} entries", row.ResultIDs)
	}
	seen := map[int32]bool{}
	for _, id := range ids {
		if id.Mid != rebuild.MIDVod {
			t.Fatalf("result_ids mid = %d, want vod(1)", id.Mid)
		}
		seen[id.ID] = true
	}
	if !seen[1] || !seen[2] {
		t.Fatalf("result_ids = %q, want ids {1,2}", row.ResultIDs)
	}
}

func testL2HitIncrementsNoUnion(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, "hero", 1, nil, baseTime)

	if w := doSearch(t, f, "/api/search?wd=hero&module=vod&page=1"); w.Code != http.StatusOK {
		t.Fatalf("cold search: status = %d (body %s)", w.Code, w.Body.String())
	}
	callsAfterCold := f.provider.searchCount()
	if callsAfterCold != oneUnion {
		t.Fatalf("UNION calls after cold search = %d, want %d", callsAfterCold, oneUnion)
	}

	// A different page bypasses the (disabled) response cache and must hit the
	// vod_search row instead of re-running the UNION.
	if w := doSearch(t, f, "/api/search?wd=hero&module=vod&page=2"); w.Code != http.StatusOK {
		t.Fatalf("second search: status = %d (body %s)", w.Code, w.Body.String())
	}
	if got := f.provider.searchCount(); got != callsAfterCold {
		t.Fatalf("UNION calls after l2 hit = %d, want still %d (no new UNION)", got, callsAfterCold)
	}

	row := readVodSearch(t, f.db, l2Key("hero"))
	if row.HitCount != 2 {
		t.Fatalf("hit_count = %d, want 2 (second hit increments in place)", row.HitCount)
	}
}

func testL2ExpiryRebuilds(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, "hero", 1, nil, baseTime)

	doSearch(t, f, "/api/search?wd=hero&module=vod&page=1")
	callsAfterCold := f.provider.searchCount()

	// Still fresh: a second search hits vod_search, no new UNION.
	doSearch(t, f, "/api/search?wd=hero&module=vod&page=2")
	if got := f.provider.searchCount(); got != callsAfterCold {
		t.Fatalf("UNION calls before expiry = %d, want %d", got, callsAfterCold)
	}

	// Advance past cache_minutes (10): the row is stale, the next search rebuilds.
	f.clock.Advance(11 * time.Minute)
	doSearch(t, f, "/api/search?wd=hero&module=vod&page=3")
	if got := f.provider.searchCount(); got != callsAfterCold+oneUnion {
		t.Fatalf("UNION calls after expiry = %d, want %d (one rebuild)", got, callsAfterCold+oneUnion)
	}
}

func testL2ClearExpiredDeletes(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, "hero", 1, nil, baseTime)
	seedVod(t, f.db, 2, "matrix", 1, nil, baseTime)

	doSearch(t, f, "/api/search?wd=hero&module=vod")
	doSearch(t, f, "/api/search?wd=matrix&module=vod")
	if got := countVodSearch(t, f.db); got != 2 {
		t.Fatalf("vod_search rows = %d, want 2", got)
	}

	// Age one row beyond the window by advancing the clock, then run the
	// integrator's clearExpiredCache through the REAL GormStore adapter.
	f.clock.Advance(11 * time.Minute)
	l2 := l2cache.New(l2cache.NewGormStore(f.db))
	n, err := l2.ClearExpired(context.Background(), 10, f.clock.Now())
	if err != nil {
		t.Fatalf("ClearExpired: %v", err)
	}
	if n != 2 {
		t.Fatalf("ClearExpired deleted %d, want 2 (both rows aged past the window)", n)
	}
	if got := countVodSearch(t, f.db); got != 0 {
		t.Fatalf("vod_search rows after clear = %d, want 0 (physical delete)", got)
	}
}

func testL2DelistedFromStaleCache(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, "hero", 1, nil, baseTime)
	seedVod(t, f.db, 2, "hero-two", 1, nil, baseTime)

	// Cold search writes vod_search with both ids.
	if w := doSearch(t, f, "/api/search?wd=hero&module=vod&page=1"); w.Code != http.StatusOK {
		t.Fatalf("cold search: status = %d (body %s)", w.Code, w.Body.String())
	}
	callsAfterCold := f.provider.searchCount()

	// Delist id=2 AFTER the cache was written: the vod_search row is now stale.
	if err := f.db.Exec(`UPDATE vod SET status = 0 WHERE id = 2`).Error; err != nil {
		t.Fatalf("delist id=2: %v", err)
	}

	// The stale cache still lists {1,2}; the second-chance visibility check
	// (rebuild.FetchRowsForPage) must drop the delisted row.
	w := doSearch(t, f, "/api/search?wd=hero&module=vod&page=1")
	if w.Code != http.StatusOK {
		t.Fatalf("stale-cache search: status = %d (body %s)", w.Code, w.Body.String())
	}
	if got := f.provider.searchCount(); got != callsAfterCold {
		t.Fatalf("UNION calls = %d, want still %d (this was a vod_search hit, not a rebuild)", got, callsAfterCold)
	}
	data := decodeSearch(t, w)
	if len(data.Items) != 1 || data.Items[0].ID != 1 {
		t.Fatalf("items = %+v, want only id=1 (delisted id=2 must never return from a stale cache)", data.Items)
	}
	for _, it := range data.Items {
		if it.ID == 2 {
			t.Fatalf("delisted row id=2 leaked into results: %+v", data.Items)
		}
	}
}

// ——— querylog ———

type qlogBuffer struct {
	mu     sync.Mutex
	counts map[string]uint32
}

func newQlogBuffer() *qlogBuffer { return &qlogBuffer{counts: map[string]uint32{}} }

func (b *qlogBuffer) Incr(_ context.Context, member string, by uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.counts[member] += by
	return nil
}

func (b *qlogBuffer) rows() map[string]map[string]uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]map[string]uint32, len(b.counts))
	for m, c := range b.counts {
		out[m] = map[string]uint32{querylog.FieldCount: c}
	}
	return out
}

func (b *qlogBuffer) total() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.counts)
}

type qlogSetNX struct {
	mu   sync.Mutex
	keys map[string]time.Time
}

func newQlogSetNX() *qlogSetNX { return &qlogSetNX{keys: map[string]time.Time{}} }

func (s *qlogSetNX) SetNX(_ context.Context, key, _ string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if exp, ok := s.keys[key]; ok && time.Now().Before(exp) {
		return false, nil
	}
	s.keys[key] = time.Now().Add(ttl)
	return true, nil
}

type sqliteHotRepo struct{ db *gorm.DB }

func (r *sqliteHotRepo) LogRows(ctx context.Context, since time.Time) ([]hot.LogRow, error) {
	var raw []struct {
		Keyword   string
		CreatedAt time.Time
	}
	if err := r.db.WithContext(ctx).Table("search_query_log").
		Select("keyword, created_at").
		Where("created_at >= ?", since).
		Scan(&raw).Error; err != nil {
		return nil, err
	}
	out := make([]hot.LogRow, 0, len(raw))
	for _, x := range raw {
		out = append(out, hot.LogRow{Keyword: x.Keyword, CreatedAt: x.CreatedAt})
	}
	return out, nil
}

func (r *sqliteHotRepo) ConfigHotWords(context.Context) ([]string, error) { return nil, nil }

func countLogRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT COUNT(*) FROM search_query_log`).Scan(&n).Error; err != nil {
		t.Fatalf("count search_query_log: %v", err)
	}
	return n
}

// testQueryLogRecorderFlusherHot composes the querylog Recorder → Flusher →
// SQLite search_query_log → hot.Service chain through the EXPORTED contracts
// only, proving the three slices interoperate (the recorder's member encoding
// is what the flusher decodes; the flusher's rows are what hot aggregates).
func testQueryLogRecorderFlusherHot(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()

	buf := newQlogBuffer()
	rec := querylog.NewRecorder(buf, newQlogSetNX())

	// Same (user, mid, wd) twice collapses in the dedupe window; a second
	// keyword and a module=all (mid=0) search record separately.
	rec.Record(ctx, querylog.Input{Wd: "hero", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 0, Enabled: true, DedupeSec: 120})
	rec.Record(ctx, querylog.Input{Wd: "hero", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 0, Enabled: true, DedupeSec: 120})
	rec.Record(ctx, querylog.Input{Wd: "world", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 0, Enabled: true, DedupeSec: 120})
	rec.Record(ctx, querylog.Input{Wd: "allterms", Modules: []string{"vod", "art", "manga", "topic", "actor", "role", "website"}, Lang: "zh-Hans", UserID: 0, Enabled: true, DedupeSec: 120})

	if buf.total() != 3 {
		t.Fatalf("buffered members = %d, want 3 (hero + world + allterms)", buf.total())
	}

	// Drain through the REAL flusher into the real search_query_log table.
	if err := querylog.NewFlusher().UpsertChunk(ctx, db, buf.rows()); err != nil {
		t.Fatalf("UpsertChunk: %v", err)
	}
	if got := countLogRows(t, db); got != 3 {
		t.Fatalf("search_query_log rows = %d, want 3", got)
	}

	// Aggregation through the real hot.Service over the flushed rows.
	hotSvc := hot.New(&sqliteHotRepo{db: db})
	items, err := hotSvc.HotWords(ctx, 10, 30)
	if err != nil {
		t.Fatalf("HotWords: %v", err)
	}
	byKeyword := map[string]int{}
	for _, w := range items {
		byKeyword[w.Keyword] = w.Count
	}
	if byKeyword["hero"] != 1 || byKeyword["world"] != 1 || byKeyword["allterms"] != 1 {
		t.Fatalf("hot counts = %v, want hero=1 world=1 allterms=1", byKeyword)
	}

	// The exported registry entry is D16-buffer compatible.
	entry, err := querylog.Registry().Entry(querylog.BufferName)
	if err != nil {
		t.Fatalf("querylog.Registry().Entry(%s): %v", querylog.BufferName, err)
	}
	if len(entry.Fields) != 1 || entry.Fields[0] != querylog.FieldCount || entry.Flusher.Name() != querylog.BufferName {
		t.Fatalf("entry = %+v, want fields=[count] flusher name=%s", entry, querylog.BufferName)
	}
}

// testQueryLogDisabledAndFailClosedCounterExamples proves the query-log chain's
// failure branches through the SAME cross-package boundary (real Flusher →
// SQLite → real hot.Service), not by re-asserting the Recorder's internal
// rules (those live in querylog/querylog_test.go):
//
//  1. a disabled query (Enabled=false) and an empty-lang query record nothing,
//     so the real Flusher writes 0 rows and the real hot.Service returns no
//     hot words — the config gate's downstream consequence, end to end;
//  2. a nil-buffer Recorder fails closed (returns an error) and still lands no
//     row in search_query_log.
func testQueryLogDisabledAndFailClosedCounterExamples(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()

	// (1) disabled / empty-lang record nothing through the whole chain.
	buf := newQlogBuffer()
	rec := querylog.NewRecorder(buf, newQlogSetNX())
	if err := rec.Record(ctx, querylog.Input{Wd: "hero", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 0, Enabled: false, DedupeSec: 120}); err != nil {
		t.Fatalf("Record(disabled): %v", err)
	}
	if err := rec.Record(ctx, querylog.Input{Wd: "hero", Modules: []string{"vod"}, Lang: "", UserID: 0, Enabled: true, DedupeSec: 120}); err != nil {
		t.Fatalf("Record(empty lang): %v", err)
	}
	// Drain the (empty) buffer through the real Flusher: zero rows, no error.
	if err := querylog.NewFlusher().UpsertChunk(ctx, db, buf.rows()); err != nil {
		t.Fatalf("UpsertChunk(empty): %v", err)
	}
	if got := countLogRows(t, db); got != 0 {
		t.Fatalf("search_query_log rows = %d, want 0 (disabled / empty-lang must record nothing)", got)
	}
	items, err := hot.New(&sqliteHotRepo{db: db}).HotWords(ctx, 10, 30)
	if err != nil {
		t.Fatalf("HotWords: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("hot words = %v, want empty (nothing recorded → no hot words)", items)
	}

	// (2) nil buffer fails closed and lands no row.
	nilRec := querylog.NewRecorder(nil, newQlogSetNX())
	if err := nilRec.Record(ctx, querylog.Input{Wd: "hero", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 0, Enabled: true, DedupeSec: 120}); err == nil {
		t.Fatal("Record with nil buffer = nil error, want a fail-closed error")
	}
	if got := countLogRows(t, db); got != 0 {
		t.Fatalf("search_query_log rows after nil-buffer record = %d, want 0 (fail-closed leaks nothing)", got)
	}
}
