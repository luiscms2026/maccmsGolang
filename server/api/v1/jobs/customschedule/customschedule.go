// Package customschedule is the HTTP adapter for the D16 站长自定义定时任务
// slice (16-jobs.md A 核心功能; reference/raw/routes.tsv 613-620). It maps the
// already-implemented task service (server/service/jobs/customschedule) to the
// /admin/custom-schedule-tasks route family:
//
//	GET    /admin/custom-schedule-tasks            Index       (custom_schedule_task.read)
//	POST   /admin/custom-schedule-tasks            Store       (custom_schedule_task.create)
//	GET    /admin/custom-schedule-tasks/:id        Show        (custom_schedule_task.read)
//	PUT    /admin/custom-schedule-tasks/batch-status BatchStatus (custom_schedule_task.update)
//	PUT    /admin/custom-schedule-tasks/:id        Update      (custom_schedule_task.update)
//	DELETE /admin/custom-schedule-tasks/:id        Destroy     (custom_schedule_task.delete)
//	POST   /admin/custom-schedule-tasks/:id/run    Run         (custom_schedule_task.run)
//	GET    /admin/custom-schedule-action-types     ActionTypes (custom_schedule_task.read)
//
// The business rules (name uniqueness, action-type whitelist, schedule-field
// normalization, the optimistic-concurrency run claim and the queue enqueue)
// all live in the jobs/customschedule service package; this adapter performs
// only the v11 controller-level duties: resolve the actor, enforce the coarse
// permission point before any service call, validate the request shape (unknown
// keys, strict types, pagination/query bounds), then map the service's sentinel
// errors to HTTP (404 not_found, 422 validation_failed /
// custom_schedule_task_name_duplicate / custom_schedule_task_busy).
//
// Authorization defaults to deny: a nil ActorResolver rejects every request,
// and an actor with an empty or insufficient permission set is refused, so the
// adapter can never create, mutate or run a task without a working
// authorization boundary wired in.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitCustomScheduleRouter exposes the route group
// for mounting and tests. The named permission-point declarations
// (custom_schedule_task.read/.create/.update/.delete/.run → action sets) and
// the production ActorResolver live in the integrator's router package, exactly
// as SchedulePoints/OpenAppPoints/BackupPoints do.
package customschedule

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobscustomschedule "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/customschedule"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// v11 routes.tsv 613-620 (app/admin/route/route.php:1852-1866). A role holding
// a point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows. run is deliberately distinct
// from read/update (v11 independent permission point, same as schedule.run).
var (
	customScheduleActionReadList   = permissions.Action{Path: "/admin/custom-schedule-tasks", Method: http.MethodGet}
	customScheduleActionReadDetail = permissions.Action{Path: "/admin/custom-schedule-tasks/:id", Method: http.MethodGet}
	customScheduleActionReadTypes  = permissions.Action{Path: "/admin/custom-schedule-action-types", Method: http.MethodGet}
	customScheduleActionCreate     = permissions.Action{Path: "/admin/custom-schedule-tasks", Method: http.MethodPost}
	customScheduleActionUpdate     = permissions.Action{Path: "/admin/custom-schedule-tasks/:id", Method: http.MethodPut}
	customScheduleActionBatch      = permissions.Action{Path: "/admin/custom-schedule-tasks/batch-status", Method: http.MethodPut}
	customScheduleActionDelete     = permissions.Action{Path: "/admin/custom-schedule-tasks/:id", Method: http.MethodDelete}
	customScheduleActionRun        = permissions.Action{Path: "/admin/custom-schedule-tasks/:id/run", Method: http.MethodPost}
)

// taskTimeLayout is the v11 datetime string for custom_schedule_task timestamps
// (PHP date('Y-m-d H:i:s')).
const taskTimeLayout = "2006-01-02 15:04:05"

// pageMax is v11 Pagination::PAGE_MAX (1e9); perPageMax is the per_page upper
// bound (100). Both mirror app/common/validate/Pagination.php.
const (
	pageMax    = 1000000000
	perPageMax = 100
)

