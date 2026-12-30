// Package roles is the HTTP adapter for the D03 后台影视角色管理 slice
// (v11 app/admin/controller/Role.php, reference/raw/routes.tsv 139-145). It
// maps the already-implemented service slices — service/catalog/roles
// (List/Detail/Create/Update on the `role` table) and service/catalog/content
// (the shared RecycleBinService Recycle/Restore/Delete) — onto the /admin/roles
// route family:
//
//	GET    /admin/roles         List     (role.read)
//	POST   /admin/roles         Create   (role.create)
//	GET    /admin/roles/:id     Detail   (role.read)
//	PUT    /admin/roles/:id     Update   (role.update)
//	DELETE /admin/roles         Delete   (role.delete, physical, recycle-bin only)
//	POST   /admin/roles/recycle Recycle  (role.update)
//	POST   /admin/roles/restore Restore  (role.update)
//
// Permission points follow v11 route.php:386-398 — role.read/create/update/
// delete. The canonical Casbin (path, method) actions for those points are
// declared here and enforced against the actor's permission set before any
// service call, mirroring v11 AdminPermission. The adapter maps the services'
// sentinel errors to the v11 machine codes:
//
//	roles.validation_failed / roles.role_vod_invalid /
//	roles.role_actor_invalid → 422; roles.not_found → 404
//	content.role_not_in_recycle (RecycleBinService NotInRecycleError) → 422
//
// The response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin.ConfigApi and the arts/websites slices. This file does not register
// routes into the global router (shared wiring stays with the integrator);
// InitRolesRouter exposes the route group for mounting and tests.
//
// Out of scope for this slice and deliberately not accepted by this adapter:
//   - POST /admin/roles/batch (v11 Role::batch) is D16 (task底座 batch 通道),
//     not this slice.
//   - the `pic`/`wd` list filters: the roles service slice does not model the
//     image-sync-failure external table nor the ChineseVariants keyword match,
//     so they are rejected as 422 validation_failed rather than silently
//     returning an unfiltered list.
//   - the `i18n` write-back (deferred to T28), the `vod_name`/`vod_link` admin
//     link enrichment and the cache/Meili/page-cache invalidation after writes,
//     which are cross-domain and left to the integrator.
package roles

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	rolesvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/roles"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the role.* permission points (v11 routes.tsv
// 139-145: role.read / role.create / role.update / role.delete). A role
// holding a point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows. recycle/restore carry the
// role.update point (routes.tsv 145/145); delete carries role.delete.
var (
	roleListAction    = permissions.Action{Path: "/admin/roles", Method: http.MethodGet}
	roleCreateAction  = permissions.Action{Path: "/admin/roles", Method: http.MethodPost}
	roleDetailAction  = permissions.Action{Path: "/admin/roles/:id", Method: http.MethodGet}
	roleUpdateAction  = permissions.Action{Path: "/admin/roles/:id", Method: http.MethodPut}
	roleDeleteAction  = permissions.Action{Path: "/admin/roles", Method: http.MethodDelete}
	roleRecycleAction = permissions.Action{Path: "/admin/roles/recycle", Method: http.MethodPost}
	roleRestoreAction = permissions.Action{Path: "/admin/roles/restore", Method: http.MethodPost}
)

// timeLayout is the v11 admin DATETIME rendering (Y-m-d H:i:s).
const timeLayout = "2006-01-02 15:04:05"

// Validation bounds, mirroring v11 RoleListValidate / RoleIdsValidate /
// Pagination.
const (
	pageMax    = 1000000000     // Pagination::PAGE_MAX.
	perPageMax = 100            // RoleListValidate per_page upper bound.
	maxIDs     = 1000           // RoleIdsValidate ids max items.
	maxRoleID  = math.MaxUint32 // role.id is integer unsigned.
)

// writeKeys are the create/update body keys the roles service RoleInput models
// (v11 RoleService::ALLOWED_TOP_LEVEL_KEYS, including i18n and the issue #798
// uptime switch). The batch key is out of scope (D16) and rejected.
var writeKeys = map[string]bool{
	"vod_id": true, "actor_id": true, "actor_name": true, "name": true,
	"en": true, "letter": true, "color": true, "remarks": true, "pic": true,
	"sort": true, "level": true, "is_locked": true, "tpl": true,
	"jump_url": true, "content": true, "made_at": true, "status": true,
	"i18n": true, "uptime": true,
}

