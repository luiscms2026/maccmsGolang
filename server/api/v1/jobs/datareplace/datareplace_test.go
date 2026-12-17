package datareplace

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

// replaceSet is the data.replace point's action set (the four endpoints).
func replaceSet() *permissions.Set {
	return permissions.NewSet(
		dataReplaceActionFields,
		dataReplaceActionPreview,
		dataReplaceActionSubmit,
		dataReplaceActionShow,
	)
}

// superSet is the super-admin Wildcard set.
func superSet() *permissions.Set {
	return permissions.NewSet(permissions.Wildcard)
}

// newService opens a temp-file SQLite database, migrates the datareplace task
// tables, creates synthetic target tables (vod for the whitelisted generic path
// and notes for the super-admin arbitrary-table path) and returns a Service with
// a recording no-op enqueuer. All data is synthetic; the file lives in
// t.TempDir().
func newService(t *testing.T) (*jobsdatareplace.Service, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "datareplace.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		"CREATE TABLE vod (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')",
		"CREATE TABLE notes (id INTEGER PRIMARY KEY, note TEXT)",
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create synthetic table: %v", err)
		}
	}
	return jobsdatareplace.New(db, func(_ context.Context, _ uint64) error { return nil }), db
}

// newRouter builds a test engine with the /admin/data-replace route family
// mounted under /admin.
func newRouter(api *DataReplaceApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitDataReplaceRouter(r.Group("/admin"), api)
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

func seedVod(t *testing.T, db *gorm.DB, rows map[uint64]string) {
	t.Helper()
	for id, name := range rows {
		if err := db.Exec("INSERT INTO vod (id, name) VALUES (?, ?)", id, name).Error; err != nil {
			t.Fatalf("seed vod %d: %v", id, err)
		}
	}
}

func vodNames(t *testing.T, db *gorm.DB) map[uint64]string {
	t.Helper()
	var rows []struct {
		ID   uint64
		Name string
	}
	if err := db.Raw("SELECT id, name FROM vod ORDER BY id").Scan(&rows).Error; err != nil {
		t.Fatalf("read vod: %v", err)
	}
	out := make(map[uint64]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Name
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

// ---- TestD16 domain entry (V04983/V05044/V05095/V05159) ----

func TestD16(t *testing.T) {
	t.Run("V04983", testV04983Fields)
	t.Run("V05044", testV05044Preview)
	t.Run("V05095", testV05095Submit)
	t.Run("V05159", testV05159Show)
	t.Run("auth", testAuth)
	t.Run("fault_injection", testFaultInjection)
}

// ---- V04983 GET /admin/data-replace/fields ----

func testV04983Fields(t *testing.T) {
	t.Run("lists_whitelist", testFieldsListsWhitelist)
	t.Run("table_narrows", testFieldsTableNarrows)
	t.Run("super_arbitrary_table", testFieldsSuperArbitraryTable)
	t.Run("non_super_arbitrary_422", testFieldsNonSuperArbitrary)
	t.Run("unknown_query_422", testFieldsUnknownQuery)
}

func testFieldsListsWhitelist(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/data-replace/fields", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	d := dataMap(t, env)
	items, ok := d["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("items = %#v, want non-empty list", d["items"])
	}
	first := items[0].(map[string]any)
	if first["table"] != "vod" {
		t.Fatalf("first table = %#v, want vod", first["table"])
	}
	if _, ok := first["fields"].([]any); !ok {
		t.Fatalf("first fields = %#v, want list", first["fields"])
	}
}

func testFieldsTableNarrows(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/data-replace/fields?table=vod", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	items := d["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["table"] != "vod" {
		t.Fatalf("items = %#v, want single vod", items)
	}
}

func testFieldsSuperArbitraryTable(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: superSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/data-replace/fields?table=notes", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	items := d["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["table"] != "notes" {
		t.Fatalf("items = %#v, want single notes", items)
	}
}

func testFieldsNonSuperArbitrary(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/data-replace/fields?table=notes", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "data_replace_target_invalid" {
		t.Fatalf("expected data_replace_target_invalid, got %#v", env)
	}
}

func testFieldsUnknownQuery(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/data-replace/fields?table=vod&bogus=1", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", env)
	}
}

