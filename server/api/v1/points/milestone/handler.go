// Package milestone is the HTTP adapter for the D18 后台签到里程碑 CRUD slice
// (v11 app/admin/controller/SignMilestone.php, reference/raw/routes.tsv
// 259-263, trace.tsv V36525/V36569/V36605/V36638/V36679). It maps the
// already-implemented milestone.AdminService (service/points/milestone/admin.go
// — List/Detail/Create/Update/Delete + PermissionPoints, S11804) to the
// /admin/sign/milestones route family:
//
//	GET    /admin/sign/milestones      List   (sign.read)
//	POST   /admin/sign/milestones      Create (sign.create) — 201
//	GET    /admin/sign/milestones/:id  Detail (sign.read)
//	PUT    /admin/sign/milestones/:id  Update (sign.update)
//	DELETE /admin/sign/milestones/:id  Delete (sign.delete)
//
// Permission points follow v11 route.php:770-778 — sign.read / sign.create /
// sign.update / sign.delete. The canonical Casbin (path, method) actions for
// those points are declared here and enforced against the actor's permission
// set before any service call, mirroring v11 AdminPermission. The adapter maps
// the service's sentinel errors to the v11 machine codes:
//
//	validation_failed      → 422
//	not_found              → 404
//	sign_milestone_in_use  → 422 (Go-side hardening: deleting a milestone still
//	                         referenced by sign_milestone_log is rejected)
//
// The response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin.ConfigApi and the classes/cards/cash slices. This file does not
// register routes into the global router (shared wiring stays with the
// integrator); InitMilestoneAdminRouter exposes the route group for mounting and
// tests. The sign.* permission points are likewise registered into
// permissions.DefaultCatalog() by the integrator (milestone.PermissionPoints
// returns the entries); this adapter only declares and enforces them.
package milestone

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	milestonesvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the sign.* permission points (v11 routes.tsv
// 259-263). A role holding a point carries exactly these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows.
var (
	signListAction   = permissions.Action{Path: "/admin/sign/milestones", Method: http.MethodGet}
	signCreateAction = permissions.Action{Path: "/admin/sign/milestones", Method: http.MethodPost}
	signDetailAction = permissions.Action{Path: "/admin/sign/milestones/:id", Method: http.MethodGet}
	signUpdateAction = permissions.Action{Path: "/admin/sign/milestones/:id", Method: http.MethodPut}
	signDeleteAction = permissions.Action{Path: "/admin/sign/milestones/:id", Method: http.MethodDelete}
)

// Pagination bounds, mirroring v11 Pagination (page ∈ [1, 1e9], per_page ∈
// [1, 100]; defaults 1/20).
const (
	pageMax        = 1000000000
	perPageMax     = 100
	defaultPage    = 1
	defaultPerPage = 20
)

// writableKeys is v11 SignMilestoneService::WRITABLE_KEYS: the fields a PUT may
// submit. The v11 controller rejects any body key outside this set (422), while
// POST silently ignores unknown keys (store() has no array_diff_key guard).
var writableKeys = map[string]bool{
	"name": true, "days": true, "points": true, "icon": true,
	"description": true, "sort": true, "status": true,
}

// MilestoneService is the minimal slice of milestonesvc.AdminService this
// adapter needs. A concrete *milestonesvc.AdminService satisfies it; defining
// the interface here keeps the adapter decoupled from the service's full
// surface and lets tests inject a spy for the error path.
type MilestoneService interface {
	List(ctx context.Context, status *int, page, perPage int) ([]milestonesvc.AdminMilestone, int, error)
	Detail(ctx context.Context, id int64) (*milestonesvc.AdminMilestone, error)
	Create(ctx context.Context, in milestonesvc.WriteInput) (*milestonesvc.AdminMilestone, error)
	Update(ctx context.Context, id int64, in milestonesvc.WriteInput) (*milestonesvc.AdminMilestone, error)
	Delete(ctx context.Context, id int64) error
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// MilestoneAdminApi is the HTTP adapter for the /admin/sign/milestones route
// family.
type MilestoneAdminApi struct {
	svc   MilestoneService
	actor ActorResolver
}

// NewMilestoneAdminApi builds the adapter. svc and actor are required: a nil
// actor forces default deny (403), and a nil svc is a programming error
// surfaced as 500 on first use.
func NewMilestoneAdminApi(svc MilestoneService, actor ActorResolver) *MilestoneAdminApi {
	return &MilestoneAdminApi{svc: svc, actor: actor}
}

// InitMilestoneAdminRouter mounts the /admin/sign/milestones route family
// (reference/raw/routes.tsv 259-263) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream;
// the relative path is "sign/milestones" so mounting under the shared
// "/admin" business group yields /admin/sign/milestones. It does not touch the
// global router (shared wiring stays with the integrator).
func InitMilestoneAdminRouter(group *gin.RouterGroup, api *MilestoneAdminApi) {
	group.GET("sign/milestones", api.List)
	group.POST("sign/milestones", api.Create)
	group.GET("sign/milestones/:id", api.Detail)
	group.PUT("sign/milestones/:id", api.Update)
	group.DELETE("sign/milestones/:id", api.Delete)
}

// milestoneDTO is the wire shape of one sign_milestone row (v11
// SignMilestoneService::format): id/name/days/points/icon/description/sort/
// status plus created_at/updated_at datetime strings.
type milestoneDTO struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Days        int    `json:"days"`
	Points      int64  `json:"points"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	Sort        int    `json:"sort"`
	Status      int    `json:"status"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func toDTO(m milestonesvc.AdminMilestone) milestoneDTO {
	return milestoneDTO{
		ID:          m.ID,
		Name:        m.Name,
		Days:        m.Days,
		Points:      m.Points,
		Icon:        m.Icon,
		Description: m.Description,
		Sort:        m.Sort,
		Status:      m.Status,
		CreatedAt:   m.CreatedAt,
		UpdatedAt:   m.UpdatedAt,
	}
}

// List handles GET /admin/sign/milestones: paginated (sort asc, days asc) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated), optionally narrowed to a single status ('0'/'1';
// absent or empty = no filter). Coarse point: sign.read.
func (a *MilestoneAdminApi) List(c *gin.Context) {
	if !a.authorized(c, signListAction) {
		return
	}
	status, page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}

	items, total, err := a.svc.List(c.Request.Context(), status, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	out := make([]milestoneDTO, 0, len(items))
	for _, it := range items {
		out = append(out, toDTO(it))
	}
	totalPages := 0
	if perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	response.OkWithData(gin.H{
		"items": out,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// Create handles POST /admin/sign/milestones: create one milestone. name/days/
// points are required; the service applies the v11 defaults for the optional
// fields (icon/description "", sort 0, status 1). A violation is 422
// validation_failed. On success it returns 201 with the full row (v11
// SignMilestone::store). Coarse point: sign.create.
func (a *MilestoneAdminApi) Create(c *gin.Context) {
	if !a.authorized(c, signCreateAction) {
		return
	}
	in, ok := a.writeInput(c, true)
	if !ok {
		return
	}
	created, err := a.svc.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{
		Code: response.SUCCESS,
		Data: toDTO(*created),
		Msg:  "成功",
	})
}

// Detail handles GET /admin/sign/milestones/:id. A missing id is 404 not_found
// (v11 SignMilestoneService::detail); a non-numeric id does not match the v11
// \d+ route and is likewise 404. Coarse point: sign.read.
func (a *MilestoneAdminApi) Detail(c *gin.Context) {
	if !a.authorized(c, signDetailAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	m, err := a.svc.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDTO(*m), c)
}

// Update handles PUT /admin/sign/milestones/:id: rewrite only the submitted
// fields (v11 `sceneUpdate` partial update). An empty body or an unknown key is
// 422 validation_failed (v11 `$data === []` + array_diff_key gate); an invalid
// field is 422; a missing id with a valid payload is 404 not_found. Coarse
// point: sign.update.
func (a *MilestoneAdminApi) Update(c *gin.Context) {
	if !a.authorized(c, signUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.writeInput(c, false)
	if !ok {
		return
	}
	updated, err := a.svc.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDTO(*updated), c)
}

// Delete handles DELETE /admin/sign/milestones/:id. A missing id is 404
// not_found and a still-referenced milestone (sign_milestone_log rows exist) is
// 422 sign_milestone_in_use (Go-side hardening; v11 deletes and leaves orphan
// claim logs, but the task contract requires the guard). On success it returns
// an empty data object (v11 ApiResponse::ok((object) [])). Coarse point:
// sign.delete.
func (a *MilestoneAdminApi) Delete(c *gin.Context) {
	if !a.authorized(c, signDeleteAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.svc.Delete(c.Request.Context(), id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *MilestoneAdminApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// listQuery parses the optional status filter and the page/per_page pagination,
// mirroring v11 Pagination + SignMilestone::index. status is optional (absent or
// empty = no filter); when present it must be exactly '0' or '1', else 422.
// page/per_page are validated to their v11 bounds, else 422. Unknown query keys
// are ignored (v11 index reads only page/per_page/status).
func (a *MilestoneAdminApi) listQuery(c *gin.Context) (status *int, page, perPage int, ok bool) {
	page, perPage = defaultPage, defaultPerPage
	if raw, present := c.GetQuery("status"); present && raw != "" {
		switch raw {
		case "0":
			v := milestonesvc.StatusDisabled
			status = &v
		case "1":
			v := milestonesvc.StatusEnabled
			status = &v
		default:
			a.invalid(c)
			return nil, 0, 0, false
		}
	}
	if raw, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > pageMax {
			a.invalid(c)
			return nil, 0, 0, false
		}
		page = n
	}
	if raw, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return nil, 0, 0, false
		}
		perPage = n
	}
	return status, page, perPage, true
}

// writeInput parses and type-checks the POST/PUT body. On create (requireBase)
// name/days/points must be present; unknown keys are ignored (v11 store has no
// array_diff_key guard). On update every field is optional but the body must be
// non-empty and free of unknown keys (v11 `$data === []` + array_diff_key
// gate). The value rules (name ≤100 runes, days ≥1, points ≥0, icon/description
// ≤255, status ∈ {0,1}) are enforced by the service; the adapter enforces the
// JSON shape and field types, mirroring v11 SignMilestoneWriteValidate's
// `string`/`integer` rules.
func (a *MilestoneAdminApi) writeInput(c *gin.Context, requireBase bool) (milestonesvc.WriteInput, bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return milestonesvc.WriteInput{}, false
	}

	var in milestonesvc.WriteInput

	if raw, present := body["name"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return milestonesvc.WriteInput{}, false
		}
		in.Name = &s
	}
	if raw, present := body["days"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return milestonesvc.WriteInput{}, false
		}
		v := int(n)
		in.Days = &v
	}
	if raw, present := body["points"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return milestonesvc.WriteInput{}, false
		}
		in.Points = &n
	}
	if raw, present := body["icon"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return milestonesvc.WriteInput{}, false
		}
		in.Icon = &s
	}
	if raw, present := body["description"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return milestonesvc.WriteInput{}, false
		}
		in.Description = &s
	}
	if raw, present := body["sort"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return milestonesvc.WriteInput{}, false
		}
		v := int(n)
		in.Sort = &v
	}
	if raw, present := body["status"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return milestonesvc.WriteInput{}, false
		}
		v := int(n)
		in.Status = &v
	}

	if requireBase {
		if in.Name == nil || in.Days == nil || in.Points == nil {
			a.invalid(c)
			return milestonesvc.WriteInput{}, false
		}
		return in, true
	}

	// Update: reject empty and unknown keys before the service's existence
	// check, mirroring v11 SignMilestone::update.
	for k := range body {
		if !writableKeys[k] {
			a.invalid(c)
			return milestonesvc.WriteInput{}, false
		}
	}
	if in.Name == nil && in.Days == nil && in.Points == nil &&
		in.Icon == nil && in.Description == nil && in.Sort == nil && in.Status == nil {
		a.invalid(c)
		return milestonesvc.WriteInput{}, false
	}
	return in, true
}

