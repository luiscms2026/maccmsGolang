// Package extproviders is the HTTP adapter for the D10 外部数据源 CRUD slice
// (v11 app/admin/controller/ExtProvider.php index/store/show/update/destroy,
// reference/raw/routes.tsv 275–279 之外 ext-providers 行, 见 trace.tsv
// V28603/V28644/V28710/V28738/V28777). It maps the already-implemented
// extprovider service (server/service/collect/extprovider) to the
// /admin/ext-providers route family:
//
//	GET    /admin/ext-providers      List    (ext.read)
//	POST   /admin/ext-providers      Create  (ext.create)
//	GET    /admin/ext-providers/:id  Detail  (ext.read)
//	PUT    /admin/ext-providers/:id  Update  (ext.update)
//	DELETE /admin/ext-providers/:id  Delete  (ext.delete)
//
// The business rules (type 仅 api / scrape+federation 422 且不落库, code
// 唯一与不可变, conf 白名单 url/mid 必填, appkey 掩码回显与占位回写不覆盖)
// all live in the extprovider service package; this adapter only performs the
// v11 controller-level duties: resolve the actor, enforce the coarse
// permission point before any service call, then map the service's sentinel
// errors to HTTP (422 validation_failed / 422 ext_provider_type_unsupported /
// 404 not_found).
//
// The two hard security properties this adapter guarantees:
//
//  1. 权限拒绝不查库 — the coarse permission-point check (ext.read /
//     ext.create / ext.update / ext.delete) runs before any service call, so a
//     denied request never reaches the store (no ext_provider query).
//  2. 响应脱敏 — the appkey is masked (extprovider.SecretMask) on every read
//     path and a placeholder write is treated as "unchanged" by the service,
//     so the admin form round-trip never overwrites the real key. The adapter
//     never logs a request/response body and maps every failure to a fixed
//     machine code with a generic message, so no error detail (and never a
//     secret) leaks into responses or logs.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitExtProvidersRouter exposes the route group
// for mounting and tests — the same pattern as collects.InitCollectRouter. The
// concrete permission-point catalog registration (ext.* points) and the JWT +
// permission middleware stay with the integrator as well.
package extproviders

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/extprovider"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// the ext.* points in v11 app/admin/route/route.php:910–918. A role holding a
// point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows.
var (
	extActionList   = permissions.Action{Path: "/admin/ext-providers", Method: http.MethodGet}
	extActionCreate = permissions.Action{Path: "/admin/ext-providers", Method: http.MethodPost}
	extActionDetail = permissions.Action{Path: "/admin/ext-providers/:id", Method: http.MethodGet}
	extActionUpdate = permissions.Action{Path: "/admin/ext-providers/:id", Method: http.MethodPut}
	extActionDelete = permissions.Action{Path: "/admin/ext-providers/:id", Method: http.MethodDelete}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9). The List handler rejects any page
// above it as validation_failed, which also prevents the (page-1)*per_page
// offset from overflowing int inside the service paginate.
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

// ExtProviderService is the minimal slice of extprovider.Service this adapter
// needs. A concrete *extprovider.Service satisfies it; defining the interface
// here keeps the adapter decoupled from the service's full surface.
type ExtProviderService interface {
	List(ctx context.Context, page, perPage int) (*extprovider.Page, error)
	Detail(ctx context.Context, id int64) (*extprovider.Item, error)
	Create(ctx context.Context, w extprovider.Write) (*extprovider.Item, error)
	Update(ctx context.Context, id int64, w extprovider.Write) (*extprovider.Item, error)
	Delete(ctx context.Context, id int64) error
}

// ExtProvidersApi is the HTTP adapter for the /admin/ext-providers CRUD family.
type ExtProvidersApi struct {
	svc   ExtProviderService
	actor ActorResolver
}

// NewExtProvidersApi builds the adapter. svc and actor are required: a nil
// actor denies every request (default deny), and a nil svc is a programming
// error surfaced as 500 on first use.
func NewExtProvidersApi(svc ExtProviderService, actor ActorResolver) *ExtProvidersApi {
	return &ExtProvidersApi{svc: svc, actor: actor}
}

