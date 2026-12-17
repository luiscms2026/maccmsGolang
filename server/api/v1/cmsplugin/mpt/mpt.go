// Package mpt is the HTTP adapter for the D07 built-in plugin `mpt`（会员付费
// 点播）backend and frontend endpoints (v11 app/admin/controller/PluginMpt.php
// and app/api/controller/Mpt.php, reference/raw/routes.tsv 583-588 and 836).
//
// It maps the already-implemented rule-dimension service slice
// (service/cmsplugin/mpt Service.Unlock, service.go:59 FindApplicableRule /
// :123 Unlock) plus an admin CRUD/list boundary to HTTP:
//
//	GET    /admin/plugins/mpt/rules      ListRules    (plugin.read)   — paginated + scope_type/status filters
//	POST   /admin/plugins/mpt/rules      CreateRule   (plugin.update) — 422 mpt_rule_scope_duplicate
//	GET    /admin/plugins/mpt/rules/:id  ShowRule     (plugin.read)
//	PUT    /admin/plugins/mpt/rules/:id  UpdateRule   (plugin.update) — only points/status writable
//	DELETE /admin/plugins/mpt/rules/:id  DeleteRule   (plugin.update)
//	GET    /admin/plugins/mpt/unlocks    ListUnlocks  (plugin.read)   — paginated + user_id/rule_id/scope filters
//	POST   /api/mpt/rules/unlock         Unlock       (UserAuth)      — debit points once per scope
//
// The plugin.read / plugin.update permission points are enforced here BEFORE
// any service call, mirroring v11 AdminPermission: a nil Authorizer denies
// everything (403 forbidden), and an authorizer without the point denies (403
// forbidden). The public unlock resolves the member identity through
// UserResolver; an absent/invalid identity maps to 401 unauthenticated (v11
// UserAuth). A nil resolver denies every request.
//
// Envelope (raw/gva.md 信封口径): the admin endpoints use the admin-side GVA
// envelope (code/data/msg via response.OkWithData / writeError), while the
// public unlock keeps the frontend v11-native status/error/message/trace_id
// envelope. The two are never mixed.
//
// Scope honesty (component != whole site): the admin rule CRUD/list persistence
// is NOT implemented in the service layer yet — service/cmsplugin/mpt owns only
// rule resolution + unlock. This adapter therefore declares the minimal
// AdminService boundary and maps its v11 machine codes; the GORM-backed
// implementation (plugin_mpt_rule / plugin_mpt_unlock persistence + the scope
// target existence check for createRule) is 待联调, wired by the integrator.
// The public unlock uses the existing service/cmsplugin/mpt Service.Unlock
// against the Repository boundary; the production GORM/ledger Repository is
// likewise 待联调.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitAdminRouter and InitUnlockRouter expose the
// route groups for mounting and tests.
package mpt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	mptsvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/mpt"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/gin-gonic/gin"
)

// Permission points used by the mpt routes (v11 routes.tsv 583-588: GET uses
// plugin.read, all writes use plugin.update). There is no separate
// plugin.config / plugin.install point for these routes.
const (
	ActionRead   = "read"
	ActionUpdate = "update"

	PointRead     = "plugin.read"
	PointUpdate   = "plugin.update"
	wildcardPoint = "*"
)

// Authorizer is the minimal authorization boundary the admin endpoints need.
// It reports whether the current request may perform action ("read"/"update").
// A nil Authorizer denies everything (default deny).
type Authorizer interface {
	Authorize(c *gin.Context, action string) bool
}

// PointAuthorizer implements the v11 permission-point semantics for the mpt
// routes. "*" grants every action; "read" requires plugin.read; "update"
// requires plugin.update (and only that — the mpt routes carry no
// plugin.config point). It is the dependency-free authorizer used by tests and
// by wiring that has already resolved the current admin's point list.
type PointAuthorizer struct {
	points map[string]struct{}
}

