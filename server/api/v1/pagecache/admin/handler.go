// Package admin is the HTTP adapter for the D05 后台页面缓存管理 slice (v11
// app/admin/controller/PageCache.php purge/warm/warmIndex/warmShow,
// reference/raw/routes.tsv 208–211). It maps the already-implemented service
// slices onto the /admin/page-cache route family:
//
//	POST /admin/page-cache/purge        page_cache.update — 按标签或全量清除
//	POST /admin/page-cache/warm         page_cache.update — 登记一次预热任务
//	GET  /admin/page-cache/warms        page_cache.read   — 预热任务列表（分页）
//	GET  /admin/page-cache/warms/:id    page_cache.read   — 任务详情/进度
//
// 清除复用 cachestore.Service.InvalidateTag/PurgeAll（SCAN+DEL，绝不
// FLUSHDB/FLUSHALL——cachestore.Client 类型本身就不含 flush 命令，类型系统
// 强制；Valkey 不可达时二者返回显式 error，此处映射为 500 internal_error，
// 不静默）。预热复用 cachewarm.Service.Register/List/Detail；force_refresh
// 只来自任务来源（登记请求），真实访客读路径（cachegate）没有该字段、恒为
// false。static_disabled→403、static_warm_already_running→422、
// validation_failed→422、not_found→404、static_warm_enqueue_failed→503 均为
// cachewarm.Code 的 1:1 映射。
//
// 权限点 page_cache.read/page_cache.update 的粗粒度点在此按具体 (path,
// method) 动作校验，与 siblings（sites/vod/backup 适配器）同一口径：在调用
// 任何 service 之前解析 actor 并判定，拒绝的请求绝不触库/入队（默认拒绝）。
// 权限点注册进 D01 目录（permissions.DefaultCatalog）与生产 ActorResolver
// 由整合人负责，本包只声明动作集与 InitPageCacheAdminRouter 挂载入口。
package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewarm"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// v11 app/admin/route/route.php:573/597/599/601. A role holding a point
// carries exactly these (path, method) policies; the super-admin Wildcard
// authorizes all of them via Set.Allows. purge 与 warm 都折叠进
// page_cache.update（v11 对同一资源不为每个写动作各开一个点），列表与详情
// 折叠进 page_cache.read。
var (
	purgeAction      = permissions.Action{Path: "/admin/page-cache/purge", Method: http.MethodPost}
	warmAction       = permissions.Action{Path: "/admin/page-cache/warm", Method: http.MethodPost}
	warmsListAction  = permissions.Action{Path: "/admin/page-cache/warms", Method: http.MethodGet}
	warmDetailAction = permissions.Action{Path: "/admin/page-cache/warms/:id", Method: http.MethodGet}
)

// Compile-time contract: the production service slices satisfy the narrow
// boundaries this adapter consumes. cachestore.Service has no flush command on
// its Client surface, so PurgeAll is SCAN+DEL by construction.
var (
	_ Purger = (*cachestore.Service)(nil)
	_ Warmer = (*cachewarm.Service)(nil)
)

