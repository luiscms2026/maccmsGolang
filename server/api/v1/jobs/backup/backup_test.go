package backup

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobsbackup "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/backup"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// openTestDB opens a temp-file SQLite and migrates db_backup_task (all synthetic
// data, file under t.TempDir()).
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "backup.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&jobsbackup.Task{}); err != nil {
		t.Fatalf("migrate db_backup_task: %v", err)
	}
	return db
}

// newTestService builds a real BackupTaskService over SQLite + memory object
// store + a successful enqueuer (the HTTP adapter tests exercise the mapping
// layer; the real Valkey delivery and its failure semantics are covered in the
// service package).
func newTestService(t *testing.T) (*jobsbackup.BackupTaskService, *gorm.DB, *jobsbackup.MemoryObjectStore) {
	t.Helper()
	db := openTestDB(t)
	objects := jobsbackup.NewMemoryObjectStore()
	svc := jobsbackup.New(db, objects, func(_ context.Context, _ string, _ []byte) error { return nil })
	return svc, db, objects
}

// seedDoneBackup registers a backup, claims it and marks it done with the given
// checksum and an object artifact, returning its id.
func seedDoneBackup(t *testing.T, svc *jobsbackup.BackupTaskService, checksum string) uint64 {
	t.Helper()
	row, err := svc.RegisterBackup(context.Background(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}
	if _, _, err := svc.Claim(context.Background(), row.ID); err != nil {
		t.Fatalf("claim backup: %v", err)
	}
	if err := svc.MarkDone(context.Background(), row.ID, jobsbackup.MarkDoneExtra{
		ObjectKey:  "db-backups/" + strconv.FormatUint(row.ID, 10) + ".jsonl",
		Checksum:   checksum,
		SizeBytes:  128,
		TableCount: 3,
		RowCount:   9,
	}); err != nil {
		t.Fatalf("mark done backup: %v", err)
	}
	return row.ID
}

// newRouter builds a test engine with the /admin/database/backups route family
// mounted under /admin.
func newRouter(api *BackupApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitBackupRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// errData returns the data.error machine code from an error envelope.
func errData(env envelope) string {
	var m map[string]string
	if err := json.Unmarshal(env.Data, &m); err != nil {
		return ""
	}
	return m["error"]
}

// dataMap decodes the success data object for field assertions.
func dataMap(t *testing.T, env envelope) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

func checksumA() string { return strings.Repeat("a", 64) }
func checksumB() string { return strings.Repeat("b", 64) }

// ---- acceptance: permission separation & default deny ----

func TestAllEndpointsDefaultDenyWithoutActor(t *testing.T) {
	api := NewBackupApi(nil, nil)
	r := newRouter(api)

	cases := []struct{ method, path string }{
		{http.MethodPost, "/admin/database/backups"},
		{http.MethodGet, "/admin/database/backups"},
		{http.MethodGet, "/admin/database/backups/1"},
		{http.MethodDelete, "/admin/database/backups/1"},
		{http.MethodPost, "/admin/database/backups/1/restore"},
	}
	for _, tc := range cases {
		w, env := do(t, r, tc.method, tc.path, "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: expected 403 without actor, got %d", tc.method, tc.path, w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("%s %s: expected forbidden envelope, got %#v", tc.method, tc.path, env)
		}
	}
}

func TestCreateBackupForbiddenWithoutBackupPoint(t *testing.T) {
	// database.read alone does not authorize the create endpoint.
	svc, _, _ := newTestService(t)
	set := permissions.NewSet(backupActionList, backupActionDetail)
	api := NewBackupApi(svc, fakeActor{id: 1, set: set})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/database/backups", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without database.backup, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestRestoreForbiddenWithoutRestorePoint(t *testing.T) {
	// The whole point of the separation: database.backup (create action) does
	// NOT authorize the destructive restore endpoint.
	svc, _, _ := newTestService(t)
	seedDoneBackup(t, svc, checksumA())
	set := permissions.NewSet(backupActionCreate)
	api := NewBackupApi(svc, fakeActor{id: 1, set: set})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/database/backups/1/restore", `{"checksum":"`+checksumA()+`"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without database.restore, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestRestoreAllowedWithRestorePointOnly(t *testing.T) {
	// database.restore alone (no database.backup) authorizes the restore
	// endpoint, proving the two points are independent.
	svc, _, _ := newTestService(t)
	seedDoneBackup(t, svc, checksumA())
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionRestore)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/database/backups/1/restore", `{"checksum":"`+checksumA()+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 with database.restore, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	d := dataMap(t, env)
	if d["type"] != "restore" {
		t.Fatalf("type = %#v, want restore", d["type"])
	}
	if d["source_backup_id"] != float64(1) {
		t.Fatalf("source_backup_id = %#v, want 1", d["source_backup_id"])
	}
}

func TestUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	api := NewBackupApi(nil, fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/database/backups", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on resolve error, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "unauthorized" {
		t.Fatalf("expected unauthorized envelope, got %#v", env)
	}
}

// ---- acceptance: restore checksum mismatch -> 422, no new restore row ----

func TestRestoreChecksumMismatch422NoRow(t *testing.T) {
	svc, db, _ := newTestService(t)
	seedDoneBackup(t, svc, checksumA())
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionRestore)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/database/backups/1/restore", `{"checksum":"`+checksumB()+`"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on checksum mismatch, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != "db_restore_checksum_mismatch" {
		t.Fatalf("expected db_restore_checksum_mismatch envelope, got %#v", env)
	}
	// 无新增还原行：只有那一行备份。
	var total, restoreCount int64
	if err := db.Model(&jobsbackup.Task{}).Count(&total).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if err := db.Model(&jobsbackup.Task{}).Where("type = ?", jobsbackup.TypeRestore).Count(&restoreCount).Error; err != nil {
		t.Fatalf("count restore rows: %v", err)
	}
	if total != 1 || restoreCount != 0 {
		t.Fatalf("rows after mismatch = total %d restore %d, want 1/0", total, restoreCount)
	}
}

func TestRestoreNotReady422(t *testing.T) {
	// Backup still queued (not done).
	svc, _, _ := newTestService(t)
	row, err := svc.RegisterBackup(context.Background(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionRestore)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/database/backups/"+strconv.FormatUint(row.ID, 10)+"/restore", `{"checksum":"`+checksumA()+`"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for not-ready target, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "db_backup_not_ready" {
		t.Fatalf("expected db_backup_not_ready envelope, got %#v", env)
	}
}

func TestRestoreNotFound404(t *testing.T) {
	svc, _, _ := newTestService(t)
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionRestore)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/database/backups/999/restore", `{"checksum":"`+checksumA()+`"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing target, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

func TestRestoreChecksumFormatInvalid422(t *testing.T) {
	svc, _, _ := newTestService(t)
	seedDoneBackup(t, svc, checksumA())
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionRestore)})
	r := newRouter(api)

	for _, body := range []string{
		`{}`,
		`{"checksum":"short"}`,
		`{"checksum":"` + strings.ToUpper(checksumA()) + `"}`, // uppercase hex rejected
		`{"checksum":123}`,
	} {
		w, env := do(t, r, http.MethodPost, "/admin/database/backups/1/restore", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

// ---- V04622: create backup ----

func TestCreateBackupReturns201WithView(t *testing.T) {
	svc, _, _ := newTestService(t)
	api := NewBackupApi(svc, fakeActor{id: 42, set: permissions.NewSet(backupActionCreate)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/database/backups", `{"tables":["vod","art","vod"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	d := dataMap(t, env)
	if d["type"] != "backup" || d["status"] != "queued" {
		t.Fatalf("created view = %#v, want queued backup", d)
	}
	tables, _ := d["tables"].([]any)
	if len(tables) != 2 {
		t.Fatalf("tables = %#v, want deduped [vod art]", d["tables"])
	}
}

func TestCreateBackupEmptyBodyAllTables(t *testing.T) {
	svc, _, _ := newTestService(t)
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionCreate)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/database/backups", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("empty body: expected 201, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("empty body: expected code 0, got %#v", env)
	}
	d := dataMap(t, env)
	if d["tables"] != nil {
		t.Fatalf("tables = %#v, want null (all tables)", d["tables"])
	}
}

func TestCreateBackupInvalidTables422(t *testing.T) {
	svc, _, _ := newTestService(t)
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionCreate)})
	r := newRouter(api)

	for _, body := range []string{
		`{"tables":"vod"}`,
		`{"tables":[1,2]}`,
		`{"tables":{"a":"b"}}`,
		`{"tables":["vod",123]}`,
	} {
		w, env := do(t, r, http.MethodPost, "/admin/database/backups", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

// ---- V04668: list backups ----

func TestListRequiresReadPoint(t *testing.T) {
	svc, _, _ := newTestService(t)
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionCreate)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/database/backups", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without database.read, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestListReturnsBackupsOnly(t *testing.T) {
	svc, _, _ := newTestService(t)
	seedDoneBackup(t, svc, checksumA())
	// A restore row must not appear in the backup list.
	if _, err := svc.RequestRestore(context.Background(), 1, checksumA()); err != nil {
		t.Fatalf("request restore: %v", err)
	}
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionList)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/database/backups", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	d := dataMap(t, env)
	items, _ := d["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1 (backup only, restore excluded)", len(items))
	}
	pag, _ := d["pagination"].(map[string]any)
	if pag["total"] != float64(1) {
		t.Fatalf("pagination.total = %#v, want 1", pag["total"])
	}
}