// NewPointAuthorizer builds a PointAuthorizer from the given permission points.
// Empty strings are ignored; the "*" wildcard authorizes every action.
func NewPointAuthorizer(points ...string) *PointAuthorizer {
	p := &PointAuthorizer{points: make(map[string]struct{}, len(points))}
	for _, pt := range points {
		if pt == "" {
			continue
		}
		p.points[pt] = struct{}{}
	}
	return p
}

// Authorize implements Authorizer.
func (p *PointAuthorizer) Authorize(_ *gin.Context, action string) bool {
	if p == nil {
		return false
	}
	if _, ok := p.points[wildcardPoint]; ok {
		return true
	}
	switch action {
	case ActionRead:
		_, ok := p.points[PointRead]
		return ok
	case ActionUpdate:
		_, ok := p.points[PointUpdate]
		return ok
	default:
		return false
	}
}

// ServiceError is the structured failure the admin service returns. Code is the
// v11 machine string so the adapter maps it 1:1 (mpt_rule_not_found → 404,
// the rest → 422).
type ServiceError struct{ Code string }

func (e *ServiceError) Error() string { return e.Code }

// Sentinel errors the admin service returns. The future GORM-backed
// implementation must return these (or errors carrying the same machine codes)
// so the adapter's mapping stays 1:1 with v11 ErrorCode.
var (
	ErrRuleNotFound   = &ServiceError{Code: "mpt_rule_not_found"}       // show/update/delete on a missing rule
	ErrScopeDuplicate = &ServiceError{Code: "mpt_rule_scope_duplicate"} // create on an already-ruled scope
	ErrNotFound       = &ServiceError{Code: "not_found"}                // createRule: scope target (type/topic) missing
	ErrValidation     = &ServiceError{Code: "validation_failed"}        // points <= 0 / status not in {0,1} / scope_type invalid
)

