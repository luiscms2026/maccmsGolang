// Package ipblock is the HTTP adapter for the D15「IP 封禁」admin slice
// (v11 app/admin/controller/IpBlock.php, reference/raw/trace.tsv
// V45509/V45561/V45667/V45697). It maps the already-delivered
// IpBlockService (service/ops/ipblock, S1502) to the /admin/ip-blocks route
// family:
//
//	GET    /admin/ip-blocks          List     (security.read|security.access)
//	POST   /admin/ip-blocks          Create   (security.update|security.ban)
//	DELETE /admin/ip-blocks/:id      Revoke   (security.update|security.unban)
//	POST   /admin/ip-blocks/unban    RevokeByTarget (security.update|security.unban)
//
// Each permission point name maps to a coarse Casbin (path, method) action.
// Two points may grant the same action (v11's `security.read|security.access`
// on the list route), so a single Set.Allows check per endpoint implements the
// OR semantics: holding either point yields the same action. The canonical
// actions below mirror the DefaultCatalog convention (`:id` path placeholder),
// so the integrator registers `security.read/access/update/ban/unban` points
// that resolve to these exact actions; this package only declares them.
//
// The adapter performs the coarse permission-point check before any service
// call, so a denied request never reaches the store (权限拒绝不查库), and maps
// every service error to a fixed machine code with a generic message — no
// internal detail leaks. It writes nothing to the global router (shared wiring
// stays with the integrator); InitIpBlockRouter exposes the route group for
// mounting and tests.
//
// Not implemented here (out of this package's scope, v11 P2 待整合):
//   - `ip_whitelisted` / `ip_block_site` (whitelist and site-host protection)
//     live in IpBlockService::create but depend on cross-domain ConfigService +
//     DNS; the Go service slice (S1502) does not carry them.
//   - `security:ip-block-sync` (syncActiveFromDb) belongs to 16/jobs.
//   - `/admin/access-anomalies` consumes the abnormal-access service, not this
//     slice.
package ipblock

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	ipblocksvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/ipblock"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks. They mirror
// the actions the security.* permission points grant: security.read and
// security.access both grant the list action; security.update and security.ban
// both grant the create action; security.update and security.unban both grant
// the delete and unban actions. The super-admin Wildcard authorizes all of
// them via Set.Allows.
var (
	ipBlockActionList   = permissions.Action{Path: "/admin/ip-blocks", Method: http.MethodGet}
	ipBlockActionCreate = permissions.Action{Path: "/admin/ip-blocks", Method: http.MethodPost}
	ipBlockActionDelete = permissions.Action{Path: "/admin/ip-blocks/:id", Method: http.MethodDelete}
	ipBlockActionUnban  = permissions.Action{Path: "/admin/ip-blocks/unban", Method: http.MethodPost}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9). The List handler rejects any page
// above it as validation_failed, which also prevents the (page-1)*per_page
// offset from overflowing int inside the service paginate.
const pageMax = 1000000000

// listQuery keys (v11 IpBlock::LIST_KNOWN_KEYS). Any query key outside this set
// is validation_failed.
var listKnownKeys = map[string]struct{}{
	"source": {}, "active": {}, "page": {}, "per_page": {},
}

// ActorResolver resolves the current admin's identity (username) and permission
// set from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny). The username snapshots into ip_block.created_by/revoked_by
// (v11 `$admin->name`).
type ActorResolver interface {
	Resolve(c *gin.Context) (name string, set *permissions.Set, err error)
}

// IpBlockService is the minimal slice of ipblock.IpBlockService this adapter
// needs. A concrete *ipblock.IpBlockService satisfies it.
type IpBlockService interface {
	List(ctx context.Context, f ipblocksvc.ListFilter, page, perPage int) (ipblocksvc.ListResult, error)
	Create(ctx context.Context, req ipblocksvc.CreateRequest) (*ipblocksvc.BlockRow, error)
	Revoke(ctx context.Context, id int64, revokedBy string) error
	RevokeByTarget(ctx context.Context, ipOrCIDR, revokedBy string) (int, error)
}

// IpBlockApi is the HTTP adapter for the /admin/ip-blocks route family.
type IpBlockApi struct {
	svc   IpBlockService
	actor ActorResolver
}

// NewIpBlockApi builds the adapter. actor is required (a nil actor denies every
// request, default deny); a nil svc is a programming error surfaced as 500 on
// first use.
func NewIpBlockApi(svc IpBlockService, actor ActorResolver) *IpBlockApi {
	return &IpBlockApi{svc: svc, actor: actor}
}

// InitIpBlockRouter mounts the /admin/ip-blocks route family onto the given
// router group. The caller owns the group prefix (/admin) and the JWT +
// permission middleware upstream; this package adds no global wiring.
func InitIpBlockRouter(group *gin.RouterGroup, api *IpBlockApi) {
	group.GET("ip-blocks", api.List)
	group.POST("ip-blocks", api.Create)
	group.DELETE("ip-blocks/:id", api.Delete)
	group.POST("ip-blocks/unban", api.Unban)
}

