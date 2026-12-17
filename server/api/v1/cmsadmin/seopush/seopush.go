// Package seopush is the HTTP adapter for the D05 后台 SEO 推送 slice
// (v11 app/admin/controller/SeoPush.php, reference/raw/routes.tsv 708-711).
// It maps the already-implemented service slice (service/ssr/seopush
// SeoPushService register/registerBatch/detail/list) onto the /admin/seo-push
// route family:
//
//	POST /admin/seo-push       seo_push.create — 登记单条推送（配额耗尽 429）
//	POST /admin/seo-push/batch seo_push.create — 批量登记（超配额计入 skipped，不报错）
//	GET  /admin/seo-push       seo_push.read   — 历史分页 + 当天配额用量
//	GET  /admin/seo-push/:id   seo_push.read   — 任务详情（不存在 404）
//
// The coarse permission points seo_push.create / seo_push.read are enforced
// here against the actor's Casbin permission set BEFORE any service call,
// mirroring v11 AdminPermission (app/admin/route/route.php:1394-1407: the
// single and batch endpoints share seo_push.create, list and detail share
// seo_push.read). Point registration in the D01 catalog
// (permissions.DefaultCatalog) is left to the integrator — this adapter only
// checks the concrete (path, method) actions.
//
// The adapter never performs outbound I/O: Register/RegisterBatch leave through
// the service's injected Queue boundary, so "无真实外发" is a structural
// property — no code path here performs a network call. The response envelope
// is the admin-side GVA envelope (code/data/msg), except the create endpoint
// which returns HTTP 201 (v11 ApiResponse::ok(..., 201)).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitSeoPushRouter exposes the route group for
// mounting and tests.
package seopush

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	seopushsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seopush"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the seo_push.* permission points (v11
// routes.tsv 708-711: seo_push.create / seo_push.read). v11 folds both the
// single and batch registration into seo_push.create and both list and detail
// into seo_push.read. A role holding a point carries exactly these
// (path, method) policies; the super-admin Wildcard authorizes all of them via
// Set.Allows.
var (
	seoPushCreateAction = permissions.Action{Path: "/admin/seo-push", Method: http.MethodPost}
	seoPushBatchAction  = permissions.Action{Path: "/admin/seo-push/batch", Method: http.MethodPost}
	seoPushListAction   = permissions.Action{Path: "/admin/seo-push", Method: http.MethodGet}
	seoPushDetailAction = permissions.Action{Path: "/admin/seo-push/:id", Method: http.MethodGet}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9): page above it is validation_failed,
// which also prevents the (page-1)*per_page offset from overflowing.
const pageMax = 1000000000

// perPageMax is the v11 Pagination per_page upper bound (100).
const perPageMax = 100

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Service is the minimal slice of seopush.Service this adapter needs. A
// concrete *seopush.Service satisfies it; defining the interface here keeps
// the adapter decoupled from the service's full surface.
type Service interface {
	Register(ctx context.Context, in seopushsvc.RegisterInput, adminID *int64) (seopushsvc.TaskView, error)
	RegisterBatch(ctx context.Context, in seopushsvc.BatchInput, adminID *int64) (seopushsvc.BatchResult, error)
	Detail(ctx context.Context, id int64) (seopushsvc.TaskView, error)
	List(ctx context.Context, in seopushsvc.ListInput) (seopushsvc.ListResult, error)
}

// SeoPushApi is the HTTP adapter for the /admin/seo-push route family.
type SeoPushApi struct {
	svc   Service
	actor ActorResolver
}

// NewSeoPushApi builds the adapter. svc and actor are required: a nil actor
// forces default deny (403), and a nil svc is a programming error surfaced as
// 500 on first use.
func NewSeoPushApi(svc Service, actor ActorResolver) *SeoPushApi {
	return &SeoPushApi{svc: svc, actor: actor}
}