func TestListRejectsBadPagination422(t *testing.T) {
	svc, _, _ := newTestService(t)
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionList)})
	r := newRouter(api)

	for _, q := range []string{"page=0", "page=abc", "per_page=0", "per_page=101", "per_page=abc"} {
		w, env := do(t, r, http.MethodGet, "/admin/database/backups?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: expected 422, got %d", q, w.Code)
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("query %q: expected validation_failed, got %#v", q, env)
		}
	}
}

// ---- V04710: show detail ----

func TestShowRequiresReadPoint(t *testing.T) {
	svc, _, _ := newTestService(t)
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionCreate)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/database/backups/1", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without database.read, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestShowNotFound404(t *testing.T) {
	svc, _, _ := newTestService(t)
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionDetail)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/database/backups/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

func TestShowReturnsDetail(t *testing.T) {
	svc, _, _ := newTestService(t)
	id := seedDoneBackup(t, svc, checksumA())
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionDetail)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/database/backups/"+strconv.FormatUint(id, 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["type"] != "backup" || d["status"] != "done" {
		t.Fatalf("detail = %#v, want done backup", d)
	}
	if d["checksum"] != checksumA() {
		t.Fatalf("checksum = %#v, want %q", d["checksum"], checksumA())
	}
	if d["size_bytes"] != float64(128) {
		t.Fatalf("size_bytes = %#v, want 128", d["size_bytes"])
	}
	// object_key must never be exposed.
	if _, present := d["object_key"]; present {
		t.Fatalf("detail leaks object_key: %#v", d)
	}
}

