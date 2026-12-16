// Package audit is the HTTP adapter for the D15「管理审计」read-only slice:
// GET /admin/audits (list) and GET /admin/audits/:id (detail), permission
// point `audit.read` (v11 app/admin/controller/Audit.php,
// reference/raw/trace.tsv V45396/V45474). It wires the already-delivered
// service/ops/audit AdminAuditService (Service.List / Service.Show) to gin:
// each handler resolves the actor, enforces the audit.read permission point
// BEFORE any service call, validates the query shape and maps the service's
// Entry onto the v11 admin DTO.
//
//	GET /admin/audits      audit.read — filtered, paginated list (id DESC)
//	GET /admin/audits/:id  audit.read — one audit row, 404 not_found
//
// There are deliberately no update/delete endpoints (取舍 1: the audit is
// append-only; the only cleanup is the out-of-scope audit:prune command). The
// list accepts exactly the query keys the Go admin_audit schema supports
// (admin_id/action/success/target_resource/keyword/from/to/page/per_page);
// the v11 `method`/`uri` filters are not represented here because the Go
// schema (matching v11 migration 20260921000101) does not carry the later
// issue-#732 method/uri/http_code columns.
//
// The response envelope is the admin-side GVA envelope (code/data/msg, matching
// cmsadmin.ConfigApi and cmsadmin.CardsApi); the v11 frontend-native
// status/error/message/trace_id envelope is applied by the integration wiring,
// not here. Route registration is left to the integrator; InitAuditRouter
// exposes the route group for mounting and tests.
package audit

