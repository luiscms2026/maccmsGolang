package batchplayer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobsdatareplace "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/datareplace"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// batchPlayerSet is the data.batch_player point's action set (the two endpoints).
func batchPlayerSet() *permissions.Set {
	return permissions.NewSet(batchPlayerActionPreview, batchPlayerActionSubmit)
}

// superSet is the super-admin Wildcard set.
func superSet() *permissions.Set {
	return permissions.NewSet(permissions.Wildcard)
}

// newService opens a temp-file SQLite database, migrates the datareplace task
// tables, creates the two synthetic player source tables and returns a Service
// with a recording no-op enqueuer. All data is synthetic; the file lives in
// t.TempDir().
func newService(t *testing.T) (*jobsdatareplace.Service, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "batchplayer.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&jobsdatareplace.DataReplaceTask{}, &jobsdatareplace.DataReplaceTaskRow{}); err != nil {
		t.Fatalf("migrate datareplace tables: %v", err)
	}
	for _, ddl := range []string{
		"CREATE TABLE vod_play_source (id INTEGER PRIMARY KEY, flag TEXT NOT NULL DEFAULT '', server TEXT NOT NULL DEFAULT '')",
		"CREATE TABLE vod_down_source (id INTEGER PRIMARY KEY, flag TEXT NOT NULL DEFAULT '', server TEXT NOT NULL DEFAULT '')",
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create synthetic table: %v", err)
		}
	}
	return jobsdatareplace.New(db, func(_ context.Context, _ uint64) error { return nil }), db
}

// newRouter builds a test engine with the /admin/batch-player route family
// mounted under /admin.
func newRouter(api *BatchPlayerApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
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
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// errData returns the data.error machine code from an error envelope.
func errData(env envelope) string {
	var m map[string]string
	if err := json.Unmarshal(env.Data, &m); err != nil {
		return ""
	}
	return m["error"]
}

// dataMap decodes the success data object for field assertions.
func dataMap(t *testing.T, env envelope) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

func seedPlayer(t *testing.T, db *gorm.DB, rows map[uint64]string) {
	t.Helper()
	for id, flag := range rows {
		if err := db.Exec("INSERT INTO vod_play_source (id, flag) VALUES (?, ?)", id, flag).Error; err != nil {
			t.Fatalf("seed vod_play_source %d: %v", id, err)
		}
	}
}

func seedDown(t *testing.T, db *gorm.DB, rows map[uint64]string) {
	t.Helper()
	for id, flag := range rows {
		if err := db.Exec("INSERT INTO vod_down_source (id, flag) VALUES (?, ?)", id, flag).Error; err != nil {
			t.Fatalf("seed vod_down_source %d: %v", id, err)
		}
	}
}

func playerFlags(t *testing.T, db *gorm.DB) map[uint64]string {
	t.Helper()
	var rows []struct {
		ID   uint64
		Flag string
	}
	if err := db.Raw("SELECT id, flag FROM vod_play_source ORDER BY id").Scan(&rows).Error; err != nil {
		t.Fatalf("read vod_play_source: %v", err)
	}
	out := make(map[uint64]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Flag
	}
	return out
}

func taskCount(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&jobsdatareplace.DataReplaceTask{}).Count(&n).Error; err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	return n
}

// ---- TestD02 domain entry (V05197/V05243) ----

func TestD02(t *testing.T) {
	t.Run("V05197", testV05197Preview)
	t.Run("V05243", testV05243Submit)
	t.Run("auth", testAuth)
	t.Run("fault_injection", testFaultInjection)
}

// ---- V05197 POST /admin/batch-player/preview (read-only) ----

func testV05197Preview(t *testing.T) {
	t.Run("read_only_no_writes", testPreviewReadOnly)
	t.Run("target_play_down", testPreviewTargetPlayDown)
	t.Run("invalid_input_422", testPreviewInvalidInput)
}

