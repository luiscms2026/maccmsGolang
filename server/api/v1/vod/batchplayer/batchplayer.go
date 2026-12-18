// Package batchplayer is the HTTP adapter for the D02 批量播放源标识替换
// endpoints (02-vod.md; v11 app/admin/controller/BatchPlayer.php,
// reference/raw/routes.tsv lines 456–457):
//
//	POST /admin/batch-player/preview   data.batch_player — read-only hit count
//	    + fingerprint over the vod_play_source / vod_down_source `flag`/`server`
//	    columns that match `old` (trace.tsv V05197).
//	POST /admin/batch-player           data.batch_player — recompute the
//	    fingerprint, hash_equals-compare it with the client's, then register one
//	    task row per target table and enqueue data.replace; a stale fingerprint
//	    is 409 data_replace_fingerprint_stale with NO task row (trace.tsv V05243).
//
// It wires the already-delivered service methods (server/service/jobs/datareplace
// PreviewPlayer / SubmitPlayer) to gin. The service owns the whole two-phase
// replace lifecycle, the data_replace_task / data_replace_task_row tables and the
// data.replace queue delivery; this package only maps the HTTP request/response
// and the `data.batch_player` permission point. It deliberately does NOT own the
// generic /admin/data-replace route family — that lives in
// api/v1/jobs/datareplace — but both share the same task table, with `kind`
// distinguishing a batch_player task from a data_replace task.
//
// 权限点独立为 `data.batch_player`（v11 BatchPlayer 控制器文档）：批量改
// 播放源 flag/server 会直接影响全站播放线路可用性，风险面与通用文字替换
// （data.replace）不同。The permission check runs before any service call, so a
// denied request never reaches the store (权限拒绝不查库) and never enqueues a
// job (错误角色无副作用). Authorization defaults to deny: a nil ActorResolver
// rejects every request, and an actor with an empty or insufficient permission
// set is refused.
//
// This file does not register routes into the global router (shared wiring stays
// with the integrator); InitRouter exposes the route group for mounting and
// tests. The named permission-point declaration (data.batch_player → action set)
// and the production ActorResolver live in the integrator's router package,
// exactly as DataReplaceApi / BackupApi do.
package batchplayer

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobsdatareplace "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/datareplace"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// v11 routes.tsv 456–457 (app/admin/route/route.php:1353,1355). Both endpoints
// share the single data.batch_player point. A super-admin (Wildcard) authorizes
// both via Set.Allows.
var (
	batchPlayerActionPreview = permissions.Action{Path: "/admin/batch-player/preview", Method: http.MethodPost}
	batchPlayerActionSubmit  = permissions.Action{Path: "/admin/batch-player", Method: http.MethodPost}
)

