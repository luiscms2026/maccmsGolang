// Package contract1002 is the Q1002 cross-package contract regression for the
// D16 schedule domain: 调度手动触发权限与重复请求 (manual-trigger permission +
// duplicate requests). It drives the REAL HTTP router
// (router/schedules.ScheduleRouter — the exact assembly
// initialize.mountBizRouter mounts in production) with the REAL D01 permission
// chain (JWT claims + casbin_rule + cmsusers.Users identity gate), the REAL
// GORM-backed schedule service (schedule_lock / schedule_run) and a recording
// enqueuer standing in for the Valkey schedule.run queue (the production
// boundary; queue delivery and its failure recovery are owned by
// service/jobs/schedule).
//
// Scope audit (why these tests and not others):
//
//   - 重复请求 G01 (16-jobs.md §G.1): the acceptance requires 并发两次 Trigger
//     → one running record + one 422 schedule_already_running, and exactly one
//     schedule_run row. The service-level TestGormConcurrentTriggerDeduplicates
//     proves dedup at the GORM-store layer (no HTTP, no permission, no identity
//     gate); the router-level testD16AuthorizedRun only replays SEQUENTIALLY.
//     This package is the first to fire CONCURRENT HTTP requests through the
//     full permission + identity + service chain (V39609).
//   - 权限 wiring gap (未接线项): schedule.read/run/toggle are declared in
//     router/schedules.SchedulePoints() but are NOT registered into
//     permissions.DefaultCatalog(). The catalog is the name→action bridge used
//     by cmsgrant role-grant and GET /admin/permissions, so a role cannot be
//     granted "schedule.run" by name (permissions.ErrUnknownPoint) and the
//     point directory omits them. The router still authorizes correctly when
//     the (path, method) policies are present in casbin_rule (it reads
//     casbin_rule directly), so this is a catalog-registration gap, not a
//     broken authz check — pinned by a tripwire test that fails once the
//     integrator merges the points.
//   - NOT re-modelled here (already owned by router/schedules/schedules_test.go
//     and api/v1/schedules/schedules_test.go): the permission matrix
//     (no-permission/read-only/toggle-only/super-admin 403/201), the identity
//     gate (no-token/disabled/deleted 401), enqueue-failure recovery,
//     unknown-key 404, and disabled-toggleable 422.
//
// Everything runs with synthetic data only: no network, no real credentials.
package contract1002

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	routerschedule "github.com/flipped-aurora/gin-vue-admin/server/router/schedules"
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

// Synthetic role ids used by the tests. All data is synthetic; no real
// credentials, keys or business data are involved.
const (
	// runAuthorityID holds the schedule.run point (seeded via the real
	// router/schedules.SchedulePoints() declaration).
	runAuthorityID = uint(9530)
	// readAuthorityID holds only schedule.read: it can list schedules but must
	// never trigger one (the coarse-point denial counter-example).
	readAuthorityID = uint(9535)
)

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// schemaDDL is the synthetic schema: the D01 identity tables (sys_users,
// casbin_rule) plus the D16 schedule tables (schedule_lock, schedule_run).
// Shapes mirror the columns this wiring touches (same as the router/schedules
// regression schema).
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

// recordingEnqueuer is a concurrency-safe stand-in for the Valkey schedule.run
// enqueuer. Only the winning trigger enqueues, but the mutex keeps the recording
// safe under -race for the concurrent tests.
type recordingEnqueuer struct {
	mu    sync.Mutex
	calls []enqueueCall
	err   error
}

func (r *recordingEnqueuer) enqueue(_ context.Context, runID int64, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, enqueueCall{runID: runID, key: key})
	return r.err
}

func (r *recordingEnqueuer) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

