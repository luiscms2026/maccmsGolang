// Package classes is the HTTP adapter for the D03 catalog extended-class
// dictionary slice (v11 app/admin/controller/Klass.php, reference/raw/
// routes.tsv 50-53). It maps the already-implemented service/catalog/classes
// slice (List/Create/Update/Delete) to the /admin/classes route family:
//
//	GET    /admin/classes     List   (class.read)
//	POST   /admin/classes     Create (class.create)
//	PUT    /admin/classes/:id Update (class.update)
//	DELETE /admin/classes     Delete (class.delete)
//
// Permission points follow v11 route.php:157-163 — class.read/create/update/
// delete. The canonical Casbin (path, method) actions for those points are
// declared here and enforced against the actor's permission set before any
// service call, mirroring v11 AdminPermission. The adapter maps the service's
// sentinel errors to the v11 machine codes (class_name_duplicate,
// class_in_use, class_mid_locked, validation_failed, not_found).
//
// The response envelope is the admin-side GVA envelope (code/data/msg),
// matching cmsadmin.ConfigApi and the cards/cash slices. This file does not
// register routes into the global router (shared wiring stays with the
// integrator); InitClassesRouter exposes the route group for mounting and
// tests.
package classes

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	classessvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/classes"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the class.* permission points (v11 routes.tsv
// 50-53: class.read / class.create / class.update / class.delete). A role
// holding a point carries exactly these (path, method) policies; the
// super-admin Wildcard authorizes all of them via Set.Allows.
var (
	classListAction   = permissions.Action{Path: "/admin/classes", Method: http.MethodGet}
	classCreateAction = permissions.Action{Path: "/admin/classes", Method: http.MethodPost}
	classUpdateAction = permissions.Action{Path: "/admin/classes/:id", Method: http.MethodPut}
	classDeleteAction = permissions.Action{Path: "/admin/classes", Method: http.MethodDelete}
)

// Validation bounds, mirroring v11 KlassListValidate / ClassWriteValidate /
// DictionaryDeleteValidate / Pagination.
const (
	pageMax    = 1000000000 // Pagination::PAGE_MAX.
	perPageMax = 100        // Pagination per_page upper bound.
	maxIDs     = 1000       // DictionaryDeleteValidate ids max items.
	maxClassID = 4294967295 // class.id is integer unsigned.
	nameRawMax = 500        // ClassWriteValidate name max (raw, pre-normalize).
)

// allowedMids is the v11 KlassService::ALLOWED_MID / KlassListValidate mid
// enum (0=通用 plus the module ids).
var allowedMids = map[int64]bool{0: true, 1: true, 2: true, 3: true, 8: true, 9: true, 11: true, 12: true}

// ClassesService is the minimal slice of classessvc.Service this adapter needs.
// A concrete *classessvc.Service satisfies it; defining the interface here keeps
// the adapter decoupled from the service's full surface and lets tests inject a
// spy for the error path.
type ClassesService interface {
	List(ctx context.Context, q classessvc.ListQuery) (classessvc.Page, error)
	Create(ctx context.Context, name string, mid classessvc.Mid) (*classessvc.Class, error)
	Update(ctx context.Context, id int32, name string, mid classessvc.Mid) (*classessvc.Class, error)
	Delete(ctx context.Context, ids []int32) error
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// ClassesApi is the HTTP adapter for the /admin/classes route family.
type ClassesApi struct {
	svc   ClassesService
	actor ActorResolver
}

// NewClassesApi builds the adapter. svc and actor are required: a nil actor
// forces default deny (403), and a nil svc is a programming error surfaced as
// 500 on first use.
func NewClassesApi(svc ClassesService, actor ActorResolver) *ClassesApi {
	return &ClassesApi{svc: svc, actor: actor}
}

// InitClassesRouter mounts the /admin/classes route family (reference/raw/
// routes.tsv 50-53) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitClassesRouter(group *gin.RouterGroup, api *ClassesApi) {
	group.GET("classes", api.List)
	group.POST("classes", api.Create)
	group.PUT("classes/:id", api.Update)
	group.DELETE("classes", api.Delete)
}

