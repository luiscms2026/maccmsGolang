// Package alert is the HTTP adapter for the D15「告警规则与事件」admin slice
// (v11 app/admin/controller/AlertRule.php / AlertEvent.php,
// reference/raw/trace.tsv V46938–V47311). It maps the already-delivered
// service/ops/alert AlertRuleService / AlertEventService onto the
// /admin/alert-rules* and /admin/alert-events route families:
//
//	GET    /admin/alert-rules                          alert.read
//	POST   /admin/alert-rules                          alert.update|alert.save
//	POST   /admin/alert-rules/enable-recommended       alert.update|alert.recommend
//	GET    /admin/alert-rules/:id                      alert.read
//	PUT    /admin/alert-rules/:id                      alert.update|alert.save
//	DELETE /admin/alert-rules/:id                      alert.delete
//	PUT    /admin/alert-rules/:id/status               alert.update|alert.status
//	GET    /admin/alert-events                         alert.read
//	POST   /admin/alert-events/:id/ack                 alert.update|alert.ack
//
// Each permission-point name maps to a coarse Casbin (path, method) action;
// where v11 names two points on one route (`alert.update|alert.save` etc.) the
// OR is realised by both points granting the same action, so a single
// Set.Allows check per endpoint implements it. The canonical actions below use
// the same `:id` placeholder convention as the DefaultCatalog, so the
// integrator registers alert.read/update/delete/save/status/recommend/ack
// points that resolve to these exact actions; this package only declares them.
//
// The adapter performs the coarse permission-point check BEFORE any service
// call (权限拒绝不查库) and maps every service error through alert.Code to a
// fixed machine code with a generic message — no internal detail leaks. It
// writes nothing to the global router; InitAlertRouter exposes the route group
// for mounting and tests.
//
// Not implemented here (out of this package's scope, v11 V47180):
//   - POST /admin/alert-channels/:channel/test (AlertChannel/test) belongs to a
//     separate channel-test slice and is blocked on it.
package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	alertsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/alert"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks (v11
// app/admin/route/route.php:1678-1697). alert.read grants the two list/show
// reads; alert.update and alert.save both grant the create/update write;
// alert.update and alert.recommend both grant enable-recommended;
// alert.update and alert.status both grant status; alert.update and alert.ack
// both grant the ack; alert.delete grants the delete. The super-admin Wildcard
// authorizes all of them via Set.Allows.
var (
	ruleActionList      = permissions.Action{Path: "/admin/alert-rules", Method: http.MethodGet}
	ruleActionCreate    = permissions.Action{Path: "/admin/alert-rules", Method: http.MethodPost}
	ruleActionRecommend = permissions.Action{Path: "/admin/alert-rules/enable-recommended", Method: http.MethodPost}
	ruleActionShow      = permissions.Action{Path: "/admin/alert-rules/:id", Method: http.MethodGet}
	ruleActionUpdate    = permissions.Action{Path: "/admin/alert-rules/:id", Method: http.MethodPut}
	ruleActionDelete    = permissions.Action{Path: "/admin/alert-rules/:id", Method: http.MethodDelete}
	ruleActionStatus    = permissions.Action{Path: "/admin/alert-rules/:id/status", Method: http.MethodPut}

	eventActionList = permissions.Action{Path: "/admin/alert-events", Method: http.MethodGet}
	eventActionAck  = permissions.Action{Path: "/admin/alert-events/:id/ack", Method: http.MethodPost}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9); the rules list rejects any page
// above it, which also prevents (page-1)*per_page from overflowing int in the
// service paginate. The events list uses AdminAlertEventsListValidate, which
// has no page upper bound (page ≥ 1 only).
const pageMax = 1000000000

// perPageMax is v11 Pagination / AdminAlertEventsListValidate per_page bound.
const perPageMax = 100

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation;
// tests supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (*permissions.Set, error)
}

