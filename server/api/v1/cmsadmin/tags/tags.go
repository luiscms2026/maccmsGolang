// Package tags is the HTTP adapter for the D03 catalog tag dictionary slice
// (v11 app/admin/controller/Tag.php, reference/raw/routes.tsv 46-49). It maps
// the already-implemented service/catalog/tags slice (Create/Update/Delete) to
// the /admin/tags route family and declares the paginated List read model that
// the service does not yet expose:
//
//	GET    /admin/tags     List   (tag.read)
//	POST   /admin/tags     Create (tag.create)
//	PUT    /admin/tags/:id Update (tag.update)
//	DELETE /admin/tags     Delete (tag.delete)
//
// Permission points follow v11 route.php:148-154 — tag.read/create/update/
// delete. The canonical Casbin (path, method) actions for those points are
// declared here and enforced against the actor's permission set before any
// service call, mirroring v11 AdminPermission. (v11 declares GET /admin/tags
// with an OR of 13 module points so any content editor can open the shared tag
// dictionary; that OR is a route-spec/catalog wiring concern for the
// integrator's Casbin policies — the handler's coarse point remains tag.read,
// i.e. GET /admin/tags.)
//
// Recount is deliberately not exposed here: it is the `php think tag:recount`
// command (reference/raw/commands.tsv 58), not an HTTP route, and stays with
// the jobs/commands wiring.
//
// The adapter maps the service's sentinel errors to the v11 machine codes
// (tag_name_duplicate, tag_in_use, validation_failed, not_found). The response
// envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin.ConfigApi and the classes/cards/cash slices. This file does not
// register routes into the global router (shared wiring stays with the
// integrator); InitTagsRouter exposes the route group for mounting and tests.
package tags

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	tagssvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tags"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the tag.* permission points (v11 routes.tsv
// 46-49: tag.read / tag.create / tag.update / tag.delete). A role holding a
// point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows.
var (
	tagListAction   = permissions.Action{Path: "/admin/tags", Method: http.MethodGet}
	tagCreateAction = permissions.Action{Path: "/admin/tags", Method: http.MethodPost}
	tagUpdateAction = permissions.Action{Path: "/admin/tags/:id", Method: http.MethodPut}
	tagDeleteAction = permissions.Action{Path: "/admin/tags", Method: http.MethodDelete}
)

// Validation bounds, mirroring v11 Pagination / DictionaryDeleteValidate /
// TagWriteValidate.
const (
	pageMax    = 1000000000 // Pagination::PAGE_MAX.
	perPageMax = 100        // Pagination per_page upper bound.
	maxIDs     = 1000       // DictionaryDeleteValidate ids max items.
	maxTagID   = 4294967295 // tag.id is integer unsigned.
	nameRawMax = 500        // TagWriteValidate name max (raw, pre-normalize).
)

// TagPage is the List result. Total counts every tag (not just the current
// page), mirroring v11 TagService::list's {items, total} shape. Items is the
// current page's slice, already paginated by the read model.
type TagPage struct {
	Items []tagssvc.Tag
	Total int
}

// TagLister is the narrow read model for GET /admin/tags (v11
// TagService::list). tagssvc.Service does not expose a paginated List yet, so
// this adapter declares the read boundary itself; the integrator wires a GORM
// reader in production and tests inject a synthetic one. page is 1-indexed and
// perPage is the page size (bounds are enforced by the HTTP adapter, mirroring
// v11 Pagination, so an out-of-range page is an empty page, not an error).
type TagLister interface {
	List(ctx context.Context, page, perPage int) (TagPage, error)
}

// TagsService is the minimal write slice of tagssvc.Service this adapter needs
// (v11 TagService::create/update/delete). A concrete *tagssvc.Service satisfies
// it; defining the interface here keeps the adapter decoupled from the
// service's full surface and lets tests inject a spy for the error path.
type TagsService interface {
	Create(ctx context.Context, name string) (*tagssvc.Tag, error)
	Update(ctx context.Context, id int32, name string) (*tagssvc.Tag, error)
	Delete(ctx context.Context, ids []int32) error
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// TagsApi is the HTTP adapter for the /admin/tags route family.
type TagsApi struct {
	lister TagLister
	svc    TagsService
	actor  ActorResolver
}

// NewTagsApi builds the adapter. lister, svc and actor are required: a nil
// actor forces default deny (403); a nil lister or svc is a programming error
// surfaced as 500 on first use.
func NewTagsApi(lister TagLister, svc TagsService, actor ActorResolver) *TagsApi {
	return &TagsApi{lister: lister, svc: svc, actor: actor}
}

// InitTagsRouter mounts the /admin/tags route family (reference/raw/
// routes.tsv 46-49) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitTagsRouter(group *gin.RouterGroup, api *TagsApi) {
	group.GET("tags", api.List)
	group.POST("tags", api.Create)
	group.PUT("tags/:id", api.Update)
	group.DELETE("tags", api.Delete)
}

