// Package annex is the HTTP adapter for the D16 附件台账 slice
// (16-jobs.md A 核心功能; reference/raw/routes.tsv 462-466). It maps the
// already-implemented annex service (server/service/jobs/annex) and the
// annex-tools service (server/service/jobs/annextool) to the /admin/annexes
// route family:
//
//	GET    /admin/annexes         Index       (annex.read)
//	GET    /admin/annexes/:id     Show        (annex.read)
//	DELETE /admin/annexes/:id     Destroy     (annex.manage|annex.delete)
//	POST   /admin/annexes/delete  BatchDelete (annex.manage|annex.delete)
//	GET    /admin/annexes/files   Files       (annex.read)
//
// 权限与副作用：权限点检查在一切 service 调用之前，拒绝的请求绝不触达存储、
// 绝不删除对象或台账行。默认拒绝：nil ActorResolver 拒绝一切请求。
//
// 错误映射（与 v11 ErrorCode 一一对应）：
//
//	annex_not_found → 404（show/destroy 目标不存在）
//	annex_in_use    → 422（带真实引用且未带 force）
//	validation_failed → 422（请求形状/筛选参数/浏览路径非法）
//
// 与 v11 的已知差异（跟随 service 切片，不在本包内补做）：
//   - batchDelete 采用 annextool.BatchDelete 的整批拒绝语义（S11603 验收
//     「未回收引用整批拒绝且不删」）：不带 force 且任一解析行带真实引用时，
//     整批 422 annex_in_use 且不删任何一行，而非 v11 的逐行跳过（部分删除）。
//   - show/index 的 created_at 为零值时输出空字符串（v11 输出 null）。
package annex

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobannex "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annextool"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// v11 routes.tsv 462-466 (app/admin/route/route.php:1379-1388). A role holding
// the annex.read point carries the three GET actions; annex.manage / annex.delete
// both carry the two destructive actions (either point authorizes them). The
// super-admin Wildcard authorizes all of them via Set.Allows.
var (
	annexActionIndex       = permissions.Action{Path: "/admin/annexes", Method: http.MethodGet}
	annexActionShow        = permissions.Action{Path: "/admin/annexes/:id", Method: http.MethodGet}
	annexActionDestroy     = permissions.Action{Path: "/admin/annexes/:id", Method: http.MethodDelete}
	annexActionBatchDelete = permissions.Action{Path: "/admin/annexes/delete", Method: http.MethodPost}
	annexActionFiles       = permissions.Action{Path: "/admin/annexes/files", Method: http.MethodGet}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9); perPageMax is the v11
// AdminAnnexListValidate per_page upper bound (100).
const (
	pageMax    = 1000000000
	perPageMax = 100
	// batchDeleteMax is v11 AnnexService::BATCH_DELETE_MAX — the combined
	// ids+paths count cap for POST /admin/annexes/delete.
	batchDeleteMax = 200
	// pathMaxBytes is v11 AnnexBrowseService::PATH_MAX_BYTES.
	pathMaxBytes = 512
)

// allowedMids is the v11 AdminAnnexListValidate mid whitelist (AnnexMid::values,
// excluding MidNone=0 which is the "unreferenced" sentinel, not a filterable
// source). It equals every non-zero Mid* constant of service/jobs/annex.
var allowedMids = map[int32]bool{
	jobannex.MidVod:                true,
	jobannex.MidArt:                true,
	jobannex.MidTopic:              true,
	jobannex.MidActor:              true,
	jobannex.MidRole:               true,
	jobannex.MidWebsite:            true,
	jobannex.MidManga:              true,
	jobannex.MidAdminLoginBg:       true,
	jobannex.MidUserPortrait:       true,
	jobannex.MidSiteLogo:           true,
	jobannex.MidSiteWapLogo:        true,
	jobannex.MidSiteBanner:         true,
	jobannex.MidSiteAppLaunchImage: true,
	jobannex.MidThemeDisplay:       true,
	jobannex.MidLegacyUpload:       true,
}

// batchDeleteIDRe mirrors v11 AdminAnnexBatchDeleteValidate::checkIds: a
// positive integer (optionally as a numeric string, 1-19 digits, no leading
// zero except "1".."9").
var batchDeleteIDRe = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Finder reads one annex row by id (show). A concrete *jobannex.Store
// (GormStore/MemoryStore) satisfies it; the service/jobs/annex Service does not
// expose FindByID.
type Finder interface {
	FindByID(ctx context.Context, id int64) (*jobannex.Record, error)
}

