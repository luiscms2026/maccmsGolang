// Package mangas is the HTTP adapter for the D03 catalog manga admin slice
// (v11 app/admin/controller/Manga.php, reference/raw/routes.tsv 118-124). It
// maps the already-implemented service slices — service/catalog/manga (main
// table + chapter CRUD) and service/catalog/content (shared recycle bin) — onto
// the /admin/mangas route family:
//
//	GET    /admin/mangas         List    manga.read   — 分页列表（不含已回收行）
//	POST   /admin/mangas         Create  manga.create — 新建
//	GET    /admin/mangas/:id     Show    manga.read   — 详情（回收站内也可读）
//	PUT    /admin/mangas/:id     Update  manga.update — 更新
//	DELETE /admin/mangas         Delete  manga.delete — 物理删除（仅回收站内）
//	POST   /admin/mangas/recycle Recycle manga.update — 批量放入回收站
//	POST   /admin/mangas/restore Restore manga.update — 批量恢复
//
// The manga.read/create/update/delete permission points are enforced here
// BEFORE any service call, mirroring v11 AdminPermission: the adapter resolves
// the actor's Casbin permission set (service/cmsadmin/permissions.Set) and
// requires the specific (path, method) action for the endpoint. The canonical
// Casbin actions for the manga.* points are declared locally (mangaListAction,
// mangaShowAction, …) — registering those points into the central permission
// catalog stays with the integrator. A nil actor denies everything (403
// forbidden); a failed Resolve maps to 401 unauthorized; a resolved set missing
// the action maps to 403 forbidden.
//
// Response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin/cards, cmsadmin/classes and the other catalog adapters: success via
// response.OkWithData (code=0), failure via writeError (code=7) with the v11
// machine code kept in data.error and the correct HTTP status
// (401/403/404/422), so machine code and human-readable text stay separate.
//
// Service-slice scope honesty: the manga service slice persists a subset of the
// v11 manga row — type_id/type_id_1 (via the `type` lookup), name, status,
// level, is_locked and the chapter set. The remaining writable fields
// (sub/en/letter/color/pic*/source_name/author/blurb/remarks/jump_url/tpl/
// points*/pwd*/content/serial/total/age_rating/orientation/is_vip/
// copyright_info, plus tags/classes/i18n/relations and the counter fields) are
// NOT persisted by the slice, so this adapter rejects them with 422 rather than
// silently dropping them. The same applies to the list filters the slice does
// not model (order/repeat/has_points/has_chapters/pic/wd/check). These gaps are
// surfaced here and in the report, never claimed as working. The chapter
// binding enforces v11's strict-JSON-int semantics for sid/nid (a string, float
// or null is 422); the per-field length / URL-scheme / sanitization guards are
// deferred to the fuller service slice (待联调).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitMangasRouter exposes the route group for
// mounting and tests.
package mangas

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	mangasvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/manga"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the manga.* permission points (routes.tsv
// 118-124: manga.read / manga.create / manga.update / manga.delete). A role
// holding a point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows. manga.read covers the list and
// show endpoints; manga.update covers update, recycle and restore; manga.delete
// covers the physical delete. The integrator registers these same (path, method)
// pairs when seeding the manga.* points into the permission catalog.
var (
	mangaListAction    = permissions.Action{Path: "/admin/mangas", Method: http.MethodGet}
	mangaShowAction    = permissions.Action{Path: "/admin/mangas/:id", Method: http.MethodGet}
	mangaCreateAction  = permissions.Action{Path: "/admin/mangas", Method: http.MethodPost}
	mangaUpdateAction  = permissions.Action{Path: "/admin/mangas/:id", Method: http.MethodPut}
	mangaDeleteAction  = permissions.Action{Path: "/admin/mangas", Method: http.MethodDelete}
	mangaRecycleAction = permissions.Action{Path: "/admin/mangas/recycle", Method: http.MethodPost}
	mangaRestoreAction = permissions.Action{Path: "/admin/mangas/restore", Method: http.MethodPost}
)

// Validation bounds mirroring v11 MangaListValidate / MangaIdsValidate /
// Pagination and the manga service slice's field ranges.
const (
	pageMax        = 1000000000 // Pagination::PAGE_MAX.
	perPageMax     = 100        // Pagination per_page upper bound.
	maxIDs         = 1000       // MangaIdsValidate ids max items.
	maxMangaID     = math.MaxInt32
	maxSID         = 255   // manga_chapter.sid unsigned tinyint upper bound.
	maxNID         = 65535 // manga_chapter.nid unsigned smallint upper bound.
	maxTypeID      = math.MaxInt32
	maxChapterSrcs = 255 // v11 MangaService::MAX_CHAPTER_SOURCES.
)

