// Package backup is the HTTP adapter for the D16 数据库备份/还原 slice
// (16-jobs.md A 核心功能; reference/raw/routes.tsv 400-404). It maps the
// already-implemented task service (server/service/jobs/backup, S21600) to the
// /admin/database/backups route family:
//
//	POST   /admin/database/backups               CreateBackup (database.backup)
//	GET    /admin/database/backups               ListBackups  (database.read)
//	GET    /admin/database/backups/:id           Show         (database.read)
//	DELETE /admin/database/backups/:id           Destroy      (database.backup_delete)
//	POST   /admin/database/backups/:id/restore   Restore      (database.restore)
//
// 权限分离：`database.restore` 是独立危险权限点，不与 `database.backup`
// 共用。还原 handler 校验的动作是 POST /admin/database/backups/:id/restore，
// 与登记备份的 POST /admin/database/backups 是两个不同的 (path, method)
// 对——只持 database.backup 的角色在还原端点上得到 403，绝不落到 Service
// 层（v11 Database 控制器与 BackupTaskService 的分工）。
//
// The permission check (coarse point) runs before any service call, so a
// denied request never reaches the store (权限拒绝不查库) and never enqueues a
// job (错误角色无副作用). Authorization defaults to deny: a nil ActorResolver
// rejects every request, and an actor with an empty or insufficient permission
// set is refused.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitBackupRouter exposes the route group for
// mounting and tests. The named permission-point declarations
// (database.backup / database.read / database.backup_delete / database.restore
// → action sets) and the production ActorResolver live in the integrator's
// router package, exactly as SchedulePoints/OpenAppPoints do.
package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobsbackup "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/backup"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// v11 routes.tsv 400-404 (app/admin/route/route.php:1188-1196). A role holding
// a point carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows. The restore action is
// deliberately distinct from the create action — that separation is what makes
// database.restore an independent permission point.
var (
	backupActionCreate  = permissions.Action{Path: "/admin/database/backups", Method: http.MethodPost}
	backupActionList    = permissions.Action{Path: "/admin/database/backups", Method: http.MethodGet}
	backupActionDetail  = permissions.Action{Path: "/admin/database/backups/:id", Method: http.MethodGet}
	backupActionDelete  = permissions.Action{Path: "/admin/database/backups/:id", Method: http.MethodDelete}
	backupActionRestore = permissions.Action{Path: "/admin/database/backups/:id/restore", Method: http.MethodPost}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9). The List handler rejects any page
// above it as validation_failed, which also prevents the (page-1)*per_page
// offset from overflowing inside the service paginate.
const pageMax = 1000000000

// backupTimeLayout is the v11 datetime string for db_backup_task timestamps
// (PHP date('Y-m-d H:i:s')).
const backupTimeLayout = "2006-01-02 15:04:05"

// checksumRe is the v11 AdminDatabaseRestoreValidate rule: checksum must be a
// 64-char lowercase hex string (sha256). The format check lives here (the
// controller/validate layer); the semantic constant-time comparison against the
// recorded value lives in the service (RequestRestore → db_restore_checksum_
// mismatch).
var checksumRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// BackupService is the minimal slice of jobsbackup.BackupTaskService this
// adapter needs. A concrete *jobsbackup.BackupTaskService satisfies it.
type BackupService interface {
	RegisterBackup(ctx context.Context, tables []string) (jobsbackup.Task, error)
	List(ctx context.Context, page, perPage int) ([]jobsbackup.Task, int64, error)
	Detail(ctx context.Context, id uint64) (jobsbackup.Task, error)
	Delete(ctx context.Context, id uint64) error
	RequestRestore(ctx context.Context, backupID uint64, checksum string) (jobsbackup.Task, error)
}

// BackupApi is the HTTP adapter for the /admin/database/backups route family.
type BackupApi struct {
	svc   BackupService
	actor ActorResolver
}

