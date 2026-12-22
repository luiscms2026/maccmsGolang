// Package websites is the HTTP adapter for the D03 后台网址导航管理 slice
// (v11 app/admin/controller/Website.php, reference/raw/routes.tsv 424-446). It
// maps the already-implemented service slices — website (management CRUD
// List/Detail/Create/Update), content/recyclebin (shared RecycleBinService
// recycle/restore/delete) and websiterepeat (repeat-name dedupe) — onto the
// /admin/websites route family:
//
//	GET    /admin/websites                  List          website.read
//	GET    /admin/websites/:id              Show          website.read
//	POST   /admin/websites                  Create        website.create
//	PUT    /admin/websites/:id              Update        website.update
//	DELETE /admin/websites                  Delete        website.delete   — 物理删回收站行
//	POST   /admin/websites/recycle          Recycle       website.update
//	POST   /admin/websites/restore          Restore       website.update
//	POST   /admin/websites/repeat/delete    RepeatDelete  website.delete   — 重名去重
//
// Permission points follow v11 route.php:424-438 — website.read/create/update/
// delete. The canonical Casbin (path, method) actions for those points are
// declared here and enforced against the actor's permission set before any
// service call, mirroring v11 AdminPermission. The adapter maps the service's
// sentinel errors to the v11 machine codes (validation_failed,
// website_type_invalid, website_not_in_recycle, not_found), including the
// shared content/recyclebin RecycleBinService NotInRecycleError (the same
// website_not_in_recycle code) so the integrator may wire either the
// website-slice recycle service or the shared one without changing this
// adapter's error contract.
//
// The response envelope is the admin-side GVA envelope (code/data/msg),
// matching cmsadmin.ConfigApi / classes / types. This file does not register
// routes into the global router (shared wiring stays with the integrator);
// InitWebsitesRouter exposes the route group for mounting and tests.
//
// Service-slice scope honesty: the Go website service slice persists a subset
// of the v11 website row. Detail/Create/Update return the fields the slice
// models; the read-only counter columns (referer*/score/up/down/hits_at/
// referer_at) are absent, and tags/classes/i18n are empty because the slice
// does not resolve them (待联调). Create/Update accept the v11 top-level keys
// and validate them in the service; unknown keys (hits/referer/score/...)
// are rejected by the service with validation_failed. The repeat=1 list
// projection (v11 WebsiteService::list's listRepeatData branch) and the
// check-back-link / batch endpoints are out of scope for this adapter (see
// package doc gaps below), never claimed as working.
//
// Out of scope and left to other tasks / the integrator:
//   - POST /admin/websites/batch, GET /admin/websites/batch-tasks/:id and
//     POST /admin/websites/check-back-link (blocked on D16 task底座);
//   - the repeat=1 list projection (listRepeatData) — the service slice has no
//     repeat filter, so repeat=1 is surfaced as 500 internal_error rather than
//     silently returning the unfiltered list;
//   - cache/Meili/page-cache invalidation after writes (v11 fires it in
//     WebsiteService::save/afterPurge) and the own-disk image cleanup.
package websites

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/website"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/websiterepeat"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the website.* permission points (v11
// routes.tsv 424-438: website.read / website.create / website.update /
// website.delete). A role holding a point carries exactly these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows.
var (
	websiteListAction         = permissions.Action{Path: "/admin/websites", Method: http.MethodGet}
	websiteShowAction         = permissions.Action{Path: "/admin/websites/:id", Method: http.MethodGet}
	websiteCreateAction       = permissions.Action{Path: "/admin/websites", Method: http.MethodPost}
	websiteUpdateAction       = permissions.Action{Path: "/admin/websites/:id", Method: http.MethodPut}
	websiteDeleteAction       = permissions.Action{Path: "/admin/websites", Method: http.MethodDelete}
	websiteRecycleAction      = permissions.Action{Path: "/admin/websites/recycle", Method: http.MethodPost}
	websiteRestoreAction      = permissions.Action{Path: "/admin/websites/restore", Method: http.MethodPost}
	websiteRepeatDeleteAction = permissions.Action{Path: "/admin/websites/repeat/delete", Method: http.MethodPost}
)

// Validation bounds mirroring v11 WebsiteListValidate / WebsiteListFilter /
// WebsiteIdsValidate.
const (
	timeLayout = "2006-01-02 15:04:05"

	pageMin    = 1
	pageMax    = 1000000000 // Pagination::PAGE_MAX.
	perPageMin = 1
	perPageMax = 100

	maxIDs       = 1000       // WebsiteIdsValidate ids max items.
	maxWebsiteID = 4294967295 // website.id is integer unsigned.
	maxTypeID    = 65535      // website.type_id smallint unsigned.
	maxWD        = 100        // WebsiteListFilter wd max length.

	// strictUintQuery mirrors v11 WebsiteListFilter::isStrictUint: an unsigned
	// integer string without a leading zero (except "0" itself).
)

// allowedOrders mirrors v11 WebsiteListValidate's order enum.
var allowedOrders = map[string]bool{
	"updated_at": true, "id": true, "hits": true,
	"hits_day": true, "hits_week": true, "hits_month": true,
}

// allowedPic mirrors v11 WebsiteListFilter's pic enum.
var allowedPic = map[string]bool{"empty": true, "external": true, "sync_failed": true}

// errRepeatListUnsupported marks the repeat=1 list projection (v11
// WebsiteService::list's listRepeatData branch) as not implemented by the
// website service slice. It is a Go-side capability gap, not a v11 machine
// code; the handler surfaces it as 500 internal_error rather than silently
// returning the unfiltered list.
var errRepeatListUnsupported = errors.New("websites: repeat list projection not implemented")

// WebsiteCRUD is the minimal slice of website.Manager this adapter needs
// (List/Detail/Create/Update). A concrete *website.Manager satisfies it.
type WebsiteCRUD interface {
	List(ctx context.Context, f website.Filter, page, perPage int, order string) (*website.ListResult, error)
	Detail(ctx context.Context, id int32) (*website.Detail, error)
	Create(ctx context.Context, in website.Input) (*website.Detail, error)
	Update(ctx context.Context, id int32, in website.Input) (*website.Detail, error)
}

// WebsiteRecycle is the minimal slice of the shared content.RecycleBinService
// this adapter needs (Recycle/Restore/Delete against the website entity). A
// concrete *content.Service satisfies it; the entity is always content.Website
// (v11 RecycleBinService::recycle/restore/delete with the website table).
type WebsiteRecycle interface {
	Recycle(ctx context.Context, e content.Entity, ids []int32) (int64, error)
	Restore(ctx context.Context, e content.Entity, ids []int32) (int64, error)
	Delete(ctx context.Context, e content.Entity, ids []int32) (int64, error)
}

// WebsiteRepeat is the minimal slice of websiterepeat.Service this adapter
// needs (DeleteRepeats). A concrete *websiterepeat.Service satisfies it.
type WebsiteRepeat interface {
	DeleteRepeats(ctx context.Context, retain string) (websiterepeat.Result, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// WebsitesApi is the HTTP adapter for the /admin/websites route family.
type WebsitesApi struct {
	crud    WebsiteCRUD
	recycle WebsiteRecycle
	repeat  WebsiteRepeat
	actor   ActorResolver
}

// NewWebsitesApi builds the adapter. actor may be nil to force default deny
// (403); nil services are programming errors and will panic on first use.
func NewWebsitesApi(
	crud WebsiteCRUD,
	recycle WebsiteRecycle,
	repeat WebsiteRepeat,
	actor ActorResolver,
) *WebsitesApi {
	return &WebsitesApi{crud: crud, recycle: recycle, repeat: repeat, actor: actor}
}

// InitWebsitesRouter mounts the /admin/websites route family (reference/raw/
// routes.tsv 424-438) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitWebsitesRouter(group *gin.RouterGroup, api *WebsitesApi) {
	group.GET("websites", api.List)
	group.GET("websites/:id", api.Show)
	group.POST("websites", api.Create)
	group.PUT("websites/:id", api.Update)
	group.DELETE("websites", api.Delete)
	group.POST("websites/recycle", api.Recycle)
	group.POST("websites/restore", api.Restore)
	group.POST("websites/repeat/delete", api.RepeatDelete)
}

// ——— wire views (snake_case JSON matching v11 WebsiteService::detail/list) ———

// websiteView is the wire shape of a full website row (v11 detail / create /
// update return). It carries exactly the fields the website service slice
// models; the read-only counter columns (referer*/score/up/down/hits_at/
// referer_at) are absent and tags/classes/i18n are empty because the slice
// does not resolve them (待联调). pic_screenshot renders as [] (never null)
// and i18n as {} (never null), matching detail's empty-object/empty-array
// normalization.
type websiteView struct {
	ID            int32                      `json:"id"`
	TypeID        int32                      `json:"type_id"`
	TypeID1       int32                      `json:"type_id_1"`
	Name          string                     `json:"name"`
	Sub           string                     `json:"sub"`
	En            string                     `json:"en"`
	Status        int8                       `json:"status"`
	Letter        string                     `json:"letter"`
	Color         string                     `json:"color"`
	IsLocked      int8                       `json:"is_locked"`
	Sort          int32                      `json:"sort"`
	JumpURL       string                     `json:"jump_url"`
	Pic           string                     `json:"pic"`
	PicScreenshot []string                   `json:"pic_screenshot"`
	Logo          string                     `json:"logo"`
	Area          string                     `json:"area"`
	Lang          string                     `json:"lang"`
	Level         int8                       `json:"level"`
	Hits          int64                      `json:"hits"`
	HitsDay       int64                      `json:"hits_day"`
	HitsWeek      int64                      `json:"hits_week"`
	HitsMonth     int64                      `json:"hits_month"`
	Remarks       string                     `json:"remarks"`
	Tpl           string                     `json:"tpl"`
	Blurb         string                     `json:"blurb"`
	Content       string                     `json:"content"`
	MadeAt        *string                    `json:"made_at"`
	CreatedAt     string                     `json:"created_at"`
	UpdatedAt     string                     `json:"updated_at"`
	RecycledAt    *string                    `json:"recycled_at"`
	Tags          []string                   `json:"tags"`
	Classes       []string                   `json:"classes"`
	I18n          map[string]websiteI18nView `json:"i18n"`
}

// websiteI18nView is one language translation in the website detail view.
type websiteI18nView struct {
	Name     string `json:"name"`
	Sub      string `json:"sub"`
	Blurb    string `json:"blurb"`
	Content  string `json:"content"`
	Area     string `json:"area"`
	Language string `json:"language"`
	Tag      string `json:"tag"`
	Class    string `json:"class"`
	Remarks  string `json:"remarks"`
}

// toWebsiteView projects a service Detail into the wire view.
func toWebsiteView(d *website.Detail) websiteView {
	if d == nil {
		return websiteView{}
	}
	w := &d.Website
	shots := w.PicScreenshot
	if shots == nil {
		shots = []string{}
	}
	return websiteView{
		ID:            w.ID,
		TypeID:        w.TypeID,
		TypeID1:       w.TypeID1,
		Name:          w.Name,
		Sub:           w.Sub,
		En:            w.En,
		Status:        int8(w.Status),
		Letter:        w.Letter,
		Color:         w.Color,
		IsLocked:      w.IsLocked,
		Sort:          w.Sort,
		JumpURL:       w.JumpURL,
		Pic:           w.Pic,
		PicScreenshot: shots,
		Logo:          w.Logo,
		Area:          w.Area,
		Lang:          w.Lang,
		Level:         w.Level,
		Hits:          w.Hits,
		HitsDay:       w.HitsDay,
		HitsWeek:      w.HitsWeek,
		HitsMonth:     w.HitsMonth,
		Remarks:       w.Remarks,
		Tpl:           w.Tpl,
		Blurb:         w.Blurb,
		Content:       w.Content,
		MadeAt:        timePtr(w.MadeAt),
		CreatedAt:     w.CreatedAt.Format(timeLayout),
		UpdatedAt:     w.UpdatedAt.Format(timeLayout),
		RecycledAt:    timePtr(w.RecycledAt),
		Tags:          tagsView(d.Tags),
		Classes:       classesView(d.Classes),
		I18n:          i18nViews(d.I18n),
	}
}

func tagsView(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

func classesView(classes []string) []string {
	if classes == nil {
		return []string{}
	}
	return classes
}

func i18nViews(m map[string]website.I18nEntry) map[string]websiteI18nView {
	out := make(map[string]websiteI18nView, len(m))
	for lang, e := range m {
		out[lang] = websiteI18nView{Name: e.Name, Sub: e.Sub, Blurb: e.Blurb, Content: e.Content, Area: e.Area, Language: e.Language, Tag: e.Tag, Class: e.Class, Remarks: e.Remarks}
	}
	return out
}

// timePtr formats a nullable timestamp as a string, or nil for an absent
// timestamp (v11 detail emits the raw DB value: null stays null).
func timePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(timeLayout)
	return &s
}

// websiteListItemView is the wire shape of one list row (v11
// WebsiteService::list's field subset).
type websiteListItemView struct {
	ID         int32   `json:"id"`
	TypeID     int32   `json:"type_id"`
	TypeID1    int32   `json:"type_id_1"`
	Name       string  `json:"name"`
	En         string  `json:"en"`
	Status     int8    `json:"status"`
	Sort       int32   `json:"sort"`
	Level      int8    `json:"level"`
	IsLocked   int8    `json:"is_locked"`
	JumpURL    string  `json:"jump_url"`
	Pic        string  `json:"pic"`
	Hits       int64   `json:"hits"`
	HitsDay    int64   `json:"hits_day"`
	HitsWeek   int64   `json:"hits_week"`
	HitsMonth  int64   `json:"hits_month"`
	UpdatedAt  string  `json:"updated_at"`
	RecycledAt *string `json:"recycled_at"`
}

// toListItemView projects a service ListItem into the wire view.
func toListItemView(it website.ListItem) websiteListItemView {
	return websiteListItemView{
		ID:         it.ID,
		TypeID:     it.TypeID,
		TypeID1:    it.TypeID1,
		Name:       it.Name,
		En:         it.En,
		Status:     int8(it.Status),
		Sort:       it.Sort,
		Level:      it.Level,
		IsLocked:   it.IsLocked,
		JumpURL:    it.JumpURL,
		Pic:        it.Pic,
		Hits:       it.Hits,
		HitsDay:    it.HitsDay,
		HitsWeek:   it.HitsWeek,
		HitsMonth:  it.HitsMonth,
		UpdatedAt:  it.UpdatedAt.Format(timeLayout),
		RecycledAt: timePtr(it.RecycledAt),
	}
}

// ——— handlers ———

// List handles GET /admin/websites: the paginated website list. Coarse point:
// website.read. The v11 filter parameters (type_id/level/status→is_locked/
// audit→website.status/pic/wd/recycle) and pagination (page/per_page/order) are
// validated here; an unknown query key or an illegal value is 422
// validation_failed. The default scope excludes recycled rows (recycle=0).
func (a *WebsitesApi) List(c *gin.Context) {
	if _, ok := a.authorized(c, websiteListAction); !ok {
		return
	}
	q, ok := a.listQuery(c)
	if !ok {
		return
	}

	result, err := a.crud.List(c.Request.Context(), q.filter, q.page, q.perPage, q.order)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]websiteListItemView, 0, len(result.Items))
	for _, it := range result.Items {
		items = append(items, toListItemView(it))
	}
	totalPages := int64(0)
	if q.perPage > 0 {
		totalPages = (result.Total + int64(q.perPage) - 1) / int64(q.perPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        q.page,
			"per_page":    q.perPage,
			"total":       result.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// Show handles GET /admin/websites/:id: the single-website detail. Coarse
// point: website.read. A missing id returns 404 not_found.
func (a *WebsitesApi) Show(c *gin.Context) {
	if _, ok := a.authorized(c, websiteShowAction); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	detail, err := a.crud.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toWebsiteView(detail), c)
}

// Create handles POST /admin/websites. Coarse point: website.create. The body
// is decoded to raw JSON and handed to the service unchanged: the service
// reproduces v11 WebsiteService::save's unknown-key rejection and per-field
// rules (a missing/invalid type_id → 422 validation_failed, a type_id not in
// mid=11 → 422 website_type_invalid, a disallowed URL scheme → 422
// validation_failed).
func (a *WebsitesApi) Create(c *gin.Context) {
	if _, ok := a.authorized(c, websiteCreateAction); !ok {
		return
	}
	in, ok := a.decodeInput(c)
	if !ok {
		return
	}
	created, err := a.crud.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toWebsiteView(created), c)
}

// Update handles PUT /admin/websites/:id (partial merge, v11 WebsiteService::
// update). Coarse point: website.update. A missing or recycled id returns 404
// not_found; an illegal field or disallowed URL scheme returns 422
// validation_failed; an illegal type_id returns 422 website_type_invalid.
func (a *WebsitesApi) Update(c *gin.Context) {
	if _, ok := a.authorized(c, websiteUpdateAction); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	in, ok := a.decodeInput(c)
	if !ok {
		return
	}
	updated, err := a.crud.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toWebsiteView(updated), c)
}