// RuleService is the minimal slice of alertsvc.AlertRuleService this adapter
// needs. A concrete *alertsvc.AlertRuleService satisfies it.
type RuleService interface {
	List(ctx context.Context, page, perPage int) ([]alertsvc.AlertRule, int64, error)
	Find(ctx context.Context, id uint64) (*alertsvc.AlertRule, error)
	Create(ctx context.Context, data map[string]any) (*alertsvc.AlertRule, error)
	Update(ctx context.Context, id uint64, data map[string]any) (*alertsvc.AlertRule, error)
	Delete(ctx context.Context, id uint64) error
	UpdateStatus(ctx context.Context, id uint64, enabled int) (*alertsvc.AlertRule, error)
	EnableRecommended(ctx context.Context) (int64, error)
}

// EventService is the minimal slice of alertsvc.AlertEventService this adapter
// needs. A concrete *alertsvc.AlertEventService satisfies it.
type EventService interface {
	List(ctx context.Context, ruleID *uint64, status string, page, perPage int) ([]alertsvc.AlertEvent, int64, error)
	Acknowledge(ctx context.Context, id uint64) (*alertsvc.AlertEvent, error)
}

// AlertApi is the HTTP adapter for the /admin/alert-rules and
// /admin/alert-events route families.
type AlertApi struct {
	rules  RuleService
	events EventService
	actor  ActorResolver
}

// NewAlertApi builds the adapter. actor is required (a nil actor denies every
// request, default deny); nil services are programming errors surfaced as 500
// on first use.
func NewAlertApi(rules RuleService, events EventService, actor ActorResolver) *AlertApi {
	return &AlertApi{rules: rules, events: events, actor: actor}
}

// InitAlertRouter mounts the /admin/alert-rules and /admin/alert-events route
// families onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream; this package adds no
// global wiring.
func InitAlertRouter(group *gin.RouterGroup, api *AlertApi) {
	group.GET("alert-rules", api.ListRules)
	group.POST("alert-rules", api.CreateRule)
	group.POST("alert-rules/enable-recommended", api.EnableRecommended)
	group.GET("alert-rules/:id", api.ShowRule)
	group.PUT("alert-rules/:id", api.UpdateRule)
	group.DELETE("alert-rules/:id", api.DeleteRule)
	group.PUT("alert-rules/:id/status", api.UpdateRuleStatus)
	group.GET("alert-events", api.ListEvents)
	group.POST("alert-events/:id/ack", api.AcknowledgeEvent)
}