// ---- V05044 POST /admin/data-replace/preview (read-only) ----

func testV05044Preview(t *testing.T) {
	t.Run("read_only_no_writes", testPreviewReadOnly)
	t.Run("invalid_input_422", testPreviewInvalidInput)
	t.Run("non_super_forbidden_403", testPreviewNonSuperForbidden)
	t.Run("super_arbitrary_table", testPreviewSuperArbitrary)
	t.Run("id_range_filter", testPreviewIDRangeFilter)
}

func testPreviewReadOnly(t *testing.T) {
	svc, db := newService(t)
	seedVod(t, db, map[uint64]string{1: "alpha-beta-1", 2: "beta-2", 3: "gamma"})
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	before := vodNames(t, db)
	w, env := do(t, r, http.MethodPost, "/admin/data-replace/preview",
		`{"table":"vod","field":"name","match_mode":"contains","search":"beta"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["matched_count"] != float64(2) {
		t.Fatalf("matched_count = %#v, want 2", d["matched_count"])
	}
	fp, _ := d["fingerprint"].(string)
	if len(fp) != 64 {
		t.Fatalf("fingerprint = %q, want 64 hex chars", fp)
	}
	sample, ok := d["sample"].([]any)
	if !ok || len(sample) != 2 {
		t.Fatalf("sample = %#v, want 2 rows", d["sample"])
	}
	// 零写入：预览只读，vod 内容不变、无任务行。
	if after := vodNames(t, db); !mapsEqual(before, after) {
		t.Fatalf("preview mutated vod: before=%v after=%v", before, after)
	}
	if n := taskCount(t, db); n != 0 {
		t.Fatalf("preview created %d task rows, want 0", n)
	}
}

func testPreviewInvalidInput(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	cases := []string{
		`{}`,
		`{"field":"name","match_mode":"exact","search":"x"}`,
		`{"table":"vod","match_mode":"exact","search":"x"}`,
		`{"table":"vod","field":"name","search":"x"}`,
		`{"table":"vod","field":"name","match_mode":"bogus","search":"x"}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":""}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","filters":"not-object"}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","filters":{"bogus":1}}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","filters":{"id_min":0}}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","filters":{"id_min":-1}}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","filters":{"id_max":"5"}}`,
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/data-replace/preview", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

func testPreviewNonSuperForbidden(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/data-replace/preview",
		`{"table":"notes","field":"note","match_mode":"exact","search":"x"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden, got %#v", env)
	}
}

