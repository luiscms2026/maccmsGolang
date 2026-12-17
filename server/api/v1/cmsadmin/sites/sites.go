package sites

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/siteimport"
	svcsites "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the site.* permission points (v11 routes.tsv
// 194-204). A role holding a point carries exactly these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows.
//
// The import preview route has its OWN action (/admin/sites/import/preview
// POST), distinct from /admin/sites/import POST: a role holding only the
// import point must not reach preview and vice versa (v11 mounts
// AdminPermission per concrete route).
var (
	siteListAction          = permissions.Action{Path: "/admin/sites", Method: http.MethodGet}
	siteDetailAction        = permissions.Action{Path: "/admin/sites/:id", Method: http.MethodGet}
	siteCreateAction        = permissions.Action{Path: "/admin/sites", Method: http.MethodPost}
	siteUpdateAction        = permissions.Action{Path: "/admin/sites/:id", Method: http.MethodPut}
	siteDeleteAction        = permissions.Action{Path: "/admin/sites/:id", Method: http.MethodDelete}
	siteStatusAction        = permissions.Action{Path: "/admin/sites/:id/status", Method: http.MethodPut}
	siteImportPreviewAction = permissions.Action{Path: "/admin/sites/import/preview", Method: http.MethodPost}
	siteImportAction        = permissions.Action{Path: "/admin/sites/import", Method: http.MethodPost}
	siteExportAction        = permissions.Action{Path: "/admin/sites/export", Method: http.MethodGet}
)

// siteKeys is the v11 SiteService::COLUMN_KEYS field whitelist. The two v11
// convenience keys (site_url/site_wapurl) are deliberately absent: the Go
// service slice does not model them (documented gap), so they 422 as unknown
// keys rather than silently dropping a domain binding.
var siteKeys = map[string]bool{
	"name": true, "keywords": true, "description": true,
	"template_dir": true, "mob_template_dir": true,
	"ads_dir": true, "map_dir": true, "html_dir": true,
	"status": true, "sort": true,
}

// SiteService is the minimal slice of svcsites.SiteService this adapter needs.
// A concrete *svcsites.SiteService satisfies it.
type SiteService interface {
	Create(ctx context.Context, in svcsites.SiteInput) (*svcsites.Site, error)
	Update(ctx context.Context, id int64, in svcsites.SiteInput) (*svcsites.Site, error)
	Delete(ctx context.Context, id int64) error
	UpdateStatus(ctx context.Context, id int64, status int) (*svcsites.Site, error)
	Get(ctx context.Context, id int64) (*svcsites.Site, error)
	List(ctx context.Context, page, perPage int) ([]svcsites.Site, int64, error)
}

// ImportExportService is the minimal slice of siteimport.SiteImportExportService
// this adapter needs. A concrete *siteimport.SiteImportExportService satisfies
// it.
type ImportExportService interface {
	Preview(ctx context.Context, content, mode string) (*siteimport.PreviewResult, error)
	Import(ctx context.Context, content, mode string) (*siteimport.ImportResult, error)
	Export(ctx context.Context) (string, error)
}

// SiteApi is the HTTP adapter for the /admin/sites route family.
type SiteApi struct {
	svc SiteService
	ie  ImportExportService
	// actor is the permission resolver for both the CRUD and import/export
	// routes (site.read / site.update / site.delete).
	actor ActorResolver
}

// NewSiteApi builds the adapter. svc/ie/actor are required: a nil actor forces
// default deny (403), and a nil svc/ie is a programming error surfaced as a
// panic on first use.
func NewSiteApi(svc SiteService, ie ImportExportService, actor ActorResolver) *SiteApi {
	return &SiteApi{svc: svc, ie: ie, actor: actor}
}

// InitSitesRouter mounts the /admin/sites route family (routes.tsv 194-204)
// onto the given router group. The caller owns the group prefix (/admin) and
// the JWT + permission middleware upstream.
func InitSitesRouter(group *gin.RouterGroup, api *SiteApi) {
	group.GET("sites", api.List)
	group.GET("sites/:id", api.Detail)
	group.POST("sites", api.Create)
	group.PUT("sites/:id", api.Update)
	group.DELETE("sites/:id", api.Delete)
	group.PUT("sites/:id/status", api.UpdateStatus)
	group.POST("sites/import/preview", api.ImportPreview)
	group.POST("sites/import", api.Import)
	group.GET("sites/export", api.Export)
}

// siteDTO is the wire shape of one site row (v11 SiteService::format without
// the bound-domain columns — those need a store listing the CRUD slice does
// not expose, documented as a gap in the package docs).
type siteDTO struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Keywords       string `json:"keywords"`
	Description    string `json:"description"`
	TemplateDir    string `json:"template_dir"`
	MobTemplateDir string `json:"mob_template_dir"`
	AdsDir         string `json:"ads_dir"`
	MapDir         string `json:"map_dir"`
	HTMLDir        string `json:"html_dir"`
	Status         int    `json:"status"`
	Sort           int    `json:"sort"`
}

