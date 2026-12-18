// Package annextool is the HTTP adapter for the D16 附件台账工具 slice
// (16-jobs.md A 核心功能; reference/raw/routes.tsv 601-612). It maps the
// already-implemented AnnexToolService (server/service/jobs/annextool,
// TriggerPreview/SubmitExecution/ExecutionDetail/PreviewDetail) to the
// /admin/annexes/{verify|init|scan} route family:
//
//	POST /admin/annexes/verify                 触发核对预览 (annex.manage|annex.check)
//	GET  /admin/annexes/verify/:id             预览任务详情 (annex.manage|annex.check)
//	POST /admin/annexes/verify/execute         发起核对执行 (annex.manage|annex.check)
//	GET  /admin/annexes/verify/executions/:id  执行任务详情 (annex.manage|annex.check)
//	POST /admin/annexes/init                   触发重建预览 (annex.manage|annex.init)
//	GET  /admin/annexes/init/:id               预览任务详情 (annex.manage|annex.init)
//	POST /admin/annexes/init/execute           发起重建执行 (annex.manage|annex.init)
//	GET  /admin/annexes/init/executions/:id    执行任务详情 (annex.manage|annex.init)
//	POST /admin/annexes/scan                   触发扫存储预览 (annex.manage|annex.init)
//	GET  /admin/annexes/scan/:id               预览任务详情 (annex.manage|annex.init)
//	POST /admin/annexes/scan/execute           发起扫存储执行 (annex.manage|annex.init)
//	GET  /admin/annexes/scan/executions/:id    执行任务详情 (annex.manage|annex.init)
//
// 权限点：verify 三端点共用 `annex.manage|annex.check`，init/scan 共用
// `annex.manage|annex.init`（v11 route.php:1820-1844）。三个点都展开到各自
// 端点的 (path, method) 策略，本适配器只声明每个端点的规范动作并做 coarse
// 检查——角色持有任一授权点即在其 Casbin 集合中携带对应动作，`annex.manage`
// 与 `annex.check`/`annex.init` 因此都覆盖到。权限检查在任何 Service 调用
// 之前，拒绝的请求不查库、不建任务行（权限拒绝不查库、错误角色无副作用）。
// 默认拒绝：nil ActorResolver 拒绝一切请求。
//
// 预览只读：触发预览仅写入自己的 annex_tool_task 行，不改 annex/内容表/
// 对象存储；真正的候选行计算在异步 worker 里由 RunPreview/CompletePreview
// 完成。执行按 id 游标分批、逐行复核后再写（详见 service/jobs/annextool
// Execute），抓取/写入失败不落半截——这些语义都在服务层，本适配器只做
// 「校验形状 → 调 Service → 出参」，不重实现业务逻辑。
//
// 本文件不把路由挂进全局 router（共享接线归整合人）；InitAnnexToolRouter
// 暴露路由组供挂载与测试。命名权限点声明（annex.manage/annex.check/
// annex.init → 动作集）与生产 ActorResolver 在整合人的 router 包里，同
// SchedulePoints/BackupApi 的写法。
//
// DTO 映射：service 哨兵错误经 Code 映射为 v11 机器码与状态码——
// annex_tool_fingerprint_stale → 409、annex_tool_preview_not_done /
// annex_tool_already_running / integrity_storage_unreachable /
// validation_failed → 422、not_found → 404、forbidden → 403、未登录 → 401；
// 未知错误 → 500。
package annextool

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobsannextool "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annextool"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// v11 routes.tsv 601-612 (app/admin/route/route.php:1820-1844). verify carries
// the annex.manage|annex.check points; init/scan carry annex.manage|
// annex.init. A super-admin (Wildcard) authorizes all of them via Set.Allows.
var (
	// verify (annex.manage|annex.check)
	verifyActionTrigger  = permissions.Action{Path: "/admin/annexes/verify", Method: http.MethodPost}
	verifyActionShow     = permissions.Action{Path: "/admin/annexes/verify/:id", Method: http.MethodGet}
	verifyActionExecute  = permissions.Action{Path: "/admin/annexes/verify/execute", Method: http.MethodPost}
	verifyActionExecShow = permissions.Action{Path: "/admin/annexes/verify/executions/:id", Method: http.MethodGet}
	// init (annex.manage|annex.init)
	initActionTrigger  = permissions.Action{Path: "/admin/annexes/init", Method: http.MethodPost}
	initActionShow     = permissions.Action{Path: "/admin/annexes/init/:id", Method: http.MethodGet}
	initActionExecute  = permissions.Action{Path: "/admin/annexes/init/execute", Method: http.MethodPost}
	initActionExecShow = permissions.Action{Path: "/admin/annexes/init/executions/:id", Method: http.MethodGet}
	// scan (annex.manage|annex.init)
	scanActionTrigger  = permissions.Action{Path: "/admin/annexes/scan", Method: http.MethodPost}
	scanActionShow     = permissions.Action{Path: "/admin/annexes/scan/:id", Method: http.MethodGet}
	scanActionExecute  = permissions.Action{Path: "/admin/annexes/scan/execute", Method: http.MethodPost}
	scanActionExecShow = permissions.Action{Path: "/admin/annexes/scan/executions/:id", Method: http.MethodGet}
)

