package resolve

import "testing"

// TestMatchRouteActorList locks the MOD01 list-route wiring: /actor (and the
// language-stripped form) resolves to Route{Kind:"actor", ID:""} so the actor
// resolver dispatches the index, while /actor/{id} stays a detail route.
func TestMatchRouteActorList(t *testing.T) {
	r, redirect, ok := matchRoute("/actor")
	if !ok || redirect != "" || r.Kind != "actor" || r.ID != "" {
		t.Fatalf("matchRoute(/actor) = (%+v, %q, %v), want (actor, \"\", true)", r, redirect, ok)
	}

	r, redirect, ok = matchRoute("/actor/42")
	if !ok || redirect != "" || r.Kind != "actor" || r.ID != "42" {
		t.Fatalf("matchRoute(/actor/42) = (%+v, %q, %v), want actor detail 42 (200, no redirect — v11 explicit :id route)", r, redirect, ok)
	}

	r, _, ok = matchRoute("/actor/42.html")
	if !ok || r.Kind != "actor" || r.ID != "42" {
		t.Fatalf("matchRoute(/actor/42.html) = (%+v, %v), want actor detail 42", r, ok)
	}
}
