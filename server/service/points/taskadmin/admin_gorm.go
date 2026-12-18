// This file holds the GORM persistence adapters for the D18 任务/任务记录
// 管理员 CRUD slice: GormAdminStore implements AdminStore against the v11
// task / task_log / task_i18n tables, and GormLogStore implements LogStore
// against the v11 task_log / user / task tables. The integrator wires
// NewAdminService(NewGormAdminStore(db)) and NewLogService(NewGormLogStore(db))
// once the D18 table migration has been registered (the ensure_tables /
// gorm_biz registration is the integrator's wiring-phase job and is
// deliberately outside this package's writable scope).
//
// Unlike the in-memory test doubles, these adapters are the production
// persistence path: List/Find/Create/Save/Delete map the full task row, and
// Create/Save run the task insert/update plus the task_i18n write in a single
// transaction (v11 create/update wrap both in one Db::transaction), while
// Delete runs the existence check, the task_log reference check, the task
// delete and the task_i18n cascade in a single transaction — exactly the
// atomicity the AdminStore contract requires. The datetime columns are the v11
// string form "2006-01-02 15:04:05" for task.created_at/updated_at, and the
// nullable task_log.claimed_at/created_at and task_i18n.updated_at columns are
// sql.NullString.
package taskadmin

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// taskRow is the GORM mapping of one task row. CreatedAt / UpdatedAt are the
// v11 datetime strings; they are plain string columns (not time.Time), so
// GORM's auto-timestamp machinery never rewrites them — the service
// (AdminService.Create/Update) owns those values.
type taskRow struct {
	ID          int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Name        string `gorm:"column:name"`
	Type        int    `gorm:"column:type"`
	Action      string `gorm:"column:action"`
	Icon        string `gorm:"column:icon"`
	Description string `gorm:"column:description"`
	Points      int64  `gorm:"column:points"`
	Target      int64  `gorm:"column:target"`
	Sort        int    `gorm:"column:sort"`
	Status      int    `gorm:"column:status"`
	CreatedAt   string `gorm:"column:created_at"`
	UpdatedAt   string `gorm:"column:updated_at"`
}

// TableName pins the v11 table name (GORM's convention would otherwise derive
// "task_rows").
func (taskRow) TableName() string { return "task" }

func (r taskRow) toAdminTask() AdminTask {
	return AdminTask{
		ID:          r.ID,
		Name:        r.Name,
		Type:        r.Type,
		Action:      r.Action,
		Icon:        r.Icon,
		Description: r.Description,
		Points:      r.Points,
		Target:      r.Target,
		Sort:        r.Sort,
		Status:      r.Status,
		CreatedAt:   normalizeDatetime(r.CreatedAt),
		UpdatedAt:   normalizeDatetime(r.UpdatedAt),
	}
}

func fromAdminTask(t AdminTask) taskRow {
	return taskRow{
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

// GormAdminStore is the GORM-backed AdminStore. It is safe for concurrent use
// (each method opens its own query/tx on the shared *gorm.DB).
type GormAdminStore struct {
	db *gorm.DB
}

// NewGormAdminStore returns a GormAdminStore over db. The task / task_log /
// task_i18n tables must exist (the D18 migration), otherwise the methods
// surface the driver error.
func NewGormAdminStore(db *gorm.DB) *GormAdminStore {
	return &GormAdminStore{db: db}
}

// compile-time assertion that GormAdminStore implements AdminStore.
var _ AdminStore = (*GormAdminStore)(nil)

// List implements AdminStore: every task row in no particular order (the
// service applies filter/sort/pagination). The i18n field is left nil (v11
// adminList carries no translations).
func (s *GormAdminStore) List(ctx context.Context) ([]AdminTask, error) {
	var rows []taskRow
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]AdminTask, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toAdminTask())
	}
	return out, nil
}

// Find implements AdminStore: the full task row plus its task_i18n translations.
func (s *GormAdminStore) Find(ctx context.Context, id int64) (*AdminTask, bool, error) {
	var r taskRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	i18n, err := loadTaskI18n(ctx, s.db, id)
	if err != nil {
		return nil, false, err
	}

	t := r.toAdminTask()
	t.I18n = i18n
	return &t, true, nil
}

// Create implements AdminStore: inserts the full task row and writes its i18n
// translations in one transaction, then returns the re-read row (including
// i18n). A task.uk_action unique-constraint violation maps to
// ErrTaskActionDuplicate (v11 MySQL 1062 → task_action_duplicate).
func (s *GormAdminStore) Create(ctx context.Context, t AdminTask, i18n TaskI18nWrite) (*AdminTask, error) {
	var id int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row := fromAdminTask(t)
		row.ID = 0 // let the database assign the auto-increment id
		if err := tx.Create(&row).Error; err != nil {
			if isDuplicateKey(err) {
				return ErrTaskActionDuplicate
			}
			return err
		}
		id = row.ID
		return writeTaskI18n(tx, id, i18n, t.UpdatedAt)
	})
	if err != nil {
		return nil, err
	}
	return s.loadDetail(ctx, id)
}

