// Package datareplace is the HTTP adapter for the D16 批量数据替换 slice
// (16-jobs.md A 核心功能; reference/raw/routes.tsv 452-455). It maps the
// already-implemented task service (server/service/jobs/datareplace, S1601) to
// the /admin/data-replace route family:
//
//	GET  /admin/data-replace/fields    Fields  (data.replace)
//	POST /admin/data-replace/preview   Preview (data.replace, read-only)
//	POST /admin/data-replace           Submit  (data.replace, 201 + task row)
//	GET  /admin/data-replace/:id       Show    (data.replace)
//
// 权限点：预览/提交/查看详情统一用 `data.replace`（预览本身不改数据，但会
// 暴露"哪些行会被命中"，与提交同一敏感度，不单独拆分，见 v11 DataReplace
// 控制器类文档）。播放源标识替换走独立的 `data.batch_player` 点与
// /admin/batch-player 路由，不在本包范围（由整合人另接 BatchPlayer 适配）。
//
// The permission check (coarse point) runs before any service call, so a denied
// request never reaches the store (权限拒绝不查库) and never enqueues a job
// (错误角色无副作用). Authorization defaults to deny: a nil ActorResolver
// rejects every request, and an actor with an empty or insufficient permission
// set is refused.
//
// This file does not register routes into the global router (shared wiring stays
// with the integrator); InitDataReplaceRouter exposes the route group for
// mounting and tests. The named permission-point declaration (data.replace →
// action set) and the production ActorResolver live in the integrator's router
// package, exactly as SchedulePoints/BackupApi do.
//
// DTO 映射：service 哨兵错误经 Code/HTTPStatus 映射为 v11 机器码与状态码——
// data_replace_fingerprint_stale → 409、data_replace_target_invalid /
// validation_failed → 422、forbidden → 403、not_found → 404；未知错误 → 500。
package datareplace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobsdatareplace "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/datareplace"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// v11 routes.tsv 452-455 (app/admin/route/route.php:1345-1351). All four
// endpoints share the single data.replace point. A super-admin (Wildcard)
// authorizes all of them via Set.Allows.
var (
	dataReplaceActionFields  = permissions.Action{Path: "/admin/data-replace/fields", Method: http.MethodGet}
	dataReplaceActionPreview = permissions.Action{Path: "/admin/data-replace/preview", Method: http.MethodPost}
	dataReplaceActionSubmit  = permissions.Action{Path: "/admin/data-replace", Method: http.MethodPost}
	dataReplaceActionShow    = permissions.Action{Path: "/admin/data-replace/:id", Method: http.MethodGet}
)

// fingerprintRe is the v11 AdminDataReplaceSubmitValidate rule: fingerprint must
// be a 64-char lowercase hex string (sha256). The format check lives here (the
// controller/validate layer); the semantic constant-time comparison against the
// recomputed scan lives in the service (SubmitGeneric → ErrFingerprintStale).
var fingerprintRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// matchModes are the accepted match_mode literals (v11 in:exact,contains).
var matchModes = map[string]bool{"exact": true, "contains": true}

// filterKeys are the only allowed filters keys (v11 normalizeFilters
// array_diff_key).
var filterKeys = map[string]bool{"id_min": true, "id_max": true, "type_id": true, "where": true}

// timeLayout is the v11 datetime string for data_replace_task timestamps
// (PHP date('Y-m-d H:i:s')).
const timeLayout = "2006-01-02 15:04:05"

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// DataReplaceService is the minimal slice of jobsdatareplace.Service this
// adapter needs. A concrete *jobsdatareplace.Service satisfies it.
type DataReplaceService interface {
	ListFields(ctx context.Context, table *string, isSuper bool) ([]jobsdatareplace.TableFields, error)
	PreviewGeneric(ctx context.Context, table, field, matchMode, search string, filters jobsdatareplace.Filter, isSuper bool) (jobsdatareplace.Preview, error)
	SubmitGeneric(ctx context.Context, table, field, matchMode, search, replace, fingerprint string, createdBy *uint64, filters jobsdatareplace.Filter, isSuper bool) (jobsdatareplace.TaskView, error)
	Detail(ctx context.Context, id uint64) (jobsdatareplace.TaskView, error)
}

