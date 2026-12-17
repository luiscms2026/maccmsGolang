// Package templatefile is the HTTP adapter for the D06 online template-package
// file-editing slice (v11 app/admin/controller/TemplateFile.php,
// reference/raw/trace.tsv V40210/V40273/V40334/V40414/V40453/V40533,
// reference/raw/routes.tsv 414–419). It mounts the /admin/templates route
// family:
//
//	GET    /admin/templates/:dir/files                 Tree      (template.file.read)
//	GET    /admin/templates/:dir/files/*relpath        Show      (template.file.read)
//	PUT    /admin/templates/:dir/files/*relpath        Save      (template.file.write)
//	DELETE /admin/templates/:dir/files/*relpath        Delete    (template.file.write)
//	GET    /admin/templates/:dir/file-history?path=    History   (template.file.read)
//	POST   /admin/templates/:dir/file-history/rollback Rollback  (template.file.write)
//
// It maps the already-implemented service/builder/templatepkg slice
// (Service.Tree/ReadFile/SaveFile/DeleteFile/FileHistory/RollbackFile) to
// gin, only doing input validation + service call + envelope mapping — every
// business rule (the Go-template ThemeGate equivalent, the editable-extension
// whitelist, the 17-digit history timestamp gate, the immutable-version
// write) lives in the service, never here.
//
// The two hard properties this adapter guarantees:
//
//  1. 权限拒绝不读对象 — the coarse permission-point check runs before any
//     service call, so a denied request never reaches the object store.
//     {relpath} is greedy (`.+`, v11 route.php:1242) and may contain `/`, so
//     the canonical Casbin action paths use a trailing `/*` wildcard for the
//     files/{relpath} endpoints (keyMatch2 matches the rest of the path); the
//     integrator must register the template.file.read / template.file.write
//     points with exactly these action paths (see the var block below).
//  2. 错误码与状态码一致 — every service failure maps to a fixed v11 machine
//     code (validation_failed / not_found / template_invalid /
//     template_file_rejected → 422/404/422/422) with a fixed generic message,
//     so no internal detail leaks; the gate's rejection reasons are never
//     echoed.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitTemplateFileRouter exposes the route group
// for mounting and tests. The permission-point registration in
// permissions.DefaultCatalog is likewise left to the integrator.
package templatefile

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks. They mirror
// the template.file.read / template.file.write entries the integrator registers
// in permissions.DefaultCatalog (06-builder.md §A3; v11 route.php:1236–1246).
// A role holding a point carries exactly these (path, method) policies; the
// super-admin Wildcard authorizes all of them via Set.Allows. Because {relpath}
// is a greedy `.+` (may contain `/`), the files/{relpath} endpoints use a
// trailing `/*` keyMatch2 wildcard so the runtime Casbin matcher covers a
// multi-segment relpath (e.g. `asset/a.js` or `sub/dir/index.twig`).
var (
	templateFileReadTree      = permissions.Action{Path: "/admin/templates/:dir/files", Method: http.MethodGet}
	templateFileReadShow      = permissions.Action{Path: "/admin/templates/:dir/files/*", Method: http.MethodGet}
	templateFileReadHistory   = permissions.Action{Path: "/admin/templates/:dir/file-history", Method: http.MethodGet}
	templateFileWriteSave     = permissions.Action{Path: "/admin/templates/:dir/files/*", Method: http.MethodPut}
	templateFileWriteDelete   = permissions.Action{Path: "/admin/templates/:dir/files/*", Method: http.MethodDelete}
	templateFileWriteRollback = permissions.Action{
		Path:   "/admin/templates/:dir/file-history/rollback",
		Method: http.MethodPost,
	}
)

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation; tests
// supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// TemplateFileApi is the HTTP adapter for the /admin/templates online-edit
// family.
type TemplateFileApi struct {
	svc   *templatepkg.Service
	actor ActorResolver
}

// NewTemplateFileApi builds the adapter. svc is required — a nil svc panics
// immediately, because the endpoint is never usable without the templatepkg
// service (object store + ThemeGate). actor may be nil to force default deny.
func NewTemplateFileApi(svc *templatepkg.Service, actor ActorResolver) *TemplateFileApi {
	if svc == nil {
		panic("templatefile: nil service")
	}
	return &TemplateFileApi{svc: svc, actor: actor}
}

// InitTemplateFileRouter mounts the /admin/templates online-edit route family
// (reference/raw/routes.tsv 414–419) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
// `files/*relpath` is a gin catch-all, so relpath may contain `/`.
func InitTemplateFileRouter(group *gin.RouterGroup, api *TemplateFileApi) {
	group.GET("templates/:dir/files", api.Tree)
	group.GET("templates/:dir/files/*relpath", api.Show)
	group.PUT("templates/:dir/files/*relpath", api.Save)
	group.DELETE("templates/:dir/files/*relpath", api.Delete)
	group.GET("templates/:dir/file-history", api.History)
	group.POST("templates/:dir/file-history/rollback", api.Rollback)
}

// Tree handles GET /admin/templates/:dir/files. Coarse point:
// template.file.read (tree action). It returns the current version's file list
// under the v11 `items` envelope.
func (a *TemplateFileApi) Tree(c *gin.Context) {
	if !a.authorized(c, templateFileReadTree) {
		return
	}
	items, err := a.svc.Tree(c.Request.Context(), c.Param("dir"))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	if items == nil {
		items = []templatepkg.FileEntry{}
	}
	response.OkWithData(gin.H{"items": items}, c)
}

