package sites

import (
	"context"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	svcsites "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the domain.* permission points (v11
// routes.tsv 188-193). A role holding a point carries exactly these
// (path, method) policies; the super-admin Wildcard authorizes all of them
// via Set.Allows.
var (
	domainListAction   = permissions.Action{Path: "/admin/domains", Method: http.MethodGet}
	domainDetailAction = permissions.Action{Path: "/admin/domains/:id", Method: http.MethodGet}
	domainCreateAction = permissions.Action{Path: "/admin/domains", Method: http.MethodPost}
	domainUpdateAction = permissions.Action{Path: "/admin/domains/:id", Method: http.MethodPut}
	domainDeleteAction = permissions.Action{Path: "/admin/domains/:id", Method: http.MethodDelete}
	domainStatusAction = permissions.Action{Path: "/admin/domains/:id/status", Method: http.MethodPut}
)

// domainKeys is the v11 DomainService::ALLOWED_KEYS field whitelist.
var domainKeys = map[string]bool{
	"domain": true, "bind_type": true, "bind_id": true, "status": true, "sort": true,
}

// DomainService is the minimal slice of svcsites.DomainService this adapter
// needs. A concrete *svcsites.DomainService satisfies it.
type DomainService interface {
	Create(ctx context.Context, in svcsites.DomainInput) (*svcsites.Domain, error)
	Update(ctx context.Context, id int64, in svcsites.DomainInput) (*svcsites.Domain, error)
	Delete(ctx context.Context, id int64) error
	UpdateStatus(ctx context.Context, id int64, status int) (*svcsites.Domain, error)
	Get(ctx context.Context, id int64) (*svcsites.Domain, error)
	List(ctx context.Context, page, perPage int) ([]svcsites.Domain, int64, error)
}

// DomainApi is the HTTP adapter for the /admin/domains route family.
type DomainApi struct {
	svc   DomainService
	actor ActorResolver
}

// NewDomainApi builds the adapter. svc and actor are required: a nil actor
// forces default deny (403), and a nil svc is a programming error surfaced as
// a panic on first use.
func NewDomainApi(svc DomainService, actor ActorResolver) *DomainApi {
	return &DomainApi{svc: svc, actor: actor}
}

// InitDomainsRouter mounts the /admin/domains route family (routes.tsv
// 188-193) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitDomainsRouter(group *gin.RouterGroup, api *DomainApi) {
	group.GET("domains", api.List)
	group.GET("domains/:id", api.Detail)
	group.POST("domains", api.Create)
	group.PUT("domains/:id", api.Update)
	group.DELETE("domains/:id", api.Delete)
	group.PUT("domains/:id/status", api.UpdateStatus)
}

// domainDTO is the wire shape of one domain row (v11 DomainService::format):
// id/domain/bind_type/bind_id/status/sort — no created_at/updated_at.
type domainDTO struct {
	ID       int64  `json:"id"`
	Domain   string `json:"domain"`
	BindType string `json:"bind_type"`
	BindID   *int64 `json:"bind_id"`
	Status   int    `json:"status"`
	Sort     int    `json:"sort"`
}

func toDomainDTO(d *svcsites.Domain) domainDTO {
	return domainDTO{
		ID:       d.ID,
		Domain:   d.Domain,
		BindType: d.BindType,
		BindID:   d.BindID,
		Status:   int(d.Status),
		Sort:     int(d.Sort),
	}
}

// List handles GET /admin/domains: paginated (sort ASC, id ASC) with
// {items, pagination:{page, per_page, total, total_pages}}. Only page/per_page
// query keys are accepted. Coarse point: domain.read.
func (a *DomainApi) List(c *gin.Context) {
	if _, ok := authorized(a.actor, c, domainListAction); !ok {
		return
	}
	page, perPage, ok := pageParams(c)
	if !ok {
		return
	}
	items, total, err := a.svc.List(c.Request.Context(), page, perPage)
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	out := make([]domainDTO, 0, len(items))
	for i := range items {
		out = append(out, toDomainDTO(&items[i]))
	}
	writePaginated(c, out, page, perPage, total)
}

// Detail handles GET /admin/domains/:id. Coarse point: domain.read.
func (a *DomainApi) Detail(c *gin.Context) {
	if _, ok := authorized(a.actor, c, domainDetailAction); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	d, err := a.svc.Get(c.Request.Context(), id)
	if err != nil {
		a.writeDomainError(c, err)
		return
	}
	responseOk(c, toDomainDTO(d))
}

