package permissions

import (
	"errors"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
)

func act(path, method string) Action { return Action{Path: path, Method: method} }

func TestSetSubsetAndDifference(t *testing.T) {
	base := NewSet(
		act("/admin/admins", "GET"),
		act("/admin/admins/:id", "GET"),
		act("/admin/admins/:id", "PUT"),
	)

	t.Run("subset", func(t *testing.T) {
		sub := NewSet(act("/admin/admins", "GET"))
		if !sub.SubsetOf(base) {
			t.Fatal("expected sub to be a subset of base")
		}
		if base.SubsetOf(sub) {
			t.Fatal("base must not be a subset of sub")
		}
	})

	t.Run("empty is subset of everything", func(t *testing.T) {
		if !NewSet().SubsetOf(base) {
			t.Fatal("empty set must be a subset")
		}
	})

	t.Run("difference", func(t *testing.T) {
		extra := NewSet(
			act("/admin/admins", "GET"),
			act("/admin/admins/:id", "DELETE"), // not held by base
		)
		diff := extra.Difference(base)
		want := []Action{act("/admin/admins/:id", "DELETE")}
		if !reflect.DeepEqual(diff, want) {
			t.Fatalf("Difference() = %v, want %v", diff, want)
		}
	})

	t.Run("difference deterministic order", func(t *testing.T) {
		extra := NewSet(
			act("/b", "GET"),
			act("/a", "POST"),
		)
		diff := extra.Difference(NewSet())
		want := []Action{act("/a", "POST"), act("/b", "GET")}
		if !reflect.DeepEqual(diff, want) {
			t.Fatalf("Difference() = %v, want %v", diff, want)
		}
	})
}

func TestSetWildcard(t *testing.T) {
	super := NewSet(Wildcard)
	limited := NewSet(act("/admin/admins", "GET"))

	if !super.IsWildcard() {
		t.Fatal("expected super to be a wildcard set")
	}
	if limited.IsWildcard() {
		t.Fatal("limited must not be a wildcard set")
	}

	t.Run("wildcard allows anything", func(t *testing.T) {
		if !super.Allows(act("/anything/at/all", "DELETE")) {
			t.Fatal("wildcard set must allow any action")
		}
		if limited.Allows(act("/anything", "GET")) {
			t.Fatal("limited set must not allow arbitrary action")
		}
	})

	t.Run("any set is subset of wildcard", func(t *testing.T) {
		if !limited.SubsetOf(super) {
			t.Fatal("limited must be a subset of super")
		}
	})

	t.Run("wildcard is not subset of limited", func(t *testing.T) {
		if super.SubsetOf(limited) {
			t.Fatal("super must not be a subset of limited")
		}
		diff := super.Difference(limited)
		if len(diff) != 1 || !diff[0].IsWildcard() {
			t.Fatalf("Difference() = %v, want the wildcard action", diff)
		}
	})
}

func TestServiceValidateGrant(t *testing.T) {
	var svc Service
	actor := NewSet(
		act("/admin/admins", "GET"),
		act("/admin/admins/:id", "PUT"),
	)

	t.Run("subset grant allowed", func(t *testing.T) {
		granted := NewSet(act("/admin/admins", "GET"))
		if err := svc.ValidateGrant(actor, granted); err != nil {
			t.Fatalf("ValidateGrant() = %v, want nil", err)
		}
	})

	t.Run("empty grant allowed", func(t *testing.T) {
		if err := svc.ValidateGrant(actor, NewSet()); err != nil {
			t.Fatalf("ValidateGrant() = %v, want nil", err)
		}
	})

	t.Run("escalation rejected with code", func(t *testing.T) {
		granted := NewSet(
			act("/admin/admins", "GET"),
			act("/admin/admins/:id", "DELETE"), // actor does not hold DELETE
		)
		err := svc.ValidateGrant(actor, granted)
		if err == nil {
			t.Fatal("ValidateGrant() = nil, want escalation violation")
		}
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		want := []Action{act("/admin/admins/:id", "DELETE")}
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})

	t.Run("granting wildcard without holding it is escalation", func(t *testing.T) {
		granted := NewSet(Wildcard)
		err := svc.ValidateGrant(actor, granted)
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
	})

	t.Run("super admin can grant wildcard", func(t *testing.T) {
		super := NewSet(Wildcard)
		if err := svc.ValidateGrant(super, NewSet(Wildcard)); err != nil {
			t.Fatalf("ValidateGrant() = %v, want nil", err)
		}
	})
}

