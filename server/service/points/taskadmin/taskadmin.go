// Package taskadmin implements the D18 「任务/任务记录管理员 CRUD」 slice
// (v11 app/admin/controller/Task.php + TaskLog.php, backed by
// app/common/service/task/TaskService::adminList/adminDetail/create/update/
// delete/adminListLogs/adminDeleteLogs) — the dictionary maintenance behind
// GET/POST /admin/tasks, GET/PUT/DELETE /admin/tasks/:id and
// GET/DELETE /admin/task-logs, permission points task.read / task.create /
// task.update / task.delete / task_log.read / task_log.delete.
//
// Scope is exactly the admin CRUD decisions, nothing else:
//
//   - Task List with optional status/type filters and a keyword (wd) filter
//     over name/action, ordered type asc, sort asc, id asc, and
//     {items,total} pagination (list includes disabled tasks — the admin list
//     is the only place a disabled task is visible).
//   - Task Detail / Create / Update / Delete over the full task row (name,
//     type, action, icon, description, points, target, sort, status,
//     created_at, updated_at) plus the task_i18n translations (Detail is
//     「含译文」, Create/Update write task_i18n in the same transaction as the
//     task row — v11 TaskService::adminDetail/create/update). PUT is a full
//     replace (v11 TaskWriteValidate has no sceneUpdate: name/type/action/
//     points/target are required on both create and update), so an unsubmitted
//     optional field resets to its v11 default (icon/description "", sort 0,
//     status 1). Update preserves the row's created_at (v11 only rewrites
//     updated_at).
//   - Field validation mirroring v11 TaskWriteValidate: name required (≤100
//     runes), type ∈ {1,2}, action required (≤50 runes, ^[a-zA-Z0-9_]+$),
//     points required (≥0), target required (≥1); icon/description ≤255 runes;
//     status ∈ {0,1}. An action that collides with task.uk_action is
//     task_action_duplicate (422), surfacing the v11 DuplicateException →
//     ErrorCode::TaskActionDuplicate mapping.
//   - task_i18n validation/write mirroring v11 ContentI18nRepository::normalize
//     /write with TaskService::I18N_FIELDS = ['name','description'] and the
//     I18N_MAX_LENGTH_OVERRIDES = ['name' => 100]: the language must be one of
//     the site's allowed languages and must not be the default language (its
//     content is the main-table fields); an i18n entry that is null deletes that
//     language's row, otherwise {name, description} is upserted (status=1,
//     source=manual). Languages absent from the submitted i18n map are preserved.
//     The language configuration (allow-list + default) is injected as a
//     LangPolicy, with the v11 nine-language / zh-Hans default as the zero value.
//   - TaskLog List with optional user_id/task_id/status filters and a
//     log_date [from,to] closed-interval filter (the pair must appear together
//     and span at most 90 days, v11 LOG_MAX_RANGE_SECONDS), ordered id desc,
//     with user_name / task_name resolved from the user / task tables (empty
//     string when the referenced row is gone). TaskLog Delete is a batch
//     {ids} delete (deduped, 1..1000 positive ints, no {all:true}) returning
//     the deleted count.
//   - Reference deletion protection: deleting a task still referenced by
//     task_log is rejected (task_in_use, 422). v11's TaskService::delete leaves
//     orphaned task_log rows (no guard), so this is a Go-side hardening the
//     task contract requires ("拒绝或级联一致"); it follows the established
//     *_in_use convention and maps to HTTP 422. Delete also cascades task_i18n
//     rows in the same transaction, mirroring v11 delete().
//
// The 0→1→2 task_log claim state machine is deliberately NOT re-modeled here:
// it lives in the sibling package server/service/points/task (TaskProgressService
// owns 0→1, Service.Claim owns 1→2). The "disable a task → Service.ListForUser
// no longer returns it" behaviour is the composition of this slice's
// Update(status=0) and the task package's `WHERE status=1` list query,
// exercised end-to-end in admin_test.go and admin_gorm_test.go.
//
// Persistence is expressed through the AdminStore and LogStore interfaces; a
// GORM adapter (admin_gorm.go) plugs the v11 task / task_log / task_i18n /
// user tables without this package depending on any ORM or schema. Tests run
// against in-memory and SQLite doubles with synthetic values only.
//
// The permission-point names are declared as constants and their full
// name→(menu, actions) mapping is exposed by PermissionPoints() so the wiring
// phase can register them into permissions.DefaultCatalog() with a single
// append. This package never mutates the shared permission catalog, menus,
// routes or the DefaultCatalog seed — registering those points (and the Casbin
// binding behind the 401/403 responses) is the integrator's wiring-phase job,
// which is deliberately outside this slice's writable scope.
package taskadmin

import "errors"

// Status is the task.status value (0=禁用, 1=启用), mirroring v11
// task.status. Only StatusEnabled tasks are claimable and listed to members;
// the admin list sees both.
const (
	StatusDisabled = 0
	StatusEnabled  = 1
)

// TaskType is the task.type value (1=每日, 2=新手), mirroring v11 task.type.
const (
	TypeDaily      = 1
	TypeOnboarding = 2
)

