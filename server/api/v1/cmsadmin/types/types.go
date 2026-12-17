// Package types is the HTTP adapter for the D03 后台分类管理 slice
// (v11 app/admin/controller/Type.php, reference/raw/routes.tsv 22-33). It maps
// the already-implemented service slices — taxonomy (create/update/delete/
// move-content), tree (admin tree + detail), typebatch (batch/status),
// typedupe (duplicates preview/clean), typeextend (effective extend) and i18n
// (translation grid + upsert) — onto the /admin/types route family:
//
//	GET    /admin/types                    List            type.read    — 树 + 每类内容计数
//	GET    /admin/types/duplicates         Duplicates      type.read    — 重复分类预览（只读）
//	POST   /admin/types/duplicates/clean   CleanDuplicates type.delete  — 重复分类清理
//	GET    /admin/types/:id                Show            type.read    — 详情 + 9 语言译文 + 父级候选
//	POST   /admin/types                    Create          type.create  — 创建
//	PUT    /admin/types/:id                Update          type.update  — 更新
//	DELETE /admin/types                    Delete          type.delete  — 批量删除
//	PATCH  /admin/types/batch              Batch           type.update  — 批量多字段
//	PATCH  /admin/types/status             Status          type.update  — 批量启停
//	POST   /admin/types/move               Move            type.update  — 转移内容
//	PUT    /admin/types/:id/i18n/:lang     I18n            type.update  — 写单语言译文
//	GET    /admin/types/:id/extend         Extend          type.read    — 生效 extend（三级回退）
//
// The type.read/create/update/delete permission points are enforced here
// BEFORE any service call, mirroring v11 AdminPermission: the adapter resolves
// the actor's Casbin permission set (service/cmsadmin/permissions.Set) and
// requires the specific (path, method) action for the endpoint. A nil actor
// denies everything (403 forbidden); a failed Resolve maps to 401 unauthorized;
// a resolved set missing the action maps to 403 forbidden. The service slices
// carry no authorization boundary, so this adapter is the single gate.
//
// Response envelope is the admin-side GVA envelope (code/data/msg): success via
// response.OkWithData (code=0), failure via writeError (code=7) with the v11
// machine code kept in data.error and the correct HTTP status (401/403/404/422),
// so machine code and human-readable text stay separate. The v11 frontend-native
// status/error/message/trace_id envelope is applied by the integration wiring,
// not here (raw/gva.md 信封口径).
//
// Service-slice scope honesty: the Go service slices persist a subset of the v11
// type row. taxonomy.Create/Update persist only name/en/mid/pid; the remaining
// writable fields (sort/status/tpl*/seo_*/union_ids/extend/logo/pic/jump_url)
// are validated here for 422 fidelity but NOT persisted (they belong to the
// GORM adapter + fuller service slices, 待联调). The i18n slice persists only
// `name` (its declared scope); the type_i18n seo_key/seo_des/seo_title/extend
// columns are validated but not persisted (待联调). These gaps are surfaced in
// the package doc and report, never claimed as working.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitTypesRouter exposes the route group for
// mounting and tests.
package types

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tree"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typebatch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typeextend"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the type.* permission points (routes.tsv 22-33:
// type.read / type.create / type.update / type.delete). A role holding a point
// carries exactly these (path, method) policies; the super-admin Wildcard
// authorizes all of them via Set.Allows. The integrator registers these same
// (path, method) pairs when seeding the type.* points.
var (
	typeListAction       = permissions.Action{Path: "/admin/types", Method: http.MethodGet}
	typeShowAction       = permissions.Action{Path: "/admin/types/:id", Method: http.MethodGet}
	typeExtendAction     = permissions.Action{Path: "/admin/types/:id/extend", Method: http.MethodGet}
	typeDuplicatesAction = permissions.Action{Path: "/admin/types/duplicates", Method: http.MethodGet}
	typeCreateAction     = permissions.Action{Path: "/admin/types", Method: http.MethodPost}
	typeUpdateAction     = permissions.Action{Path: "/admin/types/:id", Method: http.MethodPut}
	typeBatchAction      = permissions.Action{Path: "/admin/types/batch", Method: http.MethodPatch}
	typeStatusAction     = permissions.Action{Path: "/admin/types/status", Method: http.MethodPatch}
	typeMoveAction       = permissions.Action{Path: "/admin/types/move", Method: http.MethodPost}
	typeI18nAction       = permissions.Action{Path: "/admin/types/:id/i18n/:lang", Method: http.MethodPut}
	typeDeleteAction     = permissions.Action{Path: "/admin/types", Method: http.MethodDelete}
	typeCleanAction      = permissions.Action{Path: "/admin/types/duplicates/clean", Method: http.MethodPost}
)

// validate bounds mirroring the v11 validators (TypeValidate / TypeUpdateValidate
// / TypeBatchItemValidate / TypeDeleteValidate / TypeMoveValidate /
// TypeStatusValidate / TypeI18nValidate / TypeDuplicateCleanValidate).
const (
	nameMax   = 60
	enMax     = 60
	tplMax    = 30
	seoMax    = 255
	logoMax   = 255
	picMax    = 1024
	jumpMax   = 255
	smallMax  = 65535 // type.id / sort / pid / union_ids / ids / target upper bound
	statusMax = 1
)

// allowedMidValue reports whether the raw integer mid is in the v11 allowed set
// (1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga). It takes the raw
// int64 so that out-of-range values (e.g. 257, which would wrap to 1 under int8
// narrowing) are rejected before any conversion.
func allowedMidValue(v int64) bool {
	switch v {
	case 1, 2, 3, 8, 9, 11, 12:
		return true
	}
	return false
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// TaxonomyService is the minimal slice of taxonomy.Service this adapter needs
// (create/update/delete/move-content).
type TaxonomyService interface {
	Create(ctx context.Context, in taxonomy.TypeCreateInput) (*taxonomy.Type, error)
	Update(ctx context.Context, id int32, in taxonomy.TypeUpdateInput) (*taxonomy.Type, error)
	Delete(ctx context.Context, ids []int32) error
	MoveContent(ctx context.Context, ids []int32, target int32) (int64, error)
}

// TreeService is the minimal slice of tree.Service this adapter needs (admin
// tree + single-category detail).
type TreeService interface {
	Tree(ctx context.Context, mid *int8) ([]tree.TypeNode, error)
	Detail(ctx context.Context, id int32) (*tree.TypeDetail, error)
}

// BatchService is the minimal slice of typebatch.Service this adapter needs
// (batchUpdate + batchStatus).
type BatchService interface {
	BatchUpdate(ctx context.Context, items []typebatch.BatchUpdateItem) (int, error)
	BatchStatus(ctx context.Context, ids []int32, status int8) (int, error)
}

// DupeService is the minimal slice of typedupe.Service this adapter needs
// (preview + clean).
type DupeService interface {
	Preview(ctx context.Context) ([]typedupe.PreviewGroup, error)
	Clean(ctx context.Context, actions []typedupe.CleanAction, adminID int32) (typedupe.CleanResult, error)
}

// ExtendService is the minimal slice of typeextend.Service this adapter needs.
type ExtendService interface {
	EffectiveExtend(ctx context.Context, id int32, lang, defaultLang string) (*typeextend.Result, error)
}

// I18nService is the minimal slice of i18n.Service this adapter needs (admin
// translation grid + name upsert).
type I18nService interface {
	AdminTranslations(ctx context.Context, kind i18n.Kind, id int32, defaultLang string) ([]i18n.AdminLang, error)
	Upsert(ctx context.Context, kind i18n.Kind, id int32, lang, defaultLang, name string) (*i18n.Translation, error)
}

// TypesApi is the HTTP adapter for the /admin/types route family.
type TypesApi struct {
	taxonomy    TaxonomyService
	tree        TreeService
	batch       BatchService
	dupe        DupeService
	extend      ExtendService
	i18n        I18nService
	actor       ActorResolver
	defaultLang string
}

// Option configures a TypesApi.
type Option func(*TypesApi)

// WithDefaultLang overrides the default language (v11 lang.default). It defaults
// to i18n.LangDefault ("zh-Hans"); production wiring supplies the value read
// from the D01 config service.
func WithDefaultLang(lang string) Option {
	return func(a *TypesApi) { a.defaultLang = lang }
}

// NewTypesApi builds the adapter. actor may be nil to force default deny (403);
// nil services are programming errors (the adapter is never usable without
// them) and will panic on first use.
func NewTypesApi(
	tax TaxonomyService,
	tr TreeService,
	batch BatchService,
	dupe DupeService,
	ext ExtendService,
	i18nSvc I18nService,
	actor ActorResolver,
	opts ...Option,
) *TypesApi {
	a := &TypesApi{
		taxonomy:    tax,
		tree:        tr,
		batch:       batch,
		dupe:        dupe,
		extend:      ext,
		i18n:        i18nSvc,
		actor:       actor,
		defaultLang: i18n.LangDefault,
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// InitTypesRouter mounts the /admin/types route family (reference/raw/
// routes.tsv 22-33) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitTypesRouter(group *gin.RouterGroup, api *TypesApi) {
	group.GET("types", api.List)
	group.GET("types/duplicates", api.Duplicates)
	group.POST("types/duplicates/clean", api.CleanDuplicates)
	group.GET("types/:id", api.Show)
	group.GET("types/:id/extend", api.Extend)
	group.POST("types", api.Create)
	group.PUT("types/:id", api.Update)
	group.PUT("types/:id/i18n/:lang", api.I18n)
	group.DELETE("types", api.Delete)
	group.PATCH("types/batch", api.Batch)
	group.PATCH("types/status", api.Status)
	group.POST("types/move", api.Move)
}

// ——— wire views (snake_case JSON matching v11 formatDetail / tree / detail) ———

// typeView is the wire shape of a `type` row's base fields (v11
// TypeService::formatDetail). union_ids renders as [] (never null) and extend
// as {} (never null), matching formatDetail's empty-object/empty-array
// normalization.
type typeView struct {
	ID        int32          `json:"id"`
	Name      string         `json:"name"`
	En        string         `json:"en"`
	Sort      int16          `json:"sort"`
	Mid       int8           `json:"mid"`
	Pid       int32          `json:"pid"`
	Status    int8           `json:"status"`
	Tpl       string         `json:"tpl"`
	TplList   string         `json:"tpl_list"`
	TplDetail string         `json:"tpl_detail"`
	TplPlay   string         `json:"tpl_play"`
	TplDown   string         `json:"tpl_down"`
	SEOKey    string         `json:"seo_key"`
	SEODes    string         `json:"seo_des"`
	SEOTitle  string         `json:"seo_title"`
	UnionIDs  []int32        `json:"union_ids"`
	Extend    map[string]any `json:"extend"`
	Logo      string         `json:"logo"`
	Pic       string         `json:"pic"`
	JumpURL   string         `json:"jump_url"`
}

// toTypeView projects a tree.Type into the wire view.
func toTypeView(t tree.Type) typeView {
	union := t.UnionIDs
	if union == nil {
		union = []int32{}
	}
	extend := t.Extend
	if extend == nil {
		extend = map[string]any{}
	}
	return typeView{
		ID:        t.ID,
		Name:      t.Name,
		En:        t.En,
		Sort:      t.Sort,
		Mid:       t.Mid,
		Pid:       t.Pid,
		Status:    t.Status,
		Tpl:       t.Tpl,
		TplList:   t.TplList,
		TplDetail: t.TplDetail,
		TplPlay:   t.TplPlay,
		TplDown:   t.TplDown,
		SEOKey:    t.SEOKey,
		SEODes:    t.SEODes,
		SEOTitle:  t.SEOTitle,
		UnionIDs:  union,
		Extend:    extend,
		Logo:      t.Logo,
		Pic:       t.Pic,
		JumpURL:   t.JumpURL,
	}
}

// childTypeView is a tree child node: base fields + cc only (v11 tree children
// carry no `children` key).
type childTypeView struct {
	typeView
	Cc int64 `json:"cc"`
}

// treeNodeView is a tree top-level node: base fields + cc + children.
type treeNodeView struct {
	typeView
	Cc       int64           `json:"cc"`
	Children []childTypeView `json:"children"`
}

// toTreeView projects a tree.TypeNode (two-level tree) into the wire view.
func toTreeView(n tree.TypeNode) treeNodeView {
	children := make([]childTypeView, 0, len(n.Children))
	for _, c := range n.Children {
		children = append(children, childTypeView{typeView: toTypeView(c.Type), Cc: c.Cc})
	}
	return treeNodeView{typeView: toTypeView(n.Type), Cc: n.Cc, Children: children}
}

// typeSummaryView is the create/update wire shape: the fields the taxonomy
// service slice actually persists (name/en/mid/pid). It is deliberately smaller
// than formatDetail because the taxonomy slice does not persist the remaining
// writable fields (待联调); returning zero-filled placeholders would imply they
// were written.
type typeSummaryView struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
	En   string `json:"en"`
	Mid  int8   `json:"mid"`
	Pid  int32  `json:"pid"`
}

// toSummaryView projects a taxonomy.Type into the create/update wire view.
func toSummaryView(t *taxonomy.Type) typeSummaryView {
	if t == nil {
		return typeSummaryView{}
	}
	return typeSummaryView{ID: t.ID, Name: t.Name, En: t.En, Mid: t.Mid, Pid: t.Pid}
}

// i18nLangView is one language cell of the admin i18n grid (v11 detail's
// per-language array). seo_key/seo_des/seo_title/extend are always empty here
// because the i18n slice persists only `name` (its declared scope); the columns
// themselves belong to the GORM adapter, 待联调.
type i18nLangView struct {
	Name       string         `json:"name"`
	SEOKey     string         `json:"seo_key"`
	SEODes     string         `json:"seo_des"`
	SEOTitle   string         `json:"seo_title"`
	Extend     map[string]any `json:"extend"`
	Status     int8           `json:"status"`
	Source     string         `json:"source"`
	Translated bool           `json:"translated"`
}

// parentOptionView is one same-mid top-level parent candidate (v11 detail's
// parent_options row: id/name/en).
type parentOptionView struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
	En   string `json:"en"`
}

// showView is the Show (GET /admin/types/:id) wire shape: base fields + the
// 9-language i18n grid + parent_options.
type showView struct {
	typeView
	I18n          map[string]i18nLangView `json:"i18n"`
	ParentOptions []parentOptionView      `json:"parent_options"`
}

// i18nView is the I18n (PUT /admin/types/:id/i18n/:lang) wire shape (v11
// upsertI18nFields return). seo_key/seo_des/seo_title/extend are empty because
// the i18n slice persists only `name` (待联调).
type i18nView struct {
	Lang     string         `json:"lang"`
	Name     string         `json:"name"`
	SEOKey   string         `json:"seo_key"`
	SEODes   string         `json:"seo_des"`
	SEOTitle string         `json:"seo_title"`
	Extend   map[string]any `json:"extend"`
	Status   int8           `json:"status"`
	Source   string         `json:"source"`
}

// extendView is the Extend (GET /admin/types/:id/extend) wire shape (v11
// effectiveExtend: {mid, extend, fallback?}).
type extendView struct {
	Mid      int8           `json:"mid"`
	Extend   map[string]any `json:"extend"`
	Fallback *bool          `json:"fallback,omitempty"`
}

// previewGroupView is one duplicate group in the Duplicates response (v11
// TypeDuplicateService::preview).
type previewGroupView struct {
	Name            string            `json:"name"`
	Pid             int32             `json:"pid"`
	Mid             int8              `json:"mid"`
	RecommendedKeep int32             `json:"recommended_keep"`
	Items           []previewItemView `json:"items"`
}

// previewItemView is one duplicate row summary in a preview group.
type previewItemView struct {
	ID           int32  `json:"id"`
	En           string `json:"en"`
	Sort         int32  `json:"sort"`
	ContentCount int    `json:"content_count"`
	ChildCount   int    `json:"child_count"`
	Maintained   bool   `json:"maintained"`
}

// ——— handlers ———

// List handles GET /admin/types: the admin category tree with per-category
// content counts (cc). Coarse point: type.read. The optional `mid` query filters
// top-level nodes to one module (v11 Type::index); a mid outside the allowed
// set is 422 validation_failed (via tree.Tree).
func (a *TypesApi) List(c *gin.Context) {
	if _, ok := a.authorized(c, typeListAction); !ok {
		return
	}
	var mid *int8
	if v, present := c.GetQuery("mid"); present && v != "" {
		n, err := strconv.ParseInt(v, 10, 8)
		if err != nil {
			a.invalid(c)
			return
		}
		m := int8(n)
		mid = &m
	}
	nodes, err := a.tree.Tree(c.Request.Context(), mid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]treeNodeView, 0, len(nodes))
	for _, n := range nodes {
		items = append(items, toTreeView(n))
	}
	response.OkWithData(gin.H{"items": items}, c)
}