// Show handles GET /admin/templates/:dir/files/:relpath. Coarse point:
// template.file.read (show action).
func (a *TemplateFileApi) Show(c *gin.Context) {
	if !a.authorized(c, templateFileReadShow) {
		return
	}
	fc, err := a.svc.ReadFile(c.Request.Context(), c.Param("dir"), relpathOf(c))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(fc, c)
}

// savePayload mirrors v11 TemplateFile::save body keys (content only). Content
// is decoded manually so an absent key, an explicit JSON null and a non-string
// value all map to validation_failed (v11 array_key_exists + is_string).
type savePayload struct {
	Content string
}

func (p *savePayload) fromRaw(raw map[string]json.RawMessage) error {
	v, ok := raw["content"]
	if !ok || isJSONNull(v) {
		return errBadBody
	}
	if err := json.Unmarshal(v, &p.Content); err != nil {
		return errBadBody
	}
	return nil
}

// rollbackPayload mirrors v11 TemplateFile::rollback body keys (path,
// timestamp). Both must be present, non-null, non-empty strings.
type rollbackPayload struct {
	Path      string
	Timestamp string
}

func (p *rollbackPayload) fromRaw(raw map[string]json.RawMessage) error {
	path, ok := raw["path"]
	if !ok || isJSONNull(path) {
		return errBadBody
	}
	if err := json.Unmarshal(path, &p.Path); err != nil {
		return errBadBody
	}
	ts, ok := raw["timestamp"]
	if !ok || isJSONNull(ts) {
		return errBadBody
	}
	if err := json.Unmarshal(ts, &p.Timestamp); err != nil {
		return errBadBody
	}
	if p.Path == "" || p.Timestamp == "" {
		return errBadBody
	}
	return nil
}

// Save handles PUT /admin/templates/:dir/files/:relpath. Coarse point:
// template.file.write (save action). The body carries a single `content` key;
// a missing/null/non-string content is validation_failed.
func (a *TemplateFileApi) Save(c *gin.Context) {
	if !a.authorized(c, templateFileWriteSave) {
		return
	}
	var p savePayload
	if !a.bindBody(c, &p) {
		return
	}
	res, err := a.svc.SaveFile(c.Request.Context(), c.Param("dir"), relpathOf(c), p.Content)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// Delete handles DELETE /admin/templates/:dir/files/:relpath. Coarse point:
// template.file.write (delete action).
func (a *TemplateFileApi) Delete(c *gin.Context) {
	if !a.authorized(c, templateFileWriteDelete) {
		return
	}
	res, err := a.svc.DeleteFile(c.Request.Context(), c.Param("dir"), relpathOf(c))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// History handles GET /admin/templates/:dir/file-history?path=. Coarse point:
// template.file.read (history action). An empty path is validation_failed
// (v11 TemplateFile::history).
func (a *TemplateFileApi) History(c *gin.Context) {
	if !a.authorized(c, templateFileReadHistory) {
		return
	}
	relpath := c.Query("path")
	if relpath == "" {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	items, err := a.svc.FileHistory(c.Request.Context(), c.Param("dir"), relpath)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	if items == nil {
		items = []templatepkg.Snapshot{}
	}
	response.OkWithData(gin.H{"items": items}, c)
}

// Rollback handles POST /admin/templates/:dir/file-history/rollback. Coarse
// point: template.file.write (rollback action). The 17-digit timestamp gate is
// enforced by the service (isHistoryTimestamp → validation_failed); this
// adapter only enforces the body shape (non-empty string path + timestamp).
func (a *TemplateFileApi) Rollback(c *gin.Context) {
	if !a.authorized(c, templateFileWriteRollback) {
		return
	}
	var p rollbackPayload
	if !a.bindBody(c, &p) {
		return
	}
	res, err := a.svc.RollbackFile(c.Request.Context(), c.Param("dir"), p.Path, p.Timestamp)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// relpathOf returns the :relpath value with its leading slash stripped: gin's
// `files/*relpath` catch-all captures the remaining path *including* the `/`
// that precedes it (e.g. "/index.twig" or "/a/b.twig"), while the v11 service
// contract (and the object-store key layout) expects a slash-free relpath. The
// empty-string result (a request ending in `files/`) is passed through and
// rejected by the service's isSafeRelpath as validation_failed, matching v11.
func relpathOf(c *gin.Context) string {
	return strings.TrimPrefix(c.Param("relpath"), "/")
}

// bindBody reads the JSON body once, rejects a malformed body, and decodes it
// through the payload's fromRaw (which enforces presence/null/type). On any
// failure it writes validation_failed and returns false.
func (a *TemplateFileApi) bindBody(c *gin.Context, p interface {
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
// or empty required string); the caller maps it to validation_failed.
var errBadBody = &bodyShapeError{}

type bodyShapeError struct{}

func (e *bodyShapeError) Error() string { return "templatefile: bad body shape" }

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the object store (权限拒绝不读对象). It returns false after
// writing the failure response.
func (a *TemplateFileApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// writeServiceError maps the templatepkg sentinel errors to v11 machine codes
// and HTTP statuses. The message is a fixed generic string — the underlying
// error text (including the gate's rejection reasons) is never echoed, so no
// internal detail leaks into the response or logs.
func (a *TemplateFileApi) writeServiceError(c *gin.Context, err error) {
	switch templatepkg.Code(err) {
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "请求的资源不存在")
	case "template_invalid":
		a.writeError(c, http.StatusUnprocessableEntity, "template_invalid", "该模板不在当前可用模板清单内")
	case "template_file_rejected":
		a.writeError(c, http.StatusUnprocessableEntity, "template_file_rejected", "该文件内容未通过模板安全校验，已拒绝保存")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors openapp.OpenAppApi.writeError).
func (a *TemplateFileApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
