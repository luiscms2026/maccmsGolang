// Package task is the HTTP adapter for the D18 frontend task endpoints
// (v11 app/api/controller/Task.php:33,49; reference/raw/trace.tsv V35636 /
// V35673):
//
//	GET  /api/tasks          List (ListForUser, enabled tasks + current-period
//	                         progress)
//	POST /api/tasks/:id/claim Claim (the task_log.status 1→2 conditional update)
//
// The business rules all live in the already-implemented read-only service
// slice server/service/points/task: Service.ListForUser (list.go) returns every
// enabled task with the member's current-period progress, and Service.Claim
// (service.go) performs the guarded status transition plus the task_reward
// ledger record. This adapter only performs the v11 controller-level duties:
// resolve the authenticated member identity (bearerAuth, 401 for a guest),
// reject any query parameter on the list (v11 Task::index throws
// validation_failed 422 whenever `$query !== []`), validate the claim path id
// (positive integer, else the route does not match → 404), then map the
// service's sentinel errors to the v11 machine codes:
//
//	task_not_found         → 404
//	task_not_ready         → 422
//	task_action_duplicate  → 422
//	anything else          → 500 internal_error
//
// task_action_duplicate is produced only by the admin task CRUD
// (TaskService::create/update `uk_action` collision, out of scope here); the
// frontend list/claim paths never emit it, but the mapping is carried so the
// adapter's error table stays complete for the task domain.
//
// There is no client progress-report endpoint: progress is written
// server-side by TaskProgressService at the real business-action sites
// (comment/share/favorite/sign-in); the client can only query and claim
// (v11 Task.php:32 class note). InitRouter therefore mounts exactly two
// routes and nothing else.
//
// Every endpoint is bearerAuth (v11 route-level UserAuth middleware). The
// identity is resolved before any request parsing, so a guest is rejected 401
// without ever touching the service — the same ordering the v11 route
// middleware guarantees. The frontend envelope mirrors v11 ApiResponse:
//
//	success {"status":"ok","data":…,"trace_id":"…"}          (200)
//	failure {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration (this file exposes InitRouter for the integrator's
// mounting into the shared router), the member-auth UserResolver concrete
// wiring (member token store + three-state re-check, auth.Service.ResolveUser;
// member auth is a separate model from the admin JWT), and the production GORM
// adapters for task.Repository / task.ListStore / task.Ledger (the
// integration/w6/t20 slice already wires Repository + the ledger bridge; the
// ListStore GORM adapter is not yet landed). One recorded difference from v11:
// the Go service Task struct does not carry `icon` / `description` / `sort`
// (the admin-CRUD slice owns those columns), so the list items here emit only
// the fields the service exposes — id, name, type, action, points, target,
// progress, status — and omit icon/description until that slice lands.
package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"

	svctask "github.com/flipped-aurora/gin-vue-admin/server/service/points/task"
	"github.com/gin-gonic/gin"
)

// Service is the minimal slice of svctask.Service this adapter needs. A
// concrete *svctask.Service (built with New/NewWithList) satisfies it;
// exposing only these two methods keeps the adapter structurally unable to
// reach the progress-increment or persistence internals.
type Service interface {
	ListForUser(ctx context.Context, uid int64) ([]svctask.TaskWithProgress, error)
	Claim(ctx context.Context, userID, taskID int64) (*svctask.ClaimResult, error)
}

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver (member token store +
// three-state re-check, auth.Service.ResolveUser) is wired by the integrator;
// member auth is a separate model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// Api is the HTTP adapter for GET /api/tasks and POST /api/tasks/:id/claim. It
// holds the task service and the identity resolver; a nil resolver denies
// every request (401).
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401); a
// nil svc is a programming error and panics immediately — the endpoints are
// never usable without the service.
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("task: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the two frontend task endpoints onto the given router
// group. The caller owns the group prefix (normally /api) and any upstream
// middleware (the bearer token extraction + member resolution is the
// integrator's wiring); this adapter performs the resolution through its
// UserResolver, never by parsing the Authorization header itself. It
// deliberately registers no progress-report route (see the package doc).
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("tasks", api.List)
	group.POST("tasks/:id/claim", api.Claim)
}

// taskItem is the list wire shape for one enabled task + the member's
// current-period progress (v11 TaskService::listForUser return minus the
// icon/description columns the Go service Task struct does not carry — see the
// package doc).
type taskItem struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Type     int8   `json:"type"`
	Action   string `json:"action"`
	Points   int64  `json:"points"`
	Target   int64  `json:"target"`
	Progress int64  `json:"progress"`
	Status   int8   `json:"status"`
}

