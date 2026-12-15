// Package schedules is the HTTP adapter for the D16 scheduled-task manual
// trigger slice (16-jobs.md A 核心功能, reference/raw/routes.tsv lines
// 393-396). It mounts the /admin/schedules route family and maps the
// already-implemented service rules (server/service/jobs/schedule) to HTTP:
//
//   - POST /admin/schedules/:key/run  -> schedule.run   (manual trigger)
//   - GET  /admin/schedules           -> schedule.read  (registry list)
//   - GET  /admin/schedules/:key/runs -> schedule.read  (manual-run history)
//   - PUT  /admin/schedules/:key/enabled -> schedule.toggle (per-task toggle)
//
// The permission rules and the trigger transaction live in the schedule
// service package; this adapter only performs the v11 controller-level duties:
// resolve the actor, enforce the coarse permission point before any service
// call, then map the service's sentinel errors to HTTP (404 not_found, 422
// schedule_disabled / schedule_already_running / schedule_not_toggleable).
//
// Authorization defaults to deny: a nil ActorResolver rejects every request,
// and an actor with an empty or insufficient permission set is refused, so
// the adapter can never trigger a task without a working authorization
// boundary wired in.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitScheduleRouter exposes the route group for
// mounting and tests.
package schedules

import (
	"context"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the schedule permission points (v11 routes.tsv
// 393-396: schedule.read / schedule.run / schedule.toggle). They mirror the
// (path, method) policies a role holding one of those points carries, and the
// super-admin Wildcard authorizes all of them via Set.Allows.
var (
	scheduleActionReadList = permissions.Action{Path: "/admin/schedules", Method: http.MethodGet}
	scheduleActionReadRuns = permissions.Action{Path: "/admin/schedules/:key/runs", Method: http.MethodGet}
	scheduleActionRun      = permissions.Action{Path: "/admin/schedules/:key/run", Method: http.MethodPost}
	scheduleActionToggle   = permissions.Action{Path: "/admin/schedules/:key/enabled", Method: http.MethodPut}
)

// runTimeLayout is the v11 datetime string used for schedule_run.started_at /
// finished_at (PHP date('Y-m-d H:i:s')).
const runTimeLayout = "2006-01-02 15:04:05"

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// ScheduleService is the minimal slice of schedule.ScheduleService this
// adapter needs. A concrete *schedule.ScheduleService satisfies it.
type ScheduleService interface {
	Trigger(ctx context.Context, key string, adminID int64) (schedule.Run, error)
	SetEnabled(ctx context.Context, key string, enabled bool) error
	ListRuns(ctx context.Context, key string, page, perPage int) (schedule.RunPage, error)
	List(ctx context.Context) ([]schedule.ScheduleItem, error)
}

// ScheduleApi is the HTTP adapter for the /admin/schedules route family.
type ScheduleApi struct {
	service ScheduleService
	actor   ActorResolver
}

// NewScheduleApi builds the adapter. service and actor are required: a nil
// actor forces default deny, and a nil service is a programming error that
// will panic on first use (the adapter is never usable without the service).
func NewScheduleApi(service ScheduleService, actor ActorResolver) *ScheduleApi {
	return &ScheduleApi{service: service, actor: actor}
}

// InitScheduleRouter mounts the /admin/schedules route family (reference/raw/
// routes.tsv 393-396) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitScheduleRouter(group *gin.RouterGroup, api *ScheduleApi) {
	group.GET("schedules", api.List)
	group.POST("schedules/:key/run", api.Run)
	group.GET("schedules/:key/runs", api.ListRuns)
	group.PUT("schedules/:key/enabled", api.SetEnabled)
}

// runView is the whitelisted run view (v11 ScheduleService::formatRun). Only
// non-sensitive run columns are exposed; times are formatted as v11 datetime
// strings and null output/finished_at stay null.
type runView struct {
	ID          int64   `json:"id"`
	ScheduleKey string  `json:"schedule_key"`
	TriggerType string  `json:"trigger_type"`
	Status      string  `json:"status"`
	AdminID     *int64  `json:"admin_id"`
	StartedAt   string  `json:"started_at"`
	FinishedAt  *string `json:"finished_at"`
	Output      *string `json:"output"`
}

// scheduleItemView is the registry-list entry (v11 ScheduleService::list).
// next_run_at is deliberately omitted: the Go service does not yet model it.
type scheduleItemView struct {
	Key         string             `json:"key"`
	Command     string             `json:"command"`
	Description string             `json:"description"`
	Frequency   schedule.Frequency `json:"frequency"`
	Enabled     bool               `json:"enabled"`
	Toggleable  bool               `json:"toggleable"`
	LastRun     *runView           `json:"last_run"`
}

// Run handles POST /admin/schedules/:key/run. Coarse point: schedule.run. It
// validates the key against the registry (404 not_found), performs the locked
// trigger transaction (422 schedule_disabled / schedule_already_running), and
// returns the new running run view with 201 (v11 Schedule::run returns 201) —
// without executing the command synchronously.
func (a *ScheduleApi) Run(c *gin.Context) {
	id, _, ok := a.authorized(c, scheduleActionRun)
	if !ok {
		return
	}
	key := c.Param("key")
	run, err := a.service.Trigger(c.Request.Context(), key, int64(id))
	if err != nil {
		a.writeScheduleError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{
		Code: response.SUCCESS,
		Data: formatRun(run),
		Msg:  "成功",
	})
}

// List handles GET /admin/schedules: the explicit registry list decorated with
// the effective enabled state and latest manual run. Coarse point:
// schedule.read.
func (a *ScheduleApi) List(c *gin.Context) {
	if _, _, ok := a.authorized(c, scheduleActionReadList); !ok {
		return
	}
	items, err := a.service.List(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	out := make([]scheduleItemView, 0, len(items))
	for _, it := range items {
		view := scheduleItemView{
			Key:         it.Entry.Key,
			Command:     it.Entry.Command,
			Description: it.Entry.Description,
			Frequency:   it.Entry.Frequency,
			Enabled:     it.Enabled,
			Toggleable:  it.Entry.Toggleable,
		}
		if it.LastRun != nil {
			v := formatRun(*it.LastRun)
			view.LastRun = &v
		}
		out = append(out, view)
	}
	response.OkWithData(gin.H{"items": out}, c)
}

// ListRuns handles GET /admin/schedules/:key/runs: the paginated manual-run
// history for one key, newest first. Coarse point: schedule.read.
func (a *ScheduleApi) ListRuns(c *gin.Context) {
	if _, _, ok := a.authorized(c, scheduleActionReadRuns); !ok {
		return
	}
	key := c.Param("key")
	page, perPage := a.pageParams(c)
	result, err := a.service.ListRuns(c.Request.Context(), key, page, perPage)
	if err != nil {
		a.writeScheduleError(c, err)
		return
	}
	items := make([]runView, 0, len(result.Items))
	for _, r := range result.Items {
		items = append(items, formatRun(r))
	}
	response.OkWithData(gin.H{"items": items, "total": result.Total}, c)
}

// SetEnabled handles PUT /admin/schedules/:key/enabled. Coarse point:
// schedule.toggle. The body must be exactly {"enabled": <bool>}; a string
// "false" or number 0 is a 422 (v11 Schedule::setEnabled).
func (a *ScheduleApi) SetEnabled(c *gin.Context) {
	if _, _, ok := a.authorized(c, scheduleActionToggle); !ok {
		return
	}
	key := c.Param("key")
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Enabled == nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if err := a.service.SetEnabled(c.Request.Context(), key, *in.Enabled); err != nil {
		a.writeScheduleError(c, err)
		return
	}
	// v11 returns toggleable:true — setEnabled only succeeds for toggleable
	// tasks (schedule_not_toggleable otherwise).
	response.OkWithData(gin.H{"key": key, "enabled": *in.Enabled, "toggleable": true}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check. It returns the actor id and set, or writes
// the failure response and returns ok=false.
func (a *ScheduleApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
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

// pageParams reads the optional page/per_page query params (defaults 1/20).
func (a *ScheduleApi) pageParams(c *gin.Context) (int, int) {
	page, perPage := 1, 20
	if v, err := strconv.Atoi(c.Query("page")); err == nil && v > 0 {
		page = v
	}
	if v, err := strconv.Atoi(c.Query("per_page")); err == nil && v > 0 {
		perPage = v
	}
	return page, perPage
}

// writeScheduleError maps the schedule service sentinel errors to v11 machine
// codes and HTTP statuses, then emits the GVA code/data/msg envelope.
func (a *ScheduleApi) writeScheduleError(c *gin.Context, err error) {
	switch schedule.Code(err) {
	case schedule.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "定时任务不存在")
	case schedule.CodeScheduleDisabled:
		a.writeError(c, http.StatusUnprocessableEntity, "schedule_disabled", "任务已停用")
	case schedule.CodeScheduleAlreadyRunning:
		a.writeError(c, http.StatusUnprocessableEntity, "schedule_already_running", "任务正在运行中")
	case schedule.CodeScheduleNotToggleable:
		a.writeError(c, http.StatusUnprocessableEntity, "schedule_not_toggleable", "该任务不可启停")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *ScheduleApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// formatRun converts a schedule.Run into the v11 run view (datetime strings,
// nullable finished_at/output preserved).
func formatRun(r schedule.Run) runView {
	v := runView{
		ID:          r.ID,
		ScheduleKey: r.ScheduleKey,
		TriggerType: r.TriggerType,
		Status:      r.Status,
		AdminID:     r.AdminID,
		StartedAt:   r.StartedAt.Format(runTimeLayout),
		Output:      r.Output,
	}
	if r.FinishedAt != nil {
		s := r.FinishedAt.Format(runTimeLayout)
		v.FinishedAt = &s
	}
	return v
}