// Show handles GET /admin/types/:id: the single-category detail with the
// 9-language i18n grid and same-mid parent candidates. Coarse point: type.read.
// A missing id returns 404 not_found.
func (a *TypesApi) Show(c *gin.Context) {
	if _, ok := a.authorized(c, typeShowAction); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	detail, err := a.tree.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	grid, err := a.i18n.AdminTranslations(c.Request.Context(), i18n.KindType, id, a.defaultLang)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	i18nMap := make(map[string]i18nLangView, len(grid))
	for _, cell := range grid {
		i18nMap[cell.Lang] = i18nLangView{
			Name:       cell.Name,
			Extend:     map[string]any{},
			Status:     cell.Status,
			Source:     cell.Source,
			Translated: cell.Translated,
		}
	}
	options := make([]parentOptionView, 0, len(detail.ParentOptions))
	for _, p := range detail.ParentOptions {
		options = append(options, parentOptionView{ID: p.ID, Name: p.Name, En: p.En})
	}

	response.OkWithData(showView{
		typeView:      toTypeView(detail.Type),
		I18n:          i18nMap,
		ParentOptions: options,
	}, c)
}

// Extend handles GET /admin/types/:id/extend: the effective extend (three-level
// fallback child → parent → options dictionary). Coarse point: type.read. Only
// the `lang` query key is accepted (v11 Type::extend's array_diff_key gate).
func (a *TypesApi) Extend(c *gin.Context) {
	if _, ok := a.authorized(c, typeExtendAction); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	q := c.Request.URL.Query()
	for k := range q {
		if k != "lang" {
			a.invalid(c)
			return
		}
	}
	lang := ""
	if v, present := q["lang"]; present {
		lang = v[0]
	}
	res, err := a.extend.EffectiveExtend(c.Request.Context(), id, lang, a.defaultLang)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	extend := res.Extend
	if extend == nil {
		extend = map[string]any{}
	}
	response.OkWithData(extendView{Mid: res.Mid, Extend: extend, Fallback: res.Fallback}, c)
}

