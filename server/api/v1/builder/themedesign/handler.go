// Package themedesign is the HTTP adapter for the D06 theme-designer admin
// endpoints (v11 app/admin/controller/ThemeDesign.php,
// reference/raw/trace.tsv V41018/V41056/V41152/V41249/V41288/V41333,
// reference/raw/routes.tsv 423–424, 426–429). It mounts the /admin/theme-design route
// family:
//
//	GET  /admin/theme-design/:dir/draft     Draft     (theme_design.read)
//	PUT  /admin/theme-design/:dir/draft     SaveDraft (theme_design.write)
//	POST /admin/theme-design/:dir/publish   Publish   (theme_design.publish)
//	GET  /admin/theme-design/:dir/history   History   (theme_design.read)
//	POST /admin/theme-design/:dir/rollback  Rollback  (theme_design.write)
//	POST /admin/theme-design/:dir/activate  Activate  (theme_design.publish)
//
// It maps the already-implemented service/builder/themedesign slice
// (Service.Load/SaveStep/Publish/History/Rollback/Activate) to gin, only doing
// input validation + service call + envelope mapping — every business rule (the
// STEPS whitelist, the 17-digit history timestamp gate, the mode=new target-dir
// existence 409, the sha256 idempotent re-publish) lives in the service, never
// here.
//
// The two hard properties this adapter guarantees:
//
//  1. 权限拒绝不读对象 — the coarse permission-point check runs before any
//     service call, so a denied request never reaches the object store. The
//     endpoint is gated by the v11 points theme_design.read / theme_design.write
//     / theme_design.publish (routes.tsv 423–429). This package declares only
//     the Casbin (path, method) actions those points grant and checks the
//     resolved admin's permission set against them; the points' catalog
//     registration (permissions.DefaultCatalog) is the integrator's shared
//     wiring and stays out of this package.
//  2. 错误码与状态码一致 — every service failure maps to a fixed v11 machine
//     code with a fixed generic message, so no internal detail leaks:
//     validation_failed → 422, theme_design_dir_exists → 409, not_found → 404,
//     template_invalid → 422, theme_design_no_draft → 422, the PB-theme gate
//     codes → 422, anything else → 500 internal_error.
//
// The design blobs (draft.json / published.json / history/{ts}.json) live in
// object storage, so a wired Service needs the D16a object store + version
// writer; the Activate endpoint additionally needs an ActivateStore injected
// (WithActivateStore), otherwise the service returns its explicit
// "activate store not wired" error and this adapter maps it to 500 rather than
// faking success.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitThemeDesignRouter exposes the route group for
// mounting and tests. The caller owns the /admin group prefix and the JWT +
// permission middleware upstream.
package themedesign

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	themedesignsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedesign"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks. They mirror
// the theme_design.read / theme_design.write / theme_design.publish entries the
// integrator registers in permissions.DefaultCatalog (06-builder.md §A5; v11
// route.php:1259,1261,1265,1267,1269,1271). A role holding a point carries exactly these
// (path, method) policies; the super-admin Wildcard authorizes all of them via
// Set.Allows. :dir is a single path segment, so no keyMatch2 wildcard is
// needed.
var (
	themeDesignReadDraft       = permissions.Action{Path: "/admin/theme-design/:dir/draft", Method: http.MethodGet}
	themeDesignWriteDraft      = permissions.Action{Path: "/admin/theme-design/:dir/draft", Method: http.MethodPut}
	themeDesignPublish         = permissions.Action{Path: "/admin/theme-design/:dir/publish", Method: http.MethodPost}
	themeDesignReadHistory     = permissions.Action{Path: "/admin/theme-design/:dir/history", Method: http.MethodGet}
	themeDesignWriteRollback   = permissions.Action{Path: "/admin/theme-design/:dir/rollback", Method: http.MethodPost}
	themeDesignPublishActivate = permissions.Action{Path: "/admin/theme-design/:dir/activate", Method: http.MethodPost}
)

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation; tests
// supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// ThemeDesignApi is the HTTP adapter for the /admin/theme-design family.
type ThemeDesignApi struct {
	svc   *themedesignsvc.Service
	actor ActorResolver
}

