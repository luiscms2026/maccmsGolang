// Package cmsadmin (admins.go) is the HTTP adapter for the D01 admin-account
// CRUD slice. It mounts the /admin/admins route family (01-admin.md A6 and
// reference/raw/routes.tsv lines 48–60) and maps the already-implemented
// service-slice rules to HTTP:
//
//   - cmsgrant.Manage supplies the authorization/mutation flows: grant-subset
//     (POST), target-subset → self-forbidden → grant-subset (PUT auth),
//     target-subset → last-super guard (DELETE / PUT status). The permission
//     rules themselves live in service/cmsadmin/permissions and
//     service/cmsadmin/superadmin; this adapter only composes them.
//   - cmsusers.Users supplies the per-request identity gate (CheckEnabled),
//     so a disabled admin's token is refused immediately (01-admin C).
//
// The delete-self rule (v11 AdminManageService::delete → 422
// admin_delete_self_forbidden, issue #833) is enforced here before the
// target-subset / last-super checks, because it is the one mutation rule the
// cmsgrant slice deliberately left out (see server/integration/cmsgrant).
//
// The coarse permission-point check (admin.read/admin.update/admin.delete) is
// performed here against the actor's resolved permission set before any
// service call, mirroring v11's AdminPermission middleware. Persisting a
// successful create / auth-grant is still 待联调 (the cmsgrant slice validates
// but does not write those, pending role-resolution + Casbin wiring), so those
// two endpoints return the validated result without a DB write; the
// fully-persistent paths (DELETE / PUT status) write through the service
// slices as in v11.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitAdminRouter exposes the route group for
// mounting and tests.
package cmsadmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Canonical Casbin actions for the coarse permission-point checks. They mirror
// the admin.* entries in permissions.DefaultCatalog: a role holding a point
// carries exactly these (path, method) policies, and the super-admin Wildcard
// authorizes all of them via Set.Allows.
var (
	adminActionReadList   = permissions.Action{Path: "/admin/admins", Method: http.MethodGet}
	adminActionReadDetail = permissions.Action{Path: "/admin/admins/:id", Method: http.MethodGet}
	adminActionUpdate     = permissions.Action{Path: "/admin/admins/:id", Method: http.MethodPut}
	adminActionDelete     = permissions.Action{Path: "/admin/admins/:id", Method: http.MethodDelete}
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// ManageService is the minimal slice of cmsgrant.Manage this adapter needs.
// A concrete *cmsgrant.Manage satisfies it.
type ManageService interface {
	Create(ctx context.Context, actorID uint, points []string) error
	ChangeAuth(ctx context.Context, actorID, targetID uint, points []string) error
	Delete(ctx context.Context, actorID, targetID uint) error
	SetEnable(ctx context.Context, actorID, targetID uint, enable int) error
}

// IdentityService is the minimal slice of cmsusers.Users this adapter needs
// for the per-request identity gate. A concrete *cmsusers.Users satisfies it.
type IdentityService interface {
	CheckEnabled(ctx context.Context, id uint) error
}

// RoleSetResolver maps a role id to its Casbin permission set. It is used by
// the password-reset path to enforce v11's target-subset rule against the
// target's current role (the same bridge cmsgrant.Manage uses internally).
type RoleSetResolver interface {
	SetOf(ctx context.Context, roleID uint) (*permissions.Set, error)
}

// AdminApi is the HTTP adapter for the /admin/admins CRUD family.
type AdminApi struct {
	db      *gorm.DB
	manage  ManageService
	users   IdentityService
	actor   ActorResolver
	roleSet RoleSetResolver
}

// NewAdminApi builds the adapter. manage/actor are required; users and roleSet
// are optional (a nil users skips the identity gate, a nil roleSet makes the
// password target-subset check fail closed). A nil db makes the read paths
// (list/detail) and the password write unusable — those are programming
// errors, surfaced as 500 on first use.
func NewAdminApi(db *gorm.DB, manage ManageService, actor ActorResolver, users IdentityService, roleSet RoleSetResolver) *AdminApi {
	return &AdminApi{db: db, manage: manage, users: users, actor: actor, roleSet: roleSet}
}

// InitAdminRouter mounts the /admin/admins route family (reference/raw/
// routes.tsv 48–60) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitAdminRouter(group *gin.RouterGroup, api *AdminApi) {
	group.GET("admins", api.List)
	group.POST("admins", api.Create)
	group.GET("admins/:id", api.Detail)
	group.PUT("admins/:id", api.Update)
	group.DELETE("admins/:id", api.Delete)
	group.PUT("admins/:id/password", api.UpdatePassword)
	group.PUT("admins/:id/status", api.UpdateStatus)
}

