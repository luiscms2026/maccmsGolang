// Package collects is the HTTP adapter for the D10 资源站配置 CRUD slice
// (v11 app/admin/controller/Collect.php index/show/store/update/destroy,
// reference/raw/routes.tsv 275–279). It maps the already-implemented
// collectcfg service (server/service/collect/collectcfg) to the
// /admin/collects route family:
//
//	GET    /admin/collects        List    (collect.read)
//	POST   /admin/collects        Create  (collect.create)
//	GET    /admin/collects/:id    Detail  (collect.read)
//	PUT    /admin/collects/:id    Update  (collect.update)
//	DELETE /admin/collects/:id    Delete  (collect.delete)
//
// The business rules (partial-update semantics, mid/type/url/rule-letter
// validation, appkey masking and the placeholder-write-is-unchanged rule) all
// live in the collectcfg service package; this adapter only performs the v11
// controller-level duties: resolve the actor, enforce the coarse permission
// point before any service call, then map the service's sentinel errors to
// HTTP (422 validation_failed, 404 not_found).
//
// The two hard security properties this adapter guarantees:
//
//  1. 权限拒绝不查库 — the coarse permission-point check (collect.read /
//     collect.create / collect.update / collect.delete) runs before any service
//     call, so a denied request never reaches the store (no collect query).
//  2. 响应脱敏 — the appkey is masked (collectcfg.SecretMask) on every read
//     path and a placeholder write is treated as "unchanged" by the service, so
//     the admin form round-trip never overwrites the real key. The adapter
//     never logs a request/response body and maps every failure to a fixed
//     machine code with a generic message, so no error detail (and never a
//     secret) leaks into responses or logs.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitCollectRouter exposes the route group for
// mounting and tests. The concrete permission-point catalog registration and
// the JWT + permission middleware stay with the integrator as well.
package collects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// the collect.* points in v11 app/admin/route/route.php:822–830. A role holding
// a point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows.
var (
	collectActionList   = permissions.Action{Path: "/admin/collects", Method: http.MethodGet}
	collectActionCreate = permissions.Action{Path: "/admin/collects", Method: http.MethodPost}
	collectActionDetail = permissions.Action{Path: "/admin/collects/:id", Method: http.MethodGet}
	collectActionUpdate = permissions.Action{Path: "/admin/collects/:id", Method: http.MethodPut}
	collectActionDelete = permissions.Action{Path: "/admin/collects/:id", Method: http.MethodDelete}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9). The List handler rejects any page
// above it as validation_failed, which also prevents the (page-1)*per_page
// offset from overflowing int and panicking inside the service paginate.
const pageMax = 1000000000

// perPageMax is v11 Pagination's per_page upper bound.
const perPageMax = 100

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// CollectService is the minimal slice of collectcfg.Service this adapter needs.
// A concrete *collectcfg.Service satisfies it; defining the interface here
// keeps the adapter decoupled from the service's full surface.
type CollectService interface {
	List(ctx context.Context, page, perPage int) (*collectcfg.Page, error)
	Detail(ctx context.Context, id int64) (*collectcfg.Item, error)
	Create(ctx context.Context, w collectcfg.Write) (*collectcfg.Item, error)
	Update(ctx context.Context, id int64, w collectcfg.Write) (*collectcfg.Item, error)
	Delete(ctx context.Context, id int64) error
}

// CollectApi is the HTTP adapter for the /admin/collects CRUD family.
type CollectApi struct {
	svc   CollectService
	actor ActorResolver
}

// NewCollectApi builds the adapter. svc and actor are required: a nil actor
// denies every request (default deny), and a nil svc is a programming error
// surfaced as 500 on first use.
func NewCollectApi(svc CollectService, actor ActorResolver) *CollectApi {
	return &CollectApi{svc: svc, actor: actor}
}