// Create handles POST /admin/types. Coarse point: type.create. The body is
// validated against v11 TypeValidate (name required ≤60, mid required in the
// allowed set, en optional a-z0-9-, plus the optional writable fields), then the
// name/en/mid/pid fields are handed to taxonomy.Create (the slice's persisted
// scope). A duplicate en → 422 type_en_duplicate, an illegal parent → 422
// type_parent_invalid, otherwise 422 validation_failed.
func (a *TypesApi) Create(c *gin.Context) {
	if _, ok := a.authorized(c, typeCreateAction); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	name, en, mid, pid, ok := a.parseTypeFields(c, body, false)
	if !ok {
		return
	}
	created, err := a.taxonomy.Create(c.Request.Context(), taxonomy.TypeCreateInput{
		Name: name,
		En:   en,
		Mid:  mid,
		Pid:  pid,
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toSummaryView(created), c)
}

// Update handles PUT /admin/types/:id (full-replace, v11 Type::update). Coarse
// point: type.update. pid is required here (v11 TypeUpdateValidate), unlike
// Create. A missing id → 404 not_found, duplicate en → 422 type_en_duplicate,
// illegal parent/mid change → 422 type_parent_invalid.
func (a *TypesApi) Update(c *gin.Context) {
	if _, ok := a.authorized(c, typeUpdateAction); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	name, en, mid, pid, ok := a.parseTypeFields(c, body, true)
	if !ok {
		return
	}
	updated, err := a.taxonomy.Update(c.Request.Context(), id, taxonomy.TypeUpdateInput{
		Name: name,
		En:   en,
		Mid:  mid,
		Pid:  pid,
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toSummaryView(updated), c)
}

// Delete handles DELETE /admin/types (batch by ids, v11 Type::destroy). Coarse
// point: type.delete. The body must be exactly {"ids":[...]} (1..65535 positive
// integers, unknown key / bad shape 422). A missing id → 404 not_found; a type
// with content → 422 type_has_content; surviving children are promoted to
// top-level by the service.
func (a *TypesApi) Delete(c *gin.Context) {
	if _, ok := a.authorized(c, typeDeleteAction); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	ids, ok := a.parseIDs(c, body)
	if !ok {
		return
	}
	if err := a.taxonomy.Delete(c.Request.Context(), ids); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// Batch handles PATCH /admin/types/batch (v11 Type::batch): per-item field
// updates in one all-or-nothing batch. Coarse point: type.update. One illegal
// item (missing id → 404 not_found, duplicate en → 422 type_en_duplicate,
// invalid shape → 422 validation_failed) rolls back the whole batch with no
// partial writes.
func (a *TypesApi) Batch(c *gin.Context) {
	if _, ok := a.authorized(c, typeBatchAction); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	items, ok := a.parseBatchItems(c, body)
	if !ok {
		return
	}
	updated, err := a.batch.BatchUpdate(c.Request.Context(), items)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": updated}, c)
}

// Status handles PATCH /admin/types/status (v11 Type::status): set status on
// every id atomically. Coarse point: type.update. status must be 0 or 1; a
// missing id → 404 not_found.
func (a *TypesApi) Status(c *gin.Context) {
	if _, ok := a.authorized(c, typeStatusAction); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	ids, status, ok := a.parseStatusBody(c, body)
	if !ok {
		return
	}
	updated, err := a.batch.BatchStatus(c.Request.Context(), ids, status)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": updated}, c)
}

// Move handles POST /admin/types/move (v11 Type::move): transfer content of the
// source categories to the target category. Coarse point: type.update. Source
// and target mid must match; replay is idempotent (moved=0 on the second call).
func (a *TypesApi) Move(c *gin.Context) {
	if _, ok := a.authorized(c, typeMoveAction); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	ids, target, ok := a.parseMoveBody(c, body)
	if !ok {
		return
	}
	moved, err := a.taxonomy.MoveContent(c.Request.Context(), ids, target)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"moved": moved}, c)
}

// I18n handles PUT /admin/types/:id/i18n/:lang (v11 Type::i18n): write the
// single-language translation name. Coarse point: type.update. lang is
// validated by the i18n service against the 9-language ceiling; writing the
// default language is rejected with 422 validation_failed (a deliberate
// divergence from v11's ignored default-language row, see the i18n package
// doc). seo_key/seo_des/seo_title/extend are validated but not persisted (the
// i18n slice persists only name, 待联调).
func (a *TypesApi) I18n(c *gin.Context) {
	if _, ok := a.authorized(c, typeI18nAction); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	lang := c.Param("lang")
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	name, ok := a.parseI18nBody(c, body)
	if !ok {
		return
	}
	stored, err := a.i18n.Upsert(c.Request.Context(), i18n.KindType, id, lang, a.defaultLang, name)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(i18nView{
		Lang:   stored.Lang,
		Name:   stored.Name,
		Extend: map[string]any{},
		Status: stored.Status,
		Source: stored.Source,
	}, c)
}

// Duplicates handles GET /admin/types/duplicates (v11 Type::duplicates): the
// read-only preview of duplicate categories grouped by (name, pid, mid) with a
// recommended keep row. Coarse point: type.read.
func (a *TypesApi) Duplicates(c *gin.Context) {
	if _, ok := a.authorized(c, typeDuplicatesAction); !ok {
		return
	}
	groups, err := a.dupe.Preview(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]previewGroupView, 0, len(groups))
	for _, g := range groups {
		items := make([]previewItemView, 0, len(g.Items))
		for _, it := range g.Items {
			items = append(items, previewItemView{
				ID:           it.ID,
				En:           it.En,
				Sort:         it.Sort,
				ContentCount: it.ContentCount,
				ChildCount:   it.ChildCount,
				Maintained:   it.Maintained,
			})
		}
		out = append(out, previewGroupView{
			Name:            g.Name,
			Pid:             g.Pid,
			Mid:             g.Mid,
			RecommendedKeep: g.RecommendedKeep,
			Items:           items,
		})
	}
	response.OkWithData(gin.H{"groups": out}, c)
}