// timeLayout is the v11 datetime string for annex_tool_task/_execution and
// image_localize_task timestamps (PHP date('Y-m-d H:i:s')).
const timeLayout = "2006-01-02 15:04:05"

// fingerprintRe is the v11 AdminAnnexToolExecuteValidate rule: fingerprint must
// be a 64-char lowercase hex string (sha256). The format check lives here (the
// controller/validate layer); the semantic constant-time comparison against the
// recomputed preview fingerprint lives in the service (SubmitExecution →
// ErrFingerprintStale).
var fingerprintRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// toolSpec binds one tool's type literal to its four endpoint actions.
type toolSpec struct {
	typ      string
	trigger  permissions.Action
	show     permissions.Action
	execute  permissions.Action
	execShow permissions.Action
}

// The three tool specs, keyed by the service's exported type literals.
var (
	verifySpec = toolSpec{typ: jobsannextool.TypeVerify, trigger: verifyActionTrigger, show: verifyActionShow, execute: verifyActionExecute, execShow: verifyActionExecShow}
	initSpec   = toolSpec{typ: jobsannextool.TypeInit, trigger: initActionTrigger, show: initActionShow, execute: initActionExecute, execShow: initActionExecShow}
	scanSpec   = toolSpec{typ: jobsannextool.TypeScan, trigger: scanActionTrigger, show: scanActionShow, execute: scanActionExecute, execShow: scanActionExecShow}
)

// AnnexToolService is the minimal slice of *jobsannextool.AnnexToolService this
// adapter needs. The concrete service satisfies it; the worker-side RunPreview/
// CompletePreview/Execute/Claim* methods are not exercised by the HTTP layer.
type AnnexToolService interface {
	TriggerPreview(ctx context.Context, typ string, requestedBy int64) (jobsannextool.TaskView, error)
	PreviewDetail(ctx context.Context, id int64) (jobsannextool.TaskView, error)
	SubmitExecution(ctx context.Context, typ string, taskID int64, fingerprint string, createdBy int64) (jobsannextool.ExecView, error)
	ExecutionDetail(ctx context.Context, id int64) (jobsannextool.ExecView, error)
}

// AnnexToolApi is the HTTP adapter for the /admin/annexes/{verify|init|scan}
// route family.
type AnnexToolApi struct {
	svc   AnnexToolService
	actor ActorResolver
}

// NewAnnexToolApi builds the adapter. svc and actor are required; a nil actor
// denies every request (default deny), and a nil svc is a programming error
// surfaced as 500 on first use.
func NewAnnexToolApi(svc AnnexToolService, actor ActorResolver) *AnnexToolApi {
	return &AnnexToolApi{svc: svc, actor: actor}
}

