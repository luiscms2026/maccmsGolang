// Package taskadmin is the HTTP adapter for the D18 任务/任务记录后台 CRUD slice
// (v11 app/admin/controller/Task.php + TaskLog.php, app/admin/route/route.php
// 747-764, reference/raw/trace.tsv V35721/V35776/V35819/V35852/V35900/V35930/
// V36000). It maps the already-implemented taskadmin.AdminService
// (service/points/taskadmin/admin.go — List/Detail/Create/Update/Delete +
// PermissionPoints, S81804) and taskadmin.LogService (log.go — List/Delete) to
// the /admin route family:
//
//	GET    /admin/tasks      List   (task.read)
//	POST   /admin/tasks      Create (task.create) — 201
//	GET    /admin/tasks/:id  Detail (task.read)
//	PUT    /admin/tasks/:id  Update (task.update)
//	DELETE /admin/tasks/:id  Delete (task.delete)
//	GET    /admin/task-logs  Log List   (task_log.read)
//	DELETE /admin/task-logs  Log Delete (task_log.delete) — {ids: int[]}
//
// Permission points follow v11 route.php:747-764 — task.read / task.create /
// task.update / task.delete / task_log.read / task_log.delete. The canonical
// Casbin (path, method) actions for those points are declared here and enforced
// against the actor's permission set before any service call, mirroring v11
// AdminPermission. The adapter maps the service's sentinel errors to the v11
// machine codes:
//
//	validation_failed       → 422
//	not_found               → 404
//	task_action_duplicate   → 422 (task.uk_action collision on create/update)
//	task_in_use             → 422 (Go-side hardening: deleting a task still
//	                           referenced by task_log is rejected)
//
// The response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin.ConfigApi and the milestone admin slice. This file does not
// register routes into the global router (shared wiring stays with the
// integrator); InitAdminRouter exposes the route group for mounting and tests.
// The task.* / task_log.* permission points are likewise registered into
// permissions.DefaultCatalog() by the integrator (taskadmin.PermissionPoints
// returns the entries); this adapter only declares and enforces them.
package taskadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	taskadminsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/taskadmin"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the task.* / task_log.* permission points
// (v11 routes.tsv 747-764). A role holding a point carries exactly these
// (path, method) policies; the super-admin Wildcard authorizes all of them via
// Set.Allows.
var (
	taskListAction      = permissions.Action{Path: "/admin/tasks", Method: http.MethodGet}
	taskCreateAction    = permissions.Action{Path: "/admin/tasks", Method: http.MethodPost}
	taskDetailAction    = permissions.Action{Path: "/admin/tasks/:id", Method: http.MethodGet}
	taskUpdateAction    = permissions.Action{Path: "/admin/tasks/:id", Method: http.MethodPut}
	taskDeleteAction    = permissions.Action{Path: "/admin/tasks/:id", Method: http.MethodDelete}
	taskLogListAction   = permissions.Action{Path: "/admin/task-logs", Method: http.MethodGet}
	taskLogDeleteAction = permissions.Action{Path: "/admin/task-logs", Method: http.MethodDelete}
)

// Pagination bounds, mirroring v11 TaskListValidate / AdminTaskLogsListValidate
// (page ∈ [1, +∞), per_page ∈ [1, 100]; defaults 1/20).
const (
	perPageMax     = 100
	defaultPage    = 1
	defaultPerPage = 20
)

// logListKnownKeys is the v11 TaskLog::index LIST_KNOWN_KEYS set: the only
// query keys the task-log list accepts. Any key outside this set is rejected
// validation_failed (v11 `array_diff_key($query, self::LIST_KNOWN_KEYS) !== []`
// → 422). The task list (Task::index) has no such guard and ignores unknown
// keys, so only the log list enforces it.
var logListKnownKeys = map[string]bool{
	"user_id": true, "task_id": true, "status": true,
	"from": true, "to": true, "page": true, "per_page": true,
}

