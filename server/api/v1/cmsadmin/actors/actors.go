// Package actors is the HTTP adapter for the D03 catalog actor admin slice
// (v11 app/admin/controller/Actor.php, reference/raw/routes.tsv 131-137). It
// maps the already-implemented service slices — service/catalog/actor
// (List/Detail/Create/Update on the `actor` table) and
// service/catalog/content (the shared RecycleBinService Recycle/Restore/Delete)
// — onto the /admin/actors route family:
//
//	GET    /admin/actors         List    actor.read   — 列表（默认不含已回收行）
//	POST   /admin/actors         Create  actor.create — 新建
//	GET    /admin/actors/:id     Detail  actor.read   — 详情（回收站内也可读）
//	PUT    /admin/actors/:id     Update  actor.update — 更新
//	DELETE /admin/actors         Delete  actor.delete — 物理删除（仅回收站内）
//	POST   /admin/actors/recycle Recycle actor.update — 批量放入回收站
//	POST   /admin/actors/restore Restore actor.update — 批量恢复
//
// The actor.read/create/update/delete permission points are enforced here
// BEFORE any service call, mirroring v11 AdminPermission: the adapter resolves
// the actor's Casbin permission set (service/cmsadmin/permissions.Set) and
// requires the specific (path, method) action for the endpoint. The canonical
// Casbin actions for the actor.* points are declared locally (actorListAction,
// actorDetailAction, …) — registering those points into the central permission
// catalog stays with the integrator. A nil actor denies everything (403
// forbidden); a failed Resolve maps to 401 unauthorized; a resolved set missing
// the action maps to 403 forbidden.
//
// Response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin/arts, cmsadmin/mangas and the other catalog adapters: success via
// response.OkWithData (code=0), failure via writeError (code=7) with the v11
// machine code kept in data.error and the correct HTTP status
// (401/403/404/422), so machine code and human-readable text stay separate.
//
// Service-slice scope honesty: the actor service slice persists a subset of the
// v11 actor row — type_id/type_id_1 (via the `type` lookup), name, en, alias,
// letter, pic, level, is_locked, status and the recycle marker. The remaining
// v11 writable fields (sex/color/blurb/remarks/area/height/weight/birthday/
// birth_area/blood/starsign/school/works/tpl/jump_url/content/made_at, the en
// pinyin fallback, the letter derivation and the hits/score counters) are NOT
// persisted by the slice, so this adapter rejects them with 422 rather than
// silently dropping them. The same applies to list filters/pagination the slice
// does not model (page/per_page/type_id/status/level/pic/wd/order): the actor
// service slice exposes a visibility-filtered list only (recycle=0|1), so GET
// /admin/actors returns a plain `{items: [...]}` — no fabricated pagination.
//
// The batch endpoint (POST /admin/actors/batch) is out of scope for this slice
// (owned by D16) and is deliberately not mounted here.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitActorsRouter exposes the route group for
// mounting and tests.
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

// Canonical Casbin actions for the actor.* permission points (routes.tsv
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
// sibling catalog adapter cmsadmin/arts.
const timeLayout = "2006-01-02 15:04:05"

// Validation bounds mirroring v11 ActorIdsValidate / ActorListValidate and the
// actor service slice's field ranges (actor.id is integer unsigned; type_id is
// smallint unsigned per ActorListFilter).
const (
	maxIDs    = 1000 // ActorIdsValidate ids max items.
	maxTypeID = math.MaxInt32
	maxLevel  = 9
	maxFlag   = 1 // is_locked / status.
	enMaxLen  = 255
	aliasMax  = 255
	letterMax = 1
	picMaxLen = 1024
)

