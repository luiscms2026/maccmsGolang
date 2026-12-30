// Package users is the HTTP adapter for the D08 后台会员管理 slice (v11
// app/admin/controller/User.php, reference/raw/routes.tsv 684-721). It maps the
// already-implemented member/admin service onto the /admin/users route family:
//
//	GET    /admin/users                 List          (user.read)
//	POST   /admin/users                 Create        (user.manage|user.edit)
//	GET    /admin/users/:id             Detail        (user.read)
//	PUT    /admin/users/:id             UpdateProfile (user.manage|user.edit)
//	PUT    /admin/users/:id/status      UpdateStatus  (user.manage|user.status)
//	PUT    /admin/users/:id/groups      UpdateGroups  (user.manage|user.edit)
//	PUT    /admin/users/:id/password    ResetPassword (user.manage|user.edit)
//	PUT    /admin/users/batch-status    BatchStatus   (user.manage|user.status)
//	DELETE /admin/users                 BatchDelete   (user.delete)
//
// The coarse permission gate resolves the actor's Casbin set and requires the
// specific (path, method) action before any service call; the member/admin
// package declares the canonical actions via PermissionPoints() and the
// integrator registers them. The invite endpoints (users/invites,
// users/:id/reward, users/invite-codes) belong to the invite slice and are not
// mounted here. A nil actor denies everything (403); a failed Resolve maps to
// 401; a resolved set missing the action maps to 403.
//
// Response envelope is the admin-side GVA envelope (code/data/msg): success via
// response.OkWithData (code=0), failure via writeError (code=7) with the v11
// machine code in data.error and the correct HTTP status.
//
// This file does not register routes into the global router; InitUsersRouter
// exposes the route group for mounting and tests.
package users

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	memberadmin "github.com/flipped-aurora/gin-vue-admin/server/service/member/admin"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the /admin/users endpoints (member/admin
// PermissionPoints). Each handler requires the exact (path, method) action.
var (
	userListAction        = permissions.Action{Path: "/admin/users", Method: http.MethodGet}
	userCreateAction      = permissions.Action{Path: "/admin/users", Method: http.MethodPost}
	userDetailAction      = permissions.Action{Path: "/admin/users/:id", Method: http.MethodGet}
	userUpdateAction      = permissions.Action{Path: "/admin/users/:id", Method: http.MethodPut}
	userStatusAction      = permissions.Action{Path: "/admin/users/:id/status", Method: http.MethodPut}
	userGroupsAction      = permissions.Action{Path: "/admin/users/:id/groups", Method: http.MethodPut}
	userPasswordAction    = permissions.Action{Path: "/admin/users/:id/password", Method: http.MethodPut}
	userBatchStatusAction = permissions.Action{Path: "/admin/users/batch-status", Method: http.MethodPut}
	userDeleteAction      = permissions.Action{Path: "/admin/users", Method: http.MethodDelete}
)

const timeLayout = "2006-01-02 15:04:05"

const (
	maxID       = math.MaxUint32
	maxBatchIDs = 1000
	passwordMax = 72
	passwordMin = 8
	emailMaxLen = 120
	qqMaxLen    = 15
	phoneMaxLen = 20
	textMaxLen  = 255
	nameMaxLen  = 30
	nickMaxLen  = 30
)

// AdminService is the minimal slice of member/admin.Service this adapter needs.
type AdminService interface {
	List(ctx context.Context, f memberadmin.ListFilter, page, perPage int) ([]memberadmin.UserSummary, int, error)
	Detail(ctx context.Context, id uint32) (*memberadmin.UserDetail, error)
	Create(ctx context.Context, in memberadmin.CreateInput) (*memberadmin.UserDetail, error)
	UpdateProfile(ctx context.Context, id uint32, in memberadmin.ProfileInput) (*memberadmin.UserDetail, error)
	UpdateStatus(ctx context.Context, id uint32, status uint8) (*memberadmin.UserDetail, error)
	BatchStatus(ctx context.Context, ids []uint32, status uint8) (int, error)
	UpdateGroups(ctx context.Context, id uint32, in memberadmin.GroupsInput) (*memberadmin.UserDetail, error)
	ResetPassword(ctx context.Context, id uint32, newPassword string) error
	BatchDelete(ctx context.Context, ids []uint32) (int, error)
}

// ActorResolver resolves the current admin's identity and permission set.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// UsersApi is the HTTP adapter for /admin/users.
type UsersApi struct {
	svc   AdminService
	actor ActorResolver
}

// NewUsersApi builds the adapter. A nil actor forces default deny; a nil svc
// is a programming error surfaced as 500.
func NewUsersApi(svc AdminService, actor ActorResolver) *UsersApi {
	return &UsersApi{svc: svc, actor: actor}
}

// InitUsersRouter mounts the /admin/users route family onto the given group.
func InitUsersRouter(group *gin.RouterGroup, api *UsersApi) {
	group.GET("users", api.List)
	group.POST("users", api.Create)
	group.GET("users/:id", api.Detail)
	group.PUT("users/:id/status", api.UpdateStatus)
	group.PUT("users/batch-status", api.BatchStatus)
	group.PUT("users/:id/groups", api.UpdateGroups)
	group.PUT("users/:id/password", api.ResetPassword)
	group.PUT("users/:id", api.UpdateProfile)
	group.DELETE("users", api.BatchDelete)
}

// userView is the wire shape of a user summary/detail (snake_case).
type userView struct {
	ID                uint32   `json:"id"`
	Name              string   `json:"name"`
	NickName          string   `json:"nick_name"`
	QQ                string   `json:"qq"`
	Email             string   `json:"email"`
	Phone             string   `json:"phone"`
	Status            uint8    `json:"status"`
	Points            uint32   `json:"points"`
	PointsFroze       uint32   `json:"points_froze"`
	VipEndAt          *string  `json:"vip_end_at"`
	PID               uint32   `json:"pid"`
	PID2              uint32   `json:"pid_2"`
	PID3              uint32   `json:"pid_3"`
	InviteCode        string   `json:"invite_code"`
	InviteCount       uint32   `json:"invite_count"`
	LoginCount        uint32   `json:"login_count"`
	LoginAt           *string  `json:"login_at"`
	LastLoginAt       *string  `json:"last_login_at"`
	CreatedAt         string   `json:"created_at"`
	UpdatedAt         string   `json:"updated_at"`
	GroupIDs          []uint16 `json:"group_ids"`
	PrimaryGroupID    uint16   `json:"primary_group_id"`
	EffectiveGroupIDs []uint16 `json:"effective_group_ids"`
}

func toUserView(u memberadmin.User, groupIDs []uint16, primary uint16, effective []uint16) userView {
	v := userView{
		ID: u.ID, Name: u.Name, NickName: u.NickName, QQ: u.QQ, Email: u.Email,
		Phone: u.Phone, Status: u.Status, Points: u.Points, PointsFroze: u.PointsFroze,
		PID: u.PID, PID2: u.PID2, PID3: u.PID3, InviteCode: u.InviteCode,
		InviteCount: u.InviteCount, LoginCount: u.LoginCount,
		CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
		GroupIDs: groupIDs, PrimaryGroupID: primary, EffectiveGroupIDs: effective,
	}
	if u.VipEndAt != nil {
		s := u.VipEndAt.Format(timeLayout)
		v.VipEndAt = &s
	}
	if u.LoginAt != nil {
		s := u.LoginAt.Format(timeLayout)
		v.LoginAt = &s
	}
	if u.LastLoginAt != nil {
		s := u.LastLoginAt.Format(timeLayout)
		v.LastLoginAt = &s
	}
	return v
}

func summaryView(s memberadmin.UserSummary) userView {
	return toUserView(s.User, s.GroupIDs, 0, s.EffectiveGroupIDs)
}

func detailView(d memberadmin.UserDetail) userView {
	return toUserView(d.User, d.GroupIDs, d.PrimaryGroupID, d.EffectiveGroupIDs)
}

// ——— handlers ———

func (a *UsersApi) List(c *gin.Context) {
	if !a.authorized(c, userListAction) {
		return
	}
	f, page, perPage, ok := a.parseListQuery(c)
	if !ok {
		return
	}
	items, total, err := a.svc.List(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]userView, 0, len(items))
	for _, it := range items {
		out = append(out, summaryView(it))
	}
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (int64(total) + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": out,
		"pagination": gin.H{
			"page": page, "per_page": perPage, "total": total, "total_pages": totalPages,
		},
	}, c)
}

