// Package contentquality is the HTTP adapter for the D02 「内容质量分」 admin
// read-only endpoints (02-vod.md A9; v11 app/admin/controller/ContentQuality.php,
// reference/raw/routes.tsv lines 489–491):
//
//	GET  /admin/content-quality                        content_quality.read — read-only
//	    ranked list of content_quality_score rows (optional mid filter, total_score
//	    sort, closed min_score/max_score interval, exclude_cold_start, page/per_page)
//	    plus the mid-filtered 20-point distribution histogram, mirroring v11
//	    ContentQuality::index / ContentQualityService::listRanking + distribution
//	    (trace.tsv V43296).
//	POST /admin/content-quality/:mid/:rid/recommend     content_quality.read — confirm
//	    (mid, rid) without writing anything, mirroring v11 ContentQuality::recommend /
//	    markRecommend (trace.tsv V43400, issue #738).
//	GET  /admin/content-quality/:mid/:rid               content_quality.read — single
//	    score row plus its content name, mirroring v11 ContentQuality::show / detail
//	    (trace.tsv V43454).
//
// It wires the already-delivered service slices (service/vod/contentquality
// Service and the read-only GORM repository service/vod/contentqualitystore) to
// gin: each handler resolves the actor, enforces the coarse content_quality.read
// permission point BEFORE any service call, validates the query/path shape and
// maps the service result onto the v11 admin DTO. The response envelope is the
// admin-side GVA envelope (code/data/msg, matching api/v1/cmsadmin and
// api/v1/search/admin); the v11 frontend-native status/error/message/trace_id
// envelope is applied by the integration wiring, not here.
//
// Route registration into the global router and the content_quality.read
// permission-point catalog entry stay with the integrator (shared wiring); the
// package exposes InitRouter for mounting and tests and enforces the exact
// (path, method) actions the integrator must register.
package contentquality

