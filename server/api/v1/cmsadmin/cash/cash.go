// Package cash is the HTTP adapter for the D09 后台提现审核 slice (v11
// app/admin/controller/Cash.php, reference/raw/routes.tsv 640-644). It maps the
// already-implemented cash service (service/trade/cash) to the /admin/cash
// route family:
//
//	GET  /admin/cash               List          (cash.read)   — paginated, id DESC, filtered
//	DELETE /admin/cash             BatchDelete   (cash.delete) — {ids} or {all:true}
//	POST /admin/cash/approve       BatchApprove  (cash.manage) — {ids}
//	POST /admin/cash/:id/approve   Approve       (cash.manage) — 404 not_found / 422 cash_not_pending
//	POST /admin/cash/:id/reject    Reject        (cash.manage) — 404 not_found / 422 cash_not_pending
//
// Permission points follow v11 route.php:1150-1160,1459-1460 — cash.read for
// the list, cash.manage for the approve/reject transitions and cash.delete for
// the physical delete. Note the task card says "cash.approve": v11 has no such
// point, the three audit transitions all gate on cash.manage, and this adapter
// implements the v11 fact (the integrator registers the same points).
//
// The state machine (conditional update `WHERE status=0`, mutual exclusion of
// approve/reject/cancel, settleFrozen/unfreeze) lives entirely in the cash
// service; this adapter only resolves the actor, validates request shapes and
// maps the service's DTOs and sentinel errors to the GVA envelope. It never
// touches the store, the ledger or the config directly.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitCashRouter exposes the route group for
// mounting and tests.
package cash

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	cashsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cash"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the cash.* permission points (v11 route.php
// 1150-1160, 1459-1460). A role holding a point carries exactly these (path,
// method) policies; the super-admin Wildcard authorizes all of them via
// Set.Allows.
var (
	cashActionList         = permissions.Action{Path: "/admin/cash", Method: http.MethodGet}
	cashActionDelete       = permissions.Action{Path: "/admin/cash", Method: http.MethodDelete}
	cashActionApproveBatch = permissions.Action{Path: "/admin/cash/approve", Method: http.MethodPost}
	cashActionApprove      = permissions.Action{Path: "/admin/cash/:id/approve", Method: http.MethodPost}
	cashActionReject       = permissions.Action{Path: "/admin/cash/:id/reject", Method: http.MethodPost}
)

// perPageMax is v11 AdminCashListValidate per_page upper bound (100).
const perPageMax = 100

// maxIDs is v11 AdminCashIdsValidate / BatchDeleteTarget ids upper bound (1000).
const maxIDs = 1000

// keywordMax is v11 AdminCashListValidate keyword max length in characters.
const keywordMax = 50

// timeLayout is v11 date('Y-m-d H:i:s'), used to render audited_at/created_at.
const timeLayout = "2006-01-02 15:04:05"

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// CashService is the minimal slice of cashsvc.Service this adapter needs. A
// concrete *cashsvc.Service satisfies it; defining the interface here keeps the
// adapter decoupled from the service's full surface (apply/cancel/config are
// the member-facing paths and are not needed by the admin slice).
type CashService interface {
	List(ctx context.Context, f cashsvc.ListFilter, page, perPage int) ([]*cashsvc.CashView, int64, error)
	BatchApprove(ctx context.Context, ids []int64, adminID int64) (cashsvc.BatchResult, error)
	BatchDelete(ctx context.Context, ids []int64) (int64, error)
	Approve(ctx context.Context, id, adminID int64) (*cashsvc.CashView, error)
	Reject(ctx context.Context, id, adminID int64) (*cashsvc.CashView, error)
}

// UserNameResolver resolves member display names for a page of user ids, the Go
// equivalent of v11 AdminUserDisplay::attach(items, 'user_id', 'user_name')
// (nick_name preferred over name, empty for a missing member). The integrator
// wires it against the 08-domain member user table; a nil resolver yields empty
// names so the slice stays testable without the member dependency.
type UserNameResolver interface {
	ResolveNames(ctx context.Context, userIDs []int64) (map[int64]string, error)
}