// InitAnnexToolRouter mounts the /admin/annexes/{verify|init|scan} route family
// (reference/raw/routes.tsv 601-612) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitAnnexToolRouter(group *gin.RouterGroup, api *AnnexToolApi) {
	group.POST("annexes/verify", api.Verify)
	group.GET("annexes/verify/:id", api.VerifyShow)
	group.POST("annexes/verify/execute", api.VerifyExecute)
	group.GET("annexes/verify/executions/:id", api.VerifyExecutionShow)

	group.POST("annexes/init", api.Init)
	group.GET("annexes/init/:id", api.InitShow)
	group.POST("annexes/init/execute", api.InitExecute)
	group.GET("annexes/init/executions/:id", api.InitExecutionShow)

	group.POST("annexes/scan", api.Scan)
	group.GET("annexes/scan/:id", api.ScanShow)
	group.POST("annexes/scan/execute", api.ScanExecute)
	group.GET("annexes/scan/executions/:id", api.ScanExecutionShow)
}

// ---- handlers (one per route, all delegating to the shared toolSpec paths) ----

// Verify handles POST /admin/annexes/verify.
func (a *AnnexToolApi) Verify(c *gin.Context) { a.trigger(c, verifySpec) }

// VerifyShow handles GET /admin/annexes/verify/:id.
func (a *AnnexToolApi) VerifyShow(c *gin.Context) { a.show(c, verifySpec) }

// VerifyExecute handles POST /admin/annexes/verify/execute.
func (a *AnnexToolApi) VerifyExecute(c *gin.Context) { a.execute(c, verifySpec) }

// VerifyExecutionShow handles GET /admin/annexes/verify/executions/:id.
func (a *AnnexToolApi) VerifyExecutionShow(c *gin.Context) { a.executionShow(c, verifySpec) }

// Init handles POST /admin/annexes/init.
func (a *AnnexToolApi) Init(c *gin.Context) { a.trigger(c, initSpec) }

// InitShow handles GET /admin/annexes/init/:id.
func (a *AnnexToolApi) InitShow(c *gin.Context) { a.show(c, initSpec) }

// InitExecute handles POST /admin/annexes/init/execute.
func (a *AnnexToolApi) InitExecute(c *gin.Context) { a.execute(c, initSpec) }

// InitExecutionShow handles GET /admin/annexes/init/executions/:id.
func (a *AnnexToolApi) InitExecutionShow(c *gin.Context) { a.executionShow(c, initSpec) }

// Scan handles POST /admin/annexes/scan.
func (a *AnnexToolApi) Scan(c *gin.Context) { a.trigger(c, scanSpec) }

// ScanShow handles GET /admin/annexes/scan/:id.
func (a *AnnexToolApi) ScanShow(c *gin.Context) { a.show(c, scanSpec) }

// ScanExecute handles POST /admin/annexes/scan/execute.
func (a *AnnexToolApi) ScanExecute(c *gin.Context) { a.execute(c, scanSpec) }

// ScanExecutionShow handles GET /admin/annexes/scan/executions/:id.
func (a *AnnexToolApi) ScanExecutionShow(c *gin.Context) { a.executionShow(c, scanSpec) }

// trigger registers a queued preview task (v11 AnnexTool::trigger): the service
// pings storage (422 on unreachable), enforces the global single-flight, then
// inserts a queued task row. The preview itself is read-only and runs
// asynchronously; this endpoint changes no annex/content/storage data. 201.
func (a *AnnexToolApi) trigger(c *gin.Context, spec toolSpec) {
	actorID, ok := authorize(a.actor, c, spec.trigger)
	if !ok {
		return
	}
	view, err := a.svc.TriggerPreview(c.Request.Context(), spec.typ, int64(actorID))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toTaskView(view), Msg: "成功"})
}

// show returns a preview task detail plus its first candidate rows (v11
// AnnexTool::show).
func (a *AnnexToolApi) show(c *gin.Context, spec toolSpec) {
	if _, ok := authorize(a.actor, c, spec.show); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	view, err := a.svc.PreviewDetail(c.Request.Context(), id)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	response.OkWithData(toTaskView(view), c)
}