// TaskAdminService is the minimal slice of taskadminsvc.AdminService this
// adapter needs. A concrete *taskadminsvc.AdminService satisfies it; defining
// the interface here keeps the adapter decoupled from the service's full
// surface and lets tests inject a spy for the error path.
type TaskAdminService interface {
	List(ctx context.Context, f taskadminsvc.TaskFilter, page, perPage int) ([]taskadminsvc.AdminTask, int, error)
	Detail(ctx context.Context, id int64) (*taskadminsvc.AdminTask, error)
	Create(ctx context.Context, in taskadminsvc.WriteInput) (*taskadminsvc.AdminTask, error)
	Update(ctx context.Context, id int64, in taskadminsvc.WriteInput) (*taskadminsvc.AdminTask, error)
	Delete(ctx context.Context, id int64) error
}

// TaskLogService is the minimal slice of taskadminsvc.LogService this adapter
// needs. A concrete *taskadminsvc.LogService satisfies it.
type TaskLogService interface {
	List(ctx context.Context, f taskadminsvc.LogFilter, page, perPage int) ([]taskadminsvc.AdminTaskLog, int, error)
	Delete(ctx context.Context, ids []int64) (int, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// AdminApi is the HTTP adapter for the /admin/tasks + /admin/task-logs route
// families.
type AdminApi struct {
	tasks TaskAdminService
	logs  TaskLogService
	actor ActorResolver
}

// NewAdminApi builds the adapter. tasks and logs are required (a nil value is a
// programming error that will surface as a 500/panic on first authorized use);
// actor may be nil to deny every request (403, default deny).
func NewAdminApi(tasks TaskAdminService, logs TaskLogService, actor ActorResolver) *AdminApi {
	return &AdminApi{tasks: tasks, logs: logs, actor: actor}
}

// InitAdminRouter mounts the /admin/tasks and /admin/task-logs route families
// (reference/raw/routes.tsv 747-764) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream;
// the relative paths are "tasks"/"task-logs" so mounting under the shared
// "/admin" business group yields /admin/tasks and /admin/task-logs. It does not
// touch the global router (shared wiring stays with the integrator).
func InitAdminRouter(group *gin.RouterGroup, api *AdminApi) {
	group.GET("tasks", api.ListTasks)
	group.POST("tasks", api.CreateTask)
	group.GET("tasks/:id", api.DetailTask)
	group.PUT("tasks/:id", api.UpdateTask)
	group.DELETE("tasks/:id", api.DeleteTask)
	group.GET("task-logs", api.ListLogs)
	group.DELETE("task-logs", api.DeleteLogs)
}

// i18nDTO is the wire shape of one task_i18n translation entry
// (v11 TaskService::I18N_FIELDS = ['name', 'description']).
type i18nDTO struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// taskListDTO is the wire shape of one task row in the admin list (v11
// TaskService::format — adminList carries no i18n, so the field is absent from
// this shape entirely).
type taskListDTO struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Type        int    `json:"type"`
	Action      string `json:"action"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	Points      int64  `json:"points"`
	Target      int64  `json:"target"`
	Sort        int    `json:"sort"`
	Status      int    `json:"status"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// taskDetailDTO is the wire shape of one task row in detail / create / update
// (v11 TaskService::adminDetail「含译文」). I18n is always emitted — an empty
// object when the task has no translation yet — because v11 adminDetail returns
// `'i18n' => (object) …` unconditionally (TaskService.php:325). It must not use
// omitempty, or an empty translations map would be dropped and the frontend
// would read `data.i18n` as undefined, breaking the v11 response contract.
type taskDetailDTO struct {
	ID          int64              `json:"id"`
	Name        string             `json:"name"`
	Type        int                `json:"type"`
	Action      string             `json:"action"`
	Icon        string             `json:"icon"`
	Description string             `json:"description"`
	Points      int64              `json:"points"`
	Target      int64              `json:"target"`
	Sort        int                `json:"sort"`
	Status      int                `json:"status"`
	CreatedAt   string             `json:"created_at"`
	UpdatedAt   string             `json:"updated_at"`
	I18n        map[string]i18nDTO `json:"i18n"`
}

// toTaskListDTO maps a service AdminTask to the list wire shape (no i18n).
func toTaskListDTO(t taskadminsvc.AdminTask) taskListDTO {
	return taskListDTO{
		ID:          t.ID,
		Name:        t.Name,
		Type:        t.Type,
		Action:      t.Action,
		Icon:        t.Icon,
		Description: t.Description,
		Points:      t.Points,
		Target:      t.Target,
		Sort:        t.Sort,
		Status:      t.Status,
		CreatedAt:   t.CreatedAt,
		UpdatedAt:   t.UpdatedAt,
	}
}

// toTaskDetailDTO maps a service AdminTask to the detail wire shape. I18n is
// always a non-nil map (empty when the task has no translations), so the JSON
// always carries "i18n" — matching v11 adminDetail's unconditional object.
func toTaskDetailDTO(t taskadminsvc.AdminTask) taskDetailDTO {
	i18n := make(map[string]i18nDTO, len(t.I18n))
	for lang, text := range t.I18n {
		i18n[lang] = i18nDTO{Name: text.Name, Description: text.Description}
	}
	return taskDetailDTO{
		ID:          t.ID,
		Name:        t.Name,
		Type:        t.Type,
		Action:      t.Action,
		Icon:        t.Icon,
		Description: t.Description,
		Points:      t.Points,
		Target:      t.Target,
		Sort:        t.Sort,
		Status:      t.Status,
		CreatedAt:   t.CreatedAt,
		UpdatedAt:   t.UpdatedAt,
		I18n:        i18n,
	}
}

// taskLogDTO is the wire shape of one task_log row plus the resolved
// user_name / task_name (v11 TaskService::formatLog).
type taskLogDTO struct {
	ID        int64   `json:"id"`
	UserID    int64   `json:"user_id"`
	UserName  string  `json:"user_name"`
	TaskID    int64   `json:"task_id"`
	TaskName  string  `json:"task_name"`
	Action    string  `json:"action"`
	Progress  int64   `json:"progress"`
	Status    int     `json:"status"`
	Points    int64   `json:"points"`
	LogDate   string  `json:"log_date"`
	ClaimedAt *string `json:"claimed_at"`
	CreatedAt *string `json:"created_at"`
}

func toTaskLogDTO(l taskadminsvc.AdminTaskLog) taskLogDTO {
	return taskLogDTO{
		ID:        l.ID,
		UserID:    l.UserID,
		UserName:  l.UserName,
		TaskID:    l.TaskID,
		TaskName:  l.TaskName,
		Action:    l.Action,
		Progress:  l.Progress,
		Status:    l.Status,
		Points:    l.Points,
		LogDate:   l.LogDate,
		ClaimedAt: l.ClaimedAt,
		CreatedAt: l.CreatedAt,
	}
}

// ListTasks handles GET /admin/tasks: paginated (type asc, sort asc, id asc)
// with {items, pagination:{page, per_page, total, total_pages}}, optionally
// narrowed by status ('0'/'1'), type ('1'/'2') and a keyword (wd) over
// name/action. The admin list includes disabled tasks. Coarse point: task.read.
func (a *AdminApi) ListTasks(c *gin.Context) {
	if !a.authorized(c, taskListAction) {
		return
	}
	f, page, perPage, ok := a.taskListQuery(c)
	if !ok {
		return
	}

	items, total, err := a.tasks.List(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	out := make([]taskListDTO, 0, len(items))
	for _, it := range items {
		out = append(out, toTaskListDTO(it))
	}
	a.writePaginated(c, out, page, perPage, total)
}

// CreateTask handles POST /admin/tasks: create one task. name/type/action/
// points/target are required; the service applies the v11 defaults for the
// optional fields (icon/description "", sort 0, status 1). A violation is 422
// validation_failed and a colliding action is 422 task_action_duplicate. On
// success it returns 201 with the full row (v11 Task::store). Coarse point:
// task.create.
func (a *AdminApi) CreateTask(c *gin.Context) {
	if !a.authorized(c, taskCreateAction) {
		return
	}
	in, ok := a.writeInput(c)
	if !ok {
		return
	}
	created, err := a.tasks.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{
		Code: response.SUCCESS,
		Data: toTaskDetailDTO(*created),
		Msg:  "成功",
	})
}

// DetailTask handles GET /admin/tasks/:id. A missing id is 404 not_found (v11
// TaskService::adminDetail); a non-numeric id does not match the v11 \d+ route
// and is likewise 404. The response carries the i18n object (含译文). Coarse
// point: task.read.
func (a *AdminApi) DetailTask(c *gin.Context) {
	if !a.authorized(c, taskDetailAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	t, err := a.tasks.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toTaskDetailDTO(*t), c)
}

// UpdateTask handles PUT /admin/tasks/:id: a full replace (v11 TaskWriteValidate
// has no sceneUpdate), so name/type/action/points/target are required and an
// unsubmitted optional field resets to its v11 default. An invalid field is
// 422 (before the existence check, mirroring v11's validate-before-assertExists
// order); a missing id with a valid payload is 404 not_found; a colliding
// action is 422 task_action_duplicate. Coarse point: task.update.
func (a *AdminApi) UpdateTask(c *gin.Context) {
	if !a.authorized(c, taskUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.writeInput(c)
	if !ok {
		return
	}
	updated, err := a.tasks.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toTaskDetailDTO(*updated), c)
}

// DeleteTask handles DELETE /admin/tasks/:id. A missing id is 404 not_found and
// a still-referenced task (task_log rows exist) is 422 task_in_use (Go-side
// hardening; v11 deletes and leaves orphan task_log rows, but the task contract
// requires the guard). On success it returns an empty data object (v11
// ApiResponse::ok((object) [])). Coarse point: task.delete.
func (a *AdminApi) DeleteTask(c *gin.Context) {
	if !a.authorized(c, taskDeleteAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.tasks.Delete(c.Request.Context(), id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// ListLogs handles GET /admin/task-logs: paginated (id desc) with
// {items, pagination:{page, per_page, total, total_pages}}, optionally narrowed
// by user_id/task_id/status and a log_date [from,to] closed interval (the pair
// must appear together and span at most 90 days). Any query key outside the
// v11 known set is 422 validation_failed (TaskLog::index). Coarse point:
// task_log.read.
func (a *AdminApi) ListLogs(c *gin.Context) {
	if !a.authorized(c, taskLogListAction) {
		return
	}
	f, page, perPage, ok := a.logListQuery(c)
	if !ok {
		return
	}

	items, total, err := a.logs.List(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	out := make([]taskLogDTO, 0, len(items))
	for _, it := range items {
		out = append(out, toTaskLogDTO(it))
	}
	a.writePaginated(c, out, page, perPage, total)
}

// DeleteLogs handles DELETE /admin/task-logs: a batch {ids: int[]} delete
// (deduped, 1..1000 positive ints, no {all:true}) returning the deleted count
// as {deleted: n} (v11 TaskLog::destroy). An absent/non-array ids or a
// non-integer element is 422 validation_failed. Coarse point: task_log.delete.
func (a *AdminApi) DeleteLogs(c *gin.Context) {
	if !a.authorized(c, taskLogDeleteAction) {
		return
	}
	ids, ok := a.logDeleteInput(c)
	if !ok {
		return
	}
	deleted, err := a.logs.Delete(c.Request.Context(), ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *AdminApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// taskListQuery parses the optional status/type/wd filters and the page/per_page
// pagination, mirroring v11 TaskListValidate + Task::index. status must be
// '0'/'1' (else 422), type must be '1'/'2' (else 422), wd is passed through as
// a string (the service enforces the ≤100-rune bound), page ≥ 1 and per_page
// ∈ [1,100]. Unknown query keys are ignored (v11 index reads only these keys).
func (a *AdminApi) taskListQuery(c *gin.Context) (taskadminsvc.TaskFilter, int, int, bool) {
	f := taskadminsvc.TaskFilter{}
	page, perPage := defaultPage, defaultPerPage

	if raw, present := c.GetQuery("status"); present && raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 1 {
			a.invalid(c)
			return f, 0, 0, false
		}
		v := n
		f.Status = &v
	}
	if raw, present := c.GetQuery("type"); present && raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 2 {
			a.invalid(c)
			return f, 0, 0, false
		}
		v := n
		f.Type = &v
	}
	if raw, present := c.GetQuery("wd"); present {
		f.WD = raw
	}
	if raw, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			a.invalid(c)
			return f, 0, 0, false
		}
		page = n
	}
	if raw, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return f, 0, 0, false
		}
		perPage = n
	}
	return f, page, perPage, true
}

// logListQuery parses the task-log list query params, mirroring
// AdminTaskLogsListValidate + TaskLog::index. It first rejects any query key
// outside the v11 known set (422). user_id/task_id are non-negative integers
// (strict_uint), status ∈ {0,1,2}, from/to are passed through as strings (the
// service enforces the pairing and 90-day span), page ≥ 1, per_page ∈ [1,100].
func (a *AdminApi) logListQuery(c *gin.Context) (taskadminsvc.LogFilter, int, int, bool) {
	f := taskadminsvc.LogFilter{}
	page, perPage := defaultPage, defaultPerPage

	for k := range c.Request.URL.Query() {
		if !logListKnownKeys[k] {
			a.invalid(c)
			return f, 0, 0, false
		}
	}

	if raw, present := c.GetQuery("user_id"); present {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			a.invalid(c)
			return f, 0, 0, false
		}
		f.UserID = &n
	}
	if raw, present := c.GetQuery("task_id"); present {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			a.invalid(c)
			return f, 0, 0, false
		}
		f.TaskID = &n
	}
	if raw, present := c.GetQuery("status"); present && raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 2 {
			a.invalid(c)
			return f, 0, 0, false
		}
		v := n
		f.Status = &v
	}
	if raw, present := c.GetQuery("from"); present {
		f.From = raw
	}
	if raw, present := c.GetQuery("to"); present {
		f.To = raw
	}
	if raw, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			a.invalid(c)
			return f, 0, 0, false
		}
		page = n
	}
	if raw, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return f, 0, 0, false
		}
		perPage = n
	}
	return f, page, perPage, true
}