// adminDTO is the whitelisted admin view (v11 ADMIN_FIELDS minus password/
// random). Only non-sensitive identity columns are exposed. GORM column tags
// bind the DTO fields to the sys_users columns they read from.
type adminDTO struct {
	ID          uint   `json:"id" gorm:"column:id"`
	Name        string `json:"name" gorm:"column:username"`
	Status      int    `json:"status" gorm:"column:enable"`
	AuthorityID uint   `json:"authority_id" gorm:"column:authority_id"`
}

// adminCreateInput mirrors v11 Admin/store body keys (name, password, status,
// auth, lang). Only name/password/auth are consumed by the grant-subset check.
type adminCreateInput struct {
	Name     string   `json:"name"`
	Password string   `json:"password"`
	Status   int      `json:"status"`
	Auth     []string `json:"auth"`
	Lang     string   `json:"lang"`
}

// adminUpdateInput mirrors v11 Admin/update body keys (name, auth, lang,
// password-mask). The auth slice drives the target/self/grant-subset checks.
// Presence flags preserve v11's array_key_exists() semantics: updating a
// name/lang without sending auth must not trip the self-auth-forbidden rule.
type adminUpdateInput struct {
	Name        string   `json:"name"`
	Auth        []string `json:"auth"`
	AuthPresent bool     `json:"-"`
	Lang        string   `json:"lang"`
	LangPresent bool     `json:"-"`
	Password    string   `json:"password"`
	NamePresent bool     `json:"-"`
}

func (in *adminUpdateInput) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if v, ok := raw["name"]; ok {
		in.NamePresent = true
		if err := json.Unmarshal(v, &in.Name); err != nil {
			return err
		}
	}
	if v, ok := raw["auth"]; ok {
		in.AuthPresent = true
		if err := json.Unmarshal(v, &in.Auth); err != nil {
			return err
		}
	}
	if v, ok := raw["lang"]; ok {
		in.LangPresent = true
		if err := json.Unmarshal(v, &in.Lang); err != nil {
			return err
		}
	}
	if v, ok := raw["password"]; ok {
		if err := json.Unmarshal(v, &in.Password); err != nil {
			return err
		}
	}
	return nil
}

// adminStatusInput mirrors v11 Admin/updateStatus body (status: 0/1).
type adminStatusInput struct {
	Status int `json:"status"`
}

// adminPasswordInput mirrors v11 Admin/updatePassword body (new_password).
type adminPasswordInput struct {
	NewPassword string `json:"new_password"`
}

// List handles GET /admin/admins: paginated/simple read of the admin rows,
// whitelisted columns only. Coarse point: admin.read.
func (a *AdminApi) List(c *gin.Context) {
	if _, _, ok := a.authorized(c, adminActionReadList); !ok {
		return
	}

	page, perPage := a.pageParams(c)
	var rows []adminDTO
	q := a.db.WithContext(c.Request.Context()).
		Model(&system.SysUser{}).
		Select("id", "username", "enable", "authority_id")
	if name := c.Query("name"); name != "" {
		q = q.Where("username LIKE ?", "%"+name+"%")
	}
	if s := c.Query("status"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && (n == 0 || n == 1) {
			q = q.Where("enable = ?", v11StatusToEnable(n))
		}
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if err := q.Order("id DESC").Limit(perPage).Offset((page - 1) * perPage).Scan(&rows).Error; err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	out := make([]adminDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, adminDTO{ID: r.ID, Name: r.Name, Status: enableToV11Status(r.Status), AuthorityID: r.AuthorityID})
	}
	response.OkWithData(gin.H{"list": out, "total": total}, c)
}

// Detail handles GET /admin/admins/:id. Coarse point: admin.read.
func (a *AdminApi) Detail(c *gin.Context) {
	if _, _, ok := a.authorized(c, adminActionReadDetail); !ok {
		return
	}
	targetID, ok := a.targetID(c)
	if !ok {
		return
	}
	var row adminDTO
	if err := a.db.WithContext(c.Request.Context()).
		Model(&system.SysUser{}).
		Select("id", "username", "enable", "authority_id").
		Where("id = ?", targetID).
		Scan(&row).Error; err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if row.ID == 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "管理员不存在")
		return
	}
	row.Status = enableToV11Status(row.Status)
	response.OkWithData(adminDTO{ID: row.ID, Name: row.Name, Status: row.Status, AuthorityID: row.AuthorityID}, c)
}

