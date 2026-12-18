// Package sitemaps is the HTTP adapter for the D05 后台 sitemap 管理 slice
// (v11 app/admin/controller/Sitemap.php, reference/raw/routes.tsv 471-472).
// It maps the already-implemented service slice (service/ssr/sitemapbuild
// AdminList) and the D16 schedule trigger onto the /admin/sitemaps route
// family:
//
//	GET  /admin/sitemaps        sitemap.read   — 分片清单（query 非空 → 422）
//	POST /admin/sitemaps/build  sitemap.update — 入队 sitemap_build，不同步生成
//
// build() 入队而不同步生成（v11 取舍 4）：复用 schedule.ScheduleService.Trigger
// ("sitemap_build", adminID) 这一既有队列边界——trigger 本身就是"写一条 running
// 记录 + 入队 schedule.run"，与本包另起一条队列做的事情完全重复，直接复用即可获得
// 并发保护（同一时刻只有一次 sitemap 生成在跑）与执行历史，不需要重新造一遍。真正
// 的分片生成由 D16 的 schedule.run worker 消费队列后调用 sitemapbuild.Service.Build
// 完成，本适配器绝不在请求内同步调用 Build。
//
// The coarse permission points sitemap.read / sitemap.update are enforced here
// against the actor's Casbin permission set BEFORE any service call, mirroring
// v11 AdminPermission (app/admin/route/route.php:1414-1416: list shares
// sitemap.read, build shares sitemap.update). Point registration in the D01
// catalog (permissions.DefaultCatalog) is left to the integrator — this adapter
// only checks the concrete (path, method) actions.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitSitemapsRouter exposes the route group for
// mounting and tests.
package sitemaps

import (
	"context"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemapbuild"
	"github.com/gin-gonic/gin"
)

// buildScheduleKey is the v11 schedule key sitemap_build is registered under
// (app/admin/controller/Sitemap.php:61
// ScheduleService::trigger('sitemap_build', ...)).
const buildScheduleKey = "sitemap_build"

// Canonical Casbin actions for the sitemap.* permission points (v11 routes.tsv
// 471-472: sitemap.read / sitemap.update). A role holding a point carries
// exactly these (path, method) policies; the super-admin Wildcard authorizes
// both via Set.Allows.
var (
	sitemapListAction  = permissions.Action{Path: "/admin/sitemaps", Method: http.MethodGet}
	sitemapBuildAction = permissions.Action{Path: "/admin/sitemaps/build", Method: http.MethodPost}
)

// Compile-time reuse guards: the real service and the real schedule service
// satisfy this adapter's narrow boundaries. AdminList powers GET; Trigger
// (schedule.ScheduleService) powers POST — neither boundary is re-implemented
// here, so "复用 sitemapbuild.AdminList + 队列边界" is structural.
var (
	_ Service = (*sitemapbuild.Service)(nil)
	_ Trigger = (*schedule.ScheduleService)(nil)
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Service is the minimal slice of sitemapbuild.Service this adapter needs for
// the list endpoint. A concrete *sitemapbuild.Service satisfies it. It
// deliberately exposes only AdminList — not Build — so the adapter can never
// synchronously generate shards (the build runs in the D16 worker, not here).
type Service interface {
	AdminList(ctx context.Context) ([]sitemapbuild.Item, error)
}

// Trigger is the schedule boundary the build endpoint enqueues through. A
// concrete *schedule.ScheduleService satisfies it: Trigger("sitemap_build",
// adminID) writes one running schedule_run row and enqueues the schedule.run
// job, exactly like v11 ScheduleService::trigger('sitemap_build', ...). The
// actual shard generation runs later in the worker, never in this request.
type Trigger interface {
	Trigger(ctx context.Context, key string, adminID int64) (schedule.Run, error)
}

// SitemapsApi is the HTTP adapter for the /admin/sitemaps route family.
type SitemapsApi struct {
	svc     Service
	trigger Trigger
	actor   ActorResolver
}

// NewSitemapsApi builds the adapter. svc, trigger and actor are required: a
// nil actor forces default deny (403); a nil svc/trigger is a programming error
// (the adapter is never usable without them).
func NewSitemapsApi(svc Service, trigger Trigger, actor ActorResolver) *SitemapsApi {
	return &SitemapsApi{svc: svc, trigger: trigger, actor: actor}
}

// InitSitemapsRouter mounts the /admin/sitemaps route family (reference/raw/
// routes.tsv 471-472) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitSitemapsRouter(group *gin.RouterGroup, api *SitemapsApi) {
	group.GET("sitemaps", api.List)
	group.POST("sitemaps/build", api.Build)
}

// List handles GET /admin/sitemaps: the per-domain shard manifest list (v11
// Sitemap::index). Coarse point: sitemap.read. Any query string is rejected
// 422 (v11 `$this->request->get() !== []`), because the endpoint takes no
// query parameters at all — not even page/per_page.
func (a *SitemapsApi) List(c *gin.Context) {
	if _, _, ok := a.authorized(c, sitemapListAction); !ok {
		return
	}
	if len(c.Request.URL.Query()) != 0 {
		a.invalid(c)
		return
	}
	items, err := a.svc.AdminList(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(gin.H{"items": items}, c)
}

// Build handles POST /admin/sitemaps/build: enqueues one sitemap_build run via
// the schedule trigger (v11 Sitemap::build). Coarse point: sitemap.update. The
// body must carry no data (v11 `(array)$this->request->post() === []`),
// otherwise 422. Returns the running run view with HTTP 201 — the build itself
// runs in the worker later, never in this request.
func (a *SitemapsApi) Build(c *gin.Context) {
	id, _, ok := a.authorized(c, sitemapBuildAction)
	if !ok {
		return
	}
	if !a.emptyBody(c) {
		return
	}
	run, err := a.trigger.Trigger(c.Request.Context(), buildScheduleKey, int64(id))
	if err != nil {
		a.writeTriggerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{
		Code: response.SUCCESS,
		Data: formatRun(run),
		Msg:  "成功",
	})
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check. It returns the actor id and set, or writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false. It
// runs before any validation and before any service call, so a denied request
// never reads or writes a row.
func (a *SitemapsApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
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

// writeTriggerError maps the schedule service sentinel errors to v11 machine
// codes and HTTP statuses. sitemap_build is a fixed, non-toggleable key, so
// not_found/schedule_disabled/schedule_already_running only surface on
// registry/迁移 divergence; they are mapped faithfully anyway.
func (a *SitemapsApi) writeTriggerError(c *gin.Context, err error) {
	switch schedule.Code(err) {
	case schedule.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "定时任务不存在")
	case schedule.CodeScheduleDisabled:
		a.writeError(c, http.StatusUnprocessableEntity, "schedule_disabled", "任务已停用")
	case schedule.CodeScheduleAlreadyRunning:
		a.writeError(c, http.StatusUnprocessableEntity, "schedule_already_running", "任务正在运行中")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *SitemapsApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin/seopush and schedules).
func (a *SitemapsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// runTimeLayout is the v11 datetime string used for schedule_run.started_at /
// finished_at (PHP date('Y-m-d H:i:s')).
const runTimeLayout = "2006-01-02 15:04:05"

// runView is the whitelisted run view returned by POST /admin/sitemaps/build
// (v11 ScheduleService::formatRun, same shape as api/v1/schedules). Only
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