// classDTO is the wire shape of one class row (v11 ClassDict: id/name/mid/
// use_count).
type classDTO struct {
	ID       int32  `json:"id"`
	Name     string `json:"name"`
	Mid      int32  `json:"mid"`
	UseCount int32  `json:"use_count"`
}

// toDTO projects a service Class into the wire view.
func toDTO(c classessvc.Class) classDTO {
	return classDTO{
		ID:       c.ID,
		Name:     c.Name,
		Mid:      int32(c.Mid),
		UseCount: c.UseCount,
	}
}

// List handles GET /admin/classes: paginated (id ASC) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated), optionally narrowed to a single mid. Coarse point:
// class.read.
func (a *ClassesApi) List(c *gin.Context) {
	if !a.authorized(c, classListAction) {
		return
	}
	mid, page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}

	q := classessvc.ListQuery{Page: page, PerPage: perPage}
	if mid != nil {
		m := classessvc.Mid(*mid)
		q.Mid = &m
	}
	result, err := a.svc.List(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]classDTO, 0, len(result.Items))
	for _, it := range result.Items {
		items = append(items, toDTO(it))
	}
	totalPages := 0
	if perPage > 0 {
		totalPages = (result.Total + perPage - 1) / perPage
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

// Create handles POST /admin/classes: create one class from {name, mid}. A
// duplicate (mid, name) pair is 422 class_name_duplicate; invalid input is 422
// validation_failed. Coarse point: class.create.
func (a *ClassesApi) Create(c *gin.Context) {
	if !a.authorized(c, classCreateAction) {
		return
	}
	name, mid, ok := a.writeInput(c)
	if !ok {
		return
	}
	created, err := a.svc.Create(c.Request.Context(), name, classessvc.Mid(mid))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDTO(*created), c)
}

// Update handles PUT /admin/classes/:id: rewrite name/mid of one class. A
// missing id is 404 not_found, a duplicate (mid, name) pair 422
// class_name_duplicate, and changing a referenced class's mid 422
// class_mid_locked. Coarse point: class.update.
func (a *ClassesApi) Update(c *gin.Context) {
	if !a.authorized(c, classUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	name, mid, ok := a.writeInput(c)
	if !ok {
		return
	}
	updated, err := a.svc.Update(c.Request.Context(), id, name, classessvc.Mid(mid))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDTO(*updated), c)
}

// Delete handles DELETE /admin/classes: batch delete of {ids}. Any unknown id
// is 404 not_found and any still-referenced class 422 class_in_use, both
// all-or-nothing (v11 KlassService::delete). Coarse point: class.delete.
func (a *ClassesApi) Delete(c *gin.Context) {
	if !a.authorized(c, classDeleteAction) {
		return
	}
	ids, ok := a.deleteInput(c)
	if !ok {
		return
	}
	if err := a.svc.Delete(c.Request.Context(), ids); err != nil {
		a.writeServiceError(c, err)
		return
	}
	// v11 Klass::destroy returns ApiResponse::ok((object) []) — an empty data
	// object, not a deleted count.
	response.OkWithData(gin.H{}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *ClassesApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// listQuery parses the optional mid filter and the page/per_page pagination,
// mirroring v11 KlassListValidate + Pagination. mid is optional (absent = no
// filter); when present it must be a strict uint within the allowed set, else
// 422. Unknown query keys are ignored (v11 Klass::index has no array_diff_key
// guard, unlike the cash/cards list slices).
func (a *ClassesApi) listQuery(c *gin.Context) (mid *int64, page, perPage int, ok bool) {
	page, perPage = 1, 20
	if raw, present := c.GetQuery("mid"); present && raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || !allowedMids[n] {
			a.invalid(c)
			return nil, 0, 0, false
		}
		mid = &n
	}
	if raw, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > pageMax {
			a.invalid(c)
			return nil, 0, 0, false
		}
		page = n
	}
	if raw, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return nil, 0, 0, false
		}
		perPage = n
	}
	return mid, page, perPage, true
}