// batchMax is v11 CustomScheduleTaskBatchStatusValidate `ids.max:1000`.
const batchMax = 1000

// batchIDMax is v11 `ids.*.between:1,4294967295`.
const batchIDMax = 4294967295

// allowedTopLevelKeys is v11 CustomScheduleTaskService::ALLOWED_TOP_LEVEL_KEYS —
// the only request-body keys accepted by store/update (assertNoUnknownKeys).
var allowedTopLevelKeys = map[string]bool{
	"name":          true,
	"description":   true,
	"action_type":   true,
	"param":         true,
	"schedule_type": true,
	"interval_sec":  true,
	"weeks":         true,
	"hours":         true,
	"status":        true,
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// CustomScheduleService is the minimal slice of jobscustomschedule.Service this
// adapter needs. A concrete *jobscustomschedule.Service satisfies it.
type CustomScheduleService interface {
	List(ctx context.Context, page, perPage int, status *int, actionType *string) (jobscustomschedule.TaskPage, error)
	Get(ctx context.Context, id int64) (jobscustomschedule.Task, error)
	Create(ctx context.Context, in jobscustomschedule.CreateInput, adminID int64) (jobscustomschedule.Task, error)
	Update(ctx context.Context, id int64, in jobscustomschedule.UpdateInput) (jobscustomschedule.Task, error)
	Delete(ctx context.Context, id int64) error
	BatchStatus(ctx context.Context, ids []int64, status int) (int, error)
	Run(ctx context.Context, id int64) (jobscustomschedule.RunResult, error)
	ActionTypes() []jobscustomschedule.ActionEntry
}

// CustomScheduleApi is the HTTP adapter for the /admin/custom-schedule-tasks
// route family.
type CustomScheduleApi struct {
	svc   CustomScheduleService
	actor ActorResolver
}

// NewCustomScheduleApi builds the adapter. svc and actor are required: a nil
// actor forces default deny, and a nil svc is a programming error that will
// panic on first use (the adapter is never usable without the service).
func NewCustomScheduleApi(svc CustomScheduleService, actor ActorResolver) *CustomScheduleApi {
	return &CustomScheduleApi{svc: svc, actor: actor}
}

// InitCustomScheduleRouter mounts the /admin/custom-schedule-tasks route family
// (reference/raw/routes.tsv 613-620) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
// gin's radix tree gives the static `batch-status` segment priority over `:id`,
// so PUT /custom-schedule-tasks/batch-status never falls through to Update.
func InitCustomScheduleRouter(group *gin.RouterGroup, api *CustomScheduleApi) {
	group.GET("custom-schedule-tasks", api.Index)
	group.POST("custom-schedule-tasks", api.Store)
	group.GET("custom-schedule-tasks/:id", api.Show)
	group.PUT("custom-schedule-tasks/batch-status", api.BatchStatus)
	group.PUT("custom-schedule-tasks/:id", api.Update)
	group.DELETE("custom-schedule-tasks/:id", api.Destroy)
	group.POST("custom-schedule-tasks/:id/run", api.Run)
	group.GET("custom-schedule-action-types", api.ActionTypes)
}

// taskView is the wire shape of one custom_schedule_task row (v11
// CustomScheduleTaskService::format). param is always a JSON object (never
// null); interval_sec/weeks/hours and last_run_at/last_status/last_error are
// nullable; times are v11 datetime strings.
type taskView struct {
	ID           int64          `json:"id"`
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	ActionType   string         `json:"action_type"`
	Param        map[string]any `json:"param"`
	ScheduleType string         `json:"schedule_type"`
	IntervalSec  *int64         `json:"interval_sec"`
	Weeks        *string        `json:"weeks"`
	Hours        *string        `json:"hours"`
	Status       int            `json:"status"`
	LastRunAt    *string        `json:"last_run_at"`
	LastStatus   *string        `json:"last_status"`
	LastError    *string        `json:"last_error"`
	NextRunAt    string         `json:"next_run_at"`
	CreatedBy    int64          `json:"created_by"`
	CreatedAt    string         `json:"created_at"`
	UpdatedAt    string         `json:"updated_at"`
}

// toView projects a service Task into the wire view, mirroring v11 format().
func toView(t jobscustomschedule.Task) taskView {
	param := t.Param
	if param == nil {
		param = map[string]any{}
	}
	v := taskView{
		ID:           t.ID,
		Name:         t.Name,
		Description:  t.Description,
		ActionType:   t.ActionType,
		Param:        param,
		ScheduleType: t.ScheduleType,
		IntervalSec:  t.IntervalSec,
		Weeks:        t.Weeks,
		Hours:        t.Hours,
		Status:       t.Status,
		LastStatus:   t.LastStatus,
		LastError:    t.LastError,
		NextRunAt:    formatTaskTime(t.NextRunAt),
		CreatedBy:    t.CreatedBy,
		CreatedAt:    formatTaskTime(t.CreatedAt),
		UpdatedAt:    formatTaskTime(t.UpdatedAt),
	}
	if t.LastRunAt != nil {
		s := formatTaskTime(*t.LastRunAt)
		v.LastRunAt = &s
	}
	return v
}

func formatTaskTime(t time.Time) string { return t.UTC().Format(taskTimeLayout) }

// ---- handlers ----

// Index handles GET /admin/custom-schedule-tasks: paginated list, optionally
// filtered by status and/or action_type. Coarse point: custom_schedule_task.read.
// Query keys outside {page, per_page, status, action_type} are 422 (v11 index);
// status must be "0"|"1" and action_type must be a known registry key.
func (a *CustomScheduleApi) Index(c *gin.Context) {
	if _, _, ok := a.authorized(c, customScheduleActionReadList); !ok {
		return
	}
	q := c.Request.URL.Query()
	for k := range q {
		switch k {
		case "page", "per_page", "status", "action_type":
		default:
			a.validationFailed(c)
			return
		}
	}

	page, perPage, ok := a.pagination(c)
	if !ok {
		return
	}

	var status *int
	if q.Has("status") {
		v := q.Get("status")
		if v != "0" && v != "1" {
			a.validationFailed(c)
			return
		}
		n := 0
		if v == "1" {
			n = 1
		}
		status = &n
	}

	var actionType *string
	if q.Has("action_type") {
		v := q.Get("action_type")
		if !a.knownAction(v) {
			a.validationFailed(c)
			return
		}
		actionType = &v
	}

	pageRes, err := a.svc.List(c.Request.Context(), page, perPage, status, actionType)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items := make([]taskView, 0, len(pageRes.Items))
	for _, t := range pageRes.Items {
		items = append(items, toView(t))
	}
	totalPages := 0
	if perPage > 0 {
		totalPages = (int(pageRes.Total) + perPage - 1) / perPage
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       pageRes.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// Store handles POST /admin/custom-schedule-tasks: create a task. Coarse point:
// custom_schedule_task.create. name/action_type/schedule_type are required;
// a duplicate name is 422 custom_schedule_task_name_duplicate; an unknown
// action_type is 422 validation_failed. The created task is returned with 201.
func (a *CustomScheduleApi) Store(c *gin.Context) {
	id, _, ok := a.authorized(c, customScheduleActionCreate)
	if !ok {
		return
	}
	in, ok := a.bindCreate(c)
	if !ok {
		return
	}
	task, err := a.svc.Create(c.Request.Context(), in, int64(id))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toView(task), Msg: "成功"})
}

// Show handles GET /admin/custom-schedule-tasks/:id: task detail. Coarse point:
// custom_schedule_task.read. A missing task is 404 not_found.
func (a *CustomScheduleApi) Show(c *gin.Context) {
	if _, _, ok := a.authorized(c, customScheduleActionReadDetail); !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	task, err := a.svc.Get(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(task), c)
}

// Update handles PUT /admin/custom-schedule-tasks/:id: partial update. Coarse
// point: custom_schedule_task.update. Only the submitted fields change; the
// merged effective state is validated by the service. A duplicate name is 422
// custom_schedule_task_name_duplicate, an unknown action_type or a conflicting
// schedule field combination is 422 validation_failed, a missing task is 404.
func (a *CustomScheduleApi) Update(c *gin.Context) {
	if _, _, ok := a.authorized(c, customScheduleActionUpdate); !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.bindUpdate(c)
	if !ok {
		return
	}
	task, err := a.svc.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(task), c)
}

