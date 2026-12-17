// Package sites is the HTTP adapter for the D05 后台多站/域名管理 slice
// (v11 app/admin/controller/Domain.php + Site.php, reference/raw/routes.tsv
// 188-204). It maps the already-implemented service slice
// (server/service/ssr/sites DomainService/SiteService and
// server/service/ssr/siteimport SiteImportExportService) onto the
// /admin/domains and /admin/sites route families:
//
//	GET    /admin/domains              domain.read   — 分页列表
//	GET    /admin/domains/:id          domain.read   — 详情
//	POST   /admin/domains              domain.update — 新建
//	PUT    /admin/domains/:id          domain.update — 更新
//	DELETE /admin/domains/:id          domain.delete — 删除
//	PUT    /admin/domains/:id/status   domain.update — 启停
//
//	GET    /admin/sites                site.read     — 分页列表
//	GET    /admin/sites/:id            site.read     — 详情
//	POST   /admin/sites                site.update   — 新建
//	PUT    /admin/sites/:id            site.update   — 更新
//	DELETE /admin/sites/:id            site.delete   — 删除
//	PUT    /admin/sites/:id/status     site.update   — 启停
//	POST   /admin/sites/import/preview site.update   — 导入预览
//	POST   /admin/sites/import         site.update   — 应用导入
//	GET    /admin/sites/export         site.read     — 导出 10 段文本
//
// The coarse permission points domain.*/site.* are enforced here against the
// actor's resolved Casbin permission set BEFORE any service call, mirroring
// v11 AdminPermission. Point registration in the D01 catalog
// (permissions.DefaultCatalog) is left to the integrator — this adapter only
// checks the concrete (path, method) actions, exactly like the sibling
// admin/card/notify adapters.
//
// The response envelope is the admin-side GVA envelope (code/data/msg),
// except GET /admin/sites/export which returns the raw text body with a
// Content-Disposition attachment. Field whitelists, unique-conflict →
// domain_duplicate, bind-target existence → domain_bind_target_not_found /
// site_bind_target_not_found, and write-then-invalidate all live in the
// service slice; this adapter only validates the request shape, resolves the
// actor and maps sentinel errors.
//
// Known gaps (mirroring the service slice, not re-implemented here):
//   - site_url/site_wapurl convenience domain binding and the
//     template_invalid existence check are not modelled in
//     svcsites.SiteService, so those keys are absent from the site wire
//     whitelist (they 422 as unknown keys);
//   - site detail does not include pc_domains/wap_domains because
//     svcsites.Store exposes no bound-domain listing for the CRUD slice.
//
// This package does not register routes into the global router (shared wiring
// stays with the integrator); InitDomainsRouter/InitSitesRouter expose the
// route groups for mounting and tests.
package sites

import (
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// v11 Pagination::PAGE_MAX (1e9) and per_page upper bound (100), mirrored from
// the sibling admin adapters. page above PAGE_MAX is validation_failed, which
// also prevents the (page-1)*per_page offset from overflowing.
const (
	pageMax    = 1000000000
	perPageMax = 100
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the
// actor's set, or writes the failure response (401 unauthorized / 403
// forbidden) and returns ok=false. It runs before any validation and before
// any service call, so a denied request never reads or writes a row.
func authorized(actor ActorResolver, c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
	if actor == nil {
		writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	_, set, err := actor.Resolve(c)
	if err != nil {
		writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return nil, false
	}
	if set == nil || !set.Allows(action) {
		writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	return set, true
}

// pageParams validates the whitelisted pagination query keys (v11
// Domain::index / Site::index array_diff_key + Pagination): only page and
// per_page are accepted, page ∈ [1, pageMax], per_page ∈ [1, perPageMax].
// Defaults are 1/20. Any unknown key or out-of-range value is 422.
func pageParams(c *gin.Context) (int, int, bool) {
	q := c.Request.URL.Query()
	for k := range q {
		if k != "page" && k != "per_page" {
			writeInvalid(c)
			return 0, 0, false
		}
	}

	page, perPage := 1, 20
	if v, present := q["page"]; present {
		raw := ""
		if len(v) > 0 {
			raw = v[0]
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > pageMax {
			writeInvalid(c)
			return 0, 0, false
		}
		page = n
	}
	if v, present := q["per_page"]; present {
		raw := ""
		if len(v) > 0 {
			raw = v[0]
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > perPageMax {
			writeInvalid(c)
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// pathID parses and validates the :id path parameter (strict positive int64).
func pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		writeInvalid(c)
		return 0, false
	}
	return n, true
}

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} inside the GVA
// success envelope.
func writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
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

// writeInvalid writes the 422 validation_failed envelope.
func writeInvalid(c *gin.Context) {
	writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// responseOk emits the GVA success envelope (code=0) with data.
func responseOk(c *gin.Context, data any) {
	response.OkWithData(data, c)
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