// DataReplaceApi is the HTTP adapter for the /admin/data-replace route family.
type DataReplaceApi struct {
	svc   DataReplaceService
	actor ActorResolver
}

// NewDataReplaceApi builds the adapter. svc and actor are required; a nil actor
// denies every request (default deny), and a nil svc is a programming error
// surfaced as 500 on first use.
func NewDataReplaceApi(svc DataReplaceService, actor ActorResolver) *DataReplaceApi {
	return &DataReplaceApi{svc: svc, actor: actor}
}

// InitDataReplaceRouter mounts the /admin/data-replace route family
// (reference/raw/routes.tsv 452-455) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitDataReplaceRouter(group *gin.RouterGroup, api *DataReplaceApi) {
	group.GET("data-replace/fields", api.Fields)
	group.POST("data-replace/preview", api.Preview)
	group.POST("data-replace", api.Submit)
	group.GET("data-replace/:id", api.Show)
}

// ---- wire views (v11 DataReplace/DataReplaceTaskService response shapes) ----

// fieldView is one replaceable field (v11 listFields item).
type fieldView struct {
	Field string `json:"field"`
	Type  string `json:"type"`
}

// fieldsItem is one table's replaceable field list (v11 listFields item).
type fieldsItem struct {
	Table  string      `json:"table"`
	Fields []fieldView `json:"fields"`
}

// sampleView is one preview sample row (id + truncated value, v11 buildPreview).
type sampleView struct {
	ID    uint64 `json:"id"`
	Value string `json:"value"`
}

// previewView is the read-only preview response (v11 buildPreview).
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

// taskView is the task detail/progress shape (v11 DataReplaceTaskService::
// detail). times are v11 datetime strings; filters is the decoded JSON object
// or null.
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

// Fields handles GET /admin/data-replace/fields: the replaceable (table → text
// fields) whitelist, optionally narrowed to one table via ?table=. Coarse
// point: data.replace. Only the `table` query key is allowed (v11
// DataReplace::fields array_diff_key); any other key is 422 validation_failed.
func (a *DataReplaceApi) Fields(c *gin.Context) {
	_, set, ok := a.authorized(c, dataReplaceActionFields)
	if !ok {
		return
	}
	table, ok := a.fieldsQuery(c)
	if !ok {
		return
	}
	items, err := a.svc.ListFields(c.Request.Context(), table, set.IsWildcard())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]fieldsItem, 0, len(items))
	for _, it := range items {
		fields := make([]fieldView, 0, len(it.Fields))
		for _, f := range it.Fields {
			fields = append(fields, fieldView{Field: f.Field, Type: f.Type})
		}
		out = append(out, fieldsItem{Table: it.Table, Fields: fields})
	}
	// issue #835: v11 also returns all_tables for the super-admin dropdown when
	// no table is given. The integrated S1601 service does not expose an
	// allTables() source, so this adapter returns items only; the super-admin
	// arbitrary-table lookup is served by ?table=<name> (ListFields isSuper
	// path). Adding all_tables is an integrator/service-extension item, not
	// re-implemented here (缺前置不强行实现).
	response.OkWithData(gin.H{"items": out}, c)
}

// Preview handles POST /admin/data-replace/preview: read-only scan (matched
// count + fingerprint + sample), changes no data. Coarse point: data.replace.
func (a *DataReplaceApi) Preview(c *gin.Context) {
	_, set, ok := a.authorized(c, dataReplaceActionPreview)
	if !ok {
		return
	}
	table, field, matchMode, search, filters, ok := a.bindPreview(c)
	if !ok {
		return
	}
	p, err := a.svc.PreviewGeneric(c.Request.Context(), table, field, matchMode, search, filters, set.IsWildcard())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toPreviewView(p), c)
}

