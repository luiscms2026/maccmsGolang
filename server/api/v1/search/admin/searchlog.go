// Package admin is the HTTP adapter for the D04 admin search-log slice:
//
//	GET  /admin/search-logs              search_log.read    — read-only paginated
//	    list of search_query_log rows (optional keyword/mid exact filters,
//	    id DESC), mirroring v11 SearchLog::index / SearchService::adminListLog
//	    (app/admin/controller/SearchLog.php:28, app/common/service/SearchService.php:850,
//	    reference/raw/trace.tsv V21496).
//	POST /admin/search-logs/refresh-hot  search_log.refresh — drain the
//	    search_query_log buffer into the table and invalidate the hot-words cache,
//	    mirroring v11 SearchLog::refreshHot / SearchService::refreshHotWords
//	    (app/admin/controller/SearchLog.php:49, SearchService.php:624,
//	    reference/raw/trace.tsv V21550).
//
// It wires the already-delivered service slices (service/search/adminlog
// Service.AdminListLog and service/search/querylog Refresher.RefreshHotWords)
// to gin: each handler resolves the actor, enforces its permission point BEFORE
// any service call, validates the query shape and maps the service result onto
// the v11 admin DTO. The response envelope is the admin-side GVA envelope
// (code/data/msg, matching api/v1/cmsadmin and api/v1/ops/audit); the v11
// frontend-native status/error/message/trace_id envelope is applied by the
// integration wiring, not here. Route registration and the
// search_log.read/search_log.refresh permission points are left to the
// integrator; InitSearchLogRouter exposes the route group for mounting and
// tests.
package admin

