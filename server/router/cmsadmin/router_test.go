package cmsadmin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cmsadminapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	routercmsadmin "github.com/flipped-aurora/gin-vue-admin/server/router/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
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
	superAuthorityID      = uint(888)  // D01 super-admin (casbin_rule "888","*","*")
	readOnlyAuthorityID   = uint(9528) // admin.read only
	configReadAuthorityID = uint(9526) // config.read only
	configPayAuthorityID  = uint(9525) // config_scope.pay only
	noAccessAuthorityID   = uint(9524) // no policies at all
)

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// spySettings counts target reads/writes while delegating to the real settings
// service. It is the instrument for "no authorization => target not read".
type spySettings struct {
	inner  cmsadminapi.SettingsService
	reads  atomic.Int32
	writes atomic.Int32
}

func (s *spySettings) GetForAdmin(ctx context.Context, scope string) (map[string]any, error) {
	s.reads.Add(1)
	return s.inner.GetForAdmin(ctx, scope)
}

func (s *spySettings) Update(ctx context.Context, scope string, patch map[string]any) (map[string]any, error) {
	s.writes.Add(1)
	return s.inner.Update(ctx, scope, patch)
}

// capturedQuery records the SQL and its bind vars for a single GORM query.
type capturedQuery struct {
	sql  string
	vars []interface{}
}

// queryRecorder records every GORM query, letting the test prove that an
// unauthorized admin request never reads the target row.
type queryRecorder struct {
	mu sync.Mutex
	qs []capturedQuery
}

func (r *queryRecorder) register(db *gorm.DB) {
	capture := func(tx *gorm.DB) {
		r.mu.Lock()
		r.qs = append(r.qs, capturedQuery{sql: tx.Statement.SQL.String(), vars: append([]interface{}{}, tx.Statement.Vars...)})
		r.mu.Unlock()
	}
	// Scan() routes through the Row callback chain (finisher_api.go Scan ->
	// Rows -> callbacks.Row), while First/Find route through the Query chain;
	// register on both so every target read is captured.
	_ = db.Callback().Query().After("gorm:query").Register("closeout_t10:capture_query", capture)
	_ = db.Callback().Row().After("gorm:row").Register("closeout_t10:capture_row", capture)
}

// readRowByID reports whether a query `WHERE id = ?` bound to the given id was
// executed (the admin target read).
func (r *queryRecorder) readRowByID(id uint) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range r.qs {
		if !strings.Contains(q.sql, "id = ?") {
			continue
		}
		for _, v := range q.vars {
			if n, ok := asUint(v); ok && n == id {
				return true
			}
		}
	}
	return false
}

func asUint(v interface{}) (uint, bool) {
	switch n := v.(type) {
	case uint:
		return n, true
	case int:
		if n >= 0 {
			return uint(n), true
		}
	case int64:
		if n >= 0 {
			return uint(n), true
		}
	case int32:
		if n >= 0 {
			return uint(n), true
		}
	}
	return 0, false
}

