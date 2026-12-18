// Package binding is the HTTP adapter for the D10 collect classification
// sync/bind slice (v11 app/admin/controller/Collect.php bind / syncCategories /
// autoBind / unbind, reference/raw/routes.tsv 284–287). It composes the two
// already-implemented service slices into the /admin/collects/:id route family:
//
//	POST   /admin/collects/:id/categories/sync -> synctypes.Service.SyncTypes (V26397)
//	POST   /admin/collects/:id/binding/auto    -> synctypes.Service.AutoBind  (V26511)
//	PUT    /admin/collects/:id/binding         -> binding.Service.BindMany     (V26596)
//	DELETE /admin/collects/:id/binding         -> binding.Service.Unbind       (V26665)
//
// The adapter only performs the v11 controller-level duties: resolve the actor,
// enforce the coarse collect.update permission point before any service call,
// validate the request body shape, then map each service's sentinel errors to
// the v11 machine codes and HTTP statuses:
//
// 404 not_found: collect row missing (or a non-numeric :id)
// 422 collect_binding_type_invalid: a target type_id is missing or belongs to a different mid (binding.BindMany guard)
// 422 validation_failed: role(mid=9) refused, malformed body, non-strict integers, empty/non-list names
// 422 type_parent_invalid: sync pid is not a same-mid top-level type
// 422 type_en_duplicate: sync could not allocate a unique en alias
// 502 collect_no_remote_types: the remote site yields no category list
// 502 collect_source_unreachable: remote fetch/parse/block failure
//
// The remote category fetch (CollectSourceClient.FetchCategories) and the
// three-level auto-bind matching stay inside synctypes.Service; this adapter
// never touches outbound transport or the binding column directly. The
// deadlock-retry + row-lock transaction wrapper and the full collect-detail
// re-fetch after a write remain the integrator's concern: bindMany/unbind
// return the merged binding map (v11 returns the full formatted detail row),
// which this adapter surfaces as {"binding": …}.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitBindingRouter exposes the route group for
// mounting and tests. The concrete collect.update permission-point catalog
// registration and the JWT + permission middleware stay with the integrator as
// well.
package binding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	collectbinding "github.com/flipped-aurora/gin-vue-admin/server/service/collect/binding"
	collectsource "github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/synctypes"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse collect.update permission point
// (v11 app/admin/route/route.php:843–849). A role holding collect.update
// carries exactly these (path, method) policies; the super-admin Wildcard
// authorizes all of them via Set.Allows.
var (
	collectActionSync   = permissions.Action{Path: "/admin/collects/:id/categories/sync", Method: http.MethodPost}
	collectActionAuto   = permissions.Action{Path: "/admin/collects/:id/binding/auto", Method: http.MethodPost}
	collectActionBind   = permissions.Action{Path: "/admin/collects/:id/binding", Method: http.MethodPut}
	collectActionUnbind = permissions.Action{Path: "/admin/collects/:id/binding", Method: http.MethodDelete}
)

// syncNamesMax is v11 Collect::SYNC_NAMES_MAX: the upper bound on an explicit
// names list submitted to categories/sync.
const syncNamesMax = 500

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// BindService is the minimal slice of collect/binding.Service this adapter
// composes (BindMany / BindMissing / Unbind). A concrete *collectbinding.Service
// satisfies it; defining the interface here keeps the adapter decoupled from the
// service's full surface. BindMissing is not called by this adapter (the
// three-level auto-bind path invokes it inside synctypes.Service), but it is
// part of the binding write contract and is declared for completeness.
type BindService interface {
	BindMany(ctx context.Context, id int64, bindings map[string]int64) (map[string]int64, error)
	BindMissing(ctx context.Context, id int64, bindings map[string]int64) error
	Unbind(ctx context.Context, id int64, remoteIDs []string, all bool) (map[string]int64, error)
}

// SyncService is the minimal slice of collect/synctypes.Service this adapter
// composes (SyncTypes / AutoBind). A concrete *synctypes.Service satisfies it.
type SyncService interface {
	SyncTypes(ctx context.Context, collectID int64, names []string, pid int64) (*synctypes.SyncResult, error)
	AutoBind(ctx context.Context, collectID int64) (*synctypes.BindResult, error)
}

// BindingApi is the HTTP adapter for the collect classification sync/bind
// route family.
type BindingApi struct {
	bind  BindService
	sync  SyncService
	actor ActorResolver
}

// NewBindingApi builds the adapter. bind, sync and actor are required: a nil
// actor denies every request (default deny), and a nil service is a programming
// error surfaced as 500 on first use.
func NewBindingApi(bind BindService, sync SyncService, actor ActorResolver) *BindingApi {
	return &BindingApi{bind: bind, sync: sync, actor: actor}
}

