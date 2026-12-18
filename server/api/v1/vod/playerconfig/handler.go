// Package playerconfig is the HTTP adapter for the D02 「播放器／播放服务器／
// 下载器」 admin dictionary slice (02-vod.md A10; v11
// app/admin/controller/{Player,PlayServer,Downloader}.php,
// reference/raw/routes.tsv lines 54-83, trace.tsv V10494-V12012). It maps the
// already-implemented, pure service slice
// server/service/vod/playerconfig (the full CRUD + batch / sorts / import /
// export / batch-delete over the player / play_server / downloader tables) onto
// the three /admin route families:
//
//	GET    /admin/players            player.read            — 分页列表 (V10494)
//	POST   /admin/players            player.create          — 新建 (V10559)
//	DELETE /admin/players            player.delete          — 整批删除 (V10635)
//	GET    /admin/players/:code      player.read            — 详情 (V10702)
//	PUT    /admin/players/:code      player.update          — 更新 (V10748)
//	PATCH  /admin/players/batch      player.update          — 批量修改 (V10823)
//	GET    /admin/players/:code/export player.read          — 导出 (V10874)
//	PATCH  /admin/players/sorts      player.update          — 逐条排序 (V10918)
//	POST   /admin/players/batch-delete player.delete        — 批量删除跳过 (V10965)
//	POST   /admin/players/import     player.create          — 导入 (V11006)
//
// and the identical ten endpoints under /admin/play-servers
// (play_server.*, V11062-V11512) and /admin/downloaders
// (downloader.*, V11561-V12012).
//
// All business rules live in the service slice (unknown-key/null rejection,
// text length and FormatCharGuard, enum bounds, sort range, code normalization,
// the case-insensitive uk_code duplicate, the referenced-delete rejection, the
// one-shot per-code sort and the tolerant vs all-or-nothing batch semantics).
// This adapter only resolves the actor, validates the request shape (query-key
// whitelist, strict integers, string types, code-list/sort-list caps) and maps
// the service's sentinel errors — the v11 controller division of labour.
//
// Authorization is coarse-grained: the concrete (path, method) Casbin action of
// each endpoint is checked against the actor's permission set BEFORE any
// validation or service access. The permission-point registration
// (player/play_server/downloader.read/create/update/delete) in the D01 catalog,
// the GORM store adapter for the three tables + vod_play_source /
// vod_down_source reference checks, the cache-domain bump and the global router
// mount are all integrator concerns — this adapter only checks the concrete
// actions and exposes InitRouter for mounting and tests, exactly like the
// sibling cmsadmin / auditrules / batchplayer adapters.
//
// The response envelope is the admin-side GVA envelope (code/data/msg): success
// is code=0 via response.OkWithData, failure keeps the v11 machine code in
// data.error with a correct HTTP status. The v11 ApiResponse envelope
// (status/data/trace_id) belongs to the frontend /api/* adapters, not here.
//
// The v10 import/export entry (v10_base64 conversion, format=v10 base64 export,
// v10 sort direction) is deliberately NOT restored, matching the service slice's
// decision — export only returns the v11 JSON shape (a format query of anything
// other than v11 is 422) and import is a plain JSON upsert.
package playerconfig

import (
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	pc "github.com/flipped-aurora/gin-vue-admin/server/service/vod/playerconfig"
	"github.com/gin-gonic/gin"
)

// Pagination and batch bounds mirroring v11 app/common/validate/Pagination.php
// (page ∈ [1, 1e9], per_page ∈ [1, 100], defaults 1/20) and
// CodeListDeleteValidate / CodeSortListValidate (codes ≤ 1000 elements, each
// code ≤ 64 runes, sort ∈ [0, 65535]).
const (
	pageMin        = 1
	pageMax        = 1000000000
	perPageMin     = 1
	perPageMax     = 100
	defaultPage    = 1
	defaultPerPage = 20
	maxCodes       = 1000
	codeMaxRunes   = 64
	maxSort        = 65535
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Api is the HTTP adapter for the three dictionary route families.
type Api struct {
	svc   *pc.Service
	actor ActorResolver
}

// NewApi builds the adapter. svc/actor are required: a nil actor forces default
// deny (403), and a nil svc is a programming error surfaced as a 500 on first
// use (the adapter is never silently wrong).
func NewApi(svc *pc.Service, actor ActorResolver) *Api {
	return &Api{svc: svc, actor: actor}
}

// InitRouter mounts the /admin/players, /admin/play-servers and
// /admin/downloaders route families onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitRouter(group *gin.RouterGroup, api *Api) {
	api.mount(group, pc.KindPlayer, "players")
	api.mount(group, pc.KindPlayServer, "play-servers")
	api.mount(group, pc.KindDownloader, "downloaders")
}