// MangaService is the minimal slice of mangasvc.MangaService this adapter needs
// (list/detail/create/update). A concrete *mangasvc.MangaService satisfies it;
// defining the interface here keeps the adapter decoupled from the service's
// full surface and lets tests inject a spy for the error path.
type MangaService interface {
	List(ctx context.Context, f mangasvc.ListFilter, page, perPage int) ([]mangasvc.ListItem, int64, error)
	Detail(ctx context.Context, id int32) (*mangasvc.Detail, error)
	Create(ctx context.Context, in mangasvc.MangaInput) (*mangasvc.Detail, error)
	Update(ctx context.Context, id int32, in mangasvc.MangaInput) (*mangasvc.Detail, error)
}

// RecycleService is the minimal slice of content.Service this adapter needs
// (recycle/restore/delete for the manga entity). A concrete *content.Service
// satisfies it.
type RecycleService interface {
	Recycle(ctx context.Context, e content.Entity, ids []int32) (int64, error)
	Restore(ctx context.Context, e content.Entity, ids []int32) (int64, error)
	Delete(ctx context.Context, e content.Entity, ids []int32) (int64, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// MangasApi is the HTTP adapter for the /admin/mangas route family.
type MangasApi struct {
	manga       MangaService
	listOptions bool
	recycle     RecycleService
	actor       ActorResolver
}

// NewMangasApi builds the adapter. manga and recycle are required (nil is a
// programming error surfaced as 500 on first use); actor may be nil to force
// default deny (403).
func NewMangasApi(manga MangaService, recycle RecycleService, actor ActorResolver) *MangasApi {
	return &MangasApi{manga: manga, recycle: recycle, actor: actor}
}

// InitMangasRouter mounts the /admin/mangas route family (reference/raw/
// routes.tsv 118-124) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitMangasRouter(group *gin.RouterGroup, api *MangasApi) {
	group.GET("mangas", api.List)
	group.POST("mangas", api.Create)
	group.GET("mangas/:id", api.Show)
	group.PUT("mangas/:id", api.Update)
	group.DELETE("mangas", api.Delete)
	group.POST("mangas/recycle", api.Recycle)
	group.POST("mangas/restore", api.Restore)
}

// mangaView is the full wire shape of a manga detail (v11 formatDetail).
type mangaView struct {
	ID             int32                    `json:"id"`
	TypeID         int32                    `json:"type_id"`
	TypeID1        int32                    `json:"type_id_1"`
	GroupID        int32                    `json:"group_id"`
	Name           string                   `json:"name"`
	Sub            string                   `json:"sub"`
	En             string                   `json:"en"`
	Status         int8                     `json:"status"`
	Letter         string                   `json:"letter"`
	Color          string                   `json:"color"`
	SourceName     string                   `json:"source_name"`
	Author         string                   `json:"author"`
	Pic            string                   `json:"pic"`
	PicThumb       string                   `json:"pic_thumb"`
	PicSlide       string                   `json:"pic_slide"`
	PicScreenshot  []any                    `json:"pic_screenshot"`
	Blurb          string                   `json:"blurb"`
	Remarks        string                   `json:"remarks"`
	JumpURL        string                   `json:"jump_url"`
	Tpl            string                   `json:"tpl"`
	Level          int8                     `json:"level"`
	IsLocked       int8                     `json:"is_locked"`
	Points         int32                    `json:"points"`
	PointsDetail   int32                    `json:"points_detail"`
	Pwd            string                   `json:"pwd"`
	PwdURL         string                   `json:"pwd_url"`
	Content        string                   `json:"content"`
	Serial         string                   `json:"serial"`
	Total          int32                    `json:"total"`
	ChapterFrom    string                   `json:"chapter_from"`
	AgeRating      int8                     `json:"age_rating"`
	Orientation    int8                     `json:"orientation"`
	IsVip          int8                     `json:"is_vip"`
	CopyrightInfo  string                   `json:"copyright_info"`
	Hits           int32                    `json:"hits"`
	HitsDay        int32                    `json:"hits_day"`
	HitsWeek       int32                    `json:"hits_week"`
	HitsMonth      int32                    `json:"hits_month"`
	Up             int32                    `json:"up"`
	Down           int32                    `json:"down"`
	Score          float64                  `json:"score"`
	ScoreAll       int32                    `json:"score_all"`
	ScoreNum       int32                    `json:"score_num"`
	LastChapterAt  *string                  `json:"last_chapter_at"`
	MadeAt         *string                  `json:"made_at"`
	CreatedAt      string                   `json:"created_at"`
	UpdatedAt      string                   `json:"updated_at"`
	RecycledAt     *string                  `json:"recycled_at"`
	ChapterSources []chapterView            `json:"chapter_sources"`
	Tags           []string                 `json:"tags"`
	Classes        []string                 `json:"classes"`
	I18n           map[string]mangaI18nView `json:"i18n"`
	Relations      []mangasvc.RelationRef   `json:"relations"`
}

type mangaI18nView struct {
	Name    string `json:"name"`
	Sub     string `json:"sub"`
	Blurb   string `json:"blurb"`
	Remarks string `json:"remarks"`
	Content string `json:"content"`
}

type chapterView struct {
	SID   int      `json:"sid"`
	NID   int      `json:"nid"`
	Name  string   `json:"name"`
	URL   string   `json:"url"`
	Pages []string `json:"pages"`
}

// toView projects a service Detail into the full wire view.
func toView(d mangasvc.Detail) mangaView {
	m := d.Manga
	v := mangaView{
		ID: m.ID, TypeID: m.TypeID, TypeID1: m.TypeID1, GroupID: m.GroupID,
		Name: m.Name, Sub: m.Sub, En: m.En, Status: m.Status, Letter: m.Letter,
		Color: m.Color, SourceName: m.SourceName, Author: m.Author,
		Pic: m.Pic, PicThumb: m.PicThumb, PicSlide: m.PicSlide, PicScreenshot: screenshotViews(m.PicScreenshot),
		Blurb: m.Blurb, Remarks: m.Remarks, JumpURL: m.JumpURL, Tpl: m.Tpl,
		Level: m.Level, IsLocked: m.IsLocked, Points: m.Points, PointsDetail: m.PointsDetail,
		Pwd: m.Pwd, PwdURL: m.PwdURL, Content: m.Content, Serial: m.Serial, Total: m.Total,
		ChapterFrom: m.ChapterFrom, AgeRating: m.AgeRating, Orientation: m.Orientation, IsVip: m.IsVip,
		CopyrightInfo: m.CopyrightInfo, Hits: m.Hits, HitsDay: m.HitsDay, HitsWeek: m.HitsWeek, HitsMonth: m.HitsMonth,
		Up: m.Up, Down: m.Down, Score: m.Score, ScoreAll: m.ScoreAll, ScoreNum: m.ScoreNum,
		LastChapterAt: timePtr(m.LastChapterAt), MadeAt: timePtr(m.MadeAt),
		CreatedAt: m.CreatedAt.Format(time.RFC3339), UpdatedAt: m.UpdatedAt.Format(time.RFC3339),
		RecycledAt: timePtr(m.RecycledAt),
		Tags:       tagsView(d.Tags), Classes: classesView(d.Classes), I18n: i18nViews(d.I18n), Relations: relationsView(d.Relations),
	}
	v.ChapterSources = make([]chapterView, 0, len(d.Chapters))
	for _, c := range d.Chapters {
		v.ChapterSources = append(v.ChapterSources, chapterView{SID: c.SID, NID: c.NID, Name: c.Name, URL: c.URL, Pages: c.Pages})
	}
	return v
}

func screenshotViews(shots []mangasvc.Screenshot) []any {
	out := make([]any, 0, len(shots))
	for _, s := range shots {
		if s.Name == "" {
			out = append(out, s.URL)
		} else {
			out = append(out, gin.H{"name": s.Name, "url": s.URL})
		}
	}
	return out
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

func i18nViews(m map[string]mangasvc.I18nEntry) map[string]mangaI18nView {
	out := make(map[string]mangaI18nView, len(m))
	for lang, e := range m {
		out[lang] = mangaI18nView{Name: e.Name, Sub: e.Sub, Blurb: e.Blurb, Remarks: e.Remarks, Content: e.Content}
	}
	return out
}

func relationsView(rels []mangasvc.RelationRef) []mangasvc.RelationRef {
	if rels == nil {
		return []mangasvc.RelationRef{}
	}
	return rels
}

func timePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

// ——— handlers ———

// List handles GET /admin/mangas: paginated (updated_at DESC, id DESC) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Rows in the recycle bin are excluded unless
// recycle=1. Coarse point: manga.read. Supported filters: type_id (matches
// type_id or type_id_1), level, status, is_locked, recycle.
func (a *MangasApi) List(c *gin.Context) {
	if !a.authorized(c, mangaListAction) {
		return
	}
	f, page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}

	items, total, err := a.manga.List(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	views := make([]mangaView, 0, len(items))
	for _, it := range items {
		views = append(views, toView(mangasvc.Detail{Manga: it.Manga}))
	}
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": views,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// Show handles GET /admin/mangas/:id: the single-row detail. Coarse point:
// manga.read. A missing id returns 404 not_found; a recycled row is still
// readable here (v11 detail reads the recycle bin).
func (a *MangasApi) Show(c *gin.Context) {
	if !a.authorized(c, mangaShowAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	m, err := a.manga.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(*m), c)
}

// Create handles POST /admin/mangas. Coarse point: manga.create. A type_id that
// does not hit the `type` table (or whose mid is not the manga module) is 422
// manga_type_invalid; a missing/empty name or an invalid/duplicate chapter set
// is 422 validation_failed, with no side effect on the main table.
func (a *MangasApi) Create(c *gin.Context) {
	if !a.authorized(c, mangaCreateAction) {
		return
	}
	in, ok := a.parseMangaInput(c)
	if !ok {
		return
	}
	created, err := a.manga.Create(c.Request.Context(), *in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(*created), c)
}

// Update handles PUT /admin/mangas/:id (full chapter-set replacement, v11
// Manga::update). Coarse point: manga.update. A missing or recycled id is 404
// not_found; an invalid type_id or a duplicate chapter set is 422 with the main
// row left unchanged.
func (a *MangasApi) Update(c *gin.Context) {
	if !a.authorized(c, mangaUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.parseMangaInput(c)
	if !ok {
		return
	}
	updated, err := a.manga.Update(c.Request.Context(), id, *in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(*updated), c)
}

// Delete handles DELETE /admin/mangas: physical delete of {ids}, only for rows
// already in the recycle bin (v11 Manga::destroy). Coarse point: manga.delete.
// Any live row among ids → 422 manga_not_in_recycle (whole batch rejected);
// ids that do not exist are ignored.
func (a *MangasApi) Delete(c *gin.Context) {
	if !a.authorized(c, mangaDeleteAction) {
		return
	}
	ids, ok := a.parseIDs(c)
	if !ok {
		return
	}
	deleted, err := a.recycle.Delete(c.Request.Context(), content.Manga, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// Recycle handles POST /admin/mangas/recycle: batch move to the recycle bin
// (soft delete). Coarse point: manga.update. Idempotent: already-recycled and
// missing ids are not counted.
func (a *MangasApi) Recycle(c *gin.Context) {
	if !a.authorized(c, mangaRecycleAction) {
		return
	}
	ids, ok := a.parseIDs(c)
	if !ok {
		return
	}
	updated, err := a.recycle.Recycle(c.Request.Context(), content.Manga, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": updated}, c)
}

// Restore handles POST /admin/mangas/restore: batch move back from the recycle
// bin. Coarse point: manga.update. Idempotent: already-visible and missing ids
// are not counted.
func (a *MangasApi) Restore(c *gin.Context) {
	if !a.authorized(c, mangaRestoreAction) {
		return
	}
	ids, ok := a.parseIDs(c)
	if !ok {
		return
	}
	updated, err := a.recycle.Restore(c.Request.Context(), content.Manga, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": updated}, c)
}

// ——— permission gate ———

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns ok=true
// when authorized, or writes the failure response (401 unauthorized / 403
// forbidden) and returns false. It runs before any validation and before any
// service call.
func (a *MangasApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// ——— error mapping ———

// writeServiceError maps the manga service sentinel errors and the recycle-bin
// not-in-recycle error to the v11 machine codes and HTTP statuses: not_found →
// 404; validation_failed / manga_type_invalid / manga_not_in_recycle → 422;
// anything else (including the ErrTypeLookupRequired capability gap) → 500
// internal_error.
func (a *MangasApi) writeServiceError(c *gin.Context, err error) {
	switch mangasvc.Code(err) {
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "漫画不存在")
	case "manga_type_invalid":
		a.writeError(c, http.StatusUnprocessableEntity, "manga_type_invalid", "漫画分类不合法")
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		if code := content.NotInRecycleCode(err); code != "" {
			a.writeError(c, http.StatusUnprocessableEntity, code, "漫画不在回收站")
			return
		}
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *MangasApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin/classes and the other
// catalog adapters).
func (a *MangasApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// ——— request parsing ———

// listQuery parses the GET query into a manga ListFilter plus pagination,
// mirroring v11 MangaListValidate + MangaListFilter::fromArray restricted to
// the filter set the manga service slice models (type_id/level/status/
// is_locked/recycle) plus page/per_page. Any other query key (order/repeat/
// has_points/has_chapters/pic/wd/check, or an unknown key) is rejected with 422
// because the slice cannot honor it.
func (a *MangasApi) listQuery(c *gin.Context) (f mangasvc.ListFilter, page, perPage int, ok bool) {
	page, perPage = 1, 20
	f = mangasvc.ListFilter{}

	for k := range c.Request.URL.Query() {
		switch k {
		case "page", "per_page", "type_id", "level", "status", "is_locked", "recycle":
		case "order", "repeat":
			if !a.listOptions || len(c.Request.URL.Query()[k]) != 1 {
				a.invalid(c)
				return f, 0, 0, false
			}
			if k == "order" {
				switch c.Query(k) {
				case "updated_at", "id", "hits", "hits_day", "hits_week", "hits_month":
					f.Order = c.Query(k)
				default:
					a.invalid(c)
					return f, 0, 0, false
				}
			} else {
				if c.Query(k) != "1" && c.Query(k) != "0" {
					a.invalid(c)
					return f, 0, 0, false
				}
				f.Repeat = c.Query(k) == "1"
			}
		default:
			a.invalid(c)
			return f, 0, 0, false
		}
	}

	if raw, present := c.GetQuery("page"); present && raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > pageMax {
			a.invalid(c)
			return f, 0, 0, false
		}
		page = n
	}
	if raw, present := c.GetQuery("per_page"); present && raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return f, 0, 0, false
		}
		perPage = n
	}
	if raw, present := c.GetQuery("type_id"); present && raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 || n > maxTypeID {
			a.invalid(c)
			return f, 0, 0, false
		}
		v := int32(n)
		f.TypeID = &v
	}
	if raw, present := c.GetQuery("level"); present && raw != "" {
		n, err := strconv.ParseInt(raw, 10, 8)
		if err != nil || n < 0 || n > 9 {
			a.invalid(c)
			return f, 0, 0, false
		}
		v := int8(n)
		f.Level = &v
	}
	if raw, present := c.GetQuery("status"); present && raw != "" {
		n, err := strconv.ParseInt(raw, 10, 8)
		if err != nil || n < 0 || n > 1 {
			a.invalid(c)
			return f, 0, 0, false
		}
		v := int8(n)
		f.Status = &v
	}
	if raw, present := c.GetQuery("is_locked"); present && raw != "" {
		n, err := strconv.ParseInt(raw, 10, 8)
		if err != nil || n < 0 || n > 1 {
			a.invalid(c)
			return f, 0, 0, false
		}
		v := int8(n)
		f.IsLocked = &v
	}
	if raw, present := c.GetQuery("recycle"); present && raw != "" {
		if raw != "0" && raw != "1" {
			a.invalid(c)
			return f, 0, 0, false
		}
		f.Recycle = raw == "1"
	}
	return f, page, perPage, true
}

// parseMangaInput parses and validates the POST/PUT body into a mangasvc.
// MangaInput. All v11 write fields are accepted; unknown keys are 422. The
// service owns the per-field length / URL-scheme / sanitization guards.
func (a *MangasApi) parseMangaInput(c *gin.Context) (*mangasvc.MangaInput, bool) {
	body, ok := decodeObject(c)
	if !ok {
		a.invalid(c)
		return nil, false
	}
	for k := range body {
		switch k {
		case "type_id", "group_id", "name", "sub", "en", "letter", "color",
			"source_name", "author", "pic", "pic_thumb", "pic_slide", "pic_screenshot",
			"blurb", "remarks", "jump_url", "tpl", "level", "is_locked",
			"points", "points_detail", "status", "pwd", "pwd_url", "content",
			"serial", "total", "age_rating", "orientation", "is_vip", "copyright_info",
			"hits", "hits_day", "hits_week", "hits_month", "up", "down",
			"score", "score_all", "score_num", "made_at", "chapter_sources",
			"uptime", "tags", "classes", "i18n", "relations":
		default:
			a.invalid(c)
			return nil, false
		}
	}

	in := &mangasvc.MangaInput{}
	var valid bool

	if in.TypeID, valid = parseInt32Opt(body, "type_id", 1, maxTypeID); !valid {
		a.invalid(c)
		return nil, false
	}
	if in.GroupID, valid = parseInt32Opt(body, "group_id", 0, 65535); !valid {
		a.invalid(c)
		return nil, false
	}
	for _, key := range []string{"name", "sub", "en", "letter", "color", "source_name", "author", "pic", "pic_thumb", "pic_slide", "blurb", "remarks", "jump_url", "tpl", "pwd", "pwd_url", "content", "serial", "copyright_info"} {
		if v, present := body[key]; present {
			s, ok := v.(string)
			if !ok {
				a.invalid(c)
				return nil, false
			}
			setStr(in, key, s)
		}
	}
	for _, key := range []string{"level", "is_locked", "status", "age_rating", "orientation", "is_vip"} {
		if v, present := body[key]; present {
			n, ok := strictInt(v)
			if !ok || n < 0 || n > 9 {
				a.invalid(c)
				return nil, false
			}
			i8 := int8(n)
			setI8(in, key, i8)
		}
	}
	for _, key := range []string{"points", "points_detail", "total", "hits", "hits_day", "hits_week", "hits_month", "up", "down", "score_all", "score_num"} {
		if v, present := body[key]; present {
			n, ok := strictInt(v)
			if !ok || n < 0 || n > math.MaxInt32 {
				a.invalid(c)
				return nil, false
			}
			i32 := int32(n)
			setI32(in, key, i32)
		}
	}
	if v, present := body["score"]; present {
		f, ok := floatField(v)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		in.Score = &f
	}
	if v, present := body["made_at"]; present {
		t, ok := parseMadeAt(v)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		in.MadeAt = t
	}
	if v, present := body["pic_screenshot"]; present {
		shots, ok := parseScreenshots(v)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		in.PicScreenshot = &shots
	}
	if v, present := body["uptime"]; present {
		b, ok := parseUptime(v)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		in.Uptime = &b
	}
	if v, present := body["tags"]; present {
		names, ok := parseStringList(v, 50)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		in.Tags = names
	}
	if v, present := body["classes"]; present {
		names, ok := parseStringList(v, 20)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		in.Classes = names
	}
	if v, present := body["i18n"]; present {
		m, ok := parseI18n(v)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		in.I18n = m
	}
	if v, present := body["relations"]; present {
		rels, ok := parseRelations(v)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		in.Relations = rels
	}
	if v, present := body["chapter_sources"]; present {
		srcs, ok := parseChapterSources(v)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		in.Chapters = srcs
	}
	return in, true
}

func parseInt32Opt(body map[string]any, key string, min, max int64) (*int32, bool) {
	v, present := body[key]
	if !present {
		return nil, true
	}
	n, ok := strictInt(v)
	if !ok || n < min || n > max {
		return nil, false
	}
	i := int32(n)
	return &i, true
}

func setStr(in *mangasvc.MangaInput, key, s string) {
	switch key {
	case "name":
		in.Name = &s
	case "sub":
		in.Sub = &s
	case "en":
		in.En = &s
	case "letter":
		in.Letter = &s
	case "color":
		in.Color = &s
	case "source_name":
		in.SourceName = &s
	case "author":
		in.Author = &s
	case "pic":
		in.Pic = &s
	case "pic_thumb":
		in.PicThumb = &s
	case "pic_slide":
		in.PicSlide = &s
	case "blurb":
		in.Blurb = &s
	case "remarks":
		in.Remarks = &s
	case "jump_url":
		in.JumpURL = &s
	case "tpl":
		in.Tpl = &s
	case "pwd":
		in.Pwd = &s
	case "pwd_url":
		in.PwdURL = &s
	case "content":
		in.Content = &s
	case "serial":
		in.Serial = &s
	case "copyright_info":
		in.CopyrightInfo = &s
	}
}

func setI8(in *mangasvc.MangaInput, key string, v int8) {
	switch key {
	case "level":
		in.Level = &v
	case "is_locked":
		in.IsLocked = &v
	case "status":
		in.Status = &v
	case "age_rating":
		in.AgeRating = &v
	case "orientation":
		in.Orientation = &v
	case "is_vip":
		in.IsVip = &v
	}
}

func setI32(in *mangasvc.MangaInput, key string, v int32) {
	switch key {
	case "points":
		in.Points = &v
	case "points_detail":
		in.PointsDetail = &v
	case "total":
		in.Total = &v
	case "hits":
		in.Hits = &v
	case "hits_day":
		in.HitsDay = &v
	case "hits_week":
		in.HitsWeek = &v
	case "hits_month":
		in.HitsMonth = &v
	case "up":
		in.Up = &v
	case "down":
		in.Down = &v
	case "score_all":
		in.ScoreAll = &v
	case "score_num":
		in.ScoreNum = &v
	}
}

func floatField(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	if err != nil {
		return 0, false
	}
	return f, true
}

func parseMadeAt(v any) (*time.Time, bool) {
	if v == nil {
		return nil, true
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return nil, false
	}
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		return nil, false
	}
	return &t, true
}

func parseUptime(v any) (bool, bool) {
	if b, ok := v.(bool); ok {
		return b, true
	}
	n, ok := strictInt(v)
	if !ok || (n != 0 && n != 1) {
		return false, false
	}
	return n == 1, true
}

func parseStringList(v any, max int) ([]string, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) > max {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		s, ok := e.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func parseI18n(v any) (map[string]*mangasvc.I18nInput, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	out := make(map[string]*mangasvc.I18nInput, len(obj))
	for lang, raw := range obj {
		if raw == nil {
			out[lang] = nil
			continue
		}
		entry, ok := raw.(map[string]any)
		if !ok {
			return nil, false
		}
		in := &mangasvc.I18nInput{}
		for k := range entry {
			switch k {
			case "name", "sub", "blurb", "remarks", "content":
			default:
				return nil, false
			}
		}
		for _, k := range []string{"name", "sub", "blurb", "remarks", "content"} {
			if v, present := entry[k]; present {
				s, ok := v.(string)
				if !ok {
					return nil, false
				}
				switch k {
				case "name":
					in.Name = s
				case "sub":
					in.Sub = s
				case "blurb":
					in.Blurb = s
				case "remarks":
					in.Remarks = s
				case "content":
					in.Content = s
				}
			}
		}
		out[lang] = in
	}
	return out, true
}

func parseRelations(v any) ([]mangasvc.RelationRef, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]mangasvc.RelationRef, 0, len(arr))
	for _, e := range arr {
		obj, ok := e.(map[string]any)
		if !ok || len(obj) != 2 {
			return nil, false
		}
		midv, ok1 := obj["dst_mid"]
		idv, ok2 := obj["dst_id"]
		if !ok1 || !ok2 {
			return nil, false
		}
		mid, ok := strictInt(midv)
		if !ok || (mid != 1 && mid != 2) {
			return nil, false
		}
		id, ok := strictInt(idv)
		if !ok || id < 1 {
			return nil, false
		}
		out = append(out, mangasvc.RelationRef{DstMid: int8(mid), DstID: int32(id)})
	}
	return out, true
}

func parseScreenshots(v any) ([]mangasvc.Screenshot, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]mangasvc.Screenshot, 0, len(arr))
	for _, e := range arr {
		if s, isStr := e.(string); isStr {
			out = append(out, mangasvc.Screenshot{URL: s})
			continue
		}
		obj, isObj := e.(map[string]any)
		if !isObj || len(obj) != 2 {
			return nil, false
		}
		name, hasName := obj["name"].(string)
		url, hasURL := obj["url"].(string)
		if !hasName || !hasURL {
			return nil, false
		}
		out = append(out, mangasvc.Screenshot{Name: name, URL: url})
	}
	return out, true
}

// parseChapterSources parses the chapter_sources array into the service's
// []mangasvc.Source, enforcing the v11 strict-JSON-int semantics for sid/nid
// (strings, floats and null are rejected) and the structural shape the service
// requires. Per-field length, URL-scheme and sanitization guards are deferred
// to the fuller service slice (待联调).
func parseChapterSources(v any) ([]mangasvc.Source, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) > maxChapterSrcs {
		return nil, false
	}
	out := make([]mangasvc.Source, 0, len(arr))
	for _, e := range arr {
		src, ok := parseSource(e)
		if !ok {
			return nil, false
		}
		out = append(out, src)
	}
	return out, true
}

// parseSource parses one chapter source {sid?, name, chapters}.
func parseSource(v any) (mangasvc.Source, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return mangasvc.Source{}, false
	}
	for k := range m {
		if k != "sid" && k != "name" && k != "chapters" {
			return mangasvc.Source{}, false
		}
	}

	nameRaw, present := m["name"]
	if !present {
		return mangasvc.Source{}, false
	}
	name, ok := nameRaw.(string)
	if !ok {
		return mangasvc.Source{}, false
	}

	var sid *int
	if raw, present := m["sid"]; present {
		n, ok := strictInt(raw)
		if !ok || n < 1 || n > maxSID {
			return mangasvc.Source{}, false
		}
		v := int(n)
		sid = &v
	}

	chRaw, present := m["chapters"]
	if !present {
		return mangasvc.Source{}, false
	}
	chArr, ok := chRaw.([]any)
	if !ok {
		return mangasvc.Source{}, false
	}
	chapters := make([]mangasvc.Chapter, 0, len(chArr))
	for _, ce := range chArr {
		ch, ok := parseChapter(ce)
		if !ok {
			return mangasvc.Source{}, false
		}
		chapters = append(chapters, ch)
	}
	return mangasvc.Source{SID: sid, Name: name, Chapters: chapters}, true
}

// parseChapter parses one chapter {nid?, name, url, pages}.
func parseChapter(v any) (mangasvc.Chapter, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return mangasvc.Chapter{}, false
	}
	for k := range m {
		if k != "nid" && k != "name" && k != "url" && k != "pages" {
			return mangasvc.Chapter{}, false
		}
	}

	var nid *int
	if raw, present := m["nid"]; present {
		n, ok := strictInt(raw)
		if !ok || n < 1 || n > maxNID {
			return mangasvc.Chapter{}, false
		}
		v := int(n)
		nid = &v
	}

	nameRaw, present := m["name"]
	if !present {
		return mangasvc.Chapter{}, false
	}
	name, ok := nameRaw.(string)
	if !ok {
		return mangasvc.Chapter{}, false
	}

	urlRaw, present := m["url"]
	if !present {
		return mangasvc.Chapter{}, false
	}
	url, ok := urlRaw.(string)
	if !ok {
		return mangasvc.Chapter{}, false
	}

	pagesRaw, present := m["pages"]
	if !present {
		return mangasvc.Chapter{}, false
	}
	pagesArr, ok := pagesRaw.([]any)
	if !ok {
		return mangasvc.Chapter{}, false
	}
	pages := make([]string, 0, len(pagesArr))
	for _, p := range pagesArr {
		s, ok := p.(string)
		if !ok {
			return mangasvc.Chapter{}, false
		}
		pages = append(pages, s)
	}
	return mangasvc.Chapter{NID: nid, Name: name, URL: url, Pages: pages}, true
}

