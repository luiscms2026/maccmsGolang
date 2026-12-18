package annextool

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	jobsannextool "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annextool"
	"github.com/gin-gonic/gin"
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

// Point action sets, mirroring what the integrator registers per v11 point.
func annexCheckSet() *permissions.Set { // annex.check → verify only
	return permissions.NewSet(verifyActionTrigger, verifyActionShow, verifyActionExecute, verifyActionExecShow)
}
func annexInitSet() *permissions.Set { // annex.init → init + scan
	return permissions.NewSet(
		initActionTrigger, initActionShow, initActionExecute, initActionExecShow,
		scanActionTrigger, scanActionShow, scanActionExecute, scanActionExecShow,
	)
}
func annexManageSet() *permissions.Set { // annex.manage → all twelve
	return permissions.NewSet(
		verifyActionTrigger, verifyActionShow, verifyActionExecute, verifyActionExecShow,
		initActionTrigger, initActionShow, initActionExecute, initActionExecShow,
		scanActionTrigger, scanActionShow, scanActionExecute, scanActionExecShow,
	)
}
func localizeSet() *permissions.Set {
	return permissions.NewSet(localizeActionTrigger, localizeActionIndex, localizeActionShow)
}
func superSet() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

var fixedNow = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)

func fixedClock() func() time.Time { return func() time.Time { return fixedNow } }

// newToolFixture builds a real AnnexToolService over in-memory dependencies.
func newToolFixture(t *testing.T) (*jobsannextool.AnnexToolService, *jobsannextool.MemoryLedger, *annex.MemoryObjectStore, *jobsannextool.MemoryProbe) {
	t.Helper()
	ledger := jobsannextool.NewMemoryLedger()
	objects := annex.NewMemoryObjectStore()
	probe := jobsannextool.NewMemoryProbe()
	content := jobsannextool.NewMemoryContentStore()
	store := jobsannextool.NewMemoryToolStore()
	svc := jobsannextool.NewToolService(ledger, objects, probe, content, store,
		jobsannextool.WithToolNow(fixedClock()),
		jobsannextool.WithDefaultDisk("s3"),
		jobsannextool.WithToolDiskBaseURL(func(string) string { return "" }),
	)
	return svc, ledger, objects, probe
}

