// Package auditrules is the HTTP adapter for the D02 影片自动审核规则 admin
// slice (v11 app/admin/controller/VodAuditRule.php + AuditHit.php,
// reference/raw/routes.tsv 99-104, trace.tsv V13021-V13249). It maps the
// already-implemented service slice server/service/vod/auditrule (rule CRUD +
// vod_audit_rule_hit reads, all GORM-native) onto the /admin/vod-audit-rules
// and /admin/audit-hits route families:
//
//	GET    /admin/vod-audit-rules          vod_audit_rule.read   — 规则分页列表 (V13021)
//	POST   /admin/vod-audit-rules          vod_audit_rule.create — 新建规则 (V13076)
//	PUT    /admin/vod-audit-rules/:id      vod_audit_rule.update — 更新规则 (V13124)
//	DELETE /admin/vod-audit-rules/:id      vod_audit_rule.delete — 删除规则 (V13166)
//	GET    /admin/vod-audit-rules/:id/hits vod_audit_rule.read   — 单规则命中次数+样本 (V13196)
//	GET    /admin/audit-hits               vod_audit_rule.read   — 跨规则命中分页列表 (V13249)
//
// The business rules (unknown-key/null-value rejection, text length and
// FormatCharGuard, the strict type ∈ {title_keyword,pic_empty,pic_invalid} and
// action/status enum bounds, sort range, the sort ASC/id DESC list ordering,
// the 404 on a missing rule, and the vod_audit_rule_hit read semantics) all
// live in server/service/vod/auditrule. This adapter only resolves the actor,
// validates the request shape (query-key whitelist, strict integers, string
// types) and maps the service's sentinel errors — exactly the v11 controller
// division of labour.
//
// Authorization is coarse-grained: the concrete (path, method) Casbin action of
// each endpoint is checked against the actor's permission set BEFORE any
// validation or service access (v11 AdminPermission per concrete route). The
// permission-point registration (vod_audit_rule.read/create/update/delete) in
// the D01 catalog is left to the integrator — this adapter only checks the
// concrete actions, like the sibling cmsadmin adapters.
//
// The response envelope is the admin-side GVA envelope (code/data/msg): success
// is code=0 via response.OkWithData, failure keeps the v11 machine code in
// data.error with a correct HTTP status. The v11 ApiResponse envelope
// (status/data/trace_id) belongs to the frontend /api/* adapters, not here.
//
// Known gaps (mirroring the service slice, not re-implemented here): the v11
// 300s enabled-rules cache and its cache-domain bump are an integrator concern
// (the service exposes the WithOnChange seam); the hit write path (record →
// buffer → flush) is driven by the vod save path and the 16-domain flusher, not
// by these read endpoints. This file does not register routes into the global
// router (shared wiring stays with the integrator); InitAuditRulesRouter
// exposes the route group for mounting and tests.
package auditrules

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/auditrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"github.com/gin-gonic/gin"
)

// Pagination and query bounds mirroring v11 app/common/validate/Pagination.php
// (page ∈ [1, 1e9], per_page ∈ [1, 100], defaults 1/20) and
// VodAuditRuleListValidate (wd ≤ 100 characters).
const (
	pageMin        = 1
	pageMax        = 1000000000
	perPageMin     = 1
	perPageMax     = 100
	defaultPage    = 1
	defaultPerPage = 20
	wdMaxRunes     = 100
	limitMin       = 1
	limitMax       = 100
)

// timeLayout is v11 date('Y-m-d H:i:s'), used to render updated_at/created_at.
const timeLayout = "2006-01-02 15:04:05"