// CashApi is the HTTP adapter for the /admin/cash route family.
type CashApi struct {
	svc   CashService
	actor ActorResolver
	names UserNameResolver
}

// NewCashApi builds the adapter. svc and actor are required: a nil actor forces
// default deny (403), and a nil service is a programming error surfaced as 500
// on first use. names may be nil to leave user_name empty (待联调 of the member
// display-name lookup).
func NewCashApi(svc CashService, actor ActorResolver, names UserNameResolver) *CashApi {
	return &CashApi{svc: svc, actor: actor, names: names}
}

// InitCashRouter mounts the /admin/cash route family (reference/raw/routes.tsv
// 640-644) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitCashRouter(group *gin.RouterGroup, api *CashApi) {
	group.GET("cash", api.List)
	group.DELETE("cash", api.Delete)
	group.POST("cash/approve", api.ApproveBatch)
	group.POST("cash/:id/approve", api.Approve)
	group.POST("cash/:id/reject", api.Reject)
}

// cashView is the wire shape of one cash row (v11 CashService::format with
// forAdmin=true: audited_by exposed). Times are v11 datetime strings; audited_at
// is null while the row is still pending.
type cashView struct {
	ID        int64   `json:"id"`
	UserID    int64   `json:"user_id"`
	Status    int8    `json:"status"`
	Points    int64   `json:"points"`
	Money     string  `json:"money"`
	BankName  string  `json:"bank_name"`
	BankNo    string  `json:"bank_no"`
	PayeeName string  `json:"payee_name"`
	AuditedAt *string `json:"audited_at"`
	CreatedAt string  `json:"created_at"`
	AuditedBy int64   `json:"audited_by"`
}

// cashListItem is the admin-list row: the cash view plus the attached user_name
// (v11 AdminUserDisplay::attach with 'user_id' -> 'user_name', always present,
// empty for a missing member).
type cashListItem struct {
	cashView
	UserName string `json:"user_name"`
}

// toView projects a service CashView into the wire view. Times follow v11
// date('Y-m-d H:i:s'); audited_by falls back to 0 (v11 `$row['audited_by'] ??
// 0`, though forAdmin views always carry it).
func toView(v *cashsvc.CashView) cashView {
	if v == nil {
		return cashView{}
	}
	var auditedAt *string
	if v.AuditedAt != nil {
		s := v.AuditedAt.Format(timeLayout)
		auditedAt = &s
	}
	var auditedBy int64
	if v.AuditedBy != nil {
		auditedBy = *v.AuditedBy
	}
	return cashView{
		ID:        v.ID,
		UserID:    v.UserID,
		Status:    int8(v.Status),
		Points:    v.Points,
		Money:     v.Money,
		BankName:  v.BankName,
		BankNo:    v.BankNo,
		PayeeName: v.PayeeName,
		AuditedAt: auditedAt,
		CreatedAt: v.CreatedAt.Format(timeLayout),
		AuditedBy: auditedBy,
	}
}

// List handles GET /admin/cash: paginated (id DESC) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated), filtered by status/user_id/keyword. Coarse point:
// cash.read.
func (a *CashApi) List(c *gin.Context) {
	if _, _, ok := a.authorized(c, cashActionList); !ok {
		return
	}
	f, page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}
	views, total, err := a.svc.List(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]cashListItem, 0, len(views))
	userIDs := make([]int64, 0, len(views))
	for _, v := range views {
		items = append(items, cashListItem{cashView: toView(v)})
		userIDs = append(userIDs, v.UserID)
	}
	names := map[int64]string{}
	if a.names != nil && len(userIDs) > 0 {
		names, err = a.names.ResolveNames(c.Request.Context(), userIDs)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
	}
	for i := range items {
		items[i].UserName = names[userIDs[i]]
	}

	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// Delete handles DELETE /admin/cash: physical delete of {ids} or {all:true}
