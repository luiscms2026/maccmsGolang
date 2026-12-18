// HTTP adapter tests for POST /api/vods/{id}/hit. They exercise the production
// counter.Service over the production counterstore.GormVisibilityStore /
// GormSnapshotStore against an isolated temp-file SQLite database whose vod
// table is created from a hand-built DDL mirroring the v11 counter/visibility
// column shapes (status, recycled_at, hits, hits_day, hits_week, hits_month,
// hits_at). All data is synthetic and lives in t.TempDir() — no MySQL, Valkey,
// network or real data is involved.
//
// The acceptance surface mirrors domains/02-vod.md G.4 (TestD02/G04): a
// status=1 not-recycled film returns 200 with the four-segment snapshot
// {hits, hits_day, hits_week, hits_month} and a replay counts +2; a status=0
// (or any invisible) film and a recycled film return 404 not_found. The HTTP
// counter-examples (non-numeric id → route-miss 404, storage failure → 500
// internal_error with no leak) are also pinned.
package counter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	svccounter "github.com/flipped-aurora/gin-vue-admin/server/service/vod/counter"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/counterstore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// counterDDL is the minimal synthetic schema for the adapter tests: the
// columns the counter adapters read/write, mirroring the v11 vod migration's
// counter/visibility column shapes. hits_at and recycled_at are nullable
// DATETIME (NULL until first hit / until recycled).
var counterDDL = []string{
	`CREATE TABLE vod (
		id INTEGER PRIMARY KEY,
		status INTEGER NOT NULL DEFAULT 0,
		recycled_at DATETIME,
		hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0,
		hits_week INTEGER NOT NULL DEFAULT 0,
		hits_month INTEGER NOT NULL DEFAULT 0,
		hits_at DATETIME
	)`,
}

// fixture holds the real service + GORM stores plus the mounted gin engine.
type fixture struct {
	db     *gorm.DB
	svc    *svccounter.Service
	buf    *svccounter.MemoryBuffer
	engine *gin.Engine
}

// newFixture builds the production counter.Service over the GORM stores and
// mounts the public hit route under /api.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := "file:" + filepath.Join(t.TempDir(), "counter_api.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, stmt := range counterDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}

	buf := svccounter.NewMemoryBuffer()
	svc := svccounter.New(counterstore.NewGormVisibilityStore(db), counterstore.NewGormSnapshotStore(db), buf)

	api := NewApi(svc)
	r := gin.New()
	InitRouter(r.Group("/api"), api)

	return &fixture{db: db, svc: svc, buf: buf, engine: r}
}

// seedVod inserts one vod row with explicit counter/visibility columns.
func seedVod(t *testing.T, db *gorm.DB, id int64, status int, recycledAt *time.Time, hits, day, week, month uint32, hitsAt *time.Time) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO vod (id, status, recycled_at, hits, hits_day, hits_week, hits_month, hits_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		id, status, recycledAt, hits, day, week, month, hitsAt,
	).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

// doHit posts to /api/vods/{id}/hit and returns the recorder.
func doHit(t *testing.T, r *gin.Engine, id int64) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/vods/"+strconv.FormatInt(id, 10)+"/hit", strings.NewReader(""))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// publicErr decodes the v11 front-end error envelope and returns
// (httpStatus, machineCode).
func publicErr(t *testing.T, w *httptest.ResponseRecorder) (int, string) {
	t.Helper()
	var body struct {
		Status  string `json:"status"`
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode public envelope %q: %v", w.Body.String(), err)
	}
	return w.Code, body.Error
}

// publicData decodes the v11 front-end success envelope's data object into the
// exact HitCounts shape, rejecting any unexpected key.
func publicData(t *testing.T, w *httptest.ResponseRecorder) hitDTO {
	t.Helper()
	var body struct {
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode public body %q: %v", w.Body.String(), err)
	}
	if body.Status != "ok" {
		t.Fatalf("status = %q, want ok (body %s)", body.Status, w.Body.String())
	}
	var dto hitDTO
	if err := json.Unmarshal(body.Data, &dto); err != nil {
		t.Fatalf("decode hit data %q: %v", string(body.Data), err)
	}
	// The HitCounts contract is exactly the four keys; reject extras.
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(body.Data, &keys); err != nil {
		t.Fatalf("decode hit data keys: %v", err)
	}
	for _, want := range []string{"hits", "hits_day", "hits_week", "hits_month"} {
		if _, ok := keys[want]; !ok {
			t.Fatalf("hit data missing key %q (have %v)", want, keys)
		}
	}
	for k := range keys {
		switch k {
		case "hits", "hits_day", "hits_week", "hits_month":
		default:
			t.Fatalf("hit data unexpected key %q", k)
		}
	}
	return dto
}

// TestD02 groups the HTTP adapter acceptance for the D02 domain entry, so
// checkgojson can verify non-empty run/pass events for this slice.
func TestD02(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("hit_visible_returns_200_and_replay_adds_two", testHitVisibleReplay)
		t.Run("hit_invisible_or_recycled_or_missing_returns_404", testHitInvisible404)
	})
	t.Run("route_miss_non_numeric_id_404", testRouteMissNonNumericID404)
	t.Run("storage_failure_500_no_leak", testStorageFailure500NoLeak)
}

