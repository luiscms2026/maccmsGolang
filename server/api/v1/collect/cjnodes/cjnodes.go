// Package cjnodes is the HTTP adapter for the D10 custom-rule collection (CJ)
// node CRUD + three-stage staging slice (v11 app/admin/controller/Cj.php and
// app/admin/controller/CjContent.php, reference/raw/routes.tsv 294–309). It
// maps the already-implemented cjnode service (server/service/collect/cjnode)
// to the /admin route family:
//
//	GET    /admin/cj-nodes                    List          (cj.read)
//	POST   /admin/cj-nodes                    Create        (cj.create)
//	GET    /admin/cj-nodes/:id                Detail        (cj.read)
//	PUT    /admin/cj-nodes/:id                Update        (cj.update)
//	DELETE /admin/cj-nodes/:id                Delete        (cj.delete)
//	POST   /admin/cj-nodes/preview-url-list   PreviewURLList(cj.read)
//	POST   /admin/cj-nodes/:id/fetch-urls     FetchURLs     (cj.run)
//	POST   /admin/cj-nodes/:id/fetch-content  FetchContent  (cj.run)
//	POST   /admin/cj-nodes/:id/publish        Publish       (cj.run)
//	GET    /admin/cj-nodes/:id/contents       ListContents  (cj.read)
//	GET    /admin/cj-contents/:id             ShowContent   (cj.read)
//	DELETE /admin/cj-contents                 DeleteContents(cj.delete)
//
// The business rules (mid/source_type allow-lists, the program_config
// conversion-function whitelist, the MAX_LIST_PAGES numbered-range boundary,
// the three-stage conditional updates and the cj_history md5 dedupe) all live
// in the cjnode service package; this adapter only performs the v11
// controller-level duties: resolve the actor, enforce the coarse permission
// point before any service call, bind the body to the v11 strict-integer /
// whitelist shape, then map the service's sentinel errors to HTTP.
//
// Hard security property — 权限拒绝不查库: the coarse permission-point check
// (cj.read / cj.create / cj.update / cj.delete / cj.run) runs before any
// service call, so a denied request never reaches the store. The adapter never
// logs a request/response body and maps every failure to a fixed machine code
// with a generic message, so no internal detail leaks into responses or logs.
//
// Out of scope (left to later slices / the integrator, see the cjnode package
// doc): the cj.url/cj.content/cj.publish queue dispatch (the production queue
// is injected into the service by the integrator; with a nil queue the service
// still validates, selects and counts, so this adapter can be tested end to
// end), the actual rule-engine fetch/extraction, the export/import rule
// documents (V28034/V28072, issue #259, depend on the CjNodeV10Mapper), and the
// test-url-list/test-detail endpoints (V28176/V28239, depend on the rule engine
// + outbound fetcher). The concrete permission-point catalog registration and
// the JWT + permission middleware stay with the integrator as well.
//
// Route-parameter normalization: v11 mounts the contents list at
// `cj-nodes/:nodeId/contents` (routes.tsv 307) while every other cj-nodes
// route uses `:id`. Gin's radix tree permits only one wildcard name per path
// segment, so a divergent `:nodeId` would panic on integration mount. Following
// the server/api/v1/collect/runs precedent (`:collectId` → `:id`), the
// `:nodeId` is normalized to `:id` here, and the canonical Casbin action pins
// `/admin/cj-nodes/:id/contents`.
package cjnodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cj"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cjnode"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the cj.* permission points (v11
// app/admin/route/route.php:871–903). cj.read expands to the GET actions,
// cj.create/update/delete to their method+path pairs, and cj.run to the three
// POST stage-start actions. A role holding a point carries exactly these
// (path, method) policies; the super-admin Wildcard authorizes all of them via
// Set.Allows. The contents-list action uses the normalized `:id` (v11 `:nodeId`).
var (
	cjActionList          = permissions.Action{Path: "/admin/cj-nodes", Method: http.MethodGet}
	cjActionCreate        = permissions.Action{Path: "/admin/cj-nodes", Method: http.MethodPost}
	cjActionDetail        = permissions.Action{Path: "/admin/cj-nodes/:id", Method: http.MethodGet}
	cjActionUpdate        = permissions.Action{Path: "/admin/cj-nodes/:id", Method: http.MethodPut}
	cjActionDelete        = permissions.Action{Path: "/admin/cj-nodes/:id", Method: http.MethodDelete}
	cjActionPreview       = permissions.Action{Path: "/admin/cj-nodes/preview-url-list", Method: http.MethodPost}
	cjActionFetchURLs     = permissions.Action{Path: "/admin/cj-nodes/:id/fetch-urls", Method: http.MethodPost}
	cjActionFetchContent  = permissions.Action{Path: "/admin/cj-nodes/:id/fetch-content", Method: http.MethodPost}
	cjActionPublish       = permissions.Action{Path: "/admin/cj-nodes/:id/publish", Method: http.MethodPost}
	cjActionContents      = permissions.Action{Path: "/admin/cj-nodes/:id/contents", Method: http.MethodGet}
	cjActionContentDetail = permissions.Action{Path: "/admin/cj-contents/:id", Method: http.MethodGet}
	cjActionContentDelete = permissions.Action{Path: "/admin/cj-contents", Method: http.MethodDelete}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9). List/ListContents reject any page
// above it as validation_failed, which also keeps (page-1)*per_page from
// overflowing.
const pageMax = 1000000000

// perPageMax is v11 Pagination's per_page upper bound.
const perPageMax = 100

// maxRuleLength mirrors v11 CjRuleEngine::MAX_RULE_LENGTH for the url_page
// long-text field validated by the preview endpoint (the service does not
// validate url_page length, v11 assertLongString does).
const maxRuleLength = 2000

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// NodeService is the minimal slice of cjnode.NodeService this adapter needs.
// A concrete *cjnode.NodeService satisfies it (asserted below).
type NodeService interface {
	List(ctx context.Context, page, perPage int) (*cjnode.Page, error)
	Detail(ctx context.Context, id int64) (*cjnode.Node, error)
	Create(ctx context.Context, w cjnode.NodeWrite) (*cjnode.Node, error)
	Update(ctx context.Context, id int64, w cjnode.NodeWrite) (*cjnode.Node, error)
	Delete(ctx context.Context, id int64) error
	PreviewListPageUrls(cfg cj.ListPageConfig) ([]string, error)
}

// ContentService is the minimal slice of cjnode.ContentService this adapter
// needs. A concrete *cjnode.ContentService satisfies it (asserted below). The
// queue is the service's concern: with a nil queue the dispatch methods still
// validate, select and return the count of jobs that would be dispatched.
type ContentService interface {
	StartURLFetch(ctx context.Context, nodeID int64) (int, error)
	StartContentFetch(ctx context.Context, nodeID int64, limit *int, autoPublish bool) (int, error)
	StartPublish(ctx context.Context, nodeID int64, ids []int64) (int, error)
	StartPublishAll(ctx context.Context, nodeID int64) (int, error)
	ListContent(ctx context.Context, nodeID int64, status *int, page, perPage int) (*cjnode.ContentPage, error)
	ShowContent(ctx context.Context, id int64) (*cjnode.ContentRow, error)
	DeleteContent(ctx context.Context, nodeID int64, ids []int64, all bool) (int, error)
}

// CjNodesApi is the HTTP adapter for the /admin/cj-nodes + /admin/cj-contents
// route family.
type CjNodesApi struct {
	nodes   NodeService
	content ContentService
	actor   ActorResolver
}

// NewCjNodesApi builds the adapter. nodes, content and actor are required: a
// nil actor denies every request (default deny), and a nil nodes/content is a
// programming error surfaced as 500 on first use.
func NewCjNodesApi(nodes NodeService, content ContentService, actor ActorResolver) *CjNodesApi {
	return &CjNodesApi{nodes: nodes, content: content, actor: actor}
}

// InitCjNodesRouter mounts the cj-nodes/cj-contents route family
// (reference/raw/routes.tsv 294–309) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitCjNodesRouter(group *gin.RouterGroup, api *CjNodesApi) {
	group.GET("cj-nodes", api.List)
	group.POST("cj-nodes", api.Create)
	group.GET("cj-nodes/:id", api.Detail)
	group.PUT("cj-nodes/:id", api.Update)
	group.DELETE("cj-nodes/:id", api.Delete)
	group.POST("cj-nodes/preview-url-list", api.PreviewURLList)
	group.POST("cj-nodes/:id/fetch-urls", api.FetchURLs)
	group.POST("cj-nodes/:id/fetch-content", api.FetchContent)
	group.POST("cj-nodes/:id/publish", api.Publish)
	group.GET("cj-nodes/:id/contents", api.ListContents)
	group.GET("cj-contents/:id", api.ShowContent)
	group.DELETE("cj-contents", api.DeleteContents)
}