// NewBackupApi builds the adapter. svc and actor are required; a nil actor
// denies every request (default deny), and a nil svc is a programming error
// surfaced as 500 on first use.
func NewBackupApi(svc BackupService, actor ActorResolver) *BackupApi {
	return &BackupApi{svc: svc, actor: actor}
}

// InitBackupRouter mounts the /admin/database/backups route family
// (reference/raw/routes.tsv 400-404) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitBackupRouter(group *gin.RouterGroup, api *BackupApi) {
	group.POST("database/backups", api.CreateBackup)
	group.GET("database/backups", api.ListBackups)
	group.GET("database/backups/:id", api.Show)
	group.DELETE("database/backups/:id", api.Destroy)
	group.POST("database/backups/:id/restore", api.Restore)
}

// taskView is the wire shape of a db_backup_task row (v11 BackupTaskService::
// format). object_key is deliberately NOT exposed (it is the internal object
// storage location); tables is the decoded JSON array or null; times are v11
// datetime strings.
type taskView struct {
	ID             uint64   `json:"id"`
	Type           string   `json:"type"`
	Status         string   `json:"status"`
	SourceBackupID *uint64  `json:"source_backup_id"`
	PreBackupID    *uint64  `json:"pre_backup_id"`
	SizeBytes      *uint64  `json:"size_bytes"`
	Volumes        uint32   `json:"volumes"`
	Checksum       *string  `json:"checksum"`
	TableCount     *uint32  `json:"table_count"`
	Tables         []string `json:"tables"`
	RowCount       *uint64  `json:"row_count"`
	ErrorMessage   *string  `json:"error_message"`
	CreatedAt      string   `json:"created_at"`
	StartedAt      *string  `json:"started_at"`
	FinishedAt     *string  `json:"finished_at"`
}

// toView projects a service Task into the wire view, mirroring v11 format().
func toView(t jobsbackup.Task) taskView {
	return taskView{
		ID:             t.ID,
		Type:           t.Type.String(),
		Status:         t.Status.String(),
		SourceBackupID: t.SourceBackupID,
		PreBackupID:    t.PreBackupID,
		SizeBytes:      t.SizeBytes,
		Volumes:        t.Volumes,
		Checksum:       t.Checksum,
		TableCount:     t.TableCount,
		Tables:         decodeTables(t.Tables),
		RowCount:       t.RowCount,
		ErrorMessage:   t.ErrorMessage,
		CreatedAt:      fmtTime(t.CreatedAt),
		StartedAt:      fmtTimePtr(t.StartedAt),
		FinishedAt:     fmtTimePtr(t.FinishedAt),
	}
}

// decodeTables decodes the tables JSON array column (NULL/empty = all tables →
// nil = JSON null), mirroring v11 json_decode of the column.
func decodeTables(s *string) []string {
	if s == nil || *s == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(*s), &out); err != nil {
		return nil
	}
	return out
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(backupTimeLayout)
}

func fmtTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(backupTimeLayout)
	return &s
}

// CreateBackup handles POST /admin/database/backups: register a backup task
// and enqueue db.backup (the real export runs asynchronously). Coarse point:
// database.backup. The optional body key `tables` must be a list of strings
// (absent/null/empty = all backupable tables); any other shape is 422
// validation_failed (v11 Database::createBackup).
func (a *BackupApi) CreateBackup(c *gin.Context) {
	if !a.authorized(c, backupActionCreate) {
		return
	}
	tables, ok := a.bindTables(c)
	if !ok {
		return
	}
	row, err := a.svc.RegisterBackup(c.Request.Context(), tables)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toView(row), Msg: "成功"})
}