// Delete handles DELETE /admin/websites (physical delete of recycle-bin rows,
// v11 WebsiteService::delete → RecycleBinService). Coarse point:
// website.delete. The body is {"ids":[...]} (1..1000 positive ints). If any id
// is an existing non-recycled row the whole batch is rejected with 422
// website_not_in_recycle; ids that do not exist are ignored. It returns
// {deleted: count}.
func (a *WebsitesApi) Delete(c *gin.Context) {
	if _, ok := a.authorized(c, websiteDeleteAction); !ok {
		return
	}
	ids, ok := a.idsBody(c)
	if !ok {
		return
	}
	count, err := a.recycle.Delete(c.Request.Context(), content.Website, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": count}, c)
}

// Recycle handles POST /admin/websites/recycle (v11 WebsiteService::recycle →
// RecycleBinService): set recycled_at on each non-recycled row among ids.
// Coarse point: website.update. It returns {updated: count}.
func (a *WebsitesApi) Recycle(c *gin.Context) {
	if _, ok := a.authorized(c, websiteRecycleAction); !ok {
		return
	}
	ids, ok := a.idsBody(c)
	if !ok {
		return
	}
	count, err := a.recycle.Recycle(c.Request.Context(), content.Website, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": count}, c)
}

// Restore handles POST /admin/websites/restore (v11 WebsiteService::restore →
// RecycleBinService): clear recycled_at on each recycled row among ids. Coarse
// point: website.update. It returns {updated: count}.
func (a *WebsitesApi) Restore(c *gin.Context) {
	if _, ok := a.authorized(c, websiteRestoreAction); !ok {
		return
	}
	ids, ok := a.idsBody(c)
	if !ok {
		return
	}
	count, err := a.recycle.Restore(c.Request.Context(), content.Website, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": count}, c)
}

// RepeatDelete handles POST /admin/websites/repeat/delete (v11
// WebsiteService::deleteRepeats): group the non-recycled websites by name and
// physically delete all but the min (retain="min") or max (retain="max") id of
// each duplicate group. Coarse point: website.delete. The body must be exactly
// {"retain":"min"|"max"}; an illegal body or retain is 422 validation_failed.
// It returns {deleted, groups}.
func (a *WebsitesApi) RepeatDelete(c *gin.Context) {
	if _, ok := a.authorized(c, websiteRepeatDeleteAction); !ok {
		return
	}
	retain, ok := a.repeatBody(c)
	if !ok {
		return
	}
	result, err := a.repeat.DeleteRepeats(c.Request.Context(), retain)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": result.Deleted, "groups": result.Groups}, c)
}

// ——— permission gate ———

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *WebsitesApi) authorized(c *gin.Context, action permissions.Action) (uint, bool) {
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

// writeServiceError maps the sentinel errors of the three service packages to
// the v11 machine codes and HTTP statuses: website (validation_failed/
// website_type_invalid/website_not_in_recycle/not_found), websiterepeat
// (validation_failed) and content/recyclebin (NotInRecycleError →
// website_not_in_recycle). Anything else (storage failure, capability gap) is
// 500 internal_error.
func (a *WebsitesApi) writeServiceError(c *gin.Context, err error) {
	// content/recyclebin RecycleBinService NotInRecycleError → <entity>_not_in_recycle.
	if code := content.NotInRecycleCode(err); code != "" {
		a.writeError(c, http.StatusUnprocessableEntity, code, "网址未进入回收站")
		return
	}
	switch website.Code(err) {
	case website.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	case website.CodeWebsiteTypeInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, "website_type_invalid", "网址分类不合法")
		return
	case website.CodeWebsiteNotInRecycle:
		a.writeError(c, http.StatusUnprocessableEntity, "website_not_in_recycle", "网址未进入回收站")
		return
	case website.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "网址不存在")
		return
	}
	if code := websiterepeat.Code(err); code != "" {
		a.writeError(c, http.StatusUnprocessableEntity, code, "参数校验失败")
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
}

// invalid writes the 422 validation_failed envelope.
func (a *WebsitesApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors cmsadmin.ConfigApi
// / classes / types).
func (a *WebsitesApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// ——— request parsing ———

// listQuery parses and validates the GET /admin/websites query parameters
// against v11 WebsiteListValidate + WebsiteListFilter. It returns the resolved
// service filter, pagination and order, or writes 422 and returns ok=false.
func (a *WebsitesApi) listQuery(c *gin.Context) (resolvedListQuery, bool) {
	q := resolvedListQuery{page: 1, perPage: 20, order: "updated_at"}

	// Unknown query keys are rejected (v11 WebsiteListFilter::fromArray's
	// allowed-keys gate); page/per_page/order/repeat are the controller-level
	// params handled separately.
	for k := range c.Request.URL.Query() {
		switch k {
		case "page", "per_page", "order", "repeat", "recycle",
			"type_id", "level", "status", "audit", "pic", "wd":
		default:
			a.invalid(c)
			return q, false
		}
	}

	if raw, present := c.GetQuery("page"); present {
		v, err := strconv.Atoi(raw)
		if err != nil || v < pageMin || v > pageMax {
			a.invalid(c)
			return q, false
		}
		q.page = v
	}
	if raw, present := c.GetQuery("per_page"); present {
		v, err := strconv.Atoi(raw)
		if err != nil || v < perPageMin || v > perPageMax {
			a.invalid(c)
			return q, false
		}
		q.perPage = v
	}
	if raw, present := c.GetQuery("order"); present {
		if !allowedOrders[raw] {
			a.invalid(c)
			return q, false
		}
		q.order = raw
	}

	// repeat is the v11 repeat=1 list projection (listRepeatData), which the
	// website service slice does not model. Validate it (0|1) for fidelity, and
	// surface repeat=1 as a capability gap rather than a silent unfiltered list.
	if raw, present := c.GetQuery("repeat"); present && raw != "" {
		if raw != "0" && raw != "1" {
			a.invalid(c)
			return q, false
		}
		if raw == "1" {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "重复网址列表暂未实现")
			return q, false
		}
	}

	if raw, present := c.GetQuery("recycle"); present && raw != "" {
		if raw != "0" && raw != "1" {
			a.invalid(c)
			return q, false
		}
		q.filter.Recycle = raw == "1"
	}

	if raw, present := c.GetQuery("type_id"); present && raw != "" {
		v, ok := strictUintQuery(raw)
		if !ok || v < 1 || v > maxTypeID {
			a.invalid(c)
			return q, false
		}
		id := int32(v)
		q.filter.TypeID = &id
	}
	if raw, present := c.GetQuery("level"); present && raw != "" {
		v, ok := strictUintQuery(raw)
		if !ok || v > 9 {
			a.invalid(c)
			return q, false
		}
		lv := int8(v)
		q.filter.Level = &lv
	}
	if raw, present := c.GetQuery("status"); present && raw != "" {
		v, ok := strictUintQuery(raw)
		if !ok || v > 1 {
			a.invalid(c)
			return q, false
		}
		lk := int8(v)
		q.filter.Locked = &lk
	}
	if raw, present := c.GetQuery("audit"); present && raw != "" {
		v, ok := strictUintQuery(raw)
		if !ok || v > 1 {
			a.invalid(c)
			return q, false
		}
		st := website.Status(v)
		q.filter.Audit = &st
	}
	if raw, present := c.GetQuery("pic"); present && raw != "" {
		if !allowedPic[raw] {
			a.invalid(c)
			return q, false
		}
		q.filter.Pic = raw
	}
	if raw, present := c.GetQuery("wd"); present {
		trimmed := strings.Trim(raw, " \t\n\r\x00\x0B")
		if utf8.RuneCountInString(trimmed) > maxWD || hasDisallowedChar(trimmed) {
			a.invalid(c)
			return q, false
		}
		q.filter.Wd = trimmed
	}

	return q, true
}

// resolvedListQuery is the parsed List query: the service filter plus
// pagination and order.
type resolvedListQuery struct {
	filter  website.Filter
	page    int
	perPage int
	order   string
}

// decodeInput decodes the request body into the service's raw-message Input
// (v11 WebsiteService::save's per-field rules run on the raw values). A
// malformed or non-object body is 422 validation_failed.
func (a *WebsitesApi) decodeInput(c *gin.Context) (website.Input, bool) {
	dec := json.NewDecoder(c.Request.Body)
	var raw map[string]json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		a.invalid(c)
		return nil, false
	}
	if raw == nil {
		raw = map[string]json.RawMessage{}
	}
	return website.Input(raw), true
}

// idsBody parses and validates the DELETE/recycle/restore body {"ids":[...]}
// against v11 WebsiteIdsValidate: ids required, a JSON list (not an object) of
// 1..1000 strict positive ints within 1..4294967295. Unknown keys are ignored
// (v11 WebsiteIdsValidate declares no array_diff_key gate).
func (a *WebsitesApi) idsBody(c *gin.Context) ([]int32, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		a.invalid(c)
		return nil, false
	}
	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return nil, false
	}
	arr, isList := raw.([]any)
	if !isList || len(arr) < 1 || len(arr) > maxIDs {
		a.invalid(c)
		return nil, false
	}
	ids := make([]int32, 0, len(arr))
	for _, e := range arr {
		n, isInt := intField(e)
		if !isInt || n < 1 || n > maxWebsiteID {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, int32(n))
	}
	return ids, true
}