func toSiteDTO(s *svcsites.Site) siteDTO {
	return siteDTO{
		ID:             s.ID,
		Name:           s.Name,
		Keywords:       s.Keywords,
		Description:    s.Description,
		TemplateDir:    s.TemplateDir,
		MobTemplateDir: s.MobTemplateDir,
		AdsDir:         s.AdsDir,
		MapDir:         s.MapDir,
		HTMLDir:        s.HTMLDir,
		Status:         int(s.Status),
		Sort:           int(s.Sort),
	}
}

// List handles GET /admin/sites: paginated (sort ASC, id ASC) with
// {items, pagination:{page, per_page, total, total_pages}}. Only page/per_page
// query keys are accepted. Coarse point: site.read.
func (a *SiteApi) List(c *gin.Context) {
	if _, ok := authorized(a.actor, c, siteListAction); !ok {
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
	out := make([]siteDTO, 0, len(items))
	for i := range items {
		out = append(out, toSiteDTO(&items[i]))
	}
	writePaginated(c, out, page, perPage, total)
}

// Detail handles GET /admin/sites/:id. Coarse point: site.read.
func (a *SiteApi) Detail(c *gin.Context) {
	if _, ok := authorized(a.actor, c, siteDetailAction); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	s, err := a.svc.Get(c.Request.Context(), id)
	if err != nil {
		a.writeSiteError(c, err)
		return
	}
	responseOk(c, toSiteDTO(s))
}

// Create handles POST /admin/sites. Coarse point: site.update. The body is
// whitelisted to the ten column keys; unknown keys, wrong JSON types and
// service-side validation all map to 422.
func (a *SiteApi) Create(c *gin.Context) {
	if _, ok := authorized(a.actor, c, siteCreateAction); !ok {
		return
	}
	in, ok := a.parseSite(c)
	if !ok {
		return
	}
	s, err := a.svc.Create(c.Request.Context(), in)
	if err != nil {
		a.writeSiteError(c, err)
		return
	}
	responseOk(c, toSiteDTO(s))
}

// Update handles PUT /admin/sites/:id (partial). Coarse point: site.update.
func (a *SiteApi) Update(c *gin.Context) {
	if _, ok := authorized(a.actor, c, siteUpdateAction); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	in, ok := a.parseSite(c)
	if !ok {
		return
	}
	s, err := a.svc.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeSiteError(c, err)
		return
	}
	responseOk(c, toSiteDTO(s))
}

// Delete handles DELETE /admin/sites/:id. The service removes the site row AND
// its bound site/mobile domain rows in one transaction (v11 issue #830).
// Coarse point: site.delete.
func (a *SiteApi) Delete(c *gin.Context) {
	if _, ok := authorized(a.actor, c, siteDeleteAction); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := a.svc.Delete(c.Request.Context(), id); err != nil {
		a.writeSiteError(c, err)
		return
	}
	responseOk(c, gin.H{})
}

// UpdateStatus handles PUT /admin/sites/:id/status. Coarse point: site.update.
// The body must be exactly {status: 0|1}.
func (a *SiteApi) UpdateStatus(c *gin.Context) {
	if _, ok := authorized(a.actor, c, siteStatusAction); !ok {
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
		writeInvalid(c)
		return
	}
	s, err := a.svc.UpdateStatus(c.Request.Context(), id, v)
	if err != nil {
		a.writeSiteError(c, err)
		return
	}
	responseOk(c, toSiteDTO(s))
}

// ImportPreview handles POST /admin/sites/import/preview: reads the uploaded
// .txt file and mode form field, then returns the read-only plan. Coarse
// point: site.update (its own /admin/sites/import/preview POST action).
func (a *SiteApi) ImportPreview(c *gin.Context) {
	if _, ok := authorized(a.actor, c, siteImportPreviewAction); !ok {
		return
	}
	content, mode, ok := a.readImport(c)
	if !ok {
		return
	}
	result, err := a.ie.Preview(c.Request.Context(), content, mode)
	if err != nil {
		a.writeImportError(c, err)
		return
	}
	responseOk(c, result)
}

// Import handles POST /admin/sites/import: reads the uploaded .txt file and
// mode form field, then applies the batch in one transaction. Coarse point:
// site.update.
func (a *SiteApi) Import(c *gin.Context) {
	if _, ok := authorized(a.actor, c, siteImportAction); !ok {
		return
	}
	content, mode, ok := a.readImport(c)
	if !ok {
		return
	}
	result, err := a.ie.Import(c.Request.Context(), content, mode)
	if err != nil {
		a.writeImportError(c, err)
		return
	}
	responseOk(c, result)
}