// CleanDuplicates handles POST /admin/types/duplicates/clean (v11
// Type::cleanDuplicates): the transactional duplicate-category clean, writing a
// type_clean_backup row. Coarse point: type.delete. The resolved admin id is
// recorded on the backup.
func (a *TypesApi) CleanDuplicates(c *gin.Context) {
	adminID, ok := a.authorized(c, typeCleanAction)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	actions, ok := a.parseCleanActions(c, body)
	if !ok {
		return
	}
	result, err := a.dupe.Clean(c.Request.Context(), actions, int32(adminID))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(result, c)
}

// ——— permission gate ———

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the admin
// id, or writes the failure response (401 unauthorized / 403 forbidden) and
// returns ok=false. It runs before any validation and before any service call.
func (a *TypesApi) authorized(c *gin.Context, action permissions.Action) (uint, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	return id, true
}

// ——— error mapping ———

// codeOf returns the v11 machine code for err across the six service packages,
// or "" when err is none of them (an internal/capability-gap error).
func codeOf(err error) string {
	if c := taxonomy.Code(err); c != "" {
		return c
	}
	if c := tree.Code(err); c != "" {
		return c
	}
	if c := typebatch.Code(err); c != "" {
		return c
	}
	if c := typedupe.Code(err); c != "" {
		return c
	}
	if c := typeextend.Code(err); c != "" {
		return c
	}
	if c := i18n.Code(err); c != "" {
		return c
	}
	return ""
}