func (a *UsersApi) Detail(c *gin.Context) {
	if !a.authorized(c, userDetailAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	d, err := a.svc.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(detailView(*d), c)
}

func (a *UsersApi) Create(c *gin.Context) {
	if !a.authorized(c, userCreateAction) {
		return
	}
	in, ok := a.parseCreateInput(c)
	if !ok {
		return
	}
	d, err := a.svc.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(detailView(*d), c)
}

func (a *UsersApi) UpdateProfile(c *gin.Context) {
	if !a.authorized(c, userUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.parseProfileInput(c)
	if !ok {
		return
	}
	d, err := a.svc.UpdateProfile(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(detailView(*d), c)
}

func (a *UsersApi) UpdateStatus(c *gin.Context) {
	if !a.authorized(c, userStatusAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	if len(body) != 1 {
		a.invalid(c)
		return
	}
	status, ok := uint8Field(body["status"])
	if !ok || status > 2 {
		a.invalid(c)
		return
	}
	d, err := a.svc.UpdateStatus(c.Request.Context(), id, status)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(detailView(*d), c)
}

func (a *UsersApi) BatchStatus(c *gin.Context) {
	if !a.authorized(c, userBatchStatusAction) {
		return
	}
	ids, status, ok := a.parseBatchStatus(c)
	if !ok {
		return
	}
	n, err := a.svc.BatchStatus(c.Request.Context(), ids, status)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": n}, c)
}

func (a *UsersApi) UpdateGroups(c *gin.Context) {
	if !a.authorized(c, userGroupsAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.parseGroupsInput(c)
	if !ok {
		return
	}
	d, err := a.svc.UpdateGroups(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(detailView(*d), c)
}

func (a *UsersApi) ResetPassword(c *gin.Context) {
	if !a.authorized(c, userPasswordAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	if len(body) != 1 {
		a.invalid(c)
		return
	}
	pw, ok := body["new_password"].(string)
	if !ok || len(pw) < passwordMin || len(pw) > passwordMax {
		a.invalid(c)
		return
	}
	if err := a.svc.ResetPassword(c.Request.Context(), id, pw); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

func (a *UsersApi) BatchDelete(c *gin.Context) {
	if !a.authorized(c, userDeleteAction) {
		return
	}
	ids, ok := a.parseIDs(c)
	if !ok {
		return
	}
	n, err := a.svc.BatchDelete(c.Request.Context(), ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": n}, c)
}

// ——— permission gate ———

func (a *UsersApi) authorized(c *gin.Context, action permissions.Action) bool {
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

func (a *UsersApi) writeServiceError(c *gin.Context, err error) {
	switch memberadmin.Code(err) {
	case memberadmin.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "会员不存在")
	case memberadmin.CodeUserNameDuplicate:
		a.writeError(c, http.StatusUnprocessableEntity, "user_name_duplicate", "会员名已存在")
	case memberadmin.CodePasswordTooWeak:
		a.writeError(c, http.StatusUnprocessableEntity, "password_too_weak", "密码强度不足")
	case memberadmin.CodeUserGroupInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, "user_group_invalid", "会员组无效")
	case memberadmin.CodeValidation:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case memberadmin.CodeUserGroupProtected, memberadmin.CodeUserGroupInUse, memberadmin.CodeVIPEndAtMustFuture:
		a.writeError(c, http.StatusUnprocessableEntity, memberadmin.Code(err), "操作被拒绝")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

func (a *UsersApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

func (a *UsersApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// ——— parsing ———

func (a *UsersApi) parseListQuery(c *gin.Context) (memberadmin.ListFilter, int, int, bool) {
	var f memberadmin.ListFilter
	page, perPage := 1, 20
	q := c.Request.URL.Query()
	for k := range q {
		switch k {
		case "name", "nick_name", "status", "group_id", "vip_end_from", "vip_end_to", "created_from", "created_to", "page", "per_page":
		default:
			a.invalid(c)
			return f, 0, 0, false
		}
	}
	if v, ok := q["name"]; ok {
		s := v[0]
		f.Name = &s
	}
	if v, ok := q["nick_name"]; ok {
		s := v[0]
		f.NickName = &s
	}
	if v, ok := q["status"]; ok {
		n, err := strconv.Atoi(v[0])
		if err != nil {
			a.invalid(c)
			return f, 0, 0, false
		}
		f.Status = &n
	}
	if v, ok := q["group_id"]; ok {
		n, err := strconv.ParseUint(v[0], 10, 16)
		if err != nil {
			a.invalid(c)
			return f, 0, 0, false
		}
		g := uint16(n)
		f.GroupID = &g
	}
	if v, ok := q["vip_end_from"]; ok {
		t, err := time.Parse(timeLayout, v[0])
		if err != nil {
			a.invalid(c)
			return f, 0, 0, false
		}
		f.VipEndFrom = &t
	}
	if v, ok := q["vip_end_to"]; ok {
		t, err := time.Parse(timeLayout, v[0])
		if err != nil {
			a.invalid(c)
			return f, 0, 0, false
		}
		f.VipEndTo = &t
	}
	if v, ok := q["created_from"]; ok {
		t, err := time.Parse(timeLayout, v[0])
		if err != nil {
			a.invalid(c)
			return f, 0, 0, false
		}
		f.CreatedFrom = &t
	}
	if v, ok := q["created_to"]; ok {
		t, err := time.Parse(timeLayout, v[0])
		if err != nil {
			a.invalid(c)
			return f, 0, 0, false
		}
		f.CreatedTo = &t
	}
	if v, ok := q["page"]; ok {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 {
			a.invalid(c)
			return f, 0, 0, false
		}
		page = n
	}
	if v, ok := q["per_page"]; ok {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 || n > 100 {
			a.invalid(c)
			return f, 0, 0, false
		}
		perPage = n
	}
	return f, page, perPage, true
}

func (a *UsersApi) parseCreateInput(c *gin.Context) (memberadmin.CreateInput, bool) {
	var in memberadmin.CreateInput
	body, ok := a.decodeObject(c)
	if !ok {
		return in, false
	}
	for k := range body {
		switch k {
		case "name", "password", "nick_name", "qq", "email", "phone", "status", "portrait", "question", "answer":
		default:
			a.invalid(c)
			return in, false
		}
	}
	name, ok := body["name"].(string)
	if !ok || name == "" {
		a.invalid(c)
		return in, false
	}
	pw, ok := body["password"].(string)
	if !ok {
		a.invalid(c)
		return in, false
	}
	in.Name = name
	in.Password = pw
	if v, ok := body["nick_name"].(string); ok {
		in.NickName = v
	}
	if v, ok := body["qq"].(string); ok {
		in.QQ = v
	}
	if v, ok := body["email"].(string); ok {
		in.Email = v
	}
	if v, ok := body["phone"].(string); ok {
		in.Phone = v
	}
	if v, present := body["status"]; present {
		s, ok := uint8Field(v)
		if !ok || s > 2 {
			a.invalid(c)
			return in, false
		}
		in.Status = &s
	}
	if v, ok := body["portrait"].(string); ok {
		in.Portrait = v
	}
	if v, ok := body["question"].(string); ok {
		in.Question = v
	}
	if v, ok := body["answer"].(string); ok {
		in.Answer = v
	}
	return in, true
}

func (a *UsersApi) parseProfileInput(c *gin.Context) (memberadmin.ProfileInput, bool) {
	var in memberadmin.ProfileInput
	body, ok := a.decodeObject(c)
	if !ok {
		return in, false
	}
	for k := range body {
		switch k {
		case "name", "nick_name", "qq", "email", "phone", "portrait", "question", "answer":
		default:
			a.invalid(c)
			return in, false
		}
	}
	for _, k := range []string{"name", "nick_name", "qq", "email", "phone", "portrait", "question", "answer"} {
		if v, present := body[k]; present {
			s, ok := v.(string)
			if !ok {
				a.invalid(c)
				return in, false
			}
			sp := s
			switch k {
			case "name":
				in.Name = &sp
			case "nick_name":
				in.NickName = &sp
			case "qq":
				in.QQ = &sp
			case "email":
				in.Email = &sp
			case "phone":
				in.Phone = &sp
			case "portrait":
				in.Portrait = &sp
			case "question":
				in.Question = &sp
			case "answer":
				in.Answer = &sp
			}
		}
	}
	return in, true
}

func (a *UsersApi) parseBatchStatus(c *gin.Context) ([]uint32, uint8, bool) {
	body, ok := a.decodeObject(c)
	if !ok || len(body) != 2 {
		a.invalid(c)
		return nil, 0, false
	}
	ids, ok := a.parseIDList(body["ids"])
	if !ok {
		a.invalid(c)
		return nil, 0, false
	}
	status, ok := uint8Field(body["status"])
	if !ok || status > 2 {
		a.invalid(c)
		return nil, 0, false
	}
	return ids, status, true
}

func (a *UsersApi) parseGroupsInput(c *gin.Context) (memberadmin.GroupsInput, bool) {
	var in memberadmin.GroupsInput
	body, ok := a.decodeObject(c)
	if !ok {
		return in, false
	}
	for k := range body {
		switch k {
		case "group_ids", "primary_group_id", "vip_end_at":
		default:
			a.invalid(c)
			return in, false
		}
	}
	if v, present := body["group_ids"]; present {
		arr, ok := v.([]any)
		if !ok {
			a.invalid(c)
			return in, false
		}
		ids := make([]uint16, 0, len(arr))
		for _, e := range arr {
			n, ok := uint16Field(e)
			if !ok {
				a.invalid(c)
				return in, false
			}
			ids = append(ids, n)
		}
		in.GroupIDs = ids
	} else {
		a.invalid(c)
		return in, false
	}
	if v, present := body["primary_group_id"]; present {
		n, ok := uint16Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.PrimaryGroupID = &n
	}
	if v, present := body["vip_end_at"]; present {
		if v == nil {
			in.VipEndAt = &memberadmin.NullableTime{Set: false}
		} else {
			s, ok := v.(string)
			if !ok {
				a.invalid(c)
				return in, false
			}
			t, err := time.Parse(timeLayout, s)
			if err != nil {
				a.invalid(c)
				return in, false
			}
			in.VipEndAt = &memberadmin.NullableTime{Set: true, Time: t}
		}
	}
	return in, true
}

func (a *UsersApi) parseIDs(c *gin.Context) ([]uint32, bool) {
	body, ok := a.decodeObject(c)
	if !ok || len(body) != 1 {
		a.invalid(c)
		return nil, false
	}
	return a.parseIDList(body["ids"])
}

func (a *UsersApi) parseIDList(v any) ([]uint32, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) < 1 || len(arr) > maxBatchIDs {
		return nil, false
	}
	ids := make([]uint32, 0, len(arr))
	for _, e := range arr {
		n, ok := uint32Field(e)
		if !ok || n < 1 {
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

func (a *UsersApi) pathID(c *gin.Context) (uint32, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found", "会员不存在")
		return 0, false
	}
	return uint32(n), true
}

// ——— value helpers ———

func (a *UsersApi) decodeObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

func uint8Field(v any) (uint8, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < 0 || i > math.MaxUint8 {
		return 0, false
	}
	return uint8(i), true
}

func uint16Field(v any) (uint16, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < 0 || i > math.MaxUint16 {
		return 0, false
	}
	return uint16(i), true
}

func uint32Field(v any) (uint32, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < 1 || i > math.MaxUint32 {
		return 0, false
	}
	return uint32(i), true
}