// Submit handles POST /admin/data-replace: recompute the fingerprint and, on
// hash_equals match, register the task row and enqueue data.replace (201). A
// stale fingerprint is 409 data_replace_fingerprint_stale with no task row.
// Coarse point: data.replace.
func (a *DataReplaceApi) Submit(c *gin.Context) {
	actorID, set, ok := a.authorized(c, dataReplaceActionSubmit)
	if !ok {
		return
	}
	table, field, matchMode, search, replace, fingerprint, filters, ok := a.bindSubmit(c)
	if !ok {
		return
	}
	id := uint64(actorID)
	view, err := a.svc.SubmitGeneric(c.Request.Context(), table, field, matchMode, search, replace, fingerprint, &id, filters, set.IsWildcard())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toTaskView(view), Msg: "成功"})
}

// Show handles GET /admin/data-replace/:id: task detail/progress (a
// data_replace or batch_player task — both share data_replace_task, `kind`
// distinguishes them). Coarse point: data.replace. A non-numeric id is 404
// not_found (v11 route pattern \d+ → route miss).
func (a *DataReplaceApi) Show(c *gin.Context) {
	_, _, ok := a.authorized(c, dataReplaceActionShow)
	if !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	view, err := a.svc.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toTaskView(view), c)
}

// ---- authorization ----

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the store (权限拒绝不查库) and never enqueues a job. It returns
// false after writing the failure response.
func (a *DataReplaceApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, nil, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	return id, set, true
}

// ---- binding (v11 validate-layer shape checks) ----

// fieldsQuery parses the ?table= query param. Only the `table` key is allowed
// (v11 DataReplace::fields array_diff_key); an empty/missing table means "all
// whitelist tables" (nil).
func (a *DataReplaceApi) fieldsQuery(c *gin.Context) (*string, bool) {
	for key := range c.Request.URL.Query() {
		if key != "table" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false
		}
	}
	if v, ok := c.GetQuery("table"); ok && v != "" {
		return &v, true
	}
	return nil, true
}

