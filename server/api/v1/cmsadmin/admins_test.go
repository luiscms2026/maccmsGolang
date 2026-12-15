package cmsadmin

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

	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsgrant"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsusers"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	// limitedRoleID is a non-super role seeded with admin.read + admin.update.
	limitedRoleID = 9528
	// deleterRoleID is a non-super role seeded with admin.read + admin.update +
	// admin.delete (passes the coarse delete check but not the target-subset
	// rule against a super-admin target).
	deleterRoleID = 9526
)

// roleSetResolver reads a role's permission set from the real casbin_rule
// table (GVA's Casbin storage format), satisfying both cmsgrant.Resolver and
// this adapter's RoleSetResolver exactly as production wiring would through
// system.CasbinServiceApp.GetPolicyPathByAuthorityId.
type roleSetResolver struct{ db *gorm.DB }

func (r roleSetResolver) SetOf(ctx context.Context, roleID uint) (*permissions.Set, error) {
	type row struct {
		V1 string
		V2 string
	}
	var rows []row
	if err := r.db.WithContext(ctx).Table("casbin_rule").
		Select("v1, v2").
		Where("ptype = ? AND v0 = ?", "p", strconv.FormatUint(uint64(roleID), 10)).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	infos := make([]request.CasbinInfo, 0, len(rows))
	for _, rw := range rows {
		infos = append(infos, request.CasbinInfo{Path: rw.V1, Method: rw.V2})
	}
	return permissions.FromCasbinInfos(infos), nil
}

// headerActor is the test stand-in for the production JWT+Casbin resolver: it
// reads the actor id from the X-Admin-Id header, then resolves that admin's
// role to its Casbin permission set.
type headerActor struct {
	db       *gorm.DB
	resolver roleSetResolver
}

func (h headerActor) Resolve(c *gin.Context) (uint, *permissions.Set, error) {
	n, err := strconv.ParseUint(c.GetHeader("X-Admin-Id"), 10, 64)
	if err != nil || n == 0 {
		return 0, nil, errors.New("missing actor")
	}
	id := uint(n)
	var authorityID uint
	if err := h.db.WithContext(c.Request.Context()).
		Table("sys_users").
		Select("authority_id").
		Where("id = ? AND deleted_at IS NULL", id).
		Scan(&authorityID).Error; err != nil {
		return 0, nil, err
	}
	set, err := h.resolver.SetOf(c.Request.Context(), authorityID)
	if err != nil {
		return 0, nil, err
	}
	return id, set, nil
}

// fixture aggregates the handler + router + shared isolated SQLite database.
type fixture struct {
	db     *gorm.DB
	api    *AdminApi
	router *gin.Engine
	cat    *permissions.Catalog
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "admins.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("default catalog: %v", err)
	}
	resolver := roleSetResolver{db: db}
	manage := cmsgrant.New(db, cat, resolver)
	users := cmsusers.New(db, identity.NewMapIndex(), identity.NewMapCache())
	api := NewAdminApi(db, manage, headerActor{db: db, resolver: resolver}, users, resolver)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAdminRouter(r.Group("/admin"), api)
	return &fixture{db: db, api: api, router: r, cat: cat}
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
		ToCasbinRules(strconv.FormatUint(uint64(superadmin.SuperAdminAuthorityID), 10)))
}

func seedRole(t *testing.T, db *gorm.DB, cat *permissions.Catalog, roleID uint, points ...string) {
	t.Helper()
	set, err := cat.Resolve(points)
	if err != nil {
		t.Fatalf("resolve points %v: %v", points, err)
	}
	seedRules(t, db, set.ToCasbinRules(strconv.FormatUint(uint64(roleID), 10)))
}

func seedSuper(t *testing.T, db *gorm.DB, username string) uint {
	t.Helper()
	return seedUser(t, db, username, superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)
}