// Deleter deletes one annex row (destroy). A concrete *jobannex.Service
// satisfies it (its Delete performs the reference guard + object-then-row
// ordering).
type Deleter interface {
	Delete(ctx context.Context, id int64, force bool) error
}

// BatchDeleter batch-deletes by id/path (batchDelete). A concrete
// *annextool.AnnexToolService satisfies it.
type BatchDeleter interface {
	BatchDelete(ctx context.Context, ids []int64, paths []string, force bool) (annextool.BatchDeleteResult, error)
}

// Browser lists the object store one level at a time (files). A concrete
// *annextool.AnnexBrowseService satisfies it.
type Browser interface {
	List(ctx context.Context, path string) (annextool.BrowseResult, error)
}

// Compile-time proof that the production concrete types satisfy the narrow
// interfaces the adapter consumes, so the integrator's wiring cannot drift
// without a build failure.
var (
	_ Finder       = (*jobannex.GormStore)(nil)
	_ Deleter      = (*jobannex.Service)(nil)
	_ BatchDeleter = (*annextool.AnnexToolService)(nil)
	_ Browser      = (*annextool.AnnexBrowseService)(nil)
)

// AnnexApi is the HTTP adapter for the /admin/annexes route family.
type AnnexApi struct {
	finder  Finder
	deleter Deleter
	batch   BatchDeleter
	browser Browser
	lister  Lister
	actor   ActorResolver
}

// NewAnnexApi builds the adapter. finder/deleter/batch/browser/lister/actor are
// required; a nil actor denies every request (default deny), and a nil service
// is a programming error surfaced as 500 on first use.
func NewAnnexApi(finder Finder, deleter Deleter, batch BatchDeleter, browser Browser, lister Lister, actor ActorResolver) *AnnexApi {
	return &AnnexApi{finder: finder, deleter: deleter, batch: batch, browser: browser, lister: lister, actor: actor}
}

// InitAnnexRouter mounts the /admin/annexes route family (reference/raw/
// routes.tsv 462-466) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitAnnexRouter(group *gin.RouterGroup, api *AnnexApi) {
	group.GET("annexes", api.Index)
	group.GET("annexes/:id", api.Show)
	group.DELETE("annexes/:id", api.Destroy)
	group.POST("annexes/delete", api.BatchDelete)
	group.GET("annexes/files", api.Files)
}

// ---- wire views (v11 Annex::index/show/destroy/batchDelete/files shapes) ----

// annexView is one annex ledger row (v11 AnnexService::find). Unreferenced rows
// (mid==0 / rid==0) emit null; created_at is a v11 datetime string ("" when the
// row has no timestamp).
type annexView struct {
	ID           int64  `json:"id"`
	Disk         string `json:"disk"`
	Path         string `json:"path"`
	Hash         string `json:"hash"`
	Size         int64  `json:"size"`
	MIME         string `json:"mime"`
	Ext          string `json:"ext"`
	OriginalName string `json:"original_name"`
	MID          *int32 `json:"mid"`
	RID          *int64 `json:"rid"`
	CreatedAt    string `json:"created_at"`
}

func toAnnexView(r *jobannex.Record) annexView {
	v := annexView{
		ID:           r.ID,
		Disk:         r.Disk,
		Path:         r.Path,
		Hash:         r.Hash,
		Size:         r.Size,
		MIME:         r.MIME,
		Ext:          r.Ext,
		OriginalName: r.OriginalName,
	}
	if r.MID != jobannex.MidNone {
		mid := r.MID
		v.MID = &mid
	}
	if r.RID != 0 {
		rid := r.RID
		v.RID = &rid
	}
	if !r.CreatedAt.IsZero() {
		v.CreatedAt = r.CreatedAt.Format(createdLayout)
	}
	return v
}

type batchDeleteItemView struct {
	ID   int64  `json:"id"`
	Path string `json:"path"`
}

type batchDeleteInUseView struct {
	ID   int64  `json:"id"`
	Path string `json:"path"`
	MID  int32  `json:"mid"`
	RID  *int64 `json:"rid"`
}

type batchDeleteNotFoundView struct {
	IDs   []int64  `json:"ids"`
	Paths []string `json:"paths"`
}

type batchDeleteView struct {
	Deleted  []batchDeleteItemView   `json:"deleted"`
	InUse    []batchDeleteInUseView  `json:"in_use"`
	NotFound batchDeleteNotFoundView `json:"not_found"`
}