// testScopes builds the settings definition used by the config routes: the
// real pay scope plus a synthetic mail scope (test scaffolding only).
func testScopes() *settings.Definition {
	return settings.NewDefinition(
		settings.PayScope(),
		settings.NewScope("mail",
			settings.Field{Name: "host", Type: settings.TypeString, Default: ""},
		),
	)
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cmsadmin-router.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	stmts := []string{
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
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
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

func seedRole(t *testing.T, db *gorm.DB, cat *permissions.Catalog, roleID uint, points ...string) {
	t.Helper()
	set, err := cat.Resolve(points)
	if err != nil {
		t.Fatalf("resolve points %v: %v", points, err)
	}
	seedRules(t, db, set.ToCasbinRules(strconv.FormatUint(uint64(roleID), 10)))
}

// seedScopeRole seeds a role with the fine config_scope.<scope> policies.
func seedScopeRole(t *testing.T, db *gorm.DB, roleID uint, scope string) {
	t.Helper()
	seedRules(t, db, permissions.NewSet(permissions.ConfigScopePoint(scope).Actions...).
		ToCasbinRules(strconv.FormatUint(uint64(roleID), 10)))
}

// fixture wires the real JWTAuth middleware + the real cmsadmin routers over
// the synthetic SQLite DB, mirroring what initialize.initBizRouter will do.
type fixture struct {
	db     *gorm.DB
	engine *gin.Engine
	rec    *queryRecorder
	spy    *spySettings
	cat    *permissions.Catalog
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := newTestDB(t)
	rec := &queryRecorder{}
	rec.register(db)

	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("default catalog: %v", err)
	}

	svc := settings.New(testScopes(), settings.NewMemoryStore())
	spy := &spySettings{inner: svc}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	protected := r.Group("/")
	protected.Use(middleware.JWTAuth())

	(&routercmsadmin.AdminRouter{}).InitAdminRouter(protected, db)
	(&routercmsadmin.ConfigRouter{}).InitConfigRouter(protected, db, spy)

	return &fixture{db: db, engine: r, rec: rec, spy: spy, cat: cat}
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
	global.GVA_CONFIG.JWT.SigningKey = "closeout-t10-test-signing-key"
	global.GVA_CONFIG.JWT.ExpiresTime = "168h"
	global.GVA_CONFIG.JWT.BufferTime = "24h"
	global.GVA_CONFIG.JWT.Issuer = "closeout-t10-test"
	global.BlackCache = local_cache.NewCache(local_cache.SetDefaultExpire(24 * time.Hour))
	global.GVA_LOG = zap.NewNop()
}

// issueToken builds a real GVA JWT for the given admin id and authority id.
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

// TestD01 is the D01 domain entry for the closeout T10 wiring: the /admin
// routes are mounted with the real JWTAuth identity chain and the real
// casbin_rule-backed permission resolution, and an unauthorized request is
// rejected before the target is read.
func TestD01(t *testing.T) {
	t.Run("identity", func(t *testing.T) {
		t.Run("no_token_401", testD01NoToken)
	})
	t.Run("admin_permission", func(t *testing.T) {
		t.Run("no_permission_403_and_no_target_read", testD01AdminNoPermission)
		t.Run("authorized_reads_target", testD01AdminAuthorizedReads)
		t.Run("read_only_cannot_update", testD01AdminReadOnlyCannotUpdate)
		t.Run("delete_self_422", testD01AdminDeleteSelf)
	})
	t.Run("config_permission", func(t *testing.T) {
		t.Run("no_permission_403_and_no_read", testD01ConfigNoPermission)
		t.Run("authorized_reads", testD01ConfigAuthorizedReads)
		t.Run("scope_specific", testD01ConfigScopeSpecific)
		t.Run("disabled_admin_401_and_no_read", testD01ConfigDisabledAdmin)
		t.Run("deleted_admin_401_and_no_read", testD01ConfigDeletedAdmin)
	})
}

func testD01NoToken(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	f.seedAdmin(t, "super", superadmin.EnableNormal, superAuthorityID)

	w, _ := do(t, f.engine, http.MethodGet, "/admin/admins", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no-token GET /admin/admins = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
}

func testD01AdminNoPermission(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	actorID := f.seedAdmin(t, "no-access", superadmin.EnableNormal, noAccessAuthorityID)
	targetID := f.seedAdmin(t, "target", superadmin.EnableNormal, readOnlyAuthorityID)

	token := issueToken(t, actorID, noAccessAuthorityID, "no-access")
	w, env := do(t, f.engine, http.MethodGet, "/admin/admins/"+strconv.FormatUint(uint64(targetID), 10), token, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("no-permission GET /admin/admins/%d = %d, want 403 (body %s)", targetID, w.Code, w.Body.String())
	}
	if env.Code == 0 {
		t.Fatalf("no-permission response must be an error envelope, got %#v", env)
	}
	if f.rec.readRowByID(targetID) {
		t.Fatalf("unauthorized request read the target row %d; queries: %v", targetID, f.rec.qs)
	}
}

func testD01AdminAuthorizedReads(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	f.seedRole(t, readOnlyAuthorityID, "admin.read")
	actorID := f.seedAdmin(t, "reader", superadmin.EnableNormal, readOnlyAuthorityID)
	targetID := f.seedAdmin(t, "target", superadmin.EnableNormal, readOnlyAuthorityID)

	token := issueToken(t, actorID, readOnlyAuthorityID, "reader")
	w, env := do(t, f.engine, http.MethodGet, "/admin/admins/"+strconv.FormatUint(uint64(targetID), 10), token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("authorized GET /admin/admins/%d = %d, want 200 (body %s)", targetID, w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("authorized response code = %d, want 0 (env %#v)", env.Code, env)
	}
	if !f.rec.readRowByID(targetID) {
		t.Fatalf("authorized request did not read the target row %d; queries: %v", targetID, f.rec.qs)
	}
}

func testD01AdminReadOnlyCannotUpdate(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	f.seedRole(t, readOnlyAuthorityID, "admin.read")
	actorID := f.seedAdmin(t, "reader", superadmin.EnableNormal, readOnlyAuthorityID)
	targetID := f.seedAdmin(t, "target", superadmin.EnableNormal, readOnlyAuthorityID)

	token := issueToken(t, actorID, readOnlyAuthorityID, "reader")
	w, env := do(t, f.engine, http.MethodPut, "/admin/admins/"+strconv.FormatUint(uint64(targetID), 10), token, `{"name":"renamed"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only PUT /admin/admins/%d = %d, want 403 (body %s)", targetID, w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "forbidden" {
		t.Fatalf("read-only PUT error code = %q, want forbidden", code)
	}
}

func testD01AdminDeleteSelf(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedSuperRole(t, f.db)
	actorID := f.seedAdmin(t, "super", superadmin.EnableNormal, superAuthorityID)

	token := issueToken(t, actorID, superAuthorityID, "super")
	w, env := do(t, f.engine, http.MethodDelete, "/admin/admins/"+strconv.FormatUint(uint64(actorID), 10), token, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("DELETE self = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "admin_delete_self_forbidden" {
		t.Fatalf("DELETE self error code = %q, want admin_delete_self_forbidden", code)
	}
}

func testD01ConfigNoPermission(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	actorID := f.seedAdmin(t, "no-access", superadmin.EnableNormal, noAccessAuthorityID)

	token := issueToken(t, actorID, noAccessAuthorityID, "no-access")
	w, _ := do(t, f.engine, http.MethodGet, "/admin/config/pay", token, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("no-permission GET /admin/config/pay = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if n := f.spy.reads.Load(); n != 0 {
		t.Fatalf("unauthorized config request read the scope %d time(s), want 0", n)
	}
}

func testD01ConfigAuthorizedReads(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	f.seedRole(t, configReadAuthorityID, "config.read")
	actorID := f.seedAdmin(t, "config-reader", superadmin.EnableNormal, configReadAuthorityID)

	token := issueToken(t, actorID, configReadAuthorityID, "config-reader")
	w, env := do(t, f.engine, http.MethodGet, "/admin/config/pay", token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("authorized GET /admin/config/pay = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("authorized config response code = %d, want 0 (env %#v)", env.Code, env)
	}
	if n := f.spy.reads.Load(); n != 1 {
		t.Fatalf("authorized config request reads = %d, want 1", n)
	}
}

func testD01ConfigDisabledAdmin(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	f.seedRole(t, configReadAuthorityID, "config.read")
	actorID := f.seedAdmin(t, "disabled", superadmin.EnableFrozen, configReadAuthorityID)

	// A disabled admin's still-valid token must be refused 401 before the
	// settings service is reached (01-admin.md C: disable does not proactively
	// revoke tokens; every request re-reads enable).
	token := issueToken(t, actorID, configReadAuthorityID, "disabled")
	w, env := do(t, f.engine, http.MethodGet, "/admin/config/pay", token, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled GET /admin/config/pay = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "unauthorized" {
		t.Fatalf("disabled GET error code = %q, want unauthorized", code)
	}
	if n := f.spy.reads.Load(); n != 0 {
		t.Fatalf("disabled config request read the scope %d time(s), want 0", n)
	}

	// The write path must be refused the same way, with no settings write.
	w, _ = do(t, f.engine, http.MethodPut, "/admin/config/pay", token, `{}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled PUT /admin/config/pay = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if n := f.spy.writes.Load(); n != 0 {
		t.Fatalf("disabled config request wrote the scope %d time(s), want 0", n)
	}
}

func testD01ConfigDeletedAdmin(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	f.seedRole(t, configReadAuthorityID, "config.read")

	// A token issued for an admin id that no longer exists in sys_users
	// (deleted) must be refused 401 (identity.ErrUserNotFound) before the
	// settings service is reached.
	token := issueToken(t, 9999, configReadAuthorityID, "ghost")
	w, env := do(t, f.engine, http.MethodGet, "/admin/config/pay", token, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("deleted GET /admin/config/pay = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "unauthorized" {
		t.Fatalf("deleted GET error code = %q, want unauthorized", code)
	}
	if n := f.spy.reads.Load(); n != 0 {
		t.Fatalf("deleted config request read the scope %d time(s), want 0", n)
	}
}

func testD01ConfigScopeSpecific(t *testing.T) {
	f := newFixture(t)
	f.setupGlobals(t)
	seedScopeRole(t, f.db, configPayAuthorityID, "pay")
	actorID := f.seedAdmin(t, "pay-only", superadmin.EnableNormal, configPayAuthorityID)

	token := issueToken(t, actorID, configPayAuthorityID, "pay-only")
	// The fine point authorizes exactly its own scope.
	w, _ := do(t, f.engine, http.MethodGet, "/admin/config/pay", token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("scope-specific GET /admin/config/pay = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	// ... and no other scope.
	w, _ = do(t, f.engine, http.MethodGet, "/admin/config/mail", token, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("scope-specific GET /admin/config/mail = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
}

// seedAdmin seeds an enabled admin with the given role and returns its id.
func (f *fixture) seedAdmin(t *testing.T, username string, enable int, authorityID uint) uint {
	t.Helper()
	return seedUser(t, f.db, username, enable, authorityID)
}

// seedRole seeds a role's Casbin policies from the default catalog points.
func (f *fixture) seedRole(t *testing.T, roleID uint, points ...string) {
	t.Helper()
	seedRole(t, f.db, f.cat, roleID, points...)
}
