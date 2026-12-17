// Package aitask is the HTTP adapter for the D14 AI-content task board and the
// AI response-feedback admin list (v11 app/admin/controller/AiTask.php and
// AiFeedback.php, reference/raw/routes.tsv 511, 522-525). It maps the
// already-implemented service/ai/taskboard slices (BoardService +
// FeedbackService) onto the /admin/ai/tasks and /admin/ai-feedback route
// families:
//
//	GET    /admin/ai/tasks        List         ai_suggestion.read   — 四项统计 + 分页列表
//	GET    /admin/ai/tasks/:id    Show         ai_suggestion.read   — 单条（含 output）
//	DELETE /admin/ai/tasks        BatchDelete  ai_suggestion.review — 批量删除
//	DELETE /admin/ai/tasks/:id    Delete       ai_suggestion.review — 单条删除（不存在 404）
//	GET    /admin/ai-feedback     FeedbackList ai_feedback.read     — 反馈分页列表
//
// The coarse permission points ai_suggestion.read / ai_suggestion.review /
// ai_feedback.read are enforced here against the actor's Casbin permission set
// BEFORE any service call, mirroring v11 AdminPermission. The point name →
// (menu, actions) registration itself stays with the integrator
// (permissions.DefaultCatalog); this adapter only declares the canonical
// (path, method) actions the points must grant.
//
// The response envelope is the admin-side GVA envelope (code/data/msg, matching
// cmsadmin.ConfigApi and the cards/types slices); the v11 frontend-native
// status/error/message/trace_id envelope is applied by the integration wiring,
// not here (raw/gva.md 信封口径).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitAiTaskRouter exposes the route group for
// mounting and tests.
package aitask

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/taskboard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the ai_suggestion.* / ai_feedback.read points
// (v11 routes.tsv 511, 522-525: ai_suggestion.read / ai_suggestion.review /
// ai_feedback.read). A role holding a point carries exactly these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows. The
// integrator registers these same (path, method) pairs when seeding the points.
var (
	aiTasksListAction      = permissions.Action{Path: "/admin/ai/tasks", Method: http.MethodGet}
	aiTasksShowAction      = permissions.Action{Path: "/admin/ai/tasks/:id", Method: http.MethodGet}
	aiTasksDeleteAction    = permissions.Action{Path: "/admin/ai/tasks", Method: http.MethodDelete}
	aiTasksDeleteOneAction = permissions.Action{Path: "/admin/ai/tasks/:id", Method: http.MethodDelete}
	aiFeedbackListAction   = permissions.Action{Path: "/admin/ai-feedback", Method: http.MethodGet}
)

// v11 permission-point names (v11 route.php:1549, 1582-1588). Declared here so
// the integrator can register them in permissions.DefaultCatalog with exactly
// the actions above; the handler only ever checks the resolved action set.
const (
	// PointAISuggestionRead authorizes the read endpoints of the task board.
	PointAISuggestionRead = "ai_suggestion.read"
	// PointAISuggestionReview authorizes the delete endpoints of the task board.
	PointAISuggestionReview = "ai_suggestion.review"
	// PointAIFeedbackRead authorizes the admin feedback list.
	PointAIFeedbackRead = "ai_feedback.read"
)

// idsMax is the v11 AdminAiTaskIdsValidate ids length upper bound (100).
const idsMax = 100

// BoardService is the minimal slice of taskboard.BoardService this adapter
// needs (list / show / delete). A concrete *taskboard.BoardService satisfies
// it; defining the interface here keeps the adapter decoupled from the
// service's full surface and lets tests inject a spy for the error path.
type BoardService interface {
	List(ctx context.Context, status string, page int) (taskboard.BoardPage, error)
	Show(ctx context.Context, id int64) (*taskboard.TaskDetail, error)
	Delete(ctx context.Context, ids []int64) (taskboard.DeleteResult, error)
}