// mount registers the ten endpoints of one dictionary family. The :code routes
// use the :code placeholder (keyMatch2), matching v11's `:code` pattern routes.
func (a *Api) mount(group *gin.RouterGroup, kind pc.Kind, base string) {
	group.GET(base, a.list(kind, action(base, "", http.MethodGet)))
	group.POST(base, a.create(kind, action(base, "", http.MethodPost)))
	group.DELETE(base, a.destroy(kind, action(base, "", http.MethodDelete)))
	group.GET(base+"/:code", a.show(kind, action(base, "/:code", http.MethodGet)))
	group.PUT(base+"/:code", a.update(kind, action(base, "/:code", http.MethodPut)))
	group.PATCH(base+"/batch", a.batch(kind, action(base, "/batch", http.MethodPatch)))
	group.POST(base+"/import", a.importRow(kind, action(base, "/import", http.MethodPost)))
	group.GET(base+"/:code/export", a.export(kind, action(base, "/:code/export", http.MethodGet)))
	group.PATCH(base+"/sorts", a.sorts(kind, action(base, "/sorts", http.MethodPatch)))
	group.POST(base+"/batch-delete", a.batchDelete(kind, action(base, "/batch-delete", http.MethodPost)))
}

// action builds the canonical Casbin action for one endpoint (path is the
// /admin-relative concrete path, matching v11 route.php patterns).
func action(base, sub, method string) permissions.Action {
	return permissions.Action{Path: "/admin/" + base + sub, Method: method}
}

// ---- handlers ----

// list handles GET /admin/{base}: paginated (sort ASC, id ASC) dictionary rows
// in {items, pagination:{page, per_page, total, total_pages}}. Coarse point:
// {kind}.read (V10494/V11062/V11561).
func (a *Api) list(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		page, perPage, ok := a.listQuery(c)
		if !ok {
			return
		}
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		res, err := a.svc.List(c.Request.Context(), kind, page, perPage)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		a.writePaginated(c, res.Items, page, perPage, res.Total)
	}
}

// create handles POST /admin/{base}. The body is the dictionary's column
// whitelist (code required; status/sort/options etc. defaulted by the service);
// unknown keys, null values, wrong types and service-side validation all map to
// 422, and a duplicate code (case-insensitive uk_code) to {kind}_code_duplicate.
// Coarse point: {kind}.create.
func (a *Api) create(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		body, ok := a.readObject(c)
		if !ok {
			return
		}
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		row, err := a.svc.Create(c.Request.Context(), kind, body)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(row, c)
	}
}

// show handles GET /admin/{base}/:code. A non-conforming path code maps to 404
// (the service's normalizePathCode), the same as "no such row". Coarse point:
// {kind}.read.
func (a *Api) show(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		code := c.Param("code")
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		row, err := a.svc.Show(c.Request.Context(), kind, code)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(row, c)
	}
}

// update handles PUT /admin/{base}/:code (partial). Unsubmitted keys keep their
// stored values; code is primary-key semantics and never rewritten (a differing
// submitted code fails 422). A missing or non-conforming path code is 404.
// Coarse point: {kind}.update.
func (a *Api) update(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		code := c.Param("code")
		body, ok := a.readObject(c)
		if !ok {
			return
		}
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		row, err := a.svc.Update(c.Request.Context(), kind, code, body)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(row, c)
	}
}

// destroy handles DELETE /admin/{base}: all-or-nothing batch delete by codes.
// Any missing code is 404, any still-referenced code is {kind}_in_use (422).
// Coarse point: {kind}.delete.
func (a *Api) destroy(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		body, ok := a.readObject(c)
		if !ok {
			return
		}
		codes, ok := a.codesFrom(c, body)
		if !ok {
			return
		}
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		if err := a.svc.Delete(c.Request.Context(), kind, codes); err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(gin.H{}, c)
	}
}

// batch handles PATCH /admin/{base}/batch: apply exactly one batch field
// (status/sort/parse_url/is_parse per kind) to the given codes, only affecting
// the codes that exist, returning {updated}. Coarse point: {kind}.update.
func (a *Api) batch(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		body, ok := a.readObject(c)
		if !ok {
			return
		}
		codes, ok := a.codesFrom(c, body)
		if !ok {
			return
		}
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		updated, err := a.svc.Batch(c.Request.Context(), kind, codes, body)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(gin.H{"updated": updated}, c)
	}
}

// sorts handles PATCH /admin/{base}/sorts: one-shot per-code sort submission
// (v11 updateSorts). A missing or non-conforming code is skipped, the last
// occurrence of a code wins, returning {updated}. Coarse point: {kind}.update.
func (a *Api) sorts(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		body, ok := a.readObject(c)
		if !ok {
			return
		}
		items, ok := a.sortsFrom(c, body)
		if !ok {
			return
		}
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		updated, err := a.svc.Sorts(c.Request.Context(), kind, items)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(gin.H{"updated": updated}, c)
	}
}