func toBatchDeleteView(r annextool.BatchDeleteResult) batchDeleteView {
	deleted := make([]batchDeleteItemView, 0, len(r.Deleted))
	for _, d := range r.Deleted {
		deleted = append(deleted, batchDeleteItemView{ID: d.ID, Path: d.Path})
	}
	inUse := make([]batchDeleteInUseView, 0, len(r.InUse))
	for _, u := range r.InUse {
		var rid *int64
		if u.RID != 0 {
			v := u.RID
			rid = &v
		}
		inUse = append(inUse, batchDeleteInUseView{ID: u.ID, Path: u.Path, MID: u.MID, RID: rid})
	}
	ids := make([]int64, 0, len(r.NotFound.IDs))
	ids = append(ids, r.NotFound.IDs...)
	paths := make([]string, 0, len(r.NotFound.Paths))
	paths = append(paths, r.NotFound.Paths...)
	return batchDeleteView{
		Deleted:  deleted,
		InUse:    inUse,
		NotFound: batchDeleteNotFoundView{IDs: ids, Paths: paths},
	}
}

type browseDirView struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type browseFileView struct {
	Name       string  `json:"name"`
	Path       string  `json:"path"`
	Size       int64   `json:"size"`
	ModifiedAt *string `json:"modified_at"`
	AnnexID    *int64  `json:"annex_id"`
}

type browseStatsView struct {
	DirCount  int   `json:"dir_count"`
	FileCount int   `json:"file_count"`
	TotalSize int64 `json:"total_size"`
}

type browseView struct {
	Path      string           `json:"path"`
	Parent    *string          `json:"parent"`
	Dirs      []browseDirView  `json:"dirs"`
	Files     []browseFileView `json:"files"`
	Stats     browseStatsView  `json:"stats"`
	Truncated bool             `json:"truncated"`
}

func toBrowseView(r annextool.BrowseResult) browseView {
	dirs := make([]browseDirView, 0, len(r.Dirs))
	for _, d := range r.Dirs {
		dirs = append(dirs, browseDirView{Name: d.Name, Path: d.Path})
	}
	files := make([]browseFileView, 0, len(r.Files))
	for _, f := range r.Files {
		fv := browseFileView{Name: f.Name, Path: f.Path, Size: f.Size, AnnexID: f.AnnexID}
		if f.ModifiedAt != nil {
			s := f.ModifiedAt.Format(time.RFC3339)
			fv.ModifiedAt = &s
		}
		files = append(files, fv)
	}
	return browseView{
		Path:      r.Path,
		Parent:    r.Parent,
		Dirs:      dirs,
		Files:     files,
		Stats:     browseStatsView{DirCount: r.Stats.DirCount, FileCount: r.Stats.FileCount, TotalSize: r.Stats.TotalSize},
		Truncated: r.Truncated,
	}
}

// ---- handlers ----

// Index handles GET /admin/annexes: paginated annex ledger list, filterable by
// mid/rid/ext/referenced/keyword/type. Coarse point: annex.read.
func (a *AnnexApi) Index(c *gin.Context) {
	if !a.authorized(c, annexActionIndex) {
		return
	}
	if a.lister == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	filter, page, perPage, ok := a.bindIndexQuery(c)
	if !ok {
		return
	}
	rows, total, err := a.lister.List(c.Request.Context(), filter, page, perPage)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items := make([]annexView, 0, len(rows))
	for i := range rows {
		items = append(items, toAnnexView(&rows[i]))
	}
	totalPages := 0
	if perPage > 0 {
		totalPages = (int(total) + perPage - 1) / perPage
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

// Show handles GET /admin/annexes/:id: single ledger row. A missing row is 404
// annex_not_found. Coarse point: annex.read.
func (a *AnnexApi) Show(c *gin.Context) {
	if !a.authorized(c, annexActionShow) {
		return
	}
	if a.finder == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	rec, err := a.finder.FindByID(c.Request.Context(), id)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if rec == nil {
		a.writeError(c, http.StatusNotFound, jobannex.CodeNotFound, "附件不存在")
		return
	}
	response.OkWithData(toAnnexView(rec), c)
}

// Destroy handles DELETE /admin/annexes/:id: delete the object and the ledger
// row. A row with a real reference is refused 422 annex_in_use unless ?force=1;
// force deletes the object first, then the row. Coarse point:
// annex.manage|annex.delete.
func (a *AnnexApi) Destroy(c *gin.Context) {
	if !a.authorized(c, annexActionDestroy) {
		return
	}
	if a.deleter == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	force, ok := a.bindForceQuery(c)
	if !ok {
		return
	}
	if err := a.deleter.Delete(c.Request.Context(), id, force); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"id": id}, c)
}