// NewThemeDesignApi builds the adapter. svc is required — a nil svc panics
// immediately, because the endpoint is never usable without the themedesign
// service (object store + version writer). actor may be nil to force default
// deny.
func NewThemeDesignApi(svc *themedesignsvc.Service, actor ActorResolver) *ThemeDesignApi {
	if svc == nil {
		panic("themedesign: nil service")
	}
	return &ThemeDesignApi{svc: svc, actor: actor}
}

// InitThemeDesignRouter mounts the /admin/theme-design route family
// (reference/raw/routes.tsv 423–424, 426–429) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitThemeDesignRouter(group *gin.RouterGroup, api *ThemeDesignApi) {
	group.GET("theme-design/:dir/draft", api.Draft)
	group.PUT("theme-design/:dir/draft", api.SaveDraft)
	group.POST("theme-design/:dir/publish", api.Publish)
	group.GET("theme-design/:dir/history", api.History)
	group.POST("theme-design/:dir/rollback", api.Rollback)
	group.POST("theme-design/:dir/activate", api.Activate)
}

// --- wire shapes (v11 ApiResponse::ok payloads) -----------------------------

// draftResponse is the GET draft (Load) wire shape. The service's LoadResult is
// remapped here so the HTTP layer emits the v11 snake_case keys regardless of
// the service struct's (untagged) field names.
type draftResponse struct {
	Theme        string                      `json:"theme"`
	Draft        themedesignsvc.DesignConfig `json:"draft"`
	Published    themedesignsvc.DesignConfig `json:"published"`
	HasPublished bool                        `json:"has_published"`
	Defaults     themedesignsvc.DesignConfig `json:"defaults"`
	PBTheme      bool                        `json:"pb_theme"`
}

// publishResponse is the POST publish wire shape (v11 {dir, version, history_ts}).
type publishResponse struct {
	Dir       string `json:"dir"`
	Version   string `json:"version"`
	HistoryTS string `json:"history_ts"`
}

// historyItemResponse is one history snapshot (v11 {ts, time}).
type historyItemResponse struct {
	Ts   string `json:"ts"`
	Time string `json:"time"`
}

// activateResponse is the POST activate wire shape (v11 {dir, active}).
type activateResponse struct {
	Dir    string `json:"dir"`
	Active bool   `json:"active"`
}

// --- handlers ---------------------------------------------------------------

// Draft handles GET /admin/theme-design/:dir/draft. Coarse point:
// theme_design.read. It returns the draft + published + factory-defaults view
// produced by Service.Load.
func (a *ThemeDesignApi) Draft(c *gin.Context) {
	if !a.authorized(c, themeDesignReadDraft) {
		return
	}
	res, err := a.svc.Load(c.Request.Context(), c.Param("dir"))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(draftResponse{
		Theme:        res.Theme,
		Draft:        res.Draft,
		Published:    res.Published,
		HasPublished: res.HasPublished,
		Defaults:     res.Defaults,
		PBTheme:      res.PBTheme,
	}, c)
}

// SaveDraft handles PUT /admin/theme-design/:dir/draft. Coarse point:
// theme_design.write. The body carries a `step` string (≤30 chars, v11
// ThemeDesignDraftSaveValidate) and a `data` object (may be empty); a
// missing/null/non-string step or a missing/null/non-object data is
// validation_failed. The step whitelist and content sanitization are the
// service's job.
func (a *ThemeDesignApi) SaveDraft(c *gin.Context) {
	if !a.authorized(c, themeDesignWriteDraft) {
		return
	}
	var p saveDraftPayload
	if !a.bindBody(c, &p) {
		return
	}
	draft, err := a.svc.SaveStep(c.Request.Context(), c.Param("dir"), p.Step, p.Data)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"draft": draft}, c)
}