// writeKeys are the create/update body keys the actor service Input models.
// v11's sex/color/blurb/remarks/area/height/weight/birthday/birth_area/blood/
// starsign/school/works/tpl/jump_url/content/made_at and the counter fields are
// out of scope for this slice and rejected as unknown keys (validation_failed)
// rather than silently dropped.
var writeKeys = map[string]bool{
	"type_id": true, "name": true, "en": true, "alias": true, "letter": true,
	"pic": true, "level": true, "is_locked": true, "status": true,
}

// ActorService is the minimal slice of actorsvc.Service this adapter needs
// (list/detail/create/update). A concrete *actorsvc.Service satisfies it;
// defining the interface here keeps the adapter decoupled from the service's
// full surface and lets tests inject a spy for the error path.
type ActorService interface {
	List(ctx context.Context, recycle bool) ([]actorsvc.Actor, error)
	Detail(ctx context.Context, id int32) (*actorsvc.Actor, error)
	Create(ctx context.Context, in actorsvc.CreateInput) (*actorsvc.Actor, error)
	Update(ctx context.Context, id int32, in actorsvc.UpdateInput) (*actorsvc.Actor, error)
}

// RecycleBinService is the minimal slice of content.Service this adapter needs
// for recycle/restore/physical-delete. A concrete *content.Service satisfies it.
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

// actorView is the wire shape of an actor row carrying only the fields the
// service slice persists. It is deliberately smaller than v11's actor detail:
// returning zero-filled placeholders for the unpersisted columns would imply
// they were written. recycled_at is null for a visible row.
type actorView struct {
	ID         int32   `json:"id"`
	TypeID     int32   `json:"type_id"`
	TypeID1    int32   `json:"type_id_1"`
	Name       string  `json:"name"`
	En         string  `json:"en"`
	Alias      string  `json:"alias"`
	Letter     string  `json:"letter"`
	Pic        string  `json:"pic"`
	Level      int8    `json:"level"`
	IsLocked   int8    `json:"is_locked"`
	Status     int8    `json:"status"`
	UpdatedAt  string  `json:"updated_at"`
	RecycledAt *string `json:"recycled_at"`
}

// toView projects a service Actor into the wire view.
func toView(a actorsvc.Actor) actorView {
	return actorView{
		ID:         a.ID,
		TypeID:     a.TypeID,
		TypeID1:    a.TypeID1,
		Name:       a.Name,
		En:         a.En,
		Alias:      a.Alias,
		Letter:     a.Letter,
		Pic:        a.Pic,
		Level:      a.Level,
		IsLocked:   a.IsLocked,
		Status:     a.Status,
		UpdatedAt:  a.UpdatedAt.Format(timeLayout),
		RecycledAt: formatTimePtr(a.RecycledAt),
	}
}

// ——— handlers ———

// List handles GET /admin/actors. The actor service slice exposes a
// visibility-filtered list only (recycle=0|1, default 0 = visible rows), so the
// response is a plain `{items: [...]}` without fabricated pagination; the list
// excludes recycle-bin rows unless recycle=1. Coarse point: actor.read. Any
// query key other than `recycle` (including page/per_page and the unmodeled
// filters type_id/status/level/pic/wd) is 422 because the slice cannot honor it.
func (a *ActorsApi) List(c *gin.Context) {
	if !a.authorized(c, actorListAction) {
		return
	}
	recycle, ok := a.parseListQuery(c)
	if !ok {
		return
	}

	items, err := a.actors.List(c.Request.Context(), recycle)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	views := make([]actorView, 0, len(items))
	for _, it := range items {
		views = append(views, toView(it))
	}
	response.OkWithData(gin.H{"items": views}, c)
}

// Detail handles GET /admin/actors/:id: the single-row detail. Coarse point:
// actor.read. A missing id returns 404 not_found; a recycled row is still
// readable here (v11 detail reads the recycle bin).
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
	response.OkWithData(toView(*got), c)
}