// Save implements AdminStore: rewrites the full row for id (the service has
// already resolved existence and normalized the whole row) and writes the i18n
// translations in the same transaction, then returns the re-read row (including
// i18n). A map update is used so every column — including zero values (an empty
// icon/description or sort 0) — is written, matching the service's whole-row
// replace. created_at is deliberately NOT written: it is immutable (v11 update
// only rewrites updated_at, normalize() never carries created_at), so even a
// parseTime=true read that surfaced created_at as RFC3339 text can never be
// written back and trip MySQL 8.4's strict-mode 1292 on a datetime column. A
// task.uk_action unique-constraint violation maps to ErrTaskActionDuplicate.
//
// The committed row is re-read after the update rather than trusting
// RowsAffected: MySQL without CLIENT_FOUND_ROWS reports 0 affected rows for a
// same-value update while the row still exists, so RowsAffected == 0 must not
// be mapped to not_found. The re-read returns the row when it still exists
// (no-op update included) and ErrAdminNotFound only when the row genuinely
// vanished (a concurrent delete raced the service's pre-check).
func (s *GormAdminStore) Save(ctx context.Context, id int64, t AdminTask, i18n TaskI18nWrite) (*AdminTask, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&taskRow{}).Where("id = ?", id).Updates(map[string]interface{}{
			"name":        t.Name,
			"type":        t.Type,
			"action":      t.Action,
			"icon":        t.Icon,
			"description": t.Description,
			"points":      t.Points,
			"target":      t.Target,
			"sort":        t.Sort,
			"status":      t.Status,
			"updated_at":  t.UpdatedAt,
		})
		if res.Error != nil {
			if isDuplicateKey(res.Error) {
				return ErrTaskActionDuplicate
			}
			return res.Error
		}
		return writeTaskI18n(tx, id, i18n, t.UpdatedAt)
	})
	if err != nil {
		return nil, err
	}
	return s.loadDetail(ctx, id)
}

// loadDetail re-reads the full task row plus its i18n translations, mapping a
// missing row to ErrAdminNotFound.
func (s *GormAdminStore) loadDetail(ctx context.Context, id int64) (*AdminTask, error) {
	var row taskRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAdminNotFound
	}
	if err != nil {
		return nil, err
	}

	i18n, err := loadTaskI18n(ctx, s.db, id)
	if err != nil {
		return nil, err
	}

	out := row.toAdminTask()
	out.I18n = i18n
	return &out, nil
}

// Delete implements AdminStore atomically: one transaction locks the task row
// (SELECT ... FOR UPDATE — emitted on MySQL; the SQLite dialector strips it
// while still serializing writers through its own write lock), then performs
// the task_log reference check, the task_i18n cascade delete and the task
// delete. The row lock makes two concurrent deletes of the same row serialize
// to "exactly one success, one not_found", and keeps the existence check, the
// reference check and the delete one unit of work. A full serialization
// against a *concurrent task_log insert* (the 0→1 progress bump in the task
// package) additionally needs a foreign key on task_log.task_id, which the D18
// migration owns — out of this package's writable scope — so that residual race
// is documented, not silently claimed closed.
func (s *GormAdminStore) Delete(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lockRow taskRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).Take(&lockRow).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return ErrAdminNotFound
		case err != nil:
			return err
		}

		var refs int64
		if err := tx.Table("task_log").Where("task_id = ?", id).Count(&refs).Error; err != nil {
			return err
		}
		if refs > 0 {
			return ErrTaskInUse
		}

		// v11 delete() cascades the translations in the same transaction.
		if err := tx.Where("task_id = ?", id).Delete(&taskI18nRow{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&taskRow{}).Error
	})
}

// taskI18nRow is the GORM mapping of one task_i18n row, mirroring the v11
// migration 20261001000301: composite primary key (task_id, lang), name (100),
// description (255), status (tinyint), source (10), and the nullable
// updated_at.
type taskI18nRow struct {
	TaskID      int64          `gorm:"column:task_id;primaryKey"`
	Lang        string         `gorm:"column:lang;primaryKey"`
	Name        string         `gorm:"column:name"`
	Description string         `gorm:"column:description"`
	Status      int8           `gorm:"column:status"`
	Source      string         `gorm:"column:source"`
	UpdatedAt   sql.NullString `gorm:"column:updated_at"`
}

// TableName pins the v11 table name.
func (taskI18nRow) TableName() string { return "task_i18n" }