// FeedbackService is the minimal slice of taskboard.FeedbackService this
// adapter needs (admin list). A concrete *taskboard.FeedbackService satisfies
// it.
type FeedbackService interface {
	AdminList(ctx context.Context, q taskboard.FeedbackQuery) (taskboard.FeedbackPage, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// AiTaskApi is the HTTP adapter for the /admin/ai/tasks and /admin/ai-feedback
// route families.
type AiTaskApi struct {
	board    BoardService
	feedback FeedbackService
	actor    ActorResolver
}

// NewAiTaskApi builds the adapter. board and feedback are required; a nil actor
// forces default deny (403), and a nil board/feedback is a programming error
// surfaced as 500 on first use.
func NewAiTaskApi(board BoardService, feedback FeedbackService, actor ActorResolver) *AiTaskApi {
	return &AiTaskApi{board: board, feedback: feedback, actor: actor}
}

// InitAiTaskRouter mounts the /admin/ai/tasks and /admin/ai-feedback route
// families (reference/raw/routes.tsv 511, 522-525) onto the given router group.
// The caller owns the group prefix (/admin) and the JWT + permission middleware
// upstream.
func InitAiTaskRouter(group *gin.RouterGroup, api *AiTaskApi) {
	group.GET("ai/tasks", api.List)
	group.GET("ai/tasks/:id", api.Show)
	group.DELETE("ai/tasks", api.BatchDelete)
	group.DELETE("ai/tasks/:id", api.Delete)
	group.GET("ai-feedback", api.FeedbackList)
}

// List handles GET /admin/ai/tasks: the four counters over every scope row plus
// one page (id DESC, fixed 20 per page) with an optional three-state status
// filter. Coarse point: ai_suggestion.read. Only `status` and `page` query keys
// are accepted; an unknown key, a page below 1 or a non-integer page is 422
// validation_failed. An unknown status label is 422 via the service.
func (a *AiTaskApi) List(c *gin.Context) {
	if !a.authorized(c, aiTasksListAction) {
		return
	}
	status, page, ok := a.listQuery(c)
	if !ok {
		return
	}
	result, err := a.board.List(c.Request.Context(), status, page)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{
		"stats": result.Stats,
		"items": result.Items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    taskboard.PerPage,
			"total":       result.Total,
			"total_pages": totalPages(result.Total, taskboard.PerPage),
		},
	}, c)
}