// pathID parses and validates the :id path parameter. v11 declares the route
// with pattern \d+, so a non-digit id does not match the route at all (404
// not_found, the framework 404 distinct from a missing row).
func (a *MilestoneAdminApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.notFound(c)
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.notFound(c)
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.notFound(c)
		return 0, false
	}
	return n, true
}

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so integer ids/points/days keep exactness). It returns (nil,
// false) for a malformed body or a non-object top level.
func decodeJSONObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

// intField parses a JSON value as an exact integer (json.Number). ok=false when
// the value is not a JSON number or has a fractional part (v11 `integer` rule).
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

// writeServiceError maps the milestone admin-service sentinel errors to the v11
// machine codes and HTTP statuses (validation_failed / sign_milestone_in_use →
// 422, not_found → 404). Any other error (storage failure, programming error)
// falls through to 500.
func (a *MilestoneAdminApi) writeServiceError(c *gin.Context, err error) {
	switch code := milestonesvc.AdminCode(err); code {
	case milestonesvc.CodeAdminNotFound:
		a.writeError(c, http.StatusNotFound, code, "签到里程碑不存在")
	case milestonesvc.CodeAdminValidation, milestonesvc.CodeSignMilestoneInUse:
		a.writeError(c, http.StatusUnprocessableEntity, code, messageFor(code))
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case milestonesvc.CodeAdminValidation:
		return "参数校验失败"
	case milestonesvc.CodeSignMilestoneInUse:
		return "该里程碑仍被签到记录引用，无法删除"
	default:
		return "内部错误"
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *MilestoneAdminApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, milestonesvc.CodeAdminValidation, "参数校验失败")
}

// notFound writes the 404 not_found envelope (route mismatch / missing row).
func (a *MilestoneAdminApi) notFound(c *gin.Context) {
	a.writeError(c, http.StatusNotFound, milestonesvc.CodeAdminNotFound, "签到里程碑不存在")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// classes/cards/cash slices).
func (a *MilestoneAdminApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