// pageMax is v11 Pagination::PAGE_MAX (1e9); perPageMax is the per_page upper
// bound (100). Mirrored from the sibling admin adapters.
const (
	pageMax    = 1000000000
	perPageMax = 100
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Purger is the page-cache invalidation boundary this adapter needs.
// *cachestore.Service satisfies it (InvalidateTag/PurgeAll both return an
// explicit error when Valkey is unreachable — cache.md §8).
type Purger interface {
	InvalidateTag(ctx context.Context, tag string) (int, error)
	PurgeAll(ctx context.Context) (int, error)
}

// Warmer is the page-cache warm-task boundary this adapter needs.
// *cachewarm.Service satisfies it (Register/List/Detail).
type Warmer interface {
	Register(ctx context.Context, in cachewarm.RegisterInput) (cachewarm.TaskView, error)
	List(ctx context.Context, in cachewarm.ListInput) (cachewarm.ListResult, error)
	Detail(ctx context.Context, id int64) (cachewarm.TaskView, error)
}

// Api is the HTTP adapter for the /admin/page-cache route family.
type Api struct {
	purger Purger
	warmer Warmer
	actor  ActorResolver
}

// NewApi builds the adapter. purger and warmer are required (a nil one is a
// programming error and panics immediately — the endpoints are unusable
// without their service). actor may be nil to deny every request (default
// deny), exactly like the sibling adapters.
func NewApi(purger Purger, warmer Warmer, actor ActorResolver) *Api {
	if purger == nil {
		panic("pagecache/admin: nil purger")
	}
	if warmer == nil {
		panic("pagecache/admin: nil warmer")
	}
	return &Api{purger: purger, warmer: warmer, actor: actor}
}

// InitPageCacheAdminRouter mounts the /admin/page-cache route family
// (reference/raw/routes.tsv 208–211) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
// The two static paths (purge/warm/warms) are declared before the :id param
// route so gin's static-over-param precedence is explicit.
func InitPageCacheAdminRouter(group *gin.RouterGroup, api *Api) {
	group.POST("page-cache/purge", api.Purge)
	group.POST("page-cache/warm", api.Warm)
	group.GET("page-cache/warms", api.Warms)
	group.GET("page-cache/warms/:id", api.WarmDetail)
}

// ==================================================================
// Purge (V15054).
// ==================================================================

// Purge handles POST /admin/page-cache/purge. Coarse point: page_cache.update.
// The body is exactly one of {"all": true} (full purge) or {"tags": [...]}
// (per-tag purge), mirroring v11 PageCache::purge: any query parameter, any
// unknown key, both/neither of all/tags, all !== true, an empty/non-list tags
// or a non-string/blank element all map to 422 validation_failed. A store
// error (Valkey unreachable) is surfaced as an explicit 500 internal_error —
// the purge is never silently reported as done.
func (a *Api) Purge(c *gin.Context) {
	if _, ok := a.authorized(c, purgeAction); !ok {
		return
	}
	// v11 purge 不接受任何查询参数（$this->request->get() !== []）。
	if len(c.Request.URL.Query()) != 0 {
		a.writeInvalid(c)
		return
	}
	raw, ok := a.bindObject(c)
	if !ok {
		return
	}
	for k := range raw {
		if k != "tags" && k != "all" {
			a.writeInvalid(c)
			return
		}
	}
	_, hasTags := raw["tags"]
	_, hasAll := raw["all"]
	if hasTags == hasAll {
		// 都没传或都传了：二选一约束不满足。
		a.writeInvalid(c)
		return
	}

	if hasAll {
		var all bool
		if err := json.Unmarshal(raw["all"], &all); err != nil || !all {
			a.writeInvalid(c)
			return
		}
		purged, err := a.purger.PurgeAll(c.Request.Context())
		if err != nil {
			a.writeStoreError(c)
			return
		}
		response.OkWithData(gin.H{"mode": "all", "purged": purged}, c)
		return
	}

	var tags []string
	if err := json.Unmarshal(raw["tags"], &tags); err != nil || len(tags) == 0 {
		a.writeInvalid(c)
		return
	}
	for _, tag := range tags {
		if strings.TrimSpace(tag) == "" {
			a.writeInvalid(c)
			return
		}
	}
	purged := 0
	for _, tag := range tags {
		n, err := a.purger.InvalidateTag(c.Request.Context(), tag)
		if err != nil {
			a.writeStoreError(c)
			return
		}
		purged += n
	}
	response.OkWithData(gin.H{"mode": "tags", "tags": tags, "purged": purged}, c)
}

// ==================================================================
// Warm (V15118).
// ==================================================================

// warmRequest is the POST /admin/page-cache/warm body (the simplified
// explicit-URL contract of cachewarm.RegisterInput, cache.md §6): urls is the
// non-empty page-URL list the worker warms; force_refresh is the
// task-source-only flag (accepted and stored, never interpreted here).
type warmRequest struct {
	URLs         []string `json:"urls"`
	ForceRefresh bool     `json:"force_refresh"`
}

// Warm handles POST /admin/page-cache/warm: register one warm task and enqueue
// it on static.warm (the real render runs asynchronously). Coarse point:
// page_cache.update. The body whitelist is exactly {urls, force_refresh};
// unknown keys, a non-string-array urls or a non-bool force_refresh are 422
// validation_failed. requested_by is the resolved actor id. Success is 201 with
// the full task view (v11 returns detail(taskId)).
func (a *Api) Warm(c *gin.Context) {
	adminID, ok := a.authorized(c, warmAction)
	if !ok {
		return
	}
	raw, ok := a.bindObject(c)
	if !ok {
		return
	}
	for k := range raw {
		if k != "urls" && k != "force_refresh" {
			a.writeInvalid(c)
			return
		}
	}
	var req warmRequest
	if v, present := raw["urls"]; present {
		if err := json.Unmarshal(v, &req.URLs); err != nil {
			a.writeInvalid(c)
			return
		}
	}
	if v, present := raw["force_refresh"]; present {
		if err := json.Unmarshal(v, &req.ForceRefresh); err != nil {
			a.writeInvalid(c)
			return
		}
	}
	var requestedBy *int64
	if adminID != 0 {
		id := int64(adminID)
		requestedBy = &id
	}
	view, err := a.warmer.Register(c.Request.Context(), cachewarm.RegisterInput{
		URLs:         req.URLs,
		ForceRefresh: req.ForceRefresh,
		AdminID:      requestedBy,
	})
	if err != nil {
		a.writeWarmError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: view, Msg: "成功"})
}

