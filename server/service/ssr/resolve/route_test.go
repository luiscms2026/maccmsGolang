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

// TestMatchRouteArtShapes locks the ART01 route wiring: /art (channel home),
// /art/{id} (detail) and /art/{id}/{page} (read page) all resolve to Kind "art".
func TestMatchRouteArtShapes(t *testing.T) {
	r, redirect, ok := matchRoute("/art")
	if !ok || redirect != "" || r.Kind != "art" || r.ID != "" {
		t.Fatalf("matchRoute(/art) = (%+v, %q, %v), want (art, \"\", true)", r, redirect, ok)
	}

	r, _, ok = matchRoute("/art/42")
	if !ok || r.Kind != "art" || r.ID != "42" {
		t.Fatalf("matchRoute(/art/42) = (%+v, %v), want art detail 42", r, ok)
	}

	r, _, ok = matchRoute("/art/42/3")
	if !ok || r.Kind != "art" || r.ID != "42" {
		t.Fatalf("matchRoute(/art/42/3) = (%+v, %v), want art read page (kind art, id 42)", r, ok)
	}
}