// Create handles POST /admin/admins. Coarse point: admin.update. It enforces
// v11 硬要求 4 (grant-subset) via cmsgrant.Manage.Create; the DB insert is
// still 待联调 (role resolution + Casbin write), so a validated request
// returns the accepted result without a write.
func (a *AdminApi) Create(c *gin.Context) {
	id, _, ok := a.authorized(c, adminActionUpdate)
	if !ok {
		return
	}
	var in adminCreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if in.Name == "" || in.Password == "" {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if err := a.manage.Create(c.Request.Context(), id, in.Auth); err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// Update handles PUT /admin/admins/:id (基本信息与权限点). Coarse point:
// admin.update. Enforces target-subset → self-forbidden → grant-subset via
// cmsgrant.Manage.ChangeAuth; persistence is 待联调 as in Create.
func (a *AdminApi) Update(c *gin.Context) {
	id, set, ok := a.authorized(c, adminActionUpdate)
	if !ok {
		return
	}
	targetID, ok := a.targetID(c)
	if !ok {
		return
	}
	var in adminUpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if err := a.requireAdminExists(c.Request.Context(), targetID); err != nil {
		a.writeAdminError(c, err)
		return
	}
	if in.AuthPresent {
		if err := a.manage.ChangeAuth(c.Request.Context(), id, targetID, in.Auth); err != nil {
			a.writeAdminError(c, err)
			return
		}
	} else {
		if err := a.targetWithinSelf(c.Request.Context(), set, targetID); err != nil {
			a.writeAdminError(c, err)
			return
		}
	}
	if in.NamePresent {
		if in.Name == "" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
		if err := a.db.WithContext(c.Request.Context()).
			Model(&system.SysUser{}).
			Where("id = ?", targetID).
			Update("username", in.Name).Error; err != nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
	}
	response.OkWithData(gin.H{}, c)
}

// UpdateStatus handles PUT /admin/admins/:id/status. Coarse point:
// admin.update. v11 status 0/1 maps to GVA enable frozen/normal; the
// target-subset rule and last-super guard run inside cmsgrant.Manage.SetEnable.
func (a *AdminApi) UpdateStatus(c *gin.Context) {
	id, _, ok := a.authorized(c, adminActionUpdate)
	if !ok {
		return
	}
	targetID, ok := a.targetID(c)
	if !ok {
		return
	}
	var in adminStatusInput
	if err := c.ShouldBindJSON(&in); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if in.Status != 0 && in.Status != 1 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if err := a.manage.SetEnable(c.Request.Context(), id, targetID, v11StatusToEnable(in.Status)); err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// UpdatePassword handles PUT /admin/admins/:id/password. Coarse point:
// admin.update. Enforces v11's target-subset rule (admin_target_exceeds_self)
// before hashing and writing the new password; token invalidation for the
// target is 待联调 (wiring of the reverse index).
func (a *AdminApi) UpdatePassword(c *gin.Context) {
	_, set, ok := a.authorized(c, adminActionUpdate)
	if !ok {
		return
	}
	targetID, ok := a.targetID(c)
	if !ok {
		return
	}
	var in adminPasswordInput
	if err := c.ShouldBindJSON(&in); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if in.NewPassword == "" {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if err := a.requireAdminExists(c.Request.Context(), targetID); err != nil {
		a.writeAdminError(c, err)
		return
	}
	if err := a.targetWithinSelf(c.Request.Context(), set, targetID); err != nil {
		a.writeAdminError(c, err)
		return
	}
	if err := a.db.WithContext(c.Request.Context()).
		Model(&system.SysUser{}).
		Where("id = ?", targetID).
		Update("password", utils.BcryptHash(in.NewPassword)).Error; err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(gin.H{}, c)
}

// Delete handles DELETE /admin/admins/:id. Coarse point: admin.delete. The
// delete-self rule (422 admin_delete_self_forbidden) runs first, then the
// target-subset rule and the last-super guard via cmsgrant.Manage.Delete.
func (a *AdminApi) Delete(c *gin.Context) {
	id, _, ok := a.authorized(c, adminActionDelete)
	if !ok {
		return
	}
	targetID, ok := a.targetID(c)
	if !ok {
		return
	}
	if id == targetID {
		a.writeError(c, http.StatusUnprocessableEntity, "admin_delete_self_forbidden", "不能删除自己的账号")
		return
	}
	if err := a.manage.Delete(c.Request.Context(), id, targetID); err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// authorized resolves the actor (identity + permission set), applies the
// per-request identity gate (cmsusers.Users.CheckEnabled) and the coarse
// permission-point check. It returns the actor id and set, or writes the
// failure response and returns ok=false.
func (a *AdminApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, nil, false
	}
	if a.users != nil {
		if err := a.users.CheckEnabled(c.Request.Context(), id); err != nil {
			if errors.Is(err, identity.ErrAdminDisabled) || errors.Is(err, identity.ErrUserNotFound) {
				a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
				return 0, nil, false
			}
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return 0, nil, false
		}
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	return id, set, true
}

// targetWithinSelf enforces v11 硬要求 5 (admin_target_exceeds_self) for the
// password path: the target's current permission set must not exceed the
// actor's. Matching v11 assertTargetWithinSelf, self is skipped; an actor
// holding the wildcard authorizes any target. When roleSet is nil the check
// fails closed (deny).
func (a *AdminApi) targetWithinSelf(ctx context.Context, actorSet *permissions.Set, targetID uint) error {
	if actorSet != nil && actorSet.IsWildcard() {
		return nil
	}
	if a.roleSet == nil {
		return &permissions.Violation{Code: permissions.CodeTargetExceedsSelf}
	}
	var targetAuthority uint
	if err := a.db.WithContext(ctx).
		Model(&system.SysUser{}).
		Select("authority_id").
		Where("id = ?", targetID).
		Scan(&targetAuthority).Error; err != nil {
		return err
	}
	if targetAuthority == 0 {
		return superadmin.ErrUserNotFound
	}
	targetSet, err := a.roleSet.SetOf(ctx, targetAuthority)
	if err != nil {
		return err
	}
	return (permissions.Service{}).ValidateTarget(actorSet, targetSet)
}

// requireAdminExists maps a missing target to the v11 404 not_found before
// any authorization/update branch that would otherwise skip the lookup (self
// or wildcard actor).
func (a *AdminApi) requireAdminExists(ctx context.Context, targetID uint) error {
	if a.db == nil {
		return superadmin.ErrUserNotFound
	}
	var n int64
	if err := a.db.WithContext(ctx).Model(&system.SysUser{}).Where("id = ?", targetID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return superadmin.ErrUserNotFound
	}
	return nil
}

// targetID parses and validates the :id path parameter (non-zero uint).
func (a *AdminApi) targetID(c *gin.Context) (uint, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return uint(n), true
}

// pageParams reads the optional page/per_page query params (defaults 1/20).
func (a *AdminApi) pageParams(c *gin.Context) (int, int) {
	page, perPage := 1, 20
	if v, err := strconv.Atoi(c.Query("page")); err == nil && v > 0 {
		page = v
	}
	if v, err := strconv.Atoi(c.Query("per_page")); err == nil && v > 0 {
		perPage = v
	}
	return page, perPage
}

// writeAdminError maps the service-slice sentinel errors to v11 machine codes
// and HTTP statuses, then emits the GVA code/data/msg envelope.
func (a *AdminApi) writeAdminError(c *gin.Context, err error) {
	if code := permissions.ViolationCode(err); code != "" {
		a.writeError(c, http.StatusForbidden, code, "权限不足")
		return
	}
	switch {
	case errors.Is(err, superadmin.ErrLastSuperAdmin):
		a.writeError(c, http.StatusUnprocessableEntity, "admin_last_super_admin_protected", "最后一个可用超级管理员不能被删除或禁用")
	case errors.Is(err, superadmin.ErrUserNotFound):
		a.writeError(c, http.StatusNotFound, "not_found", "管理员不存在")
	case errors.Is(err, superadmin.ErrEmptyID),
		errors.Is(err, superadmin.ErrInvalidEnable),
		errors.Is(err, superadmin.ErrInvalidRole),
		errors.Is(err, permissions.ErrUnknownPoint):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors ConfigApi.writeError).
func (a *AdminApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// v11StatusToEnable maps the v11 status field (0 禁用 / 1 正常) to GVA's
// sys_users.enable (1 正常 / 2 冻结).
func v11StatusToEnable(status int) int {
	if status == 0 {
		return superadmin.EnableFrozen
	}
	return superadmin.EnableNormal
}

// enableToV11Status maps GVA sys_users.enable back to the v11 status field.
func enableToV11Status(enable int) int {
	if enable == superadmin.EnableFrozen {
		return 0
	}
	return 1
}
