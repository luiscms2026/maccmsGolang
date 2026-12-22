// Package arts is the HTTP adapter for the D03 后台文章管理 slice
// (v11 app/admin/controller/Art.php, reference/raw/routes.tsv 105-111). It maps
// the already-implemented service slices — service/catalog/art
// (List/Detail/Create/Update on the main `art` table) and
// service/catalog/content (the shared RecycleBinService Recycle/Restore/Delete)
// — to the /admin/arts route family:
//
//	GET    /admin/arts         List     (art.read)
//	POST   /admin/arts         Create   (art.create)
//	GET    /admin/arts/:id     Detail   (art.read)
//	PUT    /admin/arts/:id     Update   (art.update)
//	DELETE /admin/arts         Delete   (art.delete, physical, recycle-bin only)
//	POST   /admin/arts/recycle Recycle  (art.update)
//	POST   /admin/arts/restore Restore  (art.update)
//
// Permission points follow v11 route.php:295-307 — art.read/create/update/
// delete. The canonical Casbin (path, method) actions for those points are
// declared here and enforced against the actor's permission set before any
// service call, mirroring v11 AdminPermission. The adapter maps the services'
// sentinel errors to the v11 machine codes:
//
//	art.validation_failed / art.art_type_invalid / art.not_found → 422/422/404
//	content.<entity>_not_in_recycle (art_not_in_recycle)          → 422
//
// The response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin.ConfigApi and the classes/cards/cash slices. This file does not
// register routes into the global router (shared wiring stays with the
// integrator); InitArtsRouter exposes the route group for mounting and tests.
//
// Out of scope for this slice (blocked 16/14, or cross-table wiring that stays
// with the integrator) and deliberately not accepted by this adapter:
// dedupe/batch/import/export/generate-tags (own routes), tags/classes/relations
// /i18n write-back, HTML sanitization, URL scheme guard, FormatCharGuard, and
// the pic=external|sync_failed / check list filters. Submitting an unsupported
// field is rejected as validation_failed rather than silently dropped.
package arts

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/art"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/relations"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the art.* permission points (v11 routes.tsv
// 105-111: art.read / art.create / art.update / art.delete). A role holding a
// point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows. recycle/restore carry the
// art.update point (routes.tsv 305/307); delete carries art.delete.
var (
	artListAction    = permissions.Action{Path: "/admin/arts", Method: http.MethodGet}
	artCreateAction  = permissions.Action{Path: "/admin/arts", Method: http.MethodPost}
	artDetailAction  = permissions.Action{Path: "/admin/arts/:id", Method: http.MethodGet}
	artUpdateAction  = permissions.Action{Path: "/admin/arts/:id", Method: http.MethodPut}
	artDeleteAction  = permissions.Action{Path: "/admin/arts", Method: http.MethodDelete}
	artRecycleAction = permissions.Action{Path: "/admin/arts/recycle", Method: http.MethodPost}
	artRestoreAction = permissions.Action{Path: "/admin/arts/restore", Method: http.MethodPost}
)

// timeLayout is the v11 admin DATETIME rendering (Y-m-d H:i:s).
const timeLayout = "2006-01-02 15:04:05"

// Validation bounds, mirroring v11 ArtListValidate / ArtIdsValidate /
// Pagination / ArtListFilter.
const (
	pageMax    = 1000000000 // Pagination::PAGE_MAX.
	perPageMax = 100        // Pagination per_page upper bound.
	maxIDs     = 1000       // ArtIdsValidate ids max items.
)

// listFilterKeys are the GET /admin/arts filter query keys supported by this
// slice (art.Filter). `check` and pic=external|sync_failed are v11 keys that
// need cross-table/service wiring not present here, so they are rejected.
var listFilterKeys = map[string]bool{
	"type_id": true, "level": true, "status": true, "is_locked": true,
	"has_points": true, "pic": true, "wd": true, "recycle": true,
}

// orderValues are the v11 ArtListValidate order enum values.
var orderValues = []string{"updated_at", "id", "hits", "hits_day", "hits_week", "hits_month"}

// writeKeys are the create/update body keys the art service Input models. v11's
// tags/classes/relations/i18n/uptime are accepted (atomic write); the cloud
// `uptag` is out of scope and rejected as an unknown key.
var writeKeys = map[string]bool{
	"type_id": true, "group_id": true, "name": true, "sub": true, "en": true,
	"letter": true, "color": true, "source_name": true, "author": true,
	"pic": true, "pic_thumb": true, "pic_slide": true, "pic_screenshot": true,
	"blurb": true, "remarks": true, "jump_url": true, "tpl": true,
	"level": true, "is_locked": true, "points": true, "points_detail": true,
	"status": true, "pwd": true, "pwd_url": true, "pages": true,
	"hits": true, "hits_day": true, "hits_week": true, "hits_month": true,
	"up": true, "down": true, "score": true, "score_all": true, "score_num": true,
	"tags": true, "classes": true, "i18n": true, "relations": true,
	"uptime": true,
}

// ArtService is the minimal slice of art.Service this adapter needs. A concrete
// *art.Service satisfies it; defining the interface here keeps the adapter
// decoupled and lets tests inject a spy for the error path.
type ArtService interface {
	List(ctx context.Context, f art.Filter, q art.Query) ([]art.ListItem, int64, error)
	Detail(ctx context.Context, id int32) (*art.Detail, error)
	Create(ctx context.Context, in art.Input) (*art.Art, error)
	Update(ctx context.Context, id int32, in art.Input) (*art.Art, error)
}

// RecycleBinService is the minimal slice of content.Service this adapter needs
// for recycle/restore/physical-delete.
type RecycleBinService interface {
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

// ArtsApi is the HTTP adapter for the /admin/arts route family.
type ArtsApi struct {
	arts    ArtService
	recycle RecycleBinService
	actor   ActorResolver
}

// NewArtsApi builds the adapter. arts, recycle and actor are required: a nil
// actor forces default deny (403) and a nil service is a programming error
// surfaced as 500 on first use.
func NewArtsApi(arts ArtService, recycle RecycleBinService, actor ActorResolver) *ArtsApi {
	return &ArtsApi{arts: arts, recycle: recycle, actor: actor}
}

// InitArtsRouter mounts the /admin/arts route family (reference/raw/routes.tsv
// 105-111) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitArtsRouter(group *gin.RouterGroup, api *ArtsApi) {
	group.GET("arts", api.List)
	group.POST("arts", api.Create)
	group.GET("arts/:id", api.Detail)
	group.PUT("arts/:id", api.Update)
	group.DELETE("arts", api.Delete)
	group.POST("arts/recycle", api.Recycle)
	group.POST("arts/restore", api.Restore)
}

// listItemDTO is the wire shape of one admin article list row (v11
// ArtService::list items). seo_ai_status/check_* are left out: they need
// cross-table/service wiring not present in this slice.
type listItemDTO struct {
	ID         int32   `json:"id"`
	TypeID     int32   `json:"type_id"`
	TypeID1    int32   `json:"type_id_1"`
	Name       string  `json:"name"`
	Sub        string  `json:"sub"`
	Status     int8    `json:"status"`
	Level      int8    `json:"level"`
	IsLocked   int8    `json:"is_locked"`
	Pic        string  `json:"pic"`
	Author     string  `json:"author"`
	Hits       int32   `json:"hits"`
	HitsDay    int32   `json:"hits_day"`
	HitsWeek   int32   `json:"hits_week"`
	HitsMonth  int32   `json:"hits_month"`
	Score      float64 `json:"score"`
	PageCount  int     `json:"page_count"`
	UpdatedAt  string  `json:"updated_at"`
	RecycledAt *string `json:"recycled_at"`
}

func toListItemDTO(it art.ListItem) listItemDTO {
	return listItemDTO{
		ID:         it.ID,
		TypeID:     it.TypeID,
		TypeID1:    it.TypeID1,
		Name:       it.Name,
		Sub:        it.Sub,
		Status:     it.Status,
		Level:      it.Level,
		IsLocked:   it.IsLocked,
		Pic:        it.Pic,
		Author:     it.Author,
		Hits:       it.Hits,
		HitsDay:    it.HitsDay,
		HitsWeek:   it.HitsWeek,
		HitsMonth:  it.HitsMonth,
		Score:      it.Score,
		PageCount:  it.PageCount,
		UpdatedAt:  it.UpdatedAt.Format(timeLayout),
		RecycledAt: formatTimePtr(it.RecycledAt),
	}
}

// pageDTO is one page of the detail/pages view.
type pageDTO struct {
	Title   string `json:"title"`
	Note    string `json:"note"`
	Content string `json:"content"`
}

// detailDTO is the full article detail view (v11 ArtService::detail).
type detailDTO struct {
	ID            int32              `json:"id"`
	TypeID        int32              `json:"type_id"`
	TypeID1       int32              `json:"type_id_1"`
	GroupID       int32              `json:"group_id"`
	Name          string             `json:"name"`
	Sub           string             `json:"sub"`
	En            string             `json:"en"`
	Status        int8               `json:"status"`
	Letter        string             `json:"letter"`
	Color         string             `json:"color"`
	SourceName    string             `json:"source_name"`
	Author        string             `json:"author"`
	Pic           string             `json:"pic"`
	PicThumb      string             `json:"pic_thumb"`
	PicSlide      string             `json:"pic_slide"`
	PicScreenshot []any              `json:"pic_screenshot"`
	Blurb         string             `json:"blurb"`
	Remarks       string             `json:"remarks"`
	JumpURL       string             `json:"jump_url"`
	Tpl           string             `json:"tpl"`
	Level         int8               `json:"level"`
	IsLocked      int8               `json:"is_locked"`
	Points        int32              `json:"points"`
	PointsDetail  int32              `json:"points_detail"`
	Hits          int32              `json:"hits"`
	HitsDay       int32              `json:"hits_day"`
	HitsWeek      int32              `json:"hits_week"`
	HitsMonth     int32              `json:"hits_month"`
	Up            int32              `json:"up"`
	Down          int32              `json:"down"`
	Score         float64            `json:"score"`
	ScoreAll      int32              `json:"score_all"`
	ScoreNum      int32              `json:"score_num"`
	Pwd           string             `json:"pwd"`
	PwdURL        string             `json:"pwd_url"`
	RecycledAt    *string            `json:"recycled_at"`
	CreatedAt     string             `json:"created_at"`
	UpdatedAt     string             `json:"updated_at"`
	Pages         []pageDTO          `json:"pages"`
	Tags          []string           `json:"tags"`
	Classes       []string           `json:"classes"`
	I18n          map[string]i18nDTO `json:"i18n"`
	Relations     []relations.Item   `json:"relations"`
}

// i18nDTO is one language translation in the detail view (v11 formatI18n:
// keeps the $$$-joined `content` and splits title/note/content into `pages`).
type i18nDTO struct {
	Name    string        `json:"name"`
	Sub     string        `json:"sub"`
	Blurb   string        `json:"blurb"`
	Remarks string        `json:"remarks"`
	Content string        `json:"content"`
	Tag     string        `json:"tag"`
	Class   string        `json:"class"`
	Pages   []i18nPageDTO `json:"pages,omitempty"`
}

// i18nPageDTO is one per-page translation entry.
type i18nPageDTO struct {
	Title   string `json:"title"`
	Note    string `json:"note"`
	Content string `json:"content"`
}

func toDetailDTO(d art.Detail) detailDTO {
	pages := make([]pageDTO, 0, len(d.Pages))
	for _, p := range d.Pages {
		pages = append(pages, pageDTO{Title: p.Title, Note: p.Note, Content: p.Content})
	}
	return detailDTO{
		ID:            d.ID,
		TypeID:        d.TypeID,
		TypeID1:       d.TypeID1,
		GroupID:       d.GroupID,
		Name:          d.Name,
		Sub:           d.Sub,
		En:            d.En,
		Status:        d.Status,
		Letter:        d.Letter,
		Color:         d.Color,
		SourceName:    d.SourceName,
		Author:        d.Author,
		Pic:           d.Pic,
		PicThumb:      d.PicThumb,
		PicSlide:      d.PicSlide,
		PicScreenshot: screenshotViews(d.PicScreenshot),
		Blurb:         d.Blurb,
		Remarks:       d.Remarks,
		JumpURL:       d.JumpURL,
		Tpl:           d.Tpl,
		Level:         d.Level,
		IsLocked:      d.IsLocked,
		Points:        d.Points,
		PointsDetail:  d.PointsDetail,
		Hits:          d.Hits,
		HitsDay:       d.HitsDay,
		HitsWeek:      d.HitsWeek,
		HitsMonth:     d.HitsMonth,
		Up:            d.Up,
		Down:          d.Down,
		Score:         d.Score,
		ScoreAll:      d.ScoreAll,
		ScoreNum:      d.ScoreNum,
		Pwd:           d.Pwd,
		PwdURL:        d.PwdURL,
		RecycledAt:    formatTimePtr(d.RecycledAt),
		CreatedAt:     d.CreatedAt.Format(timeLayout),
		UpdatedAt:     d.UpdatedAt.Format(timeLayout),
		Pages:         pages,
		Tags:          d.Tags,
		Classes:       d.Classes,
		I18n:          i18nViews(d.I18n),
		Relations:     d.Relations,
	}
}

// i18nViews projects the detail i18n map into the wire shape (v11 formatI18n).
func i18nViews(m map[string]art.I18nEntry) map[string]i18nDTO {
	out := make(map[string]i18nDTO, len(m))
	for lang, e := range m {
		out[lang] = i18nDTO{Name: e.Name, Sub: e.Sub, Blurb: e.Blurb, Remarks: e.Remarks, Content: e.Content, Tag: e.Tag, Class: e.Class, Pages: splitI18nPages(e.Title, e.Note, e.Content)}
	}
	return out
}

// splitI18nPages splits the $$$-joined title/note/content back into per-page
// entries (v11 splitPages).
func splitI18nPages(title, note, content string) []i18nPageDTO {
	t := strings.Split(title, "$$$")
	n := strings.Split(note, "$$$")
	c := strings.Split(content, "$$$")
	count := len(t)
	if len(n) > count {
		count = len(n)
	}
	if len(c) > count {
		count = len(c)
	}
	out := make([]i18nPageDTO, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, i18nPageDTO{
			Title:   seg(t, i),
			Note:    seg(n, i),
			Content: seg(c, i),
		})
	}
	return out
}