// ruleDTO is the wire shape of one alert rule (v11 AlertRuleService::format).
// channels is the parsed []string list; last_value / last_evaluated_at are
// null while the evaluator has not yet touched the rule (runtime-state columns
// pending_since / pending_last_hit / recover_since are deliberately not
// exposed, matching v11).
type ruleDTO struct {
	ID              uint64   `json:"id"`
	Name            string   `json:"name"`
	Enabled         int      `json:"enabled"`
	Source          string   `json:"source"`
	Metric          string   `json:"metric"`
	Tag             string   `json:"tag"`
	Aggregate       string   `json:"aggregate"`
	WindowMinutes   int      `json:"window_minutes"`
	Comparator      string   `json:"comparator"`
	Threshold       float64  `json:"threshold"`
	ForMinutes      int      `json:"for_minutes"`
	Severity        int      `json:"severity"`
	SilenceMinutes  int      `json:"silence_minutes"`
	RecoverMinutes  int      `json:"recover_minutes"`
	Channels        []string `json:"channels"`
	ChannelTarget   string   `json:"channel_target"`
	DetectMode      string   `json:"detect_mode"`
	DetectParam     string   `json:"detect_param"`
	LastValue       *float64 `json:"last_value"`
	LastEvaluatedAt *string  `json:"last_evaluated_at"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
}

// toRuleDTO projects a service AlertRule into the wire view.
func toRuleDTO(r *alertsvc.AlertRule) ruleDTO {
	if r == nil {
		return ruleDTO{}
	}
	return ruleDTO{
		ID:              r.ID,
		Name:            r.Name,
		Enabled:         r.Enabled,
		Source:          r.Source,
		Metric:          r.Metric,
		Tag:             r.Tag,
		Aggregate:       r.Aggregate,
		WindowMinutes:   r.WindowMinutes,
		Comparator:      r.Comparator,
		Threshold:       r.Threshold,
		ForMinutes:      r.ForMinutes,
		Severity:        r.Severity,
		SilenceMinutes:  r.SilenceMinutes,
		RecoverMinutes:  r.RecoverMinutes,
		Channels:        alertsvc.ParseChannels(r.Channels),
		ChannelTarget:   r.ChannelTarget,
		DetectMode:      r.DetectMode,
		DetectParam:     r.DetectParam,
		LastValue:       r.LastValue,
		LastEvaluatedAt: r.LastEvaluatedAt,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}

// eventDTO is the wire shape of one alert event (v11 AlertEventService::format).
type eventDTO struct {
	ID           uint64  `json:"id"`
	AlertRuleID  uint64  `json:"alert_rule_id"`
	RuleName     string  `json:"rule_name"`
	Metric       string  `json:"metric"`
	Severity     int     `json:"severity"`
	Status       string  `json:"status"`
	Value        float64 `json:"value"`
	Baseline     float64 `json:"baseline"`
	Threshold    float64 `json:"threshold"`
	Summary      string  `json:"summary"`
	StartTs      int64   `json:"start_ts"`
	LastTs       int64   `json:"last_ts"`
	EndTs        int64   `json:"end_ts"`
	NotifyTs     int64   `json:"notify_ts"`
	NotifyCnt    int64   `json:"notify_cnt"`
	NotifyResult string  `json:"notify_result"`
	CreatedAt    string  `json:"created_at"`
}

// toEventDTO projects a service AlertEvent into the wire view.
func toEventDTO(e *alertsvc.AlertEvent) eventDTO {
	if e == nil {
		return eventDTO{}
	}
	return eventDTO{
		ID:           e.ID,
		AlertRuleID:  e.AlertRuleID,
		RuleName:     e.RuleName,
		Metric:       e.Metric,
		Severity:     e.Severity,
		Status:       e.Status,
		Value:        e.Value,
		Baseline:     e.Baseline,
		Threshold:    e.Threshold,
		Summary:      e.Summary,
		StartTs:      e.StartTs,
		LastTs:       e.LastTs,
		EndTs:        e.EndTs,
		NotifyTs:     e.NotifyTs,
		NotifyCnt:    e.NotifyCnt,
		NotifyResult: e.NotifyResult,
		CreatedAt:    e.CreatedAt,
	}
}

// ListRules handles GET /admin/alert-rules: whitelisted query keys
// page/per_page only, paginated (enabled first, then id asc). Coarse point:
// alert.read.
func (a *AlertApi) ListRules(c *gin.Context) {
	if !a.authorized(c, ruleActionList) {
		return
	}
	if !a.onlyQueryKeys(c, "page", "per_page") {
		return
	}
	page, perPage, ok := a.pageParams(c, true)
	if !ok {
		return
	}
	rules, total, err := a.rules.List(c.Request.Context(), page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]ruleDTO, 0, len(rules))
	for i := range rules {
		items = append(items, toRuleDTO(&rules[i]))
	}
	a.writePaginated(c, items, page, perPage, total)
}

// ShowRule handles GET /admin/alert-rules/:id. Coarse point: alert.read. A
// non-numeric id maps to 404 not_found (v11 constrains :id to \d+); a missing
// numeric id maps to the service's not_found.
func (a *AlertApi) ShowRule(c *gin.Context) {
	if !a.authorized(c, ruleActionShow) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	rule, err := a.rules.Find(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toRuleDTO(rule), c)
}

// CreateRule handles POST /admin/alert-rules. Coarse point:
// alert.update|alert.save. The body must be a JSON object; field-level
// validation (ALLOWED_KEYS / REQUIRED_ON_CREATE / enums / bounds /
// channel-credential presence) is done by the service and maps to 422. The
// response carries the persisted row on 200 (v11 AlertRule::store →
// ApiResponse::ok, not 201).
func (a *AlertApi) CreateRule(c *gin.Context) {
	if !a.authorized(c, ruleActionCreate) {
		return
	}
	data, ok := a.decodeObject(c)
	if !ok {
		return
	}
	rule, err := a.rules.Create(c.Request.Context(), data)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toRuleDTO(rule), c)
}

// UpdateRule handles PUT /admin/alert-rules/:id. Coarse point:
// alert.update|alert.save. Unsubmitted keys keep their current values (the
// service merges against the existing row).
func (a *AlertApi) UpdateRule(c *gin.Context) {
	if !a.authorized(c, ruleActionUpdate) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	data, ok := a.decodeObject(c)
	if !ok {
		return
	}
	rule, err := a.rules.Update(c.Request.Context(), id, data)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toRuleDTO(rule), c)
}

// DeleteRule handles DELETE /admin/alert-rules/:id. Coarse point: alert.delete.
// The service also deletes the rule's still-active events (v11 rule_del); ended
// history is kept. Success returns an empty object.
func (a *AlertApi) DeleteRule(c *gin.Context) {
	if !a.authorized(c, ruleActionDelete) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.rules.Delete(c.Request.Context(), id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// UpdateRuleStatus handles PUT /admin/alert-rules/:id/status. Coarse point:
// alert.update|alert.status. The body must carry exactly the `enabled` key
// (v11 `array_diff_key($data, ['enabled' => true]) !== []`), an integer 0 or 1
// (Go strict-integer semantics, matching the delivered service's field
// validation).
func (a *AlertApi) UpdateRuleStatus(c *gin.Context) {
	if !a.authorized(c, ruleActionStatus) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	enabled, ok := a.statusBody(c)
	if !ok {
		return
	}
	rule, err := a.rules.UpdateStatus(c.Request.Context(), id, enabled)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toRuleDTO(rule), c)
}

// EnableRecommended handles POST /admin/alert-rules/enable-recommended. Coarse
// point: alert.update|alert.recommend. The body and query must both be empty
// (v11 `post() !== [] || get() !== []`). The response is `{enabled: n}` with n
// the number of previously-disabled metric rules enabled (analytics rules are
// untouched).
func (a *AlertApi) EnableRecommended(c *gin.Context) {
	if !a.authorized(c, ruleActionRecommend) {
		return
	}
	if !a.emptyBodyAndQuery(c) {
		return
	}
	n, err := a.rules.EnableRecommended(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"enabled": n}, c)
}

// ListEvents handles GET /admin/alert-events: whitelisted query keys
// alert_rule_id/status/page/per_page, filtered (by rule and/or status) and
// paginated (start_ts desc, id desc). Coarse point: alert.read.
func (a *AlertApi) ListEvents(c *gin.Context) {
	if !a.authorized(c, eventActionList) {
		return
	}
	ruleID, status, page, perPage, ok := a.eventsQuery(c)
	if !ok {
		return
	}
	events, total, err := a.events.List(c.Request.Context(), ruleID, status, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]eventDTO, 0, len(events))
	for i := range events {
		items = append(items, toEventDTO(&events[i]))
	}
	a.writePaginated(c, items, page, perPage, total)
}

// AcknowledgeEvent handles POST /admin/alert-events/:id/ack. Coarse point:
// alert.update|alert.ack. The body and query must both be empty. Only a
// triggered event transitions to acknowledged; other statuses are returned
// unchanged (v11 event_ack).
func (a *AlertApi) AcknowledgeEvent(c *gin.Context) {
	if !a.authorized(c, eventActionAck) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if !a.emptyBodyAndQuery(c) {
		return
	}
	event, err := a.events.Acknowledge(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toEventDTO(event), c)
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check before any service call (权限拒绝不查库). It returns
// false after writing the failure response.
func (a *AlertApi) authorized(c *gin.Context, action permissions.Action) bool {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	set, err := a.actor.Resolve(c)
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

// pageParams parses the optional page/per_page query params (defaults 1/20).
// capPage mirrors v11 Pagination (page ≤ pageMax) for the rules list; the
// events list (AdminAlertEventsListValidate) has no upper bound. page ≥ 1 and
// per_page ∈ [1,100] in both cases; anything else is 422 validation_failed.
func (a *AlertApi) pageParams(c *gin.Context, capPage bool) (int, int, bool) {
	page, perPage := 1, 20
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || (capPage && n > pageMax) {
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

// onlyQueryKeys rejects any query parameter outside the allowed set (v11
// array_diff_key → 422 validation_failed). It returns false after writing the
// failure response.
func (a *AlertApi) onlyQueryKeys(c *gin.Context, allowed ...string) bool {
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

// eventsQuery parses the GET /admin/alert-events query string against
// AdminAlertEventsListValidate + the controller's array_diff_key unknown-key
// check. Unknown keys 422; alert_rule_id must be an integer ≥ 1; status ∈
// {triggered,recovered,acknowledged} (empty means no filter); page ≥ 1,
// per_page ∈ [1,100].
func (a *AlertApi) eventsQuery(c *gin.Context) (*uint64, string, int, int, bool) {
	if !a.onlyQueryKeys(c, "alert_rule_id", "status", "page", "per_page") {
		return nil, "", 0, 0, false
	}

	var ruleID *uint64
	if v, present := c.GetQuery("alert_rule_id"); present {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, "", 0, 0, false
		}
		ruleID = &n
	}

	status := ""
	if v, present := c.GetQuery("status"); present && v != "" {
		if v != alertsvc.StatusTriggered && v != alertsvc.StatusRecovered && v != alertsvc.StatusAcknowledged {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, "", 0, 0, false
		}
		status = v
	}

	page, perPage, ok := a.pageParams(c, false)
	if !ok {
		return nil, "", 0, 0, false
	}
	return ruleID, status, page, perPage, true
}

// decodeObject reads the request body and decodes it as a JSON object using
// json.Decoder.UseNumber(), so integers stay distinguishable from floats and
// strings (mirroring PHP json_decode) for the service's strict-integer checks.
// Any failure — empty body, malformed JSON, or a non-object (array, string,
// number, bool, null) — is 422 validation_failed.
func (a *AlertApi) decodeObject(c *gin.Context) (map[string]any, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return m, true
}

// statusBody validates and decodes the PUT /admin/alert-rules/:id/status body:
// exactly the `enabled` key, an integer 0 or 1. The value follows the same
// strict-integer semantics as the delivered service's field validation (a bare
// JSON integer; numeric strings, floats, bools and null are rejected).
func (a *AlertApi) statusBody(c *gin.Context) (int, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	if len(raw) != 1 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	v, ok := raw["enabled"]
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	num, ok := v.(json.Number)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	s := num.String()
	if !isDigits(s) || (len(s) > 1 && s[0] == '0') {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || (n != 0 && n != 1) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// emptyBodyAndQuery mirrors v11 `post() !== [] || get() !== []`: the query
// string must have no keys and the body must be absent or an empty JSON
// object/array.
func (a *AlertApi) emptyBodyAndQuery(c *gin.Context) bool {
	if len(c.Request.URL.Query()) != 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return true
	}
	var v any
	if err := json.Unmarshal(trimmed, &v); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			return true
		}
	case []any:
		if len(t) == 0 {
			return true
		}
	}
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	return false
}

// pathID parses the :id path parameter as a uint64. A non-numeric id maps to
// 404 not_found, matching v11's `\d+` route pattern (such a segment never
// matches the route); a numeric-but-missing id maps to the service's not_found.
func (a *AlertApi) pathID(c *gin.Context) (uint64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} in the GVA success
// envelope.
func (a *AlertApi) writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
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

// writeServiceError maps the alert service's sentinel errors to v11 machine
// codes and HTTP statuses via alertsvc.Code, then emits the GVA code/data/msg
// envelope with a generic message (no internal detail leaks).
func (a *AlertApi) writeServiceError(c *gin.Context, err error) {
	switch alertsvc.Code(err) {
	case alertsvc.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	case alertsvc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate.
func (a *AlertApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// isDigits reports whether s is a non-empty ASCII digit string.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
