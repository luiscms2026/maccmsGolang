// Package t01 is the wave-6 cross-package verification slice for the wave-5
// read-only module server/integration/cmsroles (D01 "menu + authorization
// subset"). cmsroles wires the two service slices over a synthetic SQLite GVA
// store; this package does not re-implement that store or its helper fixture.
// Instead it composes the same two real packages — service/cmsadmin/permissions
// and service/cmsadmin/menus — from an independent package, over the full
// real DefaultCatalog and pure in-memory model rows, and checks the
// cross-package contract an integrator depends on:
//
//   - menu visibility is catalog-driven (permissions.Catalog.MenusFor), while
//     the tree content comes from granted rows (menus.BuildTree); the two must
//     agree on top-level menus over the whole catalog, not just a subset;
//   - the GVA Casbin bridge (Set.ToCasbinInfos / permissions.FromCasbinInfos)
//     round-trips a role's action set without changing its visible menus or
//     its reverse-mapped permission points;
//   - a fine config_scope.<scope> point has an empty menu but a stable inverse
//     point mapping and exact scope isolation, whereas the coarse config.read
//     point drives the "config" menu;
//   - the G04 grant-subset rule (permissions.Service.ValidateGrantPoints)
//     rejects an escalation at the action level even when the granted and
//     actor sets share the same top-level menu, so menu visibility alone can
//     never gate authorization.
//
// No rule is re-modeled: the invariants live in the two service packages; this
// slice only re-verifies their composition from a different package. The
// acceptance is 01-admin.md G4.
package t01

import (
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/menus"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
)

// menu builds one synthetic GVA menu row. All data is synthetic; no database
// is opened.
func menu(id, parent uint, path, name string, sort int) system.SysBaseMenu {
	return system.SysBaseMenu{
		GVA_MODEL: global.GVA_MODEL{ID: id},
		ParentId:  parent,
		Path:      path,
		Name:      name,
		Sort:      sort,
	}
}

// rootPaths extracts the top-level menu paths of a built tree, in tree order.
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

// fullTree is the synthetic menu tree covering every top-level menu the real
// DefaultCatalog references (admin, config, configDisplay) plus one child each.
// Sort values keep the (Sort, ID) tree order aligned with MenusFor's
// alphabetical order, so the two can be compared positionally.
func fullTree() []system.SysBaseMenu {
	return []system.SysBaseMenu{
		menu(1, 0, "admin", "admin", 10),
		menu(2, 1, "admin/users", "adminUsers", 0),
		menu(3, 1, "admin/roles", "adminRoles", 1),
		menu(4, 0, "config", "config", 20),
		menu(5, 4, "config/mail", "configMail", 0),
		menu(6, 0, "configDisplay", "configDisplay", 30),
		menu(7, 0, "cmsadmin", "cmsadmin", 40),
		menu(8, 7, "cmsadmin/actors", "cmsadminActors", 0),
	}
}

// TestD01 is the D01 domain entry for the cross-package verification. It owns
// the G04 acceptance re-verified against the full real catalog and model types.
func TestD01(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("full_catalog_visibility_matches_tree_roots", testFullCatalogVisibilityMatchesTreeRoots)
		t.Run("casbin_round_trip_preserves_menu_and_point_mapping", testCasbinRoundTripPreservesMapping)
		t.Run("scope_point_inverse_and_menu_boundary", testScopePointInverseAndMenuBoundary)
		t.Run("escalation_rejected_when_menus_overlap", testEscalationRejectedWhenMenusOverlap)
	})
}

// testFullCatalogVisibilityMatchesTreeRoots verifies the cross-package contract
// over the WHOLE DefaultCatalog (cmsroles only exercised the admin + config
// subset): a role holding every point sees exactly the three catalog menus, the
// tree built from the full granted row set has exactly those roots, and the
// reverse mapping PointsFor recovers every point.
func testFullCatalogVisibilityMatchesTreeRoots(t *testing.T) {
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog(): %v", err)
	}
	full, err := cat.Resolve(cat.Names())
	if err != nil {
		t.Fatalf("Resolve(all points): %v", err)
	}

	menusWant := []string{"admin", "cmsadmin", "config", "configDisplay"}
	if got := cat.MenusFor(full); !reflect.DeepEqual(got, menusWant) {
		t.Fatalf("MenusFor(full) = %v, want %v", got, menusWant)
	}

	res := menus.BuildTree(fullTree())
	treeWant := []string{"admin", "config", "configDisplay", "cmsadmin"} // by sort 10/20/30/40
	if got := rootPaths(res.Tree); !reflect.DeepEqual(got, treeWant) {
		t.Fatalf("tree roots = %v, want %v", got, treeWant)
	}
	if got, want := allPaths(res.Tree), []string{
		"admin", "admin/users", "admin/roles", "config", "config/mail", "configDisplay", "cmsadmin", "cmsadmin/actors",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tree paths = %v, want %v", got, want)
	}
	if len(res.Orphans) != 0 {
		t.Fatalf("orphans = %v, want empty", rootPaths(res.Orphans))
	}

	// The inverse point mapping recovers every catalog point from the full set.
	if got := cat.PointsFor(full); !reflect.DeepEqual(got, cat.Names()) {
		t.Fatalf("PointsFor(full) = %v, want %v", got, cat.Names())
	}
}