// Machine codes returned by this slice. not_found and validation_failed are
// shared v11 codes (ErrorCode::NotFound / ::ValidationFailed, HTTP 404 / 422);
// task_action_duplicate mirrors v11 ErrorCode::TaskActionDuplicate (422).
// task_in_use is Go-side hardening for the reference deletion protection the
// task contract requires (v11 has no such code for tasks); it follows the
// *_in_use convention and maps to HTTP 422.
const (
	// CodeAdminNotFound is `not_found` (404): an unknown id in detail/update/
	// delete.
	CodeAdminNotFound = "not_found"
	// CodeAdminValidation is `validation_failed` (422): a write rule or a list
	// filter rule is violated.
	CodeAdminValidation = "validation_failed"
	// CodeTaskActionDuplicate is `task_action_duplicate` (422): the action
	// collides with task.uk_action on create/update.
	CodeTaskActionDuplicate = "task_action_duplicate"
	// CodeTaskInUse is `task_in_use` (422): deleting a task still referenced
	// by task_log.
	CodeTaskInUse = "task_in_use"
)

// AdminError is a structured admin-CRUD failure carrying a v11 machine code so
// the HTTP adapter maps it 1:1.
type AdminError struct {
	Code string
}

func (e *AdminError) Error() string { return e.Code }

// Sentinel errors for the admin slice, mapped from v11 machine codes.
var (
	// ErrAdminNotFound mirrors v11 `not_found` (404).
	ErrAdminNotFound = &AdminError{Code: CodeAdminNotFound}
	// ErrAdminValidation mirrors v11 `validation_failed` (422).
	ErrAdminValidation = &AdminError{Code: CodeAdminValidation}
	// ErrTaskActionDuplicate mirrors v11 `task_action_duplicate` (422): the
	// action already exists on another task row (task.uk_action unique index).
	ErrTaskActionDuplicate = &AdminError{Code: CodeTaskActionDuplicate}
	// ErrTaskInUse mirrors `task_in_use` (422): the task is still referenced by
	// task_log.
	ErrTaskInUse = &AdminError{Code: CodeTaskInUse}
)

// AdminCode returns the v11 machine code of err, or "" when err is not one of
// this slice's errors. It is the assertion hook for tests and HTTP adapters.
func AdminCode(err error) string {
	var ae *AdminError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

// TaskI18nText is the translated text of one task translation row (v11
// TaskService::I18N_FIELDS = ['name', 'description'] — the two translatable
// task fields, issue #823). name's column width is 100 (I18N_MAX_LENGTH_
// OVERRIDES), description's is 255.
type TaskI18nText struct {
	Name        string
	Description string
}

// TaskI18nWrite is the i18n portion of a task write payload (the v11 `i18n`
// key), keyed by language tag. A nil *TaskI18nText marks an explicit delete of
// that language's translation (v11 i18n[lang] = null); a non-nil value is the
// {name, description} upsert. Languages absent from the map are left untouched
// (v11 ContentI18nRepository::write only touches the submitted languages). A
// nil or empty TaskI18nWrite means "no i18n change" (v11 normalizeI18n's empty
// array).
type TaskI18nWrite map[string]*TaskI18nText

// AdminTask is the full task row the admin endpoints expose, mirroring v11
// TaskService::format plus the i18n object of adminDetail. CreatedAt / UpdatedAt
// are the formatted datetime strings ("2006-01-02 15:04:05", empty when unset).
type AdminTask struct {
	ID          int64
	Name        string
	Type        int
	Action      string
	Icon        string
	Description string
	Points      int64
	Target      int64
	Sort        int
	Status      int
	CreatedAt   string
	UpdatedAt   string
	// I18n is the full set of stored task_i18n translations, keyed by language
	// tag. Detail/Create/Update populate it (v11 adminDetail「含译文」); List
	// leaves it nil (v11 adminList's format() carries no i18n). The map may be
	// empty (non-nil) when the task has no translation yet.
	I18n map[string]TaskI18nText
}

// WriteInput carries the write payload for create and update. Both operations
// are a full replace: Name/Type/Action/Points/Target are required (nil → the
// validation fails), and a nil optional field (Icon/Description/Sort/Status)
// resets to its v11 default. I18n carries the optional translation write: nil
// or empty means "leave translations untouched", otherwise the submitted
// languages are upserted and nil entries deleted (see TaskI18nWrite).
type WriteInput struct {
	Name        *string
	Type        *int
	Action      *string
	Icon        *string
	Description *string
	Points      *int64
	Target      *int64
	Sort        *int
	Status      *int
	I18n        TaskI18nWrite
}

// AdminTaskLog is one task_log row plus the resolved user_name / task_name,
// mirroring v11 TaskService::formatLog. ClaimedAt / CreatedAt are the v11
// nullable datetime strings: nil when the column is NULL (a not-yet-claimed
// row has ClaimedAt == nil), non-nil with the "2006-01-02 15:04:05" form
// otherwise.
type AdminTaskLog struct {
	ID       int64
	UserID   int64
	UserName string
	TaskID   int64
	TaskName string
	Action   string
	Progress int64
	Status   int
	Points   int64
	// LogDate is the task_log.log_date DATE column in the v11 "2006-01-02"
	// form (normalized from the RFC3339 text the parseTime=true MySQL dialector
	// scans a DATE into).
	LogDate   string
	ClaimedAt *string
	CreatedAt *string
}
