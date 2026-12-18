package taskadmin

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/task"
)

// gormSchemaDDL is the minimal synthetic task / task_log / task_i18n / user
// schema this test touches, mirroring the v11 migration shapes
// (20260910000009_create_points_trade_tables.php and
// 20261001000301_add_missing_content_i18n_storage.php). task.created_at/
// updated_at are the v11 datetime strings; task_log.claimed_at/created_at are
// nullable datetimes; task.uk_action is the unique action index; task_i18n has
// the (task_id, lang) composite primary key with name (100) / description (255)
// / status / source / nullable updated_at.
var gormSchemaDDL = []string{
	`CREATE TABLE task (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		type INTEGER NOT NULL DEFAULT 1,
		action TEXT NOT NULL DEFAULT '',
		icon TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		points INTEGER NOT NULL DEFAULT 0,
		target INTEGER NOT NULL DEFAULT 1,
		sort INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE UNIQUE INDEX uk_action ON task (action)`,
	`CREATE TABLE task_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		task_id INTEGER NOT NULL DEFAULT 0,
		action TEXT NOT NULL DEFAULT '',
		progress INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		log_date TEXT NOT NULL DEFAULT '',
		claimed_at TEXT,
		created_at TEXT
	)`,
	`CREATE TABLE task_i18n (
		task_id INTEGER NOT NULL,
		lang TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		source TEXT NOT NULL DEFAULT 'manual',
		updated_at TEXT,
		PRIMARY KEY (task_id, lang)
	)`,
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		nick_name TEXT NOT NULL DEFAULT ''
	)`,
}

// openGormDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing, so a concurrent-delete race
// genuinely overlaps the row-lock + reference-check + delete unit of work.
func openGormDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "taskadmin.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range gormSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedGormTask(t *testing.T, db *gorm.DB, a AdminTask) int64 {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO task (name, type, action, icon, description, points, target, sort, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Name, a.Type, a.Action, a.Icon, a.Description, a.Points, a.Target, a.Sort, a.Status, a.CreatedAt, a.UpdatedAt,
	).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
	var id int64
	if err := db.Raw("SELECT last_insert_rowid()").Row().Scan(&id); err != nil {
		t.Fatalf("seed task id: %v", err)
	}
	return id
}

func seedGormLog(t *testing.T, db *gorm.DB, userID, taskID int64, logDate string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO task_log (user_id, task_id, action, progress, status, points, log_date, claimed_at, created_at)
		 VALUES (?, ?, '', 0, 1, 5, ?, NULL, NULL)`,
		userID, taskID, logDate,
	).Error; err != nil {
		t.Fatalf("seed log: %v", err)
	}
}

func countTasks(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM task").Row().Scan(&n); err != nil {
		t.Fatalf("count task: %v", err)
	}
	return n
}

func countTaskI18n(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM task_i18n").Row().Scan(&n); err != nil {
		t.Fatalf("count task_i18n: %v", err)
	}
	return n
}

func countTaskI18nLang(t *testing.T, db *gorm.DB, taskID int64, lang string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM task_i18n WHERE task_id = ? AND lang = ?", taskID, lang).Row().Scan(&n); err != nil {
		t.Fatalf("count task_i18n lang: %v", err)
	}
	return n
}

