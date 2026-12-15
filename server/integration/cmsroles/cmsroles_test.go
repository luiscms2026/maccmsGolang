// Package cmsroles holds the D01 "menu + authorization subset" integration
// slice. It composes the two service-layer slices already implemented — the
// role-visible menu tree builder (service/cmsadmin/menus) and the permission
// point catalog (service/cmsadmin/permissions) — over a shared synthetic GVA
// store, exercising the wiring an integrator will perform when mounting the
// admin routes:
//
//   - a role's Casbin policy set, expanded through permissions.DefaultCatalog,
//     decides which top-level menus are visible (Catalog.MenusFor);
//   - the GVA sys_authority_menus join yields the role's granted menu rows
//     (mirroring MenuService.getMenuTreeMap's row loading);
//   - menus.BuildTree turns those rows into the visible tree and surfaces
//     orphaned children that GVA getChildrenList would silently drop.
//
// No rule is re-modeled here: the invariants stay in the two service packages;
// this slice only wires them together over synthetic SQLite data. The
// authorization subset acceptance is 01-admin.md G4.
package cmsroles

import (
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/menus"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	// rwRoleID holds admin.read + admin.update (menu "admin").
	rwRoleID = 9528
	// readRoleID holds admin.read only (menu "admin"), a strict action subset.
	readRoleID = 9527
	// coarseConfigRoleID holds config.read (menu "config").
	coarseConfigRoleID = 9526
	// fineConfigRoleID holds config_scope.mail (no menu).
	fineConfigRoleID = 9525
)

// fixture aggregates the shared synthetic GVA store and the real permission
// catalog under test.
type fixture struct {
	db  *gorm.DB
	cat *permissions.Catalog
}

// newFixture opens a temp-file SQLite database with only the three tables the
// composition touches (sys_base_menus, sys_authority_menus, casbin_rule) and
// builds the real default permission catalog. All data is synthetic; the file
// lives in t.TempDir() and is removed automatically.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cmsroles.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	stmts := []string{
		// Only the columns the composition reads, mirroring the sys_base_menus
		// shape consumed by menus.BuildTree.
		`CREATE TABLE sys_base_menus (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME,
			parent_id INTEGER NOT NULL DEFAULT 0,
			path TEXT,
			name TEXT,
			hidden INTEGER NOT NULL DEFAULT 0,
			component TEXT,
			sort INTEGER NOT NULL DEFAULT 0,
			title TEXT,
			icon TEXT
		)`,
		// GVA's sys_authority_menus join table: both columns are strings.
		`CREATE TABLE sys_authority_menus (
			sys_base_menu_id TEXT,
			sys_authority_authority_id TEXT
		)`,
		// GVA's casbin_rule shape (v0=role, v1=path, v2=method).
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
	return &fixture{db: db, cat: cat}
}

// seedMenu inserts one synthetic menu row. hidden defaults to 0 (visible).
func (f *fixture) seedMenu(t *testing.T, id, parent uint, path, name string, sort int) {
	t.Helper()
	now := time.Now()
	if err := f.db.Exec(
		`INSERT INTO sys_base_menus (id, created_at, updated_at, deleted_at, parent_id, path, name, hidden, component, sort)
		 VALUES (?, ?, ?, NULL, ?, ?, ?, 0, '', ?)`,
		id, now, now, parent, path, name, sort,
	).Error; err != nil {
		t.Fatalf("seed menu %d: %v", id, err)
	}
}

