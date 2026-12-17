// Package admin is the HTTP adapter for the D02 后台影片管理 slice (v11
// app/admin/controller/Vod.php index/show/store/update/destroy/recycle/restore/
// dedupe/batch/replaceFlag/posters, reference/raw/routes.tsv 234–274). It maps
// the already-implemented vod service slices to the /admin/vods route family:
//
//	GET    /admin/vods            List         (vod.read)
//	POST   /admin/vods            Create       (vod.create)
//	GET    /admin/vods/posters    Posters      (vod.read)
//	GET    /admin/vods/:id        Detail       (vod.read)
//	PUT    /admin/vods/:id        Update       (vod.update)
//	DELETE /admin/vods            Delete       (vod.delete)
//	POST   /admin/vods/recycle    Recycle      (vod.update)
//	POST   /admin/vods/restore    Restore      (vod.update)
//	POST   /admin/vods/dedupe     Dedupe       (vod.delete)
//	POST   /admin/vods/batch      Batch        (vod.update; 请求体 delete=true 时另需 vod.delete)
//	POST   /admin/vods/replace-flag ReplaceFlag (vod.update)
//
// The business rules all live in the reused service slices; this adapter only
// performs the v11 controller-level duties: resolve the actor, enforce the
// coarse permission point before any service call, map the request DTO onto the
// service inputs, and map the service sentinel errors to HTTP (422/404). The
// permission point annotations below mirror the v11 route middleware exactly
// (app/admin/route/route.php:238–274); the concrete permission-point catalog
// registration (vod.* into Casbin) and the JWT + permission middleware stay
// with the integrator, as does the production GORM store wiring for the read
// (query) and dedupe slices (their Store adapters do not exist yet — see the
// "not wired" note at the bottom).
//
// This file does not register routes into the global router; InitAdminVodRouter
// exposes the route group for mounting and tests.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/batch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/batchapply"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/query"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/replaceflag"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// the vod.* points in v11 app/admin/route/route.php:238–274. A role holding a
// point carries exactly these (path, method) policies; the super-admin Wildcard
// authorizes all of them via Set.Allows.
var (
	vodActionList        = permissions.Action{Path: "/admin/vods", Method: http.MethodGet}
	vodActionCreate      = permissions.Action{Path: "/admin/vods", Method: http.MethodPost}
	vodActionDetail      = permissions.Action{Path: "/admin/vods/:id", Method: http.MethodGet}
	vodActionUpdate      = permissions.Action{Path: "/admin/vods/:id", Method: http.MethodPut}
	vodActionDelete      = permissions.Action{Path: "/admin/vods", Method: http.MethodDelete}
	vodActionRecycle     = permissions.Action{Path: "/admin/vods/recycle", Method: http.MethodPost}
	vodActionRestore     = permissions.Action{Path: "/admin/vods/restore", Method: http.MethodPost}
	vodActionDedupe      = permissions.Action{Path: "/admin/vods/dedupe", Method: http.MethodPost}
	vodActionBatch       = permissions.Action{Path: "/admin/vods/batch", Method: http.MethodPost}
	vodActionReplaceFlag = permissions.Action{Path: "/admin/vods/replace-flag", Method: http.MethodPost}
	vodActionPosters     = permissions.Action{Path: "/admin/vods/posters", Method: http.MethodGet}
)

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation; tests
// supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Writer is the vod write slice this adapter needs (create/update). A concrete
// *entity.VodService satisfies it.
type Writer interface {
	Create(ctx context.Context, in entity.VodInput) (*entity.Vod, error)
	Update(ctx context.Context, id uint32, in entity.VodInput) (*entity.Vod, error)
}

// BatchApplier is the vod batch orchestration slice this adapter needs
// (recycle/restore/delete and the ids-mode batch actions all dispatch through
// Apply, which also owns the ids/filter/action validation). A concrete
// *batchapply.Service satisfies it.
type BatchApplier interface {
	Apply(ctx context.Context, req batch.Request) (batchapply.Result, error)
}

// Reader is the vod admin read slice this adapter needs (list/detail/posters).
// A concrete *query.VodService satisfies it.
type Reader interface {
	List(ctx context.Context, filter query.Filter, page, perPage int, order string, repeat bool) (*query.ListResult, error)
	Detail(ctx context.Context, id uint32) (*query.Detail, error)
	Posters(ctx context.Context, filter string, page, perPage int) (*query.PostersResult, error)
}