// Export handles GET /admin/sites/export: returns the whole `site` table as
// the v11 10-segment text attachment (application/octet-stream,
// mac_domains.txt). Coarse point: site.read.
func (a *SiteApi) Export(c *gin.Context) {
	if _, ok := authorized(a.actor, c, siteExportAction); !ok {
		return
	}
	content, err := a.ie.Export(c.Request.Context())
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, siteimport.ExportFilename))
	c.Data(http.StatusOK, siteimport.ExportContentType, []byte(content))
}

// parseSite validates the POST/PUT body against the site column whitelist and
// builds a svcsites.SiteInput. Unknown keys and wrong JSON types are 422;
// value-level validation is left to the service.
func (a *SiteApi) parseSite(c *gin.Context) (svcsites.SiteInput, bool) {
	var in svcsites.SiteInput
	body, ok := decodeJSONObject(c)
	if !ok {
		writeInvalid(c)
		return in, false
	}
	for k := range body {
		if !siteKeys[k] {
			writeInvalid(c)
			return in, false
		}
	}

	if in.Name, ok = optString(body["name"], present(body, "name")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.Keywords, ok = optString(body["keywords"], present(body, "keywords")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.Description, ok = optString(body["description"], present(body, "description")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.TemplateDir, ok = optString(body["template_dir"], present(body, "template_dir")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.MobTemplateDir, ok = optString(body["mob_template_dir"], present(body, "mob_template_dir")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.AdsDir, ok = optString(body["ads_dir"], present(body, "ads_dir")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.MapDir, ok = optString(body["map_dir"], present(body, "map_dir")); !ok {
		writeInvalid(c)
		return in, false
	}
	if in.HTMLDir, ok = optString(body["html_dir"], present(body, "html_dir")); !ok {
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

// readImport reads the multipart upload: the `file` field (required, .txt,
// ≤ MaxFileSize) and the `mode` form field. It mirrors v11
// Site::readImportFile + resolveImportMode: an ABSENT mode defaults to
// replace, but an explicit empty mode is not a valid mode and is left as ""
// so the service's assertValidMode rejects it (422). GetPostForm distinguishes
// the two (present-but-empty returns ok=true); the content is read once and
// the temp file is released immediately.
func (a *SiteApi) readImport(c *gin.Context) (content string, mode string, ok bool) {
	if v, present := c.GetPostForm("mode"); present {
		mode = v
	} else {
		mode = siteimport.ModeReplace
	}

	fileHeader, err := c.FormFile("file")
	if err != nil {
		writeInvalid(c)
		return "", "", false
	}
	if err := siteimport.CheckUploadFile(filepath.Ext(fileHeader.Filename), fileHeader.Size); err != nil {
		a.writeImportError(c, err)
		return "", "", false
	}
	f, err := fileHeader.Open()
	if err != nil {
		writeInvalid(c)
		return "", "", false
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		writeInvalid(c)
		return "", "", false
	}
	return string(b), mode, true
}

// writeSiteError maps the sites service sentinel errors to v11 machine codes
// and HTTP statuses (404 not_found / 422 validation_failed / 500
// internal_error).
func (a *SiteApi) writeSiteError(c *gin.Context, err error) {
	switch svcsites.Code(err) {
	case svcsites.CodeNotFound:
		writeError(c, http.StatusNotFound, "not_found", "站点不存在")
	case svcsites.CodeValidationFailed:
		writeError(c, http.StatusUnprocessableEntity, svcsites.CodeValidationFailed, "参数校验失败")
	default:
		writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeImportError maps the siteimport service sentinel errors (plus the
// reused sites.ErrDomainDuplicate) to v11 machine codes and HTTP statuses.
func (a *SiteApi) writeImportError(c *gin.Context, err error) {
	switch siteimport.Code(err) {
	case siteimport.CodeUploadExtForbidden:
		writeError(c, http.StatusUnprocessableEntity, siteimport.CodeUploadExtForbidden, "只允许上传 txt 文件")
	case siteimport.CodeUploadTooLarge:
		writeError(c, http.StatusUnprocessableEntity, siteimport.CodeUploadTooLarge, "文件大小超出限制")
	case siteimport.CodeSiteImportTooManyLines:
		writeError(c, http.StatusUnprocessableEntity, siteimport.CodeSiteImportTooManyLines, "导入行数超出限制")
	case svcsites.CodeDomainDuplicate:
		writeError(c, http.StatusUnprocessableEntity, svcsites.CodeDomainDuplicate, "域名已存在")
	case siteimport.CodeValidationFailed:
		writeError(c, http.StatusUnprocessableEntity, siteimport.CodeValidationFailed, "参数校验失败")
	default:
		writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}