// writeServiceError maps the service sentinel errors to v11 machine codes and
// HTTP statuses: not_found → 404; validation_failed / type_en_duplicate /
// type_parent_invalid / type_has_content → 422; anything else (including the
// Err*Unsupported capability gaps) → 500 internal_error.
func (a *TypesApi) writeServiceError(c *gin.Context, err error) {
	switch codeOf(err) {
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "type_en_duplicate":
		a.writeError(c, http.StatusUnprocessableEntity, "type_en_duplicate", "分类英文别名已存在")
	case "type_parent_invalid":
		a.writeError(c, http.StatusUnprocessableEntity, "type_parent_invalid", "父分类不合法")
	case "type_has_content":
		a.writeError(c, http.StatusUnprocessableEntity, "type_has_content", "分类下仍有内容")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *TypesApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors cmsadmin.ConfigApi
// / cmsadmin/cards / cmsadmin/mall).
func (a *TypesApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// ——— request parsing ———

// decodeObject reads the JSON request body into a map with json.Number
// preservation (so integer ids/sort/pid keep exactness). A malformed body or a
// non-object body yields 422 validation_failed.
func (a *TypesApi) decodeObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		a.invalid(c)
		return nil, false
	}
	if raw == nil {
		raw = map[string]any{}
	}
	return raw, true
}

// idParam parses the :id path parameter as a positive int32. v11 constrains :id
// to `\d+`, so a non-numeric / empty / zero id never matches and surfaces as 404
// not_found (matching the mall adapter's idParam).
func (a *TypesApi) idParam(c *gin.Context) (int32, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return int32(n), true
}

// parseTypeFields validates the create/update body against v11 TypeValidate /
// TypeUpdateValidate and returns the name/en/mid/pid the taxonomy slice
// persists. requirePid mirrors TypeUpdateValidate's mandatory pid. It enforces
// the unknown-key whitelist and the field constraints of the remaining
// (validated-but-not-persisted) writable fields for 422 fidelity. On failure it
// writes the 422 response and returns ok=false.
func (a *TypesApi) parseTypeFields(c *gin.Context, body map[string]any, requirePid bool) (name, en string, mid int8, pid int32, ok bool) {
	allowed := map[string]bool{
		"name": true, "en": true, "sort": true, "mid": true, "pid": true,
		"status": true, "tpl": true, "tpl_list": true, "tpl_detail": true,
		"tpl_play": true, "tpl_down": true, "seo_key": true, "seo_des": true,
		"seo_title": true, "union_ids": true, "extend": true, "logo": true,
		"pic": true, "jump_url": true,
	}
	for k := range body {
		if !allowed[k] {
			a.invalid(c)
			return "", "", 0, 0, false
		}
	}

	// name: required, non-empty, ≤60 runes (v11 `require|string|max:60`).
	raw, present := body["name"]
	if !present {
		a.invalid(c)
		return "", "", 0, 0, false
	}
	name, ok = stringField(raw)
	if !ok || name == "" || utf8.RuneCountInString(name) > nameMax {
		a.invalid(c)
		return "", "", 0, 0, false
	}

	// mid: required strict uint in the allowed set (v11 `require|strict_uint|in:...`).
	raw, present = body["mid"]
	if !present {
		a.invalid(c)
		return "", "", 0, 0, false
	}
	midVal, ok := uintInRange(raw, 0, smallMax)
	if !ok {
		a.invalid(c)
		return "", "", 0, 0, false
	}
	// Reject before narrowing to int8: the allowed set is entirely < 128, so a
	// value like 257 would otherwise wrap to 1 (int8 truncation) and slip
	// through the set lookup, accepting an out-of-range mid as a valid module
	// (v11 TypeValidate's `in:1,2,3,8,9,11,12` rejects 257 outright).
	if !allowedMidValue(midVal) {
		a.invalid(c)
		return "", "", 0, 0, false
	}
	mid = int8(midVal)

	// pid: required (update) or optional (create), strict uint 0..65535.
	if requirePid {
		raw, present = body["pid"]
		if !present {
			a.invalid(c)
			return "", "", 0, 0, false
		}
		pidVal, ok := uintInRange(raw, 0, smallMax)
		if !ok {
			a.invalid(c)
			return "", "", 0, 0, false
		}
		pid = int32(pidVal)
	} else if raw, present = body["pid"]; present {
		pidVal, ok := uintInRange(raw, 0, smallMax)
		if !ok {
			a.invalid(c)
			return "", "", 0, 0, false
		}
		pid = int32(pidVal)
	}

	// en: optional string ≤60, chars a-z0-9- (v11 regex /^[a-zA-Z0-9-]*$/).
	if raw, present = body["en"]; present {
		en, ok = stringField(raw)
		if !ok || utf8.RuneCountInString(en) > enMax || !enCharset(en) {
			a.invalid(c)
			return "", "", 0, 0, false
		}
	}

	// Remaining optional fields (validated for 422 fidelity; not persisted by
	// the taxonomy slice — see the package doc).
	if !a.validateOptionalTypeFields(c, body) {
		return "", "", 0, 0, false
	}

	return name, en, mid, pid, true
}

// validateOptionalTypeFields checks the validated-but-not-persisted writable
// fields (sort/status/tpl*/seo_*/union_ids/extend/logo/pic/jump_url) against
// their v11 constraints.
func (a *TypesApi) validateOptionalTypeFields(c *gin.Context, body map[string]any) bool {
	if raw, present := body["sort"]; present {
		if _, ok := uintInRange(raw, 0, smallMax); !ok {
			a.invalid(c)
			return false
		}
	}
	if raw, present := body["status"]; present {
		if _, ok := uintInRange(raw, 0, statusMax); !ok {
			a.invalid(c)
			return false
		}
	}
	for _, f := range []string{"tpl", "tpl_list", "tpl_detail", "tpl_play", "tpl_down"} {
		if raw, present := body[f]; present {
			s, ok := stringField(raw)
			if !ok || utf8.RuneCountInString(s) > tplMax {
				a.invalid(c)
				return false
			}
		}
	}
	for _, f := range []string{"seo_key", "seo_des", "seo_title"} {
		if raw, present := body[f]; present {
			s, ok := stringField(raw)
			if !ok || utf8.RuneCountInString(s) > seoMax {
				a.invalid(c)
				return false
			}
		}
	}
	if raw, present := body["union_ids"]; present {
		if !unionIDsList(raw) {
			a.invalid(c)
			return false
		}
	}
	if raw, present := body["extend"]; present {
		if !extendObject(raw) {
			a.invalid(c)
			return false
		}
	}
	if raw, present := body["logo"]; present {
		s, ok := stringField(raw)
		if !ok || utf8.RuneCountInString(s) > logoMax || !urlOrEmpty(s) {
			a.invalid(c)
			return false
		}
	}
	if raw, present := body["pic"]; present {
		s, ok := stringField(raw)
		if !ok || utf8.RuneCountInString(s) > picMax || !urlOrEmpty(s) {
			a.invalid(c)
			return false
		}
	}
	if raw, present := body["jump_url"]; present {
		s, ok := stringField(raw)
		if !ok || utf8.RuneCountInString(s) > jumpMax || !urlOrEmpty(s) {
			a.invalid(c)
			return false
		}
	}
	return true
}

// parseIDs validates a {"ids":[...]} body (v11 TypeDeleteValidate): exactly the
// ids key, a non-empty list of 1..65535 positive integers.
func (a *TypesApi) parseIDs(c *gin.Context, body map[string]any) ([]int32, bool) {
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
	ids, ok := posIntList(raw, 1, smallMax)
	if !ok || len(ids) == 0 {
		a.invalid(c)
		return nil, false
	}
	return ids, true
}

// parseBatchItems validates the PATCH /admin/types/batch body (v11
// TypeBatchValidate + TypeBatchItemValidate) into typebatch.BatchUpdateItem
// values.
func (a *TypesApi) parseBatchItems(c *gin.Context, body map[string]any) ([]typebatch.BatchUpdateItem, bool) {
	for k := range body {
		if k != "items" {
			a.invalid(c)
			return nil, false
		}
	}
	raw, present := body["items"]
	if !present {
		a.invalid(c)
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		a.invalid(c)
		return nil, false
	}

	items := make([]typebatch.BatchUpdateItem, 0, len(arr))
	for _, e := range arr {
		item, ok := e.(map[string]any)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		allowed := map[string]bool{
			"id": true, "name": true, "sort": true, "en": true,
			"tpl": true, "tpl_list": true, "tpl_detail": true,
		}
		for k := range item {
			if !allowed[k] {
				a.invalid(c)
				return nil, false
			}
		}

		rawID, present := item["id"]
		if !present {
			a.invalid(c)
			return nil, false
		}
		idVal, ok := uintInRange(rawID, 1, smallMax)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		bi := typebatch.BatchUpdateItem{ID: int32(idVal)}

		if rawName, present := item["name"]; present {
			s, ok := stringField(rawName)
			if !ok || utf8.RuneCountInString(s) > nameMax {
				a.invalid(c)
				return nil, false
			}
			bi.Name = &s
		}
		if rawSort, present := item["sort"]; present {
			v, ok := uintInRange(rawSort, 0, smallMax)
			if !ok {
				a.invalid(c)
				return nil, false
			}
			s := int32(v)
			bi.Sort = &s
		}
		if rawEn, present := item["en"]; present {
			s, ok := stringField(rawEn)
			if !ok || utf8.RuneCountInString(s) > enMax || !enCharset(s) {
				a.invalid(c)
				return nil, false
			}
			bi.En = &s
		}
		for _, f := range []struct {
			key string
			dst **string
		}{
			{"tpl", &bi.Tpl},
			{"tpl_list", &bi.TplList},
			{"tpl_detail", &bi.TplDetail},
		} {
			if rawTpl, present := item[f.key]; present {
				s, ok := stringField(rawTpl)
				if !ok || utf8.RuneCountInString(s) > tplMax {
					a.invalid(c)
					return nil, false
				}
				*f.dst = &s
			}
		}
		items = append(items, bi)
	}
	return items, true
}

// parseStatusBody validates the PATCH /admin/types/status body (v11
// TypeStatusValidate): {"ids":[...], "status":0|1}.
func (a *TypesApi) parseStatusBody(c *gin.Context, body map[string]any) ([]int32, int8, bool) {
	for k := range body {
		if k != "ids" && k != "status" {
			a.invalid(c)
			return nil, 0, false
		}
	}
	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return nil, 0, false
	}
	ids, ok := posIntList(raw, 1, smallMax)
	if !ok || len(ids) == 0 {
		a.invalid(c)
		return nil, 0, false
	}
	raw, present = body["status"]
	if !present {
		a.invalid(c)
		return nil, 0, false
	}
	statusVal, ok := uintInRange(raw, 0, statusMax)
	if !ok {
		a.invalid(c)
		return nil, 0, false
	}
	return ids, int8(statusVal), true
}