// writeInput parses and validates the POST/PUT body {name, mid} against
// ClassWriteValidate + ClassWriteRequest: name required string (raw rune count
// <= nameRawMax; the service enforces the normalized 60-rune bound) and mid
// required strict uint in the allowed set. Unknown keys are ignored (v11
// ClassWriteValidate has no array_diff_key guard).
func (a *ClassesApi) writeInput(c *gin.Context) (name string, mid int64, ok bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return "", 0, false
	}

	rawName, present := body["name"]
	if !present {
		a.invalid(c)
		return "", 0, false
	}
	s, isStr := rawName.(string)
	if !isStr || utf8.RuneCountInString(s) > nameRawMax {
		a.invalid(c)
		return "", 0, false
	}

	rawMid, present := body["mid"]
	if !present {
		a.invalid(c)
		return "", 0, false
	}
	n, isInt := intField(rawMid)
	if !isInt || !allowedMids[n] {
		a.invalid(c)
		return "", 0, false
	}
	return s, n, true
}

// deleteInput parses and validates the DELETE body {ids} against
// DictionaryDeleteValidate: ids required, a JSON list (not an object) of 1..1000
// strict positive ints within 1..4294967295. Unknown keys are ignored (v11
// DictionaryDeleteValidate has no array_diff_key guard).
func (a *ClassesApi) deleteInput(c *gin.Context) ([]int32, bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return nil, false
	}

	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return nil, false
	}
	arr, isList := raw.([]any)
	if !isList || len(arr) < 1 || len(arr) > maxIDs {
		a.invalid(c)
		return nil, false
	}
	ids := make([]int32, 0, len(arr))
	for _, e := range arr {
		n, isInt := intField(e)
		if !isInt || n < 1 || n > maxClassID {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, int32(n))
	}
	return ids, true
}

// pathID parses and validates the :id path parameter. v11 declares the route
// with pattern \d+, so a non-digit id does not match the route at all (404);
// a digit id above int32 max cannot exist in the int32-keyed service and is
// also 404.
func (a *ClassesApi) pathID(c *gin.Context) (int32, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "扩展分类不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "扩展分类不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n > math.MaxInt32 {
		a.writeError(c, http.StatusNotFound, "not_found", "扩展分类不存在")
		return 0, false
	}
	return int32(n), true
}

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so integer ids/mid keep exactness). It returns (nil, false) for
// a malformed body or a non-object top level.
func decodeJSONObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

// intField parses a JSON value as an exact integer (json.Number). ok=false when
// the value is not a JSON number or has a fractional part.
func intField(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return i, true
}

// writeServiceError maps the classes service sentinel errors to the v11 machine
// codes and HTTP statuses (validation_failed/class_name_duplicate/
// class_in_use/class_mid_locked -> 422, not_found -> 404). Any other error
// (storage failure, programming error) falls through to 500.
func (a *ClassesApi) writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, classessvc.ErrValidationFailed):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case errors.Is(err, classessvc.ErrClassNameDuplicate):
		a.writeError(c, http.StatusUnprocessableEntity, "class_name_duplicate", "该扩展分类名称在同一模块下已存在")
	case errors.Is(err, classessvc.ErrClassInUse):
		a.writeError(c, http.StatusUnprocessableEntity, "class_in_use", "该扩展分类仍被内容引用，无法删除")
	case errors.Is(err, classessvc.ErrClassMidLocked):
		a.writeError(c, http.StatusUnprocessableEntity, "class_mid_locked", "该扩展分类仍被内容引用，无法修改所属模块")
	case errors.Is(err, classessvc.ErrNotFound):
		a.writeError(c, http.StatusNotFound, "not_found", "扩展分类不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *ClassesApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// cards/cash slices).
func (a *ClassesApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
