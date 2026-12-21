// Package actors is the HTTP adapter for the D03 后台演员管理 slice
// (v11 app/admin/controller/Actor.php, reference/raw/routes.tsv 131-137). It
// maps the service slices — service/catalog/actor (List/Detail/Create/Update on
// the `actor` table) and service/catalog/content (the shared RecycleBinService
// Recycle/Restore/Delete) — onto the /admin/actors route family:
//
//	GET    /admin/actors         List     (actor.read)
//	POST   /admin/actors         Create   (actor.create)
//	GET    /admin/actors/:id     Detail   (actor.read)
//	PUT    /admin/actors/:id     Update   (actor.update)
//	DELETE /admin/actors         Delete   (actor.delete, physical, recycle-bin only)
//	POST   /admin/actors/recycle Recycle  (actor.update)
//	POST   /admin/actors/restore Restore  (actor.update)
//
// Permission points follow v11 route.php:369-381 — actor.read/create/update/
// delete. The canonical Casbin (path, method) actions for those points are
// declared here and enforced against the actor's permission set before any
// service call, mirroring v11 AdminPermission. The adapter maps the services'
// sentinel errors to the v11 machine codes:
//
//	actors.validation_failed / actors.actor_type_invalid → 422
//	actors.not_found                                       → 404
//	content.actor_not_in_recycle (RecycleBinService)       → 422
//
// The response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin/arts, cmsadmin/roles and the other catalog adapters: success via
// response.OkWithData (code=0) carrying the v11 item/pagination or detail shape
// inside data; failure via writeError (code=7) with the v11 machine code kept in
// data.error and the correct HTTP status (401/403/404/422). The v11 shared
// `{status,error,message,trace_id}` envelope is the frontend/public-API shape
// and is NOT mixed in here (docs/reference/raw/gva.md).
//
// This file does not register routes into the global router (shared wiring stays
// with the integrator); InitActorsRouter exposes the route group for mounting
// and tests.
//
// Out of scope for this slice and deliberately not accepted by this adapter:
//   - POST /admin/actors/batch (v11 Actor::batch) is D16, not this slice;
//   - the `tags`/`classes`/`i18n` write keys (TagService/KlassService mid=8 /
//     ContentI18nRepository) and the cloud `uptag` overwrite are cross-service
//     and rejected as unknown keys (422) rather than silently dropped;
//   - the `pic=external|sync_failed` list filters (disk image cleaner /
//     image_sync_failure) are cross-domain and rejected with 422; `pic=empty`
//     is honored;
//   - the cache bumpDomain('actor') / Meili sync / page-cache invalidation after
//     writes are cross-domain and left to the integrator.
package actors

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	actorsvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/actor"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the actor.* permission points (v11 routes.tsv
// 131-137: actor.read / actor.create / actor.update / actor.delete). A role
// holding a point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows. actor.read covers the list and
// detail endpoints; actor.update covers update, recycle and restore; actor.delete
// covers the physical delete. The integrator registers these same (path, method)
// pairs when seeding the actor.* points into the permission catalog.
var (
	actorListAction    = permissions.Action{Path: "/admin/actors", Method: http.MethodGet}
	actorDetailAction  = permissions.Action{Path: "/admin/actors/:id", Method: http.MethodGet}
	actorCreateAction  = permissions.Action{Path: "/admin/actors", Method: http.MethodPost}
	actorUpdateAction  = permissions.Action{Path: "/admin/actors/:id", Method: http.MethodPut}
	actorDeleteAction  = permissions.Action{Path: "/admin/actors", Method: http.MethodDelete}
	actorRecycleAction = permissions.Action{Path: "/admin/actors/recycle", Method: http.MethodPost}
	actorRestoreAction = permissions.Action{Path: "/admin/actors/restore", Method: http.MethodPost}
)

// timeLayout is the v11 admin DATETIME rendering (Y-m-d H:i:s), matching the
// sibling catalog adapters.
const timeLayout = "2006-01-02 15:04:05"