// writeInput parses and type-checks the POST/PUT body (v11 TaskWriteValidate).
// Both operations are a full replace: name/type/action/points/target must be
// present, and each present field must be the right JSON type (string for the
// text fields, exact integer for the numeric fields). The value rules
// (name ≤100 runes, type ∈ {1,2}, action ^[a-zA-Z0-9_]+$ ≤50 runes, points ≥0,
// target ≥1, icon/description ≤255 runes, status ∈ {0,1}, the i18n language/
// length rules) are enforced by the service; the adapter enforces the JSON
// shape and field types. Unknown top-level keys are ignored (v11 Task::store/
// update have no array_diff_key guard).
func (a *AdminApi) writeInput(c *gin.Context) (taskadminsvc.WriteInput, bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return taskadminsvc.WriteInput{}, false
	}

	var in taskadminsvc.WriteInput

	if raw, present := body["name"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		in.Name = &s
	}
	if raw, present := body["type"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		v := int(n)
		in.Type = &v
	}
	if raw, present := body["action"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		in.Action = &s
	}
	if raw, present := body["icon"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		in.Icon = &s
	}
	if raw, present := body["description"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		in.Description = &s
	}
	if raw, present := body["points"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		in.Points = &n
	}
	if raw, present := body["target"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		in.Target = &n
	}
	if raw, present := body["sort"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		v := int(n)
		in.Sort = &v
	}
	if raw, present := body["status"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		v := int(n)
		in.Status = &v
	}
	if raw, present := body["i18n"]; present {
		i18n, ok := parseI18n(raw)
		if !ok {
			a.invalid(c)
			return taskadminsvc.WriteInput{}, false
		}
		in.I18n = i18n
	}

	if in.Name == nil || in.Type == nil || in.Action == nil || in.Points == nil || in.Target == nil {
		a.invalid(c)
		return taskadminsvc.WriteInput{}, false
	}
	return in, true
}

