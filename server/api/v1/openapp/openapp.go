// Package openapp is the HTTP adapter for the D17 开放应用管理 slice (v11
// app/admin/controller/OpenApp.php, reference/raw/routes.tsv 473–480). It maps
// the already-implemented credential service (service/openapp/credentials,
// T53/R05) to the /admin/open-apps route family:
//
//	GET    /admin/open-apps              List         (open_app.read)
//	POST   /admin/open-apps              Create       (open_app.update)
//	GET    /admin/open-apps/:id          Detail       (open_app.read)
//	PUT    /admin/open-apps/:id          Update       (open_app.update)
//	DELETE /admin/open-apps/:id          Delete       (open_app.delete)
//	POST   /admin/open-apps/:id/reset-secret ResetSecret (open_app.update)
//	PUT    /admin/open-apps/:id/status   UpdateStatus (open_app.update)
//
// GET /admin/open-apps/:id/usage (OpenApp/usage) is NOT mounted here: it maps
// to OpenApiQuotaService::usageReport, a separate D17 slice (15C 配额与限流)
// that is not yet implemented in Go. The open_app.read point still declares
// that action in the catalog; the route lands with the quota slice.
//
// The two hard security properties this adapter guarantees:
//
//  1. 权限拒绝不查库 — the coarse permission-point check (open_app.read /
//     open_app.update / open_app.delete) runs before any service call, so a
//     denied request never reaches the store (no open_app query).
//  2. 响应与日志脱敏 — the app_secret is masked (credentials.SecretMask) on
//     every read path and is surfaced as plaintext exactly once, in the Create
//     and ResetSecret responses only (v11 取舍 2). The adapter never logs a
//     request/response body and maps every failure to a fixed machine code
//     with a generic message, so no error detail (and no secret) leaks into
//     responses or logs.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitOpenAppRouter exposes the route group for
// mounting and tests.
package openapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// the open_app.* entries in permissions.DefaultCatalog (17-open.md §A1; v11
// app/admin/route/route.php:1424–1441). A role holding a point carries exactly
// these (path, method) policies; the super-admin Wildcard authorizes all of
// them via Set.Allows.
var (
	openAppActionList         = permissions.Action{Path: "/admin/open-apps", Method: http.MethodGet}
	openAppActionDetail       = permissions.Action{Path: "/admin/open-apps/:id", Method: http.MethodGet}
	openAppActionCreate       = permissions.Action{Path: "/admin/open-apps", Method: http.MethodPost}
	openAppActionUpdate       = permissions.Action{Path: "/admin/open-apps/:id", Method: http.MethodPut}
	openAppActionDelete       = permissions.Action{Path: "/admin/open-apps/:id", Method: http.MethodDelete}
	openAppActionResetSecret  = permissions.Action{Path: "/admin/open-apps/:id/reset-secret", Method: http.MethodPost}
	openAppActionUpdateStatus = permissions.Action{Path: "/admin/open-apps/:id/status", Method: http.MethodPut}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9). The List handler rejects any page
// above it as validation_failed, which also prevents the (page-1)*per_page
// offset from overflowing int and panicking inside the service paginate.
const pageMax = 1000000000

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation; tests
// supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// OpenAppService is the minimal slice of credentials.Service this adapter
// needs. A concrete *credentials.Service satisfies it.
type OpenAppService interface {
	List(ctx context.Context, q credentials.ListQuery) (credentials.Page, error)
	Create(ctx context.Context, in credentials.CreateInput) (*credentials.OpenApp, error)
	Detail(ctx context.Context, id uint64) (*credentials.OpenApp, error)
	Update(ctx context.Context, id uint64, in credentials.UpdateInput) (*credentials.OpenApp, error)
	UpdateStatus(ctx context.Context, id uint64, status int8) (*credentials.OpenApp, error)
	ResetSecret(ctx context.Context, id uint64) (*credentials.OpenApp, error)
	Delete(ctx context.Context, id uint64) error
}

// OpenAppApi is the HTTP adapter for the /admin/open-apps CRUD family.
type OpenAppApi struct {
	svc   OpenAppService
	actor ActorResolver
}

// NewOpenAppApi builds the adapter. svc and actor are required; a nil actor
// denies every request (default deny), and a nil svc is a programming error
// surfaced as 500 on first use.
func NewOpenAppApi(svc OpenAppService, actor ActorResolver) *OpenAppApi {
	return &OpenAppApi{svc: svc, actor: actor}
}

// InitOpenAppRouter mounts the /admin/open-apps route family
// (reference/raw/routes.tsv 473–480) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
// The usage endpoint is intentionally absent (quota slice not yet implemented).
func InitOpenAppRouter(group *gin.RouterGroup, api *OpenAppApi) {
	group.GET("open-apps", api.List)
	group.POST("open-apps", api.Create)
	group.GET("open-apps/:id", api.Detail)
	group.PUT("open-apps/:id", api.Update)
	group.DELETE("open-apps/:id", api.Delete)
	group.POST("open-apps/:id/reset-secret", api.ResetSecret)
	group.PUT("open-apps/:id/status", api.UpdateStatus)
}

