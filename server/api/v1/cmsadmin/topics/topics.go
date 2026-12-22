// Package topics is the HTTP adapter for the D03 后台专题管理 slice
// (v11 app/admin/controller/Topic.php, reference/raw/routes.tsv 147-154). It
// maps the already-implemented service slices — service/catalog/topic
// (management CRUD List/Detail/Create/Update on the main `topic` table) and
// service/catalog/content (the shared RecycleBinService Recycle/Restore/Delete)
// — to the /admin/topics route family:
//
//	GET    /admin/topics         List     (topic.read)
//	POST   /admin/topics         Create   (topic.create)
//	GET    /admin/topics/:id     Detail   (topic.read)
//	PUT    /admin/topics/:id     Update   (topic.update)
//	DELETE /admin/topics         Delete   (topic.delete, physical, recycle-bin only)
//	POST   /admin/topics/recycle Recycle  (topic.update)
//	POST   /admin/topics/restore Restore  (topic.update)
//
// POST /admin/topics/batch (v11 Topic::batch) is out of scope for this adapter:
// it is the D16 task底座 filter-mode batch operation, not the field-batch that
// other content entities share, and is deliberately not mounted here (see the
// package doc gaps below).
//
// Permission points follow v11 route.php:407-421 — topic.read/create/update/
// delete; recycle/restore carry the topic.update point. The canonical Casbin
// (path, method) actions for those points are declared here and enforced
// against the actor's permission set before any service call, mirroring v11
// AdminPermission. The adapter maps the services' sentinel errors to the v11
// machine codes:
//
//	topic.validation_failed / topic.not_found        → 422 / 404
//	content.<entity>_not_in_recycle (topic_not_in_recycle) → 422
//
// The response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin.ConfigApi and the arts/websites slices. This file does not register
// routes into the global router (shared wiring stays with the integrator);
// InitTopicsRouter exposes the route group for mounting and tests.
//
// Out of scope for this slice and left to other tasks / the integrator:
//   - POST /admin/topics/batch (D16 task底座 filter-mode batch);
//   - tags / i18n resolution on detail (the topic service slice does not
//     resolve them), so detail renders tags=[] and i18n={} — never claimed as
//     populated;
//   - the en pinyin fallback, HtmlSanitizer/ContentProtocol rewrite,
//     UrlSchemeGuard pic check and cache/Meili/page-cache invalidation that
//     v11 fires after a successful save.
package topics

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/topic"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the topic.* permission points (v11 routes.tsv
// 147-154: topic.read / topic.create / topic.update / topic.delete). A role
// holding a point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows. recycle/restore carry the
// topic.update point (routes.tsv 417/419); delete carries topic.delete.
var (
	topicListAction    = permissions.Action{Path: "/admin/topics", Method: http.MethodGet}
	topicCreateAction  = permissions.Action{Path: "/admin/topics", Method: http.MethodPost}
	topicDetailAction  = permissions.Action{Path: "/admin/topics/:id", Method: http.MethodGet}
	topicUpdateAction  = permissions.Action{Path: "/admin/topics/:id", Method: http.MethodPut}
	topicDeleteAction  = permissions.Action{Path: "/admin/topics", Method: http.MethodDelete}
	topicRecycleAction = permissions.Action{Path: "/admin/topics/recycle", Method: http.MethodPost}
	topicRestoreAction = permissions.Action{Path: "/admin/topics/restore", Method: http.MethodPost}
)

// timeLayout is the v11 admin DATETIME rendering (Y-m-d H:i:s).
const timeLayout = "2006-01-02 15:04:05"

// Validation bounds, mirroring v11 TopicListValidate / TopicIdsValidate /
// Pagination / TopicListFilter.
const (
	pageMax    = 1000000000 // Pagination::PAGE_MAX.
	perPageMax = 100        // TopicListValidate per_page upper bound.
	maxIDs     = 1000       // TopicIdsValidate ids max items.
	maxWD      = 100        // TopicListFilter wd max length.
)

// listFilterKeys are the GET /admin/topics filter query keys supported by this
// slice (topic.Filter). page/per_page are controller-level params handled
// separately; any other key (order/repeat/type_id/pic/level/...) is rejected.
var listFilterKeys = map[string]bool{
	"recycle": true, "status": true, "wd": true,
}