// Show handles GET /admin/ai/tasks/:id: the single task (with JSON-decoded
// output), 404 when the id is absent or not an ai_content task. Coarse point:
// ai_suggestion.read.
func (a *AiTaskApi) Show(c *gin.Context) {
	if !a.authorized(c, aiTasksShowAction) {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	detail, err := a.board.Show(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(detail, c)
}

// BatchDelete handles DELETE /admin/ai/tasks: batch delete of {ids:[...]}. Ids
// that are not ai_content tasks are skipped and `deleted` reports the number
// actually removed (v11 AiTaskBoardService::delete). Coarse point:
// ai_suggestion.review. The body must carry a 1..100 list of positive integers,
// otherwise 422 validation_failed.
func (a *AiTaskApi) BatchDelete(c *gin.Context) {
	if !a.authorized(c, aiTasksDeleteAction) {
		return
	}
	ids, ok := a.deleteInput(c)
	if !ok {
		return
	}
	result, err := a.board.Delete(c.Request.Context(), ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(result, c)
}

// Delete handles DELETE /admin/ai/tasks/:id: delete one task, 404 when the id
// is absent or not an ai_content task (deleted == 0). Coarse point:
// ai_suggestion.review.
func (a *AiTaskApi) Delete(c *gin.Context) {
	if !a.authorized(c, aiTasksDeleteOneAction) {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	result, err := a.board.Delete(c.Request.Context(), []int64{id})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	if result.Deleted == 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	response.OkWithData(result, c)
}

// FeedbackList handles GET /admin/ai-feedback: the paginated admin feedback
// list (id DESC) with optional kind / rating / response_id filters. Coarse
// point: ai_feedback.read. Only page / per_page / kind / rating / response_id
// query keys are accepted; anything else is 422 validation_failed (v11
// adminList's array_diff_key gate).
func (a *AiTaskApi) FeedbackList(c *gin.Context) {
	if !a.authorized(c, aiFeedbackListAction) {
		return
	}
	q, ok := a.feedbackQuery(c)
	if !ok {
		return
	}
	result, err := a.feedback.AdminList(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{
		"items": result.Items,
		"pagination": gin.H{
			"page":        result.Page,
			"per_page":    result.PerPage,
			"total":       result.Total,
			"total_pages": totalPages(result.Total, result.PerPage),
		},
	}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *AiTaskApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// listQuery parses and validates the GET /admin/ai/tasks query string against
// v11 AdminAiTasksListValidate + the controller's array_diff_key gate: only
// `status` and `page` are accepted; page must be an integer >= 1 (default 1);
// status is passed through verbatim (the service rejects an unknown label, and
// an empty status means "no filter", mirroring v11).
func (a *AiTaskApi) listQuery(c *gin.Context) (status string, page int, ok bool) {
	page = 1
	params := c.Request.URL.Query()
	for k := range params {
		if k != "status" && k != "page" {
			a.invalid(c)
			return "", 0, false
		}
	}
	if v, present := params["page"]; present {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 {
			a.invalid(c)
			return "", 0, false
		}
		page = n
	}
	if v, present := params["status"]; present {
		status = v[0]
	}
	return status, page, true
}

// feedbackQuery parses the GET /admin/ai-feedback query string into a
// FeedbackQuery: only page / per_page / kind / rating / response_id are
// accepted. page/per_page are parsed as integers (a non-integer is 422); the
// service owns the range/value validation (page < 1, per_page < 1 or > 100,
// bad kind/rating/response_id → validation_failed).
func (a *AiTaskApi) feedbackQuery(c *gin.Context) (taskboard.FeedbackQuery, bool) {
	var q taskboard.FeedbackQuery
	params := c.Request.URL.Query()
	for k := range params {
		if k != "page" && k != "per_page" && k != "kind" && k != "rating" && k != "response_id" {
			a.invalid(c)
			return q, false
		}
	}
	if v, present := params["page"]; present {
		n, err := strconv.Atoi(v[0])
		if err != nil {
			a.invalid(c)
			return q, false
		}
		q.Page = &n
	}
	if v, present := params["per_page"]; present {
		n, err := strconv.Atoi(v[0])
		if err != nil {
			a.invalid(c)
			return q, false
		}
		q.PerPage = &n
	}
	if v, present := params["kind"]; present {
		s := v[0]
		q.Kind = &s
	}
	if v, present := params["rating"]; present {
		s := v[0]
		q.Rating = &s
	}
	if v, present := params["response_id"]; present {
		s := v[0]
		q.ResponseID = &s
	}
	return q, true
}

// deleteInput parses and validates the DELETE /admin/ai/tasks body {ids:[...]}
// against AdminAiTaskIdsValidate: ids required, a JSON list (not an object) of
// 1..100 strict positive integers within int64. Unknown body keys are ignored
// (v11 batchDestroy has no array_diff_key gate).
func (a *AiTaskApi) deleteInput(c *gin.Context) ([]int64, bool) {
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
	arr, ok := raw.([]any)
	if !ok || len(arr) < 1 || len(arr) > idsMax {
		a.invalid(c)
		return nil, false
	}
	ids := make([]int64, 0, len(arr))
	for _, e := range arr {
		n, ok := int64Field(e)
		if !ok || n < 1 {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

// idParam parses and validates the :id path parameter as a positive int64. v11
// declares the route with \d{1,20}, so a non-digit id never matches and
// surfaces as 404 not_found (matching the types adapter's idParam).
func (a *AiTaskApi) idParam(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return int64(n), true
}

// writeServiceError maps the taskboard service sentinel errors to the v11
// machine codes and HTTP statuses: validation_failed → 422, not_found → 404,
// anything else → 500 internal_error.
func (a *AiTaskApi) writeServiceError(c *gin.Context, err error) {
	switch taskboard.Code(err) {
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *AiTaskApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *AiTaskApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// totalPages computes the ceil(total/perPage) page count (v11 ApiResponse::paginated).
func totalPages(total, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return (total + perPage - 1) / perPage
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

// int64Field parses a JSON value as an exact integer (json.Number). ok=false
// when the value is not a JSON number or has a fractional part.
func int64Field(v any) (int64, bool) {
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
