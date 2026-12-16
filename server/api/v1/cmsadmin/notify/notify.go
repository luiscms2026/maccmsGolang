// Package notify is the HTTP adapter for the D12 后台站内通知管理 slice
// (v11 app/admin/controller/Notification.php, reference/raw/routes.tsv
// 365-369). It maps the already-implemented services to the
// /admin/notifications route family:
//
//	POST   /admin/notifications       Create  (notify.create) — message.Send/Broadcast
//	GET    /admin/notifications       List    (notify.read)   — admin.AdminList (分页 + type 筛选)
//	DELETE /admin/notifications       Batch   (notify.delete) — admin.AdminBatchDelete (ids/all)
//	PATCH  /admin/notifications/:id   SetRead (notify.update) — admin.AdminSetRead (全站已读)
//	DELETE /admin/notifications/:id   Delete  (notify.delete) — admin.AdminDelete
//
// The write path maps user_id=0 to message.Broadcast (one notify row, never
// per-user copies, broadcast fixed-window rate limit, also_push enqueues one
// push_queue row) and user_id>0 to message.Send (targeted, also_push rejected
// with validation_failed). An unregistered type is rejected by the service
// with notify_type_invalid (422) before any write; the broadcast rate limit
// overrun is 429 too_many_requests. The read/mutation paths map to the admin
// service's AdminList / AdminBatchDelete / AdminSetRead / AdminDelete.
//
// Permission mapping (v11 route.php:1068-1077): GET requires notify.read, POST
// notify.create, PATCH notify.update, and both DELETEs notify.delete. The
// adapter checks the coarse point against the actor's resolved Casbin
// permission set BEFORE any store access, and the admin service re-checks
// read/update/delete through its Authorizer boundary (defense in depth, fail
// closed), so a request without the permission never reads or writes a notify
// row. A missing permission is 403 forbidden.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitNotifyRouter exposes the route group for
// mounting and tests.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/admin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/message"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the notify.* permission points (v11 routes.tsv
// 365-369). A role holding a point carries exactly these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows.
var (
	notifyActionList   = permissions.Action{Path: "/admin/notifications", Method: http.MethodGet}
	notifyActionCreate = permissions.Action{Path: "/admin/notifications", Method: http.MethodPost}
	notifyActionBatch  = permissions.Action{Path: "/admin/notifications", Method: http.MethodDelete}
	notifyActionUpdate = permissions.Action{Path: "/admin/notifications/:id", Method: http.MethodPatch}
	notifyActionDelete = permissions.Action{Path: "/admin/notifications/:id", Method: http.MethodDelete}
)

// Validation bounds mirror v11 NotifyCreateValidate / NotifyAdminListValidate /
// BatchDeleteTarget / Pagination::PAGE_MAX.
const (
	pageMax     = 1000000000 // v11 Pagination::PAGE_MAX (offset overflow guard)
	perPageMax  = 100
	typeMax     = 20
	titleMax    = 255
	contentMax  = 2000
	linkMax     = 255
	keywordMax  = 100
	maxBatchIDs = 1000 // v11 BatchDeleteTarget::MAX_IDS
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Api is the HTTP adapter for the /admin/notifications route family.
type Api struct {
	msgs       *message.Service
	adminStore admin.Store
	cache      admin.Cache
	actor      ActorResolver
}

// NewApi builds the adapter. msgs is the pre-built message service (write path
// with the shared broadcast rate limiter wired); adminStore/cache back the
// admin service (cache may be nil to disable unread-cache invalidation, actor
// may be nil to force default deny). A nil msgs/adminStore is a programming
// error surfaced as a panic on first use.
func NewApi(msgs *message.Service, adminStore admin.Store, cache admin.Cache, actor ActorResolver) *Api {
	return &Api{msgs: msgs, adminStore: adminStore, cache: cache, actor: actor}
}

// InitNotifyRouter mounts the /admin/notifications route family
// (reference/raw/routes.tsv 365-369) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitNotifyRouter(group *gin.RouterGroup, api *Api) {
	group.POST("notifications", api.Create)
	group.GET("notifications", api.List)
	group.DELETE("notifications", api.BatchDelete)
	group.PATCH("notifications/:id", api.SetRead)
	group.DELETE("notifications/:id", api.Delete)
}