// ---- V04748: delete backup ----

func TestDestroyRequiresDeletePoint(t *testing.T) {
	// database.backup (create action) alone does not authorize delete.
	svc, _, _ := newTestService(t)
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionCreate)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/database/backups/1", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without database.backup_delete, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestDestroyRemovesRowAndObject(t *testing.T) {
	svc, db, objects := newTestService(t)
	id := seedDoneBackup(t, svc, checksumA())
	key := "db-backups/" + strconv.FormatUint(id, 10) + ".jsonl"
	if err := objects.Put(context.Background(), key, []byte("dump")); err != nil {
		t.Fatalf("put object: %v", err)
	}
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionDelete)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/database/backups/"+strconv.FormatUint(id, 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if objects.Has(key) {
		t.Fatal("object still present after delete")
	}
	var n int64
	if err := db.Model(&jobsbackup.Task{}).Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if n != 0 {
		t.Fatalf("rows after delete = %d, want 0", n)
	}
}

func TestDestroyRunningReturns422(t *testing.T) {
	svc, _, _ := newTestService(t)
	row, err := svc.RegisterBackup(context.Background(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}
	if _, _, err := svc.Claim(context.Background(), row.ID); err != nil {
		t.Fatalf("claim backup: %v", err)
	}
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionDelete)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/database/backups/"+strconv.FormatUint(row.ID, 10), "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for running task, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "db_backup_not_ready" {
		t.Fatalf("expected db_backup_not_ready envelope, got %#v", env)
	}
}

func TestDestroyRestoreRow404(t *testing.T) {
	svc, _, _ := newTestService(t)
	seedDoneBackup(t, svc, checksumA())
	restore, err := svc.RequestRestore(context.Background(), 1, checksumA())
	if err != nil {
		t.Fatalf("request restore: %v", err)
	}
	api := NewBackupApi(svc, fakeActor{id: 1, set: permissions.NewSet(backupActionDelete)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/database/backups/"+strconv.FormatUint(restore.ID, 10), "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for restore row, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "not_found" {
		t.Fatalf("expected not_found envelope, got %#v", env)
	}
}

// ---- helper sanity ----

func TestPathIDRejectsNonNumeric(t *testing.T) {
	api := NewBackupApi(nil, fakeActor{id: 1, set: permissions.NewSet(backupActionDetail)})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/database/backups/abc", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for non-numeric id, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "validation_failed" {
		t.Fatalf("expected validation_failed envelope, got %#v", env)
	}
}