// TopicCRUD is the minimal slice of topic.Manager this adapter needs
// (List/Detail/Create/Update). A concrete *topic.Manager satisfies it.
type TopicCRUD interface {
	List(ctx context.Context, f topic.Filter, page, perPage int) (*topic.ListResult, error)
	Detail(ctx context.Context, id int32) (*topic.Detail, error)
	Create(ctx context.Context, in topic.Input) (*topic.Detail, error)
	Update(ctx context.Context, id int32, in topic.Input) (*topic.Detail, error)
}

// TopicRecycle is the minimal slice of the shared content.RecycleBinService
// this adapter needs (Recycle/Restore/Delete against the topic entity). A
// concrete *content.Service satisfies it; the entity is always content.Topic
// (v11 RecycleBinService::recycle/restore/delete with the topic table).
type TopicRecycle interface {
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

// TopicsApi is the HTTP adapter for the /admin/topics route family.
type TopicsApi struct {
	crud    TopicCRUD
	recycle TopicRecycle
	actor   ActorResolver
}

// NewTopicsApi builds the adapter. actor may be nil to force default deny
// (403); nil services are programming errors and will panic on first use.
func NewTopicsApi(crud TopicCRUD, recycle TopicRecycle, actor ActorResolver) *TopicsApi {
	return &TopicsApi{crud: crud, recycle: recycle, actor: actor}
}

// InitTopicsRouter mounts the /admin/topics route family (reference/raw/
// routes.tsv 147-154, minus the D16 batch endpoint) onto the given router
// group. The caller owns the group prefix (/admin) and the JWT + permission
// middleware upstream.
func InitTopicsRouter(group *gin.RouterGroup, api *TopicsApi) {
	group.GET("topics", api.List)
	group.POST("topics", api.Create)
	group.GET("topics/:id", api.Show)
	group.PUT("topics/:id", api.Update)
	group.DELETE("topics", api.Delete)
	group.POST("topics/recycle", api.Recycle)
	group.POST("topics/restore", api.Restore)
}

// ——— wire views (snake_case JSON matching v11 TopicService::detail/list) ———

// relationView is one content_relation target in the wire form {dst_mid,
// dst_id}, mirroring v11 TopicService::detail's relations mapping.
type relationView struct {
	DstMid int8  `json:"dst_mid"`
	DstID  int32 `json:"dst_id"`
}

// topicView is the wire shape of a full topic row (v11 detail / create /
// update return). tags and i18n are empty containers because the topic service
// slice does not resolve them (待联调); extend renders as an object (never
// null).
type topicView struct {
	ID         int32                    `json:"id"`
	Name       string                   `json:"name"`
	En         string                   `json:"en"`
	Sub        string                   `json:"sub"`
	Status     int8                     `json:"status"`
	Sort       int32                    `json:"sort"`
	Letter     string                   `json:"letter"`
	Color      string                   `json:"color"`
	Tpl        string                   `json:"tpl"`
	MidScope   string                   `json:"mid_scope"`
	Pic        string                   `json:"pic"`
	PicThumb   string                   `json:"pic_thumb"`
	PicSlide   string                   `json:"pic_slide"`
	SeoKey     string                   `json:"seo_key"`
	SeoDes     string                   `json:"seo_des"`
	SeoTitle   string                   `json:"seo_title"`
	Blurb      string                   `json:"blurb"`
	Remarks    string                   `json:"remarks"`
	Level      int8                     `json:"level"`
	Up         int64                    `json:"up"`
	Down       int64                    `json:"down"`
	Score      float64                  `json:"score"`
	ScoreAll   int64                    `json:"score_all"`
	ScoreNum   int64                    `json:"score_num"`
	Hits       int64                    `json:"hits"`
	HitsDay    int64                    `json:"hits_day"`
	HitsWeek   int64                    `json:"hits_week"`
	HitsMonth  int64                    `json:"hits_month"`
	Content    string                   `json:"content"`
	Extend     map[string]string        `json:"extend"`
	HitsAt     *string                  `json:"hits_at"`
	MadeAt     *string                  `json:"made_at"`
	CreatedAt  string                   `json:"created_at"`
	UpdatedAt  string                   `json:"updated_at"`
	RecycledAt *string                  `json:"recycled_at"`
	Tags       []string                 `json:"tags"`
	Relations  []relationView           `json:"relations"`
	I18n       map[string]topicI18nView `json:"i18n"`
}

// topicI18nView is one language translation in the topic detail view.
type topicI18nView struct {
	Name     string `json:"name"`
	Sub      string `json:"sub"`
	Blurb    string `json:"blurb"`
	SeoKey   string `json:"seo_key"`
	SeoDes   string `json:"seo_des"`
	SeoTitle string `json:"seo_title"`
	Content  string `json:"content"`
	Type     string `json:"type"`
}

// toTopicView projects a service Detail into the wire view. extend/tags/
// relations/i18n are never null.
func toTopicView(d *topic.Detail) topicView {
	if d == nil {
		return topicView{}
	}
	extend := d.Extend
	if extend == nil {
		extend = map[string]string{}
	}
	rels := make([]relationView, 0, len(d.Relations))
	for _, r := range d.Relations {
		rels = append(rels, relationView{DstMid: r.DstMid, DstID: r.DstID})
	}
	return topicView{
		ID:         d.ID,
		Name:       d.Name,
		En:         d.En,
		Sub:        d.Sub,
		Status:     d.Status,
		Sort:       d.Sort,
		Letter:     d.Letter,
		Color:      d.Color,
		Tpl:        d.Tpl,
		MidScope:   d.MidScope,
		Pic:        d.Pic,
		PicThumb:   d.PicThumb,
		PicSlide:   d.PicSlide,
		SeoKey:     d.SeoKey,
		SeoDes:     d.SeoDes,
		SeoTitle:   d.SeoTitle,
		Blurb:      d.Blurb,
		Remarks:    d.Remarks,
		Level:      d.Level,
		Up:         d.Up,
		Down:       d.Down,
		Score:      d.Score,
		ScoreAll:   d.ScoreAll,
		ScoreNum:   d.ScoreNum,
		Hits:       d.Hits,
		HitsDay:    d.HitsDay,
		HitsWeek:   d.HitsWeek,
		HitsMonth:  d.HitsMonth,
		Content:    d.Content,
		Extend:     extend,
		HitsAt:     timePtr(d.HitsAt),
		MadeAt:     timePtr(d.MadeAt),
		CreatedAt:  d.CreatedAt.Format(timeLayout),
		UpdatedAt:  d.UpdatedAt.Format(timeLayout),
		RecycledAt: timePtr(d.RecycledAt),
		Tags:       tagsView(d.Tags),
		Relations:  rels,
		I18n:       i18nViews(d.I18n),
	}
}

func tagsView(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

func i18nViews(m map[string]topic.I18nEntry) map[string]topicI18nView {
	out := make(map[string]topicI18nView, len(m))
	for lang, e := range m {
		out[lang] = topicI18nView{Name: e.Name, Sub: e.Sub, Blurb: e.Blurb, SeoKey: e.SeoKey, SeoDes: e.SeoDes, SeoTitle: e.SeoTitle, Content: e.Content, Type: e.Type}
	}
	return out
}

// timePtr formats a nullable timestamp as a string, or nil for an absent
// timestamp (v11 detail emits the raw DB value: null stays null).
func timePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(timeLayout)
	return &s
}

// topicListItemView is the wire shape of one list row (v11
// TopicService::list's field subset).
type topicListItemView struct {
	ID         int32   `json:"id"`
	Name       string  `json:"name"`
	En         string  `json:"en"`
	Status     int8    `json:"status"`
	Sort       int32   `json:"sort"`
	Level      int8    `json:"level"`
	Pic        string  `json:"pic"`
	Hits       int64   `json:"hits"`
	HitsDay    int64   `json:"hits_day"`
	HitsWeek   int64   `json:"hits_week"`
	HitsMonth  int64   `json:"hits_month"`
	UpdatedAt  string  `json:"updated_at"`
	RecycledAt *string `json:"recycled_at"`
}

// toListItemView projects a service ListItem into the wire view.
func toListItemView(it topic.ListItem) topicListItemView {
	return topicListItemView{
		ID:         it.ID,
		Name:       it.Name,
		En:         it.En,
		Status:     it.Status,
		Sort:       it.Sort,
		Level:      it.Level,
		Pic:        it.Pic,
		Hits:       it.Hits,
		HitsDay:    it.HitsDay,
		HitsWeek:   it.HitsWeek,
		HitsMonth:  it.HitsMonth,
		UpdatedAt:  it.UpdatedAt.Format(timeLayout),
		RecycledAt: timePtr(it.RecycledAt),
	}
}

// ——— handlers ———

// List handles GET /admin/topics: the paginated topic list. Coarse point:
// topic.read. The v11 filter parameters (recycle/status/wd) and pagination
// (page/per_page) are validated here; an unknown query key or an illegal value
// is 422 validation_failed. The default scope excludes recycled rows
// (recycle=0).
func (a *TopicsApi) List(c *gin.Context) {
	if _, ok := a.authorized(c, topicListAction); !ok {
		return
	}
	f, page, perPage, ok := a.parseListQuery(c)
	if !ok {
		return
	}

	result, err := a.crud.List(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]topicListItemView, 0, len(result.Items))
	for _, it := range result.Items {
		items = append(items, toListItemView(it))
	}
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (result.Total + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       result.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// Show handles GET /admin/topics/:id: the single-topic detail. Coarse point:
// topic.read. A missing id returns 404 not_found.
func (a *TopicsApi) Show(c *gin.Context) {
	if _, ok := a.authorized(c, topicDetailAction); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	detail, err := a.crud.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toTopicView(detail), c)
}

// Create handles POST /admin/topics. Coarse point: topic.create. The body is
// decoded to raw JSON and handed to the service unchanged: the service
// reproduces v11 TopicService::save's unknown-key rejection and per-field
// rules (a missing/blank name → 422 validation_failed; topic has no type_id,
// so submitting type_id is an unknown key → 422 validation_failed; a relation
// whose dst_id misses the vod/art table → 422 validation_failed).
func (a *TopicsApi) Create(c *gin.Context) {
	if _, ok := a.authorized(c, topicCreateAction); !ok {
		return
	}
	in, ok := a.decodeInput(c)
	if !ok {
		return
	}
	created, err := a.crud.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toTopicView(created), c)
}