// setAuthorizer adapts the actor's Casbin permission set to the admin
// Authorizer boundary. Assert returns nil only when the set authorizes the
// requested notify.* point (with wildcard expansion); every other case returns
// admin.ErrForbidden, so the admin service fails closed before Store access.
// A nil set denies everything.
type setAuthorizer struct {
	set *permissions.Set
}

func (a *setAuthorizer) Assert(_ context.Context, perm admin.Permission) error {
	if a == nil || a.set == nil {
		return admin.ErrForbidden
	}
	switch perm {
	case admin.PermNotifyRead:
		if a.set.Allows(notifyActionList) {
			return nil
		}
	case admin.PermNotifyUpdate:
		if a.set.Allows(notifyActionUpdate) {
			return nil
		}
	case admin.PermNotifyDelete:
		// notify.delete is one point gating both the single delete and the
		// batch delete; holding either action authorizes the coarse point.
		if a.set.Allows(notifyActionDelete) || a.set.Allows(notifyActionBatch) {
			return nil
		}
	}
	return admin.ErrForbidden
}

// adminService builds an admin.Service over the shared store/cache with a
// per-request authorizer derived from the resolved permission set, so the
// permission decision is made against the current actor before the store is
// touched.
func (a *Api) adminService(set *permissions.Set) *admin.Service {
	return admin.New(a.adminStore, a.cache, &setAuthorizer{set: set})
}