// testHitVisibleReplay is the G04 positive half end-to-end over HTTP: a
// visible, never-hit film returns 200 with {1,1,1,1}; a replay returns
// {2,2,2,2} (count +2); and the persisted columns stay untouched until the
// buffer flush (the increment is buffered, not written synchronously).
func testHitVisibleReplay(t *testing.T) {
	f := newFixture(t)
	seedVod(t, f.db, 1, int(publish.StatusApproved), nil, 0, 0, 0, 0, nil)

	w := doHit(t, f.engine, 1)
	if w.Code != http.StatusOK {
		t.Fatalf("first hit = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	first := publicData(t, w)
	if first != (hitDTO{Hits: 1, HitsDay: 1, HitsWeek: 1, HitsMonth: 1}) {
		t.Fatalf("first hit = %+v, want {1,1,1,1}", first)
	}

	w = doHit(t, f.engine, 1)
	if w.Code != http.StatusOK {
		t.Fatalf("second hit = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	second := publicData(t, w)
	if second != (hitDTO{Hits: 2, HitsDay: 2, HitsWeek: 2, HitsMonth: 2}) {
		t.Fatalf("second hit = %+v, want {2,2,2,2} (replay +2)", second)
	}

	// The increment is buffered: the persisted row is still all zeros until a
	// flush (v11 CounterBuffer never writes the business table synchronously).
	var row struct {
		Hits      uint32 `gorm:"column:hits"`
		HitsDay   uint32 `gorm:"column:hits_day"`
		HitsWeek  uint32 `gorm:"column:hits_week"`
		HitsMonth uint32 `gorm:"column:hits_month"`
	}
	if err := f.db.Table("vod").Select("hits", "hits_day", "hits_week", "hits_month").Where("id = ?", 1).Take(&row).Error; err != nil {
		t.Fatalf("read vod 1: %v", err)
	}
	if row.Hits != 0 || row.HitsDay != 0 || row.HitsWeek != 0 || row.HitsMonth != 0 {
		t.Fatalf("persisted counters before flush = %+v, want all zero (buffered)", row)
	}
}

// testHitInvisible404 is the G04 negative half end-to-end over HTTP: status=0
// (pending), each other non-approved status, a recycled status=1 film, and a
// missing id all return 404 not_found with no buffered increment.
func testHitInvisible404(t *testing.T) {
	f := newFixture(t)
	recycled := time.Now().Add(-time.Hour)

	// status=0 (待审) and status=2/3/4 (驳回/草稿/定时) → 404.
	statuses := []int{
		int(publish.StatusPending),
		int(publish.StatusRejected),
		int(publish.StatusDraft),
		int(publish.StatusScheduled),
	}
	for i, status := range statuses {
		id := int64(10 + i)
		seedVod(t, f.db, id, status, nil, 0, 0, 0, 0, nil)
		w := doHit(t, f.engine, id)
		if code, machine := publicErr(t, w); code != http.StatusNotFound || machine != "not_found" {
			t.Fatalf("status=%d hit = (%d, %q), want (404, not_found)", status, code, machine)
		}
	}

	// recycled status=1 film → 404.
	seedVod(t, f.db, 20, int(publish.StatusApproved), &recycled, 0, 0, 0, 0, nil)
	w := doHit(t, f.engine, 20)
	if code, machine := publicErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("recycled hit = (%d, %q), want (404, not_found)", code, machine)
	}

	// missing id → 404.
	w = doHit(t, f.engine, 999999)
	if code, machine := publicErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("missing hit = (%d, %q), want (404, not_found)", code, machine)
	}

	// None of the rejected hits may leave a buffered increment (v11 throws
	// before incr): the vod_hits buffer must still be empty.
	pending, err := f.buf.Drain(context.Background(), svccounter.NameHits)
	if err != nil {
		t.Fatalf("drain buffer: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("rejected hits left buffered increments = %+v, want none", pending)
	}
}

// testRouteMissNonNumericID404 pins the route-miss counter-example: the v11
// route pattern is \d+, so a non-digit id never matches the route and is 404
// not_found (distinct from a 422 validation failure).
func testRouteMissNonNumericID404(t *testing.T) {
	f := newFixture(t)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(f.svc))

	req := httptest.NewRequest(http.MethodPost, "/api/vods/abc/hit", strings.NewReader(""))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if code, machine := publicErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("non-numeric id hit = (%d, %q), want (404, not_found)", code, machine)
	}
}

// failingHitCounter returns a fixed error from Hit, emulating a storage failure
// (a real Valkey/DB outage surfacing from the service).
type failingHitCounter struct{ err error }

func (f failingHitCounter) Hit(context.Context, int64) (svccounter.Counts, error) {
	return svccounter.Counts{}, f.err
}

// testStorageFailure500NoLeak is the fault-injection counter-example: a service
// error that is not ErrNotFound maps to 500 internal_error, and the underlying
// error text is never echoed into the response.
func testStorageFailure500NoLeak(t *testing.T) {
	secret := "sql: connection refused 10.1.2.3:3306"
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(failingHitCounter{err: errors.New(secret)}))

	req := httptest.NewRequest(http.MethodPost, "/api/vods/1/hit", strings.NewReader(""))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if code, machine := publicErr(t, w); code != http.StatusInternalServerError || machine != "internal_error" {
		t.Fatalf("storage failure hit = (%d, %q), want (500, internal_error)", code, machine)
	}
	if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "10.1.2.3") {
		t.Fatalf("response leaked internal error text: %s", w.Body.String())
	}
}