// fixture wires the real JWTAuth middleware + the real schedules router over a
// synthetic SQLite DB, mirroring what initialize.initBizRouter does.
type fixture struct {
	db       *gorm.DB
	engine   *gin.Engine
	enqueuer *recordingEnqueuer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := openTestDB(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	protected := r.Group("/")
	protected.Use(middleware.JWTAuth())

	f := &fixture{db: db, engine: r, enqueuer: &recordingEnqueuer{}}
	(&routerschedule.ScheduleRouter{}).InitScheduleRouter(protected, db, f.enqueuer.enqueue)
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
	global.GVA_CONFIG.JWT.SigningKey = "contract1002-test-signing-key"
	global.GVA_CONFIG.JWT.ExpiresTime = "168h"
	global.GVA_CONFIG.JWT.BufferTime = "24h"
	global.GVA_CONFIG.JWT.Issuer = "contract1002-test"
	global.BlackCache = local_cache.NewCache(local_cache.SetDefaultExpire(24 * time.Hour))
	global.GVA_LOG = zap.NewNop()
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "contract1002.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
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

// schedulePointActions returns the Casbin actions for one point name from the
// real router/schedules.SchedulePoints() declaration (the exact mapping the
// runtime authorization check consumes).
func schedulePointActions(t *testing.T, name string) []permissions.Action {
	t.Helper()
	for _, p := range routerschedule.SchedulePoints() {
		if p.Name == name {
			return p.Actions
		}
	}
	t.Fatalf("SchedulePoints() has no point %q", name)
	return nil
}

// seedSchedulePoint seeds the policies for one schedule point name into
// casbin_rule under the given role id, proving the point→action mapping and
// keeping the seeded set identical to what a future DefaultCatalog merge would
// produce.
func seedSchedulePoint(t *testing.T, db *gorm.DB, roleID uint, pointName string) {
	t.Helper()
	set := permissions.NewSet(schedulePointActions(t, pointName)...)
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

// doRaw performs one HTTP request and returns the status + decoded envelope
// without failing the test (safe to call from a goroutine).
func doRaw(r *gin.Engine, method, path, token, body string) (int, envelope) {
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
	return w.Code, env
}

func errCode(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

// TestD16 is the D16 domain entry for this contract (the same convention as
// service/jobs/schedule and router/schedules), so
// `go test ./... -run '^TestD16$'` runs real cases.
func TestD16(t *testing.T) {
	t.Run("manual_trigger", func(t *testing.T) {
		t.Run("concurrent_authorized_trigger_deduplicates", testConcurrentAuthorizedTriggerDeduplicates)
		t.Run("concurrent_readonly_denied_no_side_effect", testConcurrentReadonlyDeniedNoSideEffect)
	})
	t.Run("catalog_wiring", func(t *testing.T) {
		t.Run("schedule_points_absent_from_default_catalog", testSchedulePointsAbsentFromDefaultCatalog)
	})
}

// testConcurrentAuthorizedTriggerDeduplicates is the G01 重复请求 acceptance at
// the whole-component HTTP level (V39609): N concurrent authorized
// POST /admin/schedules/:key/run requests serialize on the schedule_lock row,
// exactly one returns 201 with a running run view, the other N-1 return 422
// schedule_already_running, exactly one schedule_run row is written and exactly
// one schedule.run job is enqueued.
func testConcurrentAuthorizedTriggerDeduplicates(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	seedSchedulePoint(t, f.db, runAuthorityID, "schedule.run")
	actorID := seedUser(t, f.db, "runner", superadmin.EnableNormal, runAuthorityID)
	token := issueToken(t, actorID, runAuthorityID, "runner")

	const n = 4
	statuses := make([]int, n)
	codes := make([]string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			status, env := doRaw(f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", token, "")
			statuses[i] = status
			codes[i] = errCode(env)
		}(i)
	}
	wg.Wait()

	created, alreadyRunning := 0, 0
	for i := 0; i < n; i++ {
		switch statuses[i] {
		case http.StatusCreated:
			created++
		case http.StatusUnprocessableEntity:
			if codes[i] != "schedule_already_running" {
				t.Fatalf("request %d: 422 error code = %q, want schedule_already_running", i, codes[i])
			}
			alreadyRunning++
		default:
			t.Fatalf("request %d: status = %d, want 201 or 422 (code %q)", i, statuses[i], codes[i])
		}
	}
	if created != 1 || alreadyRunning != n-1 {
		t.Fatalf("created=%d alreadyRunning=%d, want exactly 1/%d", created, alreadyRunning, n-1)
	}
	if got := countRunRows(t, f.db, "buffer_flush"); got != 1 {
		t.Fatalf("schedule_run rows = %d, want exactly 1", got)
	}
	if got := f.enqueuer.count(); got != 1 {
		t.Fatalf("enqueues = %d, want exactly 1", got)
	}
}

// testConcurrentReadonlyDeniedNoSideEffect is the 权限 failure counter-example
// under concurrency (V39609): a schedule.read-only admin racing an authorized
// trigger is refused 403 before the schedule service is reached, so the
// authorized request still wins exactly once and the denied request contributes
// no schedule_run row and no enqueue.
func testConcurrentReadonlyDeniedNoSideEffect(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedLock(t, f.db, "buffer_flush", 1)
	seedSchedulePoint(t, f.db, runAuthorityID, "schedule.run")
	seedSchedulePoint(t, f.db, readAuthorityID, "schedule.read")

	runner := seedUser(t, f.db, "runner", superadmin.EnableNormal, runAuthorityID)
	reader := seedUser(t, f.db, "reader", superadmin.EnableNormal, readAuthorityID)
	runnerToken := issueToken(t, runner, runAuthorityID, "runner")
	readerToken := issueToken(t, reader, readAuthorityID, "reader")

	statuses := make([]int, 2)
	codes := make([]string, 2)
	var wg sync.WaitGroup
	for i, tok := range []string{runnerToken, readerToken} {
		wg.Add(1)
		go func(i int, tok string) {
			defer wg.Done()
			w, env := doRaw(f.engine, http.MethodPost, "/admin/schedules/buffer_flush/run", tok, "")
			statuses[i] = w
			codes[i] = errCode(env)
		}(i, tok)
	}
	wg.Wait()

	var created, forbidden int
	for i := 0; i < 2; i++ {
		switch statuses[i] {
		case http.StatusCreated:
			created++
		case http.StatusForbidden:
			forbidden++
			if codes[i] != "forbidden" {
				t.Fatalf("denied request %d: error code = %q, want forbidden", i, codes[i])
			}
		default:
			t.Fatalf("request %d: status = %d, want 201 or 403 (body code %q)", i, statuses[i], codes[i])
		}
	}
	if created != 1 || forbidden != 1 {
		t.Fatalf("created=%d forbidden=%d, want exactly 1/1", created, forbidden)
	}
	if n := countRunRows(t, f.db, "buffer_flush"); n != 1 {
		t.Fatalf("schedule_run rows = %d, want exactly 1 (denial has no side effect)", n)
	}
	if got := f.enqueuer.count(); got != 1 {
		t.Fatalf("enqueues = %d, want exactly 1 (denial never enqueues)", got)
	}
}

// testSchedulePointsAbsentFromDefaultCatalog pins the 权限 wiring gap (未接线项):
// schedule.read/run/toggle are declared in router/schedules.SchedulePoints()
// but NOT registered into permissions.DefaultCatalog(). The catalog is the
// name→action bridge for cmsgrant role-grant and GET /admin/permissions, so
// today a role cannot be granted "schedule.run" by name. The router authorizes
// correctly when the policies are present in casbin_rule (it reads casbin_rule
// directly), so this is a catalog-registration gap, not a broken authz check.
// The tripwire fails loudly once the integrator merges the points, forcing the
// merge to be accompanied by an update of this assertion.
func testSchedulePointsAbsentFromDefaultCatalog(t *testing.T) {
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog(): %v", err)
	}

	for _, name := range []string{"schedule.read", "schedule.run", "schedule.toggle"} {
		if _, ok := cat.Point(name); ok {
			t.Fatalf("DefaultCatalog() unexpectedly contains %q — the integrator has merged schedule points; update this tripwire and the accompanying grant-path assertions", name)
		}
	}

	if _, err := cat.Resolve([]string{"schedule.run"}); !errors.Is(err, permissions.ErrUnknownPoint) {
		t.Fatalf("DefaultCatalog().Resolve([schedule.run]) error = %v, want permissions.ErrUnknownPoint (grant path cannot reference schedule.run yet)", err)
	}

	for _, n := range cat.Names() {
		if strings.HasPrefix(n, "schedule.") {
			t.Fatalf("DefaultCatalog().Names() contains %q — schedule points are already wired", n)
		}
	}

	// Positive contrast: the actual declaration exists and maps schedule.run to
	// exactly POST /admin/schedules/:key/run, so the only missing piece is the
	// catalog registration (the router reads casbin_rule directly).
	runActions := schedulePointActions(t, "schedule.run")
	if len(runActions) != 1 ||
		runActions[0] != (permissions.Action{Path: "/admin/schedules/:key/run", Method: http.MethodPost}) {
		t.Fatalf("SchedulePoints() schedule.run = %+v, want exactly POST /admin/schedules/:key/run", runActions)
	}
}
