package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/batchapply"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/query"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/replaceflag"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// categoryRow is the minimal `type` row the entity write path reads (id/mid/
// pid); the full type DDL belongs to D03/catalog. It backs the AutoMigrate of a
// local `type` table so creates with a valid type_id work on SQLite.
type categoryRow struct {
	ID  uint16 `gorm:"column:id;primaryKey"`
	Mid uint8  `gorm:"column:mid"`
	Pid uint16 `gorm:"column:pid"`
}

func (categoryRow) TableName() string { return "type" }

// newTestDB opens a temp-file SQLite database whose schema mirrors the v11 vod
// tables (the entity models + a reduced `type` table). All data is synthetic.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "vod_admin.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		&entity.Vod{}, &entity.VodI18n{}, &entity.VodPerson{},
		&entity.VodPlaySource{}, &entity.VodPlayURL{},
		&entity.VodDownSource{}, &entity.VodDownURL{},
		&entity.VodPlot{},
		&categoryRow{},
	); err != nil {
		t.Fatalf("automigrate tables: %v", err)
	}
	return db
}

func seedType(t *testing.T, db *gorm.DB, id uint16, mid, pid uint8) {
	t.Helper()
	if err := db.Create(&categoryRow{ID: id, Mid: mid, Pid: uint16(pid)}).Error; err != nil {
		t.Fatalf("seed type %d: %v", id, err)
	}
}

func seedVod(t *testing.T, db *gorm.DB, id uint32, name string, recycledAt *time.Time) {
	t.Helper()
	if err := db.Create(&entity.Vod{ID: id, TypeID: 1, Name: name, RecycledAt: recycledAt}).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

func countVod(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&entity.Vod{}).Count(&n).Error; err != nil {
		t.Fatalf("count vod: %v", err)
	}
	return n
}

// staticActor is a synthetic ActorResolver returning a fixed permission set.
type staticActor struct {
	id  uint
	set *permissions.Set
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, nil
}

func wildcard() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

// fixture wires the real GORM-backed write/batch/flag services plus the
// MemoryStore-backed read/dedupe services (their GORM adapters do not exist
// yet), then the adapter and a test router.
type fixture struct {
	db  *gorm.DB
	api *VodAdminApi
	eng *gin.Engine
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := newTestDB(t)
	seedType(t, db, 1, 1, 0)

	writer := entity.New(db, entity.PostCommit{})
	batchSvc := batchapply.New(db)
	reader := query.New(query.NewMemoryStore())
	flagSvc := replaceflag.New(db, replaceflag.PostCommit{})
	dedupeSvc := dedupe.New(dedupe.NewMemoryStore())

	api := NewVodAdminApi(writer, batchSvc, reader, flagSvc, dedupeSvc, staticActor{id: 1, set: wildcard()})
	gin.SetMode(gin.TestMode)
	eng := gin.New()
	InitAdminVodRouter(eng.Group("/admin"), api)
	return &fixture{db: db, api: api, eng: eng}
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doRequest(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

func dataString(env envelope, key string) string {
	s, _ := env.Data[key].(string)
	return s
}

// TestD02 is the D02 domain entry for the admin film HTTP slice, grouping the
// acceptance under stable sub-test names so `go test -run '^TestD02$'` selects
// them instead of silently matching zero tests.
func TestD02(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("scheduled_without_published_at_rejected_and_no_new_row", testD02G01Rejected)
		t.Run("scheduled_with_future_published_at_succeeds_and_retains_status", testD02G01Succeeds)
	})
	t.Run("G02", func(t *testing.T) {
		t.Run("delete_mixed_recycle_rejected_whole_batch", testD02G02MixedRecycle)
	})
	t.Run("G06", func(t *testing.T) {
		t.Run("batch_recycle_plus_set_conflict", testD02G06BatchConflict)
		t.Run("replace_flag_old_equals_new_rejected", testD02G06ReplaceFlagSame)
		t.Run("replace_flag_replaces_old_with_new", testD02G06ReplaceFlagPositive)
	})
}