// InitCollectRouter mounts the /admin/collects route family (reference/raw/
// routes.tsv 275–279) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitCollectRouter(group *gin.RouterGroup, api *CollectApi) {
	group.GET("collects", api.List)
	group.POST("collects", api.Create)
	group.GET("collects/:id", api.Detail)
	group.PUT("collects/:id", api.Update)
	group.DELETE("collects/:id", api.Delete)
}

// collectView is the wire shape of a collect record (v11 CollectService::format).
// AppKey is SecretMask on every read path; binding/arrays are normalized to {}
// / [] (never null) to match v11's JSON_FORCE_OBJECT / array_values decoding.
type collectView struct {
	ID             int64            `json:"id"`
	Name           string           `json:"name"`
	URL            string           `json:"url"`
	Type           int              `json:"type"`
	Mid            int              `json:"mid"`
	AppID          string           `json:"appid"`
	AppKey         string           `json:"appkey"`
	Param          string           `json:"param"`
	Filter         int              `json:"filter"`
	FilterFrom     []string         `json:"filter_from"`
	FilterYear     []int            `json:"filter_year"`
	Opt            int              `json:"opt"`
	SyncPicOpt     int              `json:"sync_pic_opt"`
	Binding        map[string]int64 `json:"binding"`
	InRule         []string         `json:"inrule"`
	UpRule         []string         `json:"uprule"`
	URLRole        int              `json:"urlrole"`
	CheckStatus    int              `json:"check_status"`
	CheckedAt      *string          `json:"checked_at"`
	CheckLatencyMs *int             `json:"check_latency_ms"`
	CheckError     string           `json:"check_error"`
	CreatedAt      string           `json:"created_at"`
	UpdatedAt      string           `json:"updated_at"`
}

// toView projects a service Item into the wire view, normalizing nil arrays /
// maps to empty (v11 always emits arrays and a JSON object for binding).
func toView(it *collectcfg.Item) collectView {
	if it == nil {
		return collectView{}
	}
	v := collectView{
		ID:             it.ID,
		Name:           it.Name,
		URL:            it.URL,
		Type:           it.Type,
		Mid:            it.Mid,
		AppID:          it.AppID,
		AppKey:         it.AppKey,
		Param:          it.Param,
		Filter:         it.Filter,
		FilterFrom:     it.FilterFrom,
		FilterYear:     it.FilterYear,
		Opt:            it.Opt,
		SyncPicOpt:     it.SyncPicOpt,
		Binding:        it.Binding,
		InRule:         it.InRule,
		UpRule:         it.UpRule,
		URLRole:        it.URLRole,
		CheckStatus:    it.CheckStatus,
		CheckedAt:      it.CheckedAt,
		CheckLatencyMs: it.CheckLatencyMs,
		CheckError:     it.CheckError,
		CreatedAt:      it.CreatedAt,
		UpdatedAt:      it.UpdatedAt,
	}
	if v.FilterFrom == nil {
		v.FilterFrom = []string{}
	}
	if v.FilterYear == nil {
		v.FilterYear = []int{}
	}
	if v.InRule == nil {
		v.InRule = []string{}
	}
	if v.UpRule == nil {
		v.UpRule = []string{}
	}
	if v.Binding == nil {
		v.Binding = map[string]int64{}
	}
	return v
}

// writePayload mirrors v11 CollectService::ALLOWED_TOP_LEVEL_KEYS. Every field
// is a pointer so an omitted key (nil → default/unchanged) and an explicit
// value stay distinguishable; the int fields use strictUint to reproduce v11's
// strict integer shape (JSON integer or digit-only string, no floats, no
// leading-zero strings, no null).
type writePayload struct {
	Name       *string       `json:"name"`
	URL        *string       `json:"url"`
	Type       *strictUint   `json:"type"`
	Mid        *strictUint   `json:"mid"`
	AppID      *string       `json:"appid"`
	AppKey     *string       `json:"appkey"`
	Param      *string       `json:"param"`
	Filter     *strictUint   `json:"filter"`
	FilterFrom *[]string     `json:"filter_from"`
	FilterYear *[]strictUint `json:"filter_year"`
	Opt        *strictUint   `json:"opt"`
	SyncPicOpt *strictUint   `json:"sync_pic_opt"`
	InRule     *[]string     `json:"inrule"`
	UpRule     *[]string     `json:"uprule"`
	URLRole    *strictUint   `json:"urlrole"`
}