// loadTaskI18n reads every task_i18n row for a task, keyed by lang (a non-nil,
// possibly empty map).
func loadTaskI18n(ctx context.Context, db *gorm.DB, taskID int64) (map[string]TaskI18nText, error) {
	var rows []taskI18nRow
	if err := db.WithContext(ctx).Where("task_id = ?", taskID).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]TaskI18nText, len(rows))
	for _, r := range rows {
		out[r.Lang] = TaskI18nText{Name: r.Name, Description: r.Description}
	}
	return out, nil
}

// writeTaskI18n applies the already-normalized i18n write within tx, mirroring
// v11 ContentI18nRepository::write: a nil entry deletes that language's row;
// a non-nil entry upserts {name, description, status=1, source=manual,
// updated_at=now} on the (task_id, lang) composite primary key. A nil/empty
// write is a no-op. The `now` value is the task row's updated_at (v11 passes
// $now on create and $row['updated_at'] on update).
func writeTaskI18n(tx *gorm.DB, taskID int64, i18n TaskI18nWrite, now string) error {
	if len(i18n) == 0 {
		return nil
	}
	for lang, entry := range i18n {
		if entry == nil {
			if err := tx.Where("task_id = ? AND lang = ?", taskID, lang).
				Delete(&taskI18nRow{}).Error; err != nil {
				return err
			}
			continue
		}
		row := taskI18nRow{
			TaskID:      taskID,
			Lang:        lang,
			Name:        entry.Name,
			Description: entry.Description,
			Status:      1,
			Source:      "manual",
			UpdatedAt:   sql.NullString{String: now, Valid: true},
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "task_id"}, {Name: "lang"}},
			DoUpdates: clause.AssignmentColumns([]string{"name", "description", "status", "source", "updated_at"}),
		}).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// isDuplicateKey reports whether err is a unique-constraint violation: MySQL
// 1062 (translated to gorm.ErrDuplicatedKey when TranslateError is on, or the
// raw "Duplicate entry" driver text otherwise — the same fallback the sibling
// ledger package uses), or the SQLite *gosqlite.Error code 2067
// (SQLITE_CONSTRAINT_UNIQUE) / 1555 (SQLITE_CONSTRAINT_PRIMARYKEY). The SQLite
// branch is detected structurally (Code() int) so this package needs no direct
// driver dependency.
func isDuplicateKey(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	if strings.Contains(err.Error(), "Duplicate entry") {
		return true
	}
	type coder interface{ Code() int }
	var c coder
	if errors.As(err, &c) {
		switch c.Code() {
		case 2067, 1555: // SQLITE_CONSTRAINT_UNIQUE, SQLITE_CONSTRAINT_PRIMARYKEY
			return true
		}
	}
	return false
}