// adminCode returns the v11 machine code of an admin-service error, or "".
func adminCode(err error) string {
	var e *ServiceError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// RuleView is the wire shape of a plugin_mpt_rule row (v11
// MptRuleService::formatRule). Times are v11 datetime strings.
type RuleView struct {
	ID        int64  `json:"id"`
	ScopeType string `json:"scope_type"`
	ScopeID   int64  `json:"scope_id"`
	Points    int64  `json:"points"`
	Status    int8   `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// RulePage is the paginated rules result.
type RulePage struct {
	Items []RuleView
	Total int64
}

// UnlockView is the wire shape of a plugin_mpt_unlock row (v11
// MptRuleService::listUnlocks). rule_id is the audit snapshot at unlock time,
// not the uniqueness key (scope_type + scope_id is).
type UnlockView struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	ScopeType string `json:"scope_type"`
	ScopeID   int64  `json:"scope_id"`
	RuleID    int64  `json:"rule_id"`
	Points    int64  `json:"points"`
	CreatedAt string `json:"created_at"`
}

// UnlockPage is the paginated unlocks result.
type UnlockPage struct {
	Items []UnlockView
	Total int64
}

// AdminService is the minimal admin slice this adapter needs for the rule CRUD
// and unlock-list endpoints. The production GORM-backed implementation is
// 待联调; tests supply an in-memory fake.
type AdminService interface {
	ListRules(ctx context.Context, page, perPage int, scopeType string, status *int) (RulePage, error)
	ShowRule(ctx context.Context, id int64) (RuleView, error)
	CreateRule(ctx context.Context, scopeType string, scopeID, points int64) (RuleView, error)
	UpdateRule(ctx context.Context, id int64, points *int64, status *int) (RuleView, error)
	DeleteRule(ctx context.Context, id int64) error
	ListUnlocks(ctx context.Context, page, perPage int, userID, ruleID, scopeID *int64, scopeType string) (UnlockPage, error)
}

// UnlockService is the minimal unlock slice this adapter needs; the concrete
// *service/cmsplugin/mpt.Service satisfies it. Exposing only Unlock keeps the
// adapter structurally unable to reach rule resolution internals.
type UnlockService interface {
	Unlock(ctx context.Context, userID, ruleID int64) (mptsvc.UnlockResult, error)
}

// UserResolver resolves the authenticated member identity for the public
// unlock endpoint, mirroring v11 UserAuthService::resolveRequestUser. A valid
// member session yields (userID, true); an absent/invalid/expired token, or a
// pending/banned member, yields (0, false) — mapped to 401 unauthenticated.
// The concrete resolver (member token store) is wired by the integrator.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// Api is the HTTP adapter for the mpt route family.
type Api struct {
	admin  AdminService
	unlock UnlockService
	auth   Authorizer
	users  UserResolver
}

// NewApi builds the adapter. auth may be nil to force default deny (403) on the
// admin routes; users may be nil to deny every unlock request (401); nil
// admin/unlock services are programming errors and panic immediately — the
// endpoints are never usable without them.
func NewApi(admin AdminService, unlock UnlockService, auth Authorizer, users UserResolver) *Api {
	if admin == nil {
		panic("mpt: nil admin service")
	}
	if unlock == nil {
		panic("mpt: nil unlock service")
	}
	return &Api{admin: admin, unlock: unlock, auth: auth, users: users}
}

// InitAdminRouter mounts the /admin/plugins/mpt route family (reference/raw/
// routes.tsv 583-588) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitAdminRouter(group *gin.RouterGroup, api *Api) {
	group.GET("plugins/mpt/rules", api.ListRules)
	group.POST("plugins/mpt/rules", api.CreateRule)
	group.GET("plugins/mpt/rules/:id", api.ShowRule)
	group.PUT("plugins/mpt/rules/:id", api.UpdateRule)
	group.DELETE("plugins/mpt/rules/:id", api.DeleteRule)
	group.GET("plugins/mpt/unlocks", api.ListUnlocks)
}

// InitUnlockRouter mounts POST /api/mpt/rules/unlock (reference/raw/
// routes.tsv 836) onto the given router group. The caller owns the group
// prefix (/api) and any upstream member-auth middleware.
func InitUnlockRouter(group *gin.RouterGroup, api *Api) {
	group.POST("mpt/rules/unlock", api.Unlock)
}

// maxBodyBytes bounds the JSON request body read by the handlers. The real
// payloads are a handful of small scalar fields, so anything near this bound is
// already garbage; the limit exists so a client cannot force an unbounded read.
const maxBodyBytes = 1 << 20 // 1 MiB

// paginationView is the v11 ApiResponse::paginated pagination object.
type paginationView struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"total_pages"`
}

func pagination(page, perPage int, total int64) paginationView {
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	return paginationView{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages}
}

// allowed applies the coarse permission-point check for an admin action,
// defaulting to deny when no authorizer is wired.
func (a *Api) allowed(c *gin.Context, action string) bool {
	if a.auth == nil {
		return false
	}
	return a.auth.Authorize(c, action)
}

// ---- admin handlers ----

// ListRules handles GET /admin/plugins/mpt/rules. Coarse point: plugin.read.
// Query keys are whitelisted to scope_type/status/page/per_page (unknown key
// 422), mirroring v11 PluginMpt::rules + AdminMptRuleListValidate.
func (a *Api) ListRules(c *gin.Context) {
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	scopeType, status, page, perPage, ok := a.rulesListQuery(c)
	if !ok {
		return
	}
	res, err := a.admin.ListRules(c.Request.Context(), page, perPage, scopeType, status)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	a.writePaginated(c, res.Items, page, perPage, res.Total)
}

// ShowRule handles GET /admin/plugins/mpt/rules/:id. Coarse point: plugin.read.
func (a *Api) ShowRule(c *gin.Context) {
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	rule, err := a.admin.ShowRule(c.Request.Context(), id)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(rule, c)
}

// CreateRule handles POST /admin/plugins/mpt/rules. Coarse point:
// plugin.update. The body whitelist is exactly scope_type/scope_id/points
// (unknown key 422, v11 AdminMptRuleSaveValidate + array_diff_key); scope_type
// must be type/topic, scope_id and points must be >= 1.
func (a *Api) CreateRule(c *gin.Context) {
	if !a.allowed(c, ActionUpdate) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	var in struct {
		ScopeType *string `json:"scope_type"`
		ScopeID   *int64  `json:"scope_id"`
		Points    *int64  `json:"points"`
	}
	if err := a.decodeStrict(c, &in); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if in.ScopeType == nil || !mptsvc.IsScopeType(*in.ScopeType) ||
		in.ScopeID == nil || *in.ScopeID < 1 ||
		in.Points == nil || *in.Points < 1 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	rule, err := a.admin.CreateRule(c.Request.Context(), *in.ScopeType, *in.ScopeID, *in.Points)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(rule, c)
}

// UpdateRule handles PUT /admin/plugins/mpt/rules/:id. Coarse point:
// plugin.update. Only points/status are writable (v11
// AdminMptRuleUpdateValidate): submitting scope_type or scope_id (or any other
// unknown key) is 422 validation_failed, so a scope can never be mutated in
// place — a scope change is a different rule and must be created afresh.
func (a *Api) UpdateRule(c *gin.Context) {
	if !a.allowed(c, ActionUpdate) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	var in struct {
		Points *int64 `json:"points"`
		Status *int   `json:"status"`
	}
	if err := a.decodeStrict(c, &in); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if in.Points != nil && *in.Points < 1 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if in.Status != nil && (*in.Status != 0 && *in.Status != 1) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	rule, err := a.admin.UpdateRule(c.Request.Context(), id, in.Points, in.Status)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(rule, c)
}

// DeleteRule handles DELETE /admin/plugins/mpt/rules/:id. Coarse point:
// plugin.update. Existing unlock rows are not cascaded (v11 deleteRule): they
// anchor on (scope_type, scope_id), so a recreated same-scope rule still
// honors them.
func (a *Api) DeleteRule(c *gin.Context) {
	if !a.allowed(c, ActionUpdate) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.admin.DeleteRule(c.Request.Context(), id); err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// ListUnlocks handles GET /admin/plugins/mpt/unlocks. Coarse point:
// plugin.read. Query keys are whitelisted to user_id/rule_id/scope_type/
// scope_id/page/per_page (unknown key 422), mirroring v11 PluginMpt::unlocks +
// AdminMptUnlockListValidate.
func (a *Api) ListUnlocks(c *gin.Context) {
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	userID, ruleID, scopeID, scopeType, page, perPage, ok := a.unlocksListQuery(c)
	if !ok {
		return
	}
	res, err := a.admin.ListUnlocks(c.Request.Context(), page, perPage, userID, ruleID, scopeID, scopeType)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	a.writePaginated(c, res.Items, page, perPage, res.Total)
}

// ---- public handler ----

// unlockResponse is the frontend response data (v11 MptRuleService::unlock
// return): {unlocked, points, already}. already=true means the scope was
// already unlocked and points is 0 (no debit).
type unlockResponse struct {
	Unlocked bool  `json:"unlocked"`
	Points   int64 `json:"points"`
	Already  bool  `json:"already"`
}

// Unlock handles POST /api/mpt/rules/unlock. It resolves the member identity
// (401 unauthenticated), validates the body through the MptUnlockRuleValidate
// equivalent (rule_id required, integer, >= 1 — extra keys are ignored, v11
// Mpt.php does no array_diff_key here), delegates to the service and maps the
// sentinel errors to v11 machine codes (plugin_not_enabled 422 /
// mpt_rule_not_found 404 / mpt_rule_disabled 422 / points_insufficient_balance
// 422).
func (a *Api) Unlock(c *gin.Context) {
	var userID int64
	var ok bool
	if a.users != nil {
		userID, ok = a.users.ResolveUser(c)
	}
	if !ok {
		a.writeStatusError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	var in struct {
		RuleID *int64 `json:"rule_id"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	if err := json.NewDecoder(c.Request.Body).Decode(&in); err != nil {
		a.writeStatusError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	if in.RuleID == nil || *in.RuleID < 1 {
		a.writeStatusError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	res, err := a.unlock.Unlock(c.Request.Context(), userID, *in.RuleID)
	if err != nil {
		a.writeUnlockError(c, err)
		return
	}
	a.writeOK(c, unlockResponse{Unlocked: res.Unlocked, Points: res.Points, Already: res.Already})
}

// ---- query/body parsing ----

// rulesListQuery parses the whitelisted rules-list query keys and bounds
// (v11 AdminMptRuleListValidate): scope_type in {type,topic}, status in {0,1},
// page >= 1, per_page 1..100. Unknown keys or out-of-bounds values return
// ok=false (the caller has already emitted 422).
func (a *Api) rulesListQuery(c *gin.Context) (scopeType string, status *int, page, perPage int, ok bool) {
	allowed := map[string]bool{"scope_type": true, "status": true, "page": true, "per_page": true}
	if !a.queryKeysAllowed(c, allowed) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", nil, 0, 0, false
	}
	scopeType = ""
	if v, present := c.GetQuery("scope_type"); present {
		if !mptsvc.IsScopeType(v) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return "", nil, 0, 0, false
		}
		scopeType = v
	}
	if v, present := c.GetQuery("status"); present {
		n, err := strconv.Atoi(v)
		if err != nil || (n != 0 && n != 1) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return "", nil, 0, 0, false
		}
		status = &n
	}
	page, perPage, ok = a.pageParams(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", nil, 0, 0, false
	}
	return scopeType, status, page, perPage, true
}

// unlocksListQuery parses the whitelisted unlocks-list query keys and bounds
// (v11 AdminMptUnlockListValidate): user_id/rule_id/scope_id > 0, scope_type
// in {type,topic}, page >= 1, per_page 1..100.
func (a *Api) unlocksListQuery(c *gin.Context) (userID, ruleID, scopeID *int64, scopeType string, page, perPage int, ok bool) {
	allowed := map[string]bool{"user_id": true, "rule_id": true, "scope_type": true, "scope_id": true, "page": true, "per_page": true}
	if !a.queryKeysAllowed(c, allowed) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, nil, nil, "", 0, 0, false
	}
	var err error
	if userID, err = a.positiveIntQuery(c, "user_id"); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, nil, nil, "", 0, 0, false
	}
	if ruleID, err = a.positiveIntQuery(c, "rule_id"); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, nil, nil, "", 0, 0, false
	}
	if scopeID, err = a.positiveIntQuery(c, "scope_id"); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, nil, nil, "", 0, 0, false
	}
	scopeType = ""
	if v, present := c.GetQuery("scope_type"); present {
		if !mptsvc.IsScopeType(v) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, nil, nil, "", 0, 0, false
		}
		scopeType = v
	}
	page, perPage, ok = a.pageParams(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, nil, nil, "", 0, 0, false
	}
	return userID, ruleID, scopeID, scopeType, page, perPage, true
}

// queryKeysAllowed reports whether every present query key is in the allowed
// set (v11 array_diff_key collapse to 422).
func (a *Api) queryKeysAllowed(c *gin.Context, allowed map[string]bool) bool {
	for k := range c.Request.URL.Query() {
		if !allowed[k] {
			return false
		}
	}
	return true
}

// positiveIntQuery returns the query value for key as *int64 when present and
// > 0, nil when absent, or an error when present but not a strictly positive
// integer.
func (a *Api) positiveIntQuery(c *gin.Context, key string) (*int64, error) {
	raw, present := c.GetQuery(key)
	if !present {
		return nil, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return nil, errors.New("mpt: invalid positive int query")
	}
	return &n, nil
}

// pageParams reads the optional page/per_page query params (defaults 1/20)
// with the v11 bounds (page >= 1, per_page 1..100). Out-of-bounds values are a
// hard 422, not silently clamped (v11 AdminMptRuleListValidate).
func (a *Api) pageParams(c *gin.Context) (page, perPage int, ok bool) {
	page, perPage = 1, 20
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// pathID parses and validates the :id path parameter (strictly positive
// integer), mapping a malformed value to 422 validation_failed.
func (a *Api) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// decodeStrict decodes a JSON body with unknown-key rejection and a trailing
// second document check, mirroring v11's validate + array_diff_key collapse
// into validation_failed.
func (a *Api) decodeStrict(c *gin.Context, dst any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("mpt: trailing data")
	}
	return nil
}

// ---- envelopes ----

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} in the GVA success
// envelope (admin-side).
func (a *Api) writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
	response.OkWithData(gin.H{
		"items":      items,
		"pagination": pagination(page, perPage, total),
	}, c)
}

// writeAdminError maps the admin-service machine codes to HTTP statuses and
// emits the GVA code/data/msg envelope.
func (a *Api) writeAdminError(c *gin.Context, err error) {
	switch adminCode(err) {
	case "mpt_rule_not_found":
		a.writeError(c, http.StatusNotFound, "mpt_rule_not_found", "定价规则不存在")
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "请求的资源不存在")
	case "mpt_rule_scope_duplicate":
		a.writeError(c, http.StatusUnprocessableEntity, "mpt_rule_scope_duplicate", "该范围已存在定价规则")
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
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

// traceIDPattern matches a valid trace id: exactly 32 lowercase hex chars,
// mirroring v11 TraceId::PATTERN /\A[0-9a-f]{32}\z/.
var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id (16 random bytes) is generated.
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

// writeStatusError emits the frontend failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed, so no internal
// detail can leak.
func (a *Api) writeStatusError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// writeUnlockError maps the service/ledger sentinel errors to v11 machine codes
// and HTTP statuses (plugin_not_enabled 422 / mpt_rule_not_found 404 /
// mpt_rule_disabled 422 / points_insufficient_balance 422).
func (a *Api) writeUnlockError(c *gin.Context, err error) {
	if code := mptsvc.Code(err); code != "" {
		a.writeStatusError(c, unlockHTTPStatus(code), code)
		return
	}
	if code := ledger.Code(err); code != "" {
		a.writeStatusError(c, ledgerHTTPStatus(code), code)
		return
	}
	a.writeStatusError(c, http.StatusInternalServerError, "internal_error")
}

// unlockHTTPStatus maps the mpt-service machine codes to their v11 HTTP
// statuses (ErrorCode.php state-mapping rows 1392-1393).
func unlockHTTPStatus(code string) int {
	switch code {
	case mptsvc.CodeRuleNotFound:
		return http.StatusNotFound
	case mptsvc.CodeNotEnabled, mptsvc.CodeRuleDisabled:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// ledgerHTTPStatus maps the 18-domain ledger machine codes that can surface
// through mpt.Service.Unlock to their v11 HTTP statuses.
func ledgerHTTPStatus(code string) int {
	switch code {
	case "not_found":
		return http.StatusNotFound
	case "points_insufficient_balance", "validation_failed", "points_biz_type_invalid":
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries. The full i18n layer is out
// of scope for this slice.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "not_found":
		return "请求的资源不存在"
	case "mpt_rule_not_found":
		return "定价规则不存在"
	case "mpt_rule_disabled":
		return "定价规则已停用"
	case "plugin_not_enabled":
		return "插件未启用"
	case "points_insufficient_balance":
		return "积分余额不足"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