// toWrite projects the payload into the service's Write shape. The service owns
// all domain validation (mid/type/url/rule letters/filter ranges); this only
// converts the strict-uint fields into *int.
func (p writePayload) toWrite() collectcfg.Write {
	w := collectcfg.Write{
		Name:       p.Name,
		URL:        p.URL,
		AppID:      p.AppID,
		AppKey:     p.AppKey,
		Param:      p.Param,
		FilterFrom: p.FilterFrom,
		InRule:     p.InRule,
		UpRule:     p.UpRule,
	}
	if p.Type != nil {
		v := p.Type.n
		w.Type = &v
	}
	if p.Mid != nil {
		v := p.Mid.n
		w.Mid = &v
	}
	if p.Filter != nil {
		v := p.Filter.n
		w.Filter = &v
	}
	if p.Opt != nil {
		v := p.Opt.n
		w.Opt = &v
	}
	if p.SyncPicOpt != nil {
		v := p.SyncPicOpt.n
		w.SyncPicOpt = &v
	}
	if p.URLRole != nil {
		v := p.URLRole.n
		w.URLRole = &v
	}
	if p.FilterYear != nil {
		years := make([]int, 0, len(*p.FilterYear))
		for _, y := range *p.FilterYear {
			years = append(years, y.n)
		}
		w.FilterYear = &years
	}
	return w
}

// strictUint decodes the v11 strictUint shape (ConcernsStrictIntegers): a
// non-negative JSON integer, or a digit-only string without a leading zero
// (except "0"). Floats, booleans, nulls, negatives, exponents and strings like
// "01"/"1.5"/"1e3" are all rejected as invalid. The range/domain checks happen
// later in the service; this type only enforces "is a strict integer".
type strictUint struct {
	n int
}

var errInvalidUint = errors.New("collects: invalid strict uint")

func (u *strictUint) UnmarshalJSON(data []byte) error {
	t := bytes.TrimSpace(data)
	if bytes.Equal(t, []byte("null")) {
		return errInvalidUint
	}
	var i int64
	if err := json.Unmarshal(t, &i); err == nil {
		if i < 0 {
			return errInvalidUint
		}
		u.n = int(i)
		return nil
	}
	var s string
	if err := json.Unmarshal(t, &s); err == nil {
		if !strictDigits(s) {
			return errInvalidUint
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return errInvalidUint
		}
		u.n = n
		return nil
	}
	return errInvalidUint
}

// strictDigits reports whether s is a digit-only string without a leading zero
// (except the single "0"), mirroring v11 ctype_digit + leading-zero guard.
func strictDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s == "0" || s[0] != '0'
}

// List handles GET /admin/collects (newest first, paginated). Coarse point:
// collect.read.
func (a *CollectApi) List(c *gin.Context) {
	if !a.authorized(c, collectActionList) {
		return
	}
	page, perPage, ok := a.pageParams(c)
	if !ok {
		return
	}
	result, err := a.svc.List(c.Request.Context(), page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]collectView, 0, len(result.Items))
	for i := range result.Items {
		items = append(items, toView(&result.Items[i]))
	}
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (result.Total + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       result.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// Detail handles GET /admin/collects/:id (masked appkey). Coarse point:
// collect.read.
func (a *CollectApi) Detail(c *gin.Context) {
	if !a.authorized(c, collectActionDetail) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	item, err := a.svc.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(item), c)
}