// testD02G01Rejected is domains/02-vod.md G01 positive: POST /admin/vods with a
// valid type_id, a name and status=4 but no published_at must fail with 422
// vod_publish_time_required and leave no new row (the whole transaction rolls
// back).
func testD02G01Rejected(t *testing.T) {
	f := newFixture(t)
	w, env := doRequest(t, f.eng, http.MethodPost, "/admin/vods",
		`{"type_id":1,"name":"测试片","status":4}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := dataString(env, "error"); got != "vod_publish_time_required" {
		t.Fatalf("error = %q, want vod_publish_time_required", got)
	}
	if n := countVod(t, f.db); n != 0 {
		t.Fatalf("vod rows = %d, want 0 (transaction must roll back)", n)
	}
}

// testD02G01Succeeds is domains/02-vod.md G01 counter: adding a future
// published_at makes the same status=4 submit succeed with status=4 retained.
func testD02G01Succeeds(t *testing.T) {
	f := newFixture(t)
	w, _ := doRequest(t, f.eng, http.MethodPost, "/admin/vods",
		`{"type_id":1,"name":"测试片","status":4,"published_at":"2099-01-01 00:00:00"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if n := countVod(t, f.db); n != 1 {
		t.Fatalf("vod rows = %d, want 1", n)
	}
	var row entity.Vod
	if err := f.db.First(&row).Error; err != nil {
		t.Fatalf("load vod: %v", err)
	}
	if row.Status != 4 {
		t.Fatalf("vod status = %d, want 4 (scheduled retained)", row.Status)
	}
	if row.PublishedAt == nil {
		t.Fatal("vod published_at = nil, want the future time retained")
	}
}

// testD02G02MixedRecycle is domains/02-vod.md G02: DELETE /admin/vods over
// [recycled, non-recycled] rejects the whole batch with 422
// vod_not_in_recycle and leaves the recycled row untouched (still in the bin).
func testD02G02MixedRecycle(t *testing.T) {
	f := newFixture(t)
	now := time.Now()
	seedVod(t, f.db, 1, "已回收", &now)
	seedVod(t, f.db, 2, "未回收", nil)

	w, env := doRequest(t, f.eng, http.MethodDelete, "/admin/vods", `{"ids":[1,2]}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := dataString(env, "error"); got != "vod_not_in_recycle" {
		t.Fatalf("error = %q, want vod_not_in_recycle", got)
	}
	if n := countVod(t, f.db); n != 2 {
		t.Fatalf("vod rows = %d, want 2 (nothing deleted)", n)
	}
	var row entity.Vod
	if err := f.db.Where("id = ?", 1).First(&row).Error; err != nil {
		t.Fatalf("load vod 1: %v", err)
	}
	if row.RecycledAt == nil {
		t.Fatal("vod 1 recycled_at cleared, want still in recycle bin")
	}
}

// testD02G06BatchConflict is domains/02-vod.md G06: a batch carrying both the
// exclusive recycle action and the non-exclusive set action is rejected with
// 422 vod_batch_op_conflict before any row is touched.
func testD02G06BatchConflict(t *testing.T) {
	f := newFixture(t)
	w, env := doRequest(t, f.eng, http.MethodPost, "/admin/vods/batch",
		`{"ids":[1],"recycle":true,"set":{"level":2}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := dataString(env, "error"); got != "vod_batch_op_conflict" {
		t.Fatalf("error = %q, want vod_batch_op_conflict", got)
	}
}

// testD02G06ReplaceFlagSame is domains/02-vod.md G06: replace-flag old==new is
// a no-op and rejected with 422 validation_failed.
func testD02G06ReplaceFlagSame(t *testing.T) {
	f := newFixture(t)
	w, env := doRequest(t, f.eng, http.MethodPost, "/admin/vods/replace-flag",
		`{"old":"a","new":"a"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := dataString(env, "error"); got != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", got)
	}
}

// testD02G06ReplaceFlagPositive is domains/02-vod.md G06 counter: replace-flag
// old→new flips every exact flag=a to b in the play source table.
func testD02G06ReplaceFlagPositive(t *testing.T) {
	f := newFixture(t)
	if err := f.db.Create(&entity.VodPlaySource{VodID: 1, SID: 1, Flag: "a"}).Error; err != nil {
		t.Fatalf("seed play source: %v", err)
	}
	if err := f.db.Create(&entity.VodPlaySource{VodID: 2, SID: 1, Flag: "a"}).Error; err != nil {
		t.Fatalf("seed play source: %v", err)
	}

	w, _ := doRequest(t, f.eng, http.MethodPost, "/admin/vods/replace-flag",
		`{"old":"a","new":"b"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	var n int64
	if err := f.db.Model(&entity.VodPlaySource{}).Where("flag = ?", "b").Count(&n).Error; err != nil {
		t.Fatalf("count flags: %v", err)
	}
	if n != 2 {
		t.Fatalf("flag=b rows = %d, want 2", n)
	}
	if err := f.db.Model(&entity.VodPlaySource{}).Where("flag = ?", "a").Count(&n).Error; err != nil {
		t.Fatalf("count flags: %v", err)
	}
	if n != 0 {
		t.Fatalf("flag=a rows = %d, want 0", n)
	}
}

// TestVodAdminReadEndpoints proves the read endpoints (list/detail/posters) map
// the DTO and status codes over the query slice's MemoryStore (the query GORM
// adapter does not exist yet, so production wiring is the integrator's job).
func TestVodAdminReadEndpoints(t *testing.T) {
	db := newTestDB(t)
	store := query.NewMemoryStore()
	store.SeedVod(entity.Vod{ID: 1, TypeID: 1, Name: "片", Status: 1, Pic: "http://example.com/1.jpg"})

	api := NewVodAdminApi(
		entity.New(db, entity.PostCommit{}),
		batchapply.New(db),
		query.New(store),
		replaceflag.New(db, replaceflag.PostCommit{}),
		dedupe.New(dedupe.NewMemoryStore()),
		staticActor{id: 1, set: wildcard()},
	)
	gin.SetMode(gin.TestMode)
	eng := gin.New()
	InitAdminVodRouter(eng.Group("/admin"), api)

	w, env := doRequest(t, eng, http.MethodGet, "/admin/vods?page=1&per_page=20", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if _, ok := env.Data["items"]; !ok {
		t.Fatalf("list response missing items: %v", env.Data)
	}

	w, _ = doRequest(t, eng, http.MethodGet, "/admin/vods/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	w, _ = doRequest(t, eng, http.MethodGet, "/admin/vods/posters?page=1&per_page=40", "")
	if w.Code != http.StatusOK {
		t.Fatalf("posters status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}

// TestVodAdminPermissionDenied proves the coarse permission-point check rejects
// before any store access: a caller without vod.create gets 403 and no row is
// written.
func TestVodAdminPermissionDenied(t *testing.T) {
	db := newTestDB(t)
	seedType(t, db, 1, 1, 0)

	deny := permissions.NewSet() // empty set: allows nothing
	api := NewVodAdminApi(
		entity.New(db, entity.PostCommit{}),
		batchapply.New(db),
		query.New(query.NewMemoryStore()),
		replaceflag.New(db, replaceflag.PostCommit{}),
		dedupe.New(dedupe.NewMemoryStore()),
		staticActor{id: 1, set: deny},
	)
	gin.SetMode(gin.TestMode)
	eng := gin.New()
	InitAdminVodRouter(eng.Group("/admin"), api)

	w, _ := doRequest(t, eng, http.MethodPost, "/admin/vods",
		`{"type_id":1,"name":"测试片","status":1}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if n := countVod(t, db); n != 0 {
		t.Fatalf("vod rows = %d, want 0 (denied request must not write)", n)
	}
}

// TestVodAdminUnknownKeyRejected proves create rejects an unknown key (v11
// assertNoUnknownKeys) with 422 validation_failed and no row.
func TestVodAdminUnknownKeyRejected(t *testing.T) {
	f := newFixture(t)
	w, env := doRequest(t, f.eng, http.MethodPost, "/admin/vods",
		`{"type_id":1,"name":"测试片","status":1,"sub":"未知键"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := dataString(env, "error"); got != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", got)
	}
	if n := countVod(t, f.db); n != 0 {
		t.Fatalf("vod rows = %d, want 0", n)
	}
}