// parseI18n parses the i18n write payload into a TaskI18nWrite, mirroring the
// v11 ContentI18nRepository::normalize shape rules: the value must be an object
// keyed by language tag (a non-empty JSON array is a list → 422; an empty array
// is the v11 `[]` no-op → nil write); each entry is either null (explicit
// delete of that language) or an object whose keys are exactly the I18N_FIELDS
// {name, description} with string values (a present null or non-string value is
// 422; an absent field defaults to ""). The language allow-list / default-lang
// / length / disallowed-character rules are enforced by the service's
// normalizeI18n.
func parseI18n(raw any) (taskadminsvc.TaskI18nWrite, bool) {
	if arr, isArr := raw.([]any); isArr {
		if len(arr) == 0 {
			return nil, true
		}
		return nil, false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	out := make(taskadminsvc.TaskI18nWrite, len(m))
	for lang, val := range m {
		if val == nil {
			out[lang] = nil
			continue
		}
		entry, ok := val.(map[string]any)
		if !ok {
			return nil, false
		}
		for k := range entry {
			if k != "name" && k != "description" {
				return nil, false
			}
		}
		text := taskadminsvc.TaskI18nText{}
		if rawName, present := entry["name"]; present {
			s, isStr := rawName.(string)
			if !isStr {
				return nil, false
			}
			text.Name = s
		}
		if rawDesc, present := entry["description"]; present {
			s, isStr := rawDesc.(string)
			if !isStr {
				return nil, false
			}
			text.Description = s
		}
		out[lang] = &text
	}
	return out, true
}

// logDeleteInput parses the DELETE /admin/task-logs body {ids: int[]}: ids must
// be a JSON array of exact integers. The positive/≤1000/dedupe rules are
// enforced by the service's LogService.Delete (mirroring TaskLogIdsValidate);
// the adapter enforces the array/integer shape.
func (a *AdminApi) logDeleteInput(c *gin.Context) ([]int64, bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return nil, false
	}
	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok {
		a.invalid(c)
		return nil, false
	}
	ids := make([]int64, 0, len(arr))
	for _, v := range arr {
		n, ok := v.(json.Number)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		i, err := n.Int64()
		if err != nil {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, i)
	}
	return ids, true
}