// testCasbinRoundTripPreservesMapping verifies the GVA Casbin bridge composes
// with the catalog: serializing a role's full action set to CasbinInfos and
// reading it back leaves its visible menus and reverse-mapped points unchanged.
// This is the exact wiring the integrator performs through
// system.CasbinServiceApp, exercised here over the full real catalog.
func testCasbinRoundTripPreservesMapping(t *testing.T) {
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog(): %v", err)
	}
	full, err := cat.Resolve(cat.Names())
	if err != nil {
		t.Fatalf("Resolve(all points): %v", err)
	}

	infos := full.ToCasbinInfos()
	back := permissions.FromCasbinInfos(infos)

	if !back.Equal(full) {
		t.Fatalf("round-trip set mismatch: %v != %v", back.Actions(), full.Actions())
	}
	if got, want := cat.MenusFor(back), []string{"admin", "cmsadmin", "config", "configDisplay"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("MenusFor(round-trip) = %v, want %v", got, want)
	}
	if got := cat.PointsFor(back); !reflect.DeepEqual(got, cat.Names()) {
		t.Fatalf("PointsFor(round-trip) = %v, want %v", got, cat.Names())
	}

	// Eight admin/config actions plus open_app read (3), update (4), delete (1),
	// the options read/update (2), actor (7) and art (7).
	const wantRows = 8 + 3 + 4 + 1 + 2 + 7 + 7
	if len(infos) != wantRows {
		t.Fatalf("ToCasbinInfos() returned %d rows, want %d", len(infos), wantRows)
	}
}

// testScopePointInverseAndMenuBoundary verifies the menu/action boundary for
// the dynamic config_scope.<scope> points: a fine scope point has no menu and a
// stable inverse mapping, and isolates requests to its own scope, while the
// coarse config.read point is what makes the "config" menu visible — even
// though a config subtree may be granted to both roles.
func testScopePointInverseAndMenuBoundary(t *testing.T) {
	scoped, err := permissions.NewCatalog(permissions.ConfigScopePoint("mail"))
	if err != nil {
		t.Fatalf("NewCatalog(scope): %v", err)
	}
	set, err := scoped.Resolve([]string{"config_scope.mail"})
	if err != nil {
		t.Fatalf("Resolve(config_scope.mail): %v", err)
	}

	// Menu dimension: a fine scope point controls no menu.
	if got := scoped.MenusFor(set); len(got) != 0 {
		t.Fatalf("scope MenusFor() = %v, want empty", got)
	}
	// Inverse mapping: the same action set maps back to exactly the scope point.
	if got := scoped.PointsFor(set); !reflect.DeepEqual(got, []string{"config_scope.mail"}) {
		t.Fatalf("scope PointsFor() = %v, want [config_scope.mail]", got)
	}

	// Scope isolation: mail only, never another scope.
	if !set.AllowsRequest("/admin/config/mail", "GET") {
		t.Fatal("config_scope.mail must authorize GET on mail scope")
	}
	if !set.AllowsRequest("/admin/config/mail", "PUT") {
		t.Fatal("config_scope.mail must authorize PUT on mail scope")
	}
	if set.AllowsRequest("/admin/config/sms", "GET") {
		t.Fatal("config_scope.mail must not authorize GET on sms scope")
	}

	// The same granted config subtree yields a reachable root regardless of
	// which role is being wired; menu visibility is catalog-driven, so the
	// fine-scope role has zero visible menus while the coarse config.read role
	// sees "config".
	rows := []system.SysBaseMenu{
		menu(4, 0, "config", "config", 20),
		menu(5, 4, "config/mail", "configMail", 0),
	}
	res := menus.BuildTree(rows)
	if got := rootPaths(res.Tree); !reflect.DeepEqual(got, []string{"config"}) {
		t.Fatalf("tree roots = %v, want [config]", got)
	}
	if len(res.Orphans) != 0 {
		t.Fatalf("orphans = %v, want empty", rootPaths(res.Orphans))
	}

	coarse, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog(): %v", err)
	}
	coarseRead, err := coarse.Resolve([]string{"config.read"})
	if err != nil {
		t.Fatalf("Resolve(config.read): %v", err)
	}
	if got := coarse.MenusFor(coarseRead); !reflect.DeepEqual(got, []string{"config"}) {
		t.Fatalf("coarse config.read MenusFor() = %v, want [config]", got)
	}
}

// testEscalationRejectedWhenMenusOverlap re-verifies the G04 grant-subset rule
// through the menu composition: admin.read and admin.delete map to the same
// "admin" menu, so the visible menu tree cannot distinguish them — only the
// action-level rule rejects granting admin.delete to an admin.read holder.
func testEscalationRejectedWhenMenusOverlap(t *testing.T) {
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog(): %v", err)
	}
	var svc permissions.Service

	actor, err := cat.Resolve([]string{"admin.read"})
	if err != nil {
		t.Fatalf("Resolve(admin.read): %v", err)
	}
	grantDelete, err := cat.Resolve([]string{"admin.delete"})
	if err != nil {
		t.Fatalf("Resolve(admin.delete): %v", err)
	}

	// Both points share the "admin" menu.
	if got, want := cat.MenusFor(actor), []string{"admin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("actor MenusFor() = %v, want %v", got, want)
	}
	if got, want := cat.MenusFor(grantDelete), []string{"admin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("grant MenusFor() = %v, want %v", got, want)
	}

	// The shared menu is not enough: the action-level grant is an escalation.
	err = svc.ValidateGrantPoints(cat, actor, []string{"admin.delete"})
	if code := permissions.ViolationCode(err); code != permissions.CodeGrantExceedsSelf {
		t.Fatalf("ValidateGrantPoints(admin.delete) code = %q, want %q (err=%v)",
			code, permissions.CodeGrantExceedsSelf, err)
	}

	// A genuine subset grant stays within the actor's own menu set and passes.
	if err := svc.ValidateGrantPoints(cat, actor, []string{"admin.read"}); err != nil {
		t.Fatalf("ValidateGrantPoints(admin.read) = %v, want nil", err)
	}
}