// nodeView is the wire shape of a cj_node row (v11 CjNodeService::format).
// customize_config and program_config are always emitted as arrays/objects
// (never null), and last_run_at is null until the first run.
type nodeView struct {
	ID               int64                `json:"id"`
	Name             string               `json:"name"`
	Mid              int                  `json:"mid"`
	SourceCharset    string               `json:"source_charset"`
	SourceType       int                  `json:"source_type"`
	URLPage          string               `json:"url_page"`
	PagesizeStart    int                  `json:"pagesize_start"`
	PagesizeEnd      int                  `json:"pagesize_end"`
	PageBase         string               `json:"page_base"`
	ParNum           int                  `json:"par_num"`
	URLContain       string               `json:"url_contain"`
	URLExcept        string               `json:"url_except"`
	URLStart         string               `json:"url_start"`
	URLEnd           string               `json:"url_end"`
	TitleRule        string               `json:"title_rule"`
	TitleHTMLRule    string               `json:"title_html_rule"`
	TypeRule         string               `json:"type_rule"`
	TypeHTMLRule     string               `json:"type_html_rule"`
	ContentRule      string               `json:"content_rule"`
	ContentHTMLRule  string               `json:"content_html_rule"`
	ContentPageStart string               `json:"content_page_start"`
	ContentPageEnd   string               `json:"content_page_end"`
	ContentPageRule  int                  `json:"content_page_rule"`
	ContentPage      int                  `json:"content_page"`
	ContentNextpage  string               `json:"content_nextpage"`
	CollOrder        int                  `json:"coll_order"`
	CustomizeConfig  []cjnode.CustomField `json:"customize_config"`
	ProgramConfig    cjnode.ProgramConfig `json:"program_config"`
	LastRunAt        *string              `json:"last_run_at"`
	CreatedAt        string               `json:"created_at"`
	UpdatedAt        string               `json:"updated_at"`
}