// execute registers a queued execution for a done preview (v11
// AnnexTool::executeSubmit): the preview must be done with a matching
// fingerprint (409 on stale), storage reachable, and no task running. The real
// mutation runs asynchronously; this endpoint creates only the execution row.
// 201.
func (a *AnnexToolApi) execute(c *gin.Context, spec toolSpec) {
	actorID, ok := authorize(a.actor, c, spec.execute)
	if !ok {
		return
	}
	taskID, fingerprint, ok := bindExecute(c)
	if !ok {
		return
	}
	view, err := a.svc.SubmitExecution(c.Request.Context(), spec.typ, taskID, fingerprint, int64(actorID))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toExecView(view), Msg: "成功"})
}

// executionShow returns an execution row (v11 AnnexTool::executionShow).
func (a *AnnexToolApi) executionShow(c *gin.Context, spec toolSpec) {
	if _, ok := authorize(a.actor, c, spec.execShow); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	view, err := a.svc.ExecutionDetail(c.Request.Context(), id)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	response.OkWithData(toExecView(view), c)
}

// ---- wire views (v11 AnnexToolService response shapes) ----

// candidateRowView is one annex_tool_task_row (v11 previewDetail rows item).
type candidateRowView struct {
	ID      int64  `json:"id"`
	AnnexID *int64 `json:"annex_id"`
	Disk    string `json:"disk"`
	Path    string `json:"path"`
}

// taskView is the preview task detail/progress shape (v11
// AnnexToolService::previewDetail). confirm_fingerprint/error_message are null
// until the preview finishes or fails; candidate_count is null until done.
type taskView struct {
	ID                 int64              `json:"id"`
	Type               string             `json:"type"`
	Status             string             `json:"status"`
	CandidateCount     *int64             `json:"candidate_count"`
	Truncated          bool               `json:"truncated"`
	ConfirmFingerprint *string            `json:"confirm_fingerprint"`
	ErrorMessage       *string            `json:"error_message"`
	CreatedAt          string             `json:"created_at"`
	StartedAt          *string            `json:"started_at"`
	FinishedAt         *string            `json:"finished_at"`
	Rows               []candidateRowView `json:"rows"`
}

// execView is the execution detail/progress shape (v11
// AnnexToolService::executionDetail). confirm_fingerprint is deliberately NOT
// exposed — v11 executionDetail omits it, the response only carries the row id
// and counters.
type execView struct {
	ID                  int64   `json:"id"`
	Type                string  `json:"type"`
	Status              string  `json:"status"`
	TaskID              int64   `json:"task_id"`
	TotalCandidateCount int     `json:"total_candidate_count"`
	ProcessedCount      *int    `json:"processed_count"`
	SkippedCount        *int    `json:"skipped_count"`
	ErrorMessage        *string `json:"error_message"`
	CreatedBy           *int64  `json:"created_by"`
	CreatedAt           string  `json:"created_at"`
	StartedAt           *string `json:"started_at"`
	FinishedAt          *string `json:"finished_at"`
}

func toTaskView(t jobsannextool.TaskView) taskView {
	rows := make([]candidateRowView, 0, len(t.Rows))
	for _, r := range t.Rows {
		rows = append(rows, candidateRowView{ID: r.ID, AnnexID: r.AnnexID, Disk: r.Disk, Path: r.Path})
	}
	return taskView{
		ID:                 t.ID,
		Type:               t.Type,
		Status:             t.Status.String(),
		CandidateCount:     t.CandidateCount,
		Truncated:          t.Truncated,
		ConfirmFingerprint: emptyToNull(t.ConfirmFingerprint),
		ErrorMessage:       emptyToNull(t.ErrorMessage),
		CreatedAt:          fmtTime(t.CreatedAt),
		StartedAt:          fmtTimePtr(t.StartedAt),
		FinishedAt:         fmtTimePtr(t.FinishedAt),
		Rows:               rows,
	}
}