// BatchDelete handles POST /admin/annexes/delete: delete rows by id and/or
// path (whole-batch reference guard — see package doc). Coarse point:
// annex.manage|annex.delete.
func (a *AnnexApi) BatchDelete(c *gin.Context) {
	if !a.authorized(c, annexActionBatchDelete) {
		return
	}
	if a.batch == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	ids, paths, force, ok := a.bindBatchDeleteBody(c)
	if !ok {
		return
	}
	res, err := a.batch.BatchDelete(c.Request.Context(), ids, paths, force)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toBatchDeleteView(res), c)
}

// Files handles GET /admin/annexes/files: browse the attachment object store
// one level at a time (?path=..., default "" = the two roots). Only the `path`
// query key is allowed, and the path must be a valid upload-tree directory
// (upload/ or uploads/ prefix, trailing slash, no .././empty segments, no
// backslash/control chars) — an illegal path is 422 validation_failed.
// Coarse point: annex.read.
func (a *AnnexApi) Files(c *gin.Context) {
	if !a.authorized(c, annexActionFiles) {
		return
	}
	if a.browser == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	path, ok := a.bindFilesQuery(c)
	if !ok {
		return
	}
	res, err := a.browser.List(c.Request.Context(), path)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toBrowseView(res), c)
}

// ---- authorization ----

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the store and never deletes anything. It returns false after
// writing the failure response.
func (a *AnnexApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// ---- binding (v11 controller + validate-layer shape checks) ----

// bindIndexQuery parses and validates the GET /admin/annexes query (v11
// Annex::index array_diff_key + AdminAnnexListValidate). Allowed keys:
// mid/rid/ext/referenced/keyword/type/page/per_page. Returns the ListFilter and
// the resolved page/perPage (defaults 1/20). On failure it writes 422
// validation_failed and returns ok=false.
func (a *AnnexApi) bindIndexQuery(c *gin.Context) (ListFilter, int, int, bool) {
	var f ListFilter
	for key, vs := range c.Request.URL.Query() {
		switch key {
		case "mid", "rid", "ext", "referenced", "keyword", "type", "page", "per_page":
			if len(vs) > 1 {
				a.writeInvalid(c)
				return f, 0, 0, false
			}
		default:
			a.writeInvalid(c)
			return f, 0, 0, false
		}
	}

	if v, ok := c.GetQuery("mid"); ok {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || !allowedMids[int32(n)] {
			a.writeInvalid(c)
			return f, 0, 0, false
		}
		mid := int32(n)
		f.MID = &mid
	}
	if v, ok := c.GetQuery("rid"); ok {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			a.writeInvalid(c)
			return f, 0, 0, false
		}
		f.RID = &n
	}
	if v, ok := c.GetQuery("ext"); ok {
		if !utf8.ValidString(v) || utf8.RuneCountInString(v) > 8 {
			a.writeInvalid(c)
			return f, 0, 0, false
		}
		f.Ext = &v
	}
	if v, ok := c.GetQuery("referenced"); ok {
		if v != "0" && v != "1" {
			a.writeInvalid(c)
			return f, 0, 0, false
		}
		b := v == "1"
		f.Referenced = &b
	}
	if v, ok := c.GetQuery("keyword"); ok {
		if !utf8.ValidString(v) || utf8.RuneCountInString(v) < 1 || utf8.RuneCountInString(v) > 100 {
			a.writeInvalid(c)
			return f, 0, 0, false
		}
		f.Keyword = &v
	}
	if v, ok := c.GetQuery("type"); ok {
		if v != "image" && v != "media" && v != "file" {
			a.writeInvalid(c)
			return f, 0, 0, false
		}
		f.Type = &v
	}

	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeInvalid(c)
			return f, 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeInvalid(c)
			return f, 0, 0, false
		}
		perPage = n
	}
	return f, page, perPage, true
}

// bindForceQuery parses the DELETE /admin/annexes/:id query (v11
// Annex::destroy): only the `force` key is allowed and it must be "0" or "1".
func (a *AnnexApi) bindForceQuery(c *gin.Context) (bool, bool) {
	q := c.Request.URL.Query()
	for key, vs := range q {
		if key != "force" {
			a.writeInvalid(c)
			return false, false
		}
		if len(vs) > 1 {
			a.writeInvalid(c)
			return false, false
		}
	}
	vs, present := q["force"]
	if !present {
		return false, true
	}
	v := vs[0]
	if v != "0" && v != "1" {
		a.writeInvalid(c)
		return false, false
	}
	return v == "1", true
}