// Destroy handles DELETE /admin/custom-schedule-tasks/:id. Coarse point:
// custom_schedule_task.delete. A missing task is 404 not_found.
func (a *CustomScheduleApi) Destroy(c *gin.Context) {
	if _, _, ok := a.authorized(c, customScheduleActionDelete); !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.svc.Delete(c.Request.Context(), id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// BatchStatus handles PUT /admin/custom-schedule-tasks/batch-status: set status
// on the selected ids. Coarse point: custom_schedule_task.update. The body must
// be exactly {"ids": [positive ints], "status": 0|1}; ids that do not exist are
// ignored and the returned `updated` is the count of existing ids (v11).
func (a *CustomScheduleApi) BatchStatus(c *gin.Context) {
	if _, _, ok := a.authorized(c, customScheduleActionBatch); !ok {
		return
	}
	ids, status, ok := a.bindBatchStatus(c)
	if !ok {
		return
	}
	n, err := a.svc.BatchStatus(c.Request.Context(), ids, status)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": n}, c)
}

// Run handles POST /admin/custom-schedule-tasks/:id/run: enqueue one run for a
// task (never a synchronous execution). Coarse point: custom_schedule_task.run.
// A disabled task is 422 validation_failed; a lost claim race is 422
// custom_schedule_task_busy; a missing task is 404. Success returns 201 with
// {queued, task_id, next_run_at}.
func (a *CustomScheduleApi) Run(c *gin.Context) {
	if _, _, ok := a.authorized(c, customScheduleActionRun); !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	res, err := a.svc.Run(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{
		Code: response.SUCCESS,
		Data: gin.H{
			"queued":      res.Queued,
			"task_id":     res.TaskID,
			"next_run_at": formatTaskTime(res.NextRunAt),
		},
		Msg: "成功",
	})
}

// ActionTypes handles GET /admin/custom-schedule-action-types: the read-only
// action-type whitelist directory. Coarse point: custom_schedule_task.read.
func (a *CustomScheduleApi) ActionTypes(c *gin.Context) {
	if _, _, ok := a.authorized(c, customScheduleActionReadTypes); !ok {
		return
	}
	entries := a.svc.ActionTypes()
	items := make([]gin.H, 0, len(entries))
	for _, e := range entries {
		items = append(items, gin.H{"action_type": e.ActionType, "description": e.Description})
	}
	response.OkWithData(gin.H{"items": items}, c)
}

// ---- authorization ----

// authorized resolves the actor's identity and permission set and applies the
// coarse permission-point check before any service call, so a denied request
// never reaches the store (权限拒绝不查库) and never enqueues a job. It returns
// the actor id and set, or writes the failure response and returns ok=false.
func (a *CustomScheduleApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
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

// knownAction reports whether actionType is registered in the service's
// action-type directory.
func (a *CustomScheduleApi) knownAction(actionType string) bool {
	for _, e := range a.svc.ActionTypes() {
		if e.ActionType == actionType {
			return true
		}
	}
	return false
}

// pagination parses the page/per_page query params with v11 Pagination bounds
// (page in [1, 1e9], per_page in [1, 100]); defaults 1/20. Out-of-bound or
// non-integer values are 422 validation_failed.
func (a *CustomScheduleApi) pagination(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.validationFailed(c)
			return 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.validationFailed(c)
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// pathID parses and validates the :id path parameter. A non-numeric or
// non-positive id is 404 not_found (v11 route pattern \d+ → no route match).
func (a *CustomScheduleApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "任务不存在")
		return 0, false
	}
	return n, true
}

// ---- request-body binding ----

// readBody decodes the request body as a JSON object of raw fields. An empty
// body is an empty object (a no-op update is valid, mirroring v11 put()).
// A non-object body is 422 validation_failed.
func (a *CustomScheduleApi) readBody(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.validationFailed(c)
		return nil, false
	}
	body := bytes.TrimSpace(data)
	if len(body) == 0 {
		return map[string]json.RawMessage{}, true
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		a.validationFailed(c)
		return nil, false
	}
	return m, true
}

// assertNoUnknownKeys rejects any body key outside allowedTopLevelKeys (v11
// assertNoUnknownKeys).
func (a *CustomScheduleApi) assertNoUnknownKeys(c *gin.Context, body map[string]json.RawMessage) bool {
	for k := range body {
		if !allowedTopLevelKeys[k] {
			a.validationFailed(c)
			return false
		}
	}
	return true
}

// readString reads a required-or-optional string body field. present reports
// whether the key was present; ok=false means a validation error was written
// (a JSON null or a non-string value — both 422).
func (a *CustomScheduleApi) readString(c *gin.Context, body map[string]json.RawMessage, key string) (string, bool, bool) {
	raw, present := body[key]
	if !present {
		return "", false, true
	}
	if isJSONNull(raw) {
		a.validationFailed(c)
		return "", true, false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		a.validationFailed(c)
		return "", true, false
	}
	return s, true, true
}

// readNullableString reads a body field that may be an explicit JSON null
// (weeks/hours). It returns (value, present, isNull, ok).
func (a *CustomScheduleApi) readNullableString(c *gin.Context, body map[string]json.RawMessage, key string) (string, bool, bool, bool) {
	raw, present := body[key]
	if !present {
		return "", false, false, true
	}
	if isJSONNull(raw) {
		return "", true, true, true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		a.validationFailed(c)
		return "", true, false, false
	}
	return s, true, false, true
}

// readNullableInt64 reads a body field that may be an explicit JSON null
// (interval_sec). It returns (value, present, isNull, ok).
func (a *CustomScheduleApi) readNullableInt64(c *gin.Context, body map[string]json.RawMessage, key string) (int64, bool, bool, bool) {
	raw, present := body[key]
	if !present {
		return 0, false, false, true
	}
	if isJSONNull(raw) {
		return 0, true, true, true
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil {
		a.validationFailed(c)
		return 0, true, false, false
	}
	return n, true, false, true
}

// readInt reads an integer body field that must not be null (status). It
// returns (value, present, ok).
func (a *CustomScheduleApi) readInt(c *gin.Context, body map[string]json.RawMessage, key string) (int, bool, bool) {
	raw, present := body[key]
	if !present {
		return 0, false, true
	}
	if isJSONNull(raw) {
		a.validationFailed(c)
		return 0, true, false
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		a.validationFailed(c)
		return 0, true, false
	}
	return n, true, true
}

// readParam reads the optional `param` object. It returns (param, present, ok).
// An explicit JSON null or a non-object value is 422 (v11 is_array check).
func (a *CustomScheduleApi) readParam(c *gin.Context, body map[string]json.RawMessage) (map[string]any, bool, bool) {
	raw, present := body["param"]
	if !present {
		return nil, false, true
	}
	if isJSONNull(raw) {
		a.validationFailed(c)
		return nil, true, false
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		a.validationFailed(c)
		return nil, true, false
	}
	return m, true, true
}

// bindCreate builds a CreateInput from the store body. name/action_type/
// schedule_type are required; the service validates their semantics (non-empty
// name, known action_type, valid schedule_type and field combination).
func (a *CustomScheduleApi) bindCreate(c *gin.Context) (jobscustomschedule.CreateInput, bool) {
	body, ok := a.readBody(c)
	if !ok {
		return jobscustomschedule.CreateInput{}, false
	}
	if !a.assertNoUnknownKeys(c, body) {
		return jobscustomschedule.CreateInput{}, false
	}

	var in jobscustomschedule.CreateInput

	v, present, ok := a.readString(c, body, "name")
	if !ok {
		return jobscustomschedule.CreateInput{}, false
	}
	if !present {
		a.validationFailed(c)
		return jobscustomschedule.CreateInput{}, false
	}
	in.Name = v

	if v, present, ok := a.readString(c, body, "description"); !ok {
		return jobscustomschedule.CreateInput{}, false
	} else if present {
		in.Description = v
	}

	v, present, ok = a.readString(c, body, "action_type")
	if !ok {
		return jobscustomschedule.CreateInput{}, false
	}
	if !present {
		a.validationFailed(c)
		return jobscustomschedule.CreateInput{}, false
	}
	in.ActionType = v

	if p, present, ok := a.readParam(c, body); !ok {
		return jobscustomschedule.CreateInput{}, false
	} else if present {
		in.Param = p
	}

	v, present, ok = a.readString(c, body, "schedule_type")
	if !ok {
		return jobscustomschedule.CreateInput{}, false
	}
	if !present {
		a.validationFailed(c)
		return jobscustomschedule.CreateInput{}, false
	}
	in.ScheduleType = v

	if n, present, isNull, ok := a.readNullableInt64(c, body, "interval_sec"); !ok {
		return jobscustomschedule.CreateInput{}, false
	} else if present && !isNull {
		in.IntervalSec = &n
	}
	if s, present, isNull, ok := a.readNullableString(c, body, "weeks"); !ok {
		return jobscustomschedule.CreateInput{}, false
	} else if present && !isNull {
		in.Weeks = &s
	}
	if s, present, isNull, ok := a.readNullableString(c, body, "hours"); !ok {
		return jobscustomschedule.CreateInput{}, false
	} else if present && !isNull {
		in.Hours = &s
	}
	if n, present, ok := a.readInt(c, body, "status"); !ok {
		return jobscustomschedule.CreateInput{}, false
	} else if present {
		in.Status = &n
	}

	return in, true
}

// bindUpdate builds a partial UpdateInput from the update body. Only the
// submitted fields are set; interval_sec/weeks/hours may be explicit null
// (NullableField), which the service maps to clearing the stored value. An
// empty body is a valid no-op (v11 put()).
func (a *CustomScheduleApi) bindUpdate(c *gin.Context) (jobscustomschedule.UpdateInput, bool) {
	body, ok := a.readBody(c)
	if !ok {
		return jobscustomschedule.UpdateInput{}, false
	}
	if !a.assertNoUnknownKeys(c, body) {
		return jobscustomschedule.UpdateInput{}, false
	}

	var in jobscustomschedule.UpdateInput

	if v, present, ok := a.readString(c, body, "name"); !ok {
		return jobscustomschedule.UpdateInput{}, false
	} else if present {
		in.Name = jobscustomschedule.Value(v)
	}
	if v, present, ok := a.readString(c, body, "description"); !ok {
		return jobscustomschedule.UpdateInput{}, false
	} else if present {
		in.Description = jobscustomschedule.Value(v)
	}
	if v, present, ok := a.readString(c, body, "action_type"); !ok {
		return jobscustomschedule.UpdateInput{}, false
	} else if present {
		in.ActionType = jobscustomschedule.Value(v)
	}
	if p, present, ok := a.readParam(c, body); !ok {
		return jobscustomschedule.UpdateInput{}, false
	} else if present {
		in.Param = jobscustomschedule.Value(p)
	}
	if v, present, ok := a.readString(c, body, "schedule_type"); !ok {
		return jobscustomschedule.UpdateInput{}, false
	} else if present {
		in.ScheduleType = jobscustomschedule.Value(v)
	}
	if n, present, isNull, ok := a.readNullableInt64(c, body, "interval_sec"); !ok {
		return jobscustomschedule.UpdateInput{}, false
	} else if present {
		if isNull {
			in.IntervalSec = jobscustomschedule.Null[int64]()
		} else {
			in.IntervalSec = jobscustomschedule.Value(n)
		}
	}
	if s, present, isNull, ok := a.readNullableString(c, body, "weeks"); !ok {
		return jobscustomschedule.UpdateInput{}, false
	} else if present {
		if isNull {
			in.Weeks = jobscustomschedule.Null[string]()
		} else {
			in.Weeks = jobscustomschedule.Value(s)
		}
	}
	if s, present, isNull, ok := a.readNullableString(c, body, "hours"); !ok {
		return jobscustomschedule.UpdateInput{}, false
	} else if present {
		if isNull {
			in.Hours = jobscustomschedule.Null[string]()
		} else {
			in.Hours = jobscustomschedule.Value(s)
		}
	}
	if n, present, ok := a.readInt(c, body, "status"); !ok {
		return jobscustomschedule.UpdateInput{}, false
	} else if present {
		in.Status = jobscustomschedule.Value(n)
	}

	return in, true
}

// bindBatchStatus parses the batch-status body per
// CustomScheduleTaskBatchStatusValidate: keys must be exactly {ids, status};
// ids must be a non-empty list (max 1000) of positive integers (1..4294967295);
// status must be a strict 0|1 integer.
func (a *CustomScheduleApi) bindBatchStatus(c *gin.Context) ([]int64, int, bool) {
	body, ok := a.readBody(c)
	if !ok {
		return nil, 0, false
	}
	for k := range body {
		if k != "ids" && k != "status" {
			a.validationFailed(c)
			return nil, 0, false
		}
	}

	rawIDs, present := body["ids"]
	if !present || isJSONNull(rawIDs) {
		a.validationFailed(c)
		return nil, 0, false
	}
	var ids []int64
	if err := json.Unmarshal(rawIDs, &ids); err != nil {
		a.validationFailed(c)
		return nil, 0, false
	}
	if len(ids) == 0 || len(ids) > batchMax {
		a.validationFailed(c)
		return nil, 0, false
	}
	for _, id := range ids {
		if id < 1 || id > batchIDMax {
			a.validationFailed(c)
			return nil, 0, false
		}
	}

	rawStatus, present := body["status"]
	if !present || isJSONNull(rawStatus) {
		a.validationFailed(c)
		return nil, 0, false
	}
	var status int
	if err := json.Unmarshal(rawStatus, &status); err != nil {
		a.validationFailed(c)
		return nil, 0, false
	}
	if status != jobscustomschedule.StatusDisabled && status != jobscustomschedule.StatusEnabled {
		a.validationFailed(c)
		return nil, 0, false
	}

	return ids, status, true
}

// ---- response/error mapping ----

// writeServiceError maps the jobs/customschedule service sentinel errors to v11
// machine codes and HTTP statuses, then emits the GVA code/data/msg envelope.
// Unknown errors map to 500 (never a false business rejection).
func (a *CustomScheduleApi) writeServiceError(c *gin.Context, err error) {
	switch jobscustomschedule.Code(err) {
	case jobscustomschedule.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "任务不存在")
	case jobscustomschedule.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case jobscustomschedule.CodeNameDuplicate:
		a.writeError(c, http.StatusUnprocessableEntity, "custom_schedule_task_name_duplicate", "任务名称已存在")
	case jobscustomschedule.CodeBusy:
		a.writeError(c, http.StatusUnprocessableEntity, "custom_schedule_task_busy", "任务正在执行中")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// validationFailed writes the v11 validation_failed envelope (422).
func (a *CustomScheduleApi) validationFailed(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors api/v1/schedules and jobs/backup).
func (a *CustomScheduleApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