// Update handles PUT /admin/topics/:id (partial merge, v11 TopicService::
// update). Coarse point: topic.update. A missing or recycled id returns 404
// not_found; an illegal field returns 422 validation_failed.
func (a *TopicsApi) Update(c *gin.Context) {
	if _, ok := a.authorized(c, topicUpdateAction); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	in, ok := a.decodeInput(c)
	if !ok {
		return
	}
	updated, err := a.crud.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toTopicView(updated), c)
}

// Delete handles DELETE /admin/topics (physical delete of recycle-bin rows,
// v11 TopicService::delete → RecycleBinService). Coarse point: topic.delete.
// The body is {"ids":[...]} (1..1000 positive ints). If any id is an existing
// non-recycled row the whole batch is rejected with 422 topic_not_in_recycle;
// ids that do not exist are ignored. It returns {deleted: count}.
func (a *TopicsApi) Delete(c *gin.Context) {
	if _, ok := a.authorized(c, topicDeleteAction); !ok {
		return
	}
	ids, ok := a.idsBody(c)
	if !ok {
		return
	}
	count, err := a.recycle.Delete(c.Request.Context(), content.Topic, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": count}, c)
}

// Recycle handles POST /admin/topics/recycle (v11 TopicService::recycle →
// RecycleBinService): set recycled_at on each non-recycled row among ids.
// Coarse point: topic.update. It returns {updated: count}.
func (a *TopicsApi) Recycle(c *gin.Context) {
	if _, ok := a.authorized(c, topicRecycleAction); !ok {
		return
	}
	ids, ok := a.idsBody(c)
	if !ok {
		return
	}
	count, err := a.recycle.Recycle(c.Request.Context(), content.Topic, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": count}, c)
}

// Restore handles POST /admin/topics/restore (v11 TopicService::restore →
// RecycleBinService): clear recycled_at on each recycled row among ids. Coarse
// point: topic.update. It returns {updated: count}.
func (a *TopicsApi) Restore(c *gin.Context) {
	if _, ok := a.authorized(c, topicRestoreAction); !ok {
		return
	}
	ids, ok := a.idsBody(c)
	if !ok {
		return
	}
	count, err := a.recycle.Restore(c.Request.Context(), content.Topic, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"updated": count}, c)
}

// ——— permission gate ———

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *TopicsApi) authorized(c *gin.Context, action permissions.Action) (uint, bool) {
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

// writeServiceError maps the sentinel errors of the two service packages to
// the v11 machine codes and HTTP statuses: topic (validation_failed/not_found)
// and content/recyclebin (NotInRecycleError → topic_not_in_recycle). Anything
// else (storage failure, capability gap) is 500 internal_error.
func (a *TopicsApi) writeServiceError(c *gin.Context, err error) {
	// content/recyclebin RecycleBinService NotInRecycleError → <entity>_not_in_recycle.
	if code := content.NotInRecycleCode(err); code != "" {
		a.writeError(c, http.StatusUnprocessableEntity, code, "专题不在回收站")
		return
	}
	switch topic.Code(err) {
	case topic.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	case topic.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "专题不存在")
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
}

// invalid writes the 422 validation_failed envelope.
func (a *TopicsApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors cmsadmin.ConfigApi
// and the arts/websites slices).
func (a *TopicsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// ——— request parsing ———

// parseListQuery parses and validates the GET /admin/topics query parameters
// against v11 TopicListValidate + TopicListFilter. It returns the resolved
// service filter and pagination, or writes 422 and returns ok=false.
func (a *TopicsApi) parseListQuery(c *gin.Context) (topic.Filter, int, int, bool) {
	var f topic.Filter
	page, perPage := 1, 20

	// Unknown query keys are rejected (v11 TopicListFilter::fromArray's
	// allowed-keys gate); page/per_page are the controller-level params.
	for k := range c.Request.URL.Query() {
		switch k {
		case "page", "per_page", "recycle", "status", "wd":
		default:
			a.invalid(c)
			return f, page, perPage, false
		}
	}

	if raw, present := c.GetQuery("page"); present {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > pageMax {
			a.invalid(c)
			return f, page, perPage, false
		}
		page = v
	}
	if raw, present := c.GetQuery("per_page"); present {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > perPageMax {
			a.invalid(c)
			return f, page, perPage, false
		}
		perPage = v
	}
	if raw, present := c.GetQuery("recycle"); present && raw != "" {
		if raw != "0" && raw != "1" {
			a.invalid(c)
			return f, page, perPage, false
		}
		f.Recycle = raw == "1"
	}
	if raw, present := c.GetQuery("status"); present && raw != "" {
		v, ok := strictUintQuery(raw)
		if !ok || v > 1 {
			a.invalid(c)
			return f, page, perPage, false
		}
		s := int8(v)
		f.Status = &s
	}
	if raw, present := c.GetQuery("wd"); present {
		trimmed := strings.Trim(raw, " \t\n\r\x00\x0B")
		if utf8.RuneCountInString(trimmed) > maxWD || hasDisallowedChar(trimmed) {
			a.invalid(c)
			return f, page, perPage, false
		}
		f.Wd = trimmed
	}

	return f, page, perPage, true
}

// decodeInput decodes the request body into the service's raw-message Input
// (v11 TopicService::save's per-field rules run on the raw values). A
// malformed or non-object body is 422 validation_failed.
func (a *TopicsApi) decodeInput(c *gin.Context) (topic.Input, bool) {
	dec := json.NewDecoder(c.Request.Body)
	var raw map[string]json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		a.invalid(c)
		return nil, false
	}
	if raw == nil {
		raw = map[string]json.RawMessage{}
	}
	return topic.Input(raw), true
}

// idsBody parses and validates the DELETE/recycle/restore body {"ids":[...]}
// against v11 TopicIdsValidate: ids required, a JSON list (not an object) of
// 1..1000 strict positive ints within 1..4294967295. Unknown keys are ignored
// (v11 TopicIdsValidate declares no array_diff_key gate).
func (a *TopicsApi) idsBody(c *gin.Context) ([]int32, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		a.invalid(c)
		return nil, false
	}
	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return nil, false
	}
	arr, isList := raw.([]any)
	if !isList || len(arr) < 1 || len(arr) > maxIDs {
		a.invalid(c)
		return nil, false
	}
	ids := make([]int32, 0, len(arr))
	for _, e := range arr {
		n, isInt := intField(e)
		if !isInt || n < 1 || n > math.MaxInt32 {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, int32(n))
	}
	return ids, true
}

// idParam parses the :id path parameter as a positive int32. v11 constrains
// :id to `\d+`, so a non-numeric / empty / zero id never matches and surfaces
// as 404 not_found.
func (a *TopicsApi) idParam(c *gin.Context) (int32, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "专题不存在")
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 || n > math.MaxInt32 {
		a.writeError(c, http.StatusNotFound, "not_found", "专题不存在")
		return 0, false
	}
	return int32(n), true
}

// ——— value helpers ———

// strictUintQuery mirrors v11 TopicListFilter::isStrictUint on a query string:
// non-empty, all ASCII digits, no leading zero (except "0" itself).
func strictUintQuery(s string) (int64, bool) {
	if s == "" || !isDigits(s) {
		return 0, false
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// intField parses a JSON value as an exact integer (json.Number). ok=false when
// the value is not a JSON number or has a fractional part.
func intField(v any) (int64, bool) {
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

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for the wd
// single-line field: ASCII controls, Unicode line/paragraph separators and Cf
// format characters except ZWNJ/ZWJ/soft hyphen.
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}