// importRow handles POST /admin/{base}/import: plain JSON upsert (a new code
// creates it, an existing code overwrites it). The v10_base64 conversion is not
// restored; an unknown key such as v10_base64 is rejected by the service's
// column whitelist. Coarse point: {kind}.create.
func (a *Api) importRow(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		body, ok := a.readObject(c)
		if !ok {
			return
		}
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		row, err := a.svc.Import(c.Request.Context(), kind, body)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(row, c)
	}
}

// export handles GET /admin/{base}/:code/export: the v11 JSON shape (same as
// show). Only the v11 format is supported — a format query other than v11
// (including v10, which is deliberately not restored) is 422. Coarse point:
// {kind}.read.
func (a *Api) export(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		if !a.exportQuery(c) {
			return
		}
		code := c.Param("code")
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		row, err := a.svc.Export(c.Request.Context(), kind, code)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(row, c)
	}
}

// batchDelete handles POST /admin/{base}/batch-delete: delete the codes it can,
// skipping missing (not_found) and still-referenced (in_use) ones, returning
// {deleted, skipped:[{code, reason}]}. Coarse point: {kind}.delete.
func (a *Api) batchDelete(kind pc.Kind, act permissions.Action) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.authorized(c, act); !ok {
			return
		}
		body, ok := a.readObject(c)
		if !ok {
			return
		}
		codes, ok := a.codesFrom(c, body)
		if !ok {
			return
		}
		if a.svc == nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		res, err := a.svc.BatchDelete(c.Request.Context(), kind, codes)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(res, c)
	}
}

// ---- authorization ----

// authorized resolves the actor and applies the coarse permission-point check
// for the endpoint's action. It returns the actor's set, or writes the failure
// response (401 unauthorized / 403 forbidden) and returns ok=false. It runs
// before any validation and before any service access.
func (a *Api) authorized(c *gin.Context, act permissions.Action) (*permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return nil, false
	}
	if set == nil || !set.Allows(act) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	return set, true
}

// ---- query parsing ----

// listQuery parses the whitelisted query keys page/per_page (v11 Pagination:
// page ∈ [1, 1e9], per_page ∈ [1, 100], defaults 1/20). Any unknown key or
// present-but-invalid value is 422.
func (a *Api) listQuery(c *gin.Context) (page, perPage int, ok bool) {
	page, perPage = defaultPage, defaultPerPage
	for key := range c.Request.URL.Query() {
		switch key {
		case "page", "per_page":
		default:
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
	}
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < pageMin || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < perPageMin || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// exportQuery parses the optional format query key of the export endpoint. Only
// the v11 format is supported (the v10 backend format is deliberately not
// restored), so any other value — including v10 — is 422; absent or "v11" is
// accepted. Any other query key is 422.
func (a *Api) exportQuery(c *gin.Context) bool {
	for key := range c.Request.URL.Query() {
		if key != "format" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return false
		}
	}
	if v, present := c.GetQuery("format"); present && v != "v11" {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	return true
}

// ---- response mapping ----

// writePaginated emits the v11 ApiResponse::paginated data shape
// {items, pagination:{page, per_page, total, total_pages}} inside the GVA
// success envelope.
func (a *Api) writePaginated(c *gin.Context, items any, page, perPage, total int) {
	totalPages := 0
	if perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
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

// writeServiceError maps the playerconfig service sentinel errors to v11 machine
// codes and HTTP statuses (not_found → 404, validation_failed and the three
// *code_duplicate / *in_use pairs → 422, unknown → 500 internal_error).
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch code := pc.Code(err); code {
	case pc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, code, "参数校验失败")
	case pc.CodeNotFound:
		a.writeError(c, http.StatusNotFound, code, "资源不存在")
	case pc.CodePlayerCodeDuplicate, pc.CodePlayServerCodeDuplicate, pc.CodeDownloaderCodeDuplicate,
		pc.CodePlayerInUse, pc.CodePlayServerInUse, pc.CodeDownloaderInUse:
		a.writeError(c, http.StatusUnprocessableEntity, code, errMsg(code))
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// errMsg is the human-readable text for a known duplicate/in-use machine code.
func errMsg(code string) string {
	switch code {
	case pc.CodePlayerCodeDuplicate:
		return "播放器 code 已存在"
	case pc.CodePlayerInUse:
		return "播放器仍被影片线路引用"
	case pc.CodePlayServerCodeDuplicate:
		return "播放服务器 code 已存在"
	case pc.CodePlayServerInUse:
		return "播放服务器仍被影片线路引用"
	case pc.CodeDownloaderCodeDuplicate:
		return "下载器 code 已存在"
	case pc.CodeDownloaderInUse:
		return "下载器仍被影片线路引用"
	default:
		return "操作失败"
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors the sibling
// auditrules / batchplayer / cmsadmin adapters).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