// blockView is the wire shape of one ip_block row (v11 IpBlockService::
// formatRow). Permanent is derived from the expires_at sentinel, mirroring the
// PHP `permanent` field. RevokedAt/RevokedBy stay pointers so an un-revoked
// row serializes null (not "").
type blockView struct {
	ID        int64   `json:"id"`
	IPOrCIDR  string  `json:"ip_or_cidr"`
	Reason    string  `json:"reason"`
	Source    string  `json:"source"`
	CreatedBy string  `json:"created_by"`
	ExpiresAt string  `json:"expires_at"`
	Permanent bool    `json:"permanent"`
	RevokedAt *string `json:"revoked_at"`
	RevokedBy *string `json:"revoked_by"`
	CreatedAt string  `json:"created_at"`
}

// toView projects a service BlockRow into the wire view.
func toView(r *ipblocksvc.BlockRow) blockView {
	if r == nil {
		return blockView{}
	}
	return blockView{
		ID:        r.ID,
		IPOrCIDR:  r.IPOrCIDR,
		Reason:    r.Reason,
		Source:    r.Source,
		CreatedBy: r.CreatedBy,
		ExpiresAt: r.ExpiresAt,
		Permanent: r.Permanent(),
		RevokedAt: r.RevokedAt,
		RevokedBy: r.RevokedBy,
		CreatedAt: r.CreatedAt,
	}
}

// List handles GET /admin/ip-blocks: whitelisted query keys
// source/active/page/per_page, filtered and paginated (id descending). Coarse
// point: security.read|security.access.
func (a *IpBlockApi) List(c *gin.Context) {
	if !a.authorized(c, ipBlockActionList) {
		return
	}
	f, page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}
	res, err := a.svc.List(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]blockView, 0, len(res.Items))
	for i := range res.Items {
		items = append(items, toView(&res.Items[i]))
	}
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (res.Total + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       res.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// createPayload mirrors the v11 AdminIpBlockCreateValidate body shape. Presence
// flags distinguish an omitted key (absent) from an explicit value, matching
// array_key_exists() semantics. Unknown keys are ignored (v11 create does not
// run assertNoUnknownKeys).
type createPayload struct {
	IPOrCIDR    string `json:"ip_or_cidr"`
	Reason      string `json:"reason"`
	DurationSec *int64 `json:"duration_seconds"`
	Permanent   *bool  `json:"permanent"`
}

// Create handles POST /admin/ip-blocks (manual ban). Coarse point:
// security.update|security.ban. The response carries the persisted row on 200
// (v11 IpBlock::store → ApiResponse::ok, not 201).
func (a *IpBlockApi) Create(c *gin.Context) {
	name, _, ok := a.authorizedName(c, ipBlockActionCreate)
	if !ok {
		return
	}
	p, ok := a.decodeCreate(c)
	if !ok {
		return
	}
	row, err := a.svc.Create(c.Request.Context(), ipblocksvc.CreateRequest{
		IPOrCIDR:        p.IPOrCIDR,
		Reason:          p.Reason,
		Source:          ipblocksvc.SourceManual,
		CreatedBy:       name,
		DurationSeconds: p.DurationSec,
		Permanent:       p.Permanent != nil && *p.Permanent,
		OperatorIP:      c.RemoteIP(),
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(row), c)
}

// Delete handles DELETE /admin/ip-blocks/:id (revoke by id). Coarse point:
// security.update|security.unban. A non-numeric id maps to 404 not_found,
// matching v11's `\d+` route pattern (a non-digit id never matches the route);
// a numeric-but-missing id maps to the service's not_found.
func (a *IpBlockApi) Delete(c *gin.Context) {
	name, _, ok := a.authorizedName(c, ipBlockActionDelete)
	if !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.svc.Revoke(c.Request.Context(), id, name); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// Unban handles POST /admin/ip-blocks/unban (revoke by target, idempotent).
// Coarse point: security.update|security.unban. The body must carry exactly the
// `ip_or_cidr` key (v11 `array_keys($data) !== ['ip_or_cidr']`); the value is
// trimmed before the lookup. The response is `{revoked: n}` where n is the
// number of active manual blocks revoked (0 on replay).
func (a *IpBlockApi) Unban(c *gin.Context) {
	name, _, ok := a.authorizedName(c, ipBlockActionUnban)
	if !ok {
		return
	}
	target, ok := a.decodeUnban(c)
	if !ok {
		return
	}
	n, err := a.svc.RevokeByTarget(c.Request.Context(), target, name)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"revoked": n}, c)
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check before any service call (权限拒绝不查库). It returns
// false after writing the failure response.
func (a *IpBlockApi) authorized(c *gin.Context, action permissions.Action) bool {
	_, _, ok := a.authorizedName(c, action)
	return ok
}

// authorizedName is authorized plus the operator username, which the write
// paths snapshot into created_by/revoked_by.
func (a *IpBlockApi) authorizedName(c *gin.Context, action permissions.Action) (string, *permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return "", nil, false
	}
	name, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return "", nil, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return "", nil, false
	}
	return name, set, true
}