// Publish handles POST /admin/theme-design/:dir/publish. Coarse point:
// theme_design.publish. The body carries an optional `mode` ("update"|"new",
// default "update", v11 ThemeDesignPublishValidate) plus optional
// new_dir/new_name/new_intro strings; an invalid mode or an over-long
// new_name/new_intro is validation_failed. mode=new targets an existing dir →
// 409 theme_design_dir_exists (service).
func (a *ThemeDesignApi) Publish(c *gin.Context) {
	if !a.authorized(c, themeDesignPublish) {
		return
	}
	var p publishPayload
	if !a.bindBody(c, &p) {
		return
	}
	res, err := a.svc.Publish(c.Request.Context(), c.Param("dir"), p.Mode, p.NewDir, p.NewName, p.NewIntro)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(publishResponse{Dir: res.Dir, Version: res.Version, HistoryTS: res.HistoryTS}, c)
}

// History handles GET /admin/theme-design/:dir/history. Coarse point:
// theme_design.read. It returns the design-history snapshots newest-first under
// the v11 `items` envelope.
func (a *ThemeDesignApi) History(c *gin.Context) {
	if !a.authorized(c, themeDesignReadHistory) {
		return
	}
	items, err := a.svc.History(c.Request.Context(), c.Param("dir"))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]historyItemResponse, 0, len(items))
	for _, it := range items {
		out = append(out, historyItemResponse{Ts: it.Ts, Time: it.Time})
	}
	response.OkWithData(gin.H{"items": out}, c)
}

// Rollback handles POST /admin/theme-design/:dir/rollback. Coarse point:
// theme_design.write. The body carries a `ts` string; the 17-digit timestamp
// gate is enforced by the service (isHistoryTS → validation_failed), this
// adapter only enforces the body shape (non-empty string). Rollback writes the
// snapshot back to draft only — the rolled-back design takes effect only after
// the next publish.
func (a *ThemeDesignApi) Rollback(c *gin.Context) {
	if !a.authorized(c, themeDesignWriteRollback) {
		return
	}
	var p rollbackPayload
	if !a.bindBody(c, &p) {
		return
	}
	draft, err := a.svc.Rollback(c.Request.Context(), c.Param("dir"), p.TS)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"draft": draft}, c)
}

// Activate handles POST /admin/theme-design/:dir/activate. Coarse point:
// theme_design.publish. It sets the default site's active template and
// invalidates the default-site page cache (Service.Activate). Without an
// injected ActivateStore the service returns its explicit not-wired error and
// this adapter maps it to 500.
func (a *ThemeDesignApi) Activate(c *gin.Context) {
	if !a.authorized(c, themeDesignPublishActivate) {
		return
	}
	res, err := a.svc.Activate(c.Request.Context(), c.Param("dir"))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(activateResponse{Dir: res.Dir, Active: res.Active}, c)
}

// --- request bodies ---------------------------------------------------------

// saveDraftPayload mirrors v11 ThemeDesignDraftSaveValidate + controller shape
// (step + data). step must be a non-empty string ≤30 chars; data must be a JSON
// object (may be empty).
type saveDraftPayload struct {
	Step string
	Data map[string]any
}

func (p *saveDraftPayload) fromRaw(raw map[string]json.RawMessage) error {
	v, ok := raw["step"]
	if !ok || isJSONNull(v) {
		return errBadBody
	}
	if err := json.Unmarshal(v, &p.Step); err != nil {
		return errBadBody
	}
	if p.Step == "" || len(p.Step) > 30 {
		return errBadBody
	}
	d, ok := raw["data"]
	if !ok || isJSONNull(d) {
		return errBadBody
	}
	if err := json.Unmarshal(d, &p.Data); err != nil {
		return errBadBody
	}
	return nil
}

// publishPayload mirrors v11 ThemeDesignPublishValidate: mode ∈ {update, new}
// (default update), new_name ≤100, new_intro ≤500. new_dir has no length bound
// here (the service's new-dir regex carries the 32-char cap, v11 comment).
type publishPayload struct {
	Mode     string
	NewDir   *string
	NewName  *string
	NewIntro *string
}