// readBody decodes the request body as a JSON object of raw fields. An empty or
// non-object body is 422 validation_failed (the required fields are all missing
// in that case).
func (a *DataReplaceApi) readBody(c *gin.Context) (map[string]json.RawMessage, bool) {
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

// bindPreview parses the POST /admin/data-replace/preview body per
// AdminDataReplacePreviewValidate: table/field/search are required non-empty
// strings, match_mode must be exact|contains, filters optional.
func (a *DataReplaceApi) bindPreview(c *gin.Context) (table, field, matchMode, search string, filters jobsdatareplace.Filter, ok bool) {
	body, ok := a.readBody(c)
	if !ok {
		return
	}
	if table, ok = a.requiredString(c, body, "table", nil); !ok {
		return
	}
	if field, ok = a.requiredString(c, body, "field", nil); !ok {
		return
	}
	if matchMode, ok = a.requiredString(c, body, "match_mode", matchModes); !ok {
		return
	}
	if search, ok = a.requiredString(c, body, "search", nil); !ok {
		return
	}
	if filters, ok = a.bindFilters(c, body); !ok {
		return
	}
	return table, field, matchMode, search, filters, true
}

// bindSubmit parses the POST /admin/data-replace body per
// AdminDataReplaceSubmitValidate: the preview fields plus replace (optional
// string, default "") and fingerprint (required 64-char lowercase hex).
func (a *DataReplaceApi) bindSubmit(c *gin.Context) (table, field, matchMode, search, replace, fingerprint string, filters jobsdatareplace.Filter, ok bool) {
	body, ok := a.readBody(c)
	if !ok {
		return
	}
	if table, ok = a.requiredString(c, body, "table", nil); !ok {
		return
	}
	if field, ok = a.requiredString(c, body, "field", nil); !ok {
		return
	}
	if matchMode, ok = a.requiredString(c, body, "match_mode", matchModes); !ok {
		return
	}
	if search, ok = a.requiredString(c, body, "search", nil); !ok {
		return
	}
	if replace, ok = a.optionalString(c, body, "replace"); !ok {
		return
	}
	if fingerprint, ok = a.requiredFingerprint(c, body); !ok {
		return
	}
	if filters, ok = a.bindFilters(c, body); !ok {
		return
	}
	return table, field, matchMode, search, replace, fingerprint, filters, true
}

// requiredString returns the value of a required non-empty string body key, or
// fails with 422 validation_failed (v11 require|string).
func (a *DataReplaceApi) requiredString(c *gin.Context, body map[string]json.RawMessage, key string, allowed map[string]bool) (string, bool) {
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

// optionalString returns the value of an optional string body key, defaulting
// to the empty string when absent or null (v11 replace is an optional string
// with an empty default).
func (a *DataReplaceApi) optionalString(c *gin.Context, body map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := body[key]
	if !ok || isJSONNull(raw) {
		return "", true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return s, true
}

// requiredFingerprint returns the fingerprint body key, enforcing the v11
// fingerprint.regex rule (64 lowercase hex chars). Format violations are 422
// validation_failed; the semantic constant-time comparison happens later in the
// service.
func (a *DataReplaceApi) requiredFingerprint(c *gin.Context, body map[string]json.RawMessage) (string, bool) {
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

// bindFilters decodes the optional `filters` object with v11 normalizeFilters
// shape checks: absent or null → zero Filter; a non-object → 422; an unknown key
// → 422 (v11 array_diff_key); id_min/id_max/type_id must be positive integers
// or null (an empty string is treated as absent, v11 skip); where must be a
// string. The deeper semantic checks (id range order, super-only where,
// type_id/vod_id column existence) live in the service.
func (a *DataReplaceApi) bindFilters(c *gin.Context, body map[string]json.RawMessage) (jobsdatareplace.Filter, bool) {
	raw, ok := body["filters"]
	if !ok || isJSONNull(raw) {
		return jobsdatareplace.Filter{}, true
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return jobsdatareplace.Filter{}, false
	}
	for k := range m {
		if !filterKeys[k] {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return jobsdatareplace.Filter{}, false
		}
	}
	var f jobsdatareplace.Filter
	var err error
	if f.IDMin, err = positiveUint(m, "id_min"); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return jobsdatareplace.Filter{}, false
	}
	if f.IDMax, err = positiveUint(m, "id_max"); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return jobsdatareplace.Filter{}, false
	}
	if f.TypeID, err = positiveUint(m, "type_id"); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return jobsdatareplace.Filter{}, false
	}
	if w, ok := m["where"]; ok && !isJSONNull(w) {
		if err := json.Unmarshal(w, &f.Where); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return jobsdatareplace.Filter{}, false
		}
	}
	return f, true
}

// positiveUint reads a filters numeric key (id_min/id_max/type_id): absent,
// null or an empty string → nil; a positive integer → its value; anything else
// (0, negative, non-integer, string, object, …) → an error.
func positiveUint(m map[string]json.RawMessage, key string) (*uint64, error) {
	raw, ok := m[key]
	if !ok || isJSONNull(raw) {
		return nil, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte(`""`)) {
		return nil, nil
	}
	var n uint64
	if err := json.Unmarshal(raw, &n); err != nil || n == 0 {
		return nil, fmt.Errorf("datareplace: %s must be a positive integer", key)
	}
	return &n, nil
}

// pathID parses and validates the :id path parameter. A non-numeric or
// non-positive id is 404 not_found (v11 route pattern \d+ → no route match).
func (a *DataReplaceApi) pathID(c *gin.Context) (uint64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "任务不存在")
		return 0, false
	}
	return n, true
}

// ---- response mapping ----

// writeServiceError maps the jobs/datareplace service sentinel errors to v11
// machine codes and HTTP statuses, then emits the GVA code/data/msg envelope.
// Unknown errors map to 500 (never a false business rejection).
func (a *DataReplaceApi) writeServiceError(c *gin.Context, err error) {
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
// code kept in data.error and a correct HTTP status (mirrors api/v1/jobs/backup
// and openapp).
func (a *DataReplaceApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