// InitSeoPushRouter mounts the /admin/seo-push route family (reference/raw/
// routes.tsv 708-711) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitSeoPushRouter(group *gin.RouterGroup, api *SeoPushApi) {
	group.POST("seo-push", api.Create)
	group.POST("seo-push/batch", api.Batch)
	group.GET("seo-push", api.List)
	group.GET("seo-push/:id", api.Detail)
}

// Create handles POST /admin/seo-push: registers one push task and enqueues it
// on seo.push. Quota exhausted returns 429 too_many_requests with a
// Retry-After header (seconds until the next server-local day). Coarse point:
// seo_push.create. Returns the formatted task with HTTP 201 (v11 SeoPush::store).
func (a *SeoPushApi) Create(c *gin.Context) {
	id, _, ok := a.authorized(c, seoPushCreateAction)
	if !ok {
		return
	}
	in, ok := a.parseCreate(c)
	if !ok {
		return
	}
	adminID := int64(id)
	view, err := a.svc.Register(c.Request.Context(), in, &adminID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: view, Msg: "成功"})
}

// Batch handles POST /admin/seo-push/batch: registers a batch of push tasks
// across the fan-out sites, counting over-quota rows as skipped (never an
// error — deliberately different from the single Create's 429). Coarse point:
// seo_push.create. Returns the aggregate accepted/skipped/quota_left/sites
// result (v11 SeoPush::batch).
func (a *SeoPushApi) Batch(c *gin.Context) {
	id, _, ok := a.authorized(c, seoPushBatchAction)
	if !ok {
		return
	}
	in, ok := a.parseBatch(c)
	if !ok {
		return
	}
	adminID := int64(id)
	result, err := a.svc.RegisterBatch(c.Request.Context(), in, &adminID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(result, c)
}

// List handles GET /admin/seo-push: paginated history (id DESC) with optional
// status/endpoint filters plus the daily quota snapshot, shaped
// {items, pagination:{page, per_page, total, total_pages}, quota} (v11
// SeoPush::index). Coarse point: seo_push.read.
func (a *SeoPushApi) List(c *gin.Context) {
	if _, _, ok := a.authorized(c, seoPushListAction); !ok {
		return
	}
	in, page, perPage, ok := a.parseListQuery(c)
	if !ok {
		return
	}
	res, err := a.svc.List(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (res.Total + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": res.Items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       res.Total,
			"total_pages": totalPages,
		},
		"quota": res.Quota,
	}, c)
}

// Detail handles GET /admin/seo-push/:id: returns one task or 404 not_found
// (v11 SeoPush::show). Coarse point: seo_push.read.
func (a *SeoPushApi) Detail(c *gin.Context) {
	if _, _, ok := a.authorized(c, seoPushDetailAction); !ok {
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
	response.OkWithData(view, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the
// actor's id and set, or writes the failure response (401 unauthorized / 403
// forbidden) and returns ok=false. It runs before any validation and before
// any service call, so a denied request never reads or writes a row.
func (a *SeoPushApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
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

// writeServiceError maps the seopush service sentinel errors to v11 machine
// codes and HTTP statuses (422 validation_failed / 429 too_many_requests with
// Retry-After / 404 not_found / 500 internal_error).
func (a *SeoPushApi) writeServiceError(c *gin.Context, err error) {
	switch seopushsvc.Code(err) {
	case seopushsvc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, seopushsvc.CodeValidationFailed, "参数校验失败")
	case seopushsvc.CodeTooManyRequests:
		var qee *seopushsvc.QuotaExhaustedError
		if errors.As(err, &qee) {
			seconds := int(qee.RetryAfter.Seconds())
			if seconds < 1 {
				seconds = 1
			}
			c.Header("Retry-After", strconv.Itoa(seconds))
		}
		a.writeError(c, http.StatusTooManyRequests, seopushsvc.CodeTooManyRequests, "今日推送配额已用尽")
	case seopushsvc.CodeNotFound:
		a.writeError(c, http.StatusNotFound, seopushsvc.CodeNotFound, "推送任务不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *SeoPushApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *SeoPushApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