// codeRe is the v11 `code` shape rule (AdminBatchPlayerPreviewValidate /
// AdminBatchPlayerSubmitValidate, docs/contracts/conventions.md 阶段 2A): old/new
// must match ^[A-Za-z0-9_-]{1,30}$.
var codeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,30}$`)

// fingerprintRe is the v11 fingerprint rule (same as AdminDataReplaceSubmit
// Validate): a 64-char lowercase hex string (sha256). The format check lives here
// (the controller/validate layer); the semantic constant-time comparison against
// the recomputed scan lives in the service (SubmitPlayer → ErrFingerprintStale).
var fingerprintRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// playerFields are the accepted `field` literals (v11 in:flag,server).
var playerFields = map[string]bool{"flag": true, "server": true}

// playerTargets are the accepted `target` literals (v11 in:all,play,down). The
// default when absent is "all".
var playerTargets = map[string]bool{"all": true, "play": true, "down": true}

// timeLayout is the v11 datetime string for data_replace_task timestamps
// (PHP date('Y-m-d H:i:s')).
const timeLayout = "2006-01-02 15:04:05"

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// BatchPlayerService is the minimal slice of jobsdatareplace.Service this
// adapter needs. A concrete *jobsdatareplace.Service satisfies it.
type BatchPlayerService interface {
	PreviewPlayer(ctx context.Context, field, old, target string) (jobsdatareplace.Preview, error)
	SubmitPlayer(ctx context.Context, field, old, new, fingerprint string, createdBy *uint64, target string) (jobsdatareplace.TaskView, error)
}

// BatchPlayerApi is the HTTP adapter for the /admin/batch-player route family.
type BatchPlayerApi struct {
	svc   BatchPlayerService
	actor ActorResolver
}

// NewBatchPlayerApi builds the adapter. svc and actor are required; a nil actor
// denies every request (default deny), and a nil svc is a programming error
// surfaced as 500 on first use.
func NewBatchPlayerApi(svc BatchPlayerService, actor ActorResolver) *BatchPlayerApi {
	return &BatchPlayerApi{svc: svc, actor: actor}
}

// InitRouter mounts the /admin/batch-player route family (reference/raw/
// routes.tsv 456–457) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitRouter(group *gin.RouterGroup, api *BatchPlayerApi) {
	group.POST("batch-player/preview", api.Preview)
	group.POST("batch-player", api.Submit)
}

// ---- wire views (v11 BatchPlayer response shapes) ----

// sampleView is one preview sample row (id + truncated value, v11 buildPreview).
type sampleView struct {
	ID    uint64 `json:"id"`
	Value string `json:"value"`
}

// previewView is the read-only preview response (v11 buildPreview /
// previewPlayer): table is the single target table, or the two table names
// joined by ',' for target=all.
type previewView struct {
	Table        string       `json:"table"`
	Field        string       `json:"field"`
	MatchMode    string       `json:"match_mode"`
	Search       string       `json:"search"`
	MatchedCount int          `json:"matched_count"`
	Fingerprint  string       `json:"fingerprint"`
	Sample       []sampleView `json:"sample"`
}

// rowView is one data_replace_task_row snapshot (v11 detail rows item).
type rowView struct {
	RowID        uint64  `json:"row_id"`
	Status       string  `json:"status"`
	OldValue     string  `json:"old_value"`
	CurrentValue *string `json:"current_value"`
}

// taskView is the submit/detail shape (v11 DataReplaceTaskService::detail). For
// target=all the submit response additionally carries `task_ids` (one id per
// registered table); for single-table submits it is absent (v11 submitPlayer).
// Times are v11 datetime strings; filters is the decoded JSON object or null.
type taskView struct {
	ID            uint64         `json:"id"`
	Kind          string         `json:"kind"`
	Status        string         `json:"status"`
	Table         string         `json:"table"`
	Field         string         `json:"field"`
	MatchMode     string         `json:"match_mode"`
	Search        string         `json:"search"`
	Replace       string         `json:"replace"`
	Filters       map[string]any `json:"filters"`
	MatchedCount  int64          `json:"matched_count"`
	ReplacedCount *int64         `json:"replaced_count"`
	SkippedCount  *int64         `json:"skipped_count"`
	ErrorMessage  *string        `json:"error_message"`
	CreatedBy     *uint64        `json:"created_by"`
	CreatedAt     string         `json:"created_at"`
	StartedAt     *string        `json:"started_at"`
	FinishedAt    *string        `json:"finished_at"`
	TaskIDs       []uint64       `json:"task_ids,omitempty"`
	Rows          []rowView      `json:"rows"`
	RowsTotal     int64          `json:"rows_total"`
	RowsTruncated bool           `json:"rows_truncated"`
}

func toPreviewView(p jobsdatareplace.Preview) previewView {
	sample := make([]sampleView, 0, len(p.Sample))
	for _, s := range p.Sample {
		sample = append(sample, sampleView{ID: s.ID, Value: s.Value})
	}
	return previewView{
		Table:        p.Table,
		Field:        p.Field,
		MatchMode:    p.MatchMode,
		Search:       p.Search,
		MatchedCount: p.MatchedCount,
		Fingerprint:  p.Fingerprint,
		Sample:       sample,
	}
}

func toTaskView(t jobsdatareplace.TaskView) taskView {
	rows := make([]rowView, 0, len(t.Rows))
	for _, r := range t.Rows {
		rows = append(rows, rowView{RowID: r.RowID, Status: r.Status, OldValue: r.OldValue, CurrentValue: r.CurrentValue})
	}
	return taskView{
		ID:            t.ID,
		Kind:          t.Kind,
		Status:        t.Status,
		Table:         t.Table,
		Field:         t.Field,
		MatchMode:     t.MatchMode,
		Search:        t.Search,
		Replace:       t.Replace,
		Filters:       t.Filters,
		MatchedCount:  t.MatchedCount,
		ReplacedCount: t.ReplacedCount,
		SkippedCount:  t.SkippedCount,
		ErrorMessage:  t.ErrorMessage,
		CreatedBy:     t.CreatedBy,
		CreatedAt:     fmtTime(t.CreatedAt),
		StartedAt:     fmtTimePtr(t.StartedAt),
		FinishedAt:    fmtTimePtr(t.FinishedAt),
		TaskIDs:       t.TaskIDs,
		Rows:          rows,
		RowsTotal:     t.RowsTotal,
		RowsTruncated: t.RowsTruncated,
	}
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(timeLayout)
}

func fmtTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(timeLayout)
	return &s
}

// ---- handlers ----

// Preview handles POST /admin/batch-player/preview: read-only scan (matched
// count + fingerprint + sample) over the fixed player tables, changes no data.
// Coarse point: data.batch_player.
func (a *BatchPlayerApi) Preview(c *gin.Context) {
	_, ok := a.authorized(c, batchPlayerActionPreview)
	if !ok {
		return
	}
	field, old, target, ok := a.bindPreview(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	p, err := a.svc.PreviewPlayer(c.Request.Context(), field, old, target)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toPreviewView(p), c)
}

// Submit handles POST /admin/batch-player: recompute the fingerprint and, on
// hash_equals match, register the task row(s) and enqueue data.replace (201). A
// stale fingerprint is 409 data_replace_fingerprint_stale with no task row.
// Coarse point: data.batch_player.
func (a *BatchPlayerApi) Submit(c *gin.Context) {
	actorID, ok := a.authorized(c, batchPlayerActionSubmit)
	if !ok {
		return
	}
	field, old, new, target, fingerprint, ok := a.bindSubmit(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	id := uint64(actorID)
	view, err := a.svc.SubmitPlayer(c.Request.Context(), field, old, new, fingerprint, &id, target)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toTaskView(view), Msg: "成功"})
}

// ---- authorization ----

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the store (权限拒绝不查库) and never enqueues a job. It returns
// the actor id, or false after writing the failure response.
func (a *BatchPlayerApi) authorized(c *gin.Context, action permissions.Action) (uint, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	return id, true
}

// ---- binding (v11 validate-layer shape checks) ----

// readBody decodes the request body as a JSON object of raw fields. An empty or
// non-object body is 422 validation_failed (the required fields are all missing
// in that case).
func (a *BatchPlayerApi) readBody(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(data, &body); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return body, true
}

// bindPreview parses the POST /admin/batch-player/preview body per
// AdminBatchPlayerPreviewValidate: field ∈ {flag,server}, old matches the code
// shape, target optional (default all) ∈ {all,play,down}.
func (a *BatchPlayerApi) bindPreview(c *gin.Context) (field, old, target string, ok bool) {
	body, ok := a.readBody(c)
	if !ok {
		return
	}
	if field, ok = a.requiredString(c, body, "field", playerFields); !ok {
		return
	}
	if old, ok = a.requiredCode(c, body, "old"); !ok {
		return
	}
	if target, ok = a.optionalTarget(c, body); !ok {
		return
	}
	return field, old, target, true
}

// bindSubmit parses the POST /admin/batch-player body per
// AdminBatchPlayerSubmitValidate: field, old, new (code shape), fingerprint
// (64-char lowercase hex), target optional (default all).
func (a *BatchPlayerApi) bindSubmit(c *gin.Context) (field, old, new, target, fingerprint string, ok bool) {
	body, ok := a.readBody(c)
	if !ok {
		return
	}
	if field, ok = a.requiredString(c, body, "field", playerFields); !ok {
		return
	}
	if old, ok = a.requiredCode(c, body, "old"); !ok {
		return
	}
	if new, ok = a.requiredCode(c, body, "new"); !ok {
		return
	}
	if fingerprint, ok = a.requiredFingerprint(c, body); !ok {
		return
	}
	if target, ok = a.optionalTarget(c, body); !ok {
		return
	}
	return field, old, new, target, fingerprint, true
}

// requiredString returns the value of a required non-empty string body key
// restricted to the allowed literals, or fails with 422 validation_failed (v11
// require|string|in).
func (a *BatchPlayerApi) requiredString(c *gin.Context, body map[string]json.RawMessage, key string, allowed map[string]bool) (string, bool) {
	raw, ok := body[key]
	if !ok || isJSONNull(raw) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || s == "" {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	if allowed != nil && !allowed[s] {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return s, true
}

// requiredCode returns the value of a required old/new body key, enforcing the
// v11 code regex (^[A-Za-z0-9_-]{1,30}$).
func (a *BatchPlayerApi) requiredCode(c *gin.Context, body map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := body[key]
	if !ok || isJSONNull(raw) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || !codeRe.MatchString(s) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return s, true
}

// requiredFingerprint returns the fingerprint body key, enforcing the v11
// fingerprint.regex rule (64 lowercase hex chars). Format violations are 422
// validation_failed; the semantic constant-time comparison happens later in the
// service.
func (a *BatchPlayerApi) requiredFingerprint(c *gin.Context, body map[string]json.RawMessage) (string, bool) {
	raw, ok := body["fingerprint"]
	if !ok || isJSONNull(raw) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || !fingerprintRe.MatchString(s) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return s, true
}

// optionalTarget returns the optional target body key, defaulting to "all" when
// absent or null (v11 target ?? 'all'), restricted to all/play/down.
func (a *BatchPlayerApi) optionalTarget(c *gin.Context, body map[string]json.RawMessage) (string, bool) {
	raw, ok := body["target"]
	if !ok || isJSONNull(raw) {
		return "all", true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	if !playerTargets[s] {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return s, true
}

// ---- response mapping ----

// writeServiceError maps the jobs/datareplace service sentinel errors to v11
// machine codes and HTTP statuses, then emits the GVA code/data/msg envelope.
// Unknown errors map to 500 (never a false business rejection).
func (a *BatchPlayerApi) writeServiceError(c *gin.Context, err error) {
	code := jobsdatareplace.Code(err)
	if code == "" {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	a.writeError(c, jobsdatareplace.HTTPStatus(err), code, errMsg(code))
}

// errMsg is the human-readable text for a known machine code.
func errMsg(code string) string {
	switch code {
	case jobsdatareplace.CodeFingerprintStale:
		return "数据已变化，请重新预览"
	case jobsdatareplace.CodeTargetInvalid:
		return "替换目标无效"
	case jobsdatareplace.CodeValidationFailed:
		return "参数校验失败"
	case jobsdatareplace.CodeForbidden:
		return "权限不足"
	case jobsdatareplace.CodeNotFound:
		return "任务不存在"
	default:
		return "操作失败"
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors
// api/v1/jobs/datareplace).
func (a *BatchPlayerApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