func TestServiceValidateTarget(t *testing.T) {
	var svc Service
	actor := NewSet(act("/admin/admins", "GET"))

	t.Run("target within actor allowed", func(t *testing.T) {
		target := NewSet(act("/admin/admins", "GET"))
		if err := svc.ValidateTarget(actor, target); err != nil {
			t.Fatalf("ValidateTarget() = %v, want nil", err)
		}
	})

	t.Run("target exceeding actor rejected", func(t *testing.T) {
		target := NewSet(
			act("/admin/admins", "GET"),
			act("/admin/admins/:id", "PUT"),
		)
		err := svc.ValidateTarget(actor, target)
		if code := ViolationCode(err); code != CodeTargetExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeTargetExceedsSelf)
		}
	})

	t.Run("target holding wildcard rejected for non-super actor", func(t *testing.T) {
		err := svc.ValidateTarget(actor, NewSet(Wildcard))
		if code := ViolationCode(err); code != CodeTargetExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeTargetExceedsSelf)
		}
	})
}

func TestServiceValidateSelfChange(t *testing.T) {
	var svc Service

	if err := svc.ValidateSelfChange(7, 7); ViolationCode(err) != CodeSelfAuthForbidden {
		t.Fatalf("ValidateSelfChange(same) = %v, want %q", err, CodeSelfAuthForbidden)
	}
	if err := svc.ValidateSelfChange(7, 8); err != nil {
		t.Fatalf("ValidateSelfChange(different) = %v, want nil", err)
	}
}