// toNodeView projects a domain Node into the wire view, normalizing nil
// customize_config/program_config to empty (v11 always emits a list and an
// object) and mapping an empty last_run_at to JSON null.
func toNodeView(n *cjnode.Node) nodeView {
	if n == nil {
		return nodeView{}
	}
	v := nodeView{
		ID:               n.ID,
		Name:             n.Name,
		Mid:              n.Mid,
		SourceCharset:    n.SourceCharset,
		SourceType:       n.SourceType,
		URLPage:          n.URLPage,
		PagesizeStart:    n.PagesizeStart,
		PagesizeEnd:      n.PagesizeEnd,
		PageBase:         n.PageBase,
		ParNum:           n.ParNum,
		URLContain:       n.URLContain,
		URLExcept:        n.URLExcept,
		URLStart:         n.URLStart,
		URLEnd:           n.URLEnd,
		TitleRule:        n.TitleRule,
		TitleHTMLRule:    n.TitleHTMLRule,
		TypeRule:         n.TypeRule,
		TypeHTMLRule:     n.TypeHTMLRule,
		ContentRule:      n.ContentRule,
		ContentHTMLRule:  n.ContentHTMLRule,
		ContentPageStart: n.ContentPageStart,
		ContentPageEnd:   n.ContentPageEnd,
		ContentPageRule:  n.ContentPageRule,
		ContentPage:      n.ContentPage,
		ContentNextpage:  n.ContentNextpage,
		CollOrder:        n.CollOrder,
		CustomizeConfig:  n.CustomizeConfig,
		ProgramConfig:    n.ProgramConfig,
		CreatedAt:        n.CreatedAt,
		UpdatedAt:        n.UpdatedAt,
	}
	if v.CustomizeConfig == nil {
		v.CustomizeConfig = []cjnode.CustomField{}
	}
	if v.ProgramConfig.Map == nil {
		v.ProgramConfig.Map = map[string]any{}
	}
	if v.ProgramConfig.Convert == nil {
		v.ProgramConfig.Convert = map[string][]string{}
	}
	if n.LastRunAt != "" {
		s := n.LastRunAt
		v.LastRunAt = &s
	}
	return v
}