func seg(parts []string, i int) string {
	if i < len(parts) {
		return parts[i]
	}
	return ""
}

// screenshotViews renders the stored screenshot items like v11
// PlayListCodec::screenshotItems: a bare URL stays a string, a named URL is
// {name, url}.
func screenshotViews(shots []art.Screenshot) []any {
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

// List handles GET /admin/arts: filtered, paginated list with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Recycle=false (default) returns only visible rows;
// recycle=true returns only recycle-bin rows. Coarse point: art.read.
func (a *ArtsApi) List(c *gin.Context) {
	if !a.authorized(c, artListAction) {
		return
	}
	f, q, ok := a.parseListQuery(c)
	if !ok {
		return
	}
	items, total, err := a.arts.List(c.Request.Context(), f, q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]listItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, toListItemDTO(it))
	}
	totalPages := int64(0)
	if q.PerPage > 0 {
		totalPages = (total + int64(q.PerPage) - 1) / int64(q.PerPage)
	}
	response.OkWithData(gin.H{
		"items": out,
		"pagination": gin.H{
			"page":        q.Page,
			"per_page":    q.PerPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// Detail handles GET /admin/arts/:id: the full article detail (recycle-bin rows
// are readable). Coarse point: art.read.
func (a *ArtsApi) Detail(c *gin.Context) {
	if !a.authorized(c, artDetailAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	d, err := a.arts.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDetailDTO(*d), c)
}

// Create handles POST /admin/arts: create one article from the write body and
// return its detail. A missing/blank name, absent pages or an invalid type_id
// is 422 (validation_failed / art_type_invalid). Coarse point: art.create.
func (a *ArtsApi) Create(c *gin.Context) {
	if !a.authorized(c, artCreateAction) {
		return
	}
	in, ok := a.parseWriteInput(c)
	if !ok {
		return
	}
	created, err := a.arts.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	d, err := a.arts.Detail(c.Request.Context(), created.ID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDetailDTO(*d), c)
}

// Update handles PUT /admin/arts/:id: rewrite one article and return its
// detail. A missing or recycle-bin id is 404 not_found; an invalid type_id is
// 422 art_type_invalid. Coarse point: art.update.
func (a *ArtsApi) Update(c *gin.Context) {
	if !a.authorized(c, artUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.parseWriteInput(c)
	if !ok {
		return
	}
	updated, err := a.arts.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	d, err := a.arts.Detail(c.Request.Context(), updated.ID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDetailDTO(*d), c)
}

// Recycle handles POST /admin/arts/recycle: move {ids} into the recycle bin
// (idempotent; already-recycled/missing ids are not counted). Coarse point:
// art.update.
func (a *ArtsApi) Recycle(c *gin.Context) {
	if !a.authorized(c, artRecycleAction) {
		return
	}
	ids, ok := a.idsInput(c)
	if !ok {
		return
	}
	count, err := a.recycle.Recycle(c.Request.Context(), content.Art, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": count}, c)
}

// Restore handles POST /admin/arts/restore: move {ids} back to visible
// (idempotent). Coarse point: art.update.
func (a *ArtsApi) Restore(c *gin.Context) {
	if !a.authorized(c, artRestoreAction) {
		return
	}
	ids, ok := a.idsInput(c)
	if !ok {
		return
	}
	count, err := a.recycle.Restore(c.Request.Context(), content.Art, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": count}, c)
}

// Delete handles DELETE /admin/arts: physical delete of recycle-bin rows only.
// If any id refers to an existing non-recycled row the whole batch is rejected
// with 422 art_not_in_recycle and nothing is deleted (all-or-nothing, v11
// ArtService::delete). Coarse point: art.delete.
func (a *ArtsApi) Delete(c *gin.Context) {
	if !a.authorized(c, artDeleteAction) {
		return
	}
	ids, ok := a.idsInput(c)
	if !ok {
		return
	}
	count, err := a.recycle.Delete(c.Request.Context(), content.Art, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": count}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *ArtsApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// parseListQuery validates the GET /admin/arts query string against
// ArtListValidate + ArtListFilter and builds the art.Filter + art.Query.
// Unknown filter keys (including check) and unsupported pic values
// (external/sync_failed) are 422; the supported filter keys are the ones the
// art service models.
func (a *ArtsApi) parseListQuery(c *gin.Context) (art.Filter, art.Query, bool) {
	var f art.Filter
	q := art.Query{Page: 1, PerPage: 20, Order: "updated_at"}
	raw := c.Request.URL.Query()
	for k := range raw {
		if k == "page" || k == "per_page" || k == "order" || k == "repeat" {
			continue
		}
		if !listFilterKeys[k] {
			a.invalid(c)
			return f, q, false
		}
	}

	if v, present := raw["type_id"]; present {
		n, ok := parseUint(v, 1, math.MaxInt32)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		n32 := int32(n)
		f.TypeID = &n32
	}
	if v, present := raw["level"]; present {
		n, ok := parseUint(v, 0, 9)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		n8 := int8(n)
		f.Level = &n8
	}
	if v, present := raw["status"]; present {
		n, ok := parseUint(v, 0, 1)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		n8 := int8(n)
		f.Status = &n8
	}
	if v, present := raw["is_locked"]; present {
		n, ok := parseUint(v, 0, 1)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		n8 := int8(n)
		f.IsLocked = &n8
	}
	if v, present := raw["has_points"]; present {
		n, ok := parseUint(v, 0, 1)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		n8 := int8(n)
		f.HasPoints = &n8
	}
	if v, present := raw["pic"]; present {
		s := v[0]
		if s != "empty" && s != "external" && s != "sync_failed" {
			a.invalid(c)
			return f, q, false
		}
		f.Pic = &s
	}
	if v, present := raw["wd"]; present {
		s := v[0]
		if utf8.RuneCountInString(s) > 100 {
			a.invalid(c)
			return f, q, false
		}
		f.Wd = &s
	}
	if v, present := raw["recycle"]; present {
		b, ok := parseBoolFlag(v)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		f.Recycle = b
	}

	if v, present := raw["page"]; present {
		n, ok := parseUint(v, 1, pageMax)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		q.Page = int(n)
	}
	if v, present := raw["per_page"]; present {
		n, ok := parseUint(v, 1, perPageMax)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		q.PerPage = int(n)
	}
	if v, present := raw["order"]; present {
		s := v[0]
		if !inStrings(s, orderValues) {
			a.invalid(c)
			return f, q, false
		}
		q.Order = s
	}
	if v, present := raw["repeat"]; present {
		b, ok := parseBoolFlag(v)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		q.Repeat = b
	}

	return f, q, true
}

// parseWriteInput parses and validates the POST/PUT body into an art.Input.
// Only the keys the art service models are accepted; unknown keys (including
// v11's tags/classes/relations/i18n, which are out of scope here) are 422.
// Type coercion is strict (JSON integers for int fields, strings for string
// fields, object lists for pages/pic_screenshot); the service enforces the
// business rules (name required, pages required, status 0/1, type_id
// positive+existing).
func (a *ArtsApi) parseWriteInput(c *gin.Context) (art.Input, bool) {
	var in art.Input
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return in, false
	}
	for k := range body {
		if !writeKeys[k] {
			a.invalid(c)
			return in, false
		}
	}

	if v, present := body["type_id"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.TypeID = &n
	}
	if v, present := body["group_id"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.GroupID = &n
	}
	for _, key := range []string{"name", "sub", "en", "letter", "color", "source_name", "author", "pic", "pic_thumb", "pic_slide", "blurb", "remarks", "jump_url", "tpl", "pwd", "pwd_url"} {
		if v, present := body[key]; present {
			s, ok := stringField(v)
			if !ok {
				a.invalid(c)
				return in, false
			}
			setStrField(&in, key, s)
		}
	}
	if v, present := body["level"]; present {
		n, ok := int8Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Level = &n
	}
	if v, present := body["is_locked"]; present {
		n, ok := int8Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.IsLocked = &n
	}
	if v, present := body["points"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Points = &n
	}
	if v, present := body["points_detail"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.PointsDetail = &n
	}
	if v, present := body["status"]; present {
		n, ok := int8Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Status = &n
	}
	if v, present := body["hits"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Hits = &n
	}
	if v, present := body["hits_day"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.HitsDay = &n
	}
	if v, present := body["hits_week"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.HitsWeek = &n
	}
	if v, present := body["hits_month"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.HitsMonth = &n
	}
	if v, present := body["up"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Up = &n
	}
	if v, present := body["down"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Down = &n
	}
	if v, present := body["score"]; present {
		f, ok := floatField(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Score = &f
	}
	if v, present := body["score_all"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.ScoreAll = &n
	}
	if v, present := body["score_num"]; present {
		n, ok := int32Field(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.ScoreNum = &n
	}
	if v, present := body["pic_screenshot"]; present {
		shots, ok := parseScreenshots(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.PicScreenshot = &shots
	}
	if v, present := body["pages"]; present {
		pages, ok := parsePages(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Pages = pages
	}
	if v, present := body["uptime"]; present {
		b, ok := parseUptime(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Uptime = &b
	}
	if v, present := body["tags"]; present {
		names, ok := parseStringList(v, 50)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Tags = names
	}
	if v, present := body["classes"]; present {
		names, ok := parseStringList(v, 20)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Classes = names
	}
	if v, present := body["i18n"]; present {
		m, ok := parseI18n(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.I18n = m
	}
	if v, present := body["relations"]; present {
		items, ok := parseRelations(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Relations = items
	}

	return in, true
}

// parseStringList parses a JSON array of strings (max items, v11
// normalizeNameList).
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

// phpTrim is PHP trim()'s default character list, matching the art package's
// page-field trimming.
const phpTrim = " \t\n\r\x00\x0B"

// parseI18n parses the i18n object: {lang: {name,sub,blurb,remarks,content} | null}.
// A null language entry marks deletion.
func parseI18n(v any) (map[string]*art.I18nInput, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	out := make(map[string]*art.I18nInput, len(obj))
	for lang, raw := range obj {
		// v11 ContentI18nRepository::normalize: the language key must be a
		// supported, non-default language (the default language lives on the
		// main table and is never an *_i18n key).
		if !i18n.IsSupported(lang) || lang == i18n.LangDefault {
			return nil, false
		}
		if raw == nil {
			out[lang] = nil
			continue
		}
		entry, ok := raw.(map[string]any)
		if !ok {
			return nil, false
		}
		in := &art.I18nInput{}
		for k := range entry {
			switch k {
			// v11 I18N_FIELDS: flat title/note are NOT writable — they only
			// arrive via the per-page `pages` path.
			case "name", "sub", "blurb", "remarks", "content", "tag", "class", "pages":
			default:
				return nil, false
			}
		}
		// v11 normalizeI18n: `pages` (per-page {title,note,content}) is mutually
		// exclusive with the single-page `content` and with the flat title/note
		// fields; on store the per-page values are $$$-joined.
		if rawPages, hasPages := entry["pages"]; hasPages {
			if _, hasContent := entry["content"]; hasContent {
				return nil, false
			}
			if _, hasTitle := entry["title"]; hasTitle {
				return nil, false
			}
			if _, hasNote := entry["note"]; hasNote {
				return nil, false
			}
			pages, ok := rawPages.([]any)
			if !ok || len(pages) == 0 {
				return nil, false
			}
			// v11 normalizeI18n calls normalizePages: the same per-page count and
			// length ceilings as the main-table pages apply to i18n pages.
			if len(pages) > art.MaxPages {
				return nil, false
			}
			var titles, notes, contents []string
			combined := 0
			for _, p := range pages {
				pm, ok := p.(map[string]any)
				if !ok {
					return nil, false
				}
				for k := range pm {
					switch k {
					case "title", "note", "content":
					default:
						return nil, false
					}
				}
				var pageTitle, pageNote, pageContent string
				for _, f := range []struct {
					key string
					dst *string
				}{
					{"title", &pageTitle}, {"note", &pageNote}, {"content", &pageContent},
				} {
					fv, ok := stringField(pm[f.key])
					if !ok {
						return nil, false
					}
					// A per-page field must not itself contain the separator
					// (v11 normalizeI18n rejects $$$ in single-page mode) and
					// must pass FormatCharGuard.
					if strings.Contains(fv, "$$$") || hasDisallowedChar(fv) {
						return nil, false
					}
					*f.dst = fv
				}
				// v11 normalizePages length/byte ceilings, trimmed like the main
				// table's per-page fields.
				pageTitle = strings.Trim(pageTitle, phpTrim)
				pageNote = strings.Trim(pageNote, phpTrim)
				if utf8.RuneCountInString(pageTitle) > art.MaxPageTitleLength ||
					utf8.RuneCountInString(pageNote) > art.MaxPageNoteLength ||
					len(pageContent) > art.MaxPageContentBytes {
					return nil, false
				}
				titles = append(titles, pageTitle)
				notes = append(notes, pageNote)
				contents = append(contents, pageContent)
				// v11 normalizePages accumulates pre-sanitize title+note+content
				// bytes across pages (MEDIUMTEXT ceiling).
				combined += len(pageTitle) + len(pageNote) + len(pageContent)
				if combined > art.MaxCombinedContentBytes {
					return nil, false
				}
			}
			in.Title = strings.Join(titles, "$$$")
			in.Note = strings.Join(notes, "$$$")
			in.Content = strings.Join(contents, "$$$")
		}
		for _, k := range []string{"name", "sub", "blurb", "remarks", "content", "tag", "class"} {
			if v, present := entry[k]; present {
				s, ok := v.(string)
				if !ok {
					return nil, false
				}
				// Single-page content must not contain the page separator (v11
				// normalizeI18n: str_contains($content, '$$$') -> validation error);
				// every field must pass FormatCharGuard.
				if k == "content" && strings.Contains(s, "$$$") {
					return nil, false
				}
				if hasDisallowedChar(s) {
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
				case "tag":
					in.Tag = s
				case "class":
					in.Class = s
				}
			}
		}
		out[lang] = in
	}
	return out, true
}

// parseRelations parses the relations list: each element is either
// {dst_mid, dst_id} or {dst_mid, dst_name}.
func parseRelations(v any) ([]relations.Input, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]relations.Input, 0, len(arr))
	for _, e := range arr {
		obj, isObj := e.(map[string]any)
		if !isObj || len(obj) != 2 {
			return nil, false
		}
		mid, ok := relationsMid(obj["dst_mid"])
		if !ok {
			return nil, false
		}
		item := relations.Input{DstMid: mid}
		if idv, hasID := obj["dst_id"]; hasID {
			n, ok := int32Field(idv)
			if !ok {
				return nil, false
			}
			u := uint32(n)
			item.DstID = &u
		} else if namev, hasName := obj["dst_name"]; hasName {
			s, ok := namev.(string)
			if !ok {
				return nil, false
			}
			item.DstName = &s
		} else {
			return nil, false
		}
		out = append(out, item)
	}
	return out, true
}

// relationsMid parses a dst_mid as one of vod(1)/art(2)/manga(12).
func relationsMid(v any) (relations.Mid, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	m := relations.Mid(i)
	switch m {
	case relations.MidVod, relations.MidArt, relations.MidManga:
		return m, true
	default:
		return 0, false
	}
}

// parseUptime parses the v11 uptime switch: boolean or 0/1.
func parseUptime(v any) (bool, bool) {
	if b, ok := v.(bool); ok {
		return b, true
	}
	n, ok := int8Field(v)
	if !ok || (n != 0 && n != 1) {
		return false, false
	}
	return n == 1, true
}

// setStrField assigns a parsed string body value onto the matching art.Input
// pointer field by key.
func setStrField(in *art.Input, key, s string) {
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
	}
}

// parseScreenshots parses the pic_screenshot list: each element is a bare URL
// string or a {name, url} object (v11 mergeScreenshots). Unknown object keys
// are rejected.
func parseScreenshots(v any) ([]art.Screenshot, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]art.Screenshot, 0, len(arr))
	for _, e := range arr {
		if s, isStr := e.(string); isStr {
			out = append(out, art.Screenshot{URL: s})
			continue
		}
		obj, isObj := e.(map[string]any)
		if !isObj {
			return nil, false
		}
		if len(obj) != 2 {
			return nil, false
		}
		name, hasName := stringField(obj["name"])
		url, hasURL := stringField(obj["url"])
		if !hasName || !hasURL {
			return nil, false
		}
		out = append(out, art.Screenshot{Name: name, URL: url})
	}
	return out, true
}

// parsePages parses the pages list: each element is a {title, note, content}
// object with string values (v11 normalizePages shape). Unknown object keys are
// rejected. The service enforces >= 1 page and the $$$ separator guard.
func parsePages(v any) ([]art.PageInput, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]art.PageInput, 0, len(arr))
	for _, e := range arr {
		obj, isObj := e.(map[string]any)
		if !isObj {
			return nil, false
		}
		if len(obj) != 3 {
			return nil, false
		}
		title, okT := stringField(obj["title"])
		note, okN := stringField(obj["note"])
		content, okC := stringField(obj["content"])
		if !okT || !okN || !okC {
			return nil, false
		}
		out = append(out, art.PageInput{Title: title, Note: note, Content: content})
	}
	return out, true
}

// idsInput parses and validates the DELETE/POST body {ids} against
// ArtIdsValidate: ids required, a JSON list (not an object) of 1..1000 strict
// positive ints within 1..4294967295 (the Go service keys int32, so the upper
// bound is int32 max). Unknown keys are ignored (v11 ArtIdsValidate has no
// array_diff_key guard).
func (a *ArtsApi) idsInput(c *gin.Context) ([]int32, bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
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
		n, ok := int32Field(e)
		if !ok || n < 1 {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

// pathID parses and validates the :id path parameter. v11 declares the route
// with pattern \d+, so a non-digit id does not match the route at all (404); a
// digit id above int32 max cannot exist in the int32-keyed service and is also
// 404.
func (a *ArtsApi) pathID(c *gin.Context) (int32, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "文章不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "文章不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n > math.MaxInt32 {
		a.writeError(c, http.StatusNotFound, "not_found", "文章不存在")
		return 0, false
	}
	return int32(n), true
}

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so integer ids keep exactness). It returns (nil, false) for a
// malformed body or a non-object top level.
func decodeJSONObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

// int32Field parses a JSON value as an exact integer fitting int32.
func int32Field(v any) (int32, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < math.MinInt32 || i > math.MaxInt32 {
		return 0, false
	}
	return int32(i), true
}

// int8Field parses a JSON value as an exact integer fitting int8.
func int8Field(v any) (int8, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < math.MinInt8 || i > math.MaxInt8 {
		return 0, false
	}
	return int8(i), true
}

// floatField parses a JSON value as a number.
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

// stringField extracts a JSON string value.
func stringField(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// hasDisallowedChar is the single-line port of v11
// FormatCharGuard::PATTERN: ASCII controls (\x00-\x1F) and DEL (\x7F),
// Unicode line/paragraph separators U+2028/U+2029, and the Unicode Cf (Format)
// category — except the three explicitly allowed code points U+200C (ZWNJ),
// U+200D (ZWJ) and U+00AD (soft hyphen).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r == 0x200C || r == 0x200D || r == 0x00AD {
			continue
		}
		if unicode.In(r, unicode.Cf) {
			return true
		}
	}
	return false
}

// parseUint parses a query string as a strict unsigned integer within
// [min, max] (v11 ArtListFilter::isStrictUint).
func parseUint(v []string, min, max int64) (int64, bool) {
	if len(v) == 0 {
		return 0, false
	}
	raw := v[0]
	if raw == "" {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	// reject a leading zero (except the value "0" itself), mirroring isStrictUint.
	if len(raw) > 1 && raw[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < min || n > max {
		return 0, false
	}
	return n, true
}

// parseBoolFlag parses the v11 boolFlag (0/1) query value.
func parseBoolFlag(v []string) (bool, bool) {
	if len(v) == 0 {
		return false, false
	}
	switch v[0] {
	case "0":
		return false, true
	case "1":
		return true, true
	default:
		return false, false
	}
}

// inStrings reports whether s is one of list.
func inStrings(s string, list []string) bool {
	for _, x := range list {
		if s == x {
			return true
		}
	}
	return false
}

// formatTimePtr renders a nullable timestamp as *string (nil → null).
func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(timeLayout)
	return &s
}

// writeServiceError maps the art + recycle-bin service sentinel errors to the
// v11 machine codes and HTTP statuses (validation_failed/art_type_invalid →
// 422, art_not_in_recycle → 422, not_found → 404). Any other error falls
// through to 500.
func (a *ArtsApi) writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, art.ErrValidationFailed):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case errors.Is(err, art.ErrContentTooLarge):
		a.writeError(c, http.StatusUnprocessableEntity, "art_content_too_large", "文章正文过大")
	case errors.Is(err, art.ErrTypeInvalid):
		a.writeError(c, http.StatusUnprocessableEntity, "art_type_invalid", "文章分类无效")
	case errors.Is(err, art.ErrNotFound):
		a.writeError(c, http.StatusNotFound, "not_found", "文章不存在")
	case content.NotInRecycleCode(err) != "":
		a.writeError(c, http.StatusUnprocessableEntity, content.NotInRecycleCode(err), "文章不在回收站")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *ArtsApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// classes/cards slices).
func (a *ArtsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