// tagDTO is the wire shape of one tag row (v11 TagService::format: id/name/
// slug/use_count).
type tagDTO struct {
	ID       int32  `json:"id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	UseCount int32  `json:"use_count"`
}

// toDTO projects a service Tag into the wire view.
func toDTO(t tagssvc.Tag) tagDTO {
	return tagDTO{
		ID:       t.ID,
		Name:     t.Name,
		Slug:     t.Slug,
		UseCount: t.UseCount,
	}
}

// List handles GET /admin/tags: paginated (id ASC via the read model) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Coarse point: tag.read.
func (a *TagsApi) List(c *gin.Context) {
	if !a.authorized(c, tagListAction) {
		return
	}
	page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}

	result, err := a.lister.List(c.Request.Context(), page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]tagDTO, 0, len(result.Items))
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

// Create handles POST /admin/tags: create one tag from {name}. A duplicate
// name is 422 tag_name_duplicate; invalid input is 422 validation_failed.
// Coarse point: tag.create.
func (a *TagsApi) Create(c *gin.Context) {
	if !a.authorized(c, tagCreateAction) {
		return
	}
	name, ok := a.writeInput(c)
	if !ok {
		return
	}
	created, err := a.svc.Create(c.Request.Context(), name)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDTO(*created), c)
}

// Update handles PUT /admin/tags/:id: rename one tag from {name}. A missing id
// is 404 not_found and a duplicate name 422 tag_name_duplicate. Coarse point:
// tag.update.
func (a *TagsApi) Update(c *gin.Context) {
	if !a.authorized(c, tagUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	name, ok := a.writeInput(c)
	if !ok {
		return
	}
	updated, err := a.svc.Update(c.Request.Context(), id, name)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDTO(*updated), c)
}

// Delete handles DELETE /admin/tags: batch delete of {ids}. Any unknown id is
// 404 not_found and any still-referenced tag 422 tag_in_use, both
// all-or-nothing (v11 TagService::delete). Coarse point: tag.delete.
func (a *TagsApi) Delete(c *gin.Context) {
	if !a.authorized(c, tagDeleteAction) {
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
	// v11 Tag::destroy returns ApiResponse::ok((object) []) — an empty data
	// object, not a deleted count.
	response.OkWithData(gin.H{}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *TagsApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// listQuery parses the page/per_page pagination, mirroring v11 Pagination.
// Unknown query keys are ignored (v11 Tag::index takes only page/per_page).
func (a *TagsApi) listQuery(c *gin.Context) (page, perPage int, ok bool) {
	page, perPage = 1, 20
	if raw, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > pageMax {
			a.invalid(c)
			return 0, 0, false
		}
		page = n
	}
	if raw, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// writeInput parses and validates the POST/PUT body {name} against
// TagWriteValidate: name required string (raw rune count <= nameRawMax; the
// service enforces the normalized 255-rune bound). Unknown keys are ignored
// (v11 TagWriteValidate has no array_diff_key guard).
func (a *TagsApi) writeInput(c *gin.Context) (name string, ok bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return "", false
	}

	rawName, present := body["name"]
	if !present {
		a.invalid(c)
		return "", false
	}
	s, isStr := rawName.(string)
	if !isStr || utf8.RuneCountInString(s) > nameRawMax {
		a.invalid(c)
		return "", false
	}
	return s, true
}

// deleteInput parses and validates the DELETE body {ids} against
// DictionaryDeleteValidate: ids required, a JSON list (not an object) of
// 1..1000 strict positive ints within 1..4294967295. Unknown keys are ignored
// (v11 DictionaryDeleteValidate has no array_diff_key guard).
func (a *TagsApi) deleteInput(c *gin.Context) ([]int32, bool) {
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
		if !isInt || n < 1 || n > maxTagID {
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
func (a *TagsApi) pathID(c *gin.Context) (int32, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "标签不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "标签不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n > math.MaxInt32 {
		a.writeError(c, http.StatusNotFound, "not_found", "标签不存在")
		return 0, false
	}
	return int32(n), true
}

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so integer ids keep exactness). It returns (nil, false) for a
// malformed body or a non-object top level.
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

// writeServiceError maps the tags service sentinel errors to the v11 machine
// codes and HTTP statuses (validation_failed/tag_name_duplicate/tag_in_use ->
// 422, not_found -> 404). Any other error (storage failure, programming error,
// slug retry exhaustion) falls through to 500.
func (a *TagsApi) writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, tagssvc.ErrValidationFailed):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case errors.Is(err, tagssvc.ErrNameDuplicate):
		a.writeError(c, http.StatusUnprocessableEntity, "tag_name_duplicate", "标签名称已存在")
	case errors.Is(err, tagssvc.ErrTagInUse):
		a.writeError(c, http.StatusUnprocessableEntity, "tag_in_use", "标签仍被内容引用，无法删除")
	case errors.Is(err, tagssvc.ErrNotFound):
		a.writeError(c, http.StatusNotFound, "not_found", "标签不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *TagsApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// classes/cards/cash slices).
func (a *TagsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