// TestGormAdminStoreTaskCRUDRoundTrip drives the GORM adapter against real
// SQLite: Create → Find → List → Update(Save) → Delete round-trips the full row.
func TestGormAdminStoreTaskCRUDRoundTrip(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	created, err := svc.Create(ctx, writeInput("每日签到", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == 0 {
		t.Fatal("Create() id = 0, want auto-increment assigned")
	}

	got, err := svc.Detail(ctx, created.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.Name != "每日签到" || got.Action != "sign_in" || got.Points != 10 || got.Status != StatusEnabled {
		t.Fatalf("Detail() = %+v, want round-tripped row", got)
	}

	items, total, err := svc.List(ctx, TaskFilter{}, 1, 20)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != created.ID {
		t.Fatalf("List() = total %d items %+v, want 1 row id %d", total, items, created.ID)
	}

	updated, err := svc.Update(ctx, created.ID, writeInput("每日签到改", "sign_in", 1, 20, 2))
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "每日签到改" || updated.Points != 20 || updated.Target != 2 {
		t.Fatalf("Update() = %+v, want replaced row", updated)
	}

	if err := svc.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if n := countTasks(t, db); n != 0 {
		t.Fatalf("task rows = %d, want 0", n)
	}
}

// TestGormAdminStoreTaskDuplicateAction drives the uk_action unique index over
// real SQLite: a duplicate action on create and on update maps to
// task_action_duplicate.
func TestGormAdminStoreTaskDuplicateAction(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	if _, err := svc.Create(ctx, writeInput("任务A", "do_a", 1, 10, 1)); err != nil {
		t.Fatalf("Create(A) error = %v", err)
	}
	b, err := svc.Create(ctx, writeInput("任务B", "do_b", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create(B) error = %v", err)
	}

	if _, err := svc.Create(ctx, writeInput("任务C", "do_a", 1, 10, 1)); AdminCode(err) != CodeTaskActionDuplicate {
		t.Fatalf("Create(dup action) error = %v, want task_action_duplicate", err)
	}
	if _, err := svc.Update(ctx, b.ID, writeInput("任务B改", "do_a", 1, 10, 1)); AdminCode(err) != CodeTaskActionDuplicate {
		t.Fatalf("Update(dup action) error = %v, want task_action_duplicate", err)
	}
}

// TestGormAdminStoreTaskSameValueUpdateNoPhantom404 pins the MySQL
// no-CLIENT_FOUND_ROWS behaviour: rewriting the row with identical values
// updates 0 rows but must still return the row, not not_found.
func TestGormAdminStoreTaskSameValueUpdateNoPhantom404(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	m, err := svc.Create(ctx, writeInput("每日签到", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	updated, err := svc.Update(ctx, m.ID, writeInput("每日签到", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Update(same values) error = %v, want nil", err)
	}
	if updated.ID != m.ID || updated.Name != "每日签到" || updated.Points != 10 {
		t.Fatalf("Update(same values) = %+v, want unchanged row", updated)
	}
}

// TestGormAdminStoreTaskUpdatePreservesCreatedAt drives the P1 fix against real
// SQLite: Update must not blank the original created_at.
func TestGormAdminStoreTaskUpdatePreservesCreatedAt(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	created, err := svc.Create(ctx, writeInput("每日签到", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.CreatedAt == "" {
		t.Fatal("Create() CreatedAt empty")
	}

	updated, err := svc.Update(ctx, created.ID, writeInput("每日签到改", "sign_in", 1, 20, 2))
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.CreatedAt != created.CreatedAt {
		t.Fatalf("Update() CreatedAt = %q, want preserved %q", updated.CreatedAt, created.CreatedAt)
	}

	var dbCreatedAt string
	if err := db.Raw("SELECT created_at FROM task WHERE id = ?", created.ID).Row().Scan(&dbCreatedAt); err != nil {
		t.Fatalf("read created_at: %v", err)
	}
	if dbCreatedAt != created.CreatedAt {
		t.Fatalf("db created_at = %q, want preserved %q", dbCreatedAt, created.CreatedAt)
	}
}

// TestGormAdminStoreNormalizesRFC3339Datetime drives the wave-12 S71802 P1 fix
// against real SQLite: when a task row's created_at/updated_at hold the RFC3339
// text the production parseTime=true MySQL dialector scans into a string column,
// Detail/List must return the v11 "2006-01-02 15:04:05" literal, and Update
// must NOT write created_at back (immutable), so the raw column value survives
// byte-for-byte and can never trip MySQL 8.4 strict-mode 1292.
func TestGormAdminStoreNormalizesRFC3339Datetime(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	if err := db.Exec(
		`INSERT INTO task (name, type, action, points, target, sort, status, created_at, updated_at)
		 VALUES (?, 1, 'sign_in', 10, 1, 0, 1, ?, ?)`,
		"每日签到", "2026-12-18T17:52:10Z", "2026-12-18T17:52:10Z",
	).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
	var id int64
	if err := db.Raw("SELECT id FROM task WHERE action = 'sign_in'").Row().Scan(&id); err != nil {
		t.Fatalf("read id: %v", err)
	}

	got, err := svc.Detail(ctx, id)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.CreatedAt != "2026-12-18 17:52:10" || got.UpdatedAt != "2026-12-18 17:52:10" {
		t.Fatalf("Detail() created_at/updated_at = %q / %q, want normalized v11 literal", got.CreatedAt, got.UpdatedAt)
	}

	// Update must not rewrite the immutable created_at column.
	if _, err := svc.Update(ctx, id, writeInput("每日签到改", "sign_in", 1, 20, 2)); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	var rawCreatedAt string
	if err := db.Raw("SELECT created_at FROM task WHERE id = ?", id).Row().Scan(&rawCreatedAt); err != nil {
		t.Fatalf("read created_at: %v", err)
	}
	if rawCreatedAt != "2026-12-18T17:52:10Z" {
		t.Fatalf("db created_at = %q, want unchanged RFC3339 raw value (created_at immutable)", rawCreatedAt)
	}
}

// TestGormAdminStoreTaskDeleteProtection drives the atomic delete over real
// SQLite: a task referenced by task_log is rejected (task_in_use) and retained;
// a missing id returns not_found (priority over in_use); an unreferenced task
// delete cascades its task_i18n rows.
func TestGormAdminStoreTaskDeleteProtection(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	m, err := svc.Create(ctx, writeInput("每日签到", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// Seed a translation and a task_log reference.
	if err := db.Exec(`INSERT INTO task_i18n (task_id, lang, name, description) VALUES (?, 'en', 'Daily sign-in', '')`, m.ID).Error; err != nil {
		t.Fatalf("seed i18n: %v", err)
	}
	seedGormLog(t, db, 1, m.ID, "2026-12-17")

	if err := svc.Delete(ctx, m.ID); AdminCode(err) != CodeTaskInUse {
		t.Fatalf("Delete(referenced) error = %v, want task_in_use", err)
	}
	if n := countTasks(t, db); n != 1 {
		t.Fatalf("task rows = %d, want 1 (referenced row retained)", n)
	}
	if n := countTaskI18n(t, db); n != 1 {
		t.Fatalf("task_i18n rows = %d, want 1 (cascade not run while referenced)", n)
	}

	if err := svc.Delete(ctx, 9999); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Delete(missing) error = %v, want not_found", err)
	}

	// Removing the reference lets the delete succeed and cascades task_i18n.
	if err := db.Exec("DELETE FROM task_log WHERE task_id = ?", m.ID).Error; err != nil {
		t.Fatalf("clear log: %v", err)
	}
	if err := svc.Delete(ctx, m.ID); err != nil {
		t.Fatalf("Delete(unreferenced) error = %v, want nil", err)
	}
	if n := countTasks(t, db); n != 0 {
		t.Fatalf("task rows = %d, want 0", n)
	}
	if n := countTaskI18n(t, db); n != 0 {
		t.Fatalf("task_i18n rows = %d, want 0 (cascade delete)", n)
	}
}

// TestGormAdminStoreTaskI18nRoundTrip drives the i18n read/write over real
// SQLite: create with translations, detail returns them, update upserts /
// deletes / preserves per v11, and delete cascades them.
func TestGormAdminStoreTaskI18nRoundTrip(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	in := writeInput("每日签到", "sign_in", 1, 10, 1)
	in.I18n = TaskI18nWrite{
		"en": {Name: "Daily sign-in", Description: "Sign in"},
		"ja": {Name: "毎日チェックイン", Description: "チェックイン"},
	}
	created, err := svc.Create(ctx, in)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.I18n["en"].Name != "Daily sign-in" || created.I18n["ja"].Name != "毎日チェックイン" {
		t.Fatalf("Create() i18n = %+v, want both translations", created.I18n)
	}
	if n := countTaskI18n(t, db); n != 2 {
		t.Fatalf("task_i18n rows = %d, want 2", n)
	}

	got, err := svc.Detail(ctx, created.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.I18n["en"].Description != "Sign in" {
		t.Fatalf("Detail() i18n[en] = %+v, want round-tripped translation", got.I18n["en"])
	}

	// Update: upsert en, delete ja.
	upd := writeInput("每日签到改", "sign_in", 1, 10, 1)
	upd.I18n = TaskI18nWrite{
		"en": {Name: "Daily sign-in v2", Description: "Sign in v2"},
		"ja": nil,
	}
	updated, err := svc.Update(ctx, created.ID, upd)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.I18n["en"].Name != "Daily sign-in v2" {
		t.Fatalf("Update() i18n[en] = %+v, want upserted", updated.I18n["en"])
	}
	if _, ok := updated.I18n["ja"]; ok {
		t.Fatalf("Update() i18n still has ja, want deleted")
	}
	if n := countTaskI18nLang(t, db, created.ID, "ja"); n != 0 {
		t.Fatalf("task_i18n ja rows = %d, want 0 (deleted)", n)
	}

	// Update without i18n key preserves en.
	updated2, err := svc.Update(ctx, created.ID, writeInput("每日签到再改", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Update(no i18n) error = %v", err)
	}
	if updated2.I18n["en"].Name != "Daily sign-in v2" {
		t.Fatalf("Update(no i18n) i18n[en] = %+v, want preserved", updated2.I18n["en"])
	}
}

// TestGormAdminStoreTaskI18nDuplicateLangUpsert pins the composite-primary-key
// upsert: writing the same language twice (across two updates) yields one row.
func TestGormAdminStoreTaskI18nUpsert(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	in := writeInput("每日签到", "sign_in", 1, 10, 1)
	in.I18n = TaskI18nWrite{"en": {Name: "v1", Description: ""}}
	created, err := svc.Create(ctx, in)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	upd := writeInput("每日签到", "sign_in", 1, 10, 1)
	upd.I18n = TaskI18nWrite{"en": {Name: "v2", Description: ""}}
	if _, err := svc.Update(ctx, created.ID, upd); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if n := countTaskI18nLang(t, db, created.ID, "en"); n != 1 {
		t.Fatalf("task_i18n en rows = %d, want 1 (upsert)", n)
	}
}

// TestGormAdminStoreTaskConcurrentDeleteSerializes races several deletes of the
// same unreferenced task over the real GORM adapter and asserts exactly one
// succeeds while the rest report not_found — the row-lock + delete unit of
// work, not an in-memory mutex.
func TestGormAdminStoreTaskConcurrentDeleteSerializes(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	m, err := svc.Create(ctx, writeInput("每日签到", "sign_in", 1, 10, 1))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	const n = 4
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = svc.Delete(ctx, m.ID)
		}(i)
	}
	wg.Wait()

	success, notFound := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case AdminCode(err) == CodeAdminNotFound:
			notFound++
		default:
			t.Fatalf("unexpected delete error: %v", err)
		}
	}
	if success != 1 || notFound != n-1 {
		t.Fatalf("success/notFound = %d/%d, want 1/%d", success, notFound, n-1)
	}
	if c := countTasks(t, db); c != 0 {
		t.Fatalf("task rows = %d, want 0", c)
	}
}

// TestGormLogStoreListAndDelete drives the GORM LogStore over real SQLite: the
// id-desc ordering, the user/task name resolution, the filters and the batch
// delete.
func TestGormLogStoreListAndDelete(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewLogService(NewGormLogStore(db))

	taskID := seedGormTask(t, db, AdminTask{Name: "每日签到", Type: 1, Action: "sign_in", Points: 10, Target: 1, Status: 1})
	if err := db.Exec(`INSERT INTO user (id, name, nick_name) VALUES (1, 'u1', ''), (2, 'u2', 'bob')`).Error; err != nil {
		t.Fatalf("seed users: %v", err)
	}
	seedGormLog(t, db, 1, taskID, "2026-12-10")
	seedGormLog(t, db, 2, taskID, "2026-12-11")

	items, total, err := svc.List(ctx, LogFilter{}, 1, 20)
	if err != nil || total != 2 || len(items) != 2 {
		t.Fatalf("List() = total %d len %d err %v, want 2/2", total, len(items), err)
	}
	if items[0].ID < items[1].ID {
		t.Fatalf("List() not id-desc: %d then %d", items[0].ID, items[1].ID)
	}
	// id desc: the second seeded log (user 2) is first.
	if items[0].UserName != "bob" || items[1].UserName != "u1" {
		t.Fatalf("List() user names = %q / %q, want bob / u1", items[0].UserName, items[1].UserName)
	}
	if items[0].TaskName != "每日签到" {
		t.Fatalf("List() task name = %q, want 每日签到", items[0].TaskName)
	}

	// Filter by user.
	uid := int64(1)
	_, total, err = svc.List(ctx, LogFilter{UserID: &uid}, 1, 20)
	if err != nil || total != 1 {
		t.Fatalf("List(user_id=1) total = %d err %v, want 1", total, err)
	}

	// Batch delete one row.
	deleted, err := svc.Delete(ctx, []int64{items[1].ID})
	if err != nil || deleted != 1 {
		t.Fatalf("Delete() = %d err %v, want 1", deleted, err)
	}
	_, total, _ = svc.List(ctx, LogFilter{}, 1, 20)
	if total != 1 {
		t.Fatalf("remaining rows = %d, want 1", total)
	}
}

// TestGormLogStoreNormalizesDatetimeColumns drives the wave-12 S71802 P1 fix
// for the task_log list: a DATE / DATETIME column scanned by the production
// parseTime=true MySQL dialector arrives as RFC3339/RFC3339Nano text; the list
// must return log_date as "2006-01-02" and claimed_at/created_at as
// "2006-01-02 15:04:05".
func TestGormLogStoreNormalizesDatetimeColumns(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	svc := NewLogService(NewGormLogStore(db))

	taskID := seedGormTask(t, db, AdminTask{Name: "每日签到", Type: 1, Action: "sign_in", Points: 10, Target: 1, Status: 1})
	if err := db.Exec(
		`INSERT INTO task_log (user_id, task_id, action, progress, status, points, log_date, claimed_at, created_at)
		 VALUES (1, ?, '', 2, 2, 5, '2026-12-10T00:00:00Z', '2026-12-10T12:34:56Z', '2026-12-10T08:00:00Z')`,
		taskID,
	).Error; err != nil {
		t.Fatalf("seed log: %v", err)
	}

	items, total, err := svc.List(ctx, LogFilter{}, 1, 20)
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("List() = total %d len %d err %v, want 1/1", total, len(items), err)
	}
	row := items[0]
	if row.LogDate != "2026-12-10" {
		t.Fatalf("List() log_date = %q, want 2026-12-10", row.LogDate)
	}
	if row.ClaimedAt == nil || *row.ClaimedAt != "2026-12-10 12:34:56" {
		t.Fatalf("List() claimed_at = %v, want 2026-12-10 12:34:56", row.ClaimedAt)
	}
	if row.CreatedAt == nil || *row.CreatedAt != "2026-12-10 08:00:00" {
		t.Fatalf("List() created_at = %v, want 2026-12-10 08:00:00", row.CreatedAt)
	}
}

// TestIsDuplicateKeyMySQLText pins the raw MySQL 1062 fallback: a driver error
// carrying the "Duplicate entry" text (when TranslateError is off) is still
// recognized as a unique-key conflict, so it maps to task_action_duplicate
// rather than a 500.
func TestIsDuplicateKeyMySQLText(t *testing.T) {
	if !isDuplicateKey(errors.New(`Error 1062 (23000): Duplicate entry 'sign_in' for key 'task.uk_action'`)) {
		t.Fatal("isDuplicateKey(MySQL 1062 text) = false, want true")
	}
	if !isDuplicateKey(gorm.ErrDuplicatedKey) {
		t.Fatal("isDuplicateKey(gorm.ErrDuplicatedKey) = false, want true")
	}
	if isDuplicateKey(errors.New("some other error")) {
		t.Fatal("isDuplicateKey(other) = true, want false")
	}
}

// taskListGormStore is a minimal task.ListStore adapter over the real SQLite
// task table, used to compose the disable → ListForUser acceptance over a real
// database (not the in-memory double).
type taskListGormStore struct {
	db *gorm.DB
}

func (s *taskListGormStore) ListEnabledTasks(ctx context.Context) ([]task.Task, error) {
	var rows []struct {
		ID     int64
		Type   int
		Name   string
		Action string
		Points int64
		Target int64
	}
	if err := s.db.WithContext(ctx).Raw(
		"SELECT id, type, name, action, points, target FROM task WHERE status = 1 ORDER BY sort ASC, id ASC",
	).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]task.Task, 0, len(rows))
	for _, r := range rows {
		out = append(out, task.Task{
			ID: r.ID, Type: task.TaskType(r.Type), Name: r.Name, Action: r.Action, Points: r.Points, Target: r.Target,
		})
	}
	return out, nil
}

func (s *taskListGormStore) FindLog(ctx context.Context, userID, taskID int64, logDate string) (*task.TaskLog, bool, error) {
	var r struct {
		Status   int
		Progress int64
		Points   int64
	}
	err := s.db.WithContext(ctx).Raw(
		"SELECT status, progress, points FROM task_log WHERE user_id = ? AND task_id = ? AND log_date = ?",
		userID, taskID, logDate,
	).Row().Scan(&r.Status, &r.Progress, &r.Points)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &task.TaskLog{Status: task.Status(r.Status), Progress: r.Progress, Points: r.Points}, true, nil
}

// TestGormAdminDisableThenListForUserExcludes is the task's positive acceptance
// over a real database: after the GORM admin service disables a task, the
// member task list (task.Service.ListForUser, wired to the same task table)
// no longer returns it.
func TestGormAdminDisableThenListForUserExcludes(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	admin := NewAdminService(NewGormAdminStore(db))
	userTasks := task.NewWithList(nil, nil, &taskListGormStore{db: db})

	created, err := admin.Create(ctx, WriteInput{
		Name: strp("每日签到"), Type: intp(1), Action: strp("sign_in"),
		Points: i64p(10), Target: i64p(1), Status: intp(StatusEnabled),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	items, err := userTasks.ListForUser(ctx, 1)
	if err != nil {
		t.Fatalf("ListForUser(enabled) error = %v", err)
	}
	if len(items) != 1 || items[0].ID != created.ID {
		t.Fatalf("ListForUser(enabled) = %+v, want the enabled task", items)
	}

	_, err = admin.Update(ctx, created.ID, WriteInput{
		Name: strp("每日签到"), Type: intp(1), Action: strp("sign_in"),
		Points: i64p(10), Target: i64p(1), Status: intp(StatusDisabled),
	})
	if err != nil {
		t.Fatalf("Update(status=0) error = %v", err)
	}

	items, err = userTasks.ListForUser(ctx, 1)
	if err != nil {
		t.Fatalf("ListForUser(disabled) error = %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("ListForUser(disabled) = %+v, want empty", items)
	}
}