// openAppView is the wire shape of an open_app (v11 OpenAppService::format).
// AppSecret is SecretMask on every read path; Create/ResetSecret override it
// with the one-shot plaintext (v11 取舍 2).
type openAppView struct {
	ID           uint64   `json:"id"`
	Name         string   `json:"name"`
	AppKey       string   `json:"app_key"`
	AppSecret    string   `json:"app_secret"`
	Status       int8     `json:"status"`
	Scope        []string `json:"scope"`
	DailyQuota   int      `json:"daily_quota"`
	Remark       string   `json:"remark"`
	LastCalledAt *string  `json:"last_called_at"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
}

// toView projects a service OpenApp into the wire view, normalizing a nil
// scope to [] so the JSON matches v11 json_decode(scope) (an empty array, not
// null).
func toView(a *credentials.OpenApp) openAppView {
	if a == nil {
		return openAppView{}
	}
	scope := a.Scope
	if scope == nil {
		scope = []string{}
	}
	return openAppView{
		ID:           a.ID,
		Name:         a.Name,
		AppKey:       a.AppKey,
		AppSecret:    a.AppSecret,
		Status:       a.Status,
		Scope:        scope,
		DailyQuota:   a.DailyQuota,
		Remark:       a.Remark,
		LastCalledAt: a.LastCalledAt,
		CreatedAt:    a.CreatedAt,
		UpdatedAt:    a.UpdatedAt,
	}
}

// createPayload mirrors v11 ALLOWED_CREATE_KEYS (name/scope/daily_quota/
// remark). Scope is a plain slice so an omitted key (nil → default) and an
// explicit empty array ([] → empty scope) stay distinguishable; DailyQuota is
// *int so an omitted key (nil → default 10000) and an explicit 0 (unlimited)
// stay distinguishable.
type createPayload struct {
	Name       string   `json:"name"`
	Scope      []string `json:"scope"`
	DailyQuota *int     `json:"daily_quota"`
	Remark     string   `json:"remark"`
}

// updatePayload mirrors v11 ALLOWED_UPDATE_KEYS. Every field is a pointer so
// an omitted key (nil → unchanged) and an explicit value (including empty
// scope [] and zero quota 0) stay distinguishable.
type updatePayload struct {
	Name       *string   `json:"name"`
	Scope      *[]string `json:"scope"`
	DailyQuota *int      `json:"daily_quota"`
	Remark     *string   `json:"remark"`
}

// statusPayload mirrors v11 ALLOWED_STATUS_KEYS (status only).
type statusPayload struct {
	Status statusValue `json:"status"`
}

// errInvalidStatus marks a status value outside the v11 assertStatus shape; the
// caller maps it to validation_failed.
var errInvalidStatus = errors.New("openapp: invalid status")

// statusValue decodes the v11 assertStatus shape: an integer 0/1 or a digit-
// only JSON string whose numeric value is 0 or 1 (e.g. "0", "1", "00").
// Anything else (float, bool, array, null, "2", "1.0") is invalid. An absent
// key leaves set=false, which the handler rejects.
type statusValue struct {
	set    bool
	status int8
}

func (s *statusValue) UnmarshalJSON(data []byte) error {
	s.set = true
	t := bytes.TrimSpace(data)
	var i int64
	if err := json.Unmarshal(t, &i); err == nil {
		if i == int64(credentials.StatusDisabled) || i == int64(credentials.StatusEnabled) {
			s.status = int8(i)
			return nil
		}
		return errInvalidStatus
	}
	var str string
	if err := json.Unmarshal(t, &str); err == nil {
		if n, err := strconv.Atoi(str); err == nil && (n == int(credentials.StatusDisabled) || n == int(credentials.StatusEnabled)) {
			s.status = int8(n)
			return nil
		}
	}
	return errInvalidStatus
}

// List handles GET /admin/open-apps: whitelisted query keys page/per_page/
// status, filtered and paginated (id descending). Coarse point: open_app.read.
func (a *OpenAppApi) List(c *gin.Context) {
	if !a.authorized(c, openAppActionList) {
		return
	}
	q, ok := a.listQuery(c)
	if !ok {
		return
	}
	page, err := a.svc.List(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]openAppView, 0, len(page.Items))
	for i := range page.Items {
		items = append(items, toView(&page.Items[i]))
	}
	totalPages := 0
	if q.PerPage > 0 {
		totalPages = (page.Total + q.PerPage - 1) / q.PerPage
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        q.Page,
			"per_page":    q.PerPage,
			"total":       page.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// Detail handles GET /admin/open-apps/:id (masked app_secret). Coarse point:
// open_app.read.
func (a *OpenAppApi) Detail(c *gin.Context) {
	if !a.authorized(c, openAppActionDetail) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	app, err := a.svc.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(app), c)
}

// Create handles POST /admin/open-apps. Coarse point: open_app.update. The
// response carries the one-shot plaintext app_secret (v11 取舍 2) and uses
// HTTP 201, mirroring v11 OpenApp::store.
func (a *OpenAppApi) Create(c *gin.Context) {
	if !a.authorized(c, openAppActionCreate) {
		return
	}
	var p createPayload
	if err := bindJSON(c, &p, "name", "scope", "daily_quota", "remark"); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	app, err := a.svc.Create(c.Request.Context(), credentials.CreateInput{
		Name:       p.Name,
		Scope:      p.Scope,
		DailyQuota: p.DailyQuota,
		Remark:     p.Remark,
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toView(app), Msg: "成功"})
}

// Update handles PUT /admin/open-apps/:id (partial patch). Coarse point:
// open_app.update.
func (a *OpenAppApi) Update(c *gin.Context) {
	if !a.authorized(c, openAppActionUpdate) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	var p updatePayload
	if err := bindJSON(c, &p, "name", "scope", "daily_quota", "remark"); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	app, err := a.svc.Update(c.Request.Context(), id, credentials.UpdateInput{
		Name:       p.Name,
		Scope:      p.Scope,
		DailyQuota: p.DailyQuota,
		Remark:     p.Remark,
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(app), c)
}

// Delete handles DELETE /admin/open-apps/:id (hard delete). Coarse point:
// open_app.delete.
func (a *OpenAppApi) Delete(c *gin.Context) {
	if !a.authorized(c, openAppActionDelete) {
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

// ResetSecret handles POST /admin/open-apps/:id/reset-secret. Coarse point:
// open_app.update. The response carries the one-shot new plaintext app_secret;
// the old secret is invalid immediately (v11 取舍 7).
func (a *OpenAppApi) ResetSecret(c *gin.Context) {
	if !a.authorized(c, openAppActionResetSecret) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	app, err := a.svc.ResetSecret(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(app), c)
}

// UpdateStatus handles PUT /admin/open-apps/:id/status (status 0/1). Coarse
// point: open_app.update.
func (a *OpenAppApi) UpdateStatus(c *gin.Context) {
	if !a.authorized(c, openAppActionUpdateStatus) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	var p statusPayload
	if err := bindJSON(c, &p, "status"); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if !p.Status.set {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	app, err := a.svc.UpdateStatus(c.Request.Context(), id, p.Status.status)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(app), c)
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the store (权限拒绝不查库). It returns false after writing the
// failure response.
func (a *OpenAppApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// listQuery parses the whitelisted query keys page/per_page/status, mirroring
// v11 OpenAppService::list (ALLOWED_LIST_KEYS) and Pagination: unknown keys,
// page<1 or page>pageMax, per_page outside [1,100] and a non-0/1 status are
// all validation_failed. The pageMax bound prevents the (page-1)*per_page
// offset from overflowing and panicking inside the service paginate.
func (a *OpenAppApi) listQuery(c *gin.Context) (credentials.ListQuery, bool) {
	for k := range c.Request.URL.Query() {
		switch k {
		case "page", "per_page", "status":
		default:
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return credentials.ListQuery{}, false
		}
	}

	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return credentials.ListQuery{}, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return credentials.ListQuery{}, false
		}
		perPage = n
	}

	var status *int8
	if v := c.Query("status"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || (n != int(credentials.StatusDisabled) && n != int(credentials.StatusEnabled)) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return credentials.ListQuery{}, false
		}
		s := int8(n)
		status = &s
	}
	return credentials.ListQuery{Page: page, PerPage: perPage, Status: status}, true
}

// pathID parses and validates the :id path parameter (positive uint64).
func (a *OpenAppApi) pathID(c *gin.Context) (uint64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// bindJSON reads the request body once, rejects any top-level key not in
// allowed (v11 assertNoUnknownKeys) and decodes into dst.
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
		// v11 array_key_exists + strict type checks reject an explicit JSON null
		// for every open_app field (name/scope/daily_quota/remark/status all
		// require a typed value; null is neither).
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
// maps it to validation_failed (v11 array_key_exists + type validation).
type nullValueError struct{ key string }

func (e *nullValueError) Error() string { return "openapp: null value for key " + e.key }

// unknownKeyError marks an assertNoUnknownKeys failure; the caller maps it to
// validation_failed (422).
type unknownKeyError struct{ key string }

func (e *unknownKeyError) Error() string { return "openapp: unknown key " + e.key }

// writeServiceError maps the credentials sentinel errors to v11 machine codes
// and HTTP statuses. The message is a fixed generic string — the underlying
// error text is never echoed, so no internal detail (and never a secret) leaks
// into the response or the logs.
func (a *OpenAppApi) writeServiceError(c *gin.Context, err error) {
	switch credentials.Code(err) {
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "应用不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate.
func (a *OpenAppApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