func (p *publishPayload) fromRaw(raw map[string]json.RawMessage) error {
	p.Mode = "update"
	if v, ok := raw["mode"]; ok && !isJSONNull(v) {
		var m string
		if err := json.Unmarshal(v, &m); err != nil {
			return errBadBody
		}
		if m != "update" && m != "new" {
			return errBadBody
		}
		p.Mode = m
	}
	var err error
	if p.NewDir, err = optionalString(raw, "new_dir", 0); err != nil {
		return err
	}
	if p.NewName, err = optionalString(raw, "new_name", 100); err != nil {
		return err
	}
	if p.NewIntro, err = optionalString(raw, "new_intro", 500); err != nil {
		return err
	}
	return nil
}

// rollbackPayload mirrors v11 ThemeDesignRollbackValidate: ts must be a
// non-empty string. The 17-digit shape check is the service's job.
type rollbackPayload struct {
	TS string
}

func (p *rollbackPayload) fromRaw(raw map[string]json.RawMessage) error {
	v, ok := raw["ts"]
	if !ok || isJSONNull(v) {
		return errBadBody
	}
	if err := json.Unmarshal(v, &p.TS); err != nil {
		return errBadBody
	}
	if p.TS == "" {
		return errBadBody
	}
	return nil
}

// optionalString decodes an optional body string key: absent or explicit null
// yields nil; a non-string value or a string longer than maxLen (when maxLen>0)
// is a body-shape failure.
func optionalString(raw map[string]json.RawMessage, key string, maxLen int) (*string, error) {
	v, ok := raw[key]
	if !ok || isJSONNull(v) {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return nil, errBadBody
	}
	if maxLen > 0 && len(s) > maxLen {
		return nil, errBadBody
	}
	return &s, nil
}

// --- shared plumbing --------------------------------------------------------

// bindBody reads the JSON body once, rejects a malformed body, and decodes it
// through the payload's fromRaw (which enforces presence/null/type). On any
// failure it writes validation_failed and returns false.
func (a *ThemeDesignApi) bindBody(c *gin.Context, p interface {
	fromRaw(map[string]json.RawMessage) error
}) bool {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	if err := p.fromRaw(raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	return true
}

// errBadBody marks a body-shape failure (absent key, explicit null, wrong type
// or empty/invalid required string); the caller maps it to validation_failed.
var errBadBody = &bodyShapeError{}

type bodyShapeError struct{}

func (e *bodyShapeError) Error() string { return "themedesign: bad body shape" }

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the object store (权限拒绝不读对象). It returns false after
// writing the failure response.
func (a *ThemeDesignApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// writeServiceError maps the themedesign sentinel errors to v11 machine codes
// and HTTP statuses. The message is a fixed generic string — the underlying
// error text is never echoed, so no internal detail leaks.
func (a *ThemeDesignApi) writeServiceError(c *gin.Context, err error) {
	switch code := themedesignsvc.Code(err); code {
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "theme_design_dir_exists":
		a.writeError(c, http.StatusConflict, "theme_design_dir_exists", "该目录名已存在，请换一个")
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "请求的资源不存在")
	case "template_invalid":
		a.writeError(c, http.StatusUnprocessableEntity, "template_invalid", "该模板不在当前可用模板清单内")
	case "theme_design_no_draft":
		a.writeError(c, http.StatusUnprocessableEntity, "theme_design_no_draft", "没有可发布的草稿")
	case "theme_design_requires_pb_theme":
		a.writeError(c, http.StatusUnprocessableEntity, "theme_design_requires_pb_theme", "当前主题不是 Page Builder 主题，请新建 PB 主题或在模板文件中修改原生主题")
	case "theme_design_preset_requires_pb_theme":
		a.writeError(c, http.StatusUnprocessableEntity, "theme_design_preset_requires_pb_theme", "仅 Page Builder 主题可应用版式到当前主题")
	case "theme_design_preset_reset_requires_pb_theme":
		a.writeError(c, http.StatusUnprocessableEntity, "theme_design_preset_reset_requires_pb_theme", "仅 Page Builder 主题可重置为版式脚手架")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors templatefile.TemplateFileApi).
func (a *ThemeDesignApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