// Validation bounds mirroring v11 ActorIdsValidate / ActorListValidate /
// ActorListFilter. actor.id is integer unsigned (the Go service keys int32, so
// the upper bound is int32 max — the same limitation the arts adapter records).
const (
	maxIDs     = 1000          // ActorIdsValidate ids max items.
	maxTypeID  = 65535         // actor.type_id is smallint unsigned (list filter bound).
	maxID      = math.MaxInt32 // actor.id upper bound in the int32-keyed service.
	pageMax    = 1000000000    // Pagination::PAGE_MAX.
	perPageMax = 100           // ActorListValidate per_page upper bound.
	maxLevel   = 9             // level 0..9.
	maxFlag    = 1             // is_locked / status 0..1.
)

// writeKeys are the create/update body keys the actor service Input models
// (v11 ActorWriteRequest minus tags/classes/i18n/uptag, which are cross-service
// and out of scope here; plus the v11 `uptime` issue #798 switch).
var writeKeys = map[string]bool{
	"uptime": true, "type_id": true, "name": true, "en": true, "alias": true,
	"sex": true, "color": true, "pic": true, "blurb": true, "remarks": true,
	"area": true, "height": true, "weight": true, "birthday": true,
	"birth_area": true, "blood": true, "starsign": true, "school": true,
	"works": true, "level": true, "is_locked": true, "letter": true,
	"tpl": true, "jump_url": true, "content": true, "made_at": true,
	"status": true, "tags": true, "classes": true, "i18n": true,
}

// listFilterKeys are the GET /admin/actors filter query keys (ActorListFilter).
// `pic` only honors "empty" here; external/sync_failed are rejected below.
var listFilterKeys = map[string]bool{
	"type_id": true, "status": true, "level": true, "pic": true, "wd": true,
	"recycle": true,
}