// Canonical Casbin actions for the vod_audit_rule.* permission points (v11
// app/admin/route/route.php:276-289). A role holding a point carries exactly
// these (path, method) policies; the super-admin Wildcard authorizes all of
// them via Set.Allows. The :id routes are declared with pattern \d+ in v11, so
// the matching policy path uses the :id placeholder (keyMatch2).
var (
	ruleListAction   = permissions.Action{Path: "/admin/vod-audit-rules", Method: http.MethodGet}
	ruleCreateAction = permissions.Action{Path: "/admin/vod-audit-rules", Method: http.MethodPost}
	ruleUpdateAction = permissions.Action{Path: "/admin/vod-audit-rules/:id", Method: http.MethodPut}
	ruleDeleteAction = permissions.Action{Path: "/admin/vod-audit-rules/:id", Method: http.MethodDelete}
	ruleHitsAction   = permissions.Action{Path: "/admin/vod-audit-rules/:id/hits", Method: http.MethodGet}
	hitListAction    = permissions.Action{Path: "/admin/audit-hits", Method: http.MethodGet}
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Service is the minimal rule-CRUD slice of auditrule.Service this adapter
// needs. A concrete *auditrule.Service satisfies it.
type Service interface {
	List(ctx context.Context, page, perPage int, f auditrule.ListFilter) (auditrule.RulePage, error)
	Create(ctx context.Context, in auditrule.Input) (*auditrule.Rule, error)
	Update(ctx context.Context, id uint32, in auditrule.Input) (*auditrule.Rule, error)
	Delete(ctx context.Context, id uint32) error
}

// HitService is the minimal read slice of auditrule.HitService this adapter
// needs (the record/flush write path is driven by the vod save path and the
// 16-domain flusher, not by these endpoints). A concrete *auditrule.HitService
// satisfies it.
type HitService interface {
	HitsForRule(ctx context.Context, ruleID uint32, limit *int) (auditrule.RuleHits, error)
	ListHits(ctx context.Context, page, perPage int, ruleID *uint32) (auditrule.HitPage, error)
}

// Api is the HTTP adapter for the /admin/vod-audit-rules + /admin/audit-hits
// route families.
type Api struct {
	svc   Service
	hits  HitService
	actor ActorResolver
}

// NewApi builds the adapter. svc/hits/actor are required: a nil actor forces
// default deny (403), and a nil svc/hits is a programming error surfaced as a
// 500 on first use (the adapter is never silently wrong).
func NewApi(svc Service, hits HitService, actor ActorResolver) *Api {
	return &Api{svc: svc, hits: hits, actor: actor}
}

// InitAuditRulesRouter mounts the /admin/vod-audit-rules + /admin/audit-hits
// route families onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitAuditRulesRouter(group *gin.RouterGroup, api *Api) {
	group.GET("vod-audit-rules", api.ListRules)
	group.POST("vod-audit-rules", api.CreateRule)
	group.PUT("vod-audit-rules/:id", api.UpdateRule)
	group.DELETE("vod-audit-rules/:id", api.DeleteRule)
	group.GET("vod-audit-rules/:id/hits", api.RuleHits)
	group.GET("audit-hits", api.ListHits)
}