func rowExists(t *testing.T, db *gorm.DB, id uint) bool {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT count(*) FROM sys_users WHERE id = ? AND deleted_at IS NULL`, id).Scan(&n).Error; err != nil {
		t.Fatalf("rowExists(%d): %v", id, err)
	}
	return n > 0
}

func rowEnable(t *testing.T, db *gorm.DB, id uint) int {
	t.Helper()
	var enable int
	if err := db.Raw(`SELECT enable FROM sys_users WHERE id = ? AND deleted_at IS NULL`, id).Scan(&enable).Error; err != nil {
		t.Fatalf("rowEnable(%d): %v", id, err)
	}
	return enable
}

// doAs performs an HTTP request as the given actor id and decodes the
// envelope (the envelope type is shared with config_test.go).
func doAs(t *testing.T, r *gin.Engine, method, path, actorID, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if actorID != "" {
		req.Header.Set("X-Admin-Id", actorID)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// TestD01 is the D01 domain entry for the admin-CRUD HTTP slice. It runs the
// acceptance slices this package owns: G03 (last-super protection), G04
// (authorization subset / privilege-escalation counter-examples) and the
// delete-self rule (01-admin A6 硬要求 / issue #833).
func TestD01(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("disable_last_super_admin_protected", testD01G03DisableLastSuperAdminProtected)
		t.Run("concurrent_self_disable_leaves_one_super_admin", testD01G03ConcurrentSelfDisableLeavesOneSuperAdmin)
	})
	t.Run("G04", func(t *testing.T) {
		t.Run("create_grant_wildcard_exceeds_self", testD01G04CreateGrantExceedsSelf)
		t.Run("update_self_auth_forbidden", testD01G04UpdateSelfAuthForbidden)
		t.Run("update_self_name_without_auth_allowed", testD01UpdateSelfNameWithoutAuthAllowed)
		t.Run("delete_super_target_by_limited_rejected_no_side_effect", testD01G04DeleteByRole)
		t.Run("disable_super_target_by_limited_rejected_no_side_effect", testD01G04DisableByRole)
		t.Run("reset_super_password_by_limited_rejected", testD01G04ResetPasswordByRole)
	})
	t.Run("delete_self", func(t *testing.T) {
		t.Run("delete_self_returns_422_admin_delete_self_forbidden", testD01DeleteSelf)
	})
}

// testD01G03DisableLastSuperAdminProtected verifies the HTTP mapping of the
// last-super guard: disabling the only enabled super-admin is refused with 422
// admin_last_super_admin_protected and rolled back (still enabled, no side
// effect).
func testD01G03DisableLastSuperAdminProtected(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	a := seedSuper(t, f.db, "only-super")

	w, env := doAs(t, f.router, http.MethodPut, "/admin/admins/"+strconv.Itoa(int(a))+"/status", strconv.Itoa(int(a)), `{"status":0}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("disable last super: status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != "admin_last_super_admin_protected" {
		t.Fatalf("disable last super: error = %#v, want admin_last_super_admin_protected", env.Data["error"])
	}
	if got := rowEnable(t, f.db, a); got != superadmin.EnableNormal {
		t.Fatalf("受保护的禁用回滚后 enable = %d, want %d", got, superadmin.EnableNormal)
	}
}

// testD01G03ConcurrentSelfDisableLeavesOneSuperAdmin is the HTTP-level
// concurrency counter-example for G03: two enabled super-admins each disabling
// themselves in parallel must leave exactly one enabled super-admin — one
// disable succeeds, the other is refused 422 and rolled back.
func testD01G03ConcurrentSelfDisableLeavesOneSuperAdmin(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	a := seedSuper(t, f.db, "super-a")
	b := seedSuper(t, f.db, "super-b")

	var wg sync.WaitGroup
	codes := make([]int, 2)
	errors2 := make([]string, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		w, env := doAs(t, f.router, http.MethodPut, "/admin/admins/"+strconv.Itoa(int(a))+"/status", strconv.Itoa(int(a)), `{"status":0}`)
		codes[0] = w.Code
		if env.Data != nil {
			if e, ok := env.Data["error"].(string); ok {
				errors2[0] = e
			}
		}
	}()
	go func() {
		defer wg.Done()
		w, env := doAs(t, f.router, http.MethodPut, "/admin/admins/"+strconv.Itoa(int(b))+"/status", strconv.Itoa(int(b)), `{"status":0}`)
		codes[1] = w.Code
		if env.Data != nil {
			if e, ok := env.Data["error"].(string); ok {
				errors2[1] = e
			}
		}
	}()
	wg.Wait()

	var ok, protected int
	for i, code := range codes {
		switch {
		case code == http.StatusOK:
			ok++
		case code == http.StatusUnprocessableEntity && errors2[i] == "admin_last_super_admin_protected":
			protected++
		default:
			t.Fatalf("并发禁用返回意外状态 %d (%s)", code, errors2[i])
		}
	}
	if ok != 1 || protected != 1 {
		t.Fatalf("并发禁用期望 1 成功 + 1 保护，实际成功 %d、保护 %d（codes=%v）", ok, protected, codes)
	}

	var enabled int64
	if err := f.db.Table("sys_users").Where("enable = ? AND authority_id = ? AND deleted_at IS NULL", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID).Count(&enabled).Error; err != nil {
		t.Fatalf("count enabled supers: %v", err)
	}
	if enabled != 1 {
		t.Fatalf("并发禁用后启用超管数 = %d, want 1", enabled)
	}
}