// contentSummaryView is the wire shape of a cj_content list projection (v11
// CjContentService::formatSummary).
type contentSummaryView struct {
	ID        int64  `json:"id"`
	NodeID    int64  `json:"node_id"`
	Status    string `json:"status"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
}

// contentDetailView is the wire shape of a cj_content detail (v11
// CjContentService::formatDetail): the summary plus the decoded data map. data
// is JSON null when the row carries no extracted fields yet.
type contentDetailView struct {
	contentSummaryView
	Data map[string]any `json:"data"`
}

// toContentSummaryView projects a cjnode.ContentSummary (status already
// labeled by the service) into the wire view.
func toContentSummaryView(s *cjnode.ContentSummary) contentSummaryView {
	if s == nil {
		return contentSummaryView{}
	}
	return contentSummaryView{
		ID:        s.ID,
		NodeID:    s.NodeID,
		Status:    s.Status,
		URL:       s.URL,
		Title:     s.Title,
		CreatedAt: s.CreatedAt,
	}
}

// toContentDetailView projects a cjnode.ContentRow into the wire detail view,
// mapping an empty data map to JSON null (v11 renders a null data column as
// null).
func toContentDetailView(r *cjnode.ContentRow) contentDetailView {
	if r == nil {
		return contentDetailView{}
	}
	v := contentDetailView{
		contentSummaryView: contentSummaryView{
			ID:        r.ID,
			NodeID:    r.NodeID,
			Status:    statusLabel(r.Status),
			URL:       r.URL,
			Title:     r.Title,
			CreatedAt: r.CreatedAt,
		},
	}
	if len(r.Data) > 0 {
		v.Data = r.Data
	}
	return v
}

// statusLabel maps a cj_content status to its v11 label (mirrors the cjnode
// package's unexported statusLabel).
func statusLabel(status int) string {
	switch status {
	case cjnode.StatusPendingContent:
		return "pending_content"
	case cjnode.StatusPendingPublish:
		return "pending_publish"
	case cjnode.StatusPublished:
		return "published"
	default:
		return "unknown"
	}
}

// writePayload is the v11 CjNodeService::ALLOWED_TOP_LEVEL_KEYS create/update
// shape. Every field is a pointer so an omitted key (nil → default/unchanged)
// and an explicit value stay distinguishable; the int fields use strictUint to
// reproduce v11's strict integer shape (JSON integer or digit-only string, no
// floats, no leading-zero strings, no null).
type writePayload struct {
	Name             *string               `json:"name"`
	Mid              *strictUint           `json:"mid"`
	SourceCharset    *string               `json:"source_charset"`
	SourceType       *strictUint           `json:"source_type"`
	URLPage          *string               `json:"url_page"`
	PagesizeStart    *strictUint           `json:"pagesize_start"`
	PagesizeEnd      *strictUint           `json:"pagesize_end"`
	PageBase         *string               `json:"page_base"`
	ParNum           *strictUint           `json:"par_num"`
	URLContain       *string               `json:"url_contain"`
	URLExcept        *string               `json:"url_except"`
	URLStart         *string               `json:"url_start"`
	URLEnd           *string               `json:"url_end"`
	TitleRule        *string               `json:"title_rule"`
	TitleHTMLRule    *string               `json:"title_html_rule"`
	TypeRule         *string               `json:"type_rule"`
	TypeHTMLRule     *string               `json:"type_html_rule"`
	ContentRule      *string               `json:"content_rule"`
	ContentHTMLRule  *string               `json:"content_html_rule"`
	ContentPageStart *string               `json:"content_page_start"`
	ContentPageEnd   *string               `json:"content_page_end"`
	ContentPageRule  *strictUint           `json:"content_page_rule"`
	ContentPage      *strictUint           `json:"content_page"`
	ContentNextpage  *string               `json:"content_nextpage"`
	CollOrder        *strictUint           `json:"coll_order"`
	CustomizeConfig  *[]cjnode.CustomField `json:"customize_config"`
	ProgramConfig    *cjnode.ProgramConfig `json:"program_config"`
}

// toWrite projects the payload into the service's NodeWrite shape. The service
// owns all domain validation (mid/source_type/convert whitelist/rule lengths/
// list-page boundary); this only converts the strict-uint fields into *int.
func (p writePayload) toWrite() cjnode.NodeWrite {
	w := cjnode.NodeWrite{
		Name:             p.Name,
		SourceCharset:    p.SourceCharset,
		URLPage:          p.URLPage,
		PageBase:         p.PageBase,
		URLContain:       p.URLContain,
		URLExcept:        p.URLExcept,
		URLStart:         p.URLStart,
		URLEnd:           p.URLEnd,
		TitleRule:        p.TitleRule,
		TitleHTMLRule:    p.TitleHTMLRule,
		TypeRule:         p.TypeRule,
		TypeHTMLRule:     p.TypeHTMLRule,
		ContentRule:      p.ContentRule,
		ContentHTMLRule:  p.ContentHTMLRule,
		ContentPageStart: p.ContentPageStart,
		ContentPageEnd:   p.ContentPageEnd,
		ContentNextpage:  p.ContentNextpage,
		CustomizeConfig:  p.CustomizeConfig,
		ProgramConfig:    p.ProgramConfig,
	}
	if p.Mid != nil {
		v := p.Mid.n
		w.Mid = &v
	}
	if p.SourceType != nil {
		v := p.SourceType.n
		w.SourceType = &v
	}
	if p.PagesizeStart != nil {
		v := p.PagesizeStart.n
		w.PagesizeStart = &v
	}
	if p.PagesizeEnd != nil {
		v := p.PagesizeEnd.n
		w.PagesizeEnd = &v
	}
	if p.ParNum != nil {
		v := p.ParNum.n
		w.ParNum = &v
	}
	if p.ContentPageRule != nil {
		v := p.ContentPageRule.n
		w.ContentPageRule = &v
	}
	if p.ContentPage != nil {
		v := p.ContentPage.n
		w.ContentPage = &v
	}
	if p.CollOrder != nil {
		v := p.CollOrder.n
		w.CollOrder = &v
	}
	return w
}

// strictUint decodes the v11 strictUint shape (ConcernsStrictIntegers): a
// non-negative JSON integer, or a digit-only string without a leading zero
// (except "0"). Floats, booleans, nulls, negatives, exponents and strings like
// "01"/"1.5"/"1e3" are all rejected as invalid. The range/domain checks happen
// later in the service; this type only enforces "is a strict integer".
type strictUint struct {
	n int
}

var errInvalidUint = errors.New("cjnodes: invalid strict uint")

func (u *strictUint) UnmarshalJSON(data []byte) error {
	t := bytes.TrimSpace(data)
	if bytes.Equal(t, []byte("null")) {
		return errInvalidUint
	}
	var i int64
	if err := json.Unmarshal(t, &i); err == nil {
		if i < 0 {
			return errInvalidUint
		}
		u.n = int(i)
		return nil
	}
	var s string
	if err := json.Unmarshal(t, &s); err == nil {
		if !strictDigits(s) {
			return errInvalidUint
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return errInvalidUint
		}
		u.n = n
		return nil
	}
	return errInvalidUint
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

// decodeStrictPosInt decodes a strict positive integer (v11 strictPosInt:
// strictUint with value > 0).
func decodeStrictPosInt(raw json.RawMessage) (int64, bool) {
	var u strictUint
	if err := json.Unmarshal(raw, &u); err != nil {
		return 0, false
	}
	if u.n <= 0 {
		return 0, false
	}
	return int64(u.n), true
}

// List handles GET /admin/cj-nodes (newest first, paginated). Coarse point:
// cj.read.
func (a *CjNodesApi) List(c *gin.Context) {
	if !a.authorized(c, cjActionList) {
		return
	}
	page, perPage, ok := a.pageParams(c)
	if !ok {
		return
	}
	if a.nodes == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	result, err := a.nodes.List(c.Request.Context(), page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]nodeView, 0, len(result.Items))
	for i := range result.Items {
		items = append(items, toNodeView(&result.Items[i]))
	}
	a.writePage(c, items, page, perPage, result.Total)
}

// Detail handles GET /admin/cj-nodes/:id. Coarse point: cj.read.
func (a *CjNodesApi) Detail(c *gin.Context) {
	if !a.authorized(c, cjActionDetail) {
		return
	}
	id, ok := a.nodeID(c)
	if !ok {
		return
	}
	if a.nodes == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	node, err := a.nodes.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toNodeView(node), c)
}

// Create handles POST /admin/cj-nodes. Coarse point: cj.create. The body must
// contain only v11 ALLOWED_TOP_LEVEL_KEYS; unknown keys, explicit nulls and
// non-strict integers are 422, and the service re-validates every domain rule
// before persisting.
func (a *CjNodesApi) Create(c *gin.Context) {
	if !a.authorized(c, cjActionCreate) {
		return
	}
	p, ok := a.bindWritePayload(c)
	if !ok {
		return
	}
	if a.nodes == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	node, err := a.nodes.Create(c.Request.Context(), p.toWrite())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toNodeView(node), c)
}

// Update handles PUT /admin/cj-nodes/:id (partial patch). Coarse point:
// cj.update. The body uses the same whitelist and strict-integer shape as
// create; absent keys keep the stored value (v11 partial update).
func (a *CjNodesApi) Update(c *gin.Context) {
	if !a.authorized(c, cjActionUpdate) {
		return
	}
	id, ok := a.nodeID(c)
	if !ok {
		return
	}
	p, ok := a.bindWritePayload(c)
	if !ok {
		return
	}
	if a.nodes == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	node, err := a.nodes.Update(c.Request.Context(), id, p.toWrite())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toNodeView(node), c)
}

// Delete handles DELETE /admin/cj-nodes/:id (hard delete, cascades the node's
// cj_content + cj_history). Coarse point: cj.delete.
func (a *CjNodesApi) Delete(c *gin.Context) {
	if !a.authorized(c, cjActionDelete) {
		return
	}
	id, ok := a.nodeID(c)
	if !ok {
		return
	}
	if a.nodes == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if err := a.nodes.Delete(c.Request.Context(), id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// previewPayload is the v11 previewListPageUrls body whitelist:
// source_type/url_page are required, pagesize_start/pagesize_end/par_num/
// coll_order are optional with defaults 1/1/1/0.
type previewPayload struct {
	SourceType    *strictUint `json:"source_type"`
	URLPage       *string     `json:"url_page"`
	PagesizeStart *strictUint `json:"pagesize_start"`
	PagesizeEnd   *strictUint `json:"pagesize_end"`
	ParNum        *strictUint `json:"par_num"`
	CollOrder     *strictUint `json:"coll_order"`
}

// PreviewURLList handles POST /admin/cj-nodes/preview-url-list: offline list-
// page URL generation from an unsaved rule (no DB read, no network). Coarse
// point: cj.read.
func (a *CjNodesApi) PreviewURLList(c *gin.Context) {
	if !a.authorized(c, cjActionPreview) {
		return
	}
	var p previewPayload
	if err := bindJSON(c, &p,
		"source_type", "url_page", "pagesize_start", "pagesize_end", "par_num", "coll_order",
	); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if p.SourceType == nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if p.URLPage == nil || strings.TrimSpace(*p.URLPage) == "" {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if utf8.RuneCountInString(*p.URLPage) > maxRuleLength {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if p.CollOrder != nil && p.CollOrder.n > cj.CollOrderMax {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if a.nodes == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	cfg := cj.ListPageConfig{
		SourceType:    cj.SourceType(p.SourceType.n),
		URLPage:       *p.URLPage,
		PagesizeStart: 1,
		PagesizeEnd:   1,
		ParNum:        1,
	}
	if p.PagesizeStart != nil {
		cfg.PagesizeStart = p.PagesizeStart.n
	}
	if p.PagesizeEnd != nil {
		cfg.PagesizeEnd = p.PagesizeEnd.n
	}
	if p.ParNum != nil {
		cfg.ParNum = p.ParNum.n
	}
	items, err := a.nodes.PreviewListPageUrls(cfg)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	if items == nil {
		items = []string{}
	}
	response.OkWithData(gin.H{"items": items}, c)
}

// FetchURLs handles POST /admin/cj-nodes/:id/fetch-urls: stage one, dispatch
// one list-page job per generated URL. Coarse point: cj.run. Returns
// {"queued": n}.
func (a *CjNodesApi) FetchURLs(c *gin.Context) {
	if !a.authorized(c, cjActionFetchURLs) {
		return
	}
	id, ok := a.nodeID(c)
	if !ok {
		return
	}
	if a.content == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	queued, err := a.content.StartURLFetch(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"queued": queued}, c)
}

// FetchContent handles POST /admin/cj-nodes/:id/fetch-content: stage two,
// dispatch content-fetch jobs for up to `limit` pending-content rows. Coarse
// point: cj.run. The optional `limit` must be a strict positive integer.
func (a *CjNodesApi) FetchContent(c *gin.Context) {
	if !a.authorized(c, cjActionFetchContent) {
		return
	}
	id, ok := a.nodeID(c)
	if !ok {
		return
	}
	raw, ok := a.rawObject(c)
	if !ok {
		return
	}
	limit := (*int)(nil)
	if rawLimit, present := raw["limit"]; present {
		n, ok := decodeStrictPosInt(rawLimit)
		if !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
		ln := int(n)
		limit = &ln
	}
	if a.content == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	queued, err := a.content.StartContentFetch(c.Request.Context(), id, limit, false)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"queued": queued}, c)
}

// Publish handles POST /admin/cj-nodes/:id/publish: stage three, publish the
// selected pending-publish rows ({"ids":[...]}) or all of them ({"all":true}).
// Coarse point: cj.run. Ids that do not exist / belong to another node / are
// not pending-publish are silently ignored (v11 batch-selection semantics).
func (a *CjNodesApi) Publish(c *gin.Context) {
	if !a.authorized(c, cjActionPublish) {
		return
	}
	id, ok := a.nodeID(c)
	if !ok {
		return
	}
	raw, ok := a.rawObject(c)
	if !ok {
		return
	}
	if a.content == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if rawAll, hasAll := raw["all"]; hasAll {
		if _, hasIDs := raw["ids"]; hasIDs {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
		var all bool
		if err := json.Unmarshal(rawAll, &all); err != nil || !all {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
		queued, err := a.content.StartPublishAll(c.Request.Context(), id)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		response.OkWithData(gin.H{"queued": queued}, c)
		return
	}
	rawIDs, ok := raw["ids"]
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	ids, ok := decodePosIntList(rawIDs)
	if !ok || len(ids) == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	queued, err := a.content.StartPublish(c.Request.Context(), id, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"queued": queued}, c)
}

// ListContents handles GET /admin/cj-nodes/:id/contents: the node's staged
// content, optionally filtered by `status`, newest first, paginated. Coarse
// point: cj.read.
func (a *CjNodesApi) ListContents(c *gin.Context) {
	if !a.authorized(c, cjActionContents) {
		return
	}
	nodeID, ok := a.nodeID(c)
	if !ok {
		return
	}
	page, perPage, ok := a.pageParams(c)
	if !ok {
		return
	}
	status, ok := a.statusParam(c)
	if !ok {
		return
	}
	if a.content == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	result, err := a.content.ListContent(c.Request.Context(), nodeID, status, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]contentSummaryView, 0, len(result.Items))
	for i := range result.Items {
		items = append(items, toContentSummaryView(&result.Items[i]))
	}
	a.writePage(c, items, page, perPage, result.Total)
}

// ShowContent handles GET /admin/cj-contents/:id. Coarse point: cj.read.
func (a *CjNodesApi) ShowContent(c *gin.Context) {
	if !a.authorized(c, cjActionContentDetail) {
		return
	}
	id, ok := a.contentID(c)
	if !ok {
		return
	}
	if a.content == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	row, err := a.content.ShowContent(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toContentDetailView(row), c)
}

// DeleteContents handles DELETE /admin/cj-contents: delete the node's staged
// rows — {"node_id":1,"all":true} clears all, otherwise {"node_id":1,
// "ids":[...]} deletes only the given ids that belong to the node — and
// cascades their cj_history fingerprints. Coarse point: cj.delete.
func (a *CjNodesApi) DeleteContents(c *gin.Context) {
	if !a.authorized(c, cjActionContentDelete) {
		return
	}
	raw, ok := a.rawObject(c)
	if !ok {
		return
	}
	rawNodeID, present := raw["node_id"]
	if !present {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	nodeID, ok := decodeStrictPosInt(rawNodeID)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	all := false
	if rawAll, present := raw["all"]; present {
		if err := json.Unmarshal(rawAll, &all); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
	}
	var ids []int64
	if !all {
		rawIDs, present := raw["ids"]
		if !present {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
		decoded, ok := decodePosIntList(rawIDs)
		if !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
		ids = decoded
	}
	if a.content == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	deleted, err := a.content.DeleteContent(c.Request.Context(), nodeID, ids, all)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the store (权限拒绝不查库). It returns false after writing the
// failure response.
func (a *CjNodesApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// pageParams reads and validates the optional page/per_page query params
// (defaults 1/20), mirroring v11 Pagination: page in [1,1e9], per_page in
// [1,100]; out of bounds is 422 validation_failed.
func (a *CjNodesApi) pageParams(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// statusParam reads the optional `status` query filter (pending_content /
// pending_publish / published), returning nil when absent/empty and 422 on an
// unknown value.
func (a *CjNodesApi) statusParam(c *gin.Context) (*int, bool) {
	raw := c.Query("status")
	if raw == "" {
		return nil, true
	}
	var status int
	switch raw {
	case "pending_content":
		status = cjnode.StatusPendingContent
	case "pending_publish":
		status = cjnode.StatusPendingPublish
	case "published":
		status = cjnode.StatusPublished
	default:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return &status, true
}

// nodeID parses and validates the `:id` path parameter of the cj-nodes routes.
// v11 pins the route to `\d+` and the service then findOrFail()s the node row,
// so a non-numeric or non-positive id is 404 not_found (never 422), matching
// server/api/v1/collect/runs collectID.
func (a *CjNodesApi) nodeID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// contentID parses and validates the `:id` path parameter of the cj-contents
// detail route (v11 `\d+` → 404 on non-numeric/non-positive).
func (a *CjNodesApi) contentID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// bindWritePayload reads the body once, rejects any top-level key not in the
// v11 whitelist and any explicit JSON null, then decodes into writePayload.
func (a *CjNodesApi) bindWritePayload(c *gin.Context) (writePayload, bool) {
	var p writePayload
	if err := bindJSON(c, &p,
		"name", "mid", "source_charset", "source_type", "url_page",
		"pagesize_start", "pagesize_end", "page_base", "par_num",
		"url_contain", "url_except", "url_start", "url_end",
		"title_rule", "title_html_rule", "type_rule", "type_html_rule",
		"content_rule", "content_html_rule",
		"content_page_start", "content_page_end", "content_page_rule", "content_page", "content_nextpage",
		"coll_order", "customize_config", "program_config",
	); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return writePayload{}, false
	}
	return p, true
}

// rawObject reads the request body once and decodes it into a JSON object map,
// preserving key presence (v11 array_key_exists semantics) without rejecting
// unknown keys. Used by the three stage bodies and the content-delete body,
// which ignore unrecognized keys.
func (a *CjNodesApi) rawObject(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	// An empty (or whitespace-only) body decodes to an empty object in v11
	// ((array) $request->post() of no payload is []), so key presence checks
	// simply all read false.
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]json.RawMessage{}, true
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return raw, true
}

// decodePosIntList decodes a JSON array of strict positive integers (v11
// array_is_list + strictPosInt). It returns ok=false for non-arrays, null, and
// any element that is not a strict positive integer.
func decodePosIntList(raw json.RawMessage) ([]int64, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, false
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(t, &elems); err != nil {
		return nil, false
	}
	ids := make([]int64, 0, len(elems))
	for _, el := range elems {
		n, ok := decodeStrictPosInt(el)
		if !ok {
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

// bindJSON reads the request body once, rejects any top-level key not in
// allowed (v11 assertNoUnknownKeys), rejects an explicit JSON null for any
// allowed key (v11 strict type checks reject null for every cj field), and
// decodes into dst.
func bindJSON(c *gin.Context, dst any, allowed ...string) error {
	data, err := c.GetRawData()
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for k := range raw {
		known := false
		for _, a := range allowed {
			if k == a {
				known = true
				break
			}
		}
		if !known {
			return &unknownKeyError{key: k}
		}
		if isJSONNull(raw[k]) {
			return &nullValueError{key: k}
		}
	}
	return json.Unmarshal(data, dst)
}

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// nullValueError marks an explicit JSON null for an allowed key; the caller
// maps it to validation_failed (v11 array_key_exists + strict type checks).
type nullValueError struct{ key string }

func (e *nullValueError) Error() string { return "cjnodes: null value for key " + e.key }

// unknownKeyError marks an assertNoUnknownKeys failure; the caller maps it to
// validation_failed (422).
type unknownKeyError struct{ key string }

func (e *unknownKeyError) Error() string { return "cjnodes: unknown key " + e.key }

// writePage emits the v11 paginated envelope {items, pagination}.
func (a *CjNodesApi) writePage(c *gin.Context, items any, page, perPage int, total int64) {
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

// writeServiceError maps the cjnode sentinel errors to v11 machine codes and
// HTTP statuses. The message is a fixed generic string — the underlying error
// text is never echoed, so no internal detail leaks into the response or logs.
func (a *CjNodesApi) writeServiceError(c *gin.Context, err error) {
	switch cjnode.Code(err) {
	case cjnode.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	case cjnode.CodeProgramConvertInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, "cj_program_convert_invalid", "转换函数无效")
	case cjnode.CodeRegexInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, "cj_regex_invalid", "正则无效")
	case cjnode.CodeValidation:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// sibling collect adapters).
func (a *CjNodesApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// compile-time contract checks: the concrete services satisfy the adapter's
// minimal slices.
var (
	_ NodeService    = (*cjnode.NodeService)(nil)
	_ ContentService = (*cjnode.ContentService)(nil)
)