func testPreviewReadOnly(t *testing.T) {
	svc, db := newService(t)
	seedPlayer(t, db, map[uint64]string{1: "player_a", 2: "player_a", 3: "player_b"})
	seedDown(t, db, map[uint64]string{10: "player_a"})
	api := NewBatchPlayerApi(svc, fakeActor{id: 1, set: batchPlayerSet()})
	r := newRouter(api)

	before := playerFlags(t, db)
	w, env := do(t, r, http.MethodPost, "/admin/batch-player/preview",
		`{"field":"flag","old":"player_a"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	d := dataMap(t, env)
	// target 默认 all：播放源 2 行 + 下载源 1 行。
	if d["matched_count"] != float64(3) {
		t.Fatalf("matched_count = %#v, want 3", d["matched_count"])
	}
	if d["table"] != "vod_play_source,vod_down_source" {
		t.Fatalf("table = %#v, want merged table list", d["table"])
	}
	if d["match_mode"] != "exact" || d["search"] != "player_a" {
		t.Fatalf("match_mode/search = %#v/%#v, want exact/player_a", d["match_mode"], d["search"])
	}
	fp, _ := d["fingerprint"].(string)
	if len(fp) != 64 {
		t.Fatalf("fingerprint = %q, want 64 hex chars", fp)
	}
	sample, ok := d["sample"].([]any)
	if !ok || len(sample) != 3 {
		t.Fatalf("sample = %#v, want 3 rows", d["sample"])
	}
	// 零写入：预览只读，播放源内容不变、无任务行。
	if after := playerFlags(t, db); !mapsEqual(before, after) {
		t.Fatalf("preview mutated vod_play_source: before=%v after=%v", before, after)
	}
	if n := taskCount(t, db); n != 0 {
		t.Fatalf("preview created %d task rows, want 0", n)
	}
}

func testPreviewTargetPlayDown(t *testing.T) {
	svc, db := newService(t)
	seedPlayer(t, db, map[uint64]string{1: "player_a", 2: "player_b"})
	seedDown(t, db, map[uint64]string{10: "player_a"})
	api := NewBatchPlayerApi(svc, fakeActor{id: 1, set: batchPlayerSet()})
	r := newRouter(api)

	// target=play 只看播放源。
	_, env := do(t, r, http.MethodPost, "/admin/batch-player/preview",
		`{"field":"flag","old":"player_a","target":"play"}`)
	if d := dataMap(t, env); d["matched_count"] != float64(1) || d["table"] != "vod_play_source" {
		t.Fatalf("target=play: matched=%#v table=%#v, want 1 / vod_play_source", d["matched_count"], d["table"])
	}

	// target=down 只看下载源。
	_, env = do(t, r, http.MethodPost, "/admin/batch-player/preview",
		`{"field":"flag","old":"player_a","target":"down"}`)
	if d := dataMap(t, env); d["matched_count"] != float64(1) || d["table"] != "vod_down_source" {
		t.Fatalf("target=down: matched=%#v table=%#v, want 1 / vod_down_source", d["matched_count"], d["table"])
	}
}

func testPreviewInvalidInput(t *testing.T) {
	svc, _ := newService(t)
	api := NewBatchPlayerApi(svc, fakeActor{id: 1, set: batchPlayerSet()})
	r := newRouter(api)

	cases := []string{
		`{}`,
		`{"old":"player_a"}`,
		`{"field":"flag"}`,
		`{"field":"url","old":"player_a"}`,    // field 不在 flag/server
		`{"field":"flag","old":""}`,           // old 为空
		`{"field":"flag","old":"has space!"}`, // old 违反 code 正则
		`{"field":"flag","old":"player_a","target":"bogus"}`, // target 非法
		`{"field":"flag","old":"player_a","target":123}`,     // target 非字符串
		`{"field":1,"old":"player_a"}`,                       // field 非字符串
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/batch-player/preview", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

// ---- V05243 POST /admin/batch-player (submit) ----

func testV05243Submit(t *testing.T) {
	t.Run("fresh_submit_201", testSubmitFresh)
	t.Run("stale_fingerprint_409_no_row", testSubmitStaleFingerprint)
	t.Run("target_all_task_ids", testSubmitTargetAll)
	t.Run("invalid_input_422", testSubmitInvalidInput)
}

func testSubmitFresh(t *testing.T) {
	svc, db := newService(t)
	seedPlayer(t, db, map[uint64]string{1: "player_a", 2: "player_b"})
	api := NewBatchPlayerApi(svc, fakeActor{id: 42, set: batchPlayerSet()})
	r := newRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/batch-player/preview",
		`{"field":"flag","old":"player_a","target":"play"}`)
	fp := dataMap(t, env)["fingerprint"].(string)

	w, env := do(t, r, http.MethodPost, "/admin/batch-player",
		`{"field":"flag","old":"player_a","new":"player_c","fingerprint":"`+fp+`","target":"play"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	d := dataMap(t, env)
	if d["kind"] != "batch_player" || d["status"] != "queued" {
		t.Fatalf("view = %#v, want queued batch_player", d)
	}
	if d["table"] != "vod_play_source" || d["field"] != "flag" || d["replace"] != "player_c" {
		t.Fatalf("view = %#v, want table=vod_play_source field=flag replace=player_c", d)
	}
	if d["created_by"] != float64(42) {
		t.Fatalf("created_by = %#v, want 42", d["created_by"])
	}
	// 单表提交不带 task_ids。
	if _, has := d["task_ids"]; has {
		t.Fatalf("single-table submit unexpectedly carries task_ids: %#v", d)
	}
	if n := taskCount(t, db); n != 1 {
		t.Fatalf("task rows = %d, want 1", n)
	}
}

func testSubmitStaleFingerprint(t *testing.T) {
	svc, db := newService(t)
	seedPlayer(t, db, map[uint64]string{1: "player_a", 2: "player_b"})
	api := NewBatchPlayerApi(svc, fakeActor{id: 42, set: batchPlayerSet()})
	r := newRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/batch-player/preview",
		`{"field":"flag","old":"player_a","target":"play"}`)
	f1 := dataMap(t, env)["fingerprint"].(string)

	// 他事务改字段，使旧指纹失效。
	if err := db.Exec("UPDATE vod_play_source SET flag = ? WHERE id = ?", "rewritten", 1).Error; err != nil {
		t.Fatalf("external update: %v", err)
	}

	w, env := do(t, r, http.MethodPost, "/admin/batch-player",
		`{"field":"flag","old":"player_a","new":"player_c","fingerprint":"`+f1+`","target":"play"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "data_replace_fingerprint_stale" {
		t.Fatalf("expected data_replace_fingerprint_stale, got %#v", env)
	}
	// 不建任务行。
	if n := taskCount(t, db); n != 0 {
		t.Fatalf("stale submit created %d task rows, want 0", n)
	}
}

func testSubmitTargetAll(t *testing.T) {
	svc, db := newService(t)
	seedPlayer(t, db, map[uint64]string{1: "player_a"})
	seedDown(t, db, map[uint64]string{10: "player_a"})
	api := NewBatchPlayerApi(svc, fakeActor{id: 7, set: batchPlayerSet()})
	r := newRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/batch-player/preview",
		`{"field":"flag","old":"player_a"}`)
	fp := dataMap(t, env)["fingerprint"].(string)

	w, env := do(t, r, http.MethodPost, "/admin/batch-player",
		`{"field":"flag","old":"player_a","new":"player_c","fingerprint":"`+fp+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	ids, ok := d["task_ids"].([]any)
	if !ok || len(ids) != 2 {
		t.Fatalf("task_ids = %#v, want 2 ids", d["task_ids"])
	}
	if n := taskCount(t, db); n != 2 {
		t.Fatalf("task rows = %d, want 2 (one per target table)", n)
	}
	// 合并指纹提交时两表各登记一个 batch_player 任务。
	var kinds []int8
	if err := db.Raw("SELECT kind FROM data_replace_task ORDER BY id").Scan(&kinds).Error; err != nil {
		t.Fatalf("read kinds: %v", err)
	}
	if len(kinds) != 2 || kinds[0] != int8(jobsdatareplace.KindBatchPlayer) || kinds[1] != int8(jobsdatareplace.KindBatchPlayer) {
		t.Fatalf("kinds = %v, want [batch_player batch_player]", kinds)
	}
}

func testSubmitInvalidInput(t *testing.T) {
	svc, _ := newService(t)
	api := NewBatchPlayerApi(svc, fakeActor{id: 1, set: batchPlayerSet()})
	r := newRouter(api)

	fp := strings.Repeat("a", 64)
	cases := []string{
		`{}`,
		`{"field":"flag","old":"player_a","new":"player_c"}`,
		`{"field":"flag","old":"player_a","fingerprint":"` + fp + `"}`,
		`{"field":"url","old":"player_a","new":"player_c","fingerprint":"` + fp + `"}`,
		`{"field":"flag","old":"","new":"player_c","fingerprint":"` + fp + `"}`,
		`{"field":"flag","old":"player_a","new":"bad code!","fingerprint":"` + fp + `"}`,
		`{"field":"flag","old":"player_a","new":"player_c","fingerprint":"short"}`,
		`{"field":"flag","old":"player_a","new":"player_c","fingerprint":"` + strings.ToUpper(fp) + `"}`,
		`{"field":"flag","old":"player_a","new":"player_c","fingerprint":123}`,
		`{"field":"flag","old":"player_a","new":"player_c","fingerprint":"` + fp + `","target":"bogus"}`,
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/batch-player", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

// ---- authorization ----

func testAuth(t *testing.T) {
	t.Run("default_deny_nil_actor", testAuthDefaultDeny)
	t.Run("wrong_point_403", testAuthWrongPoint)
	t.Run("resolve_error_401", testAuthResolveError)
}

func testAuthDefaultDeny(t *testing.T) {
	svc, _ := newService(t)
	api := NewBatchPlayerApi(svc, nil) // nil actor → deny everything
	r := newRouter(api)

	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/admin/batch-player/preview", `{"field":"flag","old":"player_a"}`},
		{http.MethodPost, "/admin/batch-player", `{"field":"flag","old":"player_a","new":"x","fingerprint":"` + strings.Repeat("a", 64) + `"}`},
	}
	for _, tc := range cases {
		w, env := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: status = %d, want 403", tc.method, tc.path, w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("%s %s: expected forbidden, got %#v", tc.method, tc.path, env)
		}
	}
}

func testAuthWrongPoint(t *testing.T) {
	svc, db := newService(t)
	seedPlayer(t, db, map[uint64]string{1: "player_a"})
	// 只持 preview 动作 → 提交端点为 403；preview 本身放行。
	api := NewBatchPlayerApi(svc, fakeActor{id: 1, set: permissions.NewSet(batchPlayerActionPreview)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/batch-player",
		`{"field":"flag","old":"player_a","new":"x","fingerprint":"`+strings.Repeat("a", 64)+`"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("submit without point: status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden, got %#v", env)
	}
	// 拒绝发生在服务调用之前：不落任务行。
	if n := taskCount(t, db); n != 0 {
		t.Fatalf("denied submit created %d task rows, want 0", n)
	}

	w, _ = do(t, r, http.MethodPost, "/admin/batch-player/preview",
		`{"field":"flag","old":"player_a"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("preview with granted action: status = %d, want 200", w.Code)
	}
}

func testAuthResolveError(t *testing.T) {
	svc, _ := newService(t)
	api := NewBatchPlayerApi(svc, fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/batch-player/preview",
		`{"field":"flag","old":"player_a"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if env.Code != 7 || errData(env) != "unauthorized" {
		t.Fatalf("expected unauthorized, got %#v", env)
	}
}

// ---- fault injection ----

// testFaultInjection proves the enqueue dependency fails closed at the HTTP
// layer: a submit whose enqueuer errors returns 500 and marks the just-created
// task row failed (visible, not an orphaned queued row) — never a false 201.
func testFaultInjection(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "batchplayer.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&jobsdatareplace.DataReplaceTask{}, &jobsdatareplace.DataReplaceTaskRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec("CREATE TABLE vod_play_source (id INTEGER PRIMARY KEY, flag TEXT NOT NULL DEFAULT '', server TEXT NOT NULL DEFAULT '')").Error; err != nil {
		t.Fatalf("create vod_play_source: %v", err)
	}
	if err := db.Exec("INSERT INTO vod_play_source (id, flag) VALUES (1, 'player_a')").Error; err != nil {
		t.Fatalf("seed vod_play_source: %v", err)
	}
	svc := jobsdatareplace.New(db, func(_ context.Context, _ uint64) error {
		return errors.New("queue down")
	})
	api := NewBatchPlayerApi(svc, fakeActor{id: 1, set: batchPlayerSet()})
	r := newRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/batch-player/preview",
		`{"field":"flag","old":"player_a","target":"play"}`)
	fp := dataMap(t, env)["fingerprint"].(string)

	w, _ := do(t, r, http.MethodPost, "/admin/batch-player",
		`{"field":"flag","old":"player_a","new":"player_c","fingerprint":"`+fp+`","target":"play"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 on enqueue failure (body %s)", w.Code, w.Body.String())
	}
	// The task row is marked failed (visible failure), not left queued.
	var tsk jobsdatareplace.DataReplaceTask
	if err := db.First(&tsk).Error; err != nil {
		t.Fatalf("read task row: %v", err)
	}
	if tsk.Status != jobsdatareplace.StatusFailed {
		t.Fatalf("task status = %v, want failed", tsk.Status)
	}
}

// ---- helpers ----

func mapsEqual(a, b map[uint64]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