func taskItemFrom(it svctask.TaskWithProgress) taskItem {
	return taskItem{
		ID:       it.ID,
		Name:     it.Name,
		Type:     int8(it.Type),
		Action:   it.Action,
		Points:   it.Points,
		Target:   it.Target,
		Progress: it.Progress,
		Status:   int8(it.Status),
	}
}

// claimResponse is the claim response data (v11 TaskService::claim return):
// {task_id, points, already_claimed, balance_after?}. balance_after is omitted
// on the already-claimed branch (BalanceAfter is nil there), matching v11 which
// leaves it out of the idempotent result.
type claimResponse struct {
	TaskID         int64  `json:"task_id"`
	Points         int64  `json:"points"`
	AlreadyClaimed bool   `json:"already_claimed"`
	BalanceAfter   *int64 `json:"balance_after,omitempty"`
}

// List handles GET /api/tasks. It resolves the member (401 when a guest),
// rejects any query parameter (422 validation_failed, v11 Task::index), then
// delegates to Service.ListForUser and emits the enabled-task items.
func (a *Api) List(c *gin.Context) {
	uid, ok := a.resolveUser(c)
	if !ok {
		return
	}

	if len(c.Request.URL.Query()) != 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	items, err := a.svc.ListForUser(c.Request.Context(), uid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	out := make([]taskItem, 0, len(items))
	for _, it := range items {
		out = append(out, taskItemFrom(it))
	}
	a.writeOK(c, gin.H{"items": out})
}

// Claim handles POST /api/tasks/:id/claim. It resolves the member (401 when a
// guest), validates the path id (positive integer, else 404), then delegates to
// Service.Claim and maps the sentinel errors (task_not_found 404,
// task_not_ready 422).
func (a *Api) Claim(c *gin.Context) {
	uid, ok := a.resolveUser(c)
	if !ok {
		return
	}

	id, ok := a.parseTaskID(c)
	if !ok {
		return
	}

	result, err := a.svc.Claim(c.Request.Context(), uid, id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, claimResponse{
		TaskID:         result.TaskID,
		Points:         result.Points,
		AlreadyClaimed: result.AlreadyClaimed,
		BalanceAfter:   result.BalanceAfter,
	})
}

// parseTaskID reads and validates the :id path parameter. v11 routes the id as
// a positive integer (`pattern(['id' => '\d+'])`); a non-numeric or
// non-positive id does not match the route and surfaces as 404 not_found (the
// framework 404, distinct from the service's task_not_found 404 for a missing
// or disabled task).
func (a *Api) parseTaskID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		// v11 route-pattern mismatch: the id never reached the controller.
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	return id, true
}

// resolveUser resolves the member identity through the wired resolver. A nil
// resolver (or a resolver reporting !ok) is default deny.
func (a *Api) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	userID, ok := a.users.ResolveUser(c)
	if !ok || userID == 0 {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	return userID, true
}

// writeServiceError maps the task-service sentinel errors to v11 machine codes
// and HTTP statuses. task_not_found → 404, task_not_ready and
// task_action_duplicate → 422, and any other error (including
// ErrListUnavailable, a claim-only wiring) falls back to internal_error 500 —
// the underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := svctask.Code(err); code != "" {
		a.writeError(c, statusFor(code), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// statusFor maps a v11 task-domain machine code to its HTTP status (errors.tsv
// lines 124–126).
func statusFor(code string) int {
	switch code {
	case "task_not_found":
		return http.StatusNotFound
	case "task_not_ready", "task_action_duplicate":
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "not_found":
		return "请求的资源不存在"
	case "task_not_found":
		return "任务不存在"
	case "task_not_ready":
		return "任务尚未达标，暂时无法领取奖励"
	case "task_action_duplicate":
		return "任务动作标识已被占用"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}

// traceIDPattern matches a valid trace id: exactly 32 lowercase hex chars,
// mirroring v11 TraceId::PATTERN /\A[0-9a-f]{32}\z/.
var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id (16 random bytes) is generated, mirroring
// v11 TraceId::resolve/generate.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDPattern.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the frontend success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *Api) writeOK(c *gin.Context, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writeError emits the frontend failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed, so no internal
// detail can leak.
func (a *Api) writeError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}