import (
	"context"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	auditsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/audit"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the audit.read permission point (v11
// app/admin/route/route.php:1637-1640). A role holding audit.read carries
// exactly these (path, method) policies; the super-admin Wildcard authorizes
// both via Set.Allows. The integrator registers these same (path, method)
// pairs when seeding the audit.read point.
var (
	auditListAction = permissions.Action{Path: "/admin/audits", Method: http.MethodGet}
	auditShowAction = permissions.Action{Path: "/admin/audits/:id", Method: http.MethodGet}
)

// perPageMax is the v11 AdminAuditsListValidate per_page upper bound (100).
const perPageMax = 100

// v11 AdminAuditsListValidate length bounds (mb_strlen → runes).
const (
	actionMax         = 100
	targetResourceMax = 60
	keywordMax        = 100
)

// dateFilterLayouts are the accepted from/to literal formats. The filter is a
// lexicographic comparison against admin_audit.created_at ("2006-01-02
// 15:04:05"), so both the bare calendar day and the full datetime are valid;
// anything else is 422 validation_failed (v11 `from`/`to` date rule).
var dateFilterLayouts = []string{"2006-01-02", "2006-01-02 15:04:05"}

// AdminAuditService is the minimal slice of the delivered
// service/ops/audit AdminAuditService this adapter needs. A concrete
// *auditsvc.Service satisfies it; defining the interface here keeps the
// adapter decoupled and lets tests inject a spy for the error path.
type AdminAuditService interface {
	List(ctx context.Context, f auditsvc.ListFilter, page, perPage int) (auditsvc.ListResult, error)
	Show(ctx context.Context, id int64) (auditsvc.Entry, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// AuditApi is the HTTP adapter for the /admin/audits route family.
type AuditApi struct {
	svc   AdminAuditService
	actor ActorResolver
}

// NewAuditApi builds the adapter. svc and actor are required: a nil actor
// forces default deny (403), and a nil svc is a programming error surfaced as
// 500 on first use.
func NewAuditApi(svc AdminAuditService, actor ActorResolver) *AuditApi {
	return &AuditApi{svc: svc, actor: actor}
}

// InitAuditRouter mounts the /admin/audits route family (reference/raw/
// routes.tsv) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitAuditRouter(group *gin.RouterGroup, api *AuditApi) {
	group.GET("audits", api.List)
	group.GET("audits/:id", api.Show)
}

// auditDTO is the wire shape of one audit row (v11
// AdminAuditService::formatRow). It deliberately carries no method/uri/
// http_code keys — the Go schema has no such columns. request_summary is the
// decoded (and decrypted when needed) value, null when the stored ciphertext
// no longer decrypts (secret rotated); success is a bool.
type auditDTO struct {
	ID                      uint64  `json:"id"`
	AdminID                 uint64  `json:"admin_id"`
	AdminUsername           string  `json:"admin_username"`
	Action                  string  `json:"action"`
	TargetMID               *int64  `json:"target_mid"`
	TargetRID               *int64  `json:"target_rid"`
	TargetResource          *string `json:"target_resource"`
	TargetID                *int64  `json:"target_id"`
	RequestSummary          any     `json:"request_summary"`
	RequestSummaryEncrypted bool    `json:"request_summary_encrypted"`
	Success                 bool    `json:"success"`
	ErrorCode               *string `json:"error_code"`
	IPTruncated             string  `json:"ip_truncated"`
	UACategory              string  `json:"ua_category"`
	CreatedAt               string  `json:"created_at"`
}

// toDTO projects a service Entry into the wire view.
func toDTO(e auditsvc.Entry) auditDTO {
	return auditDTO{
		ID:                      e.ID,
		AdminID:                 e.AdminID,
		AdminUsername:           e.AdminUsername,
		Action:                  e.Action,
		TargetMID:               e.TargetMID,
		TargetRID:               e.TargetRID,
		TargetResource:          e.TargetResource,
		TargetID:                e.TargetID,
		RequestSummary:          e.RequestSummary,
		RequestSummaryEncrypted: e.RequestSummaryEncrypted,
		Success:                 e.Success,
		ErrorCode:               e.ErrorCode,
		IPTruncated:             e.IPTruncated,
		UACategory:              e.UACategory,
		CreatedAt:               e.CreatedAt,
	}
}

// List handles GET /admin/audits: filtered, paginated (id DESC) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Coarse point: audit.read.
func (a *AuditApi) List(c *gin.Context) {
	if _, ok := a.authorized(c, auditListAction); !ok {
		return
	}
	f, page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}
	res, err := a.svc.List(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items := make([]auditDTO, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, toDTO(it))
	}
	a.writePaginated(c, items, page, perPage, res.Total)
}

// Show handles GET /admin/audits/:id. Coarse point: audit.read. A missing id
// returns 404 not_found (the v11 route constrains :id to \d+, so a non-numeric
// id never matches and surfaces as 404, not 422).
func (a *AuditApi) Show(c *gin.Context) {
	if _, ok := a.authorized(c, auditShowAction); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	entry, err := a.svc.Show(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDTO(entry), c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the set,
// or writes the failure response (401 unauthorized / 403 forbidden) and
// returns ok=false. It runs before any validation and before any service call.
func (a *AuditApi) authorized(c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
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

// listQuery parses and validates the GET /admin/audits query string against
// AdminAuditsListValidate + the controller's array_diff_key unknown-key check,
// and builds the auditsvc.ListFilter. Unknown keys 422; admin_id must be a
// non-negative integer (lower bound 0, not 1 — audit:prune writes the system
// row with admin_id=0, P1-4-3); success ∈ {0,1}; action ≤ 100 runes,
// target_resource ≤ 60 runes, keyword ≤ 100 runes; from/to are dates; page ≥ 1,
// per_page ∈ [1,100].
func (a *AuditApi) listQuery(c *gin.Context) (auditsvc.ListFilter, int, int, bool) {
	var f auditsvc.ListFilter
	if !a.onlyQueryKeys(c, "admin_id", "action", "success", "target_resource", "keyword", "from", "to", "page", "per_page") {
		return f, 0, 0, false
	}

	if v, present := c.GetQuery("admin_id"); present {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.AdminID = &n
	}
	if v, present := c.GetQuery("action"); present {
		if utf8.RuneCountInString(v) > actionMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.Action = &v
	}
	if v, present := c.GetQuery("success"); present {
		n, err := strconv.Atoi(v)
		if err != nil || (n != 0 && n != 1) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		b := n == 1
		f.Success = &b
	}
	if v, present := c.GetQuery("target_resource"); present {
		if utf8.RuneCountInString(v) > targetResourceMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.TargetResource = &v
	}
	if v, present := c.GetQuery("keyword"); present {
		if utf8.RuneCountInString(v) > keywordMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.Keyword = &v
	}
	if v, present := c.GetQuery("from"); present {
		if v != "" && !validDateFilter(v) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.From = &v
	}
	if v, present := c.GetQuery("to"); present {
		if v != "" && !validDateFilter(v) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.To = &v
	}

	page, perPage, ok := a.pageParams(c)
	if !ok {
		return f, 0, 0, false
	}
	return f, page, perPage, true
}

// validDateFilter reports whether s is a valid from/to literal: a bare calendar
// day or a full datetime (v11 `from`/`to` date rule over the Y-m-d H:i:s
// created_at column).
func validDateFilter(s string) bool {
	for _, layout := range dateFilterLayouts {
		if _, err := time.Parse(layout, s); err == nil {
			return true
		}
	}
	return false
}

// onlyQueryKeys rejects any query parameter outside the allowed set (v11
// array_diff_key → 422 validation_failed). It returns false after writing the
// failure response.
func (a *AuditApi) onlyQueryKeys(c *gin.Context, allowed ...string) bool {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, k := range allowed {
		allowedSet[k] = struct{}{}
	}
	for k := range c.Request.URL.Query() {
		if _, ok := allowedSet[k]; !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return false
		}
	}
	return true
}

// pageParams parses the optional page/per_page query params (defaults 1/20),
// mirroring v11 AdminAuditsListValidate bounds: page ≥ 1, per_page ∈ [1,100];
// anything else is 422 validation_failed.
func (a *AuditApi) pageParams(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// idParam parses the :id path parameter. The v11 route constrains :id to \d+,
// so a non-numeric / empty / overflowing id never matches a route and is
// surfaced as 404 not_found (not 422).
func (a *AuditApi) idParam(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} in the GVA success
// envelope.
func (a *AuditApi) writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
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

// writeServiceError maps the audit service's sentinel errors to v11 machine
// codes and HTTP statuses via auditsvc.Code, then emits the GVA code/data/msg
// envelope.
func (a *AuditApi) writeServiceError(c *gin.Context, err error) {
	switch auditsvc.Code(err) {
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.CardsApi).
func (a *AuditApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