// ActorService is the minimal slice of actorsvc.Manager this adapter needs
// (list/detail/create/update). A concrete *actorsvc.Manager satisfies it;
// defining the interface here keeps the adapter decoupled and lets tests inject
// a spy for the error path.
type ActorService interface {
	List(ctx context.Context, f actorsvc.Filter, q actorsvc.Query) ([]actorsvc.ListItem, int64, error)
	Detail(ctx context.Context, id int32) (*actorsvc.Actor, error)
	Create(ctx context.Context, in actorsvc.Input) (*actorsvc.Actor, error)
	Update(ctx context.Context, id int32, in actorsvc.Input) (*actorsvc.Actor, error)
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

// ActorsApi is the HTTP adapter for the /admin/actors route family.
type ActorsApi struct {
	actors  ActorService
	recycle RecycleBinService
	actor   ActorResolver
}

// NewActorsApi builds the adapter. actors and recycle are required (nil is a
// programming error surfaced as 500 on first use); actor may be nil to force
// default deny (403).
func NewActorsApi(actors ActorService, recycle RecycleBinService, actor ActorResolver) *ActorsApi {
	return &ActorsApi{actors: actors, recycle: recycle, actor: actor}
}

// InitActorsRouter mounts the /admin/actors route family (reference/raw/
// routes.tsv 131-137) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream. batch is not
// mounted (D16).
func InitActorsRouter(group *gin.RouterGroup, api *ActorsApi) {
	group.GET("actors", api.List)
	group.POST("actors", api.Create)
	group.GET("actors/:id", api.Detail)
	group.PUT("actors/:id", api.Update)
	group.DELETE("actors", api.Delete)
	group.POST("actors/recycle", api.Recycle)
	group.POST("actors/restore", api.Restore)
}

// actorListItemDTO is the wire shape of one admin actor list row (v11
// ActorService::list items / ActorListItem schema).
type actorListItemDTO struct {
	ID         int32   `json:"id"`
	TypeID     int32   `json:"type_id"`
	TypeID1    int32   `json:"type_id_1"`
	Name       string  `json:"name"`
	En         string  `json:"en"`
	Status     int8    `json:"status"`
	Level      int8    `json:"level"`
	IsLocked   int8    `json:"is_locked"`
	Pic        string  `json:"pic"`
	Hits       int32   `json:"hits"`
	HitsDay    int32   `json:"hits_day"`
	HitsWeek   int32   `json:"hits_week"`
	HitsMonth  int32   `json:"hits_month"`
	UpdatedAt  string  `json:"updated_at"`
	RecycledAt *string `json:"recycled_at"`
}

func toListItemDTO(it actorsvc.ListItem) actorListItemDTO {
	return actorListItemDTO{
		ID:         it.ID,
		TypeID:     it.TypeID,
		TypeID1:    it.TypeID1,
		Name:       it.Name,
		En:         it.En,
		Status:     it.Status,
		Level:      it.Level,
		IsLocked:   it.IsLocked,
		Pic:        it.Pic,
		Hits:       it.Hits,
		HitsDay:    it.HitsDay,
		HitsWeek:   it.HitsWeek,
		HitsMonth:  it.HitsMonth,
		UpdatedAt:  it.UpdatedAt.Format(timeLayout),
		RecycledAt: formatTimePtr(it.RecycledAt),
	}
}

// actorDetailDTO is the full actor detail view (v11 ActorService::detail /
// Actor schema). tags/classes/i18n are left out: they need cross-table/cross-
// service wiring not present in this slice.
type actorDetailDTO struct {
	ID         int32                        `json:"id"`
	TypeID     int32                        `json:"type_id"`
	TypeID1    int32                        `json:"type_id_1"`
	Name       string                       `json:"name"`
	En         string                       `json:"en"`
	Alias      string                       `json:"alias"`
	Status     int8                         `json:"status"`
	IsLocked   int8                         `json:"is_locked"`
	Letter     string                       `json:"letter"`
	Sex        string                       `json:"sex"`
	Color      string                       `json:"color"`
	Pic        string                       `json:"pic"`
	Blurb      string                       `json:"blurb"`
	Remarks    string                       `json:"remarks"`
	Area       string                       `json:"area"`
	Height     string                       `json:"height"`
	Weight     string                       `json:"weight"`
	Birthday   string                       `json:"birthday"`
	BirthArea  string                       `json:"birth_area"`
	Blood      string                       `json:"blood"`
	Starsign   string                       `json:"starsign"`
	School     string                       `json:"school"`
	Works      string                       `json:"works"`
	Level      int8                         `json:"level"`
	Hits       int32                        `json:"hits"`
	HitsDay    int32                        `json:"hits_day"`
	HitsWeek   int32                        `json:"hits_week"`
	HitsMonth  int32                        `json:"hits_month"`
	Score      float64                      `json:"score"`
	ScoreAll   int32                        `json:"score_all"`
	ScoreNum   int32                        `json:"score_num"`
	Up         int32                        `json:"up"`
	Down       int32                        `json:"down"`
	Tpl        string                       `json:"tpl"`
	JumpURL    string                       `json:"jump_url"`
	Content    string                       `json:"content"`
	HitsAt     *string                      `json:"hits_at"`
	MadeAt     *string                      `json:"made_at"`
	CreatedAt  string                       `json:"created_at"`
	UpdatedAt  string                       `json:"updated_at"`
	RecycledAt *string                      `json:"recycled_at"`
	Tags       []string                     `json:"tags"`
	Classes    []string                     `json:"classes"`
	I18n       map[string]map[string]string `json:"i18n"`
}

func toDetailDTO(a actorsvc.Actor) actorDetailDTO {
	return actorDetailDTO{
		ID:         a.ID,
		TypeID:     a.TypeID,
		TypeID1:    a.TypeID1,
		Name:       a.Name,
		En:         a.En,
		Alias:      a.Alias,
		Status:     a.Status,
		IsLocked:   a.IsLocked,
		Letter:     a.Letter,
		Sex:        a.Sex,
		Color:      a.Color,
		Pic:        a.Pic,
		Blurb:      a.Blurb,
		Remarks:    a.Remarks,
		Area:       a.Area,
		Height:     a.Height,
		Weight:     a.Weight,
		Birthday:   a.Birthday,
		BirthArea:  a.BirthArea,
		Blood:      a.Blood,
		Starsign:   a.Starsign,
		School:     a.School,
		Works:      a.Works,
		Level:      a.Level,
		Hits:       a.Hits,
		HitsDay:    a.HitsDay,
		HitsWeek:   a.HitsWeek,
		HitsMonth:  a.HitsMonth,
		Score:      a.Score,
		ScoreAll:   a.ScoreAll,
		ScoreNum:   a.ScoreNum,
		Up:         a.Up,
		Down:       a.Down,
		Tpl:        a.Tpl,
		JumpURL:    a.JumpURL,
		Content:    a.Content,
		HitsAt:     formatTimePtr(a.HitsAt),
		MadeAt:     formatTimePtr(a.MadeAt),
		CreatedAt:  a.CreatedAt.Format(timeLayout),
		UpdatedAt:  a.UpdatedAt.Format(timeLayout),
		RecycledAt: formatTimePtr(a.RecycledAt),
		Tags:       a.Tags,
		Classes:    a.Classes,
		I18n:       i18nToMap(a.I18n),
	}
}

// i18nToMap flattens the actor_i18n rows into the v11 detail shape
// {lang: {field: value, ...}} (all 12 fields, v11 ContentI18nRepository::format).
func i18nToMap(rows []actorsvc.I18nRow) map[string]map[string]string {
	if len(rows) == 0 {
		return nil
	}
	out := make(map[string]map[string]string, len(rows))
	for _, r := range rows {
		if r.Delete {
			continue
		}
		out[r.Lang] = map[string]string{
			"name": r.Name, "alias": r.Alias, "blurb": r.Blurb, "content": r.Content,
			"area": r.Area, "birth_area": r.BirthArea, "starsign": r.Starsign,
			"school": r.School, "remarks": r.Remarks, "works": r.Works,
			"tag": r.Tag, "class": r.Class,
		}
	}
	return out
}

// ——— handlers ———

// List handles GET /admin/actors: filtered, paginated list with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Recycle=false (default) returns only visible rows;
// recycle=true returns only recycle-bin rows. Coarse point: actor.read.
func (a *ActorsApi) List(c *gin.Context) {
	if !a.authorized(c, actorListAction) {
		return
	}
	f, q, ok := a.parseListQuery(c)
	if !ok {
		return
	}
	items, total, err := a.actors.List(c.Request.Context(), f, q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]actorListItemDTO, 0, len(items))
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

// Detail handles GET /admin/actors/:id: the full actor detail (recycle-bin rows
// are readable, v11 ActorService::detail does not filter recycled_at). Coarse
// point: actor.read.
func (a *ActorsApi) Detail(c *gin.Context) {
	if !a.authorized(c, actorDetailAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	got, err := a.actors.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDetailDTO(*got), c)
}

// Create handles POST /admin/actors: create one actor from the write body and
// return its detail. A missing/blank name, an absent/non-positive type_id or an
// illegal field is 422 validation_failed; a type_id that does not hit a mid=8
// `type` row is 422 actor_type_invalid. Coarse point: actor.create.
func (a *ActorsApi) Create(c *gin.Context) {
	if !a.authorized(c, actorCreateAction) {
		return
	}
	in, ok := a.parseWriteInput(c)
	if !ok {
		return
	}
	created, err := a.actors.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDetailDTO(*created), c)
}

