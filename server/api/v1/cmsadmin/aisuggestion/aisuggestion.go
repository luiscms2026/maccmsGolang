// Package aisuggestion is the HTTP adapter for the D14 后台 AI 建议 slice
// (v11 app/admin/controller/AiSuggestion.php, reference/raw/routes.tsv
// 1559-1603). It maps the already-implemented service slices —
// service/ai/suggestion (enqueue/list/accept/reject/revoke/batch-accept) and
// service/ai/suggestiongen (generate/regenerate) — onto the
// /admin/ai/suggestions route family:
//
//	POST /admin/ai/suggestions                    Store        ai_suggestion.create — 按内容范围批量入队
//	GET  /admin/ai/suggestions                    Index        ai_suggestion.read   — 列表筛选 + 分页
//	POST /admin/ai/suggestions/generate           Generate     ai_suggestion.create — 批量生成（可自动挑选）
//	POST /admin/ai/suggestions/:id/regenerate     Regenerate   ai_suggestion.create — 重新生成失败的建议
//	POST /admin/ai/suggestions/batch-accept       BatchAccept  ai_suggestion.review — 批量采纳（二次确认）
//	POST /admin/ai/suggestions/:id/accept         Accept       ai_suggestion.review — 采纳单条
//	POST /admin/ai/suggestions/:id/reject         Reject       ai_suggestion.review — 驳回单条
//	POST /admin/ai/suggestions/:id/revoke         Revoke       ai_suggestion.review — 撤销已采纳
//
// The ai_suggestion.create/read/review permission points are enforced here
// BEFORE any service call, mirroring v11 AdminPermission: the adapter resolves
// the actor's Casbin permission set (service/cmsadmin/permissions.Set) and
// requires the specific (path, method) action for the endpoint. A nil actor
// denies everything (403 forbidden); a failed Resolve maps to 401
// unauthorized; a resolved set missing the action maps to 403 forbidden. The
// service slices carry no authorization boundary, so this adapter is the
// single gate. The permission-point catalog entries themselves
// (ai_suggestion.create → {POST /admin/ai/suggestions, ...}) are registered by
// the integrator (shared wiring, out of scope for this package).
//
// Sentinel-error mapping (v11 ErrorCode → HTTP status), shared between the
// suggestion and suggestiongen packages through suggestion.Code:
//
//	not_found                         → 404
//	validation_failed                 → 422
//	ai_content_disabled               → 403
//	ai_daily_quota_exceeded           → 429
//	ai_suggestion_not_pending         → 422
//	ai_suggestion_not_ready           → 422
//	ai_suggestion_not_accepted        → 422
//	ai_suggestion_not_failed          → 422
//	ai_suggestion_revoke_window_closed → 422
//	ai_suggestion_value_stale         → 409
//	ai_suggestion_batch_confirm_stale → 409
//
// Response envelope is the admin-side GVA envelope (code/data/msg): success via
// response.OkWithData (code=0), failure via writeError (code=7) with the v11
// machine code kept in data.error and the correct HTTP status, so machine code
// and human-readable text stay separate. The v11 frontend-native
// status/error/message/trace_id envelope is applied by the integration wiring,
// not here (raw/gva.md 信封口径).
//
// Scope honesty: the suggestion/suggestiongen service slices persist through
// Repository/Store interfaces (MemoryStore for tests); the production GORM
// adapters (FOR UPDATE locks, content-table + content_tag writes, deadlock
// retry, syncFromTask lazy backfill) are not wired yet (待联调). This adapter
// does not register routes into the global router (shared wiring stays with
// the integrator); InitAiSuggestionRouter exposes the route group for mounting
// and tests.
//
// Type-enum note: this adapter accepts all seven ai_suggestion types
// (tag/summary/seo_title/seo_description/title/body/type_id), matching the
// OpenAPI contract (AiSuggestionEnqueueRequest.type / AiSuggestionGenerateRequest
// .types) and the Go service's suggestion.IsKnownType. The v11 controller
// validate lists only five (title/body were added later by the 18C aicontent
// plugin and never backfilled into the validate); the OpenAPI contract is the
// authoritative Go target, so the full seven are accepted here.
package aisuggestion

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestion"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestiongen"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the ai_suggestion.* permission points
// (routes.tsv 1559-1603: ai_suggestion.create / ai_suggestion.read /
// ai_suggestion.review). A role holding a point carries exactly these
// (path, method) policies; the super-admin Wildcard authorizes all of them via
// Set.Allows. The integrator registers these same (path, method) pairs when
// seeding the ai_suggestion.* points.
var (
	actionStore       = permissions.Action{Path: "/admin/ai/suggestions", Method: http.MethodPost}
	actionIndex       = permissions.Action{Path: "/admin/ai/suggestions", Method: http.MethodGet}
	actionGenerate    = permissions.Action{Path: "/admin/ai/suggestions/generate", Method: http.MethodPost}
	actionRegenerate  = permissions.Action{Path: "/admin/ai/suggestions/:id/regenerate", Method: http.MethodPost}
	actionBatchAccept = permissions.Action{Path: "/admin/ai/suggestions/batch-accept", Method: http.MethodPost}
	actionAccept      = permissions.Action{Path: "/admin/ai/suggestions/:id/accept", Method: http.MethodPost}
	actionReject      = permissions.Action{Path: "/admin/ai/suggestions/:id/reject", Method: http.MethodPost}
	actionRevoke      = permissions.Action{Path: "/admin/ai/suggestions/:id/revoke", Method: http.MethodPost}
)