import (
	"context"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/adminlog"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the two search_log permission points (v11
// app/admin/route/route.php:638,641). A role holding search_log.read carries
// exactly the list (path, method) policy; a role holding search_log.refresh
// carries exactly the refresh policy; the super-admin Wildcard authorizes both
// via Set.Allows. The integrator registers these same (path, method) pairs when
// seeding the search_log.read / search_log.refresh points.
var (
	searchLogListAction    = permissions.Action{Path: "/admin/search-logs", Method: http.MethodGet}
	searchLogRefreshAction = permissions.Action{Path: "/admin/search-logs/refresh-hot", Method: http.MethodPost}
)

// v11 SearchLogListValidate bounds (app/common/validate/SearchLogListValidate.php):
// page >= 1, per_page in [1,100], keyword max 128 characters, mid >= 0.
const (
	perPageMin    = 1
	perPageMax    = 100
	keywordMaxLen = 128
)

// timeLayout is v11 date('Y-m-d H:i:s'), used to render created_at.
const timeLayout = "2006-01-02 15:04:05"

// AdminLogService is the minimal slice of adminlog.Service this adapter needs.
// A concrete *adminlog.Service satisfies it; defining the interface here keeps
// the adapter decoupled and lets tests inject a spy for the error path.
type AdminLogService interface {
	AdminListLog(ctx context.Context, f adminlog.LogFilter, page, perPage int) (adminlog.Page, error)
}

// HotRefresher is the minimal slice of querylog.Refresher this adapter needs.
// A concrete *querylog.Refresher satisfies it.
type HotRefresher interface {
	RefreshHotWords(ctx context.Context) (bufferflush.FlushResult, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// SearchLogApi is the HTTP adapter for the /admin/search-logs route family.
type SearchLogApi struct {
	logs      AdminLogService
	refresher HotRefresher
	actor     ActorResolver
}

// NewSearchLogApi builds the adapter. actor is required: a nil actor forces
// default deny (403). logs/refresher may be nil; the corresponding handler
// then fails closed with 500 internal_error on first use (a programming error,
// never a silent success).
func NewSearchLogApi(logs AdminLogService, refresher HotRefresher, actor ActorResolver) *SearchLogApi {
	return &SearchLogApi{logs: logs, refresher: refresher, actor: actor}
}

// InitSearchLogRouter mounts the /admin/search-logs route family
// (reference/raw/routes.tsv lines 221-222) onto the given router group. The
// caller owns the group prefix (/admin) and the JWT + permission middleware
// upstream.
func InitSearchLogRouter(group *gin.RouterGroup, api *SearchLogApi) {
	group.GET("search-logs", api.List)
	group.POST("search-logs/refresh-hot", api.RefreshHot)
}

// logDTO is the wire shape of one search_query_log row (v11
// adminListLog's `{id, user_id, mid, keyword, lang, created_at}` projection).
// created_at is null when the stored column is NULL.
type logDTO struct {
	ID        int64   `json:"id"`
	UserID    int64   `json:"user_id"`
	Mid       int     `json:"mid"`
	Keyword   string  `json:"keyword"`
	Lang      string  `json:"lang"`
	CreatedAt *string `json:"created_at"`
}

// toDTO projects a service LogRow into the wire view, rendering created_at as
// v11 date('Y-m-d H:i:s').
func toDTO(r adminlog.LogRow) logDTO {
	var createdAt *string
	if r.CreatedAt != nil {
		s := r.CreatedAt.Format(timeLayout)
		createdAt = &s
	}
	return logDTO{
		ID:        r.ID,
		UserID:    r.UserID,
		Mid:       r.Mid,
		Keyword:   r.Keyword,
		Lang:      r.Lang,
		CreatedAt: createdAt,
	}
}

// refreshResultDTO is the v11 refreshHotWords() return shape
// `{locked, batches, rows, aborted}`. The Go bufferflush FlushResult carries an
// extra StuckUncleaned diagnostic that is not part of the v11 contract, so it is
// deliberately not serialized here.
type refreshResultDTO struct {
	Locked  bool `json:"locked"`
	Batches int  `json:"batches"`
	Rows    int  `json:"rows"`
	Aborted bool `json:"aborted"`
}

// List handles GET /admin/search-logs: read-only, filtered (keyword/mid exact
// match), id DESC pagination with {items, pagination:{page, per_page, total,
// total_pages}} (v11 ApiResponse::paginated). Coarse point: search_log.read.
func (a *SearchLogApi) List(c *gin.Context) {
	if _, ok := a.authorized(c, searchLogListAction); !ok {
		return
	}
	f, page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}
	if a.logs == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	res, err := a.logs.AdminListLog(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items := make([]logDTO, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, toDTO(it))
	}
	a.writePaginated(c, items, page, perPage, res.Total)
}

// RefreshHot handles POST /admin/search-logs/refresh-hot: drain the
// search_query_log buffer into the table and invalidate the hot-words cache,
// returning the v11 `{locked, batches, rows, aborted}` flush outcome. Coarse
// point: search_log.refresh.
func (a *SearchLogApi) RefreshHot(c *gin.Context) {
	if _, ok := a.authorized(c, searchLogRefreshAction); !ok {
		return
	}
	if a.refresher == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	res, err := a.refresher.RefreshHotWords(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(refreshResultDTO{
		Locked:  res.Locked,
		Batches: res.Batches,
		Rows:    res.Rows,
		Aborted: res.Aborted,
	}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the set,
// or writes the failure response (401 unauthorized / 403 forbidden) and returns
// ok=false. It runs before any validation and before any service call.
func (a *SearchLogApi) authorized(c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return nil, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	return set, true
}

// listQuery parses and validates the GET /admin/search-logs query string
// against SearchLogListValidate + the controller's filter assembly, building
// the adminlog.LogFilter. page >= 1, per_page in [1,100], keyword <= 128 runes
// (exact match, skipped when empty), mid >= 0 (applied when present, including
// the module=all value 0). Anything invalid is 422 validation_failed. Unknown
// query keys are ignored (v11 SearchLog::index has no array_diff_key check,
// unlike the frontend /api/search).
func (a *SearchLogApi) listQuery(c *gin.Context) (adminlog.LogFilter, int, int, bool) {
	var f adminlog.LogFilter

	if v, present := c.GetQuery("keyword"); present {
		if utf8.RuneCountInString(v) > keywordMaxLen {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		if v != "" {
			f.Keyword = v
		}
	}
	if v, present := c.GetQuery("mid"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.Mid = &n
	}

	page, perPage, ok := a.pageParams(c)
	if !ok {
		return f, 0, 0, false
	}
	return f, page, perPage, true
}

// pageParams parses the optional page/per_page query params (defaults 1/20),
// mirroring v11 SearchLogListValidate bounds: page >= 1, per_page in [1,100];
// anything else is 422 validation_failed.
func (a *SearchLogApi) pageParams(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < perPageMin || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} in the GVA success
// envelope.
func (a *SearchLogApi) writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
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

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.CardsApi /
// ops/audit).
func (a *SearchLogApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
