// Package usergroups is the HTTP adapter for the D08 后台会员组管理 slice
// (v11 app/admin/controller/UserGroup.php, reference/raw/routes.tsv 230-234).
// It maps the already-implemented service slice — service/member/admin
// (GroupService List/Detail/Create/Update/Delete with the
// user_group_protected / user_group_in_use deletion protection) — onto the
// /admin/user-groups route family:
//
//	GET    /admin/user-groups      List   (user_group.read)
//	POST   /admin/user-groups      Create (user_group.manage | user_group.edit)
//	GET    /admin/user-groups/:id  Detail (user_group.read)
//	PUT    /admin/user-groups/:id  Update (user_group.manage | user_group.edit)
//	DELETE /admin/user-groups/:id  Delete (user_group.manage | user_group.delete)
//
// The canonical Casbin (path, method) actions for those points are declared
// here and enforced against the actor's permission set before any service
// call, mirroring v11 AdminPermission. Because the user_group.manage /
// user_group.edit / user_group.delete points resolve to overlapping
// (path, method) actions (the service slice's PermissionPoints() is the single
// source), the OR semantics in the v11 route specs (manage|edit, manage|delete)
// fall out of the action-level check: holding either point grants the exact
// action the endpoint checks.
//
// The adapter maps the service's sentinel errors to the v11 machine codes:
//
//	not_found → 404; user_group_protected / user_group_in_use /
//	validation_failed → 422
//
// The response envelope is the admin-side GVA envelope (code/data/msg),
// matching cmsadmin.ConfigApi and the roles/arts/websites slices. This file
// does not register routes into the global router (shared wiring stays with
// the integrator); InitUserGroupsRouter exposes the route group for mounting
// and tests.
//
// Out of scope for this slice and deliberately rejected by this adapter:
//   - the v11 19N/19S write fields (points_exempt, points_day/week/month/year,
//     points_free, activity_points, activity_start_at, activity_end_at): the
//     group service slice does not model them (they belong to the points/trade
//     owners), so they are 422 validation_failed rather than silently dropped
//     on write.
//   - the v10 popedom string/int→bool migration coercion (v11
//     UserGroupService::coercePopedomBool): the group service slice models
//     popedom column values as JSON booleans only, so non-bool column values
//     are 422.
//   - the Valkey user_group definition cache invalidation after writes
//     (CacheKey::bumpDomain), which is cross-domain and left to the integrator.
//   - permission-point registration into permissions.DefaultCatalog() — the
//     user_group.* points exist as service/member/admin.PermissionPoints() and
//     are appended by the integrator, not here.
package usergroups

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	memberadmin "github.com/flipped-aurora/gin-vue-admin/server/service/member/admin"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the user_group.* permission points (v11
// routes.tsv 230-234). They mirror the actions declared in
// service/member/admin.PermissionPoints(): a role holding a point carries
// exactly these (path, method) policies, and the super-admin Wildcard
// authorizes all of them via Set.Allows.
var (
	groupListAction   = permissions.Action{Path: "/admin/user-groups", Method: http.MethodGet}
	groupCreateAction = permissions.Action{Path: "/admin/user-groups", Method: http.MethodPost}
	groupDetailAction = permissions.Action{Path: "/admin/user-groups/:id", Method: http.MethodGet}
	groupUpdateAction = permissions.Action{Path: "/admin/user-groups/:id", Method: http.MethodPut}
	groupDeleteAction = permissions.Action{Path: "/admin/user-groups/:id", Method: http.MethodDelete}
)

// Validation bounds, mirroring v11 Pagination (page 1..1e9, per_page 1..100).
const (
	pageMax    = 1000000000 // Pagination::PAGE_MAX.
	perPageMax = 100        // Pagination per_page upper bound.
)

// writeKeys are the create/update body keys the group service slice's
// GroupWrite models (name / status / type_rules / popedom). The v11 19N/19S
// pricing and activity keys are out of scope for this slice and are rejected
// as unknown keys (validation_failed) rather than silently dropped.
var writeKeys = map[string]bool{
	"name": true, "status": true, "type_rules": true, "popedom": true,
}

// GroupService is the minimal slice of *memberadmin.GroupService this adapter
// needs (List/Detail/Create/Update/Delete). A concrete *memberadmin.GroupService
// satisfies it; defining the interface here keeps the adapter decoupled and
// lets tests inject a spy for the error path.
type GroupService interface {
	List(ctx context.Context, page, perPage int) ([]memberadmin.Group, int, error)
	Detail(ctx context.Context, id uint16) (*memberadmin.Group, error)
	Create(ctx context.Context, in memberadmin.GroupWrite) (*memberadmin.Group, error)
	Update(ctx context.Context, id uint16, in memberadmin.GroupWrite) (*memberadmin.Group, error)
	Delete(ctx context.Context, id uint16) error
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// UserGroupsApi is the HTTP adapter for the /admin/user-groups route family.
type UserGroupsApi struct {
	groups GroupService
	actor  ActorResolver
}

// NewUserGroupsApi builds the adapter. groups and actor are required: a nil
// actor forces default deny (403) and a nil service is a programming error
// surfaced as 500 on first use.
func NewUserGroupsApi(groups GroupService, actor ActorResolver) *UserGroupsApi {
	return &UserGroupsApi{groups: groups, actor: actor}
}

// InitUserGroupsRouter mounts the /admin/user-groups route family
// (reference/raw/routes.tsv 230-234) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitUserGroupsRouter(group *gin.RouterGroup, api *UserGroupsApi) {
	group.GET("user-groups", api.List)
	group.POST("user-groups", api.Create)
	group.GET("user-groups/:id", api.Detail)
	group.PUT("user-groups/:id", api.Update)
	group.DELETE("user-groups/:id", api.Delete)
}

// groupDTO is the wire shape of one user_group row (v11
// UserGroupService::format). type_rules keeps the wildcard `*` elements intact
// (the TypeRule marshaler emits `"*"` or a decimal integer); popedom is the
// JSON object of per-column grants. The pricing/points columns are not part of
// this slice.
type groupDTO struct {
	ID        uint16                  `json:"id"`
	Name      string                  `json:"name"`
	Status    int                     `json:"status"`
	TypeRules []memberadmin.TypeRule  `json:"type_rules"`
	Popedom   map[string]map[int]bool `json:"popedom"`
	CreatedAt string                  `json:"created_at"`
	UpdatedAt string                  `json:"updated_at"`
}

// toGroupDTO converts a service Group to its wire shape, normalizing nil
// type_rules/popedom to the empty array/object v11 always emits.
func toGroupDTO(g memberadmin.Group) groupDTO {
	d := groupDTO{
		ID:        g.ID,
		Name:      g.Name,
		Status:    g.Status,
		TypeRules: g.TypeRules,
		Popedom:   g.Popedom,
		CreatedAt: g.CreatedAt,
		UpdatedAt: g.UpdatedAt,
	}
	if d.TypeRules == nil {
		d.TypeRules = []memberadmin.TypeRule{}
	}
	if d.Popedom == nil {
		d.Popedom = map[string]map[int]bool{}
	}
	return d
}

// List handles GET /admin/user-groups: id-ascending paginated list with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Coarse point: user_group.read.
func (a *UserGroupsApi) List(c *gin.Context) {
	if !a.authorized(c, groupListAction) {
		return
	}
	page, perPage, ok := a.parsePagination(c)
	if !ok {
		return
	}
	items, total, err := a.groups.List(c.Request.Context(), page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]groupDTO, 0, len(items))
	for _, it := range items {
		out = append(out, toGroupDTO(it))
	}
	totalPages := 0
	if perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	response.OkWithData(gin.H{
		"items": out,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// Detail handles GET /admin/user-groups/:id. Coarse point: user_group.read.
func (a *UserGroupsApi) Detail(c *gin.Context) {
	if !a.authorized(c, groupDetailAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	g, err := a.groups.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toGroupDTO(*g), c)
}

// Create handles POST /admin/user-groups: create one group and return its
// detail. Name is required and guarded by the service (≤30 runes, no
// disallowed chars); status defaults to 1; type_rules/popedom default to
// empty. Coarse point: user_group.manage | user_group.edit.
func (a *UserGroupsApi) Create(c *gin.Context) {
	if !a.authorized(c, groupCreateAction) {
		return
	}
	in, ok := a.parseWriteInput(c)
	if !ok {
		return
	}
	created, err := a.groups.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toGroupDTO(*created), c)
}

// Update handles PUT /admin/user-groups/:id: partial update (nil fields keep
// the stored value) and return the refreshed detail. Disabling (status=0) a
// protected id (1 游客 / 2 默认会员) is rejected with user_group_protected.
// Coarse point: user_group.manage | user_group.edit.
func (a *UserGroupsApi) Update(c *gin.Context) {
	if !a.authorized(c, groupUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.parseWriteInput(c)
	if !ok {
		return
	}
	updated, err := a.groups.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toGroupDTO(*updated), c)
}

// Delete handles DELETE /admin/user-groups/:id: remove a group. A protected id
// (1/2) → user_group_protected; a group still referenced by user_group_map →
// user_group_in_use; an absent id → not_found. Coarse point: user_group.manage
// | user_group.delete.
func (a *UserGroupsApi) Delete(c *gin.Context) {
	if !a.authorized(c, groupDeleteAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.groups.Delete(c.Request.Context(), id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.Ok(c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *UserGroupsApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// parsePagination validates the GET query string against v11 Pagination
// (page 1..1e9, per_page 1..100, defaults page=1 per_page=20). Unknown query
// keys are ignored, mirroring v11 UserGroup::index (which reads only page and
// per_page). Any other key is not a filter for this slice.
func (a *UserGroupsApi) parsePagination(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	raw := c.Request.URL.Query()
	if v, present := raw["page"]; present {
		n, ok := parseUintQuery(v, 1, pageMax)
		if !ok {
			a.invalid(c)
			return 0, 0, false
		}
		page = int(n)
	}
	if v, present := raw["per_page"]; present {
		n, ok := parseUintQuery(v, 1, perPageMax)
		if !ok {
			a.invalid(c)
			return 0, 0, false
		}
		perPage = int(n)
	}
	return page, perPage, true
}

// parseWriteInput parses and validates the POST/PUT body into a
// memberadmin.GroupWrite. Only the keys the group service models are accepted;
// unknown keys (including the out-of-scope 19N/19S pricing/activity fields)
// are 422. Type coercion is strict: name must be a JSON string, status a JSON
// integer, type_rules a JSON list of `"*"` or integer entries, popedom a JSON
// object of integer-keyed boolean columns. The service enforces the business
// rules (name required+guarded, status 0/1, type_rules 1..65535, popedom
// columns 1..5).
func (a *UserGroupsApi) parseWriteInput(c *gin.Context) (memberadmin.GroupWrite, bool) {
	var in memberadmin.GroupWrite
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return in, false
	}
	for k := range body {
		if !writeKeys[k] {
			a.invalid(c)
			return in, false
		}
	}

	if v, present := body["name"]; present {
		s, ok := v.(string)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Name = &s
	}
	if v, present := body["status"]; present {
		n, ok := uintField(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		s := int(n)
		in.Status = &s
	}
	if v, present := body["type_rules"]; present {
		if v == nil {
			a.invalid(c)
			return in, false
		}
		rules, ok := parseTypeRules(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.TypeRules = &rules
	}
	if v, present := body["popedom"]; present {
		if v == nil {
			a.invalid(c)
			return in, false
		}
		p, ok := parsePopedom(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Popedom = &p
	}
	return in, true
}

// parseTypeRules decodes a JSON list into []TypeRule using the service's own
// TypeRule.UnmarshalJSON (`"*"` wildcard or a JSON integer). A non-list, a
// fractional/exponent/negative number, or a non-integer element (string number,
// object) yields ok=false; the service then validates the 1..65535 range and
// dedupes.
func parseTypeRules(v any) ([]memberadmin.TypeRule, bool) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, false
	}
	var rules []memberadmin.TypeRule
	if err := json.Unmarshal(b, &rules); err != nil {
		return nil, false
	}
	return rules, true
}

// parsePopedom decodes a JSON object into map[string]map[int]bool (string
// top-level keys, integer column keys 1..5, boolean values). A non-object, a
// non-integer column key or a non-boolean column value yields ok=false; the
// service then validates the key/column ranges.
func parsePopedom(v any) (map[string]map[int]bool, bool) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, false
	}
	var p map[string]map[int]bool
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, false
	}
	return p, true
}

// pathID parses and validates the :id path parameter as a positive uint16
// (user_group.id is smallint unsigned). v11 declares the route with a numeric
// pattern, so a non-digit id does not match the route at all (404); zero cannot
// exist and is also 404.
func (a *UserGroupsApi) pathID(c *gin.Context) (uint16, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "会员组不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "会员组不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseUint(raw, 10, 16)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "会员组不存在")
		return 0, false
	}
	return uint16(n), true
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

// uintField parses a JSON value as an exact non-negative integer fitting
// uint32 (rejects null, fractional, exponent and negative forms). The service
// then enforces the status 0/1 business rule.
func uintField(v any) (uint32, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < 0 || i > math.MaxUint32 {
		return 0, false
	}
	return uint32(i), true
}

// parseUintQuery parses a query string as a strict unsigned integer within
// [min, max] (rejects empty, non-digit, leading-zero and out-of-range values).
func parseUintQuery(v []string, min, max int64) (int64, bool) {
	if len(v) == 0 {
		return 0, false
	}
	raw := v[0]
	if raw == "" {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	// reject a leading zero (except the value "0" itself).
	if len(raw) > 1 && raw[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < min || n > max {
		return 0, false
	}
	return n, true
}

// writeServiceError maps the group service sentinel errors to the v11 machine
// codes and HTTP statuses (not_found → 404; user_group_protected /
// user_group_in_use / validation_failed → 422). Any other error → 500.
func (a *UserGroupsApi) writeServiceError(c *gin.Context, err error) {
	switch memberadmin.Code(err) {
	case memberadmin.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "会员组不存在")
	case memberadmin.CodeUserGroupProtected:
		a.writeError(c, http.StatusUnprocessableEntity, "user_group_protected", "该会员组受保护")
	case memberadmin.CodeUserGroupInUse:
		a.writeError(c, http.StatusUnprocessableEntity, "user_group_in_use", "该会员组仍在使用")
	case memberadmin.CodeValidation:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *UserGroupsApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// roles/arts/websites slices).
func (a *UserGroupsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