// InitBindingRouter mounts the collect classification sync/bind route family
// (reference/raw/routes.tsv 284–287) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + collect.update permission
// middleware upstream. The `:id` wildcard name matches the one already used by
// the collect CRUD, remote-browse and run adapters for the shared `collects`
// segment, so the route tree stays conflict-free on integration mount.
func InitBindingRouter(group *gin.RouterGroup, api *BindingApi) {
	group.POST("collects/:id/categories/sync", api.SyncCategories)
	group.POST("collects/:id/binding/auto", api.AutoBind)
	group.PUT("collects/:id/binding", api.Bind)
	group.DELETE("collects/:id/binding", api.Unbind)
}

// SyncCategories handles POST /admin/collects/:id/categories/sync (V26397):
// build the remote category names (or the submitted names list) into the local
// type tree under the collect's mid. Coarse point: collect.update. The response
// carries {added, skipped, message}; a role station (mid=9) is refused with 422
// validation_failed.
func (a *BindingApi) SyncCategories(c *gin.Context) {
	if !a.authorized(c, collectActionSync) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	names, pid, ok := a.syncParams(c)
	if !ok {
		return
	}

	res, err := a.sync.SyncTypes(c.Request.Context(), id, names, pid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"added": res.Added, "skipped": res.Skipped, "message": res.Message}, c)
}

// AutoBind handles POST /admin/collects/:id/binding/auto (V26511): run the
// three-level matching (exact -> custom rule -> fuzzy) and bind only the
// still-unbound remote categories, never overwriting an existing binding.
// Coarse point: collect.update. The response carries {bound, total, message};
// a role station (mid=9) is refused with 422 validation_failed.
func (a *BindingApi) AutoBind(c *gin.Context) {
	if !a.authorized(c, collectActionAuto) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}

	res, err := a.sync.AutoBind(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"bound": res.Bound, "total": res.Total, "message": res.Message}, c)
}

// Bind handles PUT /admin/collects/:id/binding (V26596): merge the submitted
// remote-id -> local type-id bindings into the collect's binding column,
// validating that every target type_id exists and shares the collect's mid
// (collect_binding_type_invalid otherwise). Coarse point: collect.update. The
// response carries {binding: …} (the merged map; v11 returns the full detail
// row, whose re-fetch is the integrator's concern).
func (a *BindingApi) Bind(c *gin.Context) {
	if !a.authorized(c, collectActionBind) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	bindings, ok := a.bindParams(c)
	if !ok {
		return
	}

	merged, err := a.bind.BindMany(c.Request.Context(), id, bindings)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"binding": merged}, c)
}

// Unbind handles DELETE /admin/collects/:id/binding (V26665): clear the whole
// binding column ({all: true}) or only the listed remote ids. Coarse point:
// collect.update. The response carries {binding: …} (the resulting map).
func (a *BindingApi) Unbind(c *gin.Context) {
	if !a.authorized(c, collectActionUnbind) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	remoteIDs, all, ok := a.unbindParams(c)
	if !ok {
		return
	}

	merged, err := a.bind.Unbind(c.Request.Context(), id, remoteIDs, all)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"binding": merged}, c)
}

// --- request body validation ---

// syncParams reads and validates the optional names/pid body keys of
// categories/sync (v11 Collect::syncCategories). names, when present, must be a
// non-empty JSON list of 1–500 strings; pid, when present, must be a strict
// non-negative integer. An absent names yields nil (the service fetches the
// remote categories); an absent pid yields 0.
func (a *BindingApi) syncParams(c *gin.Context) (names []string, pid int64, ok bool) {
	raw, ok := a.bodyObject(c)
	if !ok {
		return nil, 0, false
	}

	if v, present := raw["names"]; present {
		var list []string
		if err := json.Unmarshal(v, &list); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, 0, false
		}
		if len(list) == 0 || len(list) > syncNamesMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, 0, false
		}
		names = list
	}

	if v, present := raw["pid"]; present {
		n, valid := strictUintRaw(v)
		if !valid {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, 0, false
		}
		pid = int64(n)
	}
	return names, pid, true
}

// bindParams reads and validates the bindings body key of PUT /binding (v11
// Collect::bind). bindings must be a non-empty JSON object mapping a remote
// category id to a strict positive type_id. A missing/null/empty/non-object
// bindings or any non-strict type_id is 422 validation_failed.
func (a *BindingApi) bindParams(c *gin.Context) (map[string]int64, bool) {
	raw, ok := a.bodyObject(c)
	if !ok {
		return nil, false
	}

	v, present := raw["bindings"]
	if !present {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(v, &obj); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	if len(obj) == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}

	bindings := make(map[string]int64, len(obj))
	for remoteID, tv := range obj {
		n, valid := strictPosIntRaw(tv)
		if !valid {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false
		}
		bindings[remoteID] = int64(n)
	}
	return bindings, true
}

