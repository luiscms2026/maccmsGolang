package schedules_test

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
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	routerschedules "github.com/flipped-aurora/gin-vue-admin/server/router/schedules"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/songzhibin97/gkit/cache/local_cache"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Synthetic role ids used by the test. All data is synthetic; no real
// credentials, keys or business data are involved.
const (
	superAuthorityID  = uint(888)  // D01 super-admin (casbin_rule "888","*","*")
	runAuthorityID    = uint(9530) // schedule.run only
	readAuthorityID   = uint(9531) // schedule.read only
	toggleAuthorityID = uint(9532) // schedule.toggle only
	noAccessAuthority = uint(9533) // no policies at all
)

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// schemaDDL is the synthetic schema: the D01 identity tables (sys_users,
// casbin_rule) plus the D16 schedule tables (schedule_lock, schedule_run).
// Shape mirrors the v11 columns this wiring touches.
var schemaDDL = []string{
	`CREATE TABLE sys_users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME,
		username TEXT,
		password TEXT,
		enable INTEGER NOT NULL DEFAULT 1,
		authority_id INTEGER NOT NULL DEFAULT 888
	)`,
	`CREATE TABLE casbin_rule (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		ptype TEXT,
		v0 TEXT,
		v1 TEXT,
		v2 TEXT,
		v3 TEXT,
		v4 TEXT,
		v5 TEXT
	)`,
	`CREATE TABLE schedule_lock (
		schedule_key TEXT PRIMARY KEY,
		status TEXT NOT NULL DEFAULT 'idle',
		current_run_id INTEGER,
		enabled INTEGER NOT NULL DEFAULT 1,
		updated_at TEXT
	)`,
	`CREATE TABLE schedule_run (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		schedule_key TEXT NOT NULL,
		trigger_type TEXT NOT NULL,
		status TEXT NOT NULL,
		admin_id INTEGER,
		started_at TEXT NOT NULL,
		finished_at TEXT,
		output TEXT
	)`,
}

// enqueueCall records one schedule.run delivery observed through the router's
// enqueuer (the production boundary is the Valkey list; this recording is the
// test-side observable of the same call).
type enqueueCall struct {
	runID int64
	key   string
}

// fixture wires the real JWTAuth middleware + the real schedules router over a
// synthetic SQLite DB, mirroring what initialize.initBizRouter will do.
type fixture struct {
	db         *gorm.DB
	engine     *gin.Engine
	cat        *permissions.Catalog
	enqueues   []enqueueCall
	enqueueErr error
}