import (
	"context"
	"net/http"
	"regexp"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	cq "github.com/flipped-aurora/gin-vue-admin/server/service/vod/contentquality"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/quality"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the three content_quality.read endpoints (v11
// app/admin/route/route.php:1472,1474,1477). A role holding content_quality.read
// carries exactly these (path, method) policies; the super-admin Wildcard
// authorizes all three via Set.Allows. The integrator registers these same
// (path, method) pairs when seeding the content_quality.read point.
var (
	cqListAction      = permissions.Action{Path: "/admin/content-quality", Method: http.MethodGet}
	cqDetailAction    = permissions.Action{Path: "/admin/content-quality/:mid/:rid", Method: http.MethodGet}
	cqRecommendAction = permissions.Action{Path: "/admin/content-quality/:mid/:rid/recommend", Method: http.MethodPost}
)

// v11 AdminContentQualityListValidate bounds (app/common/validate/AdminContentQualityListValidate.php):
// mid ∈ {1,2,12}, sort ∈ {asc,desc}, min_score/max_score ∈ [0,100] with at most
// two decimals, exclude_cold_start ∈ {0,1}, page >= 1, per_page ∈ [1,100].
const (
	perPageMin    = 1
	perPageMax    = 100
	scoreRegexStr = `^\d{1,3}(\.\d{1,2})?$`
)

// scoreRegex is the compiled min_score/max_score shape validator (v11
// AdminContentQualityListValidate: 1–3 integer digits plus an optional 1–2
// decimal digits).
var scoreRegex = regexp.MustCompile(scoreRegexStr)

// allowedQueryKeys is the whitelist of GET /admin/content-quality query keys
// (v11 ContentQuality::index array_diff_key); any other key is 422
// validation_failed.
var allowedQueryKeys = map[string]bool{
	"mid":                true,
	"sort":               true,
	"min_score":          true,
	"max_score":          true,
	"exclude_cold_start": true,
	"page":               true,
	"per_page":           true,
}

// Service is the minimal slice of cq.Service this adapter needs. A concrete
// *cq.Service satisfies it; defining the interface here keeps the adapter
// decoupled and lets tests inject a spy for the error path.
type Service interface {
	ListRanking(ctx context.Context, f cq.ListFilter) (cq.ListResult, error)
	Distribution(ctx context.Context, mid *int) (cq.Distribution, error)
	Detail(ctx context.Context, mid, rid int) (cq.Item, error)
	MarkRecommend(ctx context.Context, mid, rid int) (quality.Confirm, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// ContentQualityApi is the HTTP adapter for the /admin/content-quality route
// family. The service is stateless (it wraps the read-only GORM repository), so
// a single instance is shared across requests.
type ContentQualityApi struct {
	svc   Service
	actor ActorResolver
}

// NewContentQualityApi builds the adapter. actor is required: a nil actor
// forces default deny (403). svc may be nil; the corresponding handler then
// fails closed with 500 internal_error on first use (a programming error,
// never a silent success).
func NewContentQualityApi(svc Service, actor ActorResolver) *ContentQualityApi {
	return &ContentQualityApi{svc: svc, actor: actor}
}

// InitRouter mounts the /admin/content-quality route family
// (reference/raw/routes.tsv lines 489-491) onto the given router group. The
// caller owns the group prefix (/admin) and the JWT + permission middleware
// upstream.
func InitRouter(group *gin.RouterGroup, api *ContentQualityApi) {
	group.GET("content-quality", api.List)
	group.GET("content-quality/:mid/:rid", api.Detail)
	group.POST("content-quality/:mid/:rid/recommend", api.Recommend)
}

// List handles GET /admin/content-quality: read-only ranked list with
// {items, pagination:{page,per_page,total,total_pages}, distribution} (v11
// ApiResponse::ok). Coarse point: content_quality.read.
func (a *ContentQualityApi) List(c *gin.Context) {
	if _, ok := a.authorized(c, cqListAction); !ok {
		return
	}
	f, ok := a.listQuery(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	res, err := a.svc.ListRanking(c.Request.Context(), f)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	// v11 index() calls listRanking and distribution as two separate service
	// passes; the distribution is unaffected by pagination or the score
	// interval (only the mid filter applies).
	dist, err := a.svc.Distribution(c.Request.Context(), f.Mid)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(gin.H{
		"items": res.Items,
		"pagination": gin.H{
			"page":        res.Page,
			"per_page":    res.PerPage,
			"total":       res.Total,
			"total_pages": res.TotalPages,
		},
		"distribution": dist,
	}, c)
}

// Detail handles GET /admin/content-quality/:mid/:rid: a single score row plus
// its content name (v11 ContentQuality::show). Unknown mid is 422
// validation_failed; a missing (mid, rid) row is 404 not_found. Coarse point:
// content_quality.read.
func (a *ContentQualityApi) Detail(c *gin.Context) {
	if _, ok := a.authorized(c, cqDetailAction); !ok {
		return
	}
	mid, rid, ok := a.pathInts(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	item, err := a.svc.Detail(c.Request.Context(), mid, rid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(item, c)
}

// Recommend handles POST /admin/content-quality/:mid/:rid/recommend: confirm
// (mid, rid) without writing anything (v11 ContentQuality::recommend /
// markRecommend, issue #738). Unknown mid is 422 validation_failed; a missing
// (mid, rid) row is 404 not_found. Coarse point: content_quality.read.
func (a *ContentQualityApi) Recommend(c *gin.Context) {
	if _, ok := a.authorized(c, cqRecommendAction); !ok {
		return
	}
	mid, rid, ok := a.pathInts(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	confirm, err := a.svc.MarkRecommend(c.Request.Context(), mid, rid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"mid": confirm.Mid, "rid": confirm.RID}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the set,
// or writes the failure response (401 unauthorized / 403 forbidden) and returns
// ok=false. It runs before any validation and before any service call.
func (a *ContentQualityApi) authorized(c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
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

// listQuery parses and validates the GET /admin/content-quality query string
// against AdminContentQualityListValidate plus the controller's filter
// assembly, building the cq.ListFilter. Anything invalid is 422
// validation_failed; unknown query keys are 422 (v11 array_diff_key). An empty
// value for mid/min_score/max_score is treated as absent (v11 think-validate
// skips empty non-required fields and the controller maps an empty value to null).
func (a *ContentQualityApi) listQuery(c *gin.Context) (cq.ListFilter, bool) {
	for key := range c.Request.URL.Query() {
		if !allowedQueryKeys[key] {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return cq.ListFilter{}, false
		}
	}

	var f cq.ListFilter

	if v, present := c.GetQuery("mid"); present && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || !quality.IsKnownMid(n) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return cq.ListFilter{}, false
		}
		f.Mid = &n
	}

	f.Sort = "desc"
	if v, present := c.GetQuery("sort"); present {
		if v != "" && v != "asc" && v != "desc" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return cq.ListFilter{}, false
		}
		f.Sort = v
	}

	if v, present := c.GetQuery("min_score"); present && v != "" {
		n, ok := a.parseScore(c, v)
		if !ok {
			return cq.ListFilter{}, false
		}
		f.MinScore = &n
	}
	if v, present := c.GetQuery("max_score"); present && v != "" {
		n, ok := a.parseScore(c, v)
		if !ok {
			return cq.ListFilter{}, false
		}
		f.MaxScore = &n
	}

	if v, present := c.GetQuery("exclude_cold_start"); present {
		switch v {
		case "1":
			f.ExcludeColdStart = true
		case "0", "":
			f.ExcludeColdStart = false
		default:
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return cq.ListFilter{}, false
		}
	}

	page, perPage, ok := a.pageParams(c)
	if !ok {
		return cq.ListFilter{}, false
	}
	f.Page = page
	f.PerPage = perPage

	return f, true
}

// parseScore validates one min_score/max_score value against the v11 shape
// (1–3 digits, optional 1–2 decimals) and the closed [0,100] range, returning
// the float value or writing 422.
func (a *ContentQualityApi) parseScore(c *gin.Context, v string) (float64, bool) {
	if !scoreRegex.MatchString(v) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n < 0 || n > 100 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// pageParams parses the optional page/per_page query params (defaults 1/20),
// mirroring v11 AdminContentQualityListValidate bounds: page >= 1, per_page in
// [1,100]; anything else is 422 validation_failed. Empty values keep the
// default (v11 think-validate skips empty non-required fields).
func (a *ContentQualityApi) pageParams(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v, present := c.GetQuery("page"); present && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < perPageMin || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// pathInts parses the :mid/:rid path params. The v11 route restricts both to
// \d+ (app/admin/route/route.php:1474,1477), so a non-numeric segment does not
// match the route and yields 404 not_found rather than 422.
func (a *ContentQualityApi) pathInts(c *gin.Context) (int, int, bool) {
	mid, err := strconv.Atoi(c.Param("mid"))
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "内容质量分不存在")
		return 0, 0, false
	}
	rid, err := strconv.Atoi(c.Param("rid"))
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "内容质量分不存在")
		return 0, 0, false
	}
	return mid, rid, true
}

// writeServiceError maps the quality-slice sentinel errors to v11 machine codes
// and HTTP statuses, then emits the GVA code/data/msg envelope.
func (a *ContentQualityApi) writeServiceError(c *gin.Context, err error) {
	switch quality.ErrorCode(err) {
	case quality.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case quality.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "内容质量分不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ThemeDisplayApi /
// search/admin).
func (a *ContentQualityApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
