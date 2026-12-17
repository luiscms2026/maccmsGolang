// Package accesslog is the HTTP adapter for the D15「访问日志」admin slice
// (v11 app/admin/controller/AccessLog.php, UserAccessLog.php, Visit.php,
// reference/raw/trace.tsv V45326/V24962/V25023/V31745/V31800). It wires the
// already-delivered service/ops/accesslog services (S1506) to gin:
//
//	GET    /admin/access-logs       access_log.read  (AccessLogService)      — sampled, read-only
//	GET    /admin/user-access-logs  security.read    (UserAccessLogService)
//	DELETE /admin/user-access-logs  security.update  (UserAccessLogService)
//	GET    /admin/visits            visit.read       (VisitService)
//	DELETE /admin/visits            visit.delete     (VisitService)
//
// Every endpoint performs a coarse Casbin permission-point check through the
// ActorResolver's permission set BEFORE any validation or service call, so a
// denied request never reaches the store (无权限 403、越权不读、DELETE 拒绝
// 不误写). The service's own default-deny Authorizer is a second, independent
// fail-closed layer: when it denies, the handler maps the service's
// accesslog.ErrForbidden back to 403 without touching the store. The 401
// (未登录/游客) judgement belongs to the JWT middleware upstream, exactly like
// v11's AdminAuth; a resolver that errors is surfaced as 401.
//
// access_log is sampled and append-only: the package mounts only a list route
// for it — no update/delete endpoint exists (v11 AccessLog controller ships
// none, because an admin-rewritable log is untrustworthy). user_access_log and
// visit DO support batch physical delete via the shared
// accesslog.DecodeDeleteTarget body shape (v11 BatchDeleteTarget: exactly one
// of {ids:[positive ints,1..1000]} or {all:true}).
//
// Query decoding and the cross-field rules (from/to pairing + 7-day range,
// days computation, referer prefix, visit_mid, delete-target semantics) live in
// the service package (decode.go); this adapter only converts the gin query
// string into the single-valued map the service expects and maps service
// errors to v11 machine codes. The response envelope is the admin-side GVA
// envelope (code/data/msg, matching the audit/ipblock siblings); the v11
// frontend-native status/data/trace_id envelope is applied by the integration
// wiring, not here. Route registration is left to the integrator;
// InitAccessLogRouter exposes the route group for mounting and tests.
package accesslog