func testPreviewSuperArbitrary(t *testing.T) {
	svc, db := newService(t)
	if err := db.Exec("INSERT INTO notes (id, note) VALUES (1, 'hello')").Error; err != nil {
		t.Fatalf("seed notes: %v", err)
	}
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: superSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/data-replace/preview",
		`{"table":"notes","field":"note","match_mode":"exact","search":"hello"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if d := dataMap(t, env); d["matched_count"] != float64(1) {
		t.Fatalf("matched_count = %#v, want 1", d["matched_count"])
	}
}

func testPreviewIDRangeFilter(t *testing.T) {
	svc, db := newService(t)
	seedVod(t, db, map[uint64]string{1: "a", 2: "beta", 3: "beta", 4: "beta"})
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/data-replace/preview",
		`{"table":"vod","field":"name","match_mode":"contains","search":"beta","filters":{"id_min":2,"id_max":3}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if d := dataMap(t, env); d["matched_count"] != float64(2) {
		t.Fatalf("matched_count = %#v, want 2 (id range 2..3)", d["matched_count"])
	}
}

// ---- V05095 POST /admin/data-replace (submit) ----

func testV05095Submit(t *testing.T) {
	t.Run("stale_fingerprint_409_no_row", testSubmitStaleFingerprint)
	t.Run("fresh_submit_201", testSubmitFresh)
	t.Run("invalid_input_422", testSubmitInvalidInput)
	t.Run("non_super_forbidden_403", testSubmitNonSuperForbidden)
}

func testSubmitStaleFingerprint(t *testing.T) {
	svc, db := newService(t)
	seedVod(t, db, map[uint64]string{1: "alpha-beta-1", 2: "beta-2", 3: "gamma"})
	api := NewDataReplaceApi(svc, fakeActor{id: 42, set: replaceSet()})
	r := newRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/data-replace/preview",
		`{"table":"vod","field":"name","match_mode":"contains","search":"beta"}`)
	f1 := dataMap(t, env)["fingerprint"].(string)

	// 他事务改字段，使旧指纹失效。
	if err := db.Exec("UPDATE vod SET name = ? WHERE id = ?", "rewritten-2", 2).Error; err != nil {
		t.Fatalf("external update: %v", err)
	}

	w, env := do(t, r, http.MethodPost, "/admin/data-replace",
		`{"table":"vod","field":"name","match_mode":"contains","search":"beta","replace":"stable","fingerprint":"`+f1+`"}`)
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

func testSubmitFresh(t *testing.T) {
	svc, db := newService(t)
	seedVod(t, db, map[uint64]string{1: "alpha-beta-1", 2: "beta-2", 3: "gamma"})
	api := NewDataReplaceApi(svc, fakeActor{id: 42, set: replaceSet()})
	r := newRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/data-replace/preview",
		`{"table":"vod","field":"name","match_mode":"contains","search":"beta"}`)
	fp := dataMap(t, env)["fingerprint"].(string)

	w, env := do(t, r, http.MethodPost, "/admin/data-replace",
		`{"table":"vod","field":"name","match_mode":"contains","search":"beta","replace":"stable","fingerprint":"`+fp+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	d := dataMap(t, env)
	if d["status"] != "queued" || d["kind"] != "data_replace" {
		t.Fatalf("view = %#v, want queued data_replace", d)
	}
	if d["created_by"] != float64(42) {
		t.Fatalf("created_by = %#v, want 42", d["created_by"])
	}
	if n := taskCount(t, db); n != 1 {
		t.Fatalf("task rows = %d, want 1", n)
	}
}

func testSubmitInvalidInput(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	cases := []string{
		`{}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x"}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","fingerprint":"short"}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","fingerprint":"` + strings.ToUpper(strings.Repeat("a", 64)) + `"}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","fingerprint":123}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","replace":123,"fingerprint":"` + strings.Repeat("a", 64) + `"}`,
		`{"table":"vod","field":"name","match_mode":"exact","search":"x","fingerprint":"` + strings.Repeat("a", 64) + `","filters":{"id_min":0}}`,
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/data-replace", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

func testSubmitNonSuperForbidden(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	fp := strings.Repeat("a", 64)
	w, env := do(t, r, http.MethodPost, "/admin/data-replace",
		`{"table":"notes","field":"note","match_mode":"exact","search":"x","replace":"y","fingerprint":"`+fp+`"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden, got %#v", env)
	}
}

// ---- V05159 GET /admin/data-replace/:id ----

func testV05159Show(t *testing.T) {
	t.Run("returns_detail", testShowReturnsDetail)
	t.Run("not_found_404", testShowNotFound)
	t.Run("non_numeric_404", testShowNonNumeric)
}

// submitFresh returns a queued task id via the HTTP layer.
func submitFresh(t *testing.T, api *DataReplaceApi, r *gin.Engine) uint64 {
	t.Helper()
	_, env := do(t, r, http.MethodPost, "/admin/data-replace/preview",
		`{"table":"vod","field":"name","match_mode":"contains","search":"beta"}`)
	fp := dataMap(t, env)["fingerprint"].(string)
	w, env := do(t, r, http.MethodPost, "/admin/data-replace",
		`{"table":"vod","field":"name","match_mode":"contains","search":"beta","replace":"stable","fingerprint":"`+fp+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("submit: status = %d (body %s)", w.Code, w.Body.String())
	}
	return uint64(dataMap(t, env)["id"].(float64))
}

func testShowReturnsDetail(t *testing.T) {
	svc, db := newService(t)
	seedVod(t, db, map[uint64]string{1: "alpha-beta-1", 2: "beta-2"})
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)
	id := submitFresh(t, api, r)

	w, env := do(t, r, http.MethodGet, "/admin/data-replace/"+strconv.FormatUint(id, 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["id"] != float64(id) || d["status"] != "queued" || d["kind"] != "data_replace" {
		t.Fatalf("detail = %#v, want id=%d queued data_replace", d, id)
	}
	if _, ok := d["created_at"].(string); !ok || d["created_at"] == "" {
		t.Fatalf("created_at = %#v, want non-empty datetime string", d["created_at"])
	}
}

func testShowNotFound(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/data-replace/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found, got %#v", env)
	}
}

func testShowNonNumeric(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/data-replace/abc", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found, got %#v", env)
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
	api := NewDataReplaceApi(svc, nil) // nil actor → deny everything
	r := newRouter(api)

	cases := []struct{ method, path string }{
		{http.MethodGet, "/admin/data-replace/fields"},
		{http.MethodPost, "/admin/data-replace/preview"},
		{http.MethodPost, "/admin/data-replace"},
		{http.MethodGet, "/admin/data-replace/1"},
	}
	for _, tc := range cases {
		w, env := do(t, r, tc.method, tc.path, "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: status = %d, want 403", tc.method, tc.path, w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("%s %s: expected forbidden, got %#v", tc.method, tc.path, env)
		}
	}
}

func testAuthWrongPoint(t *testing.T) {
	svc, _ := newService(t)
	// Holds only the fields action — cannot preview/submit/show.
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: permissions.NewSet(dataReplaceActionFields)})
	r := newRouter(api)

	cases := []struct{ method, path string }{
		{http.MethodPost, "/admin/data-replace/preview"},
		{http.MethodPost, "/admin/data-replace"},
		{http.MethodGet, "/admin/data-replace/1"},
	}
	for _, tc := range cases {
		w, env := do(t, r, tc.method, tc.path, `{"table":"vod","field":"name","match_mode":"exact","search":"x"}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: status = %d, want 403", tc.method, tc.path, w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("%s %s: expected forbidden, got %#v", tc.method, tc.path, env)
		}
	}
	// fields itself is authorized.
	w, _ := do(t, r, http.MethodGet, "/admin/data-replace/fields", "")
	if w.Code != http.StatusOK {
		t.Fatalf("fields with granted action: status = %d, want 200", w.Code)
	}
}

func testAuthResolveError(t *testing.T) {
	svc, _ := newService(t)
	api := NewDataReplaceApi(svc, fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/data-replace/fields", "")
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
	dsn := filepath.Join(t.TempDir(), "datareplace.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	if err := db.Exec("CREATE TABLE vod (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')").Error; err != nil {
		t.Fatalf("create vod: %v", err)
	}
	if err := db.Exec("INSERT INTO vod (id, name) VALUES (1, 'beta')").Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	svc := jobsdatareplace.New(db, func(_ context.Context, _ uint64) error {
		return errors.New("queue down")
	})
	api := NewDataReplaceApi(svc, fakeActor{id: 1, set: replaceSet()})
	r := newRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/data-replace/preview",
		`{"table":"vod","field":"name","match_mode":"exact","search":"beta"}`)
	fp := dataMap(t, env)["fingerprint"].(string)

	w, env := do(t, r, http.MethodPost, "/admin/data-replace",
		`{"table":"vod","field":"name","match_mode":"exact","search":"beta","replace":"x","fingerprint":"`+fp+`"}`)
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