// FlagReplacer is the vod replace-flag slice this adapter needs. A concrete
// *replaceflag.Service satisfies it.
type FlagReplacer interface {
	Replace(ctx context.Context, p replaceflag.Parsed) (replaceflag.Result, error)
}

// Deduper is the vod duplicate-name physical-delete slice this adapter needs.
// A concrete *dedupe.Service satisfies it.
type Deduper interface {
	DeleteDuplicates(ctx context.Context, retain string) (int, error)
}

// VodAdminApi is the HTTP adapter for the /admin/vods family.
type VodAdminApi struct {
	writer Writer
	batch  BatchApplier
	reader Reader
	flag   FlagReplacer
	dedupe Deduper
	actor  ActorResolver
}

// NewVodAdminApi builds the adapter. writer/batch/reader/flag/dedupe are
// required (a nil one is a programming error, panicking here exactly like the
// openapp/cards adapters do for their core service). actor may be nil to deny
// every request (default deny).
func NewVodAdminApi(writer Writer, batch BatchApplier, reader Reader, flag FlagReplacer, dedupe Deduper, actor ActorResolver) *VodAdminApi {
	if writer == nil || batch == nil || reader == nil || flag == nil || dedupe == nil {
		panic("vod/admin: nil service (writer/batch/reader/flag/dedupe are all required)")
	}
	return &VodAdminApi{writer: writer, batch: batch, reader: reader, flag: flag, dedupe: dedupe, actor: actor}
}

// InitAdminVodRouter mounts the /admin/vods route family (reference/raw/
// routes.tsv 234–274) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream. Static
// sub-paths (posters/recycle/restore/dedupe/batch/replace-flag) are declared
// before the :id param route so gin's static-over-param precedence is explicit.
func InitAdminVodRouter(group *gin.RouterGroup, api *VodAdminApi) {
	group.GET("vods", api.List)
	group.POST("vods", api.Create)
	group.GET("vods/posters", api.Posters)
	group.GET("vods/:id", api.Detail)
	group.PUT("vods/:id", api.Update)
	group.DELETE("vods", api.Delete)
	group.POST("vods/recycle", api.Recycle)
	group.POST("vods/restore", api.Restore)
	group.POST("vods/dedupe", api.Dedupe)
	group.POST("vods/batch", api.Batch)
	group.POST("vods/replace-flag", api.ReplaceFlag)
}

// ==================================================================
// Read endpoints.
// ==================================================================

// List handles GET /admin/vods. Coarse point: vod.read. Query params split into
// page/per_page/order/repeat (VodListValidate) and the rest (the filter
// whitelist via query.NewFilter); both are then re-validated by the service.
func (a *VodAdminApi) List(c *gin.Context) {
	if !a.authorized(c, vodActionList) {
		return
	}
	filter, page, perPage, order, repeat, ok := a.listQuery(c)
	if !ok {
		return
	}
	result, err := a.reader.List(c.Request.Context(), filter, page, perPage, order, repeat)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{
		"items": result.Items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       result.Total,
			"total_pages": totalPages(result.Total, perPage),
		},
	}, c)
}

// Posters handles GET /admin/vods/posters (issue #776). Coarse point: vod.read.
func (a *VodAdminApi) Posters(c *gin.Context) {
	if !a.authorized(c, vodActionPosters) {
		return
	}
	filter, page, perPage, ok := a.postersQuery(c)
	if !ok {
		return
	}
	result, err := a.reader.Posters(c.Request.Context(), filter, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{
		"items": result.Items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       result.Total,
			"total_pages": totalPages(result.Total, perPage),
		},
		"recommended_count": result.RecommendedCount,
	}, c)
}

// Detail handles GET /admin/vods/:id (main row + split tables). Coarse point:
// vod.read.
func (a *VodAdminApi) Detail(c *gin.Context) {
	if !a.authorized(c, vodActionDetail) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	detail, err := a.reader.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(detail, c)
}

// ==================================================================
// Write endpoints.
// ==================================================================