func toExecView(e jobsannextool.ExecView) execView {
	return execView{
		ID:                  e.ID,
		Type:                e.Type,
		Status:              e.Status.String(),
		TaskID:              e.TaskID,
		TotalCandidateCount: e.TotalCandidateCount,
		ProcessedCount:      e.ProcessedCount,
		SkippedCount:        e.SkippedCount,
		ErrorMessage:        emptyToNull(e.ErrorMessage),
		CreatedBy:           e.CreatedBy,
		CreatedAt:           fmtTime(e.CreatedAt),
		StartedAt:           fmtTimePtr(e.StartedAt),
		FinishedAt:          fmtTimePtr(e.FinishedAt),
	}
}

// ---- shared authorization / binding / response helpers ----

// authorize resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the store (权限拒绝不查库) and never creates a task row. It
// returns false after writing the failure response.
func authorize(actor ActorResolver, c *gin.Context, action permissions.Action) (uint, bool) {
	if actor == nil {
		writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	id, set, err := actor.Resolve(c)
	if err != nil {
		writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, false
	}
	if set == nil || !set.Allows(action) {
		writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	return id, true
}

// bindExecute parses the POST /admin/annexes/{verify|init|scan}/execute body
// per AdminAnnexToolExecuteValidate: task_id (positive int) and fingerprint
// (64-char lowercase hex) are required; any other shape is 422
// validation_failed.
func bindExecute(c *gin.Context) (taskID int64, fingerprint string, ok bool) {
	body, ok := readBody(c)
	if !ok {
		return 0, "", false
	}
	if taskID, ok = requiredPositiveInt(c, body, "task_id"); !ok {
		return 0, "", false
	}
	raw, present := body["fingerprint"]
	if !present || isJSONNull(raw) {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || !fingerprintRe.MatchString(s) {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, "", false
	}
	return taskID, s, true
}

// pathID parses and validates the :id path parameter. A non-numeric or
// non-positive id is 404 not_found (v11 route pattern \d+ → no route match).
func pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		writeError(c, http.StatusNotFound, "not_found", "任务不存在")
		return 0, false
	}
	return n, true
}

// writeServiceError maps the jobs/annextool service sentinel errors to v11
// machine codes and HTTP statuses, then emits the GVA code/data/msg envelope.
// Unknown errors map to 500 (never a false business rejection).
func writeServiceError(c *gin.Context, err error) {
	code := jobsannextool.Code(err)
	if code == "" {
		writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	status, msg := serviceErrorDetail(code)
	writeError(c, status, code, msg)
}

// serviceErrorDetail returns the (HTTP status, human message) for a known
// machine code.
func serviceErrorDetail(code string) (int, string) {
	switch code {
	case jobsannextool.CodeNotFound:
		return http.StatusNotFound, "任务不存在"
	case jobsannextool.CodeFingerprintStale:
		return http.StatusConflict, "数据已变化，请重新预览"
	case jobsannextool.CodePreviewNotDone:
		return http.StatusUnprocessableEntity, "预览任务未完成"
	case jobsannextool.CodeToolAlreadyRunning:
		return http.StatusUnprocessableEntity, "已有附件台账任务运行中"
	case jobsannextool.CodeStorageUnreachable:
		return http.StatusUnprocessableEntity, "存储不可达"
	case jobsannextool.CodeLocalizeAlreadyRunning:
		return http.StatusUnprocessableEntity, "已有图片本地化任务运行中"
	case jobsannextool.CodeValidationFailed:
		return http.StatusUnprocessableEntity, "参数校验失败"
	default:
		return http.StatusInternalServerError, "内部错误"
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors api/v1/jobs/backup
// and datareplace).
func writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// fmtTime formats a time.Time as the v11 datetime string, or "" for the zero
// time.
func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(timeLayout)
}

// fmtTimePtr formats a *time.Time as the v11 datetime string, or nil.
func fmtTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(timeLayout)
	return &s
}

// emptyToNull maps an empty string to JSON null (v11 nullable string columns
// come back as null, not "").
func emptyToNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