// ListBackups handles GET /admin/database/backups: paginated backup-task list
// (type=backup only, id descending). Coarse point: database.read.
func (a *BackupApi) ListBackups(c *gin.Context) {
	if !a.authorized(c, backupActionList) {
		return
	}
	page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}
	rows, total, err := a.svc.List(c.Request.Context(), page, perPage)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items := make([]taskView, 0, len(rows))
	for _, r := range rows {
		items = append(items, toView(r))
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

// Show handles GET /admin/database/backups/:id: task detail/progress. The id
// may be a backup OR a restore task (both share db_backup_task); the response
// `type` field distinguishes them. Coarse point: database.read.
func (a *BackupApi) Show(c *gin.Context) {
	if !a.authorized(c, backupActionDetail) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	row, err := a.svc.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(row), c)
}

// Destroy handles DELETE /admin/database/backups/:id: delete a finished
// (non-running) backup task and its object-storage artifact. Restore rows are
// not deletable (404 not_found); a running task is 422 db_backup_not_ready.
// Coarse point: database.backup_delete.
func (a *BackupApi) Destroy(c *gin.Context) {
	if !a.authorized(c, backupActionDelete) {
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

// Restore handles POST /admin/database/backups/:id/restore: request a restore
// to the given backup. This is a destructive action gated by the independent
// database.restore point (NOT database.backup). The body must carry the target
// backup's checksum (64-char lowercase hex); a format violation is 422
// validation_failed, a semantic mismatch is 422 db_restore_checksum_mismatch
// with no restore row created, and a target that is not done is 422
// db_backup_not_ready. The real restore runs asynchronously on db.restore and
// takes a pre-backup first.
func (a *BackupApi) Restore(c *gin.Context) {
	if !a.authorized(c, backupActionRestore) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	checksum, ok := a.bindChecksum(c)
	if !ok {
		return
	}
	row, err := a.svc.RequestRestore(c.Request.Context(), id, checksum)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toView(row), Msg: "成功"})
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the store (权限拒绝不查库) and never enqueues a job. It returns
// false after writing the failure response.
func (a *BackupApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// bindTables parses the optional `tables` key of POST /admin/database/backups.
// An empty body, an absent key or an explicit JSON null yield nil (= all
// backupable tables). A JSON array of strings is accepted; any other shape
// (non-array, non-list, or a list with a non-string element) is 422
// validation_failed, matching v11 Database::createBackup's shape check.
func (a *BackupApi) bindTables(c *gin.Context) ([]string, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, true
	}
	var payload struct {
		Tables []string `json:"tables"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return payload.Tables, true
}

// bindChecksum parses the restore body and enforces the v11
// AdminDatabaseRestoreValidate rule: checksum must be a 64-char lowercase hex
// string. Format violations are 422 validation_failed; the semantic comparison
// against the recorded value happens later in the service.
func (a *BackupApi) bindChecksum(c *gin.Context) (string, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var payload struct {
		Checksum string `json:"checksum"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	if !checksumRe.MatchString(payload.Checksum) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return payload.Checksum, true
}

// listQuery parses the page/per_page query params with v11 Pagination bounds
// (page in [1, 1e9], per_page in [1, 100]); defaults 1/20. Out-of-bound or
// non-integer values are 422 validation_failed.
func (a *BackupApi) listQuery(c *gin.Context) (int, int, bool) {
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
		if err != nil || n < 1 || n > 100 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// pathID parses and validates the :id path parameter (positive uint64).
func (a *BackupApi) pathID(c *gin.Context) (uint64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// writeServiceError maps the jobs/backup service sentinel errors to v11 machine
// codes and HTTP statuses, then emits the GVA code/data/msg envelope. Unknown
// errors map to 500 (never a false business rejection).
func (a *BackupApi) writeServiceError(c *gin.Context, err error) {
	switch jobsbackup.Code(err) {
	case jobsbackup.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "任务不存在")
	case jobsbackup.CodeBackupNotReady:
		a.writeError(c, http.StatusUnprocessableEntity, "db_backup_not_ready", "目标备份未就绪")
	case jobsbackup.CodeRestoreChecksumMismatch:
		a.writeError(c, http.StatusUnprocessableEntity, "db_restore_checksum_mismatch", "校验和不一致")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors api/v1/schedules and openapp).
func (a *BackupApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