// Create handles POST /admin/vods. Coarse point: vod.create. The body is the
// vod upsert DTO (strict unknown-key rejection; the service re-validates every
// domain rule, e.g. type_id mid=1, name non-empty, the publish preconditions).
func (a *VodAdminApi) Create(c *gin.Context) {
	if !a.authorized(c, vodActionCreate) {
		return
	}
	in, ok := a.bindUpsert(c)
	if !ok {
		return
	}
	vod, err := a.writer.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(vod, c)
}

// Update handles PUT /admin/vods/:id (partial patch). Coarse point: vod.update.
func (a *VodAdminApi) Update(c *gin.Context) {
	if !a.authorized(c, vodActionUpdate) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.bindUpsert(c)
	if !ok {
		return
	}
	vod, err := a.writer.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(vod, c)
}

// Delete handles DELETE /admin/vods (physical delete, recycle-bin only). Coarse
// point: vod.delete. The body is {ids:[...]}; any non-recycled id rejects the
// whole batch with vod_not_in_recycle (via the reused delete cascade).
func (a *VodAdminApi) Delete(c *gin.Context) {
	if !a.authorized(c, vodActionDelete) {
		return
	}
	a.applySingleOp(c, "delete", "deleted")
}

// Recycle handles POST /admin/vods/recycle. Coarse point: vod.update.
func (a *VodAdminApi) Recycle(c *gin.Context) {
	if !a.authorized(c, vodActionRecycle) {
		return
	}
	a.applySingleOp(c, "recycle", "updated")
}

// Restore handles POST /admin/vods/restore. Coarse point: vod.update.
func (a *VodAdminApi) Restore(c *gin.Context) {
	if !a.authorized(c, vodActionRestore) {
		return
	}
	a.applySingleOp(c, "restore", "updated")
}

// applySingleOp handles the {ids} + single exclusive action endpoints
// (recycle/restore/delete). It reuses batch.Apply so the ids validation
// (VodIdsValidate-equivalent normalizeBatchIds) and the delete cascade's
// recycle-bin gate are shared with the batch endpoint rather than re-encoded.
// respKey mirrors v11: recycle/restore return {updated}, delete returns
// {deleted}.
func (a *VodAdminApi) applySingleOp(c *gin.Context, op, respKey string) {
	idsRaw, ok := a.bindIDsBody(c)
	if !ok {
		return
	}
	req := batch.Request{
		"ids": idsRaw,
		op:    json.RawMessage("true"),
	}
	result, err := a.batch.Apply(c.Request.Context(), req)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{respKey: result.Updated}, c)
}