// (v11 BatchDeleteTarget::parse). A still-pending row returns its frozen points
// (unfreeze inside the service); a row that already left status=0 is deleted
// without touching funds. Coarse point: cash.delete.
func (a *CashApi) Delete(c *gin.Context) {
	if _, _, ok := a.authorized(c, cashActionDelete); !ok {
		return
	}
	ids, all, ok := a.deleteTarget(c)
	if !ok {
		return
	}
	if all {
		var err error
		ids, err = a.allIDs(c.Request.Context())
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
	}
	deleted, err := a.svc.BatchDelete(c.Request.Context(), ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// ApproveBatch handles POST /admin/cash/approve: approve {ids} per-row (v11
// approveMany). Already-settled or missing ids land in skipped and are never
// re-settled. Coarse point: cash.manage.
func (a *CashApi) ApproveBatch(c *gin.Context) {
	id, _, ok := a.authorized(c, cashActionApproveBatch)
	if !ok {
		return
	}
	ids, ok := a.idsPayload(c)
	if !ok {
		return
	}
	res, err := a.svc.BatchApprove(c.Request.Context(), ids, int64(id))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	// v11 approveMany initializes both lists to []: an empty side must serialize
	// as an empty JSON array, never null (front-ends iterate the field).
	approved := res.Approved
	if approved == nil {
		approved = []int64{}
	}
	skipped := res.Skipped
	if skipped == nil {
		skipped = []int64{}
	}
	response.OkWithData(gin.H{"approved": approved, "skipped": skipped}, c)
}

// Approve handles POST /admin/cash/:id/approve: approve one withdrawal. A
// missing id is 404 not_found, a non-pending row 422 cash_not_pending (the
// conditional update gates on status=0, so a row is never settled twice).
// Coarse point: cash.manage.
func (a *CashApi) Approve(c *gin.Context) {
	id, _, ok := a.authorized(c, cashActionApprove)
	if !ok {
		return
	}
	target, ok := a.pathID(c)
	if !ok {
		return
	}
	v, err := a.svc.Approve(c.Request.Context(), target, int64(id))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(v), c)
}

// Reject handles POST /admin/cash/:id/reject: reject one withdrawal (returns
// the frozen points, no ledger row). Status mapping mirrors Approve. Coarse
// point: cash.manage.
func (a *CashApi) Reject(c *gin.Context) {
	id, _, ok := a.authorized(c, cashActionReject)
	if !ok {
		return
	}
	target, ok := a.pathID(c)
	if !ok {
		return
	}
	v, err := a.svc.Reject(c.Request.Context(), target, int64(id))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(v), c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the actor
// id and set, or writes the failure response (401 unauthorized / 403 forbidden)
// and returns ok=false. It runs before any validation and before any service
// access.
func (a *CashApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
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

// listQuery parses the whitelisted query keys status/user_id/keyword/page/
// per_page, mirroring v11 AdminCashListValidate + the controller's
// array_diff_key guard. Any unknown key, or a present-but-invalid value, is
// 422 validation_failed (v11 rejects unknown keys explicitly, unlike the
// push-queue slice).
func (a *CashApi) listQuery(c *gin.Context) (f cashsvc.ListFilter, page, perPage int, ok bool) {
	page, perPage = 1, 20
	for key := range c.Request.URL.Query() {
		switch key {
		case "status", "user_id", "keyword", "page", "per_page":
		default:
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
	}
	if v, present := c.GetQuery("status"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 3 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		st := cashsvc.Status(n)
		f.Status = &st
	}
	if v, present := c.GetQuery("user_id"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		uid := int64(n)
		f.UserID = &uid
	}
	if v, present := c.GetQuery("keyword"); present {
		if utf8.RuneCountInString(v) > keywordMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.Keyword = v
	}
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		perPage = n
	}
	return f, page, perPage, true
}

// deleteTarget parses the DELETE body, mirroring v11 BatchDeleteTarget::parse:
// exactly one of {ids} / {all:true}, no unknown keys, ids 1-1000 strict
// positive ints (a JSON list, not an object), all must be true. It returns
// (ids, all, ok).
func (a *CashApi) deleteTarget(c *gin.Context) (ids []int64, all, ok bool) {
	var raw map[string]json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false, false
	}
	for key := range raw {
		if key != "ids" && key != "all" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false, false
		}
	}
	_, hasIDs := raw["ids"]
	_, hasAll := raw["all"]
	if hasIDs == hasAll { // both or neither
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false, false
	}
	if hasAll {
		var v bool
		if err := json.Unmarshal(raw["all"], &v); err != nil || !v {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false, false
		}
		return nil, true, true
	}
	parsed, ok := a.parseIDList(raw["ids"])
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false, false
	}
	return parsed, false, true
}