func TestCatalogResolve(t *testing.T) {
	cat, err := NewCatalog(
		Point{Name: "a.read", Group: "a", Actions: []Action{act("/a", "GET")}},
		Point{Name: "a.write", Group: "a", Actions: []Action{act("/a", "POST"), act("/a/:id", "PUT")}},
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("resolve known points", func(t *testing.T) {
		got, err := cat.Resolve([]string{"a.read", "a.write"})
		if err != nil {
			t.Fatal(err)
		}
		want := NewSet(act("/a", "GET"), act("/a", "POST"), act("/a/:id", "PUT"))
		if !got.Equal(want) {
			t.Fatalf("Resolve() = %v, want %v", got.Actions(), want.Actions())
		}
	})

	t.Run("unknown point rejected", func(t *testing.T) {
		if _, err := cat.Resolve([]string{"a.read", "a.bogus"}); !errors.Is(err, ErrUnknownPoint) {
			t.Fatalf("Resolve() err = %v, want ErrUnknownPoint", err)
		}
	})

	t.Run("duplicate point rejected", func(t *testing.T) {
		if _, err := NewCatalog(
			Point{Name: "x", Actions: []Action{act("/x", "GET")}},
			Point{Name: "x", Actions: []Action{act("/x", "POST")}},
		); !errors.Is(err, ErrDuplicatePoint) {
			t.Fatalf("NewCatalog() err = %v, want ErrDuplicatePoint", err)
		}
	})
}

func TestCatalogPointsForAndMenusFor(t *testing.T) {
	cat, err := NewCatalog(
		Point{Name: "a.read", Group: "a", Menu: "menu-a", Actions: []Action{act("/a", "GET")}},
		Point{Name: "a.write", Group: "a", Menu: "menu-a", Actions: []Action{act("/a", "POST")}},
		Point{Name: "b.read", Group: "b", Menu: "menu-b", Actions: []Action{act("/b", "GET")}},
	)
	if err != nil {
		t.Fatal(err)
	}

	actions := NewSet(act("/a", "GET"), act("/a", "POST"))
	if got := cat.PointsFor(actions); !reflect.DeepEqual(got, []string{"a.read", "a.write"}) {
		t.Fatalf("PointsFor() = %v", got)
	}
	if got := cat.MenusFor(actions); !reflect.DeepEqual(got, []string{"menu-a"}) {
		t.Fatalf("MenusFor() = %v", got)
	}

	// Wildcard covers every point and menu.
	if got := cat.PointsFor(NewSet(Wildcard)); !reflect.DeepEqual(got, []string{"a.read", "a.write", "b.read"}) {
		t.Fatalf("PointsFor(wildcard) = %v", got)
	}
	if got := cat.MenusFor(NewSet(Wildcard)); !reflect.DeepEqual(got, []string{"menu-a", "menu-b"}) {
		t.Fatalf("MenusFor(wildcard) = %v", got)
	}
}

func TestServiceValidateGrantPoints(t *testing.T) {
	cat, err := NewCatalog(
		Point{Name: "admin.read", Group: "admin", Actions: []Action{act("/admin/admins", "GET")}},
		Point{Name: "admin.update", Group: "admin", Actions: []Action{act("/admin/admins/:id", "PUT")}},
		Point{Name: "admin.delete", Group: "admin", Actions: []Action{act("/admin/admins/:id", "DELETE")}},
	)
	if err != nil {
		t.Fatal(err)
	}
	var svc Service
	actor := NewSet(act("/admin/admins", "GET"), act("/admin/admins/:id", "PUT"))

	t.Run("grant within own points allowed", func(t *testing.T) {
		if err := svc.ValidateGrantPoints(cat, actor, []string{"admin.read"}); err != nil {
			t.Fatalf("ValidateGrantPoints() = %v, want nil", err)
		}
	})

	t.Run("grant of delete point rejected (escalation)", func(t *testing.T) {
		err := svc.ValidateGrantPoints(cat, actor, []string{"admin.read", "admin.delete"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
	})

	t.Run("unknown point surfaces as catalog error", func(t *testing.T) {
		err := svc.ValidateGrantPoints(cat, actor, []string{"admin.nope"})
		if !errors.Is(err, ErrUnknownPoint) {
			t.Fatalf("ValidateGrantPoints() err = %v, want ErrUnknownPoint", err)
		}
	})
}

func TestServiceValidateGrantPointsBatchRejection(t *testing.T) {
	cat, err := NewCatalog(
		Point{Name: "admin.read", Group: "admin", Actions: []Action{act("/admin/admins", "GET"), act("/admin/admins/:id", "GET")}},
		Point{Name: "admin.update", Group: "admin", Actions: []Action{act("/admin/admins/:id", "PUT")}},
		Point{Name: "admin.delete", Group: "admin", Actions: []Action{act("/admin/admins/:id", "DELETE")}},
		ConfigScopePoint("mail"),
		ConfigScopePoint("sms"),
	)
	if err != nil {
		t.Fatal(err)
	}
	var svc Service

	t.Run("mixed batch rejected atomically listing only offenders", func(t *testing.T) {
		actor := NewSet(act("/admin/admins", "GET"), act("/admin/admins/:id", "GET"))
		err := svc.ValidateGrantPoints(cat, actor, []string{"admin.read", "admin.delete"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		// The allowed point (admin.read) must not appear in the delta; only the
		// escalation actions are reported, in deterministic order.
		want := []Action{act("/admin/admins/:id", "DELETE")}
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})

	t.Run("multiple offenders aggregated in deterministic order", func(t *testing.T) {
		actor := NewSet(act("/admin/admins", "GET"), act("/admin/admins/:id", "GET"))
		err := svc.ValidateGrantPoints(cat, actor, []string{"admin.read", "admin.update", "admin.delete"})
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
		want := []Action{act("/admin/admins/:id", "DELETE"), act("/admin/admins/:id", "PUT")}
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})

	t.Run("scope point partially exceeds coarse read holder", func(t *testing.T) {
		// A coarse config.read holder (GET any scope) must not be able to grant
		// the fine config_scope.mail point: the grant rules match exactly and do
		// not expand the :scope placeholder, so both actions escalate.
		actor := NewSet(act("/admin/config/:scope", "GET"))
		err := svc.ValidateGrantPoints(cat, actor, []string{"config_scope.mail"})
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		want := []Action{act("/admin/config/mail", "GET"), act("/admin/config/mail", "PUT")}
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})

	t.Run("scope isolation in grant direction", func(t *testing.T) {
		// Holding config_scope.mail does not authorize granting config_scope.sms.
		actor := NewSet(act("/admin/config/mail", "GET"), act("/admin/config/mail", "PUT"))
		err := svc.ValidateGrantPoints(cat, actor, []string{"config_scope.sms"})
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		want := []Action{act("/admin/config/sms", "GET"), act("/admin/config/sms", "PUT")}
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})
}

func TestWildcardBoundary(t *testing.T) {
	t.Run("only the full marker is the super-admin wildcard", func(t *testing.T) {
		if !Wildcard.IsWildcard() {
			t.Fatal("Wildcard must report IsWildcard")
		}
		for _, a := range []Action{
			act("*", "GET"),               // any path, one method only
			act("/admin/config/*", "GET"), // keyMatch2 trailing wildcard
			act("/admin/*", "*"),          // wildcard method only
		} {
			if a.IsWildcard() {
				t.Fatalf("%v must not be the super-admin marker", a)
			}
		}
	})

	t.Run("partial wildcard set is not super-admin", func(t *testing.T) {
		for _, s := range []*Set{
			NewSet(act("*", "GET")),
			NewSet(act("/admin/config/*", "GET")),
			NewSet(act("/admin/*", "*")),
		} {
			if s.IsWildcard() {
				t.Fatalf("set %v must not be a wildcard set", s.Actions())
			}
		}
	})

	t.Run("trailing wildcard path authorizes runtime request via keyMatch2", func(t *testing.T) {
		s := NewSet(act("/admin/config/*", "GET"))
		if !s.AllowsRequest("/admin/config/mail", "GET") {
			t.Fatal("keyMatch2 /* must authorize a sub-path GET")
		}
		if s.AllowsRequest("/admin/config/mail", "PUT") {
			t.Fatal("trailing wildcard must not authorize a different method")
		}
		// Grant rules stay exact: the path-wildcard holder cannot grant the
		// concrete fine action.
		if s.Allows(act("/admin/config/mail", "GET")) {
			t.Fatal("Allows (exact) must not expand a /* path")
		}
	})

	t.Run("lone star path mirrors enforcer keyMatch2 for one method", func(t *testing.T) {
		// A lone "*" path is NOT the super-admin marker, but keyMatch2("*")
		// matches any path, so under the runtime judgment it authorizes every
		// path for the one method it carries — exactly what GVA's enforcer does.
		// It must not authorize other methods or act as a grant wildcard.
		s := NewSet(act("*", "GET"))
		if !s.AllowsRequest("/admin/config/mail", "GET") {
			t.Fatal("lone * path must authorize GET on any path (enforcer parity)")
		}
		if s.AllowsRequest("/admin/config/mail", "PUT") {
			t.Fatal("lone * path must not authorize a different method")
		}
		if s.Allows(act("/admin/config/mail", "GET")) {
			t.Fatal("lone * path must not act as a grant wildcard")
		}
	})

	t.Run("partial wildcard holder cannot grant fine actions", func(t *testing.T) {
		var svc Service
		actor := NewSet(act("/admin/config/*", "GET"))
		err := svc.ValidateGrant(actor, NewSet(act("/admin/config/mail", "GET")))
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		want := []Action{act("/admin/config/mail", "GET")}
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})
}

func TestDefaultCatalogAndScopePoint(t *testing.T) {
	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	names := cat.Names()
	wantNames := []string{
		"actor.create", "actor.delete", "actor.read", "actor.update",
		"admin.delete", "admin.read", "admin.update",
		"art.create", "art.delete", "art.read", "art.update",
		"config.read", "config.update",
		"open_app.delete", "open_app.read", "open_app.update",
		"options.read", "options.update",
		"theme_display.read", "theme_display.update",
	}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("DefaultCatalog().Names() = %v, want %v", names, wantNames)
	}

	t.Run("config scope point resolves a concrete scope only", func(t *testing.T) {
		scoped, err := NewCatalog(ConfigScopePoint("mail"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := scoped.Resolve([]string{"config_scope.mail"})
		if err != nil {
			t.Fatal(err)
		}
		want := NewSet(act("/admin/config/mail", "GET"), act("/admin/config/mail", "PUT"))
		if !got.Equal(want) {
			t.Fatalf("Resolve() = %v, want %v", got.Actions(), want.Actions())
		}
		// A generic config.read point must not cover the scoped path.
		generic := NewSet(act("/admin/config/:scope", "GET"), act("/admin/config/:scope", "PUT"))
		if generic.Allows(act("/admin/config/mail", "GET")) {
			t.Fatal("generic config.read must not authorize a concrete scope path")
		}
	})
}

func TestSetAllowsRequest(t *testing.T) {
	t.Run("wildcard authorizes any request", func(t *testing.T) {
		super := NewSet(Wildcard)
		if !super.AllowsRequest("/admin/config/mail", "GET") {
			t.Fatal("wildcard must authorize GET")
		}
		if !super.AllowsRequest("/admin/admins/3", "DELETE") {
			t.Fatal("wildcard must authorize any method")
		}
	})

	t.Run("coarse config.read authorizes GET on any scope", func(t *testing.T) {
		read := NewSet(act("/admin/config/:scope", "GET"))
		if !read.AllowsRequest("/admin/config/mail", "GET") {
			t.Fatal("config.read must authorize GET on mail scope")
		}
		if !read.AllowsRequest("/admin/config/template", "GET") {
			t.Fatal("config.read must authorize GET on template scope")
		}
	})

	t.Run("coarse config.read does not authorize PUT", func(t *testing.T) {
		read := NewSet(act("/admin/config/:scope", "GET"))
		if read.AllowsRequest("/admin/config/mail", "PUT") {
			t.Fatal("config.read must not authorize PUT")
		}
	})

	t.Run("restricted admin with read and update authorizes GET and PUT", func(t *testing.T) {
		rw := NewSet(
			act("/admin/config/:scope", "GET"),
			act("/admin/config/:scope", "PUT"),
		)
		if !rw.AllowsRequest("/admin/config/mail", "GET") {
			t.Fatal("config.read+update must authorize GET")
		}
		if !rw.AllowsRequest("/admin/config/mail", "PUT") {
			t.Fatal("config.read+update must authorize PUT")
		}
		if rw.AllowsRequest("/admin/config/mail", "DELETE") {
			t.Fatal("config.read+update must not authorize DELETE")
		}
	})

	t.Run("fine config_scope.mail authorizes only mail scope", func(t *testing.T) {
		mail := NewSet(
			act("/admin/config/mail", "GET"),
			act("/admin/config/mail", "PUT"),
		)
		if !mail.AllowsRequest("/admin/config/mail", "GET") {
			t.Fatal("config_scope.mail must authorize GET on mail scope")
		}
		if !mail.AllowsRequest("/admin/config/mail", "PUT") {
			t.Fatal("config_scope.mail must authorize PUT on mail scope")
		}
		// Scope isolation negatives: mail does not leak into other scopes.
		if mail.AllowsRequest("/admin/config/sms", "GET") {
			t.Fatal("config_scope.mail must not authorize GET on sms scope")
		}
		if mail.AllowsRequest("/admin/config/sms", "PUT") {
			t.Fatal("config_scope.mail must not authorize PUT on sms scope")
		}
	})

	t.Run("coarse read does not authorize unrelated path", func(t *testing.T) {
		read := NewSet(act("/admin/config/:scope", "GET"))
		if read.AllowsRequest("/admin/admins", "GET") {
			t.Fatal("config.read must not authorize the admin path")
		}
	})

	t.Run("empty scope segment is not matched by :scope", func(t *testing.T) {
		read := NewSet(act("/admin/config/:scope", "GET"))
		if read.AllowsRequest("/admin/config/", "GET") {
			t.Fatal(":scope placeholder must not match an empty segment")
		}
	})

	t.Run("nil set authorizes nothing", func(t *testing.T) {
		var s *Set
		if s.AllowsRequest("/admin/config/mail", "GET") {
			t.Fatal("nil set must not authorize anything")
		}
	})

	t.Run("Allows stays exact while AllowsRequest uses keyMatch2", func(t *testing.T) {
		// The grant-subset rules (Allows/SubsetOf) stay exact: a coarse
		// config.read holder must not be able to grant the fine config_scope.mail
		// point. The runtime judgment (AllowsRequest) uses keyMatch2 and does
		// authorize the concrete request. The two must not be conflated.
		read := NewSet(act("/admin/config/:scope", "GET"))
		if read.Allows(act("/admin/config/mail", "GET")) {
			t.Fatal("Allows (exact) must not cover a concrete scope path")
		}
		if !read.AllowsRequest("/admin/config/mail", "GET") {
			t.Fatal("AllowsRequest (keyMatch2) must authorize the concrete request")
		}
	})

	t.Run("catalog points feed AllowsRequest", func(t *testing.T) {
		cat, err := NewCatalog(
			Point{Name: "config.read", Group: "config", Actions: []Action{act("/admin/config/:scope", "GET")}},
			ConfigScopePoint("mail"),
			ConfigScopePoint("sms"),
		)
		if err != nil {
			t.Fatal(err)
		}
		read, err := cat.Resolve([]string{"config.read"})
		if err != nil {
			t.Fatal(err)
		}
		mail, err := cat.Resolve([]string{"config_scope.mail"})
		if err != nil {
			t.Fatal(err)
		}
		if !read.AllowsRequest("/admin/config/sms", "GET") {
			t.Fatal("coarse config.read must authorize GET on sms scope")
		}
		if mail.AllowsRequest("/admin/config/sms", "GET") {
			t.Fatal("config_scope.mail must not authorize GET on sms scope")
		}
	})
}

func TestCasbinBridge(t *testing.T) {
	s := NewSet(
		act("/b", "POST"),
		act("/a", "GET"),
	)

	infos := s.ToCasbinInfos()
	wantInfos := []request.CasbinInfo{
		{Path: "/a", Method: "GET"},
		{Path: "/b", Method: "POST"},
	}
	if !reflect.DeepEqual(infos, wantInfos) {
		t.Fatalf("ToCasbinInfos() = %v, want %v", infos, wantInfos)
	}

	back := FromCasbinInfos(infos)
	if !back.Equal(s) {
		t.Fatalf("round trip mismatch: %v != %v", back.Actions(), s.Actions())
	}

	rules := s.ToCasbinRules("888")
	wantRules := [][]string{
		{"888", "/a", "GET"},
		{"888", "/b", "POST"},
	}
	if !reflect.DeepEqual(rules, wantRules) {
		t.Fatalf("ToCasbinRules() = %v, want %v", rules, wantRules)
	}
}

// openAppReadActions / openAppUpdateActions / openAppDeleteActions mirror the
// v11 open-apps admin route family (app/admin/route/route.php:1424–1441):
// read = list/detail/usage GET, update = create/update/reset-secret/status
// (POST/PUT), delete = destroy. Kept as functions so the registered catalog
// points and the grant/rejection expectations can never drift apart.
func openAppReadActions() []Action {
	return []Action{
		act("/admin/open-apps", "GET"),
		act("/admin/open-apps/:id", "GET"),
		act("/admin/open-apps/:id/usage", "GET"),
	}
}

func openAppUpdateActions() []Action {
	return []Action{
		act("/admin/open-apps", "POST"),
		act("/admin/open-apps/:id", "PUT"),
		act("/admin/open-apps/:id/reset-secret", "POST"),
		act("/admin/open-apps/:id/status", "PUT"),
	}
}

func openAppDeleteActions() []Action {
	return []Action{
		act("/admin/open-apps/:id", "DELETE"),
	}
}

func TestDefaultCatalogOpenAppPoints(t *testing.T) {
	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("read point registered with list/detail/usage", func(t *testing.T) {
		p, ok := cat.Point("open_app.read")
		if !ok {
			t.Fatal("open_app.read not registered")
		}
		if p.Group != "open_app" {
			t.Fatalf("open_app.read group = %q, want %q", p.Group, "open_app")
		}
		want := NewSet(openAppReadActions()...)
		got := NewSet(p.Actions...)
		if !got.Equal(want) {
			t.Fatalf("open_app.read actions = %v, want %v", got.Actions(), want.Actions())
		}
	})

	t.Run("update point registered with all four write routes", func(t *testing.T) {
		p, ok := cat.Point("open_app.update")
		if !ok {
			t.Fatal("open_app.update not registered")
		}
		want := NewSet(openAppUpdateActions()...)
		got := NewSet(p.Actions...)
		if !got.Equal(want) {
			t.Fatalf("open_app.update actions = %v, want %v", got.Actions(), want.Actions())
		}
	})

	t.Run("delete point registered with the destroy route", func(t *testing.T) {
		p, ok := cat.Point("open_app.delete")
		if !ok {
			t.Fatal("open_app.delete not registered")
		}
		want := NewSet(openAppDeleteActions()...)
		got := NewSet(p.Actions...)
		if !got.Equal(want) {
			t.Fatalf("open_app.delete actions = %v, want %v", got.Actions(), want.Actions())
		}
	})

	t.Run("resolve read only yields read actions", func(t *testing.T) {
		got, err := cat.Resolve([]string{"open_app.read"})
		if err != nil {
			t.Fatal(err)
		}
		want := NewSet(openAppReadActions()...)
		if !got.Equal(want) {
			t.Fatalf("Resolve(open_app.read) = %v, want %v", got.Actions(), want.Actions())
		}
	})
}

func TestOpenAppRestrictedGrant(t *testing.T) {
	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var svc Service

	// An ordinary admin holding exactly the open_app.read point.
	readOnly := NewSet(openAppReadActions()...)

	t.Run("read holder can grant read", func(t *testing.T) {
		if err := svc.ValidateGrantPoints(cat, readOnly, []string{"open_app.read"}); err != nil {
			t.Fatalf("ValidateGrantPoints(read->read) = %v, want nil", err)
		}
	})

	t.Run("read holder cannot grant update", func(t *testing.T) {
		err := svc.ValidateGrantPoints(cat, readOnly, []string{"open_app.update"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		want := NewSet(openAppUpdateActions()...).Actions()
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})

	t.Run("read holder cannot grant delete", func(t *testing.T) {
		err := svc.ValidateGrantPoints(cat, readOnly, []string{"open_app.delete"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		want := NewSet(openAppDeleteActions()...).Actions()
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})

	t.Run("update holder cannot grant delete (asymmetric)", func(t *testing.T) {
		updateOnly := NewSet(openAppUpdateActions()...)
		if err := svc.ValidateGrantPoints(cat, updateOnly, []string{"open_app.update"}); err != nil {
			t.Fatalf("ValidateGrantPoints(update->update) = %v, want nil", err)
		}
		err := svc.ValidateGrantPoints(cat, updateOnly, []string{"open_app.delete"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
	})

	t.Run("super admin can grant the full set", func(t *testing.T) {
		super := NewSet(Wildcard)
		if err := svc.ValidateGrantPoints(cat, super, []string{"open_app.read", "open_app.update", "open_app.delete"}); err != nil {
			t.Fatalf("ValidateGrantPoints(super->all) = %v, want nil", err)
		}
	})
}

func TestOpenAppGrantRejectionCases(t *testing.T) {
	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var svc Service

	t.Run("role with no open_app points cannot grant any", func(t *testing.T) {
		// A role that holds unrelated points (config.read) but no open_app.*.
		unrelated := NewSet(act("/admin/config/:scope", "GET"))
		err := svc.ValidateGrantPoints(cat, unrelated, []string{"open_app.read"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		want := NewSet(openAppReadActions()...).Actions()
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})

	t.Run("empty role cannot grant any", func(t *testing.T) {
		err := svc.ValidateGrantPoints(cat, NewSet(), []string{"open_app.delete"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
	})

	t.Run("multi-point grant lists every offender deterministically", func(t *testing.T) {
		err := svc.ValidateGrantPoints(cat, NewSet(), []string{"open_app.update", "open_app.delete"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		want := NewSet(
			append(openAppUpdateActions(), openAppDeleteActions()...)...,
		).Actions()
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})
}

func TestOpenAppNoDefaultAuthorization(t *testing.T) {
	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}

	// The catalog is a registry, not a grant. Registering open_app.* must not
	// authorize any ordinary role: an empty role and an unrelated role both
	// deny every open-apps request at runtime (AllowsRequest uses keyMatch2 so
	// :id matches a concrete segment).
	readRequests := []Action{
		act("/admin/open-apps", "GET"),
		act("/admin/open-apps/42", "GET"),
		act("/admin/open-apps/42/usage", "GET"),
	}
	writeRequests := []Action{
		act("/admin/open-apps", "POST"),
		act("/admin/open-apps/42", "PUT"),
		act("/admin/open-apps/42/reset-secret", "POST"),
		act("/admin/open-apps/42/status", "PUT"),
		act("/admin/open-apps/42", "DELETE"),
	}

	t.Run("empty role authorizes no open-apps request", func(t *testing.T) {
		empty := NewSet()
		for _, r := range append(readRequests, writeRequests...) {
			if empty.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("empty role must not authorize %s %s", r.Method, r.Path)
			}
		}
	})

	t.Run("unrelated role authorizes no open-apps request", func(t *testing.T) {
		unrelated := NewSet(act("/admin/config/:scope", "GET"))
		for _, r := range append(readRequests, writeRequests...) {
			if unrelated.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("config-only role must not authorize %s %s", r.Method, r.Path)
			}
		}
	})

	t.Run("reverse mapping shows no implicit grant", func(t *testing.T) {
		// PointsFor(empty) must not report open_app.* — the catalog does not
		// confer anything just by containing the points.
		if got := cat.PointsFor(NewSet()); len(got) != 0 {
			t.Fatalf("PointsFor(empty) = %v, want empty (no default grant)", got)
		}
	})

	t.Run("explicit read grant authorizes only read requests", func(t *testing.T) {
		read, err := cat.Resolve([]string{"open_app.read"})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range readRequests {
			if !read.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("read grant must authorize %s %s", r.Method, r.Path)
			}
		}
		for _, r := range writeRequests {
			if read.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("read grant must not authorize %s %s", r.Method, r.Path)
			}
		}
	})
}

// optionsReadActions / optionsUpdateActions mirror the v11 options dictionary
// routes (app/admin/route/route.php:143,145): read = GET /admin/options/:key,
// update = PUT /admin/options/:key. Kept as functions so the registered catalog
// points and the grant/rejection expectations can never drift apart.
func optionsReadActions() []Action {
	return []Action{
		act("/admin/options/:key", "GET"),
	}
}

func optionsUpdateActions() []Action {
	return []Action{
		act("/admin/options/:key", "PUT"),
	}
}

func TestDefaultCatalogOptionsPoints(t *testing.T) {
	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("read point registered with GET route", func(t *testing.T) {
		p, ok := cat.Point("options.read")
		if !ok {
			t.Fatal("options.read not registered")
		}
		if p.Group != "options" {
			t.Fatalf("options.read group = %q, want %q", p.Group, "options")
		}
		want := NewSet(optionsReadActions()...)
		got := NewSet(p.Actions...)
		if !got.Equal(want) {
			t.Fatalf("options.read actions = %v, want %v", got.Actions(), want.Actions())
		}
	})

	t.Run("update point registered with PUT route", func(t *testing.T) {
		p, ok := cat.Point("options.update")
		if !ok {
			t.Fatal("options.update not registered")
		}
		if p.Group != "options" {
			t.Fatalf("options.update group = %q, want %q", p.Group, "options")
		}
		want := NewSet(optionsUpdateActions()...)
		got := NewSet(p.Actions...)
		if !got.Equal(want) {
			t.Fatalf("options.update actions = %v, want %v", got.Actions(), want.Actions())
		}
	})

	t.Run("resolve read only yields read action", func(t *testing.T) {
		got, err := cat.Resolve([]string{"options.read"})
		if err != nil {
			t.Fatal(err)
		}
		want := NewSet(optionsReadActions()...)
		if !got.Equal(want) {
			t.Fatalf("Resolve(options.read) = %v, want %v", got.Actions(), want.Actions())
		}
	})

	t.Run("options points control no menu", func(t *testing.T) {
		// v11 has no dedicated options menu page: the dictionary is consumed
		// by the vod/art/manga/website admin forms, so an options grant must
		// not make any menu visible.
		if got := cat.MenusFor(NewSet(optionsReadActions()...)); len(got) != 0 {
			t.Fatalf("MenusFor(options.read) = %v, want empty", got)
		}
		if got := cat.MenusFor(NewSet(optionsUpdateActions()...)); len(got) != 0 {
			t.Fatalf("MenusFor(options.update) = %v, want empty", got)
		}
	})
}

func TestOptionsRestrictedGrant(t *testing.T) {
	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var svc Service

	// An ordinary admin holding exactly the options.read point.
	readOnly := NewSet(optionsReadActions()...)

	t.Run("read holder can grant read", func(t *testing.T) {
		if err := svc.ValidateGrantPoints(cat, readOnly, []string{"options.read"}); err != nil {
			t.Fatalf("ValidateGrantPoints(read->read) = %v, want nil", err)
		}
	})

	t.Run("read holder cannot grant update", func(t *testing.T) {
		err := svc.ValidateGrantPoints(cat, readOnly, []string{"options.update"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
		var v *Violation
		if !errors.As(err, &v) {
			t.Fatalf("error is not *Violation: %T", err)
		}
		want := NewSet(optionsUpdateActions()...).Actions()
		if !reflect.DeepEqual(v.Actions, want) {
			t.Fatalf("Violation.Actions = %v, want %v", v.Actions, want)
		}
	})

	t.Run("update holder cannot grant read (asymmetric)", func(t *testing.T) {
		updateOnly := NewSet(optionsUpdateActions()...)
		if err := svc.ValidateGrantPoints(cat, updateOnly, []string{"options.update"}); err != nil {
			t.Fatalf("ValidateGrantPoints(update->update) = %v, want nil", err)
		}
		err := svc.ValidateGrantPoints(cat, updateOnly, []string{"options.read"})
		if code := ViolationCode(err); code != CodeGrantExceedsSelf {
			t.Fatalf("ViolationCode() = %q, want %q", code, CodeGrantExceedsSelf)
		}
	})

	t.Run("super admin can grant both points", func(t *testing.T) {
		super := NewSet(Wildcard)
		if err := svc.ValidateGrantPoints(cat, super, []string{"options.read", "options.update"}); err != nil {
			t.Fatalf("ValidateGrantPoints(super->all) = %v, want nil", err)
		}
	})
}

func TestOptionsNoDefaultAuthorization(t *testing.T) {
	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}

	// The catalog is a registry, not a grant. Registering options.* must not
	// authorize any ordinary role: an empty role and an unrelated role both
	// deny every options request at runtime (AllowsRequest uses keyMatch2 so
	// :key matches a concrete segment).
	readRequests := []Action{
		act("/admin/options/vod_year", "GET"),
	}
	writeRequests := []Action{
		act("/admin/options/vod_year", "PUT"),
	}

	t.Run("empty role authorizes no options request", func(t *testing.T) {
		empty := NewSet()
		for _, r := range append(readRequests, writeRequests...) {
			if empty.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("empty role must not authorize %s %s", r.Method, r.Path)
			}
		}
	})

	t.Run("unrelated role authorizes no options request", func(t *testing.T) {
		unrelated := NewSet(act("/admin/config/:scope", "GET"))
		for _, r := range append(readRequests, writeRequests...) {
			if unrelated.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("config-only role must not authorize %s %s", r.Method, r.Path)
			}
		}
	})

	t.Run("reverse mapping shows no implicit grant", func(t *testing.T) {
		// PointsFor(empty) must not report options.* — the catalog does not
		// confer anything just by containing the points.
		if got := cat.PointsFor(NewSet()); len(got) != 0 {
			t.Fatalf("PointsFor(empty) = %v, want empty (no default grant)", got)
		}
	})

	t.Run("explicit read grant authorizes only GET", func(t *testing.T) {
		read, err := cat.Resolve([]string{"options.read"})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range readRequests {
			if !read.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("read grant must authorize %s %s", r.Method, r.Path)
			}
		}
		for _, r := range writeRequests {
			if read.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("read grant must not authorize %s %s", r.Method, r.Path)
			}
		}
	})

	t.Run("explicit update grant authorizes only PUT", func(t *testing.T) {
		update, err := cat.Resolve([]string{"options.update"})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range writeRequests {
			if !update.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("update grant must authorize %s %s", r.Method, r.Path)
			}
		}
		for _, r := range readRequests {
			if update.AllowsRequest(r.Path, r.Method) {
				t.Fatalf("update grant must not authorize %s %s", r.Method, r.Path)
			}
		}
	})

	t.Run("reverse mapping recovers options points from their actions", func(t *testing.T) {
		readSet, err := cat.Resolve([]string{"options.read"})
		if err != nil {
			t.Fatal(err)
		}
		if got := cat.PointsFor(readSet); !reflect.DeepEqual(got, []string{"options.read"}) {
			t.Fatalf("PointsFor(options.read actions) = %v, want [options.read]", got)
		}
		updateSet, err := cat.Resolve([]string{"options.update"})
		if err != nil {
			t.Fatal(err)
		}
		if got := cat.PointsFor(updateSet); !reflect.DeepEqual(got, []string{"options.update"}) {
			t.Fatalf("PointsFor(options.update actions) = %v, want [options.update]", got)
		}
		both := NewSet(optionsReadActions()...)
		both.Add(optionsUpdateActions()[0])
		if got := cat.PointsFor(both); !reflect.DeepEqual(got, []string{"options.read", "options.update"}) {
			t.Fatalf("PointsFor(both) = %v, want [options.read options.update]", got)
		}
	})
}