// Dedupe handles POST /admin/vods/dedupe (issue #254). Coarse point:
// vod.delete. The body is {retain?: "min"|"max"} (default min); unknown keys
// are 422 and the retain value is validated by the reused service.
func (a *VodAdminApi) Dedupe(c *gin.Context) {
	if !a.authorized(c, vodActionDedupe) {
		return
	}
	raw, ok := a.bindRawMap(c)
	if !ok {
		return
	}
	for k := range raw {
		if k != "retain" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
	}
	retain := "min"
	if v, ok := raw["retain"]; ok && !isJSONNull(v) {
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
		retain = s
	}
	deleted, err := a.dedupe.DeleteDuplicates(c.Request.Context(), retain)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// Batch handles POST /admin/vods/batch (阶段 2C). The route point is
// vod.update; a request whose `delete` key is exactly JSON true additionally
// requires vod.delete (v11 DispatchesContentBatch dynamic permission). ids mode
// runs synchronously via batch.Apply; filter mode (async 16-jobs) is not wired
// here and surfaces as vod_batch_filter_async (501) rather than a fake task.
func (a *VodAdminApi) Batch(c *gin.Context) {
	set, ok := a.resolveActor(c)
	if !ok {
		return
	}
	if !set.Allows(vodActionBatch) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	raw, ok := a.bindRawMap(c)
	if !ok {
		return
	}
	req := batch.Request(raw)
	if batchDeleteRequested(req) && !set.Allows(vodActionDelete) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	result, err := a.batch.Apply(c.Request.Context(), req)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(result, c)
}

// ReplaceFlag handles POST /admin/vods/replace-flag. Coarse point: vod.update.
// The body is {old, new, scope?}; the reused replaceflag.Validate enforces the
// unknown-key/required/normalize/old==new/scope rules and the service applies
// the exact flag replacement in both source tables.
func (a *VodAdminApi) ReplaceFlag(c *gin.Context) {
	if !a.authorized(c, vodActionReplaceFlag) {
		return
	}
	raw, ok := a.bindRawMap(c)
	if !ok {
		return
	}
	p, err := replaceflag.Validate(replaceflag.Request(raw))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	result, err := a.flag.Replace(c.Request.Context(), *p)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(result, c)
}

// ==================================================================
// Upsert DTO mapping.
// ==================================================================

// upsertPayload is the strict create/update request DTO. The scalar fields are
// pointers so an absent key (nil → not submitted) is distinguishable from a
// present value; play_sources/down_sources/plots are raw JSON (nil → not
// submitted, non-nil → full replace, validated by the service); persons/i18n
// use nil-vs-empty-slice to keep the same not-submitted vs full-replace
// distinction. The allowed key set is exactly the entity.VodInput field set the
// write slice currently supports — the wider v11 vod column set (sub/en/pic/
// level/…) is not yet in entity.VodInput and is therefore rejected as an
// unknown key rather than silently dropped.
type upsertPayload struct {
	TypeID      *uint16         `json:"type_id"`
	Name        *string         `json:"name"`
	Status      *int            `json:"status"`
	AuditRemark *string         `json:"audit_remark"`
	PublishedAt *optTime        `json:"published_at"`
	PlaySources json.RawMessage `json:"play_sources"`
	DownSources json.RawMessage `json:"down_sources"`
	Plots       json.RawMessage `json:"plots"`
	Persons     []personPayload `json:"persons"`
	I18n        []i18nPayload   `json:"i18n"`
}

// personPayload is the snake_case wire shape of one vod_person row (the entity
// model carries no JSON tags, so the adapter owns the wire shape).
type personPayload struct {
	Role uint8  `json:"role"`
	Name string `json:"name"`
	Sort uint16 `json:"sort"`
}

// i18nPayload is the snake_case wire shape of one vod_i18n row.
type i18nPayload struct {
	Lang    string `json:"lang"`
	Name    string `json:"name"`
	Sub     string `json:"sub"`
	Blurb   string `json:"blurb"`
	Remarks string `json:"remarks"`
	Content string `json:"content"`
	Status  uint8  `json:"status"`
	Source  string `json:"source"`
}

// upsertKeys is the create/update body whitelist (v11 ALLOWED_*_KEYS subset
// that entity.VodInput supports).
var upsertKeys = []string{
	"type_id", "name", "status", "audit_remark", "published_at",
	"play_sources", "down_sources", "plots", "persons", "i18n",
}

func isUpsertKey(k string) bool {
	for _, a := range upsertKeys {
		if k == a {
			return true
		}
	}
	return false
}

// toInput maps the wire DTO onto the entity.VodInput the write slice consumes.
func (p upsertPayload) toInput() entity.VodInput {
	in := entity.VodInput{
		TypeID:      p.TypeID,
		Name:        p.Name,
		Status:      p.Status,
		AuditRemark: p.AuditRemark,
		PlaySources: p.PlaySources,
		DownSources: p.DownSources,
		Plots:       p.Plots,
	}
	if p.PublishedAt != nil && p.PublishedAt.set {
		t := p.PublishedAt.t
		in.PublishedAt = &t
	}
	if p.Persons != nil {
		in.Persons = make([]entity.Person, len(p.Persons))
		for i, pp := range p.Persons {
			in.Persons[i] = entity.Person{Role: pp.Role, Name: pp.Name, Sort: pp.Sort}
		}
	}
	if p.I18n != nil {
		in.I18n = make([]entity.I18nEntry, len(p.I18n))
		for i, ip := range p.I18n {
			in.I18n[i] = entity.I18nEntry{
				Lang:    ip.Lang,
				Name:    ip.Name,
				Sub:     ip.Sub,
				Blurb:   ip.Blurb,
				Remarks: ip.Remarks,
				Content: ip.Content,
				Status:  ip.Status,
				Source:  ip.Source,
			}
		}
	}
	return in
}

// optTime decodes the v11 published_at wire shape: a 'Y-m-d H:i:s' string (or
// ISO/RFC3339/date variants), or JSON null/empty (treated as "not submitted",
// matching the entity.VodInput nil-pointer merge semantics).
type optTime struct {
	set bool
	t   time.Time
}

func (o *optTime) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "null" || s == `""` {
		o.set = false
		o.t = time.Time{}
		return nil
	}
	var str string
	if err := json.Unmarshal(data, &str); err != nil {
		return errors.New("published_at must be a string")
	}
	t, err := parsePublishedAt(str)
	if err != nil {
		return err
	}
	o.set = true
	o.t = t
	return nil
}