// testD01G04CreateGrantExceedsSelf verifies the grant-subset rule over HTTP:
// a non-super admin POSTing auth:["*"] is refused 403 admin_auth_grant_exceeds_self.
func testD01G04CreateGrantExceedsSelf(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, limitedRoleID, "admin.read", "admin.update")
	limited := seedUser(t, f.db, "limited", superadmin.EnableNormal, limitedRoleID)

	w, env := doAs(t, f.router, http.MethodPost, "/admin/admins", strconv.Itoa(int(limited)), `{"name":"evil","password":"x","auth":["*"]}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("create with auth ['*']: status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != permissions.CodeGrantExceedsSelf {
		t.Fatalf("create with auth ['*']: error = %#v, want %s", env.Data["error"], permissions.CodeGrantExceedsSelf)
	}
}

// testD01G04UpdateSelfAuthForbidden verifies the self-auth-forbidden rule over
// HTTP: an admin PUTting their own auth is refused 403 admin_self_auth_forbidden.
func testD01G04UpdateSelfAuthForbidden(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	a := seedSuper(t, f.db, "self-super")

	w, env := doAs(t, f.router, http.MethodPut, "/admin/admins/"+strconv.Itoa(int(a)), strconv.Itoa(int(a)), `{"auth":["admin.read"]}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("update self auth: status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != permissions.CodeSelfAuthForbidden {
		t.Fatalf("update self auth: error = %#v, want %s", env.Data["error"], permissions.CodeSelfAuthForbidden)
	}
}