// listQuery parses the whitelisted query keys source/active/page/per_page,
// mirroring v11 IpBlock::index and AdminIpBlocksListValidate. Unknown keys,
// page<1 or page>pageMax, per_page outside [1,100], a source outside
// {auto,manual} and an active outside {0,1} are all validation_failed.
func (a *IpBlockApi) listQuery(c *gin.Context) (ipblocksvc.ListFilter, int, int, bool) {
	for k := range c.Request.URL.Query() {
		if _, known := listKnownKeys[k]; !known {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return ipblocksvc.ListFilter{}, 0, 0, false
		}
	}

	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return ipblocksvc.ListFilter{}, 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return ipblocksvc.ListFilter{}, 0, 0, false
		}
		perPage = n
	}

	var f ipblocksvc.ListFilter
	if v := c.Query("source"); v != "" {
		if v != ipblocksvc.SourceAuto && v != ipblocksvc.SourceManual {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return ipblocksvc.ListFilter{}, 0, 0, false
		}
		src := v
		f.Source = &src
	}
	if v := c.Query("active"); v != "" {
		if v != "0" && v != "1" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return ipblocksvc.ListFilter{}, 0, 0, false
		}
		act := v == "1"
		f.Active = &act
	}
	return f, page, perPage, true
}

// decodeCreate validates and decodes the POST /admin/ip-blocks body against the
// v11 AdminIpBlockCreateValidate shape: ip_or_cidr required string ≤64 (the
// IP/CIDR format itself is validated by the service), reason optional string
// ≤255, duration_seconds optional integer 60..2592000, permanent optional JSON
// boolean. Unknown keys are ignored (v11 does not assert no-unknown-keys here).
func (a *IpBlockApi) decodeCreate(c *gin.Context) (createPayload, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return createPayload{}, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return createPayload{}, false
	}

	var p createPayload
	ipRaw, ok := raw["ip_or_cidr"]
	if !ok || isJSONNull(ipRaw) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return createPayload{}, false
	}
	if err := json.Unmarshal(ipRaw, &p.IPOrCIDR); err != nil || p.IPOrCIDR == "" || len(p.IPOrCIDR) > 64 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return createPayload{}, false
	}

	if rRaw, ok := raw["reason"]; ok {
		if isJSONNull(rRaw) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return createPayload{}, false
		}
		if err := json.Unmarshal(rRaw, &p.Reason); err != nil || len(p.Reason) > 255 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return createPayload{}, false
		}
	}
	if dRaw, ok := raw["duration_seconds"]; ok {
		if isJSONNull(dRaw) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return createPayload{}, false
		}
		var d int64
		if err := json.Unmarshal(dRaw, &d); err != nil || d < 60 || d > 2592000 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return createPayload{}, false
		}
		p.DurationSec = &d
	}
	if pRaw, ok := raw["permanent"]; ok {
		if isJSONNull(pRaw) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return createPayload{}, false
		}
		var b bool
		if err := json.Unmarshal(pRaw, &b); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return createPayload{}, false
		}
		p.Permanent = &b
	}
	return p, true
}

// decodeUnban validates and decodes the POST /admin/ip-blocks/unban body: the
// body must carry exactly the `ip_or_cidr` key, a string of length ≤64 (v11
// `array_keys($data) !== ['ip_or_cidr']`). The returned value is trimmed.
func (a *IpBlockApi) decodeUnban(c *gin.Context) (string, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	if len(raw) != 1 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	ipRaw, ok := raw["ip_or_cidr"]
	if !ok || isJSONNull(ipRaw) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var ip string
	if err := json.Unmarshal(ipRaw, &ip); err != nil || len(ip) > 64 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return strings.TrimSpace(ip), true
}

// pathID parses the :id path parameter as a positive int64. A non-numeric or
// non-positive id maps to 404 not_found, matching v11's `\d+` route pattern
// (such a segment never matches the route, so the request falls through to a
// 404 rather than a 422).
func (a *IpBlockApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found", "封禁记录不存在")
		return 0, false
	}
	return n, true
}

// writeServiceError maps the service's sentinel errors to v11 machine codes and
// HTTP statuses. The message is a fixed generic string — the underlying error
// text is never echoed, so no internal detail leaks.
func (a *IpBlockApi) writeServiceError(c *gin.Context, err error) {
	switch ipblocksvc.Code(err) {
	case ipblocksvc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case ipblocksvc.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "封禁记录不存在")
	case ipblocksvc.CodeIPBlockSelf:
		a.writeError(c, http.StatusUnprocessableEntity, "ip_block_self", "不能封禁自己所在的 IP")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate.
func (a *IpBlockApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