// parsePublishedAt accepts the v11 'Y-m-d H:i:s' shape and common ISO forms.
func parsePublishedAt(s string) (time.Time, error) {
	layouts := []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		time.RFC3339,
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("unparseable published_at")
}

// ==================================================================
// Binding helpers.
// ==================================================================

// bindUpsert reads the create/update body, rejects unknown keys and explicit
// JSON null for the scalar fields, then maps the DTO onto entity.VodInput.
func (a *VodAdminApi) bindUpsert(c *gin.Context) (entity.VodInput, bool) {
	var in entity.VodInput
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	for k := range raw {
		if !isUpsertKey(k) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return in, false
		}
	}
	// The scalar pointer fields reject an explicit JSON null (v11 strict type
	// checks); published_at (optTime) and the raw JSON fields carry their own
	// null semantics.
	for _, k := range []string{"type_id", "name", "status", "audit_remark"} {
		if v, ok := raw[k]; ok && isJSONNull(v) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return in, false
		}
	}
	var p upsertPayload
	if err := json.Unmarshal(data, &p); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return in, false
	}
	return p.toInput(), true
}

// bindIDsBody reads a {ids:[...]} body, rejecting any key other than ids and a
// missing/null ids. The ids value is returned raw so the batch validator can
// apply the VodIdsValidate-equivalent rules.
func (a *VodAdminApi) bindIDsBody(c *gin.Context) (json.RawMessage, bool) {
	raw, ok := a.bindRawMap(c)
	if !ok {
		return nil, false
	}
	for k := range raw {
		if k != "ids" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false
		}
	}
	idsRaw, ok := raw["ids"]
	if !ok || isJSONNull(idsRaw) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return idsRaw, true
}

// bindRawMap reads the request body exactly once and decodes it as a JSON
// object, rejecting a non-object body (array/scalar/null). The service-level
// unknown-key/validation rules run afterwards.
func (a *VodAdminApi) bindRawMap(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return raw, true
}

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// batchDeleteRequested reports whether the batch body's `delete` key is exactly
// JSON true (v11 `($data['delete'] ?? null) === true`).
func batchDeleteRequested(req batch.Request) bool {
	raw, ok := req["delete"]
	return ok && bytes.Equal(bytes.TrimSpace(raw), []byte("true"))
}

// listQuery parses the GET /admin/vods query into the page/per_page/order/
// repeat arguments and the filter map (everything else). page/per_page/order/
// repeat are removed before the filter whitelist runs (v11 Vod::index unsets
// them); page/per_page are parsed as ints, order defaults to updated_at, repeat
// accepts exactly 0/1, and the remaining keys go through query.NewFilter.
func (a *VodAdminApi) listQuery(c *gin.Context) (query.Filter, int, int, string, bool, bool) {
	q := c.Request.URL.Query()
	raw := make(map[string]any, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			raw[k] = vs[0]
		}
	}

	page, perPage := 1, 20
	order := "updated_at"
	repeat := false

	if v, ok := raw["page"]; ok {
		delete(raw, "page")
		n, err := strconv.Atoi(v.(string))
		if err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return query.Filter{}, 0, 0, "", false, false
		}
		page = n
	}
	if v, ok := raw["per_page"]; ok {
		delete(raw, "per_page")
		n, err := strconv.Atoi(v.(string))
		if err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return query.Filter{}, 0, 0, "", false, false
		}
		perPage = n
	}
	if v, ok := raw["order"]; ok {
		delete(raw, "order")
		order = v.(string)
	}
	if v, ok := raw["repeat"]; ok {
		delete(raw, "repeat")
		switch v.(string) {
		case "0":
		case "1":
			repeat = true
		default:
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return query.Filter{}, 0, 0, "", false, false
		}
	}

	filter, err := query.NewFilter(raw)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return query.Filter{}, 0, 0, "", false, false
	}
	return filter, page, perPage, order, repeat, true
}