// taskLogRow is the GORM mapping of one task_log row. ClaimedAt / CreatedAt are
// the nullable v11 datetime columns (sql.NullString).
type taskLogRow struct {
	ID        int64          `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64          `gorm:"column:user_id"`
	TaskID    int64          `gorm:"column:task_id"`
	Action    string         `gorm:"column:action"`
	Progress  int64          `gorm:"column:progress"`
	Status    int            `gorm:"column:status"`
	Points    int64          `gorm:"column:points"`
	LogDate   string         `gorm:"column:log_date"`
	ClaimedAt sql.NullString `gorm:"column:claimed_at"`
	CreatedAt sql.NullString `gorm:"column:created_at"`
}

// TableName pins the v11 table name.
func (taskLogRow) TableName() string { return "task_log" }

// GormLogStore is the GORM-backed LogStore. It is safe for concurrent use.
type GormLogStore struct {
	db *gorm.DB
}

// NewGormLogStore returns a GormLogStore over db. The task_log / user / task
// tables must exist.
func NewGormLogStore(db *gorm.DB) *GormLogStore {
	return &GormLogStore{db: db}
}

// compile-time assertion that GormLogStore implements LogStore.
var _ LogStore = (*GormLogStore)(nil)

// ListLogs implements LogStore: one page of task_log rows ordered id desc,
// filtered by the validated LogFilter, with user_name / task_name resolved from
// the user / task tables (empty string when the referenced row is gone — v11
// resolveNames / resolveTaskNames), plus the total matching count.
func (s *GormLogStore) ListLogs(ctx context.Context, f LogFilter, page, perPage int) ([]AdminTaskLog, int, error) {
	q := s.db.WithContext(ctx).Model(&taskLogRow{})
	if f.UserID != nil {
		q = q.Where("user_id = ?", *f.UserID)
	}
	if f.TaskID != nil {
		q = q.Where("task_id = ?", *f.TaskID)
	}
	if f.Status != nil {
		q = q.Where("status = ?", *f.Status)
	}
	if f.From != "" && f.To != "" {
		q = q.Where("log_date >= ? AND log_date <= ?", f.From, f.To)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []taskLogRow
	if err := q.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	userNames := s.resolveUserNames(ctx, rows)
	taskNames := s.resolveTaskNames(ctx, rows)

	items := make([]AdminTaskLog, 0, len(rows))
	for _, r := range rows {
		items = append(items, AdminTaskLog{
			ID:        r.ID,
			UserID:    r.UserID,
			UserName:  userNames[r.UserID],
			TaskID:    r.TaskID,
			TaskName:  taskNames[r.TaskID],
			Action:    r.Action,
			Progress:  r.Progress,
			Status:    r.Status,
			Points:    r.Points,
			LogDate:   normalizeLogDate(r.LogDate),
			ClaimedAt: nullDatetimePtr(r.ClaimedAt),
			CreatedAt: nullDatetimePtr(r.CreatedAt),
		})
	}
	return items, int(total), nil
}

// DeleteLogs implements LogStore: deletes the given task_log ids and returns
// the number of rows removed.
func (s *GormLogStore) DeleteLogs(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&taskLogRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// resolveUserNames batch-resolves the user display names for the page's rows
// (v11 resolveNames('user', ...): nick_name if non-empty, else name).
func (s *GormLogStore) resolveUserNames(ctx context.Context, rows []taskLogRow) map[int64]string {
	ids := collectIDs(rows, func(r taskLogRow) int64 { return r.UserID })
	if len(ids) == 0 {
		return map[int64]string{}
	}

	type userNameRow struct {
		ID       int64
		Name     string
		NickName string
	}
	var found []userNameRow
	if err := s.db.WithContext(ctx).
		Table("user").
		Select("id", "name", "nick_name").
		Where("id IN ?", ids).
		Find(&found).Error; err != nil {
		return map[int64]string{}
	}
	names := make(map[int64]string, len(found))
	for _, r := range found {
		if r.NickName != "" {
			names[r.ID] = r.NickName
		} else {
			names[r.ID] = r.Name
		}
	}
	return names
}

// resolveTaskNames batch-resolves the task names for the page's rows
// (v11 resolveTaskNames: task.name).
func (s *GormLogStore) resolveTaskNames(ctx context.Context, rows []taskLogRow) map[int64]string {
	ids := collectIDs(rows, func(r taskLogRow) int64 { return r.TaskID })
	if len(ids) == 0 {
		return map[int64]string{}
	}

	type taskNameRow struct {
		ID   int64
		Name string
	}
	var found []taskNameRow
	if err := s.db.WithContext(ctx).
		Table("task").
		Select("id", "name").
		Where("id IN ?", ids).
		Find(&found).Error; err != nil {
		return map[int64]string{}
	}
	names := make(map[int64]string, len(found))
	for _, r := range found {
		names[r.ID] = r.Name
	}
	return names
}

// collectIDs gathers the distinct positive ids of one column across the page's
// rows, mirroring v11's array_unique(array_filter(..., fn (int $id): bool => $id > 0)).
func collectIDs(rows []taskLogRow, pick func(taskLogRow) int64) []int64 {
	seen := make(map[int64]struct{}, len(rows))
	out := make([]int64, 0, len(rows))
	for _, r := range rows {
		id := pick(r)
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// nullDatetimePtr converts a sql.NullString datetime to a *string normalized
// to the v11 "2006-01-02 15:04:05" literal (nil when the column is NULL).
func nullDatetimePtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	s := normalizeDatetime(ns.String)
	return &s
}

// normalizeDatetime converts a scanned DATETIME value to the v11
// date('Y-m-d H:i:s') literal. The SQLite / parseTime=false read returns that
// literal already; the production parseTime=true MySQL dialector scans a
// DATETIME column into a string as RFC3339/RFC3339Nano text (database/sql
// renders the driver's time.Time with RFC3339Nano, carrying the DSN loc), which
// is rendered back in its own location so the original wall-clock round-trips
// losslessly — fixing the wave-12 S71802 P1 where a RFC3339 value broke the
// v11 datetime contract and, on update, tripped MySQL 8.4 strict-mode 1292.
// A blank or otherwise unparseable value is returned unchanged.
func normalizeDatetime(s string) string {
	if s == "" {
		return s
	}
	if _, err := time.Parse(timeLayout, s); err == nil {
		return s
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(timeLayout)
		}
	}
	return s
}

// normalizeLogDate converts a scanned DATE value to the v11 date('Y-m-d')
// literal. The SQLite / parseTime=false read returns that literal already; the
// production parseTime=true MySQL dialector scans a DATE column into a string
// as RFC3339/RFC3339Nano text (midnight). A blank or otherwise unparseable
// value is returned unchanged.
func normalizeLogDate(s string) string {
	if s == "" {
		return s
	}
	if _, err := time.Parse(dateLayout, s); err == nil {
		return s
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(dateLayout)
		}
	}
	return s
}