// enqueue is the recording Enqueuer the fixture wires into the schedule
// service. It records every delivery and returns the injectable failure.
func (f *fixture) enqueue(_ context.Context, runID int64, key string) error {
	f.enqueues = append(f.enqueues, enqueueCall{runID: runID, key: key})
	return f.enqueueErr
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := openTestDB(t)

	cat, err := permissions.NewCatalog(routerschedules.SchedulePoints()...)
	if err != nil {
		t.Fatalf("schedule catalog: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	protected := r.Group("/")
	protected.Use(middleware.JWTAuth())

	f := &fixture{db: db, engine: r, cat: cat}
	(&routerschedules.ScheduleRouter{}).InitScheduleRouter(protected, db, f.enqueue)

	return f
}

// setupGlobals configures the global state that middleware.JWTAuth and the JWT
// helpers read, and restores it afterwards.
func (f *fixture) setupGlobals(t *testing.T) {
	t.Helper()
	oldDB := global.GVA_DB
	oldCfg := global.GVA_CONFIG
	oldCache := global.BlackCache
	oldLog := global.GVA_LOG
	t.Cleanup(func() {
		global.GVA_DB = oldDB
		global.GVA_CONFIG = oldCfg
		global.BlackCache = oldCache
		global.GVA_LOG = oldLog
	})
	global.GVA_DB = f.db
	global.GVA_CONFIG.JWT.SigningKey = "closeout-t07-test-signing-key"
	global.GVA_CONFIG.JWT.ExpiresTime = "168h"
	global.GVA_CONFIG.JWT.BufferTime = "24h"
	global.GVA_CONFIG.JWT.Issuer = "closeout-t07-test"
	global.BlackCache = local_cache.NewCache(local_cache.SetDefaultExpire(24 * time.Hour))
	global.GVA_LOG = zap.NewNop()
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "schedules-router.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedUser(t *testing.T, db *gorm.DB, username string, enable int, authorityID uint) uint {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable, authority_id)
		 VALUES (?, ?, NULL, ?, ?, ?, ?)`,
		now, now, username, "x", enable, authorityID,
	).Error; err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	var id uint
	if err := db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

func seedRules(t *testing.T, db *gorm.DB, rules [][]string) {
	t.Helper()
	for _, r := range rules {
		if err := db.Exec(`INSERT INTO casbin_rule (ptype, v0, v1, v2) VALUES ('p', ?, ?, ?)`, r[0], r[1], r[2]).Error; err != nil {
			t.Fatalf("seed rule %v: %v", r, err)
		}
	}
}

func seedSuperRole(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedRules(t, db, permissions.NewSet(permissions.Wildcard).
		ToCasbinRules(strconv.FormatUint(uint64(superAuthorityID), 10)))
}

// seedPointRole seeds a role with the given schedule point names resolved
// through the schedule catalog (so the test also proves SchedulePoints is the
// exact mapping the runtime check consumes).
func seedPointRole(t *testing.T, db *gorm.DB, cat *permissions.Catalog, roleID uint, points ...string) {
	t.Helper()
	set, err := cat.Resolve(points)
	if err != nil {
		t.Fatalf("resolve points %v: %v", points, err)
	}
	seedRules(t, db, set.ToCasbinRules(strconv.FormatUint(uint64(roleID), 10)))
}

// seedLock seeds a schedule_lock row so Trigger has a well-formed lock row to
// lock (mirrors the migration that seeds one row per registry key).
func seedLock(t *testing.T, db *gorm.DB, key string, enabled int) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO schedule_lock (schedule_key, status, enabled) VALUES (?, 'idle', ?)`,
		key, enabled,
	).Error; err != nil {
		t.Fatalf("seed schedule_lock %s: %v", key, err)
	}
}

func countRunRows(t *testing.T, db *gorm.DB, key string) int64 {
	t.Helper()
	var n int64
	if err := db.Table("schedule_run").Where("schedule_key = ?", key).Count(&n).Error; err != nil {
		t.Fatalf("count schedule_run: %v", err)
	}
	return n
}

func issueToken(t *testing.T, id uint, authorityID uint, username string) string {
	t.Helper()
	j := utils.NewJWT()
	claims := j.CreateClaims(request.BaseClaims{
		UUID:        uuid.New(),
		ID:          id,
		Username:    username,
		NickName:    username,
		AuthorityId: authorityID,
	})
	token, err := j.CreateToken(claims)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	return token
}

func do(t *testing.T, r *gin.Engine, method, path, token, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("x-token", token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w, env
}

// TestD16 is the D16 domain entry for the closeout T07 wiring: the
// /admin/schedules routes are mounted with the real JWTAuth identity chain and
// the real casbin_rule-backed permission resolution, and a wrong-role request
// is rejected before the schedule service is reached (no schedule_run row).
func TestD16(t *testing.T) {
	t.Run("points", func(t *testing.T) {
		t.Run("registration", testD16PointsRegistration)
	})
	t.Run("identity", func(t *testing.T) {
		t.Run("no_token_401", testD16NoToken)
		t.Run("disabled_admin_401_and_no_side_effect", testD16DisabledAdmin)
		t.Run("deleted_admin_401_and_no_side_effect", testD16DeletedAdmin)
	})
	t.Run("permission", func(t *testing.T) {
		t.Run("no_permission_403_and_no_side_effect", testD16NoPermission)
		t.Run("read_only_cannot_run", testD16ReadOnlyCannotRun)
		t.Run("toggle_only_cannot_run", testD16ToggleOnlyCannotRun)
		t.Run("authorized_run_writes_run", testD16AuthorizedRun)
		t.Run("enqueue_failure_recovers", testD16EnqueueFailureRecovers)
		t.Run("super_admin_wildcard", testD16SuperAdmin)
	})
}

func testD16PointsRegistration(t *testing.T) {
	pts := routerschedules.SchedulePoints()
	if len(pts) != 3 {
		t.Fatalf("SchedulePoints len = %d, want 3", len(pts))
	}
	byName := make(map[string]permissions.Point, len(pts))
	for _, p := range pts {
		byName[p.Name] = p
	}
	read, ok := byName["schedule.read"]
	if !ok || len(read.Actions) != 2 {
		t.Fatalf("schedule.read point = %+v, want 2 actions", read)
	}
	run, ok := byName["schedule.run"]
	if !ok || len(run.Actions) != 1 ||
		run.Actions[0] != (permissions.Action{Path: "/admin/schedules/:key/run", Method: http.MethodPost}) {
		t.Fatalf("schedule.run point = %+v, want exactly POST /admin/schedules/:key/run", run)
	}
	toggle, ok := byName["schedule.toggle"]
	if !ok || len(toggle.Actions) != 1 ||
		toggle.Actions[0] != (permissions.Action{Path: "/admin/schedules/:key/enabled", Method: http.MethodPut}) {
		t.Fatalf("schedule.toggle point = %+v, want exactly PUT /admin/schedules/:key/enabled", toggle)
	}
}

func testD16NoToken(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	w, _ := do(t, f.engine, http.MethodGet, "/admin/schedules", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no-token GET /admin/schedules = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
}

func testD16NoPermission(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	actorID := seedUser(t, f.db, "no-access", superadmin.EnableNormal, noAccessAuthority)

	token := issueToken(t, actorID, noAccessAuthority, "no-access")
	w, env := do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("no-permission POST run = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "forbidden" {
		t.Fatalf("no-permission error code = %q, want forbidden", code)
	}
	if n := countRunRows(t, f.db, "buffer_flush"); n != 0 {
		t.Fatalf("no-permission trigger wrote %d schedule_run rows, want 0 (no side effect)", n)
	}
}

func testD16ReadOnlyCannotRun(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	seedPointRole(t, f.db, f.cat, readAuthorityID, "schedule.read")
	actorID := seedUser(t, f.db, "reader", superadmin.EnableNormal, readAuthorityID)

	token := issueToken(t, actorID, readAuthorityID, "reader")

	// schedule.read authorizes the list endpoint.
	w, env := do(t, f.engine, http.MethodGet, "/admin/schedules", token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("read-only GET /admin/schedules = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("read-only list envelope code = %d, want 0 (%#v)", env.Code, env)
	}

	// ... but not the run endpoint, with no side effect.
	w, env = do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only POST run = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "forbidden" {
		t.Fatalf("read-only POST run error code = %q, want forbidden", code)
	}
	if n := countRunRows(t, f.db, "buffer_flush"); n != 0 {
		t.Fatalf("read-only trigger wrote %d schedule_run rows, want 0 (no side effect)", n)
	}
}

func testD16ToggleOnlyCannotRun(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	seedPointRole(t, f.db, f.cat, toggleAuthorityID, "schedule.toggle")
	actorID := seedUser(t, f.db, "toggler", superadmin.EnableNormal, toggleAuthorityID)

	token := issueToken(t, actorID, toggleAuthorityID, "toggler")
	w, _ := do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("toggle-only POST run = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if n := countRunRows(t, f.db, "buffer_flush"); n != 0 {
		t.Fatalf("toggle-only trigger wrote %d schedule_run rows, want 0 (no side effect)", n)
	}
}

func testD16AuthorizedRun(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	seedPointRole(t, f.db, f.cat, runAuthorityID, "schedule.run")
	actorID := seedUser(t, f.db, "runner", superadmin.EnableNormal, runAuthorityID)

	token := issueToken(t, actorID, runAuthorityID, "runner")
	w, env := do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("authorized POST run = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("authorized POST run envelope code = %d, want 0 (%#v)", env.Code, env)
	}
	if n := countRunRows(t, f.db, "buffer_flush"); n != 1 {
		t.Fatalf("authorized trigger wrote %d schedule_run rows, want 1", n)
	}
	// The run must be a manual trigger recorded with the actor's id. The
	// response Data field is the run view itself (formatRun), not a wrapper.
	data := env.Data
	if data == nil {
		t.Fatalf("authorized POST run data = %#v, want run view", env.Data)
	}
	if st, _ := data["status"].(string); st != "running" {
		t.Fatalf("authorized run status = %q, want running", st)
	}
	if tt, _ := data["trigger_type"].(string); tt != "manual" {
		t.Fatalf("authorized run trigger_type = %q, want manual", tt)
	}
	if aid, _ := data["admin_id"].(float64); uint(aid) != actorID {
		t.Fatalf("authorized run admin_id = %v, want %d", aid, actorID)
	}
	// Exactly one job was delivered for the successful trigger.
	if len(f.enqueues) != 1 || f.enqueues[0].key != "buffer_flush" || f.enqueues[0].runID == 0 {
		t.Fatalf("enqueues after first trigger = %+v, want exactly one for buffer_flush with a run id", f.enqueues)
	}

	// A second trigger of the same (now running) key is rejected 422 by the
	// service, still with no additional row.
	w, env = do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second POST run = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "schedule_already_running" {
		t.Fatalf("second POST run error code = %q, want schedule_already_running", code)
	}
	if n := countRunRows(t, f.db, "buffer_flush"); n != 1 {
		t.Fatalf("second trigger wrote %d schedule_run rows, want still 1", n)
	}
	if len(f.enqueues) != 1 {
		t.Fatalf("duplicate trigger enqueued %d jobs, want still 1", len(f.enqueues))
	}
}

// testD16EnqueueFailureRecovers pins the fail-closed + recovery contract at the
// real assembly path: when the enqueuer fails, the trigger returns 500 (never a
// false 201), the committed running run is recovered to failed, and the lock is
// reset so a subsequent trigger can proceed.
func testD16EnqueueFailureRecovers(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	seedPointRole(t, f.db, f.cat, runAuthorityID, "schedule.run")
	actorID := seedUser(t, f.db, "runner", superadmin.EnableNormal, runAuthorityID)

	f.enqueueErr = errors.New("valkey unreachable")
	token := issueToken(t, actorID, runAuthorityID, "runner")
	w, env := do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("enqueue-failure POST run = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "internal_error" {
		t.Fatalf("enqueue-failure error code = %q, want internal_error", code)
	}

	// The committed run was recovered: a failed row, not a stuck running one.
	var row struct {
		Status     string
		FinishedAt *string
		Output     *string
	}
	if err := f.db.Table("schedule_run").Select("status, finished_at, output").
		Where("schedule_key = ?", "buffer_flush").Scan(&row).Error; err != nil {
		t.Fatalf("read recovered run: %v", err)
	}
	if row.Status != "failed" || row.FinishedAt == nil {
		t.Fatalf("recovered run = %+v, want failed with finished_at", row)
	}
	var lockStatus string
	if err := f.db.Table("schedule_lock").Select("status").
		Where("schedule_key = ?", "buffer_flush").Scan(&lockStatus).Error; err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if lockStatus != "idle" {
		t.Fatalf("lock status after recovery = %q, want idle", lockStatus)
	}

	// A retry with a healthy enqueuer succeeds — the lock was truly released.
	f.enqueueErr = nil
	w, env = do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("retry POST run = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("retry POST run envelope code = %d, want 0 (%#v)", env.Code, env)
	}
}

func testD16SuperAdmin(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	seedSuperRole(t, f.db)
	actorID := seedUser(t, f.db, "super", superadmin.EnableNormal, superAuthorityID)

	token := issueToken(t, actorID, superAuthorityID, "super")
	w, env := do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("super-admin POST run = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("super-admin POST run envelope code = %d, want 0 (%#v)", env.Code, env)
	}
	if n := countRunRows(t, f.db, "buffer_flush"); n != 1 {
		t.Fatalf("super-admin trigger wrote %d schedule_run rows, want 1", n)
	}
}

func testD16DisabledAdmin(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	seedPointRole(t, f.db, f.cat, runAuthorityID, "schedule.run")
	actorID := seedUser(t, f.db, "disabled", superadmin.EnableFrozen, runAuthorityID)

	token := issueToken(t, actorID, runAuthorityID, "disabled")
	w, env := do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled POST run = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "unauthorized" {
		t.Fatalf("disabled POST run error code = %q, want unauthorized", code)
	}
	if n := countRunRows(t, f.db, "buffer_flush"); n != 0 {
		t.Fatalf("disabled trigger wrote %d schedule_run rows, want 0 (no side effect)", n)
	}
}

func testD16DeletedAdmin(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	seedPointRole(t, f.db, f.cat, runAuthorityID, "schedule.run")

	// A token issued for an admin id that no longer exists in sys_users must be
	// refused 401 before the schedule service is reached.
	token := issueToken(t, 9999, runAuthorityID, "ghost")
	w, _ := do(t, f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("deleted POST run = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if n := countRunRows(t, f.db, "buffer_flush"); n != 0 {
		t.Fatalf("deleted trigger wrote %d schedule_run rows, want 0 (no side effect)", n)
	}
}