// parseMoveBody validates the POST /admin/types/move body (v11 TypeMoveValidate):
// {"ids":[...], "target":positive}.
func (a *TypesApi) parseMoveBody(c *gin.Context, body map[string]any) ([]int32, int32, bool) {
	for k := range body {
		if k != "ids" && k != "target" {
			a.invalid(c)
			return nil, 0, false
		}
	}
	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return nil, 0, false
	}
	ids, ok := posIntList(raw, 1, smallMax)
	if !ok || len(ids) == 0 {
		a.invalid(c)
		return nil, 0, false
	}
	raw, present = body["target"]
	if !present {
		a.invalid(c)
		return nil, 0, false
	}
	targetVal, ok := uintInRange(raw, 1, smallMax)
	if !ok {
		a.invalid(c)
		return nil, 0, false
	}
	return ids, int32(targetVal), true
}

// parseI18nBody validates the PUT /admin/types/:id/i18n/:lang body (v11
// TypeI18nValidate): name ≤60, seo_key/seo_des/seo_title ≤255, extend null or
// object. Only name is returned (the i18n slice persists name; the rest is
// validated but not persisted — see the package doc).
func (a *TypesApi) parseI18nBody(c *gin.Context, body map[string]any) (string, bool) {
	allowed := map[string]bool{
		"name": true, "seo_key": true, "seo_des": true, "seo_title": true, "extend": true,
	}
	for k := range body {
		if !allowed[k] {
			a.invalid(c)
			return "", false
		}
	}

	name := ""
	if raw, present := body["name"]; present {
		s, ok := stringField(raw)
		if !ok || utf8.RuneCountInString(s) > nameMax {
			a.invalid(c)
			return "", false
		}
		name = s
	}
	for _, f := range []string{"seo_key", "seo_des", "seo_title"} {
		if raw, present := body[f]; present {
			s, ok := stringField(raw)
			if !ok || utf8.RuneCountInString(s) > seoMax {
				a.invalid(c)
				return "", false
			}
		}
	}
	if raw, present := body["extend"]; present {
		// v11 TypeI18nValidate checkExtend: null or stdClass (JSON object).
		if raw != nil {
			if _, ok := raw.(map[string]any); !ok {
				a.invalid(c)
				return "", false
			}
		}
	}
	return name, true
}