// suggestionTypes is the ai_suggestion.type enum (all seven values, matching
// the OpenAPI contract and suggestion.IsKnownType).
var suggestionTypes = []string{
	suggestion.TypeTag, suggestion.TypeSummary, suggestion.TypeSeoTitle,
	suggestion.TypeSeoDescription, suggestion.TypeTitle, suggestion.TypeBody,
	suggestion.TypeTypeID,
}

// statusLabels is the outward-facing list `status` filter enum (v11
// AdminAiSuggestionsListValidate), plus "all" which disables the filter.
var statusLabels = []string{"pending", "accepted", "rejected", "reverted", "all"}

// pageMax is the v11 Pagination::PAGE_MAX (1e9): page above it is
// validation_failed, which also prevents the (page-1)*per_page offset from
// overflowing.
const pageMax = 1000000000

// perPageMax is the v11 list per_page upper bound (100).
const perPageMax = 100

// confirmTokenLen is the exact confirm_token length (sha256 hex digest).
const confirmTokenLen = 64

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// SuggestionService is the minimal slice of suggestion.Service this adapter
// needs (enqueue/list/accept/reject/revoke/batch-accept). A concrete
// *suggestion.Service satisfies it.
type SuggestionService interface {
	Enqueue(ctx context.Context, mid int64, typ string, rids []int64) (suggestion.EnqueueResult, error)
	List(ctx context.Context, q suggestion.Query) (suggestion.Page, error)
	Accept(ctx context.Context, id int64, adminID *int64) (*suggestion.Suggestion, error)
	Reject(ctx context.Context, id int64, adminID *int64) (*suggestion.Suggestion, error)
	Revoke(ctx context.Context, id int64, adminID *int64) (*suggestion.Suggestion, error)
	BatchAccept(ctx context.Context, items []suggestion.BatchItem, expectedCount int, adminID *int64) (suggestion.BatchResult, error)
}

// GenerationService is the minimal slice of suggestiongen.Service this adapter
// needs (generate/regenerate). A concrete *suggestiongen.Service satisfies it.
type GenerationService interface {
	Generate(ctx context.Context, mid int64, rids []int64, types []string) (suggestiongen.GenerateResult, error)
	Regenerate(ctx context.Context, id int64) (*suggestion.Suggestion, error)
}

// Api is the HTTP adapter for the /admin/ai/suggestions route family.
type Api struct {
	svc   SuggestionService
	gen   GenerationService
	actor ActorResolver
}

// NewApi builds the adapter. actor may be nil to force default deny (403);
// nil svc/gen services are programming errors (the adapter is never usable
// without them) and will panic on first use.
func NewApi(svc SuggestionService, gen GenerationService, actor ActorResolver) *Api {
	return &Api{svc: svc, gen: gen, actor: actor}
}

