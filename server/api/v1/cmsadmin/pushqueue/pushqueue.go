// Package pushqueue is the HTTP adapter for the D12 后台 Web Push 批次 slice
// (v11 app/admin/controller/PushQueue.php, reference/raw/routes.tsv 375-377).
// It maps the already-implemented webpush service (service/notify/webpush) to
// the /admin/push-queues route family:
//
//	POST /admin/push-queues      Create  (push.create) — 201, single row status=0, zero network
//	GET  /admin/push-queues      List    (push.read)   — paginated, id DESC
//	GET  /admin/push-queues/:id  Show    (push.read)   — 404 not_found
//
// The push.create/push.read permission is enforced by the webpush service's
// Authorizer boundary BEFORE any Store access; this adapter bridges the actor's
// Casbin permission set (service/cmsadmin/permissions.Set) to that boundary, so
// a request without the permission never reads or writes a push_queue row. The
// adapter itself never touches the Store either: it only resolves the actor,
// validates the request shape and maps the service's sentinel errors.
//
// The create handler performs exactly one persistence write (one push_queue row
// with status=0) and no network call: the actual delivery is claimed later by
// push:dispatch-due and pushed by the dispatch slice.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitPushQueueRouter exposes the route group for
// mounting and tests.
package pushqueue

import (
	"context"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/webpush"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the push.* permission points (v11 routes.tsv
// 375-377: push.read / push.create). A role holding a point carries exactly
// these (path, method) policies; the super-admin Wildcard authorizes all of
// them via Set.Allows.
var (
	pushQueueActionCreate = permissions.Action{Path: "/admin/push-queues", Method: http.MethodPost}
	pushQueueActionList   = permissions.Action{Path: "/admin/push-queues", Method: http.MethodGet}
	pushQueueActionShow   = permissions.Action{Path: "/admin/push-queues/:id", Method: http.MethodGet}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9): page above it is validation_failed,
// which also prevents the (page-1)*per_page offset from overflowing.
const pageMax = 1000000000

// perPageMax is the v11 Pagination per_page upper bound (100).
const perPageMax = 100

// timeLayout is v11 date('Y-m-d H:i:s'), used to render created_at/updated_at.
const timeLayout = "2006-01-02 15:04:05"

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// PushQueueApi is the HTTP adapter for the /admin/push-queues route family.
type PushQueueApi struct {
	store webpush.Store
	actor ActorResolver
}

// NewPushQueueApi builds the adapter. store and actor are required: a nil
// actor forces default deny (403), and a nil store is a programming error
// surfaced as 500 on first use.
func NewPushQueueApi(store webpush.Store, actor ActorResolver) *PushQueueApi {
	return &PushQueueApi{store: store, actor: actor}
}

// InitPushQueueRouter mounts the /admin/push-queues route family
// (reference/raw/routes.tsv 375-377) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitPushQueueRouter(group *gin.RouterGroup, api *PushQueueApi) {
	group.POST("push-queues", api.Create)
	group.GET("push-queues", api.List)
	group.GET("push-queues/:id", api.Show)
}

// setAuthorizer adapts the actor's Casbin permission set to the webpush
// Authorizer boundary. Assert returns nil only when the set authorizes the
// requested push.* point (with wildcard expansion); every other case returns
// webpush.ErrForbidden, so the webpush service fails closed before Store
// access. A nil set denies everything.
type setAuthorizer struct {
	set *permissions.Set
}

func (a *setAuthorizer) Assert(_ context.Context, perm webpush.Permission) error {
	if a == nil || a.set == nil {
		return webpush.ErrForbidden
	}
	switch perm {
	case webpush.PermPushCreate:
		if a.set.Allows(pushQueueActionCreate) {
			return nil
		}
	case webpush.PermPushRead:
		// push.read gates both the list and the show endpoint; holding either
		// action authorizes the coarse read point (v11 AdminPermission checks a
		// single push.read string, and the catalog maps it to both routes).
		if a.set.Allows(pushQueueActionList) || a.set.Allows(pushQueueActionShow) {
			return nil
		}
	}
	return webpush.ErrForbidden
}