// unbindParams reads and validates the all/remote_ids body keys of DELETE
// /binding (v11 Collect::unbind). all defaults to false and must be a JSON
// boolean when present; when all is false, remote_ids must be a JSON list of
// strings (each remote id is strval-coerced in v11, but the wire contract is
// string ids).
func (a *BindingApi) unbindParams(c *gin.Context) (remoteIDs []string, all bool, ok bool) {
	raw, ok := a.bodyObject(c)
	if !ok {
		return nil, false, false
	}

	if v, present := raw["all"]; present {
		if err := json.Unmarshal(v, &all); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false, false
		}
	}

	if !all {
		if v, present := raw["remote_ids"]; present {
			var list []string
			if err := json.Unmarshal(v, &list); err != nil {
				a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
				return nil, false, false
			}
			remoteIDs = list
		}
	}
	return remoteIDs, all, true
}

// bodyObject reads the request body once into a top-level JSON object map. An
// empty body is treated as an empty object (v11 `(array) $this->request->post()`
// on an empty body yields no keys, which syncCategories/unbind accept); a
// malformed body is 422.
func (a *BindingApi) bodyObject(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]json.RawMessage{}, true
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return raw, true
}

// --- strict integer parsing (mirrors v11 ConcernsStrictIntegers) ---

// strictUintRaw decodes a JSON value as a strict non-negative integer: a JSON
// integer >= 0, or a digit-only string without a leading zero ("0" excepted).
// Floats, booleans, nulls, negatives, exponents and strings like "01"/"1.5"
// are rejected, mirroring v11 strictUint.
func strictUintRaw(raw json.RawMessage) (int, bool) {
	t := bytes.TrimSpace(raw)
	if bytes.Equal(t, []byte("null")) {
		return 0, false
	}
	var i int64
	if err := json.Unmarshal(t, &i); err == nil {
		if i < 0 {
			return 0, false
		}
		return int(i), true
	}
	var s string
	if err := json.Unmarshal(t, &s); err == nil {
		if !strictDigits(s) {
			return 0, false
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// strictPosIntRaw decodes a JSON value as a strict positive integer (strictUint
// plus > 0), mirroring v11 strictPosInt.
func strictPosIntRaw(raw json.RawMessage) (int, bool) {
	n, ok := strictUintRaw(raw)
	return n, ok && n > 0
}

// strictDigits reports whether s is a digit-only string without a leading zero
// (except the single "0"), mirroring v11 ctype_digit + leading-zero guard.
func strictDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s == "0" || s[0] != '0'
}

// --- authorization, path and error mapping ---

// authorized resolves the actor's permission set and applies the coarse
// collect.update point check. It runs before any service call, so a denied
// request never reaches the store. It returns false after writing the failure
// response.
func (a *BindingApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// pathID parses and validates the :id path parameter. A non-numeric or
// non-positive id is 404 (v11 pins `:id` to `\d+`, so such a path never matches
// and falls through to the router's 404).
func (a *BindingApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源站不存在")
		return 0, false
	}
	return n, true
}

// writeServiceError maps the binding / synctypes / source sentinel errors to
// v11 machine codes and HTTP statuses. The message is a fixed generic string —
// the underlying error text is never echoed, so no internal detail (and never a
// remote URL/appkey) leaks into the response or logs.
func (a *BindingApi) writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, collectbinding.ErrNotFound), errors.Is(err, synctypes.ErrNotFound):
		a.writeError(c, http.StatusNotFound, "not_found", "资源站不存在")
	case errors.Is(err, collectbinding.ErrBindingTypeInvalid):
		a.writeError(c, http.StatusUnprocessableEntity, "collect_binding_type_invalid", "目标分类不存在或类型不一致")
	case errors.Is(err, synctypes.ErrValidationFailed):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case errors.Is(err, synctypes.ErrParentInvalid):
		a.writeError(c, http.StatusUnprocessableEntity, "type_parent_invalid", "父分类不合法")
	case errors.Is(err, synctypes.ErrEnDuplicate):
		a.writeError(c, http.StatusUnprocessableEntity, "type_en_duplicate", "分类别名重复")
	case errors.Is(err, synctypes.ErrNoRemoteTypes):
		a.writeError(c, http.StatusBadGateway, "collect_no_remote_types", "远端无分类")
	case errors.Is(err, collectsource.ErrUnreachable):
		a.writeUnreachable(c, err)
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeUnreachable maps an outbound/parse failure to 502
// collect_source_unreachable. Only a parse failure carries diagnosis detail: the
// already-masked URL and the sanitized response prefix (never the raw appkey);
// every other failure stays cause-agnostic (v11 issue #226).
func (a *BindingApi) writeUnreachable(c *gin.Context, err error) {
	data := gin.H{"error": collectsource.CodeUnreachable}
	msg := "资源站不可达"
	var pe *collectsource.ParseError
	if errors.As(err, &pe) {
		data["reason"] = pe.Reason
		data["url"] = pe.URL
		data["response"] = pe.Snippet
		msg = pe.Error()
	}
	c.AbortWithStatusJSON(http.StatusBadGateway, response.Response{
		Code: response.ERROR,
		Data: data,
		Msg:  msg,
	})
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status.
func (a *BindingApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