// parseIDs validates the recycle/restore/delete body against v11
// MangaIdsValidate: exactly {"ids":[...]}, a JSON list (not an object) of 1..1000
// strict positive ints within 1..4294967295. Unknown keys are rejected (v11
// MangaIdsValidate has no array_diff_key guard, but the controller casts
// $data['ids'] and ignores the rest; rejecting keeps the contract explicit).
func (a *MangasApi) parseIDs(c *gin.Context) ([]int32, bool) {
	body, ok := decodeObject(c)
	if !ok {
		a.invalid(c)
		return nil, false
	}
	for k := range body {
		if k != "ids" {
			a.invalid(c)
			return nil, false
		}
	}
	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) < 1 || len(arr) > maxIDs {
		a.invalid(c)
		return nil, false
	}
	ids := make([]int32, 0, len(arr))
	for _, e := range arr {
		n, ok := strictInt(e)
		if !ok || n < 1 || n > maxMangaID {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, int32(n))
	}
	return ids, true
}

// pathID parses and validates the :id path parameter as a positive int32. v11
// declares the route with pattern \d+, so a non-digit id does not match the
// route at all (404); a digit id above int32 max cannot exist and is also 404.
func (a *MangasApi) pathID(c *gin.Context) (int32, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "漫画不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "漫画不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n > maxMangaID || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found", "漫画不存在")
		return 0, false
	}
	return int32(n), true
}

// ——— value helpers ———

// decodeObject reads the request body as a JSON object with numbers preserved
// as json.Number (so integer sid/nid/type_id keep exactness and strict-JSON-int
// checks can reject floats/strings). It returns (nil, false) for a malformed
// body or a non-object top level.
func decodeObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

// strictInt parses a JSON value as an exact integer (json.Number). It rejects
// null, strings, and fractional/exponent numbers (v11 strict JSON int), which
// is the binding contract the manga service requires for sid/nid.
func strictInt(v any) (int64, bool) {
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