// adminView is the wire shape of one admin notify row (v11 formatAdmin).
type adminView struct {
	ID          int64  `json:"id"`
	UserID      int64  `json:"user_id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	Link        string `json:"link"`
	IsRead      bool   `json:"is_read"`
	IsBroadcast bool   `json:"is_broadcast"`
	CreatedAt   string `json:"created_at"`
}

// toView projects an admin.AdminView into the wire view.
func toView(v admin.AdminView) adminView {
	return adminView{
		ID:          v.ID,
		UserID:      v.UserID,
		Type:        v.Type,
		Title:       v.Title,
		Content:     v.Content,
		Link:        v.Link,
		IsRead:      v.IsRead,
		IsBroadcast: v.IsBroadcast,
		CreatedAt:   v.CreatedAt,
	}
}

// createInput mirrors v11 NotifyCreateValidate keys (user_id/type/title/
// content required, link/also_push optional). Pointer fields keep "missing"
// distinguishable from the zero value so the required rules can be enforced.
type createInput struct {
	UserID   *int64  `json:"user_id"`
	Type     *string `json:"type"`
	Title    *string `json:"title"`
	Content  *string `json:"content"`
	Link     *string `json:"link"`
	AlsoPush *bool   `json:"also_push"`
}

// valid enforces v11 NotifyCreateValidate: user_id required integer >=0,
// type/title/content required with column-width bounds, link ≤255, also_push
// boolean (enforced by the pointer bool during decode).
func (in createInput) valid() bool {
	if in.UserID == nil || *in.UserID < 0 {
		return false
	}
	if in.Type == nil || *in.Type == "" || utf8.RuneCountInString(*in.Type) > typeMax {
		return false
	}
	if in.Title == nil || *in.Title == "" || utf8.RuneCountInString(*in.Title) > titleMax {
		return false
	}
	if in.Content == nil || *in.Content == "" || utf8.RuneCountInString(*in.Content) > contentMax {
		return false
	}
	if in.Link != nil && utf8.RuneCountInString(*in.Link) > linkMax {
		return false
	}
	return true
}

func (in createInput) link() string {
	if in.Link == nil {
		return ""
	}
	return *in.Link
}

func (in createInput) alsoPush() bool {
	return in.AlsoPush != nil && *in.AlsoPush
}

// Create handles POST /admin/notifications. Coarse point: notify.create.
// user_id=0 routes to message.Broadcast, user_id>0 to message.Send; a valid
// request persists exactly one notify row (broadcast) and returns the new id
// with HTTP 201 (v11 ApiResponse::ok(['id'=>...], 201)).
func (a *Api) Create(c *gin.Context) {
	id, _, ok := a.authorized(c, notifyActionCreate)
	if !ok {
		return
	}
	var in createInput
	if err := c.ShouldBindJSON(&in); err != nil || !in.valid() {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	var (
		newID int64
		err   error
	)
	if *in.UserID == 0 {
		newID, err = a.msgs.Broadcast(c.Request.Context(), int64(id), *in.Type, *in.Title, *in.Content, in.link(), in.alsoPush())
	} else {
		newID, err = a.msgs.Send(c.Request.Context(), int64(id), *in.UserID, *in.Type, *in.Title, *in.Content, in.link(), in.alsoPush())
	}
	if err != nil {
		a.writeMessageError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: gin.H{"id": newID}, Msg: "成功"})
}

// List handles GET /admin/notifications: paginated (created_at DESC, id DESC)
// with {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Coarse point: notify.read.
func (a *Api) List(c *gin.Context) {
	_, set, ok := a.authorized(c, notifyActionList)
	if !ok {
		return
	}
	q, ok := a.listQuery(c)
	if !ok {
		return
	}
	res, err := a.adminService(set).AdminList(c.Request.Context(), q)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	items := make([]adminView, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, toView(it))
	}
	totalPages := int64(0)
	if res.PerPage > 0 {
		totalPages = (int64(res.Total) + int64(res.PerPage) - 1) / int64(res.PerPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        res.Page,
			"per_page":    res.PerPage,
			"total":       res.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// BatchDelete handles DELETE /admin/notifications: {ids: int[]} or {all: true}
// (v11 BatchDeleteTarget::parse), mapped to admin.AdminBatchDelete. Coarse
// point: notify.delete. It returns {deleted: count}.
func (a *Api) BatchDelete(c *gin.Context) {
	_, set, ok := a.authorized(c, notifyActionBatch)
	if !ok {
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	ids, all, ok := parseBatchDelete(body)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	deleted, err := a.adminService(set).AdminBatchDelete(c.Request.Context(), ids, all)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// SetRead handles PATCH /admin/notifications/:id: body must be exactly {read}
// with read in [0,1,true,false] (v11 update()). Coarse point: notify.update.
// It returns the updated admin view; a missing id is 404 not_found.
func (a *Api) SetRead(c *gin.Context) {
	_, set, ok := a.authorized(c, notifyActionUpdate)
	if !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	read, ok := parseSetRead(body)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	v, err := a.adminService(set).AdminSetRead(c.Request.Context(), id, read)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(toView(v), c)
}

// Delete handles DELETE /admin/notifications/:id, mapped to admin.AdminDelete.
// Coarse point: notify.delete. It returns {deleted: count} (0 when the id does
// not exist).
func (a *Api) Delete(c *gin.Context) {
	_, set, ok := a.authorized(c, notifyActionDelete)
	if !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	deleted, err := a.adminService(set).AdminDelete(c.Request.Context(), id)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the
// actor id and set, or writes the failure response (401 unauthorized / 403
// forbidden) and returns ok=false. It runs before any validation and before
// any store access.
func (a *Api) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, nil, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	return id, set, true
}

// listQuery parses the whitelisted query keys (v11 NotifyAdminListValidate +
// the array_diff_key unknown-key rejection), mirroring the controller index():
// user_id/type/is_read/keyword/page/per_page only; anything else is
// validation_failed. page in [1, pageMax], per_page in [1,100]; empty values
// fall back to the defaults / no-filter, matching the sibling adapters.
func (a *Api) listQuery(c *gin.Context) (admin.AdminListQuery, bool) {
	values := c.Request.URL.Query()
	allowed := map[string]bool{
		"user_id": true, "type": true, "is_read": true,
		"keyword": true, "page": true, "per_page": true,
	}
	for k := range values {
		if !allowed[k] {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return admin.AdminListQuery{}, false
		}
	}

	q := admin.AdminListQuery{Page: 1, PerPage: 20}

	if v := values.Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return admin.AdminListQuery{}, false
		}
		q.Page = n
	}
	if v := values.Get("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return admin.AdminListQuery{}, false
		}
		q.PerPage = n
	}
	if v := values.Get("user_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return admin.AdminListQuery{}, false
		}
		q.UserID = &n
	}
	if v := values.Get("type"); v != "" {
		if utf8.RuneCountInString(v) > typeMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return admin.AdminListQuery{}, false
		}
		q.Type = v
	}
	if v := values.Get("is_read"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || (n != 0 && n != 1) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return admin.AdminListQuery{}, false
		}
		b := n == 1
		q.IsRead = &b
	}
	if v := values.Get("keyword"); v != "" {
		if utf8.RuneCountInString(v) > keywordMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return admin.AdminListQuery{}, false
		}
		q.Keyword = v
	}
	return q, true
}

// pathID parses and validates the :id path parameter (positive integer).
func (a *Api) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return int64(n), true
}

// parseBatchDelete mirrors v11 BatchDeleteTarget::parse: exactly one of
// {ids: int[]} / {all: true}, no unknown keys; all must be exactly JSON true;
// ids must be a non-empty JSON list of at most 1000 strict positive JSON ints
// (deduplicated). Any violation returns ok=false.
func parseBatchDelete(body []byte) (ids []int64, all bool, ok bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, false, false
	}
	for k := range m {
		if k != "ids" && k != "all" {
			return nil, false, false
		}
	}
	_, hasIDs := m["ids"]
	_, hasAll := m["all"]
	if hasIDs == hasAll { // both or neither
		return nil, false, false
	}
	if hasAll {
		var b bool
		if err := json.Unmarshal(m["all"], &b); err != nil || !b {
			return nil, false, false
		}
		return nil, true, true
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(m["ids"], &raw); err != nil || raw == nil || len(raw) == 0 || len(raw) > maxBatchIDs {
		return nil, false, false
	}
	out := make([]int64, 0, len(raw))
	seen := make(map[int64]struct{}, len(raw))
	for _, item := range raw {
		v, ok := strictPosInt64(item)
		if !ok {
			return nil, false, false
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out, false, true
}

// parseSetRead mirrors v11 update() body check: exactly one key "read" holding
// JSON true/false/0/1 (in_array with strict ===). Anything else is
// validation_failed.
func parseSetRead(body []byte) (read bool, ok bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return false, false
	}
	if len(m) != 1 {
		return false, false
	}
	raw, exists := m["read"]
	if !exists {
		return false, false
	}
	switch string(bytes.TrimSpace(raw)) {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	default:
		return false, false
	}
}

// strictPosInt64 mirrors v11 ConcernsStrictIntegers::strictPosInt applied to
// notify ids (PHP is_int on the JSON-decoded value): only a JSON integer (no
// fraction/exponent/quote/negative) that is strictly positive qualifies.
func strictPosInt64(raw json.RawMessage) (int64, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, false
	}
	var v int64
	if err := json.Unmarshal(t, &v); err != nil {
		return 0, false
	}
	if v < 1 {
		return 0, false
	}
	return v, true
}

// writeMessageError maps the message service sentinel errors to v11 machine
// codes and HTTP statuses (422 validation_failed / 422 notify_type_invalid /
// 429 too_many_requests / 500 internal_error).
func (a *Api) writeMessageError(c *gin.Context, err error) {
	switch message.Code(err) {
	case message.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case message.CodeNotifyTypeInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, "notify_type_invalid", "通知类型未登记")
	case message.CodeTooManyRequests:
		a.writeError(c, http.StatusTooManyRequests, "too_many_requests", "广播过于频繁，请稍后再试")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeAdminError maps the admin service sentinel errors to v11 machine codes
// and HTTP statuses (403 forbidden / 404 not_found / 500 internal_error).
func (a *Api) writeAdminError(c *gin.Context, err error) {
	switch admin.Code(err) {
	case "forbidden":
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "通知不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