import (
	"context"
	"net/http"
	"net/url"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	accesslogsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/accesslog"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks. They mirror
// the v11 route table (app/admin/route/route.php):
//
//	access-logs      GET    access_log.read
//	user-access-logs GET    security.read
//	user-access-logs DELETE security.update
//	visits           GET    visit.read
//	visits           DELETE visit.delete
//
// Each point maps to exactly one (path, method) action; the integrator
// registers the permission points so they resolve to these same actions. The
// super-admin Wildcard authorizes all of them via Set.Allows.
var (
	accessLogListAction       = permissions.Action{Path: "/admin/access-logs", Method: http.MethodGet}
	userAccessLogListAction   = permissions.Action{Path: "/admin/user-access-logs", Method: http.MethodGet}
	userAccessLogDeleteAction = permissions.Action{Path: "/admin/user-access-logs", Method: http.MethodDelete}
	visitListAction           = permissions.Action{Path: "/admin/visits", Method: http.MethodGet}
	visitDeleteAction         = permissions.Action{Path: "/admin/visits", Method: http.MethodDelete}
)

// ActorResolver resolves the current admin's identity and permission set from
// the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// AccessLogService is the minimal slice of the delivered
// service/ops/accesslog AccessLogService this adapter needs. A concrete
// *accesslog.AccessLogService satisfies it.
type AccessLogService interface {
	List(ctx context.Context, q accesslogsvc.AccessLogQuery) (accesslogsvc.Page[accesslogsvc.AccessLogRow], error)
}

// UserAccessLogService is the minimal slice of the delivered
// service/ops/accesslog UserAccessLogService this adapter needs.
type UserAccessLogService interface {
	List(ctx context.Context, q accesslogsvc.UserAccessLogQuery) (accesslogsvc.Page[accesslogsvc.UserAccessLogRow], error)
	Delete(ctx context.Context, target accesslogsvc.DeleteTarget) (int, error)
}

// VisitService is the minimal slice of the delivered
// service/ops/accesslog VisitService this adapter needs.
type VisitService interface {
	List(ctx context.Context, q accesslogsvc.VisitQuery) (accesslogsvc.Page[accesslogsvc.VisitRow], error)
	Delete(ctx context.Context, target accesslogsvc.DeleteTarget) (int, error)
}

// AccessLogApi is the HTTP adapter for the /admin/access-logs,
// /admin/user-access-logs and /admin/visits route families.
type AccessLogApi struct {
	accessLog     AccessLogService
	userAccessLog UserAccessLogService
	visit         VisitService
	actor         ActorResolver
}

// NewAccessLogApi builds the adapter. actor is required (a nil actor denies
// every request, default deny); a nil service is a programming error surfaced
// as 500 on first use.
func NewAccessLogApi(accessLog AccessLogService, userAccessLog UserAccessLogService, visit VisitService, actor ActorResolver) *AccessLogApi {
	return &AccessLogApi{accessLog: accessLog, userAccessLog: userAccessLog, visit: visit, actor: actor}
}

// InitAccessLogRouter mounts the three route families (reference/raw/
// routes.tsv) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream; this package adds no
// global wiring.
func InitAccessLogRouter(group *gin.RouterGroup, api *AccessLogApi) {
	group.GET("access-logs", api.ListAccessLogs)
	group.GET("user-access-logs", api.ListUserAccessLogs)
	group.DELETE("user-access-logs", api.DeleteUserAccessLogs)
	group.GET("visits", api.ListVisits)
	group.DELETE("visits", api.DeleteVisits)
}

// accessLogDTO is the wire shape of one access_log row (v11
// AccessLogService::formatRow). is_admin is a bool; created_at is always a
// string (the service maps a NULL column to "").
type accessLogDTO struct {
	ID         int64  `json:"id"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	StatusCode int    `json:"status_code"`
	IP         string `json:"ip"`
	IsAdmin    bool   `json:"is_admin"`
	CreatedAt  string `json:"created_at"`
}

func toAccessLogDTO(r accesslogsvc.AccessLogRow) accessLogDTO {
	return accessLogDTO{
		ID:         r.ID,
		Method:     r.Method,
		Path:       r.Path,
		StatusCode: r.StatusCode,
		IP:         r.IP,
		IsAdmin:    r.IsAdmin,
		CreatedAt:  r.CreatedAt,
	}
}

// userAccessLogDTO is the wire shape of one user_access_log row (v11
// UserAccessLogAdminService::list). created_at is null when the column is
// NULL; is_banned/ip_block_id are the row-level ip-block enrichment.
type userAccessLogDTO struct {
	ID         int64   `json:"id"`
	UserID     int64   `json:"user_id"`
	UserName   string  `json:"user_name"`
	Action     string  `json:"action"`
	Mid        int     `json:"mid"`
	Rid        int     `json:"rid"`
	IP         string  `json:"ip"`
	UA         string  `json:"ua"`
	Anonymized int     `json:"anonymized"`
	CreatedAt  *string `json:"created_at"`
	IsBanned   bool    `json:"is_banned"`
	IPBlockID  *int64  `json:"ip_block_id"`
}

func toUserAccessLogDTO(r accesslogsvc.UserAccessLogRow) userAccessLogDTO {
	return userAccessLogDTO{
		ID:         r.ID,
		UserID:     r.UserID,
		UserName:   r.UserName,
		Action:     r.Action,
		Mid:        r.Mid,
		Rid:        r.Rid,
		IP:         r.IP,
		UA:         r.UA,
		Anonymized: r.Anonymized,
		CreatedAt:  r.CreatedAt,
		IsBanned:   r.IsBanned,
		IPBlockID:  r.IPBlockID,
	}
}

// visitDTO is the wire shape of one visit row (v11 VisitAdminService::list).
// visit_mid is derived by the service: 6 member / 11 guest.
type visitDTO struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	IP        string `json:"ip"`
	Referer   string `json:"referer"`
	CreatedAt string `json:"created_at"`
	VisitMid  int    `json:"visit_mid"`
}

func toVisitDTO(r accesslogsvc.VisitRow) visitDTO {
	return visitDTO{
		ID:        r.ID,
		UserID:    r.UserID,
		IP:        r.IP,
		Referer:   r.Referer,
		CreatedAt: r.CreatedAt,
		VisitMid:  r.VisitMid,
	}
}

// ListAccessLogs handles GET /admin/access-logs: sampled, read-only,
// paginated list (id DESC). Coarse point: access_log.read.
func (a *AccessLogApi) ListAccessLogs(c *gin.Context) {
	if !a.authorized(c, accessLogListAction) {
		return
	}
	q, err := accesslogsvc.DecodeAccessLogQuery(singleQuery(c.Request.URL.Query()))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	pg, err := a.accessLog.List(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]accessLogDTO, 0, len(pg.Items))
	for _, it := range pg.Items {
		items = append(items, toAccessLogDTO(it))
	}
	a.writePaginated(c, items, pg.Page, pg.PerPage, pg.Total)
}

// ListUserAccessLogs handles GET /admin/user-access-logs: paginated risk-log
// list (id DESC) with row-level ip-block enrichment. Coarse point:
// security.read.
func (a *AccessLogApi) ListUserAccessLogs(c *gin.Context) {
	if !a.authorized(c, userAccessLogListAction) {
		return
	}
	q, err := accesslogsvc.DecodeUserAccessLogQuery(singleQuery(c.Request.URL.Query()))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	pg, err := a.userAccessLog.List(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]userAccessLogDTO, 0, len(pg.Items))
	for _, it := range pg.Items {
		items = append(items, toUserAccessLogDTO(it))
	}
	a.writePaginated(c, items, pg.Page, pg.PerPage, pg.Total)
}

// DeleteUserAccessLogs handles DELETE /admin/user-access-logs: batch physical
// delete of {ids:[…]} or {all:true} (v11 BatchDeleteTarget). Coarse point:
// security.update. The response is {deleted:n}; a denied request deletes
// nothing.
func (a *AccessLogApi) DeleteUserAccessLogs(c *gin.Context) {
	if !a.authorized(c, userAccessLogDeleteAction) {
		return
	}
	target, ok := a.decodeDelete(c)
	if !ok {
		return
	}
	n, err := a.userAccessLog.Delete(c.Request.Context(), target)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": n}, c)
}

// ListVisits handles GET /admin/visits: paginated visit list (id DESC) with
// visit_mid derivation. Coarse point: visit.read.
func (a *AccessLogApi) ListVisits(c *gin.Context) {
	if !a.authorized(c, visitListAction) {
		return
	}
	q, err := accesslogsvc.DecodeVisitQuery(singleQuery(c.Request.URL.Query()))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	pg, err := a.visit.List(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]visitDTO, 0, len(pg.Items))
	for _, it := range pg.Items {
		items = append(items, toVisitDTO(it))
	}
	a.writePaginated(c, items, pg.Page, pg.PerPage, pg.Total)
}

// DeleteVisits handles DELETE /admin/visits: batch physical delete of
// {ids:[…]} or {all:true}. Coarse point: visit.delete. The response is
// {deleted:n}; a denied request deletes nothing.
func (a *AccessLogApi) DeleteVisits(c *gin.Context) {
	if !a.authorized(c, visitDeleteAction) {
		return
	}
	target, ok := a.decodeDelete(c)
	if !ok {
		return
	}
	n, err := a.visit.Delete(c.Request.Context(), target)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": n}, c)
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check before any validation or service call (权限拒绝不查
// 库). It returns false after writing the failure response.
func (a *AccessLogApi) authorized(c *gin.Context, action permissions.Action) bool {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	return true
}

// decodeDelete reads and validates the batch-delete body (v11
// BatchDeleteTarget::parse shape) via the service's DecodeDeleteTarget, which
// enforces exactly one of {ids:[1..1000 positive ints]} / {all:true}.
func (a *AccessLogApi) decodeDelete(c *gin.Context) (accesslogsvc.DeleteTarget, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return accesslogsvc.DeleteTarget{}, false
	}
	target, err := accesslogsvc.DecodeDeleteTarget(data)
	if err != nil {
		a.writeServiceError(c, err)
		return accesslogsvc.DeleteTarget{}, false
	}
	return target, true
}

// singleQuery converts the request's url.Values into the single-valued map the
// service's Decode* functions expect (url.Values.Get semantics: the first value
// per key). A key that is present-but-empty stays in the map with an empty
// value (which the decode layer treats as "present" for referer/from/to), while
// an absent key is omitted entirely.
func singleQuery(params url.Values) map[string]string {
	m := make(map[string]string, len(params))
	for k := range params {
		m[k] = params.Get(k)
	}
	return m
}

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} in the GVA success
// envelope.
func (a *AccessLogApi) writePaginated(c *gin.Context, items any, page, perPage, total int) {
	totalPages := 0
	if perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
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

// writeServiceError maps the accesslog service's machine code (accesslog.Code)
// to v11 HTTP statuses and emits the GVA envelope. The message is a fixed
// generic string — the underlying error text is never echoed.
func (a *AccessLogApi) writeServiceError(c *gin.Context, err error) {
	switch accesslogsvc.Code(err) {
	case accesslogsvc.CodeForbidden:
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
	case accesslogsvc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate.
func (a *AccessLogApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