// testD01G04DeleteByRole verifies the target-subset rule over HTTP: the SAME
// action (DELETE a super-admin) is allowed for a super-admin actor (200 + row
// gone) and refused for a limited actor (403 admin_target_exceeds_self) with no
// side effect.
func testD01G04DeleteByRole(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, deleterRoleID, "admin.read", "admin.update", "admin.delete")
	actorSuper := seedSuper(t, f.db, "super-actor")
	targetAllowed := seedSuper(t, f.db, "super-target-allowed")
	targetDenied := seedSuper(t, f.db, "super-target-denied")
	limited := seedUser(t, f.db, "limited-deleter", superadmin.EnableNormal, deleterRoleID)

	// 允许：超管删除另一超管 → 200，目标软删除（副作用可见）。
	w, _ := doAs(t, f.router, http.MethodDelete, "/admin/admins/"+strconv.Itoa(int(targetAllowed)), strconv.Itoa(int(actorSuper)), "")
	if w.Code != http.StatusOK {
		t.Fatalf("super delete super: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if rowExists(t, f.db, targetAllowed) {
		t.Fatal("超管删除后目标应不可见（软删除）")
	}

	// 拒绝：受限管理员（持 admin.delete 但非超管）删除超管 → 403 且无副作用。
	w, env := doAs(t, f.router, http.MethodDelete, "/admin/admins/"+strconv.Itoa(int(targetDenied)), strconv.Itoa(int(limited)), "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("limited delete super: status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != permissions.CodeTargetExceedsSelf {
		t.Fatalf("limited delete super: error = %#v, want %s", env.Data["error"], permissions.CodeTargetExceedsSelf)
	}
	if !rowExists(t, f.db, targetDenied) {
		t.Fatal("越权删除必须无副作用：目标超管应仍存在")
	}
}

// testD01G04DisableByRole verifies the target-subset rule on the status path:
// the SAME action (disable a super-admin) is allowed for a super actor and
// refused for a limited actor with no side effect.
func testD01G04DisableByRole(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, limitedRoleID, "admin.read", "admin.update")
	actorSuper := seedSuper(t, f.db, "super-actor")
	targetAllowed := seedSuper(t, f.db, "super-target-allowed")
	targetDenied := seedSuper(t, f.db, "super-target-denied")
	limited := seedUser(t, f.db, "limited", superadmin.EnableNormal, limitedRoleID)

	w, _ := doAs(t, f.router, http.MethodPut, "/admin/admins/"+strconv.Itoa(int(targetAllowed))+"/status", strconv.Itoa(int(actorSuper)), `{"status":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("super disable super: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := rowEnable(t, f.db, targetAllowed); got != superadmin.EnableFrozen {
		t.Fatalf("超管禁用后 enable = %d, want %d", got, superadmin.EnableFrozen)
	}

	w, env := doAs(t, f.router, http.MethodPut, "/admin/admins/"+strconv.Itoa(int(targetDenied))+"/status", strconv.Itoa(int(limited)), `{"status":0}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("limited disable super: status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != permissions.CodeTargetExceedsSelf {
		t.Fatalf("limited disable super: error = %#v, want %s", env.Data["error"], permissions.CodeTargetExceedsSelf)
	}
	if got := rowEnable(t, f.db, targetDenied); got != superadmin.EnableNormal {
		t.Fatalf("越权禁用必须无副作用：目标超管 enable = %d, want %d", got, superadmin.EnableNormal)
	}
}

// testD01G04ResetPasswordByRole verifies the target-subset rule on the
// password-reset path: a limited admin resetting a super-admin's password is
// refused 403 admin_target_exceeds_self.
func testD01G04ResetPasswordByRole(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, limitedRoleID, "admin.read", "admin.update")
	limited := seedUser(t, f.db, "limited", superadmin.EnableNormal, limitedRoleID)
	superTarget := seedSuper(t, f.db, "super-target")

	w, env := doAs(t, f.router, http.MethodPut, "/admin/admins/"+strconv.Itoa(int(superTarget))+"/password", strconv.Itoa(int(limited)), `{"new_password":"newpass123"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("limited reset super password: status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != permissions.CodeTargetExceedsSelf {
		t.Fatalf("limited reset super password: error = %#v, want %s", env.Data["error"], permissions.CodeTargetExceedsSelf)
	}
}

// testD01UpdateSelfNameWithoutAuthAllowed pins v11 array_key_exists('auth')
// semantics: PUT /admin/admins/{self} without an auth key must not hit
// admin_self_auth_forbidden and must apply the basic-field update.
func testD01UpdateSelfNameWithoutAuthAllowed(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	a := seedSuper(t, f.db, "self-super")

	w, _ := doAs(t, f.router, http.MethodPut, "/admin/admins/"+strconv.Itoa(int(a)), strconv.Itoa(int(a)), `{"name":"renamed-self"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update self name without auth: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var got string
	if err := f.db.Raw(`SELECT username FROM sys_users WHERE id = ?`, a).Scan(&got).Error; err != nil {
		t.Fatalf("read username: %v", err)
	}
	if got != "renamed-self" {
		t.Fatalf("username = %q, want renamed-self", got)
	}

	// Updating a missing target still maps to 404 even for a wildcard actor.
	w, env := doAs(t, f.router, http.MethodPut, "/admin/admins/999999", strconv.Itoa(int(a)), `{"name":"ghost"}`)
	if w.Code != http.StatusNotFound || env.Data["error"] != "not_found" {
		t.Fatalf("update missing target: status=%d error=%v, want 404 not_found", w.Code, env.Data["error"])
	}
}

// testD01DeleteSelf verifies the delete-self rule: DELETE /admin/admins/{self}
// returns 422 admin_delete_self_forbidden and leaves the row untouched.
func testD01DeleteSelf(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	a := seedSuper(t, f.db, "self-super")

	w, env := doAs(t, f.router, http.MethodDelete, "/admin/admins/"+strconv.Itoa(int(a)), strconv.Itoa(int(a)), "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("delete self: status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != "admin_delete_self_forbidden" {
		t.Fatalf("delete self: error = %#v, want admin_delete_self_forbidden", env.Data["error"])
	}
	if !rowExists(t, f.db, a) {
		t.Fatal("delete self 必须无副作用：账号应仍存在")
	}
	if got := rowEnable(t, f.db, a); got != superadmin.EnableNormal {
		t.Fatalf("delete self 后 enable = %d, want %d", got, superadmin.EnableNormal)
	}
}