// RoleService is the minimal slice of rolesvc.Manager this adapter needs
// (List/Detail/Create/Update). A concrete *rolesvc.Manager satisfies it;
// defining the interface here keeps the adapter decoupled and lets tests inject
// a spy for the error path.
type RoleService interface {
	List(ctx context.Context, q rolesvc.ListQuery) (*rolesvc.ListPage, error)
	Detail(ctx context.Context, id uint32) (*rolesvc.Detail, error)
	Create(ctx context.Context, in rolesvc.RoleInput) (*rolesvc.Role, error)
	Update(ctx context.Context, id uint32, in rolesvc.RoleInput) (*rolesvc.Role, error)
}

// RecycleBinService is the minimal slice of content.Service this adapter needs
// for recycle/restore/physical-delete. The entity is always content.Role.
type RecycleBinService interface {
	Recycle(ctx context.Context, e content.Entity, ids []int32) (int64, error)
	Restore(ctx context.Context, e content.Entity, ids []int32) (int64, error)
	Delete(ctx context.Context, e content.Entity, ids []int32) (int64, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// RolesApi is the HTTP adapter for the /admin/roles route family.
type RolesApi struct {
	crud    RoleService
	recycle RecycleBinService
	actor   ActorResolver
}

// NewRolesApi builds the adapter. crud, recycle and actor are required: a nil
// actor forces default deny (403) and a nil service is a programming error
// surfaced as 500 on first use.
func NewRolesApi(crud RoleService, recycle RecycleBinService, actor ActorResolver) *RolesApi {
	return &RolesApi{crud: crud, recycle: recycle, actor: actor}
}

// InitRolesRouter mounts the /admin/roles route family (reference/raw/routes.tsv
// 139-145) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitRolesRouter(group *gin.RouterGroup, api *RolesApi) {
	group.GET("roles", api.List)
	group.POST("roles", api.Create)
	group.GET("roles/:id", api.Detail)
	group.PUT("roles/:id", api.Update)
	group.DELETE("roles", api.Delete)
	group.POST("roles/recycle", api.Recycle)
	group.POST("roles/restore", api.Restore)
}

// roleListItemDTO is the wire shape of one admin role list row (v11
// RoleService::list items). vod_name/vod_link are left out: they need the
// VodAdminLinks cross-domain enrichment not present in this slice.
type roleListItemDTO struct {
	ID         uint32  `json:"id"`
	VodID      uint32  `json:"vod_id"`
	ActorID    uint32  `json:"actor_id"`
	ActorName  string  `json:"actor_name"`
	Name       string  `json:"name"`
	En         string  `json:"en"`
	Status     uint32  `json:"status"`
	IsLocked   uint32  `json:"is_locked"`
	Pic        string  `json:"pic"`
	Sort       uint32  `json:"sort"`
	Level      uint32  `json:"level"`
	Hits       uint32  `json:"hits"`
	UpdatedAt  string  `json:"updated_at"`
	RecycledAt *string `json:"recycled_at"`
}

func toRoleListItemDTO(r rolesvc.Role) roleListItemDTO {
	return roleListItemDTO{
		ID:         r.ID,
		VodID:      r.VodID,
		ActorID:    r.ActorID,
		ActorName:  r.ActorName,
		Name:       r.Name,
		En:         r.En,
		Status:     r.Status,
		IsLocked:   r.IsLocked,
		Pic:        r.Pic,
		Sort:       r.Sort,
		Level:      r.Level,
		Hits:       r.Hits,
		UpdatedAt:  r.UpdatedAt.Format(timeLayout),
		RecycledAt: formatTimePtr(r.RecycledAt),
	}
}

// roleDetailDTO is the full role detail view (v11 RoleService::detail). i18n
// and the vod_name/vod_link enrichment are left out: they need cross-table/
// cross-service wiring not present in this slice.
type roleDetailDTO struct {
	ID         uint32             `json:"id"`
	VodID      uint32             `json:"vod_id"`
	ActorID    uint32             `json:"actor_id"`
	ActorName  string             `json:"actor_name"`
	Name       string             `json:"name"`
	En         string             `json:"en"`
	Status     uint32             `json:"status"`
	IsLocked   uint32             `json:"is_locked"`
	Letter     string             `json:"letter"`
	Color      string             `json:"color"`
	Remarks    string             `json:"remarks"`
	Pic        string             `json:"pic"`
	Sort       uint32             `json:"sort"`
	Level      uint32             `json:"level"`
	Hits       uint32             `json:"hits"`
	HitsDay    uint32             `json:"hits_day"`
	HitsWeek   uint32             `json:"hits_week"`
	HitsMonth  uint32             `json:"hits_month"`
	Score      float64            `json:"score"`
	ScoreAll   uint32             `json:"score_all"`
	ScoreNum   uint32             `json:"score_num"`
	Up         uint32             `json:"up"`
	Down       uint32             `json:"down"`
	Tpl        string             `json:"tpl"`
	JumpURL    string             `json:"jump_url"`
	Content    string             `json:"content"`
	HitsAt     *string            `json:"hits_at"`
	MadeAt     *string            `json:"made_at"`
	CreatedAt  string             `json:"created_at"`
	UpdatedAt  string             `json:"updated_at"`
	RecycledAt *string            `json:"recycled_at"`
	I18n       map[string]i18nDTO `json:"i18n"`
}

// i18nDTO is one language translation in the role detail view.
type i18nDTO struct {
	Name    string `json:"name"`
	Remarks string `json:"remarks"`
	Content string `json:"content"`
}

func toRoleDetailDTO(r rolesvc.Detail) roleDetailDTO {
	return roleDetailDTO{
		ID:         r.ID,
		VodID:      r.VodID,
		ActorID:    r.ActorID,
		ActorName:  r.ActorName,
		Name:       r.Name,
		En:         r.En,
		Status:     r.Status,
		IsLocked:   r.IsLocked,
		Letter:     r.Letter,
		Color:      r.Color,
		Remarks:    r.Remarks,
		Pic:        r.Pic,
		Sort:       r.Sort,
		Level:      r.Level,
		Hits:       r.Hits,
		HitsDay:    r.HitsDay,
		HitsWeek:   r.HitsWeek,
		HitsMonth:  r.HitsMonth,
		Score:      float64(r.Score),
		ScoreAll:   r.ScoreAll,
		ScoreNum:   r.ScoreNum,
		Up:         r.Up,
		Down:       r.Down,
		Tpl:        r.Tpl,
		JumpURL:    r.JumpURL,
		Content:    r.Content,
		HitsAt:     formatTimePtr(r.HitsAt),
		MadeAt:     formatTimePtr(r.MadeAt),
		CreatedAt:  r.CreatedAt.Format(timeLayout),
		UpdatedAt:  r.UpdatedAt.Format(timeLayout),
		RecycledAt: formatTimePtr(r.RecycledAt),
		I18n:       i18nViews(r.I18n),
	}
}

func i18nViews(m map[string]rolesvc.I18nEntry) map[string]i18nDTO {
	out := make(map[string]i18nDTO, len(m))
	for lang, e := range m {
		out[lang] = i18nDTO{Name: e.Name, Remarks: e.Remarks, Content: e.Content}
	}
	return out
}

// List handles GET /admin/roles: filtered, paginated list with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Recycle=false (default) returns only visible rows;
// recycle=true returns only recycle-bin rows. Coarse point: role.read.
func (a *RolesApi) List(c *gin.Context) {
	if !a.authorized(c, roleListAction) {
		return
	}
	q, ok := a.parseListQuery(c)
	if !ok {
		return
	}
	page, err := a.crud.List(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]roleListItemDTO, 0, len(page.Items))
	for _, it := range page.Items {
		out = append(out, toRoleListItemDTO(it))
	}
	totalPages := 0
	if q.PerPage > 0 {
		totalPages = (page.Total + q.PerPage - 1) / q.PerPage
	}
	response.OkWithData(gin.H{
		"items": out,
		"pagination": gin.H{
			"page":        q.Page,
			"per_page":    q.PerPage,
			"total":       page.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// Detail handles GET /admin/roles/:id: the full role detail (recycle-bin rows
// are readable, v11 RoleService::detail does not filter recycled_at). Coarse
// point: role.read.
func (a *RolesApi) Detail(c *gin.Context) {
	if !a.authorized(c, roleDetailAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	d, err := a.crud.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toRoleDetailDTO(*d), c)
}

// Create handles POST /admin/roles: create one role from the write body and
// return its detail. A missing vod_id, a missing name, or an illegal field is
// 422 validation_failed; a vod_id/actor_id that does not hit the vod/actor
// table is 422 role_vod_invalid / role_actor_invalid. Coarse point:
// role.create.
func (a *RolesApi) Create(c *gin.Context) {
	if !a.authorized(c, roleCreateAction) {
		return
	}
	in, ok := a.parseWriteInput(c)
	if !ok {
		return
	}
	created, err := a.crud.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	d, err := a.crud.Detail(c.Request.Context(), created.ID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toRoleDetailDTO(*d), c)
}

// Update handles PUT /admin/roles/:id: rewrite one role and return its detail.
// A missing or recycle-bin id is 404 not_found; an illegal field or link is 422.
// Coarse point: role.update.
func (a *RolesApi) Update(c *gin.Context) {
	if !a.authorized(c, roleUpdateAction) {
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
	updated, err := a.crud.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	d, err := a.crud.Detail(c.Request.Context(), updated.ID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toRoleDetailDTO(*d), c)
}

// Recycle handles POST /admin/roles/recycle: move {ids} into the recycle bin
// (idempotent; already-recycled/missing ids are not counted). Coarse point:
// role.update.
func (a *RolesApi) Recycle(c *gin.Context) {
	if !a.authorized(c, roleRecycleAction) {
		return
	}
	ids, ok := a.idsInput(c)
	if !ok {
		return
	}
	count, err := a.recycle.Recycle(c.Request.Context(), content.Role, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": count}, c)
}

// Restore handles POST /admin/roles/restore: move {ids} back to visible
// (idempotent). Coarse point: role.update.
func (a *RolesApi) Restore(c *gin.Context) {
	if !a.authorized(c, roleRestoreAction) {
		return
	}
	ids, ok := a.idsInput(c)
	if !ok {
		return
	}
	count, err := a.recycle.Restore(c.Request.Context(), content.Role, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": count}, c)
}

// Delete handles DELETE /admin/roles: physical delete of recycle-bin rows only.
// If any id refers to an existing non-recycled row the whole batch is rejected
// with 422 role_not_in_recycle and nothing is deleted (all-or-nothing, v11
// RoleService::delete). Coarse point: role.delete.
func (a *RolesApi) Delete(c *gin.Context) {
	if !a.authorized(c, roleDeleteAction) {
		return
	}
	ids, ok := a.idsInput(c)
	if !ok {
		return
	}
	count, err := a.recycle.Delete(c.Request.Context(), content.Role, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": count}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *RolesApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// parseListQuery validates the GET /admin/roles query string against
// RoleListValidate + RoleListFilter and builds the rolesvc.ListQuery. The
// supported keys are the ones the roles service slice models (vod_id/status/
// level/recycle + page/per_page); v11's pic/wd filters are not modeled by the
// slice and any other key is 422 validation_failed.
func (a *RolesApi) parseListQuery(c *gin.Context) (rolesvc.ListQuery, bool) {
	q := rolesvc.ListQuery{Page: 1, PerPage: 20}
	raw := c.Request.URL.Query()
	for k := range raw {
		switch k {
		case "page", "per_page", "vod_id", "status", "level", "recycle":
		default:
			a.invalid(c)
			return q, false
		}
	}

	if v, present := raw["vod_id"]; present {
		n, ok := parseUintQuery(v, 1, maxRoleID)
		if !ok {
			a.invalid(c)
			return q, false
		}
		id := uint32(n)
		q.VodID = &id
	}
	if v, present := raw["status"]; present {
		n, ok := parseUintQuery(v, 0, 1)
		if !ok {
			a.invalid(c)
			return q, false
		}
		s := uint8(n)
		q.Status = &s
	}
	if v, present := raw["level"]; present {
		n, ok := parseUintQuery(v, 0, 9)
		if !ok {
			a.invalid(c)
			return q, false
		}
		l := uint8(n)
		q.Level = &l
	}
	if v, present := raw["recycle"]; present {
		b, ok := parseBoolFlag(v)
		if !ok {
			a.invalid(c)
			return q, false
		}
		q.Recycle = b
	}
	if v, present := raw["page"]; present {
		n, ok := parseUintQuery(v, 1, pageMax)
		if !ok {
			a.invalid(c)
			return q, false
		}
		q.Page = int(n)
	}
	if v, present := raw["per_page"]; present {
		n, ok := parseUintQuery(v, 1, perPageMax)
		if !ok {
			a.invalid(c)
			return q, false
		}
		q.PerPage = int(n)
	}
	return q, true
}

// parseWriteInput parses and validates the POST/PUT body into a rolesvc.RoleInput.
// Only the keys the roles service models are accepted; unknown keys (including
// v11's i18n, which is out of scope here) are 422. Type coercion is strict
// (JSON integers for id/uint fields, strings for string fields, a datetime
// string for made_at); the service enforces the business rules (vod_id
// required+existing, name required, field widths, status 0/1).
func (a *RolesApi) parseWriteInput(c *gin.Context) (rolesvc.RoleInput, bool) {
	var in rolesvc.RoleInput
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

	var valid bool
	if in.VodID, valid = parseIDField(body, "vod_id"); !valid {
		a.invalid(c)
		return in, false
	}
	if in.ActorID, valid = parseIDField(body, "actor_id"); !valid {
		a.invalid(c)
		return in, false
	}

	for _, key := range []string{"actor_name", "name", "en", "letter", "color", "remarks", "pic", "tpl", "jump_url", "content"} {
		if v, present := body[key]; present {
			opt, ok := parseStringOpt(v)
			if !ok {
				a.invalid(c)
				return in, false
			}
			setStringOpt(&in, key, opt)
		}
	}
	for _, key := range []string{"sort", "level", "is_locked", "status"} {
		if v, present := body[key]; present {
			opt, ok := parseUintOpt(v)
			if !ok {
				a.invalid(c)
				return in, false
			}
			setUintOpt(&in, key, opt)
		}
	}
	if v, present := body["made_at"]; present {
		opt, ok := parseMadeAtOpt(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.MadeAt = opt
	}
	if v, present := body["uptime"]; present {
		b, ok := parseUptime(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Uptime = &b
	}
	if v, present := body["i18n"]; present {
		m, ok := parseRoleI18n(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.I18n = m
	}
	return in, true
}

// parseRoleI18n parses the i18n object: {lang: {name, remarks, content} | null}.
// A null language entry marks deletion.
func parseRoleI18n(v any) (map[string]*rolesvc.I18nInput, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	out := make(map[string]*rolesvc.I18nInput, len(obj))
	for lang, raw := range obj {
		if raw == nil {
			out[lang] = nil
			continue
		}
		entry, ok := raw.(map[string]any)
		if !ok {
			return nil, false
		}
		in := &rolesvc.I18nInput{}
		for k := range entry {
			if k != "name" && k != "remarks" && k != "content" {
				return nil, false
			}
		}
		for _, k := range []string{"name", "remarks", "content"} {
			if v, present := entry[k]; present {
				s, ok := v.(string)
				if !ok {
					return nil, false
				}
				switch k {
				case "name":
					in.Name = s
				case "remarks":
					in.Remarks = s
				case "content":
					in.Content = s
				}
			}
		}
		out[lang] = in
	}
	return out, true
}

// parseUptime parses the v11 uptime switch: boolean or 0/1.
func parseUptime(v any) (bool, bool) {
	if b, ok := v.(bool); ok {
		return b, true
	}
	n, ok := uint32Field(v)
	if !ok || (n != 0 && n != 1) {
		return false, false
	}
	return n == 1, true
}

// parseIDField parses the three-state association id (vod_id / actor_id):
// absent → StateAbsent, JSON null → StateNull, else a strict non-negative
// integer within uint32 (the service rejects 0 / missing rows).
func parseIDField(body map[string]any, key string) (rolesvc.ID, bool) {
	v, present := body[key]
	if !present {
		return rolesvc.ID{State: rolesvc.StateAbsent}, true
	}
	if v == nil {
		return rolesvc.ID{State: rolesvc.StateNull}, true
	}
	n, ok := uint32Field(v)
	if !ok {
		return rolesvc.ID{}, false
	}
	return rolesvc.ID{State: rolesvc.StateSet, Value: n}, true
}

// parseStringOpt parses a present scalar field: JSON null → explicit null, a
// string → value, anything else → invalid (v11 guarded-string rejects
// non-strings).
func parseStringOpt(v any) (rolesvc.Opt[string], bool) {
	if v == nil {
		return rolesvc.Null[string](), true
	}
	s, ok := v.(string)
	if !ok {
		return rolesvc.Opt[string]{}, false
	}
	return rolesvc.Some(s), true
}

// parseUintOpt parses a present uint field: JSON null → explicit null, a strict
// non-negative integer → value, anything else → invalid.
func parseUintOpt(v any) (rolesvc.Opt[uint32], bool) {
	if v == nil {
		return rolesvc.Null[uint32](), true
	}
	n, ok := uint32Field(v)
	if !ok {
		return rolesvc.Opt[uint32]{}, false
	}
	return rolesvc.Some(n), true
}

// parseMadeAtOpt parses a present made_at field: JSON null → explicit null, a
// non-empty datetime string matching the v11 storage layout → value, anything
// else → invalid (v11 mergeNullableDatetime).
func parseMadeAtOpt(v any) (rolesvc.Opt[time.Time], bool) {
	if v == nil {
		return rolesvc.Null[time.Time](), true
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return rolesvc.Opt[time.Time]{}, false
	}
	t, err := time.Parse(timeLayout, s)
	if err != nil {
		return rolesvc.Opt[time.Time]{}, false
	}
	return rolesvc.Some(t), true
}

// setStringOpt assigns a parsed string Opt onto the matching RoleInput field.
func setStringOpt(in *rolesvc.RoleInput, key string, opt rolesvc.Opt[string]) {
	switch key {
	case "actor_name":
		in.ActorName = opt
	case "name":
		in.Name = opt
	case "en":
		in.En = opt
	case "letter":
		in.Letter = opt
	case "color":
		in.Color = opt
	case "remarks":
		in.Remarks = opt
	case "pic":
		in.Pic = opt
	case "tpl":
		in.Tpl = opt
	case "jump_url":
		in.JumpURL = opt
	case "content":
		in.Content = opt
	}
}

// setUintOpt assigns a parsed uint Opt onto the matching RoleInput field.
func setUintOpt(in *rolesvc.RoleInput, key string, opt rolesvc.Opt[uint32]) {
	switch key {
	case "sort":
		in.Sort = opt
	case "level":
		in.Level = opt
	case "is_locked":
		in.IsLocked = opt
	case "status":
		in.Status = opt
	}
}

// idsInput parses and validates the DELETE/POST body {ids} against
// RoleIdsValidate: ids required, a JSON list (not an object) of 1..1000 strict
// positive ints within 1..maxRoleID. Unknown keys are ignored (v11
// RoleIdsValidate has no array_diff_key guard).
func (a *RolesApi) idsInput(c *gin.Context) ([]int32, bool) {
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
		n, ok := int32Field(e)
		if !ok || n < 1 {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

// pathID parses and validates the :id path parameter as a positive uint32
// (role.id is integer unsigned). v11 declares the route with pattern \d+, so a
// non-digit id does not match the route at all (404); zero cannot exist and is
// also 404.
func (a *RolesApi) pathID(c *gin.Context) (uint32, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "角色不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "角色不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "角色不存在")
		return 0, false
	}
	return uint32(n), true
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

// uint32Field parses a JSON value as an exact non-negative integer fitting
// uint32 (rejects fractional, exponent and negative forms, mirroring v11
// ConcernsStrictIntegers).
func uint32Field(v any) (uint32, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < 0 || i > maxRoleID {
		return 0, false
	}
	return uint32(i), true
}

// int32Field parses a JSON value as an exact integer fitting int32 (rejects
// fractional, exponent and negative/zero forms; the recycle-bin ids are
// int32-keyed in the shared content service).
func int32Field(v any) (int32, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < 1 || i > math.MaxInt32 {
		return 0, false
	}
	return int32(i), true
}

// parseUintQuery parses a query string as a strict unsigned integer within
// [min, max] (v11 RoleListFilter::isStrictUint).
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
	// reject a leading zero (except the value "0" itself), mirroring isStrictUint.
	if len(raw) > 1 && raw[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < min || n > max {
		return 0, false
	}
	return n, true
}

// parseBoolFlag parses the v11 boolFlag (0/1) query value.
func parseBoolFlag(v []string) (bool, bool) {
	if len(v) == 0 {
		return false, false
	}
	switch v[0] {
	case "0":
		return false, true
	case "1":
		return true, true
	default:
		return false, false
	}
}

// formatTimePtr renders a nullable timestamp as *string (nil → null).
func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(timeLayout)
	return &s
}

// writeServiceError maps the roles + recycle-bin service sentinel errors to the
// v11 machine codes and HTTP statuses (validation_failed/role_vod_invalid/
// role_actor_invalid/role_not_in_recycle → 422, not_found → 404). Any other
// error falls through to 500.
func (a *RolesApi) writeServiceError(c *gin.Context, err error) {
	if code := content.NotInRecycleCode(err); code != "" {
		a.writeError(c, http.StatusUnprocessableEntity, code, "角色不在回收站")
		return
	}
	switch rolesvc.Code(err) {
	case rolesvc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case rolesvc.CodeRoleVodInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, "role_vod_invalid", "影片不存在")
	case rolesvc.CodeRoleActorInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, "role_actor_invalid", "演员不存在")
	case rolesvc.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "角色不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *RolesApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// arts/websites slices).
func (a *RolesApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