// parseCleanActions validates the POST /admin/types/duplicates/clean body (v11
// TypeDuplicateCleanValidate): {"actions":[{keep_id, delete_ids}]}, ≤100
// actions, each delete_ids 1..100 positive ints.
func (a *TypesApi) parseCleanActions(c *gin.Context, body map[string]any) ([]typedupe.CleanAction, bool) {
	for k := range body {
		if k != "actions" {
			a.invalid(c)
			return nil, false
		}
	}
	raw, present := body["actions"]
	if !present {
		a.invalid(c)
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 || len(arr) > 100 {
		a.invalid(c)
		return nil, false
	}

	actions := make([]typedupe.CleanAction, 0, len(arr))
	for _, e := range arr {
		action, ok := e.(map[string]any)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		for k := range action {
			if k != "keep_id" && k != "delete_ids" {
				a.invalid(c)
				return nil, false
			}
		}
		rawKeep, present := action["keep_id"]
		if !present {
			a.invalid(c)
			return nil, false
		}
		keepVal, ok := uintInRange(rawKeep, 1, smallMax)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		rawDel, present := action["delete_ids"]
		if !present {
			a.invalid(c)
			return nil, false
		}
		delIDs, ok := posIntList(rawDel, 1, smallMax)
		if !ok || len(delIDs) == 0 || len(delIDs) > 100 {
			a.invalid(c)
			return nil, false
		}
		actions = append(actions, typedupe.CleanAction{
			KeepID:    int32(keepVal),
			DeleteIDs: delIDs,
		})
	}
	return actions, true
}

// ——— value helpers ———

// uintInRange parses a JSON value as an exact non-negative integer (json.Number)
// within [min, max]. It rejects null, strings, fractional numbers and
// out-of-range values (v11 strict uint).
func uintInRange(v any, min, max int64) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < min || i > max {
		return 0, false
	}
	return i, true
}