// idsPayload parses the approveBatch body {ids}, mirroring v11
// AdminCashIdsValidate: ids required, 1-1000 strict positive ints, a JSON list,
// no unknown keys. Returns the raw (non-deduplicated) list — the service
// collapses duplicates.
func (a *CashApi) idsPayload(c *gin.Context) ([]int64, bool) {
	var raw map[string]json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	for key := range raw {
		if key != "ids" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false
		}
	}
	idsRaw, present := raw["ids"]
	if !present {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	ids, ok := a.parseIDList(idsRaw)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return ids, true
}

// parseIDList validates a JSON array of strict positive ints (v11 is_list +
// strict_pos_int, 1-1000 items) and returns the ids in input order with
// duplicates collapsed (matching BatchDeleteTarget::parse's array_unique).
func (a *CashApi) parseIDList(raw json.RawMessage) ([]int64, bool) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, false
	}
	if len(list) == 0 || len(list) > maxIDs {
		return nil, false
	}
	ids := make([]int64, 0, len(list))
	seen := make(map[int64]struct{}, len(list))
	for _, item := range list {
		var n int64
		if err := json.Unmarshal(item, &n); err != nil || n < 1 {
			return nil, false
		}
		if _, dup := seen[n]; dup {
			continue
		}
		seen[n] = struct{}{}
		ids = append(ids, n)
	}
	return ids, true
}

// allIDs enumerates every cash id via paginated List (v11 adminDelete(null)
// fetch-once semantics; the Go service exposes BatchDelete over explicit ids, so
// this enumerates and then deletes in one call). New rows written after the
// last page fetch are not included, matching v11's fetch-then-delete race.
func (a *CashApi) allIDs(ctx context.Context) ([]int64, error) {
	var all []int64
	for page := 1; ; page++ {
		views, total, err := a.svc.List(ctx, cashsvc.ListFilter{}, page, perPageMax)
		if err != nil {
			return nil, err
		}
		for _, v := range views {
			all = append(all, v.ID)
		}
		if len(views) == 0 || int64(len(all)) >= total {
			return all, nil
		}
	}
}

// pathID parses and validates the :id path parameter. v11 declares the route
// with pattern \d+, so id=0 matches and reaches the service (which then maps a
// missing row to 404 not_found); a non-digit id does not match the route at all
// and is also 404.
func (a *CashApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "提现记录不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "提现记录不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "提现记录不存在")
		return 0, false
	}
	return n, true
}

// writeServiceError maps the cash service sentinel errors to v11 machine codes
// and HTTP statuses via the service's own Code/HTTPStatus (not_found -> 404,
// cash_not_pending -> 422). Ledger errors from settleFrozen/unfreeze carry no
// code here (they are the 18-domain's to map) and fall through to 500.
func (a *CashApi) writeServiceError(c *gin.Context, err error) {
	if status := cashsvc.HTTPStatus(err); status != 0 {
		a.writeError(c, status, cashsvc.Code(err), errMessage(cashsvc.Code(err)))
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
}

// errMessage maps a v11 machine code to the human-readable text kept in the GVA
// envelope's Msg field.
func errMessage(code string) string {
	switch code {
	case "not_found":
		return "提现记录不存在"
	case "cash_not_pending":
		return "提现申请已处理"
	case "cash_disabled":
		return "提现功能未开启"
	case "cash_amount_below_min":
		return "低于最低提现额"
	default:
		return "内部错误"
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *CashApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