// grantMenu assigns a menu to a role through GVA's join table.
func (f *fixture) grantMenu(t *testing.T, roleID, menuID uint) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO sys_authority_menus (sys_base_menu_id, sys_authority_authority_id) VALUES (?, ?)`,
		strconv.FormatUint(uint64(menuID), 10), strconv.FormatUint(uint64(roleID), 10),
	).Error; err != nil {
		t.Fatalf("grant menu %d to role %d: %v", menuID, roleID, err)
	}
}

// seedRules writes raw Casbin `p` rules ([roleID, path, method]).
func (f *fixture) seedRules(t *testing.T, rules [][]string) {
	t.Helper()
	for _, r := range rules {
		if len(r) != 3 {
			t.Fatalf("bad casbin rule: %v", r)
		}
		if err := f.db.Exec(
			`INSERT INTO casbin_rule (ptype, v0, v1, v2) VALUES ('p', ?, ?, ?)`,
			r[0], r[1], r[2],
		).Error; err != nil {
			t.Fatalf("seed rule %v: %v", r, err)
		}
	}
}

// seedRole seeds a role's permission set from catalog point names via the
// real catalog Resolve + Set.ToCasbinRules bridge.
func (f *fixture) seedRole(t *testing.T, roleID uint, points ...string) {
	t.Helper()
	set, err := f.cat.Resolve(points)
	if err != nil {
		t.Fatalf("resolve points %v: %v", points, err)
	}
	f.seedRules(t, set.ToCasbinRules(strconv.FormatUint(uint64(roleID), 10)))
}

// setOf resolves a role's Casbin policy set from the real casbin_rule table,
// bridging to permissions.FromCasbinInfos exactly as production wiring would
// through system.CasbinServiceApp.GetPolicyPathByAuthorityId.
func (f *fixture) setOf(t *testing.T, roleID uint) *permissions.Set {
	t.Helper()
	type row struct {
		V1 string
		V2 string
	}
	var rows []row
	if err := f.db.Table("casbin_rule").
		Select("v1, v2").
		Where("ptype = ? AND v0 = ?", "p", strconv.FormatUint(uint64(roleID), 10)).
		Scan(&rows).Error; err != nil {
		t.Fatalf("setOf(%d): %v", roleID, err)
	}
	infos := make([]request.CasbinInfo, 0, len(rows))
	for _, rw := range rows {
		infos = append(infos, request.CasbinInfo{Path: rw.V1, Method: rw.V2})
	}
	return permissions.FromCasbinInfos(infos)
}

// menuRow is the narrow projection of sys_base_menus the join returns.
type menuRow struct {
	ID       uint
	ParentId uint
	Path     string
	Name     string
	Sort     int
	Hidden   int
}

// grantedMenus loads a role's granted menu rows through the real
// sys_authority_menus → sys_base_menus join, mirroring
// MenuService.getMenuTreeMap's row loading and returning the flat
// []system.SysBaseMenu slice menus.BuildTree consumes.
func (f *fixture) grantedMenus(t *testing.T, roleID uint) []system.SysBaseMenu {
	t.Helper()
	var rows []menuRow
	if err := f.db.Raw(`
		SELECT m.id AS id, m.parent_id AS parent_id, m.path AS path, m.name AS name,
		       m.sort AS sort, m.hidden AS hidden
		FROM sys_base_menus m
		JOIN sys_authority_menus am ON am.sys_base_menu_id = CAST(m.id AS TEXT)
		WHERE am.sys_authority_authority_id = ?
		ORDER BY m.sort, m.id`, strconv.FormatUint(uint64(roleID), 10)).
		Scan(&rows).Error; err != nil {
		t.Fatalf("grantedMenus(%d): %v", roleID, err)
	}
	out := make([]system.SysBaseMenu, 0, len(rows))
	for _, r := range rows {
		out = append(out, system.SysBaseMenu{
			GVA_MODEL: global.GVA_MODEL{ID: r.ID},
			ParentId:  r.ParentId,
			Path:      r.Path,
			Name:      r.Name,
			Sort:      r.Sort,
			Hidden:    r.Hidden != 0,
		})
	}
	return out
}

// rootPaths extracts the top-level menu paths of a built tree, in tree order
// (already sorted by Sort, then ID inside BuildTree).
func rootPaths(nodes []system.SysBaseMenu) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Path
	}
	return out
}

// allPaths flattens every node path in the tree (pre-order).
func allPaths(nodes []system.SysBaseMenu) []string {
	var out []string
	var walk func([]system.SysBaseMenu)
	walk = func(list []system.SysBaseMenu) {
		for _, n := range list {
			out = append(out, n.Path)
			walk(n.Children)
		}
	}
	walk(nodes)
	return out
}

// TestD01 is the D01 domain entry. It owns the G04 acceptance (permission
// subset + escalation) composed with the role-visible menu tree.
func TestD01(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("menu_tree_matches_authorization", testD01G04MenuTreeMatchesAuthorization)
		t.Run("orphan_child_surfaced", testD01G04OrphanChildSurfaced)
		t.Run("fine_scope_point_has_no_menu", testD01G04FineScopePointHasNoMenu)
		t.Run("grant_escalation_rejected_same_menu", testD01G04GrantEscalationRejectedSameMenu)
		t.Run("self_and_target_exceed_rejected", testD01G04SelfAndTargetExceedRejected)
		t.Run("wildcard_grant_rejected_for_restricted_actor", testD01G04WildcardGrantRejectedForRestrictedActor)
	})
}

// testD01G04MenuTreeMatchesAuthorization verifies the happy path: a role's
// Casbin set expanded through the catalog (MenusFor) agrees with the tree
// built from its sys_authority_menus rows, and no other top-level menu leaks
// in.
func testD01G04MenuTreeMatchesAuthorization(t *testing.T) {
	f := newFixture(t)

	// Full synthetic menu tree: two top-level points (admin, config) with
	// children, plus an unrelated configDisplay root.
	f.seedMenu(t, 1, 0, "admin", "admin", 10)
	f.seedMenu(t, 2, 1, "admin/users", "adminUsers", 0)
	f.seedMenu(t, 3, 1, "admin/roles", "adminRoles", 1)
	f.seedMenu(t, 4, 0, "config", "config", 20)
	f.seedMenu(t, 5, 4, "config/mail", "configMail", 0)
	f.seedMenu(t, 6, 0, "configDisplay", "configDisplay", 30)

	// Role holds admin.read + admin.update + config.read.
	f.seedRole(t, rwRoleID, "admin.read", "admin.update", "config.read")
	// And is granted the admin + config subtrees (not configDisplay).
	for _, id := range []uint{1, 2, 3, 4, 5} {
		f.grantMenu(t, rwRoleID, id)
	}

	set := f.setOf(t, rwRoleID)

	// The catalog maps the authorized actions back to the visible top-level
	// menus.
	if got, want := f.cat.MenusFor(set), []string{"admin", "config"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("MenusFor() = %v, want %v", got, want)
	}

	// The join returns exactly the granted rows; BuildTree roots match the
	// authorized top-level menus and no unrelated root (configDisplay) leaks.
	res := menus.BuildTree(f.grantedMenus(t, rwRoleID))
	if got, want := rootPaths(res.Tree), []string{"admin", "config"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tree roots = %v, want %v", got, want)
	}
	if got, want := allPaths(res.Tree), []string{"admin", "admin/users", "admin/roles", "config", "config/mail"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tree paths = %v, want %v", got, want)
	}
	if len(res.Orphans) != 0 {
		t.Fatalf("orphans = %v, want empty", rootPaths(res.Orphans))
	}
}

// testD01G04OrphanChildSurfaced verifies the cross-package orphan behavior: a
// granted child menu whose parent is not granted (or missing) is reported as
// an orphan by menus.BuildTree instead of being silently dropped like GVA
// getChildrenList, even though the catalog still authorizes the top-level
// point.
func testD01G04OrphanChildSurfaced(t *testing.T) {
	f := newFixture(t)

	f.seedMenu(t, 1, 0, "admin", "admin", 10)
	f.seedMenu(t, 2, 1, "admin/users", "adminUsers", 0)

	// Role holds admin.read (authorizes the "admin" menu point), but only the
	// child row is actually assigned — the parent row is missing.
	f.seedRole(t, readRoleID, "admin.read")
	f.grantMenu(t, readRoleID, 2)

	set := f.setOf(t, readRoleID)
	if got, want := f.cat.MenusFor(set), []string{"admin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("MenusFor() = %v, want %v", got, want)
	}

	res := menus.BuildTree(f.grantedMenus(t, readRoleID))
	if len(res.Tree) != 0 {
		t.Fatalf("tree = %v, want empty (no granted root)", allPaths(res.Tree))
	}
	if got, want := rootPaths(res.Orphans), []string{"admin/users"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("orphans = %v, want %v", got, want)
	}
}

// testD01G04FineScopePointHasNoMenu verifies the menu dimension of the
// scope/wildcard boundary: the coarse config.read point controls the "config"
// menu, while a fine config_scope.<scope> point (built with the real
// ConfigScopePoint) controls no menu at all.
func testD01G04FineScopePointHasNoMenu(t *testing.T) {
	f := newFixture(t)

	// Coarse role: config.read → "config" menu.
	f.seedRole(t, coarseConfigRoleID, "config.read")
	if got, want := f.cat.MenusFor(f.setOf(t, coarseConfigRoleID)), []string{"config"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("coarse MenusFor() = %v, want %v", got, want)
	}

	// Fine role: config_scope.mail → no menu (ConfigScopePoint leaves Menu
	// empty by construction).
	scoped, err := permissions.NewCatalog(permissions.ConfigScopePoint("mail"))
	if err != nil {
		t.Fatalf("scope catalog: %v", err)
	}
	fineSet, err := scoped.Resolve([]string{"config_scope.mail"})
	if err != nil {
		t.Fatalf("resolve config_scope.mail: %v", err)
	}
	if got := scoped.MenusFor(fineSet); len(got) != 0 {
		t.Fatalf("fine scope MenusFor() = %v, want empty", got)
	}

	// A fine scope point must not authorize the coarse config menu path; it
	// authorizes only the concrete mail scope request.
	if fineSet.AllowsRequest("/admin/config/sms", "GET") {
		t.Fatal("config_scope.mail must not authorize the sms scope")
	}
	if !fineSet.AllowsRequest("/admin/config/mail", "GET") {
		t.Fatal("config_scope.mail must authorize the mail scope")
	}
}

// testD01G04GrantEscalationRejectedSameMenu verifies G04 through the menu
// composition: admin.read and admin.delete map to the same "admin" menu, so
// menu visibility alone cannot gate an escalation — the action-level subset
// rule (permissions.Service.ValidateGrantPoints) is what rejects granting
// admin.delete to an admin.read holder, while a genuine subset grant stays
// within the actor's own menu set.
func testD01G04GrantEscalationRejectedSameMenu(t *testing.T) {
	f := newFixture(t)
	var svc permissions.Service

	f.seedRole(t, readRoleID, "admin.read")
	actor := f.setOf(t, readRoleID)

	// Both points share the "admin" menu: the menu sets overlap.
	grantDelete, err := f.cat.Resolve([]string{"admin.delete"})
	if err != nil {
		t.Fatalf("resolve admin.delete: %v", err)
	}
	if got, want := f.cat.MenusFor(grantDelete), []string{"admin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("grant MenusFor() = %v, want %v", got, want)
	}
	if got, want := f.cat.MenusFor(actor), []string{"admin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("actor MenusFor() = %v, want %v", got, want)
	}

	// Despite the shared menu, the action-level grant is an escalation.
	err = svc.ValidateGrantPoints(f.cat, actor, []string{"admin.delete"})
	if code := permissions.ViolationCode(err); code != permissions.CodeGrantExceedsSelf {
		t.Fatalf("ValidateGrantPoints(admin.delete) code = %q, want %q (err=%v)",
			code, permissions.CodeGrantExceedsSelf, err)
	}

	// A genuine subset grant (admin.read from admin.read) is allowed and its
	// menu set stays within the actor's own.
	if err := svc.ValidateGrantPoints(f.cat, actor, []string{"admin.read"}); err != nil {
		t.Fatalf("ValidateGrantPoints(admin.read) = %v, want nil", err)
	}
}

// testD01G04WildcardGrantRejectedForRestrictedActor verifies the first G04
// negative case from v11 (01-admin.md G.4): a non-superadmin actor holding
// admin.read + admin.update — resolved from the shared synthetic Casbin table —
// must not be able to grant the super-admin wildcard auth ["*"] when creating
// an admin (POST /admin/admins). The wildcard is a raw action, not a catalog
// point, so it is validated as a set (permissions.Service.ValidateGrant), the
// same composition the CRUD handler performs before persisting a role's auth.
func testD01G04WildcardGrantRejectedForRestrictedActor(t *testing.T) {
	f := newFixture(t)
	var svc permissions.Service

	f.seedRole(t, rwRoleID, "admin.read", "admin.update")
	actor := f.setOf(t, rwRoleID)

	if actor.IsWildcard() {
		t.Fatal("actor must not hold the super-admin wildcard")
	}

	// Guard the negative case against a false pass: the actor's read/update
	// points must actually resolve through the shared synthetic Casbin table to
	// the concrete admin actions (GET /admin/admins, GET/PUT /admin/admins/:id).
	// An empty or under-resolved actor would also trip ValidateGrant(wildcard)
	// and would silently mask a wiring bug in the FromCasbinInfos bridge.
	expected, err := f.cat.Resolve([]string{"admin.read", "admin.update"})
	if err != nil {
		t.Fatalf("resolve actor points: %v", err)
	}
	if !actor.Equal(expected) {
		t.Fatalf("actor set = %v, want %v (points did not resolve)",
			actor.Actions(), expected.Actions())
	}
	if !actor.AllowsRequest("/admin/admins", "GET") ||
		!actor.AllowsRequest("/admin/admins/42", "PUT") {
		t.Fatal("actor must authorize its own resolved actions at runtime")
	}

	err = svc.ValidateGrant(actor, permissions.NewSet(permissions.Wildcard))
	if code := permissions.ViolationCode(err); code != permissions.CodeGrantExceedsSelf {
		t.Fatalf("ValidateGrant(wildcard) code = %q, want %q (err=%v)",
			code, permissions.CodeGrantExceedsSelf, err)
	}
}

// testD01G04SelfAndTargetExceedRejected verifies the remaining two G04 subset
// rules against permission sets resolved through the shared synthetic Casbin
// table: an actor may never change its own authorization set, and a target
// whose existing set exceeds the actor's may not be modified (even when the
// submitted auth would be a harmless subset).
func testD01G04SelfAndTargetExceedRejected(t *testing.T) {
	f := newFixture(t)
	var svc permissions.Service

	f.seedRole(t, readRoleID, "admin.read")
	actor := f.setOf(t, readRoleID)

	if err := svc.ValidateSelfChange(readRoleID, readRoleID); permissions.ViolationCode(err) != permissions.CodeSelfAuthForbidden {
		t.Fatalf("ValidateSelfChange(self) code = %q, want %q (err=%v)",
			permissions.ViolationCode(err), permissions.CodeSelfAuthForbidden, err)
	}

	// Target holds admin.read + admin.update, a strict superset of the actor's
	// admin.read-only set.
	f.seedRole(t, rwRoleID, "admin.read", "admin.update")
	target := f.setOf(t, rwRoleID)

	err := svc.ValidateTarget(actor, target)
	if code := permissions.ViolationCode(err); code != permissions.CodeTargetExceedsSelf {
		t.Fatalf("ValidateTarget(superset) code = %q, want %q (err=%v)",
			code, permissions.CodeTargetExceedsSelf, err)
	}
	if diff := target.Difference(actor); len(diff) != 1 || diff[0] != (permissions.Action{Path: "/admin/admins/:id", Method: "PUT"}) {
		t.Fatalf("target excess = %v, want only PUT /admin/admins/:id", diff)
	}
}