// ruleDTO is the wire shape of one rule row (v11 VodAuditRuleService::format —
// no created_at on the wire).
type ruleDTO struct {
	ID        uint32  `json:"id"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	Pattern   string  `json:"pattern"`
	Action    uint8   `json:"action"`
	Remark    string  `json:"remark"`
	Status    uint8   `json:"status"`
	Sort      int32   `json:"sort"`
	UpdatedAt *string `json:"updated_at"`
}

func toRuleDTO(r *auditrule.Rule) ruleDTO {
	return ruleDTO{
		ID:        r.ID,
		Name:      r.Name,
		Type:      r.Type,
		Pattern:   r.Pattern,
		Action:    r.Action,
		Remark:    r.Remark,
		Status:    r.Status,
		Sort:      r.Sort,
		UpdatedAt: formatTime(r.UpdatedAt),
	}
}

// hitDTO is the wire shape of one hit row (v11 VodAuditRuleHitService::format).
type hitDTO struct {
	ID        uint64  `json:"id"`
	RuleID    uint32  `json:"rule_id"`
	RuleName  string  `json:"rule_name"`
	Action    uint8   `json:"action"`
	VodID     uint32  `json:"vod_id"`
	VodName   string  `json:"vod_name"`
	Remark    string  `json:"remark"`
	CreatedAt *string `json:"created_at"`
}

func toHitDTO(h auditrule.Hit) hitDTO {
	return hitDTO{
		ID:        h.ID,
		RuleID:    h.RuleID,
		RuleName:  h.RuleName,
		Action:    h.Action,
		VodID:     h.VodID,
		VodName:   h.VodName,
		Remark:    h.Remark,
		CreatedAt: formatTime(h.CreatedAt),
	}
}

// formatTime renders a *time.Time as the v11 DATETIME string, or nil for null.
func formatTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(timeLayout)
	return &s
}

// ListRules handles GET /admin/vod-audit-rules: paginated (sort ASC, id DESC)
// with {items, pagination:{page, per_page, total, total_pages}}, filtered by
// status/type/wd (v11 VodAuditRule::index). Coarse point: vod_audit_rule.read.
func (a *Api) ListRules(c *gin.Context) {
	if _, ok := a.authorized(c, ruleListAction); !ok {
		return
	}
	f, page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	pg, err := a.svc.List(c.Request.Context(), page, perPage, f)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]ruleDTO, 0, len(pg.Items))
	for i := range pg.Items {
		items = append(items, toRuleDTO(&pg.Items[i]))
	}
	a.writePaginated(c, items, page, perPage, pg.Total)
}

// CreateRule handles POST /admin/vod-audit-rules. The body is whitelisted to
// the seven column keys; unknown keys, null values, wrong JSON types and
// service-side validation (type/action enums, lengths, FormatCharGuard) all map
// to 422. Coarse point: vod_audit_rule.create.
func (a *Api) CreateRule(c *gin.Context) {
	if _, ok := a.authorized(c, ruleCreateAction); !ok {
		return
	}
	in, ok := a.parseRuleInput(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	r, err := a.svc.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toRuleDTO(r), c)
}

// UpdateRule handles PUT /admin/vod-audit-rules/:id (partial). Unsubmitted keys
// keep their stored values (v11 buildAttributes merge semantics); a missing id
// is 404. Coarse point: vod_audit_rule.update.
func (a *Api) UpdateRule(c *gin.Context) {
	if _, ok := a.authorized(c, ruleUpdateAction); !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.parseRuleInput(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	r, err := a.svc.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toRuleDTO(r), c)
}

// DeleteRule handles DELETE /admin/vod-audit-rules/:id. A missing id is 404
// (v11 findOrFail before delete). Coarse point: vod_audit_rule.delete.
func (a *Api) DeleteRule(c *gin.Context) {
	if _, ok := a.authorized(c, ruleDeleteAction); !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if err := a.svc.Delete(c.Request.Context(), id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// RuleHits handles GET /admin/vod-audit-rules/:id/hits: the hit count plus the
// most recent samples (id DESC, limit 1..100 default 20) for one rule, in
// {rule_id, hits, samples}. A missing rule is 404. Coarse point:
// vod_audit_rule.read (reused — v11 adds no new point).
func (a *Api) RuleHits(c *gin.Context) {
	if _, ok := a.authorized(c, ruleHitsAction); !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	limit, ok := a.hitsLimitQuery(c)
	if !ok {
		return
	}
	if a.hits == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	rh, err := a.hits.HitsForRule(c.Request.Context(), id, limit)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	samples := make([]hitDTO, 0, len(rh.Samples))
	for _, s := range rh.Samples {
		samples = append(samples, toHitDTO(s))
	}
	response.OkWithData(gin.H{
		"rule_id": id,
		"hits":    rh.Hits,
		"samples": samples,
	}, c)
}

// ListHits handles GET /admin/audit-hits: the cross-rule hit records paginated
// (id DESC), optionally filtered by rule_id. Coarse point: vod_audit_rule.read.
func (a *Api) ListHits(c *gin.Context) {
	if _, ok := a.authorized(c, hitListAction); !ok {
		return
	}
	ruleID, page, perPage, ok := a.hitsListQuery(c)
	if !ok {
		return
	}
	if a.hits == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	pg, err := a.hits.ListHits(c.Request.Context(), page, perPage, ruleID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]hitDTO, 0, len(pg.Items))
	for _, h := range pg.Items {
		items = append(items, toHitDTO(h))
	}
	a.writePaginated(c, items, page, perPage, pg.Total)
}

// parseRuleInput validates the POST/PUT body against the seven-column
// whitelist and builds an auditrule.Input. Unknown keys, null values and wrong
// JSON types are 422; value-level validation (trim, length, FormatCharGuard,
// type/action/status enums, sort range) is left to the service, which owns the
// v11 buildAttributes semantics.
func (a *Api) parseRuleInput(c *gin.Context) (auditrule.Input, bool) {
	var in auditrule.Input
	body, ok := decodeJSONObject(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	for k := range body {
		if !ruleKeys[k] {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return in, false
		}
	}

	var okStr bool
	if in.Name, okStr = optStringPtr(body["name"], present(body, "name")); !okStr {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	if in.Type, okStr = optStringPtr(body["type"], present(body, "type")); !okStr {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	if in.Pattern, okStr = optStringPtr(body["pattern"], present(body, "pattern")); !okStr {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	if in.Remark, okStr = optStringPtr(body["remark"], present(body, "remark")); !okStr {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}

	var okInt bool
	if in.Action, okInt = optIntPtr(body["action"], present(body, "action")); !okInt {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	if in.Status, okInt = optIntPtr(body["status"], present(body, "status")); !okInt {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	if in.Sort, okInt = optIntPtr(body["sort"], present(body, "sort")); !okInt {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	return in, true
}

// authorized resolves the actor and applies the coarse permission-point check
// for the endpoint's action. It returns the actor's set, or writes the failure
// response (401 unauthorized / 403 forbidden) and returns ok=false. It runs
// before any validation and before any service access.
func (a *Api) authorized(c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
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

// listQuery parses the whitelisted query keys page/per_page/status/type/wd
// (v11 VodAuditRule::index array_diff guard + VodAuditRuleListValidate). Any
// unknown key or present-but-invalid value is 422; an empty status/type/wd is
// treated as no filter (v11 skips empty values after validation).
func (a *Api) listQuery(c *gin.Context) (f auditrule.ListFilter, page, perPage int, ok bool) {
	page, perPage = defaultPage, defaultPerPage
	for key := range c.Request.URL.Query() {
		switch key {
		case "page", "per_page", "status", "type", "wd":
		default:
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
	}
	if v, present := c.GetQuery("status"); present && v != "" {
		if v != "0" && v != "1" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		n, _ := strconv.Atoi(v)
		f.Status = &n
	}
	if v, present := c.GetQuery("type"); present && v != "" {
		if !validRuleType(v) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.Type = &v
	}
	if v, present := c.GetQuery("wd"); present {
		if utf8.RuneCountInString(v) > wdMaxRunes {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			f.WD = &trimmed
		}
	}
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < pageMin || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < perPageMin || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		perPage = n
	}
	return f, page, perPage, true
}

// hitsLimitQuery parses the optional limit query key of
// GET /admin/vod-audit-rules/:id/hits (v11 VodAuditRuleHitsValidate: integer
// 1..100; absent or empty → nil, i.e. the service default 20). Any other query
// key is 422.
func (a *Api) hitsLimitQuery(c *gin.Context) (*int, bool) {
	for key := range c.Request.URL.Query() {
		if key != "limit" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false
		}
	}
	v, present := c.GetQuery("limit")
	if !present || v == "" {
		return nil, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < limitMin || n > limitMax {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return &n, true
}

// hitsListQuery parses the whitelisted query keys page/per_page/rule_id of
// GET /admin/audit-hits (v11 AuditHit::index + AdminAuditHitsListValidate).
// rule_id is optional (integer ≥ 1); absent or empty → nil (no filter).
func (a *Api) hitsListQuery(c *gin.Context) (ruleID *uint32, page, perPage int, ok bool) {
	page, perPage = defaultPage, defaultPerPage
	for key := range c.Request.URL.Query() {
		switch key {
		case "page", "per_page", "rule_id":
		default:
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, 0, 0, false
		}
	}
	if v, present := c.GetQuery("rule_id"); present && v != "" {
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil || n < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, 0, 0, false
		}
		u := uint32(n)
		ruleID = &u
	}
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < pageMin || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < perPageMin || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, 0, 0, false
		}
		perPage = n
	}
	return ruleID, page, perPage, true
}

// pathID parses and validates the :id path parameter. v11 declares the route
// with pattern \d+, so a non-digit id does not match the route at all and is
// also 404 not_found (matching the sibling admin adapters).
func (a *Api) pathID(c *gin.Context) (uint32, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "审核规则不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "审核规则不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "审核规则不存在")
		return 0, false
	}
	return uint32(n), true
}

// validRuleType reports whether t is one of the three v11 rule types (mirrors
// the service's own enum; the list filter validates it here, exactly where v11
// VodAuditRuleListValidate does).
func validRuleType(t string) bool {
	switch t {
	case string(publish.RuleTitleKeyword), string(publish.RulePicEmpty), string(publish.RulePicInvalid):
		return true
	}
	return false
}

// writePaginated emits the v11 ApiResponse::paginated data shape
// {items, pagination:{page, per_page, total, total_pages}} inside the GVA
// success envelope.
func (a *Api) writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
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

// writeServiceError maps the auditrule service sentinel errors to v11 machine
// codes and HTTP statuses (not_found → 404, validation_failed → 422, unknown →
// 500 internal_error).
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch auditrule.Code(err) {
	case auditrule.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, auditrule.CodeValidationFailed, "参数校验失败")
	case auditrule.CodeNotFound:
		a.writeError(c, http.StatusNotFound, auditrule.CodeNotFound, "审核规则不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi / cmsadmin.cash).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