// Create handles POST /admin/actors. Coarse point: actor.create. A missing or
// non-positive type_id or a missing/blank name is 422 validation_failed; a
// type_id that does not hit the `type` table (or whose mid is not the actor
// module) is 422 actor_type_invalid, with no side effect.
func (a *ActorsApi) Create(c *gin.Context) {
	if !a.authorized(c, actorCreateAction) {
		return
	}
	in, ok := a.parseCreateInput(c)
	if !ok {
		return
	}
	created, err := a.actors.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(*created), c)
}

// Update handles PUT /admin/actors/:id: partial update (only the submitted
// fields change). Coarse point: actor.update. A missing or recycled id is 404
// not_found; an invalid type_id is 422 actor_type_invalid; an empty name is 422
// validation_failed. Re-applying the same patch is idempotent.
func (a *ActorsApi) Update(c *gin.Context) {
	if !a.authorized(c, actorUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.parseUpdateInput(c)
	if !ok {
		return
	}
	updated, err := a.actors.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(*updated), c)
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
// coarse permission-point check for the endpoint's action. It returns ok=true
// when authorized, or writes the failure response (401 unauthorized / 403
// forbidden) and returns false. It runs before any validation and before any
// service call.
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
	switch actorsvc.Code(err) {
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "actor_type_invalid":
		a.writeError(c, http.StatusUnprocessableEntity, "actor_type_invalid", "演员分类无效")
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "演员不存在")
	default:
		if code := content.NotInRecycleCode(err); code != "" {
			a.writeError(c, http.StatusUnprocessableEntity, code, "演员不在回收站")
			return
		}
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

// parseListQuery parses the GET query for the single key the actor service
// slice honors: recycle (0/1). Any other query key — including page/per_page
// (pagination is not modelled by the slice) and the v11 filters type_id/status/
// level/pic/wd/order — is rejected with 422 because the slice cannot honor it.
func (a *ActorsApi) parseListQuery(c *gin.Context) (bool, bool) {
	q := c.Request.URL.Query()
	for k := range q {
		if k != "recycle" {
			a.invalid(c)
			return false, false
		}
	}
	recycle := false
	if v, present := q["recycle"]; present {
		switch v[0] {
		case "0":
			recycle = false
		case "1":
			recycle = true
		default:
			a.invalid(c)
			return false, false
		}
	}
	return recycle, true
}

// parseCreateInput parses and validates the POST body into an actorsvc.CreateInput.
// type_id (strict positive int) and name (string) are required; en/alias/letter/
// pic are optional strings; level/is_locked/status are optional integers in
// their v11 ranges. Unknown keys are rejected with 422, never silently dropped.
func (a *ActorsApi) parseCreateInput(c *gin.Context) (actorsvc.CreateInput, bool) {
	var in actorsvc.CreateInput
	body, ok := decodeObject(c)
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

	raw, present := body["type_id"]
	if !present {
		a.invalid(c)
		return in, false
	}
	n, ok := strictInt(raw)
	if !ok || n < 1 || n > maxTypeID {
		a.invalid(c)
		return in, false
	}
	in.TypeID = int32(n)

	raw, present = body["name"]
	if !present {
		a.invalid(c)
		return in, false
	}
	name, ok := raw.(string)
	if !ok {
		a.invalid(c)
		return in, false
	}
	in.Name = name

	if v, present := body["en"]; present {
		s, ok := v.(string)
		if !ok || runeLen(s) > enMaxLen {
			a.invalid(c)
			return in, false
		}
		in.En = s
	}
	if v, present := body["alias"]; present {
		s, ok := v.(string)
		if !ok || runeLen(s) > aliasMax {
			a.invalid(c)
			return in, false
		}
		in.Alias = s
	}
	if v, present := body["letter"]; present {
		s, ok := v.(string)
		if !ok || runeLen(s) > letterMax {
			a.invalid(c)
			return in, false
		}
		in.Letter = s
	}
	if v, present := body["pic"]; present {
		s, ok := v.(string)
		if !ok || runeLen(s) > picMaxLen {
			a.invalid(c)
			return in, false
		}
		in.Pic = s
	}
	if v, present := body["level"]; present {
		n, ok := strictInt(v)
		if !ok || n < 0 || n > maxLevel {
			a.invalid(c)
			return in, false
		}
		in.Level = int8(n)
	}
	if v, present := body["is_locked"]; present {
		n, ok := strictInt(v)
		if !ok || n < 0 || n > maxFlag {
			a.invalid(c)
			return in, false
		}
		in.IsLocked = int8(n)
	}
	if v, present := body["status"]; present {
		n, ok := strictInt(v)
		if !ok || n < 0 || n > maxFlag {
			a.invalid(c)
			return in, false
		}
		in.Status = int8(n)
	}
	return in, true
}

// parseUpdateInput parses and validates the PUT body into an actorsvc.UpdateInput.
// Every field is optional; when present, type_id is a strict positive int and
// the text/int fields carry the same range checks as create. Unknown keys are
// rejected with 422.
func (a *ActorsApi) parseUpdateInput(c *gin.Context) (actorsvc.UpdateInput, bool) {
	var in actorsvc.UpdateInput
	body, ok := decodeObject(c)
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
		n, ok := strictInt(v)
		if !ok || n < 1 || n > maxTypeID {
			a.invalid(c)
			return in, false
		}
		t := int32(n)
		in.TypeID = &t
	}
	for _, key := range []string{"name", "en", "alias", "letter", "pic"} {
		if v, present := body[key]; present {
			s, ok := v.(string)
			if !ok {
				a.invalid(c)
				return in, false
			}
			switch key {
			case "name":
				in.Name = &s
			case "en":
				if runeLen(s) > enMaxLen {
					a.invalid(c)
					return in, false
				}
				in.En = &s
			case "alias":
				if runeLen(s) > aliasMax {
					a.invalid(c)
					return in, false
				}
				in.Alias = &s
			case "letter":
				if runeLen(s) > letterMax {
					a.invalid(c)
					return in, false
				}
				in.Letter = &s
			case "pic":
				if runeLen(s) > picMaxLen {
					a.invalid(c)
					return in, false
				}
				in.Pic = &s
			}
		}
	}
	if v, present := body["level"]; present {
		n, ok := strictInt(v)
		if !ok || n < 0 || n > maxLevel {
			a.invalid(c)
			return in, false
		}
		l := int8(n)
		in.Level = &l
	}
	if v, present := body["is_locked"]; present {
		n, ok := strictInt(v)
		if !ok || n < 0 || n > maxFlag {
			a.invalid(c)
			return in, false
		}
		l := int8(n)
		in.IsLocked = &l
	}
	if v, present := body["status"]; present {
		n, ok := strictInt(v)
		if !ok || n < 0 || n > maxFlag {
			a.invalid(c)
			return in, false
		}
		l := int8(n)
		in.Status = &l
	}
	return in, true
}

// idsInput parses and validates the DELETE/POST body {ids} against
// ActorIdsValidate: ids required, a JSON list (not an object) of 1..1000 strict
// positive ints within 1..4294967295. Unknown keys are rejected (v11 has no
// array_diff_key guard, but the controller casts $data['ids'] and ignores the
// rest; rejecting keeps the contract explicit).
func (a *ActorsApi) idsInput(c *gin.Context) ([]int32, bool) {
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
		if !ok || n < 1 || n > maxTypeID {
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
	if err != nil || n > maxTypeID || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found", "演员不存在")
		return 0, false
	}
	return int32(n), true
}

// ——— value helpers ———

// decodeObject reads the request body as a JSON object with numbers preserved
// as json.Number (so integer type_id/level keep exactness and strict-JSON-int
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
// null, strings, and fractional/exponent numbers (v11 strict JSON int).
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

// runeLen returns the rune count of s (mirrors the service's UTF-8 length
// guard).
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