// queueView is the wire shape of a push_queue row (v11
// PushQueueService::formatRow). Times are v11 datetime strings.
type queueView struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	URL       string `json:"url"`
	Icon      string `json:"icon"`
	Sent      int64  `json:"sent"`
	Failed    int64  `json:"failed"`
	LastID    int64  `json:"last_id"`
	Status    int8   `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// toView projects a service Queue into the wire view.
func toView(q *webpush.Queue) queueView {
	if q == nil {
		return queueView{}
	}
	return queueView{
		ID:        q.ID,
		Title:     q.Title,
		Body:      q.Body,
		URL:       q.URL,
		Icon:      q.Icon,
		Sent:      q.Sent,
		Failed:    q.Failed,
		LastID:    q.LastID,
		Status:    int8(q.Status),
		CreatedAt: q.CreatedAt.Format(timeLayout),
		UpdatedAt: q.UpdatedAt.Format(timeLayout),
	}
}

// createPayload mirrors v11 PushQueueCreateValidate keys (title/body required,
// url/icon optional). Lengths are enforced in valid().
type createPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Icon  string `json:"icon"`
}

// valid enforces v11 PushQueueCreateValidate: title/body required and
// ≤255 chars (mb_strlen), url ≤512, icon ≤255.
func (p createPayload) valid() bool {
	if p.Title == "" || utf8.RuneCountInString(p.Title) > 255 {
		return false
	}
	if p.Body == "" || utf8.RuneCountInString(p.Body) > 255 {
		return false
	}
	if utf8.RuneCountInString(p.URL) > 512 {
		return false
	}
	if utf8.RuneCountInString(p.Icon) > 255 {
		return false
	}
	return true
}

// Create handles POST /admin/push-queues. Coarse point: push.create. A valid
// request persists exactly one push_queue row with status=0 (零网络) and
// returns the new id with HTTP 201 (v11 PushQueue::store).
func (a *PushQueueApi) Create(c *gin.Context) {
	set, ok := a.authorized(c, pushQueueActionCreate)
	if !ok {
		return
	}
	var in createPayload
	if err := c.ShouldBindJSON(&in); err != nil || !in.valid() {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	id, err := a.service(set).AdminCreate(c.Request.Context(), webpush.PushQueueCreateRequest{
		Title: in.Title,
		Body:  in.Body,
		URL:   in.URL,
		Icon:  in.Icon,
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: gin.H{"id": id}, Msg: "成功"})
}

// List handles GET /admin/push-queues: paginated (id DESC) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Coarse point: push.read.
func (a *PushQueueApi) List(c *gin.Context) {
	set, ok := a.authorized(c, pushQueueActionList)
	if !ok {
		return
	}
	page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}
	res, err := a.service(set).AdminList(c.Request.Context(), page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]queueView, 0, len(res.Items))
	for i := range res.Items {
		items = append(items, toView(&res.Items[i]))
	}
	totalPages := int64(0)
	if res.PerPage > 0 {
		totalPages = (res.Total + int64(res.PerPage) - 1) / int64(res.PerPage)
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

// Show handles GET /admin/push-queues/:id. Coarse point: push.read. Returns
// the full row view or 404 not_found (v11 PushQueue::show).
func (a *PushQueueApi) Show(c *gin.Context) {
	set, ok := a.authorized(c, pushQueueActionShow)
	if !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	q, err := a.service(set).AdminShow(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(q), c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the set,
// or writes the failure response (401 unauthorized / 403 forbidden) and
// returns ok=false. It runs before any validation and before any Store access.
func (a *PushQueueApi) authorized(c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return nil, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	return set, true
}

// service builds a webpush.PushQueueService over the shared store with a
// per-request authorizer derived from the resolved permission set, so the
// permission decision is made against the current actor before the Store is
// touched.
func (a *PushQueueApi) service(set *permissions.Set) *webpush.PushQueueService {
	return webpush.NewQueueService(a.store, &setAuthorizer{set: set})
}

// listQuery parses the whitelisted query keys page/per_page, mirroring v11
// PushQueue::index + Pagination: page in [1, pageMax], per_page in [1,100];
// anything else is validation_failed. Unknown keys are ignored (v11 does not
// reject them here).
func (a *PushQueueApi) listQuery(c *gin.Context) (page, perPage int, ok bool) {
	page, perPage = 1, 20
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

// pathID parses and validates the :id path parameter (positive integer).
func (a *PushQueueApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return int64(n), true
}

// writeServiceError maps the webpush sentinel errors to v11 machine codes and
// HTTP statuses (403 forbidden / 404 not_found / 500 internal_error).
func (a *PushQueueApi) writeServiceError(c *gin.Context, err error) {
	switch {
	case webpush.Code(err) == "forbidden":
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
	case webpush.Code(err) == "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "推送批次不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *PushQueueApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