// repeatBody parses and validates the repeat/delete body (v11 Website::
// deleteRepeats): exactly the `retain` key and a string value. The retain
// value itself (min|max) is validated by the websiterepeat service.
func (a *WebsitesApi) repeatBody(c *gin.Context) (string, bool) {
	dec := json.NewDecoder(c.Request.Body)
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		a.invalid(c)
		return "", false
	}
	if len(body) != 1 {
		a.invalid(c)
		return "", false
	}
	raw, present := body["retain"]
	if !present {
		a.invalid(c)
		return "", false
	}
	s, isStr := raw.(string)
	if !isStr {
		a.invalid(c)
		return "", false
	}
	return s, true
}

// idParam parses the :id path parameter as a positive int32. v11 constrains
// :id to `\d+`, so a non-numeric / empty / zero id never matches and surfaces
// as 404 not_found.
func (a *WebsitesApi) idParam(c *gin.Context) (int32, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "网址不存在")
		return 0, false
	}
	return int32(n), true
}

// ——— value helpers ———

// strictUintQuery mirrors v11 WebsiteListFilter::isStrictUint on a query
// string: non-empty, all ASCII digits, no leading zero (except "0" itself).
func strictUintQuery(s string) (int64, bool) {
	if s == "" || !isDigits(s) {
		return 0, false
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// intField parses a JSON value as an exact integer (json.Number). ok=false when
// the value is not a JSON number or has a fractional part.
func intField(v any) (int64, bool) {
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

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for the wd
// single-line field (same rule as the website slice's guard: ASCII controls,
// Unicode line/paragraph separators and Cf format characters except ZWNJ/ZWJ/
// soft hyphen).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}