// InitAiSuggestionRouter mounts the /admin/ai/suggestions route family
// (reference/raw/routes.tsv 1559-1603) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitAiSuggestionRouter(group *gin.RouterGroup, api *Api) {
	group.POST("ai/suggestions", api.Store)
	group.GET("ai/suggestions", api.Index)
	group.POST("ai/suggestions/generate", api.Generate)
	group.POST("ai/suggestions/batch-accept", api.BatchAccept)
	group.POST("ai/suggestions/:id/regenerate", api.Regenerate)
	group.POST("ai/suggestions/:id/accept", api.Accept)
	group.POST("ai/suggestions/:id/reject", api.Reject)
	group.POST("ai/suggestions/:id/revoke", api.Revoke)
}

// ——— wire views ———

// suggestionView is the wire shape of one ai_suggestion row (v11
// AiSuggestionService::formatRow). Pointer fields render as null when unset;
// status is the outward string label, and confirm_token is the sha256 state
// hash re-computed by the service on each format step.
type suggestionView struct {
	ID              int64    `json:"id"`
	Mid             int64    `json:"mid"`
	RID             int64    `json:"rid"`
	Type            string   `json:"type"`
	Status          string   `json:"status"`
	OriginalValue   string   `json:"original_value"`
	SuggestedValue  *string  `json:"suggested_value"`
	GenerationError *string  `json:"generation_error"`
	Confidence      *float64 `json:"confidence"`
	AITaskID        int64    `json:"ai_task_id"`
	PromptVersion   string   `json:"prompt_version"`
	Model           string   `json:"model"`
	ProcessedBy     *int64   `json:"processed_by"`
	ProcessedAt     *string  `json:"processed_at"`
	RevertedBy      *int64   `json:"reverted_by"`
	RevertedAt      *string  `json:"reverted_at"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
	ConfirmToken    string   `json:"confirm_token"`
}

// toSuggestionView projects a service Suggestion into the wire view.
func toSuggestionView(s *suggestion.Suggestion) suggestionView {
	if s == nil {
		return suggestionView{}
	}
	return suggestionView{
		ID:              s.ID,
		Mid:             s.Mid,
		RID:             s.RID,
		Type:            s.Type,
		Status:          s.Status.Label(),
		OriginalValue:   s.OriginalValue,
		SuggestedValue:  s.SuggestedValue,
		GenerationError: s.GenerationError,
		Confidence:      s.Confidence,
		AITaskID:        s.AITaskID,
		PromptVersion:   s.PromptVersion,
		Model:           s.Model,
		ProcessedBy:     s.ProcessedBy,
		ProcessedAt:     s.ProcessedAt,
		RevertedBy:      s.RevertedBy,
		RevertedAt:      s.RevertedAt,
		CreatedAt:       s.CreatedAt,
		UpdatedAt:       s.UpdatedAt,
		ConfirmToken:    s.ConfirmToken,
	}
}

// enqueueSkipView is one skipped rid in the store response (v11 enqueue()'s
// skipped[].{rid,reason}).
type enqueueSkipView struct {
	RID    int64  `json:"rid"`
	Reason string `json:"reason"`
}

// enqueueView is the store response shape (v11 enqueue() return:
// {enqueued, skipped}).
type enqueueView struct {
	Enqueued []int64           `json:"enqueued"`
	Skipped  []enqueueSkipView `json:"skipped"`
}

// generateSkipView is one skipped rid in the generate response (v11 generate()'s
// skipped[].{rid,type,reason}).
type generateSkipView struct {
	RID    int64  `json:"rid"`
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

// generateView is the generate response shape (v11 generate() return:
// {enqueued, skipped}).
type generateView struct {
	Enqueued []int64            `json:"enqueued"`
	Skipped  []generateSkipView `json:"skipped"`
}

// failedItemView is one per-row accept failure in the batch-accept response
// (v11 batchAccept() failed[].{id,error}).
type failedItemView struct {
	ID    int64  `json:"id"`
	Error string `json:"error"`
}

// batchAcceptView is the batch-accept response shape (v11 batchAccept() return:
// {accepted, failed}).
type batchAcceptView struct {
	Accepted []int64          `json:"accepted"`
	Failed   []failedItemView `json:"failed"`
}

// paginationView is the v11 ApiResponse::paginated pagination object.
type paginationView struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// ——— handlers ———

// Store handles POST /admin/ai/suggestions (v11 AiSuggestion::store): register
// one pending suggestion row per unique rid, queueing the AI job. Coarse point:
// ai_suggestion.create. The body is {mid, type, rids}; enqueue never touches the
// content table.
func (a *Api) Store(c *gin.Context) {
	if _, ok := a.authorized(c, actionStore); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	mid, typ, rids, ok := a.parseEnqueue(c, body)
	if !ok {
		return
	}
	res, err := a.svc.Enqueue(c.Request.Context(), mid, typ, rids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(enqueueView{
		Enqueued: res.Enqueued,
		Skipped:  toEnqueueSkips(res.Skipped),
	}, c)
}

// Index handles GET /admin/ai/suggestions (v11 AiSuggestion::index): filter and
// paginate (updated_at DESC, id DESC), each row carrying its confirm_token.
// Coarse point: ai_suggestion.read. Query keys are whitelisted to
// mid/rid/type/status/page/per_page (unknown key 422).
func (a *Api) Index(c *gin.Context) {
	if _, ok := a.authorized(c, actionIndex); !ok {
		return
	}
	q, page, perPage, ok := a.parseListQuery(c)
	if !ok {
		return
	}
	pageRes, err := a.svc.List(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]suggestionView, 0, len(pageRes.Items))
	for i := range pageRes.Items {
		items = append(items, toSuggestionView(&pageRes.Items[i]))
	}
	totalPages := 0
	if perPage > 0 {
		totalPages = (pageRes.Total + perPage - 1) / perPage
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": paginationView{
			Page:       page,
			PerPage:    perPage,
			Total:      pageRes.Total,
			TotalPages: totalPages,
		},
	}, c)
}

// Generate handles POST /admin/ai/suggestions/generate (v11 AiSuggestion::
// generate, issue #739): batch-generate across one or more types, auto-picking
// content rids when rids is omitted. Coarse point: ai_suggestion.create.
func (a *Api) Generate(c *gin.Context) {
	if _, ok := a.authorized(c, actionGenerate); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	mid, rids, types, ok := a.parseGenerate(c, body)
	if !ok {
		return
	}
	res, err := a.gen.Generate(c.Request.Context(), mid, rids, types)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(generateView{
		Enqueued: res.Enqueued,
		Skipped:  toGenerateSkips(res.Skipped),
	}, c)
}

// Regenerate handles POST /admin/ai/suggestions/:id/regenerate (v11
// AiSuggestion::regenerate): re-run a generation-failed pending suggestion,
// reusing the original row. Coarse point: ai_suggestion.create. A non-numeric
// id is 404 not_found.
func (a *Api) Regenerate(c *gin.Context) {
	if _, ok := a.authorized(c, actionRegenerate); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	row, err := a.gen.Regenerate(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toSuggestionView(row), c)
}

// BatchAccept handles POST /admin/ai/suggestions/batch-accept (v11
// AiSuggestion::batchAccept): two-phase confirmation — any confirm_token
// mismatch rejects the whole batch untouched (409
// ai_suggestion_batch_confirm_stale). Coarse point: ai_suggestion.review.
func (a *Api) BatchAccept(c *gin.Context) {
	adminID, ok := a.authorized(c, actionBatchAccept)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	items, expectedCount, ok := a.parseBatchAccept(c, body)
	if !ok {
		return
	}
	aid := int64(adminID)
	res, err := a.svc.BatchAccept(c.Request.Context(), items, expectedCount, &aid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(batchAcceptView{
		Accepted: res.Accepted,
		Failed:   toFailedItems(res.Failed),
	}, c)
}

// Accept handles POST /admin/ai/suggestions/:id/accept (v11 AiSuggestion::
// accept): apply the suggested value to the content column/tag and flip
// pending→accepted. Coarse point: ai_suggestion.review. A non-numeric id is
// 404 not_found.
func (a *Api) Accept(c *gin.Context) {
	adminID, ok := a.authorized(c, actionAccept)
	if !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	aid := int64(adminID)
	row, err := a.svc.Accept(c.Request.Context(), id, &aid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toSuggestionView(row), c)
}

// Reject handles POST /admin/ai/suggestions/:id/reject (v11 AiSuggestion::
// reject): dismiss the suggestion, content untouched, pending→rejected. Coarse
// point: ai_suggestion.review. A non-numeric id is 404 not_found.
func (a *Api) Reject(c *gin.Context) {
	adminID, ok := a.authorized(c, actionReject)
	if !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	aid := int64(adminID)
	row, err := a.svc.Reject(c.Request.Context(), id, &aid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toSuggestionView(row), c)
}

// Revoke handles POST /admin/ai/suggestions/:id/revoke (v11 AiSuggestion::
// revoke): roll an accepted suggestion back to its original value within the
// revoke window. Coarse point: ai_suggestion.review. Expired →
// 422 ai_suggestion_revoke_window_closed; a changed value →
// 409 ai_suggestion_value_stale. A non-numeric id is 404 not_found.
func (a *Api) Revoke(c *gin.Context) {
	adminID, ok := a.authorized(c, actionRevoke)
	if !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	aid := int64(adminID)
	row, err := a.svc.Revoke(c.Request.Context(), id, &aid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toSuggestionView(row), c)
}

// ——— permission gate ———

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the admin
// id, or writes the failure response (401 unauthorized / 403 forbidden) and
// returns ok=false. It runs before any validation and before any service call.
func (a *Api) authorized(c *gin.Context, action permissions.Action) (uint, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	return id, true
}

// ——— error mapping ———

// writeServiceError maps the suggestion/suggestiongen sentinel errors (both
// carry a *suggestion.Error code) to v11 machine codes and HTTP statuses, then
// emits the GVA code/data/msg envelope. Anything unrecognized (a persistence or
// wiring failure) is 500 internal_error.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch suggestion.Code(err) {
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "ai_content_disabled":
		a.writeError(c, http.StatusForbidden, "ai_content_disabled", "AI 内容功能未启用")
	case "ai_daily_quota_exceeded":
		a.writeError(c, http.StatusTooManyRequests, "ai_daily_quota_exceeded", "AI 每日调用额度已用完")
	case "ai_suggestion_not_pending":
		a.writeError(c, http.StatusUnprocessableEntity, "ai_suggestion_not_pending", "建议已非待确认状态")
	case "ai_suggestion_not_ready":
		a.writeError(c, http.StatusUnprocessableEntity, "ai_suggestion_not_ready", "建议尚未生成完成")
	case "ai_suggestion_not_accepted":
		a.writeError(c, http.StatusUnprocessableEntity, "ai_suggestion_not_accepted", "建议非已采纳状态")
	case "ai_suggestion_not_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "ai_suggestion_not_failed", "建议生成未失败")
	case "ai_suggestion_revoke_window_closed":
		a.writeError(c, http.StatusUnprocessableEntity, "ai_suggestion_revoke_window_closed", "撤销窗口已关闭")
	case "ai_suggestion_value_stale":
		a.writeError(c, http.StatusConflict, "ai_suggestion_value_stale", "内容值已被修改")
	case "ai_suggestion_batch_confirm_stale":
		a.writeError(c, http.StatusConflict, "ai_suggestion_batch_confirm_stale", "批量确认令牌已失效")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *Api) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors cmsadmin.ConfigApi
// and the sibling cmsadmin adapters).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// ——— request parsing ———

// decodeObject reads the JSON request body into a map with json.Number
// preservation (so integer ids keep exactness). A malformed body or a
// non-object body yields 422 validation_failed.
func (a *Api) decodeObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		a.invalid(c)
		return nil, false
	}
	if raw == nil {
		raw = map[string]any{}
	}
	return raw, true
}

// parseEnqueue validates the store body: {mid, type, rids}. mid is a known
// module id (1/2/12), type is one of the seven enum values, rids is a non-empty
// list of positive integers. Unknown top-level keys are ignored (v11 store has
// no array_diff_key gate).
func (a *Api) parseEnqueue(c *gin.Context, body map[string]any) (int64, string, []int64, bool) {
	raw, present := body["mid"]
	if !present {
		a.invalid(c)
		return 0, "", nil, false
	}
	mid, ok := midValue(raw)
	if !ok {
		a.invalid(c)
		return 0, "", nil, false
	}

	raw, present = body["type"]
	if !present {
		a.invalid(c)
		return 0, "", nil, false
	}
	typ, ok := stringField(raw)
	if !ok || !isSuggestionType(typ) {
		a.invalid(c)
		return 0, "", nil, false
	}

	raw, present = body["rids"]
	if !present {
		a.invalid(c)
		return 0, "", nil, false
	}
	rids, ok := posInt64List(raw)
	if !ok || len(rids) == 0 {
		a.invalid(c)
		return 0, "", nil, false
	}
	return mid, typ, rids, true
}

// parseGenerate validates the generate body: {mid, rids?, types?}. rids/types
// are optional; when present each must be a non-empty list (rids of positive
// integers, types of the seven enum values). mid is required. Unknown
// top-level keys are ignored (v11 generate has no array_diff_key gate).
func (a *Api) parseGenerate(c *gin.Context, body map[string]any) (int64, []int64, []string, bool) {
	raw, present := body["mid"]
	if !present {
		a.invalid(c)
		return 0, nil, nil, false
	}
	mid, ok := midValue(raw)
	if !ok {
		a.invalid(c)
		return 0, nil, nil, false
	}

	var rids []int64
	if raw, present := body["rids"]; present {
		parsed, ok := posInt64List(raw)
		if !ok || len(parsed) == 0 {
			a.invalid(c)
			return 0, nil, nil, false
		}
		rids = parsed
	}

	var types []string
	if raw, present := body["types"]; present {
		parsed, ok := stringList(raw)
		if !ok || len(parsed) == 0 {
			a.invalid(c)
			return 0, nil, nil, false
		}
		for _, t := range parsed {
			if !isSuggestionType(t) {
				a.invalid(c)
				return 0, nil, nil, false
			}
		}
		types = parsed
	}

	return mid, rids, types, true
}

// parseBatchAccept validates the batch-accept body: {items, expected_count}.
// items is a non-empty list of {id, confirm_token} objects (id ≥ 1,
// confirm_token exactly 64 hex chars); expected_count is a positive integer.
// The service re-validates expected_count == len(items) and unique ids.
func (a *Api) parseBatchAccept(c *gin.Context, body map[string]any) ([]suggestion.BatchItem, int, bool) {
	raw, present := body["items"]
	if !present {
		a.invalid(c)
		return nil, 0, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		a.invalid(c)
		return nil, 0, false
	}
	items := make([]suggestion.BatchItem, 0, len(arr))
	for _, e := range arr {
		item, ok := e.(map[string]any)
		if !ok {
			a.invalid(c)
			return nil, 0, false
		}
		rawID, present := item["id"]
		if !present {
			a.invalid(c)
			return nil, 0, false
		}
		id, ok := int64Value(rawID)
		if !ok || id < 1 {
			a.invalid(c)
			return nil, 0, false
		}
		rawToken, present := item["confirm_token"]
		if !present {
			a.invalid(c)
			return nil, 0, false
		}
		token, ok := stringField(rawToken)
		if !ok || len(token) != confirmTokenLen {
			a.invalid(c)
			return nil, 0, false
		}
		items = append(items, suggestion.BatchItem{ID: id, ConfirmToken: token})
	}

	raw, present = body["expected_count"]
	if !present {
		a.invalid(c)
		return nil, 0, false
	}
	expectedCount, ok := int64Value(raw)
	if !ok || expectedCount < 1 {
		a.invalid(c)
		return nil, 0, false
	}
	return items, int(expectedCount), true
}

// parseListQuery validates the GET /admin/ai/suggestions query string against
// AdminAiSuggestionsListValidate + the controller's array_diff_key unknown-key
// check. Unknown keys, bad enums, out-of-range page/per_page and non-positive
// rid are 422.
func (a *Api) parseListQuery(c *gin.Context) (suggestion.Query, int, int, bool) {
	var q suggestion.Query
	allowed := map[string]bool{
		"mid": true, "rid": true, "type": true, "status": true,
		"page": true, "per_page": true,
	}
	for k := range c.Request.URL.Query() {
		if !allowed[k] {
			a.invalid(c)
			return q, 0, 0, false
		}
	}

	if v, present := c.GetQuery("mid"); present && v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || !suggestion.IsKnownMid(n) {
			a.invalid(c)
			return q, 0, 0, false
		}
		q.Mid = &n
	}
	if v, present := c.GetQuery("rid"); present && v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			a.invalid(c)
			return q, 0, 0, false
		}
		q.RID = &n
	}
	if v, present := c.GetQuery("type"); present && v != "" {
		if !isSuggestionType(v) {
			a.invalid(c)
			return q, 0, 0, false
		}
		q.Type = &v
	}
	if v, present := c.GetQuery("status"); present && v != "" {
		if !isStatusLabel(v) {
			a.invalid(c)
			return q, 0, 0, false
		}
		q.Status = v
	}

	page, perPage := 1, 20
	if v, present := c.GetQuery("page"); present && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.invalid(c)
			return q, 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return q, 0, 0, false
		}
		perPage = n
	}

	q.Page = page
	q.PerPage = perPage
	return q, page, perPage, true
}

// idParam parses the :id path parameter as a positive int64. The v11 routes
// constrain :id to `\d+`, so a non-numeric / empty / zero / overflowing id never
// matches and surfaces as 404 not_found (not 422).
func (a *Api) idParam(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// ——— value helpers ———

// midValue parses a JSON value as a known ai_suggestion module id (1/2/12).
func midValue(v any) (int64, bool) {
	n, ok := int64Value(v)
	if !ok || !suggestion.IsKnownMid(n) {
		return 0, false
	}
	return n, true
}

// int64Value parses a JSON value as an exact integer (json.Number). ok=false
// when the value is not a JSON number or has a fractional part.
func int64Value(v any) (int64, bool) {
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

// posInt64List parses a JSON value as a non-empty list of positive integers
// (openapi items: {type: integer, minimum: 1}). A non-list or an illegal
// element yields ok=false.
func posInt64List(v any) ([]int64, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]int64, 0, len(arr))
	for _, e := range arr {
		n, ok := int64Value(e)
		if !ok || n < 1 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// stringList parses a JSON value as a list of strings.
func stringList(v any) ([]string, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		s, ok := stringField(e)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// stringField extracts a JSON string value.
func stringField(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// isSuggestionType reports whether s is one of the seven ai_suggestion types.
func isSuggestionType(s string) bool {
	for _, t := range suggestionTypes {
		if t == s {
			return true
		}
	}
	return false
}

// isStatusLabel reports whether s is a valid list status filter (or "all").
func isStatusLabel(s string) bool {
	for _, t := range statusLabels {
		if t == s {
			return true
		}
	}
	return false
}

// toEnqueueSkips projects the store skipped items, guaranteeing a non-nil slice
// so the wire view renders [] rather than null.
func toEnqueueSkips(in []suggestion.SkipItem) []enqueueSkipView {
	out := make([]enqueueSkipView, 0, len(in))
	for _, it := range in {
		out = append(out, enqueueSkipView{RID: it.RID, Reason: it.Reason})
	}
	return out
}

// toGenerateSkips projects the generate skipped items, guaranteeing a non-nil
// slice.
func toGenerateSkips(in []suggestiongen.GenerateSkipItem) []generateSkipView {
	out := make([]generateSkipView, 0, len(in))
	for _, it := range in {
		out = append(out, generateSkipView{RID: it.RID, Type: it.Type, Reason: it.Reason})
	}
	return out
}

// toFailedItems projects the batch-accept failed items, guaranteeing a non-nil
// slice.
func toFailedItems(in []suggestion.FailedItem) []failedItemView {
	out := make([]failedItemView, 0, len(in))
	for _, it := range in {
		out = append(out, failedItemView{ID: it.ID, Error: it.Error})
	}
	return out
}