// posIntList parses a JSON value as a list of positive integers within
// [min, max] (v11 ids.*: strict_pos_int + between). A non-list or an illegal
// element yields ok=false.
func posIntList(v any, min, max int64) ([]int32, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]int32, 0, len(arr))
	for _, e := range arr {
		n, ok := uintInRange(e, min, max)
		if !ok {
			return nil, false
		}
		out = append(out, int32(n))
	}
	return out, true
}

// stringField extracts a JSON string value.
func stringField(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// enCharset reports whether s matches v11's en charset `/^[a-zA-Z0-9-]*$/`
// (empty allowed — the service then generates a pinyin fallback).
func enCharset(s string) bool {
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9', ch == '-':
		default:
			return false
		}
	}
	return true
}

// unionIDsList validates the union_ids field (v11 unionIdsList): a JSON list
// (never an object) of 1..65535 positive integers; the empty list is allowed.
func unionIDsList(v any) bool {
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	for _, e := range arr {
		if _, ok := uintInRange(e, 1, smallMax); !ok {
			return false
		}
	}
	return true
}

// extendObject validates the extend field (v11 normalizeExtend shape): a JSON
// object whose values are strings or lists of strings. An empty object is
// allowed; a JSON array (list) or a nested object value is rejected.
func extendObject(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	for _, val := range m {
		switch t := val.(type) {
		case string:
		case []any:
			for _, e := range t {
				if _, ok := e.(string); !ok {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

// urlOrEmpty is a simplified approximation of v11 URL_OR_EMPTY (used only for
// fields the taxonomy slice does not persist): empty, an http(s):// absolute
// URL without whitespace, a single-/ absolute path (not protocol-relative), or
// a colon-free relative path.
func urlOrEmpty(s string) bool {
	if s == "" {
		return true
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return !strings.ContainsAny(s, " \t\n\r")
	}
	if strings.HasPrefix(s, "/") {
		return !strings.HasPrefix(s, "//") && !strings.HasPrefix(s, `/\`)
	}
	return !strings.Contains(s, ":")
}