// Create handles POST /admin/domains. Coarse point: domain.update. The body
// is whitelisted to {domain, bind_type, bind_id, status, sort}; unknown keys,
// wrong JSON types and service-side validation (normalize / bind-target
// existence / enum / sort range) all map to 422 with the v11 machine code.
func (a *DomainApi) Create(c *gin.Context) {
	if _, ok := authorized(a.actor, c, domainCreateAction); !ok {
		return
	}
	in, ok := a.parseDomain(c)
	if !ok {
		return
	}
	d, err := a.svc.Create(c.Request.Context(), in)
	if err != nil {
		a.writeDomainError(c, err)
		return
	}
	responseOk(c, toDomainDTO(d))
}

// Update handles PUT /admin/domains/:id (partial). Coarse point: domain.update.
func (a *DomainApi) Update(c *gin.Context) {
	if _, ok := authorized(a.actor, c, domainUpdateAction); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	in, ok := a.parseDomain(c)
	if !ok {
		return
	}
	d, err := a.svc.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeDomainError(c, err)
		return
	}
	responseOk(c, toDomainDTO(d))
}

// Delete handles DELETE /admin/domains/:id (physical delete). Coarse point:
// domain.delete.
func (a *DomainApi) Delete(c *gin.Context) {
	if _, ok := authorized(a.actor, c, domainDeleteAction); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := a.svc.Delete(c.Request.Context(), id); err != nil {
		a.writeDomainError(c, err)
		return
	}
	responseOk(c, gin.H{})
}

// UpdateStatus handles PUT /admin/domains/:id/status. Coarse point:
// domain.update. The body must be exactly {status: 0|1} (v11
// Domain::updateStatus array_diff_key).
func (a *DomainApi) UpdateStatus(c *gin.Context) {
	if _, ok := authorized(a.actor, c, domainStatusAction); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	body, ok := decodeJSONObject(c)
	if !ok {
		writeInvalid(c)
		return
	}
	for k := range body {
		if k != "status" {
			writeInvalid(c)
			return
		}
	}
	raw, present := body["status"]
	if !present {
		writeInvalid(c)
		return
	}
	st, ok := optInt(raw, true)
	if !ok {
		writeInvalid(c)
		return
	}
	v, hasValue := st.Value()
	if !hasValue {
		// explicit null → validation_failed (v11 assertEnumInt strictUint).
		writeInvalid(c)
		return
	}
	d, err := a.svc.UpdateStatus(c.Request.Context(), id, v)
	if err != nil {
		a.writeDomainError(c, err)
		return
	}
	responseOk(c, toDomainDTO(d))
}

// parseDomain validates the POST/PUT body against the domain field whitelist
// and builds a svcsites.DomainInput. Unknown keys and wrong JSON types are
// 422; value-level validation is left to the service (which maps them to the
// same 422 with the precise machine code).
func (a *DomainApi) parseDomain(c *gin.Context) (svcsites.DomainInput, bool) {
	var in svcsites.DomainInput
	body, ok := decodeJSONObject(c)
	if !ok {
		writeInvalid(c)
		return in, false
	}
	for k := range body {
		if !domainKeys[k] {
			writeInvalid(c)
			return in, false
		}
	}

	if in.Domain, ok = optString(body["domain"], present(body, "domain")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.BindType, ok = optString(body["bind_type"], present(body, "bind_type")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.BindID, ok = optInt64(body["bind_id"], present(body, "bind_id")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.Status, ok = optInt(body["status"], present(body, "status")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.Sort, ok = optInt(body["sort"], present(body, "sort")); !ok {
		writeInvalid(c)
		return in, false
	}
	return in, true
}

// writeDomainError maps the sites service sentinel errors to v11 machine codes
// and HTTP statuses (404 not_found / 422 validation_failed / 422
// domain_duplicate / 422 site_bind_target_not_found / 422
// domain_bind_target_not_found / 500 internal_error).
func (a *DomainApi) writeDomainError(c *gin.Context, err error) {
	switch svcsites.Code(err) {
	case svcsites.CodeNotFound:
		writeError(c, http.StatusNotFound, "not_found", "域名绑定不存在")
	case svcsites.CodeDomainDuplicate:
		writeError(c, http.StatusUnprocessableEntity, svcsites.CodeDomainDuplicate, "域名已存在")
	case svcsites.CodeSiteBindTargetNotFound:
		writeError(c, http.StatusUnprocessableEntity, svcsites.CodeSiteBindTargetNotFound, "绑定的站点不存在")
	case svcsites.CodeDomainBindTargetNotFound:
		writeError(c, http.StatusUnprocessableEntity, svcsites.CodeDomainBindTargetNotFound, "绑定的目标不存在")
	case svcsites.CodeValidationFailed:
		writeError(c, http.StatusUnprocessableEntity, svcsites.CodeValidationFailed, "参数校验失败")
	default:
		writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}