// postersQuery parses GET /admin/vods/posters: filter (default all) and
// page/per_page (defaults 1/40). The service re-validates the filter enum and
// the per_page 1..200 bound.
func (a *VodAdminApi) postersQuery(c *gin.Context) (string, int, int, bool) {
	filter := c.Query("filter")
	if filter == "" {
		filter = "all"
	}
	page, perPage := 1, 40
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return "", 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return "", 0, 0, false
		}
		perPage = n
	}
	return filter, page, perPage, true
}

// pathID parses and validates the :id path parameter (positive uint32, the
// vod.id column width).
func (a *VodAdminApi) pathID(c *gin.Context) (uint32, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return uint32(n), true
}

// totalPages mirrors v11 ApiResponse::paginated total_pages.
func totalPages(total, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return (total + perPage - 1) / perPage
}

// ==================================================================
// Permission + error mapping.
// ==================================================================

// resolveActor resolves the actor's permission set once. A nil actor or a nil
// set denies the request; a Resolve error maps to 401.
func (a *VodAdminApi) resolveActor(c *gin.Context) (*permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return nil, false
	}
	if set == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	return set, true
}

// authorized runs the coarse permission-point check before any service call, so
// a denied request never reaches the store (权限拒绝不查库).
func (a *VodAdminApi) authorized(c *gin.Context, action permissions.Action) bool {
	set, ok := a.resolveActor(c)
	if !ok {
		return false
	}
	if !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	return true
}

// resolveCode resolves the machine code across every reused service's error
// type: batchapply.Code (validation/conflict/not-in-recycle/precondition/
// async), entity.CodeOf (validation/type/not_found/precondition), query.Code,
// replaceflag.ValidationCode and dedupe.Code. Unknown errors yield "".
func resolveCode(err error) string {
	if err == nil {
		return ""
	}
	if c := batchapply.Code(err); c != "" {
		return c
	}
	if c := entity.CodeOf(err); c != "" {
		return c
	}
	if c := query.Code(err); c != "" {
		return c
	}
	if c := replaceflag.ValidationCode(err); c != "" {
		return c
	}
	if c := dedupe.Code(err); c != "" {
		return c
	}
	return ""
}

// httpStatusForCode maps a machine code to its v11 HTTP status (ErrorCode.php
// state-mapping rows: validation_failed/vod_* 422, not_found 404). The three
// not-yet-wired batch codes map to 501 rather than a fake success.
func httpStatusForCode(code string) int {
	switch code {
	case "not_found":
		return http.StatusNotFound
	case "vod_batch_filter_async", "vod_batch_replace_op", "vod_batch_set_tags":
		return http.StatusNotImplemented
	default:
		return http.StatusUnprocessableEntity
	}
}

// msgForCode returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.* entries, first language only).
func msgForCode(code string) string {
	switch code {
	case "not_found":
		return "影片不存在"
	case "validation_failed":
		return "参数校验失败"
	case "vod_type_invalid":
		return "分类不合法"
	case "vod_reject_remark_required":
		return "驳回必须填写驳回备注"
	case "vod_publish_time_required":
		return "定时发布必须填写发布时间"
	case "vod_publish_time_future":
		return "定时发布时间必须晚于当前时间"
	case "vod_not_in_recycle":
		return "存在未回收的影片"
	case "vod_batch_target_invalid":
		return "批量操作目标不合法"
	case "vod_batch_op_required":
		return "批量操作缺少操作类型"
	case "vod_batch_op_conflict":
		return "批量操作冲突"
	case "vod_batch_too_many":
		return "批量删除数量过多"
	case "vod_batch_filter_async", "vod_batch_replace_op", "vod_batch_set_tags":
		return "该批量操作尚未接线"
	default:
		return "内部错误"
	}
}

// writeServiceError maps a reused-service error to a v11 machine code and HTTP
// status. The message is fixed and generic — the underlying error text is never
// echoed, so no internal detail leaks into the response or the logs.
func (a *VodAdminApi) writeServiceError(c *gin.Context, err error) {
	code := resolveCode(err)
	if code == "" {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	a.writeError(c, httpStatusForCode(code), code, msgForCode(code))
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors cmsadmin/openapp/
// collect adapters).
func (a *VodAdminApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