// seedAnnex inserts a ledger row and returns it with its assigned id.
func seedAnnex(t *testing.T, ledger *jobsannextool.MemoryLedger, r annex.Record) *annex.Record {
	t.Helper()
	got, err := ledger.Create(context.Background(), &r)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func newToolRouter(api *AnnexToolApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAnnexToolRouter(r.Group("/admin"), api)
	return r
}

func newLocalizeRouter(api *LocalizeApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitLocalizeRouter(r.Group("/admin"), api)
	return r
}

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

func errData(env envelope) string {
	var m map[string]string
	if err := json.Unmarshal(env.Data, &m); err != nil {
		return ""
	}
	return m["error"]
}

func dataMap(t *testing.T, env envelope) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

// completeToolPreview drives the worker-side preview sequence (claim → run →
// complete) for the HTTP-triggered task and returns the confirm fingerprint.
func completeToolPreview(t *testing.T, svc *jobsannextool.AnnexToolService, typ string, taskID int64) string {
	t.Helper()
	outcome, err := svc.ClaimPreview(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != jobsannextool.ClaimedFresh {
		t.Fatalf("claim preview = %v, want ClaimedFresh", outcome)
	}
	pr, err := svc.RunPreview(context.Background(), typ)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := svc.CompletePreview(context.Background(), taskID, pr.Rows, pr.Truncated)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

// driveToolExecution runs the worker-side execution sequence and returns the
// done execution detail.
func driveToolExecution(t *testing.T, svc *jobsannextool.AnnexToolService, execID int64) jobsannextool.ExecView {
	t.Helper()
	outcome, err := svc.ClaimExecution(context.Background(), execID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != jobsannextool.ClaimedFresh {
		t.Fatalf("claim execution = %v, want ClaimedFresh", outcome)
	}
	res, err := svc.Execute(context.Background(), execID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.MarkExecutionDone(context.Background(), execID, res); err != nil {
		t.Fatal(err)
	}
	detail, err := svc.ExecutionDetail(context.Background(), execID)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

// ---- TestD16 domain entry (V46329/V46380/V46424/V46458-V46904) ----

func TestD16(t *testing.T) {
	t.Run("V46458", testV46458VerifyTrigger)
	t.Run("V46499", testV46499VerifyShow)
	t.Run("V46533", testV46533VerifyExecute)
	t.Run("V46584", testV46584VerifyExecutionShow)
	t.Run("V46618", testV46618InitTrigger)
	t.Run("V46659", testV46659InitShow)
	t.Run("V46693", testV46693InitExecute)
	t.Run("V46743", testV46743InitExecutionShow)
	t.Run("V46777", testV46777ScanTrigger)
	t.Run("V46819", testV46819ScanShow)
	t.Run("V46853", testV46853ScanExecute)
	t.Run("V46904", testV46904ScanExecutionShow)
	t.Run("V46329", testV46329LocalizeTrigger)
	t.Run("V46380", testV46380LocalizeIndex)
	t.Run("V46424", testV46424LocalizeShow)
	t.Run("auth", testAuth)
	t.Run("localize_switch_and_no_halfwrite", testLocalizeSwitchAndNoHalfWrite)
}

// ---- V46458 POST /admin/annexes/verify (trigger) ----

func testV46458VerifyTrigger(t *testing.T) {
	t.Run("trigger_201_and_preview_read_only", testVerifyTriggerReadOnly)
	t.Run("storage_unreachable_422", testVerifyTriggerStorageUnreachable)
	t.Run("already_running_422", testVerifyTriggerAlreadyRunning)
}

func testVerifyTriggerReadOnly(t *testing.T) {
	svc, ledger, objects, probe := newToolFixture(t)
	seedAnnex(t, ledger, annex.Record{Disk: "s3", Path: "uploads/a.gif", Hash: "h1", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow})
	probe.Put("s3", "uploads/a.gif", 100)
	api := NewAnnexToolApi(svc, fakeActor{id: 7, set: annexCheckSet()})
	r := newToolRouter(api)

	before := ledger.RowCount()
	w, env := do(t, r, http.MethodPost, "/admin/annexes/verify", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	d := dataMap(t, env)
	if d["type"] != "verify" || d["status"] != "queued" {
		t.Fatalf("view = %#v, want queued verify", d)
	}
	if d["candidate_count"] != nil || d["confirm_fingerprint"] != nil {
		t.Fatalf("queued view leaks preview results: %#v", d)
	}
	// 预览触发只写任务行，不改 annex 台账/对象存储。
	if ledger.RowCount() != before {
		t.Fatalf("ledger rows changed from %d to %d", before, ledger.RowCount())
	}
	if objects.Count() != 0 {
		t.Fatalf("object bucket changed: %d objects", objects.Count())
	}
}

func testVerifyTriggerStorageUnreachable(t *testing.T) {
	svc, _, _, probe := newToolFixture(t)
	probe.SetUnreachable(true)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/annexes/verify", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "integrity_storage_unreachable" {
		t.Fatalf("expected integrity_storage_unreachable, got %#v", env)
	}
}

func testVerifyTriggerAlreadyRunning(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	if w, _ := do(t, r, http.MethodPost, "/admin/annexes/verify", ""); w.Code != http.StatusCreated {
		t.Fatalf("first trigger = %d, want 201", w.Code)
	}
	// Second trigger while the first is queued → single-flight 422.
	w, env := do(t, r, http.MethodPost, "/admin/annexes/verify", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second trigger = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "annex_tool_already_running" {
		t.Fatalf("expected annex_tool_already_running, got %#v", env)
	}
}

// ---- V46499 GET /admin/annexes/verify/:id (show) ----

func testV46499VerifyShow(t *testing.T) {
	t.Run("returns_detail", testVerifyShowDetail)
	t.Run("not_found_404", testVerifyShowNotFound)
	t.Run("non_numeric_404", testVerifyShowNonNumeric)
}

func testVerifyShowDetail(t *testing.T) {
	svc, ledger, _, probe := newToolFixture(t)
	seedAnnex(t, ledger, annex.Record{Disk: "s3", Path: "uploads/a.gif", Hash: "h1", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow})
	probe.Put("s3", "uploads/a.gif", 100)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/verify", "")
	id := int64(dataMap(t, env)["id"].(float64))

	w, env := do(t, r, http.MethodGet, "/admin/annexes/verify/"+strconv.FormatInt(id, 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["id"] != float64(id) || d["type"] != "verify" || d["status"] != "queued" {
		t.Fatalf("detail = %#v, want id=%d queued verify", d, id)
	}
	if _, ok := d["created_at"].(string); !ok || d["created_at"] == "" {
		t.Fatalf("created_at = %#v, want datetime string", d["created_at"])
	}
}

func testVerifyShowNotFound(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/annexes/verify/999", "")
	if w.Code != http.StatusNotFound || env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("got %d %#v, want 404 not_found", w.Code, env)
	}
}

func testVerifyShowNonNumeric(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/annexes/verify/abc", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("got %d %#v, want 404 not_found", w.Code, env)
	}
}

// ---- V46533 POST /admin/annexes/verify/execute ----

func testV46533VerifyExecute(t *testing.T) {
	t.Run("full_flow_traceable", testVerifyExecuteFullFlow)
	t.Run("fingerprint_stale_409", testVerifyExecuteFingerprintStale)
	t.Run("preview_not_done_422", testVerifyExecutePreviewNotDone)
	t.Run("invalid_body_422", testVerifyExecuteInvalidBody)
	t.Run("wrong_type_404", testVerifyExecuteWrongType)
}

func testVerifyExecuteFullFlow(t *testing.T) {
	svc, ledger, _, probe := newToolFixture(t)
	missing := seedAnnex(t, ledger, annex.Record{Disk: "s3", Path: "uploads/missing.gif", Hash: "h1", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow})
	healthy := seedAnnex(t, ledger, annex.Record{Disk: "s3", Path: "uploads/healthy.gif", Hash: "h2", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow})
	probe.Put("s3", healthy.Path, 100)
	api := NewAnnexToolApi(svc, fakeActor{id: 42, set: annexCheckSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/verify", "")
	taskID := int64(dataMap(t, env)["id"].(float64))
	fp := completeToolPreview(t, svc, "verify", taskID)

	w, env := do(t, r, http.MethodPost, "/admin/annexes/verify/execute",
		`{"task_id":`+strconv.FormatInt(taskID, 10)+`,"fingerprint":"`+fp+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("execute status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["status"] != "queued" || d["task_id"] != float64(taskID) {
		t.Fatalf("execution view = %#v, want queued task_id=%d", d, taskID)
	}
	if d["created_by"] != float64(42) {
		t.Fatalf("created_by = %#v, want 42", d["created_by"])
	}
	execID := int64(d["id"].(float64))

	// Worker 侧执行后，执行行可回溯：processed/skipped 精确，台账已删除失效行。
	detail := driveToolExecution(t, svc, execID)
	if detail.ProcessedCount == nil || *detail.ProcessedCount != 1 || detail.SkippedCount == nil || *detail.SkippedCount != 0 {
		t.Fatalf("execution counters = processed %v skipped %v, want 1/0", detail.ProcessedCount, detail.SkippedCount)
	}
	if r, _ := ledger.FindByID(context.Background(), missing.ID); r != nil {
		t.Fatalf("missing row %d still present after verify execute", missing.ID)
	}
	if r, _ := ledger.FindByID(context.Background(), healthy.ID); r == nil {
		t.Fatalf("healthy row %d deleted by verify execute", healthy.ID)
	}
}

func testVerifyExecuteFingerprintStale(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/verify", "")
	taskID := int64(dataMap(t, env)["id"].(float64))
	completeToolPreview(t, svc, "verify", taskID)

	w, env := do(t, r, http.MethodPost, "/admin/annexes/verify/execute",
		`{"task_id":`+strconv.FormatInt(taskID, 10)+`,"fingerprint":"`+strings.Repeat("a", 64)+`"}`)
	if w.Code != http.StatusConflict || errData(env) != "annex_tool_fingerprint_stale" {
		t.Fatalf("got %d %#v, want 409 annex_tool_fingerprint_stale", w.Code, env)
	}
}

func testVerifyExecutePreviewNotDone(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/verify", "")
	taskID := int64(dataMap(t, env)["id"].(float64))
	// 预览尚未完成（仍 queued）即提交执行 → 422 preview_not_done。
	w, env := do(t, r, http.MethodPost, "/admin/annexes/verify/execute",
		`{"task_id":`+strconv.FormatInt(taskID, 10)+`,"fingerprint":"`+strings.Repeat("a", 64)+`"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "annex_tool_preview_not_done" {
		t.Fatalf("got %d %#v, want 422 annex_tool_preview_not_done", w.Code, env)
	}
}

func testVerifyExecuteInvalidBody(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	cases := []string{
		`{}`,
		`{"task_id":0,"fingerprint":"` + strings.Repeat("a", 64) + `"}`,
		`{"task_id":1}`,
		`{"task_id":1,"fingerprint":"short"}`,
		`{"task_id":1,"fingerprint":"` + strings.ToUpper(strings.Repeat("a", 64)) + `"}`,
		`{"task_id":"x","fingerprint":"` + strings.Repeat("a", 64) + `"}`,
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/annexes/verify/execute", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %q: got %d %#v, want 422 validation_failed", body, w.Code, env)
		}
	}
}

func testVerifyExecuteWrongType(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	// 用 super 权限触发 init 预览（否则 annex.check 无法触发 init）。
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: superSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/init", "")
	taskID := int64(dataMap(t, env)["id"].(float64))
	// init 预览任务提交给 verify/execute → 404 not_found（type 不符）。
	w, env := do(t, r, http.MethodPost, "/admin/annexes/verify/execute",
		`{"task_id":`+strconv.FormatInt(taskID, 10)+`,"fingerprint":"`+strings.Repeat("a", 64)+`"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("got %d %#v, want 404 not_found", w.Code, env)
	}
}

// ---- V46584 GET /admin/annexes/verify/executions/:id ----

func testV46584VerifyExecutionShow(t *testing.T) {
	t.Run("returns_detail", testVerifyExecutionShowDetail)
	t.Run("not_found_404", testVerifyExecutionShowNotFound)
}

func testVerifyExecutionShowDetail(t *testing.T) {
	svc, ledger, _, _ := newToolFixture(t)
	seedAnnex(t, ledger, annex.Record{Disk: "s3", Path: "uploads/m.gif", Hash: "h1", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow})
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/verify", "")
	taskID := int64(dataMap(t, env)["id"].(float64))
	fp := completeToolPreview(t, svc, "verify", taskID)
	_, env = do(t, r, http.MethodPost, "/admin/annexes/verify/execute",
		`{"task_id":`+strconv.FormatInt(taskID, 10)+`,"fingerprint":"`+fp+`"}`)
	execID := int64(dataMap(t, env)["id"].(float64))
	driveToolExecution(t, svc, execID)

	w, env := do(t, r, http.MethodGet, "/admin/annexes/verify/executions/"+strconv.FormatInt(execID, 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["id"] != float64(execID) || d["status"] != "done" || d["type"] != "verify" {
		t.Fatalf("execution detail = %#v, want done verify", d)
	}
	if d["processed_count"] != float64(1) || d["skipped_count"] != float64(0) {
		t.Fatalf("counters = %#v, want 1/0", d)
	}
	if _, ok := d["confirm_fingerprint"]; ok {
		t.Fatalf("execution detail leaks confirm_fingerprint: %#v", d)
	}
}

func testVerifyExecutionShowNotFound(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/annexes/verify/executions/999", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("got %d %#v, want 404 not_found", w.Code, env)
	}
}

// ---- init (V46618/V46659/V46693/V46743) ----

func testV46618InitTrigger(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexInitSet()})
	r := newToolRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/annexes/init", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if d := dataMap(t, env); d["type"] != "init" || d["status"] != "queued" {
		t.Fatalf("view = %#v, want queued init", d)
	}
	// 权限分离：仅持 annex.check 的角色不能触发 init。
	api2 := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r2 := newToolRouter(api2)
	w, env = do(t, r2, http.MethodPost, "/admin/annexes/init", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("annex.check on init = %d %#v, want 403 forbidden", w.Code, env)
	}
}

func testV46659InitShow(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexInitSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/init", "")
	id := int64(dataMap(t, env)["id"].(float64))
	w, env := do(t, r, http.MethodGet, "/admin/annexes/init/"+strconv.FormatInt(id, 10), "")
	if w.Code != http.StatusOK || dataMap(t, env)["type"] != "init" {
		t.Fatalf("show = %d %#v, want 200 init", w.Code, env)
	}
}

func testV46693InitExecute(t *testing.T) {
	_, ledger, _, probe := newToolFixture(t)
	probe.Put("s3", "uploads/foo.png", 100)
	content := jobsannextool.NewMemoryContentStore()
	content.Seed("vod", 1, map[string]string{"pic": "uploads/foo.png"}, "")
	// 用同一 content store 重建服务（init 扫内容表）。
	svc2 := jobsannextool.NewToolService(ledger, annex.NewMemoryObjectStore(), probe, content, jobsannextool.NewMemoryToolStore(),
		jobsannextool.WithToolNow(fixedClock()), jobsannextool.WithDefaultDisk("s3"),
		jobsannextool.WithToolDiskBaseURL(func(string) string { return "" }))
	api := NewAnnexToolApi(svc2, fakeActor{id: 42, set: annexInitSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/init", "")
	taskID := int64(dataMap(t, env)["id"].(float64))
	fp := completeToolPreview(t, svc2, "init", taskID)
	_, env = do(t, r, http.MethodPost, "/admin/annexes/init/execute",
		`{"task_id":`+strconv.FormatInt(taskID, 10)+`,"fingerprint":"`+fp+`"}`)
	if env.Code != 0 {
		t.Fatalf("init execute code = %d, want 0", env.Code)
	}
	execID := int64(dataMap(t, env)["id"].(float64))
	detail := driveToolExecution(t, svc2, execID)
	if detail.ProcessedCount == nil || *detail.ProcessedCount != 1 {
		t.Fatalf("init processed = %v, want 1", detail.ProcessedCount)
	}
	// 补登台账行：init 写 mid=LegacyUpload(37)、rid=0。
	rows, err := ledger.ListAll(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want 1 (err %v)", len(rows), err)
	}
	if rows[0].MID != annex.MidLegacyUpload || rows[0].Path != "uploads/foo.png" {
		t.Fatalf("inserted row = %+v, want mid=37 path=uploads/foo.png", rows[0])
	}
}

func testV46743InitExecutionShow(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexInitSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/init", "")
	taskID := int64(dataMap(t, env)["id"].(float64))
	fp := completeToolPreview(t, svc, "init", taskID)
	_, env = do(t, r, http.MethodPost, "/admin/annexes/init/execute",
		`{"task_id":`+strconv.FormatInt(taskID, 10)+`,"fingerprint":"`+fp+`"}`)
	execID := int64(dataMap(t, env)["id"].(float64))
	w, env := do(t, r, http.MethodGet, "/admin/annexes/init/executions/"+strconv.FormatInt(execID, 10), "")
	if w.Code != http.StatusOK || dataMap(t, env)["type"] != "init" {
		t.Fatalf("exec show = %d %#v, want 200 init", w.Code, env)
	}
}

// ---- scan (V46777/V46819/V46853/V46904) ----

func testV46777ScanTrigger(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexInitSet()})
	r := newToolRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/annexes/scan", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if d := dataMap(t, env); d["type"] != "scan" || d["status"] != "queued" {
		t.Fatalf("view = %#v, want queued scan", d)
	}
}

func testV46819ScanShow(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexInitSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/scan", "")
	id := int64(dataMap(t, env)["id"].(float64))
	w, env := do(t, r, http.MethodGet, "/admin/annexes/scan/"+strconv.FormatInt(id, 10), "")
	if w.Code != http.StatusOK || dataMap(t, env)["type"] != "scan" {
		t.Fatalf("show = %d %#v, want 200 scan", w.Code, env)
	}
}

func testV46853ScanExecute(t *testing.T) {
	svc, ledger, _, probe := newToolFixture(t)
	probe.Put("s3", "uploads/bar.png", 100)
	api := NewAnnexToolApi(svc, fakeActor{id: 42, set: annexInitSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/scan", "")
	taskID := int64(dataMap(t, env)["id"].(float64))
	fp := completeToolPreview(t, svc, "scan", taskID)
	_, env = do(t, r, http.MethodPost, "/admin/annexes/scan/execute",
		`{"task_id":`+strconv.FormatInt(taskID, 10)+`,"fingerprint":"`+fp+`"}`)
	if env.Code != 0 {
		t.Fatalf("scan execute code = %d, want 0", env.Code)
	}
	execID := int64(dataMap(t, env)["id"].(float64))
	detail := driveToolExecution(t, svc, execID)
	if detail.ProcessedCount == nil || *detail.ProcessedCount != 1 {
		t.Fatalf("scan processed = %v, want 1", detail.ProcessedCount)
	}
	// 补登台账行：scan 写 mid=None(0)。
	rows, err := ledger.ListAll(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want 1 (err %v)", len(rows), err)
	}
	if rows[0].MID != annex.MidNone || rows[0].Path != "uploads/bar.png" {
		t.Fatalf("inserted row = %+v, want mid=0 path=uploads/bar.png", rows[0])
	}
}

func testV46904ScanExecutionShow(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexInitSet()})
	r := newToolRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/annexes/scan", "")
	taskID := int64(dataMap(t, env)["id"].(float64))
	fp := completeToolPreview(t, svc, "scan", taskID)
	_, env = do(t, r, http.MethodPost, "/admin/annexes/scan/execute",
		`{"task_id":`+strconv.FormatInt(taskID, 10)+`,"fingerprint":"`+fp+`"}`)
	execID := int64(dataMap(t, env)["id"].(float64))
	w, env := do(t, r, http.MethodGet, "/admin/annexes/scan/executions/"+strconv.FormatInt(execID, 10), "")
	if w.Code != http.StatusOK || dataMap(t, env)["type"] != "scan" {
		t.Fatalf("exec show = %d %#v, want 200 scan", w.Code, env)
	}
}

// ---- authorization ----

func testAuth(t *testing.T) {
	t.Run("default_deny_nil_actor", testAuthDefaultDeny)
	t.Run("resolve_error_401", testAuthResolveError)
	t.Run("wrong_point_403", testAuthWrongPoint)
}

func testAuthDefaultDeny(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, nil)
	r := newToolRouter(api)

	for _, p := range []string{"/admin/annexes/verify", "/admin/annexes/init", "/admin/annexes/scan"} {
		w, env := do(t, r, http.MethodPost, p, "")
		if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
			t.Fatalf("nil actor %s = %d %#v, want 403 forbidden", p, w.Code, env)
		}
	}
}

func testAuthResolveError(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	api := NewAnnexToolApi(svc, fakeActor{err: errors.New("no identity")})
	r := newToolRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/annexes/verify", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("resolve error = %d %#v, want 401 unauthorized", w.Code, env)
	}
}

func testAuthWrongPoint(t *testing.T) {
	svc, _, _, _ := newToolFixture(t)
	// annex.check 只授权 verify；对 init 端点必须 403。
	api := NewAnnexToolApi(svc, fakeActor{id: 1, set: annexCheckSet()})
	r := newToolRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/annexes/init", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("annex.check on init = %d %#v, want 403", w.Code, env)
	}
	// verify 自身授权。
	if w, _ := do(t, r, http.MethodPost, "/admin/annexes/verify", ""); w.Code != http.StatusCreated {
		t.Fatalf("verify with annex.check = %d, want 201", w.Code)
	}
}

// ---- localize (V46329/V46380/V46424 + 切引用/无半截) ----

func newLocalizeFixture(t *testing.T) (*jobsannextool.LocalizeService, *jobsannextool.MemoryLedger, *annex.Service, *jobsannextool.MemoryContentStore, *jobsannextool.MemoryImageFetcher) {
	t.Helper()
	ledger := jobsannextool.NewMemoryLedger()
	objects := annex.NewMemoryObjectStore()
	annexSvc := annex.New(ledger, objects, annex.WithNow(fixedClock()))
	fetcher := jobsannextool.NewMemoryImageFetcher()
	content := jobsannextool.NewMemoryContentStore()
	store := jobsannextool.NewMemoryLocalizeStore()
	failures := jobsannextool.NewMemoryFailures()
	svc := jobsannextool.NewLocalizeService(fetcher, annexSvc, content, store, failures, jobsannextool.WithLocalizeNow(fixedClock()))
	return svc, ledger, annexSvc, content, fetcher
}

func testV46329LocalizeTrigger(t *testing.T) {
	t.Run("trigger_201", testLocalizeTrigger201)
	t.Run("invalid_input_422", testLocalizeTriggerInvalidInput)
	t.Run("mid_not_supported_422", testLocalizeTriggerMidNotSupported)
	t.Run("already_running_422", testLocalizeTriggerAlreadyRunning)
}

func testLocalizeTrigger201(t *testing.T) {
	svc, _, _, _, _ := newLocalizeFixture(t)
	api := NewLocalizeApi(svc, fakeActor{id: 7, set: localizeSet()})
	r := newLocalizeRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/images/localize",
		`{"mid":1,"field":"pic","scope":"all","mode":"all"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["status"] != "queued" || d["mid"] != float64(1) || d["field"] != "pic" {
		t.Fatalf("view = %#v, want queued mid=1 pic", d)
	}
}

func testLocalizeTriggerInvalidInput(t *testing.T) {
	svc, _, _, _, _ := newLocalizeFixture(t)
	api := NewLocalizeApi(svc, fakeActor{id: 1, set: localizeSet()})
	r := newLocalizeRouter(api)

	cases := []string{
		`{}`,
		`{"mid":0,"field":"pic","scope":"all","mode":"all"}`,
		`{"mid":1,"field":"bogus","scope":"all","mode":"all"}`,
		`{"mid":1,"field":"pic","scope":"bogus","mode":"all"}`,
		`{"mid":1,"field":"pic","scope":"all","mode":"bogus"}`,
		`{"mid":1,"field":"pic","scope":"date","mode":"all"}`,
		`{"mid":1,"field":"pic","scope":"date","date":"2026-13-40","mode":"all"}`,
		`{"mid":1,"field":"pic","scope":"date","date":"not-a-date","mode":"all"}`,
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/images/localize", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %q: got %d %#v, want 422 validation_failed", body, w.Code, env)
		}
	}
}

func testLocalizeTriggerMidNotSupported(t *testing.T) {
	svc, _, _, _, _ := newLocalizeFixture(t)
	api := NewLocalizeApi(svc, fakeActor{id: 1, set: localizeSet()})
	r := newLocalizeRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/images/localize",
		`{"mid":12,"field":"pic","scope":"all","mode":"all"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("mid=12 (manga, 不在白名单) = %d %#v, want 422 validation_failed", w.Code, env)
	}
}

func testLocalizeTriggerAlreadyRunning(t *testing.T) {
	svc, _, _, _, _ := newLocalizeFixture(t)
	api := NewLocalizeApi(svc, fakeActor{id: 1, set: localizeSet()})
	r := newLocalizeRouter(api)

	if w, _ := do(t, r, http.MethodPost, "/admin/images/localize", `{"mid":1,"field":"pic","scope":"all","mode":"all"}`); w.Code != http.StatusCreated {
		t.Fatalf("first trigger = %d, want 201", w.Code)
	}
	w, env := do(t, r, http.MethodPost, "/admin/images/localize", `{"mid":1,"field":"pic","scope":"all","mode":"all"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "image_localize_already_running" {
		t.Fatalf("second trigger = %d %#v, want 422 image_localize_already_running", w.Code, env)
	}
}

func testV46380LocalizeIndex(t *testing.T) {
	svc, _, _, _, _ := newLocalizeFixture(t)
	api := NewLocalizeApi(svc, fakeActor{id: 1, set: localizeSet()})
	r := newLocalizeRouter(api)

	do(t, r, http.MethodPost, "/admin/images/localize", `{"mid":1,"field":"pic","scope":"all","mode":"all"}`)
	w, env := do(t, r, http.MethodGet, "/admin/images/localize", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	items, ok := d["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("items = %#v, want 1", d["items"])
	}
	pg, ok := d["pagination"].(map[string]any)
	if !ok || pg["total"] != float64(1) || pg["page"] != float64(1) {
		t.Fatalf("pagination = %#v, want total=1 page=1", d["pagination"])
	}
	// 分页边界反例。
	w, env = do(t, r, http.MethodGet, "/admin/images/localize?page=0", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("page=0 = %d %#v, want 422", w.Code, env)
	}
}

func testV46424LocalizeShow(t *testing.T) {
	svc, _, _, _, _ := newLocalizeFixture(t)
	api := NewLocalizeApi(svc, fakeActor{id: 1, set: localizeSet()})
	r := newLocalizeRouter(api)

	_, env := do(t, r, http.MethodPost, "/admin/images/localize", `{"mid":1,"field":"pic","scope":"all","mode":"all"}`)
	id := int64(dataMap(t, env)["id"].(float64))
	w, env := do(t, r, http.MethodGet, "/admin/images/localize/"+strconv.FormatInt(id, 10), "")
	if w.Code != http.StatusOK || dataMap(t, env)["id"] != float64(id) {
		t.Fatalf("show = %d %#v, want 200 id=%d", w.Code, env, id)
	}
	// 404 反例。
	w, env = do(t, r, http.MethodGet, "/admin/images/localize/999", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("missing = %d %#v, want 404 not_found", w.Code, env)
	}
}

// testLocalizeSwitchAndNoHalfWrite drives the worker-side execute for the HTTP
// triggered task and asserts the acceptance properties: a successful fetch
// switches the content field to the local annex path and adds a ledger row; a
// failed fetch writes nothing (no ledger row, field unchanged).
func testLocalizeSwitchAndNoHalfWrite(t *testing.T) {
	t.Run("success_switches_reference", func(t *testing.T) {
		svc, ledger, _, content, fetcher := newLocalizeFixture(t)
		content.Seed("vod", 1, map[string]string{"pic": "http://remote/img.png"}, "")
		fetcher.Set("http://remote/img.png", jobsannextool.FetchedImage{Data: []byte("img"), MIME: "image/png", Ext: "png"})
		api := NewLocalizeApi(svc, fakeActor{id: 1, set: localizeSet()})
		r := newLocalizeRouter(api)

		_, env := do(t, r, http.MethodPost, "/admin/images/localize", `{"mid":1,"field":"pic","scope":"all","mode":"all"}`)
		id := int64(dataMap(t, env)["id"].(float64))

		if out, _ := svc.Claim(context.Background(), id); out != jobsannextool.ClaimedFresh {
			t.Fatalf("claim = %v, want ClaimedFresh", out)
		}
		if err := svc.Execute(context.Background(), id); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if err := svc.MarkDone(context.Background(), id); err != nil {
			t.Fatalf("mark done: %v", err)
		}

		rows, _ := content.Rows(context.Background(), "vod")
		if len(rows) != 1 || strings.HasPrefix(rows[0].Pics["pic"], "http") {
			t.Fatalf("pic = %#v, want local annex path", rows)
		}
		if n := ledger.RowCount(); n != 1 {
			t.Fatalf("ledger rows = %d, want 1 (台账切换引用)", n)
		}
	})

	t.Run("fetch_failure_no_half_write", func(t *testing.T) {
		svc, ledger, _, content, fetcher := newLocalizeFixture(t)
		content.Seed("vod", 1, map[string]string{"pic": "http://remote/fail.png"}, "")
		fetcher.SetFail("http://remote/fail.png", errors.New("boom"))
		api := NewLocalizeApi(svc, fakeActor{id: 1, set: localizeSet()})
		r := newLocalizeRouter(api)

		_, env := do(t, r, http.MethodPost, "/admin/images/localize", `{"mid":1,"field":"pic","scope":"all","mode":"all"}`)
		id := int64(dataMap(t, env)["id"].(float64))

		if out, _ := svc.Claim(context.Background(), id); out != jobsannextool.ClaimedFresh {
			t.Fatalf("claim = %v", out)
		}
		if err := svc.Execute(context.Background(), id); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if err := svc.MarkDone(context.Background(), id); err != nil {
			t.Fatalf("mark done: %v", err)
		}

		rows, _ := content.Rows(context.Background(), "vod")
		if len(rows) != 1 || rows[0].Pics["pic"] != "http://remote/fail.png" {
			t.Fatalf("pic = %#v, want unchanged remote URL (无半截)", rows)
		}
		if n := ledger.RowCount(); n != 0 {
			t.Fatalf("ledger rows = %d, want 0 (抓取失败不落台账)", n)
		}
	})
}