// Update handles PUT /admin/actors/:id: partial update (only the submitted
// fields change) and return the detail. A missing or recycled id is 404
// not_found; an invalid type_id is 422 actor_type_invalid; an empty name is 422
// validation_failed. Coarse point: actor.update.
func (a *ActorsApi) Update(c *gin.Context) {
	if !a.authorized(c, actorUpdateAction) {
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
	updated, err := a.actors.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDetailDTO(*updated), c)
}

// Delete handles DELETE /admin/actors: physical delete of {ids}, only for rows
// already in the recycle bin (v11 Actor::destroy). Coarse point: actor.delete.
// Any live row among ids → 422 actor_not_in_recycle (whole batch rejected);
// ids that do not exist are ignored.
func (a *ActorsApi) Delete(c *gin.Context) {
	if !a.authorized(c, actorDeleteAction) {
		return
	}
	ids, ok := a.idsInput(c)
	if !ok {
		return
	}
	deleted, err := a.recycle.Delete(c.Request.Context(), content.Actor, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// Recycle handles POST /admin/actors/recycle: batch move to the recycle bin
// (soft delete). Coarse point: actor.update. Idempotent: already-recycled and
// missing ids are not counted.
func (a *ActorsApi) Recycle(c *gin.Context) {
	if !a.authorized(c, actorRecycleAction) {
		return
	}
	ids, ok := a.idsInput(c)
	if !ok {
		return
	}
	updated, err := a.recycle.Recycle(c.Request.Context(), content.Actor, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": updated}, c)
}

// Restore handles POST /admin/actors/restore: batch move back from the recycle
// bin. Coarse point: actor.update. Idempotent: already-visible and missing ids
// are not counted.
func (a *ActorsApi) Restore(c *gin.Context) {
	if !a.authorized(c, actorRestoreAction) {
		return
	}
	ids, ok := a.idsInput(c)
	if !ok {
		return
	}
	updated, err := a.recycle.Restore(c.Request.Context(), content.Actor, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": updated}, c)
}

// ——— permission gate ———

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *ActorsApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// writeServiceError maps the actor service sentinel errors and the recycle-bin
// not-in-recycle error to the v11 machine codes and HTTP statuses: not_found →
// 404; validation_failed / actor_type_invalid / actor_not_in_recycle → 422;
// anything else → 500 internal_error.
func (a *ActorsApi) writeServiceError(c *gin.Context, err error) {
	if code := content.NotInRecycleCode(err); code != "" {
		a.writeError(c, http.StatusUnprocessableEntity, code, "演员不在回收站")
		return
	}
	switch actorsvc.Code(err) {
	case actorsvc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case actorsvc.CodeActorTypeInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, "actor_type_invalid", "演员分类无效")
	case actorsvc.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "演员不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *ActorsApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin/arts and the other
// catalog adapters).
func (a *ActorsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// ——— request parsing ———

// parseListQuery validates the GET /admin/actors query string against
// ActorListValidate + ActorListFilter and builds the actorsvc.Filter + Query.
// pic=external/sync_failed are cross-domain and rejected; pic=empty is honored.
func (a *ActorsApi) parseListQuery(c *gin.Context) (actorsvc.Filter, actorsvc.Query, bool) {
	var f actorsvc.Filter
	q := actorsvc.Query{Page: 1, PerPage: 20}
	raw := c.Request.URL.Query()
	for k := range raw {
		if k == "page" || k == "per_page" {
			continue
		}
		if !listFilterKeys[k] {
			a.invalid(c)
			return f, q, false
		}
	}

	if v, present := raw["type_id"]; present {
		n, ok := parseUintQuery(v, 1, maxTypeID)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		n32 := int32(n)
		f.TypeID = &n32
	}
	if v, present := raw["status"]; present {
		n, ok := parseUintQuery(v, 0, maxFlag)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		n8 := int8(n)
		f.Status = &n8
	}
	if v, present := raw["level"]; present {
		n, ok := parseUintQuery(v, 0, maxLevel)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		n8 := int8(n)
		f.Level = &n8
	}
	if v, present := raw["pic"]; present {
		if v[0] != "empty" && v[0] != "external" && v[0] != "sync_failed" {
			a.invalid(c)
			return f, q, false
		}
		s := v[0]
		f.Pic = &s
	}
	if v, present := raw["wd"]; present {
		s := v[0]
		if runeLen(s) > 100 {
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
		n, ok := parseUintQuery(v, 1, pageMax)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		q.Page = int(n)
	}
	if v, present := raw["per_page"]; present {
		n, ok := parseUintQuery(v, 1, perPageMax)
		if !ok {
			a.invalid(c)
			return f, q, false
		}
		q.PerPage = int(n)
	}
	return f, q, true
}

// parseWriteInput parses and validates the POST/PUT body into an actorsvc.Input.
// Only the keys the actor service models are accepted; unknown keys (including
// v11's tags/classes/i18n/uptag, which are out of scope here) are 422. Type
// coercion is strict (JSON integers for int fields, strings for string fields,
// a datetime string for made_at); the service enforces the business rules
// (type_id required+existing, name required, field widths, status 0/1, URL
// scheme, content byte length).
func (a *ActorsApi) parseWriteInput(c *gin.Context) (actorsvc.Input, bool) {
	var in actorsvc.Input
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

	if v, present := body["uptime"]; present {
		b, ok := parseUptime(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Uptime = &b
	}

	if v, present := body["type_id"]; present {
		opt, ok := parseIntOpt(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.TypeID = opt
	}

	for _, key := range []string{"name", "en", "alias", "sex", "color", "pic", "blurb", "remarks", "area", "height", "weight", "birthday", "birth_area", "blood", "starsign", "school", "works", "letter", "tpl", "jump_url", "content"} {
		if v, present := body[key]; present {
			opt, ok := parseStringOpt(v)
			if !ok {
				a.invalid(c)
				return in, false
			}
			setStringOpt(&in, key, opt)
		}
	}
	for _, key := range []string{"level", "is_locked", "status"} {
		if v, present := body[key]; present {
			opt, ok := parseInt8Opt(v)
			if !ok {
				a.invalid(c)
				return in, false
			}
			setInt8Opt(&in, key, opt)
		}
	}
	if v, present := body["made_at"]; present {
		opt, ok := parseMadeAtOpt(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.MadeAt = opt
	}
	if v, present := body["tags"]; present {
		list, ok := parseNameList(v, actorsvc.MaxTags)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Tags = list
	}
	if v, present := body["classes"]; present {
		list, ok := parseNameList(v, actorsvc.MaxClasses)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Classes = list
	}
	if v, present := body["i18n"]; present {
		obj, ok := v.(map[string]any)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.I18n = obj
	}
	return in, true
}

// parseNameList parses a tags/classes JSON array of strings, bounded to max
// entries (v11 ActorService::normalizeNameList: a list, ≤ max, each item a
// string). A non-array or over-long list is invalid.
func parseNameList(v any, max int) ([]string, bool) {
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

// parseIntOpt parses a present integer field into a three-state Opt[int32]:
// JSON null → explicit null, a strict integer → value, anything else → invalid.
func parseIntOpt(v any) (actorsvc.Opt[int32], bool) {
	if v == nil {
		return actorsvc.Null[int32](), true
	}
	n, ok := int32Field(v)
	if !ok {
		return actorsvc.Opt[int32]{}, false
	}
	return actorsvc.Some(n), true
}

// parseInt8Opt parses a present uint8-shaped field into a three-state
// Opt[int8].
func parseInt8Opt(v any) (actorsvc.Opt[int8], bool) {
	if v == nil {
		return actorsvc.Null[int8](), true
	}
	n, ok := int8Field(v)
	if !ok {
		return actorsvc.Opt[int8]{}, false
	}
	return actorsvc.Some(n), true
}

// parseStringOpt parses a present scalar field: JSON null → explicit null, a
// string → value, anything else → invalid.
func parseStringOpt(v any) (actorsvc.Opt[string], bool) {
	if v == nil {
		return actorsvc.Null[string](), true
	}
	s, ok := v.(string)
	if !ok {
		return actorsvc.Opt[string]{}, false
	}
	return actorsvc.Some(s), true
}

// parseMadeAtOpt parses a present made_at field: JSON null → explicit null, a
// non-empty datetime string matching the v11 storage layout → value, anything
// else → invalid.
func parseMadeAtOpt(v any) (actorsvc.Opt[time.Time], bool) {
	if v == nil {
		return actorsvc.Null[time.Time](), true
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return actorsvc.Opt[time.Time]{}, false
	}
	t, err := time.Parse(timeLayout, s)
	if err != nil {
		return actorsvc.Opt[time.Time]{}, false
	}
	return actorsvc.Some(t), true
}

// parseUptime parses the v11 uptime switch: boolean or 0/1, anything else
// invalid.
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

// setStringOpt assigns a parsed string Opt onto the matching Input field.
func setStringOpt(in *actorsvc.Input, key string, opt actorsvc.Opt[string]) {
	switch key {
	case "name":
		in.Name = opt
	case "en":
		in.En = opt
	case "alias":
		in.Alias = opt
	case "sex":
		in.Sex = opt
	case "color":
		in.Color = opt
	case "pic":
		in.Pic = opt
	case "blurb":
		in.Blurb = opt
	case "remarks":
		in.Remarks = opt
	case "area":
		in.Area = opt
	case "height":
		in.Height = opt
	case "weight":
		in.Weight = opt
	case "birthday":
		in.Birthday = opt
	case "birth_area":
		in.BirthArea = opt
	case "blood":
		in.Blood = opt
	case "starsign":
		in.Starsign = opt
	case "school":
		in.School = opt
	case "works":
		in.Works = opt
	case "letter":
		in.Letter = opt
	case "tpl":
		in.Tpl = opt
	case "jump_url":
		in.JumpURL = opt
	case "content":
		in.Content = opt
	}
}

// setInt8Opt assigns a parsed int8 Opt onto the matching Input field.
func setInt8Opt(in *actorsvc.Input, key string, opt actorsvc.Opt[int8]) {
	switch key {
	case "level":
		in.Level = opt
	case "is_locked":
		in.IsLocked = opt
	case "status":
		in.Status = opt
	}
}

// idsInput parses and validates the DELETE/POST body {ids} against
// ActorIdsValidate: ids required, a JSON list (not an object) of 1..1000 strict
// positive ints within 1..maxID. Unknown keys are rejected (v11 has no
// array_diff_key guard, but the controller casts $data['ids'] and ignores the
// rest; rejecting keeps the contract explicit).
func (a *ActorsApi) idsInput(c *gin.Context) ([]int32, bool) {
	body, ok := decodeJSONObject(c)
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
		n, ok := int32Field(e)
		if !ok || n < 1 {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

// pathID parses and validates the :id path parameter as a positive int32. v11
// declares the route with pattern \d+, so a non-digit id does not match the
// route at all (404); a digit id above int32 max cannot exist and is also 404.
func (a *ActorsApi) pathID(c *gin.Context) (int32, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "演员不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "演员不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n > maxID || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found", "演员不存在")
		return 0, false
	}
	return int32(n), true
}

// ——— value helpers ———

// decodeJSONObject reads the request body as a JSON object with numbers
// preserved as json.Number (so integer type_id/level keep exactness and
// strict-JSON-int checks can reject floats/strings). It returns (nil, false)
// for a malformed body or a non-object top level.
func decodeJSONObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

// int32Field parses a JSON value as an exact integer fitting int32 (rejects
// fractional, exponent and negative forms, mirroring v11 ConcernsStrictIntegers).
func int32Field(v any) (int32, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < 1 || i > math.MaxInt32 {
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
	if err != nil || i < 0 || i > math.MaxInt8 {
		return 0, false
	}
	return int8(i), true
}

// parseUintQuery parses a query string as a strict unsigned integer within
// [min, max] (v11 ActorListFilter::isStrictUint).
func parseUintQuery(v []string, min, max int64) (int64, bool) {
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

// runeLen returns the rune count of s.
func runeLen(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}

// formatTimePtr renders a nullable timestamp as *string (nil → null).
func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(timeLayout)
	return &s
}