// InitExtProvidersRouter mounts the /admin/ext-providers route family (trace.tsv
// V28603/V28644/V28710/V28738/V28777, reference/raw/routes.tsv 275–279) onto the
// given router group. The caller owns the group prefix (/admin) and the JWT +
// permission middleware upstream.
func InitExtProvidersRouter(group *gin.RouterGroup, api *ExtProvidersApi) {
	group.GET("ext-providers", api.List)
	group.POST("ext-providers", api.Create)
	group.GET("ext-providers/:id", api.Detail)
	group.PUT("ext-providers/:id", api.Update)
	group.DELETE("ext-providers/:id", api.Delete)
}

// writePayload mirrors v11 ExtProviderService::ALLOWED_TOP_LEVEL_KEYS. Every
// field is a pointer so an omitted key (nil → default/unchanged) and an
// explicit value stay distinguishable; the int fields use strictUint to
// reproduce v11's strict integer shape (JSON integer or digit-only string, no
// floats, no leading-zero strings, no null).
type writePayload struct {
	Code    *string      `json:"code"`
	Name    *string      `json:"name"`
	Enabled *strictUint  `json:"enabled"`
	Type    *string      `json:"type"`
	Conf    *confPayload `json:"conf"`
}

// confPayload mirrors v11 ExtProviderService::CONF_ALLOWED_KEYS (the conf JSON
// field whitelist): url/mid required, appid/appkey/param/collect_type/remark
// optional.
type confPayload struct {
	URL         *string     `json:"url"`
	Mid         *strictUint `json:"mid"`
	AppID       *string     `json:"appid"`
	AppKey      *string     `json:"appkey"`
	Param       *string     `json:"param"`
	CollectType *strictUint `json:"collect_type"`
	Remark      *string     `json:"remark"`
}

// toWrite projects the payload into the service's Write shape. The service owns
// all domain validation (type/url/mid/collect_type/enabled/appkey); this only
// converts the strict-uint fields into *int and the conf object into the
// service ConfWrite.
func (p writePayload) toWrite() extprovider.Write {
	w := extprovider.Write{
		Code: p.Code,
		Name: p.Name,
		Type: p.Type,
	}
	if p.Enabled != nil {
		v := p.Enabled.n
		w.Enabled = &v
	}
	if p.Conf != nil {
		w.Conf = p.Conf.toConfWrite()
	}
	return w
}

// toConfWrite converts the conf payload into the service's ConfWrite. A nil
// conf payload yields nil (absent); url/mid/collect_type are projected from
// their strictUint wrappers.
func (p *confPayload) toConfWrite() *extprovider.ConfWrite {
	if p == nil {
		return nil
	}
	c := &extprovider.ConfWrite{
		URL:    p.URL,
		AppID:  p.AppID,
		AppKey: p.AppKey,
		Param:  p.Param,
		Remark: p.Remark,
	}
	if p.Mid != nil {
		v := p.Mid.n
		c.Mid = &v
	}
	if p.CollectType != nil {
		v := p.CollectType.n
		c.CollectType = &v
	}
	return c
}

// strictUint decodes the v11 strictUint shape (ConcernsStrictIntegers): a
// non-negative JSON integer, or a digit-only string without a leading zero
// (except "0"). Floats, booleans, nulls, negatives, exponents and strings like
// "01"/"1.5"/"1e3" are all rejected as invalid. The range/domain checks happen
// later in the service; this type only enforces "is a strict integer".
type strictUint struct {
	n int
}

var errInvalidUint = errors.New("extproviders: invalid strict uint")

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