// bindFilesQuery parses the GET /admin/annexes/files query (v11
// Annex::files): only the `path` key is allowed. The path's semantic validity
// (upload-tree directory) is judged by the browse service.
func (a *AnnexApi) bindFilesQuery(c *gin.Context) (string, bool) {
	for key, vs := range c.Request.URL.Query() {
		if key != "path" {
			a.writeInvalid(c)
			return "", false
		}
		if len(vs) > 1 {
			a.writeInvalid(c)
			return "", false
		}
	}
	return c.Query("path"), true
}

// bindBatchDeleteBody parses and validates the POST /admin/annexes/delete body
// (v11 Annex::batchDelete + AdminAnnexBatchDeleteValidate): only ids/paths/force
// keys; ids is a list of positive integers; paths is a list of 1-512-byte
// strings; force is a boolean; the combined count is in [1, 200].
func (a *AnnexApi) bindBatchDeleteBody(c *gin.Context) ([]int64, []string, bool, bool) {
	body, ok := a.readBody(c)
	if !ok {
		return nil, nil, false, false
	}
	for k := range body {
		switch k {
		case "ids", "paths", "force":
		default:
			a.writeInvalid(c)
			return nil, nil, false, false
		}
	}

	var ids []int64
	if raw, ok := body["ids"]; ok && !isJSONNull(raw) {
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			a.writeInvalid(c)
			return nil, nil, false, false
		}
		ids = make([]int64, 0, len(list))
		for _, item := range list {
			n, ok := parseBatchID(item)
			if !ok {
				a.writeInvalid(c)
				return nil, nil, false, false
			}
			ids = append(ids, n)
		}
	}

	var paths []string
	if raw, ok := body["paths"]; ok && !isJSONNull(raw) {
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			a.writeInvalid(c)
			return nil, nil, false, false
		}
		paths = make([]string, 0, len(list))
		for _, item := range list {
			var s string
			if err := json.Unmarshal(item, &s); err != nil || s == "" || len(s) > pathMaxBytes {
				a.writeInvalid(c)
				return nil, nil, false, false
			}
			paths = append(paths, s)
		}
	}

	force := false
	if raw, ok := body["force"]; ok && !isJSONNull(raw) {
		if err := json.Unmarshal(raw, &force); err != nil {
			a.writeInvalid(c)
			return nil, nil, false, false
		}
	}

	if len(ids)+len(paths) < 1 || len(ids)+len(paths) > batchDeleteMax {
		a.writeInvalid(c)
		return nil, nil, false, false
	}
	return ids, paths, force, true
}

// readBody decodes the request body as a JSON object of raw fields. An empty or
// non-object body is 422 validation_failed.
func (a *AnnexApi) readBody(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeInvalid(c)
		return nil, false
	}
	if len(bytes.TrimSpace(data)) == 0 {
		a.writeInvalid(c)
		return nil, false
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(data, &body); err != nil {
		a.writeInvalid(c)
		return nil, false
	}
	return body, true
}

// pathID parses and validates the :id path parameter (positive int64). A
// non-numeric or non-positive id is 404 not_found (v11 route pattern \d+ → no
// route match).
func (a *AnnexApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "附件不存在")
		return 0, false
	}
	return n, true
}

// ---- response mapping ----

// writeServiceError maps the annex / annextool service sentinel errors to v11
// machine codes and HTTP statuses. Unknown errors map to 500.
func (a *AnnexApi) writeServiceError(c *gin.Context, err error) {
	switch {
	case jobannex.Code(err) == jobannex.CodeNotFound:
		a.writeError(c, http.StatusNotFound, jobannex.CodeNotFound, "附件不存在")
	case jobannex.Code(err) == jobannex.CodeInUse:
		a.writeError(c, http.StatusUnprocessableEntity, jobannex.CodeInUse, "附件正被引用，需 force=1 才能删除")
	case annextool.Code(err) == annextool.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeInvalid writes the 422 validation_failed envelope.
func (a *AnnexApi) writeInvalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors jobs/backup and
// jobs/upload).
func (a *AnnexApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// parseBatchID accepts one element of the `ids` array (v11
// AdminAnnexBatchDeleteValidate::checkIds): a positive integer, either as a
// JSON number or as a numeric string of 1-19 digits with no leading zero.
func parseBatchID(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return 0, false
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil || !batchDeleteIDRe.MatchString(s) {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil && n >= 1
	}
	n, err := strconv.ParseInt(string(trimmed), 10, 64)
	return n, err == nil && n >= 1
}