// Create handles POST /admin/collects. Coarse point: collect.create. The body
// must contain only v11 ALLOWED_TOP_LEVEL_KEYS; unknown keys, explicit nulls
// and non-strict integers are 422, and the service re-validates every domain
// rule (mid/type/url/letters/appkey) before persisting.
func (a *CollectApi) Create(c *gin.Context) {
	if !a.authorized(c, collectActionCreate) {
		return
	}
	p, ok := a.bindWritePayload(c)
	if !ok {
		return
	}
	item, err := a.svc.Create(c.Request.Context(), p.toWrite())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(item), c)
}

// Update handles PUT /admin/collects/:id (partial patch). Coarse point:
// collect.update. The body uses the same whitelist and strict-integer shape as
// create; absent keys keep the stored value (v11 partial update).
func (a *CollectApi) Update(c *gin.Context) {
	if !a.authorized(c, collectActionUpdate) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	p, ok := a.bindWritePayload(c)
	if !ok {
		return
	}
	item, err := a.svc.Update(c.Request.Context(), id, p.toWrite())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(item), c)
}

// Delete handles DELETE /admin/collects/:id (hard delete). Coarse point:
// collect.delete.
func (a *CollectApi) Delete(c *gin.Context) {
	if !a.authorized(c, collectActionDelete) {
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

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the store (权限拒绝不查库). It returns false after writing the
// failure response.
func (a *CollectApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// pageParams reads and validates the optional page/per_page query params
// (defaults 1/20), mirroring v11 Pagination: page in [1,1e9], per_page in
// [1,100]; out of bounds is 422 validation_failed. Unknown query keys are
// ignored, matching v11 Collect::index which only reads page/per_page.
func (a *CollectApi) pageParams(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// pathID parses and validates the :id path parameter (positive int64).
func (a *CollectApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// bindWritePayload reads the body once, rejects any top-level key not in the
// v11 whitelist and any explicit JSON null, then decodes into writePayload.
func (a *CollectApi) bindWritePayload(c *gin.Context) (writePayload, bool) {
	var p writePayload
	if err := bindJSON(c, &p,
		"name", "url", "type", "mid", "appid", "appkey", "param",
		"filter", "filter_from", "filter_year", "opt", "sync_pic_opt",
		"inrule", "uprule", "urlrole",
	); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return writePayload{}, false
	}
	return p, true
}

// bindJSON reads the request body once, rejects any top-level key not in
// allowed (v11 assertNoUnknownKeys), rejects an explicit JSON null for any
// allowed key (v11 strict type checks reject null for every collect field),
// and decodes into dst.
func bindJSON(c *gin.Context, dst any, allowed ...string) error {
	data, err := c.GetRawData()
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for k := range raw {
		known := false
		for _, a := range allowed {
			if k == a {
				known = true
				break
			}
		}
		if !known {
			return &unknownKeyError{key: k}
		}
		if isJSONNull(raw[k]) {
			return &nullValueError{key: k}
		}
	}
	return json.Unmarshal(data, dst)
}

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// nullValueError marks an explicit JSON null for an allowed key; the caller
// maps it to validation_failed (v11 array_key_exists + strict type checks).
type nullValueError struct{ key string }

func (e *nullValueError) Error() string { return "collects: null value for key " + e.key }

// unknownKeyError marks an assertNoUnknownKeys failure; the caller maps it to
// validation_failed (422).
type unknownKeyError struct{ key string }

func (e *unknownKeyError) Error() string { return "collects: unknown key " + e.key }

// writeServiceError maps the collectcfg sentinel errors to v11 machine codes
// and HTTP statuses. The message is a fixed generic string — the underlying
// error text is never echoed, so no internal detail (and never an appkey)
// leaks into the response or the logs.
func (a *CollectApi) writeServiceError(c *gin.Context, err error) {
	switch collectcfg.Code(err) {
	case collectcfg.CodeValidation:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case collectcfg.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "资源站不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi and
// openapp.OpenAppApi).
func (a *CollectApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