// ==================================================================
// Warm list / detail (V15211 / V15253).
// ==================================================================

// Warms handles GET /admin/page-cache/warms: paginated warm-task list ordered
// id desc. Coarse point: page_cache.read. Only page/per_page are read
// (defaults 1/20); out-of-bound values are 422 validation_failed.
func (a *Api) Warms(c *gin.Context) {
	if _, ok := a.authorized(c, warmsListAction); !ok {
		return
	}
	page, perPage, ok := a.pageParams(c)
	if !ok {
		return
	}
	res, err := a.warmer.List(c.Request.Context(), cachewarm.ListInput{Page: page, PerPage: perPage})
	if err != nil {
		a.writeWarmError(c, err)
		return
	}
	writePaginated(c, res.Items, page, perPage, res.Total)
}

// WarmDetail handles GET /admin/page-cache/warms/:id: task detail/progress
// (the front-end polls it). Coarse point: page_cache.read. A non-existent id
// maps to 404 not_found.
func (a *Api) WarmDetail(c *gin.Context) {
	if _, ok := a.authorized(c, warmDetailAction); !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	view, err := a.warmer.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeWarmError(c, err)
		return
	}
	response.OkWithData(view, c)
}

// ==================================================================
// Binding helpers.
// ==================================================================

// bindObject reads the request body exactly once and decodes it as a JSON
// object, rejecting a non-object body (array/scalar/null) and an empty body.
func (a *Api) bindObject(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeInvalid(c)
		return nil, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		a.writeInvalid(c)
		return nil, false
	}
	return raw, true
}

// pageParams parses the whitelisted page/per_page query values with v11
// Pagination bounds (page ∈ [1, 1e9], per_page ∈ [1, 100]); defaults 1/20.
// Non-integer or out-of-bound values are 422 validation_failed. v11 warmIndex
// does not reject unknown query keys, so neither does this adapter (only
// page/per_page are read).
func (a *Api) pageParams(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeInvalid(c)
			return 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeInvalid(c)
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// pathID parses and validates the :id path parameter (strict positive int64).
func (a *Api) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		a.writeInvalid(c)
		return 0, false
	}
	return n, true
}

// ==================================================================
// Permission + error mapping.
// ==================================================================

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check before any service call, so a denied request
// never reaches the store or enqueues a job (权限拒绝不查库/不入队). It
// returns the actor id (for warm's requested_by) and ok=false after writing
// the failure response.
func (a *Api) authorized(c *gin.Context, action permissions.Action) (uint, bool) {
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

// writeWarmError maps the cachewarm service sentinel errors to v11 machine
// codes and HTTP statuses, then emits the GVA envelope. Unknown errors map to
// 500 (never a false business rejection).
func (a *Api) writeWarmError(c *gin.Context, err error) {
	switch cachewarm.Code(err) {
	case cachewarm.CodeStaticDisabled:
		a.writeError(c, http.StatusForbidden, cachewarm.CodeStaticDisabled, "静态生成功能当前已被站长关闭")
	case cachewarm.CodeStaticWarmAlreadyRunning:
		a.writeError(c, http.StatusUnprocessableEntity, cachewarm.CodeStaticWarmAlreadyRunning, "已有一次静态生成任务正在执行，请稍后再试")
	case cachewarm.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, cachewarm.CodeValidationFailed, "参数校验失败")
	case cachewarm.CodeNotFound:
		a.writeError(c, http.StatusNotFound, cachewarm.CodeNotFound, "预热任务不存在")
	case cachewarm.CodeEnqueueFailed:
		a.writeError(c, http.StatusServiceUnavailable, cachewarm.CodeEnqueueFailed, "预热任务队列投递失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeStoreError maps a cachestore invalidation failure (Valkey unreachable)
// to an explicit 500 internal_error — the purge did not take effect and the
// caller must know (cache.md §8, cachestore.Service doc: admin-triggered writes
// surface their error rather than silently dropping it).
func (a *Api) writeStoreError(c *gin.Context) {
	a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
}

// writeInvalid writes the 422 validation_failed envelope.
func (a *Api) writeInvalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin/sites, jobs/backup and
// vod/admin adapters).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} inside the GVA
// success envelope.
func writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}