// List handles GET /admin/ext-providers (id asc, paginated). Coarse point:
// ext.read.
func (a *ExtProvidersApi) List(c *gin.Context) {
	if !a.authorized(c, extActionList) {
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
	items := result.Items
	if items == nil {
		items = []extprovider.Item{}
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

// Detail handles GET /admin/ext-providers/:id (masked appkey). Coarse point:
// ext.read.
func (a *ExtProvidersApi) Detail(c *gin.Context) {
	if !a.authorized(c, extActionDetail) {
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
	response.OkWithData(item, c)
}

// Create handles POST /admin/ext-providers. Coarse point: ext.create. The body
// must contain only v11 ALLOWED_TOP_LEVEL_KEYS (code/name/enabled/type/conf)
// and conf only CONF_ALLOWED_KEYS (url/mid/appid/appkey/param/collect_type/
// remark); unknown keys, explicit nulls and non-strict integers are 422, and
// the service re-validates every domain rule (type api-only, code unique,
// conf url/mid required) before persisting. scrape/federation is 422
// ext_provider_type_unsupported and nothing is persisted.
func (a *ExtProvidersApi) Create(c *gin.Context) {
	if !a.authorized(c, extActionCreate) {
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
	response.OkWithData(item, c)
}

// Update handles PUT /admin/ext-providers/:id (partial patch). Coarse point:
// ext.update. The body uses the same whitelist and strict-integer shape as
// create; absent keys keep the stored value (v11 partial update).
func (a *ExtProvidersApi) Update(c *gin.Context) {
	if !a.authorized(c, extActionUpdate) {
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
	response.OkWithData(item, c)
}

// Delete handles DELETE /admin/ext-providers/:id (hard delete). Coarse point:
// ext.delete.
func (a *ExtProvidersApi) Delete(c *gin.Context) {
	if !a.authorized(c, extActionDelete) {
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
func (a *ExtProvidersApi) authorized(c *gin.Context, action permissions.Action) bool {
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
// ignored, matching v11 ExtProvider::index which only reads page/per_page.
func (a *ExtProvidersApi) pageParams(c *gin.Context) (int, int, bool) {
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
func (a *ExtProvidersApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// bindWritePayload reads the body once, rejects any top-level key not in the
// v11 whitelist and any explicit JSON null, rejects any unknown/null key inside
// conf, and decodes into writePayload.
func (a *ExtProvidersApi) bindWritePayload(c *gin.Context) (writePayload, bool) {
	var p writePayload
	if err := bindJSON(c, &p,
		[]string{"code", "name", "enabled", "type", "conf"},
		[]string{"url", "mid", "appid", "appkey", "param", "collect_type", "remark"},
	); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return writePayload{}, false
	}
	return p, true
}

// bindJSON reads the request body once, rejects any top-level key not in
// allowed and any explicit JSON null for an allowed key (v11 assertNoUnknownKeys
// + strict type checks), rejects any unknown/null key inside the nested conf
// object (v11 assertConf), rejects a non-object conf, and decodes into dst.
func bindJSON(c *gin.Context, dst any, allowed, confAllowed []string) error {
	data, err := c.GetRawData()
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for k, v := range raw {
		if !containsString(allowed, k) {
			return &unknownKeyError{key: k}
		}
		if isJSONNull(v) {
			return &nullValueError{key: k}
		}
		if k == "conf" {
			if err := validateConfRaw(v, confAllowed); err != nil {
				return err
			}
		}
	}
	return json.Unmarshal(data, dst)
}

// validateConfRaw enforces the v11 assertConf shape on the raw conf value: it
// must be a JSON object (not an array/list, not a scalar), its keys must be a
// subset of confAllowed, and no key may be an explicit null.
func validateConfRaw(raw json.RawMessage, confAllowed []string) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return &confNotObjectError{}
	}
	for k, v := range m {
		if !containsString(confAllowed, k) {
			return &unknownKeyError{key: "conf." + k}
		}
		if isJSONNull(v) {
			return &nullValueError{key: "conf." + k}
		}
	}
	return nil
}

// containsString reports whether s is present in the slice.
func containsString(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// nullValueError marks an explicit JSON null for an allowed key; the caller
// maps it to validation_failed (v11 array_key_exists + strict type checks).
type nullValueError struct{ key string }

func (e *nullValueError) Error() string { return "extproviders: null value for key " + e.key }

// unknownKeyError marks an assertNoUnknownKeys failure; the caller maps it to
// validation_failed (422).
type unknownKeyError struct{ key string }

func (e *unknownKeyError) Error() string { return "extproviders: unknown key " + e.key }

// confNotObjectError marks a conf value that is not a JSON object (v11
// assertConf rejects arrays/lists and scalars).
type confNotObjectError struct{}

func (e *confNotObjectError) Error() string { return "extproviders: conf must be an object" }

// writeServiceError maps the extprovider sentinel errors to v11 machine codes
// and HTTP statuses. The message is a fixed generic string — the underlying
// error text is never echoed, so no internal detail (and never an appkey)
// leaks into the response or the logs.
func (a *ExtProvidersApi) writeServiceError(c *gin.Context, err error) {
	switch extprovider.Code(err) {
	case extprovider.CodeValidation:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case extprovider.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "外部数据源不存在")
	case extprovider.CodeTypeUnsupported:
		a.writeError(c, http.StatusUnprocessableEntity, "ext_provider_type_unsupported", "该接入方式暂不支持")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors collects.CollectApi and
// cmsadmin.ConfigApi).
func (a *ExtProvidersApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