// pathID parses and validates the :id path parameter. v11 declares the route
// with pattern \d+, so a non-digit id does not match the route at all (404
// not_found, the framework 404 distinct from a missing row).
func (a *AdminApi) pathID(c *gin.Context) (int64, bool) {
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
// json.Number (so integer ids/points/target keep exactness). It returns (nil,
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

// writePaginated emits the GVA success data shape
// {items, pagination:{page, per_page, total, total_pages}}.
func (a *AdminApi) writePaginated(c *gin.Context, items any, page, perPage, total int) {
	totalPages := 0
	if perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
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

// writeServiceError maps the task/task-log admin-service sentinel errors to the
// v11 machine codes and HTTP statuses (validation_failed / task_action_duplicate
// / task_in_use → 422, not_found → 404). Any other error (storage failure,
// programming error) falls through to 500.
func (a *AdminApi) writeServiceError(c *gin.Context, err error) {
	switch code := taskadminsvc.AdminCode(err); code {
	case taskadminsvc.CodeAdminNotFound:
		a.writeError(c, http.StatusNotFound, code, "任务不存在")
	case taskadminsvc.CodeAdminValidation, taskadminsvc.CodeTaskActionDuplicate, taskadminsvc.CodeTaskInUse:
		a.writeError(c, http.StatusUnprocessableEntity, code, messageFor(code))
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries (task_action_duplicate →
// 任务动作标识已被占用). task_in_use is Go-side hardening without a v11 entry.
func messageFor(code string) string {
	switch code {
	case taskadminsvc.CodeAdminValidation:
		return "参数校验失败"
	case taskadminsvc.CodeTaskActionDuplicate:
		return "任务动作标识已被占用"
	case taskadminsvc.CodeTaskInUse:
		return "该任务仍被任务记录引用，无法删除"
	default:
		return "内部错误"
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *AdminApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, taskadminsvc.CodeAdminValidation, "参数校验失败")
}

// notFound writes the 404 not_found envelope (route mismatch / missing row).
func (a *AdminApi) notFound(c *gin.Context) {
	a.writeError(c, http.StatusNotFound, taskadminsvc.CodeAdminNotFound, "任务不存在")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// milestone admin slice).
func (a *AdminApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
