package routes

import (
	"errors"
	"testing"
)

// Synthetic theme-plugin fixtures mirroring the v11 kanjutheme/lulutheme route
// declarations (13 and 6 GET routes, both global — no bound domain). They are
// data-only and use synthetic namespaces/classes; no database or network.

const (
	kanjuNS = "server/plugin/kanjutheme"
	luluNS  = "server/plugin/lulutheme"
	demoNS  = "server/plugin/demo"
)

func r(method, path, class, action string) Route {
	return Route{Method: Method(method), Path: path, Handler: Handler{Class: class, Action: action}}
}

func kanjuTheme() Declaration {
	ns := kanjuNS + "/controller/"
	return Declaration{
		Slug:      "kanjutheme",
		Namespace: kanjuNS,
		Routes: []Route{
			r("GET", "/short-drama", ns+"ShortDrama", "index"),
			r("GET", "/short-drama/:id", ns+"ShortDrama", "show"),
			r("GET", "/playlists/explore", ns+"Playlist", "explore"),
			r("GET", "/playlists/share-code", ns+"Playlist", "shareCode"),
			r("GET", "/playlists", ns+"Playlist", "mine"),
			r("GET", "/playlists/:id", ns+"Playlist", "show"),
			r("GET", "/updates", ns+"Calendar", "index"),
			r("GET", "/midnight-theater/catalog", ns+"Midnight", "catalog"),
			r("GET", "/midnight-theater", ns+"Midnight", "index"),
			r("GET", "/download", ns+"Entry", "download"),
			r("GET", "/s", ns+"Entry", "home"),
			r("GET", "/collections/today", ns+"AiSearch", "today"),
			r("GET", "/ai-search", ns+"AiSearch", "index"),
		},
	}
}

func luluTheme() Declaration {
	ns := luluNS + "/controller/"
	return Declaration{
		Slug:      "lulutheme",
		Namespace: luluNS,
		Routes: []Route{
			r("GET", "/ai/create/:id", ns+"Ai", "create"),
			r("GET", "/ai/cases/:id", ns+"Ai", "cases"),
			r("GET", "/ai", ns+"Ai", "index"),
			r("GET", "/recommended", ns+"Recommended", "index"),
			r("GET", "/series", ns+"Series", "index"),
			r("GET", "/series/:id", ns+"Series", "show"),
		},
	}
}

// defaultCore is a synthetic core view: reserved literal first-segments plus
// application names, and the v11 default url_rule pseudo-static templates.
func defaultCore() Core {
	return Core{
		ReservedSegments: map[string]bool{
			"rss":     true,
			"admin":   true,
			"api":     true,
			"play":    true,
			"down":    true,
			"gbook":   true,
			"comment": true,
			"label":   true,
		},
		URLRules: []string{
			"/vod/{id}.html",
			"/art/{id}.html",
			"/manga/{id}.html",
			"/actor/{id}.html",
			"/type/{en}.html",
			"/play/{id}/{sid}/{nid}.html",
			"/down/{id}/{sid}/{nid}.html",
		},
	}
}

func TestValidateShapeThemePlugins(t *testing.T) {
	svc := New(defaultCore())
	for _, d := range []Declaration{kanjuTheme(), luluTheme()} {
		if err := svc.ValidateShape(d); err != nil {
			t.Fatalf("ValidateShape(%s): unexpected error: %v", d.Slug, err)
		}
	}
}

func TestValidateShapeRejectsInvalid(t *testing.T) {
	svc := New(defaultCore())
	base := Declaration{Slug: "demo", Namespace: demoNS}
	cases := []struct {
		name   string
		routes []Route
	}{
		{"PUT method", []Route{r("PUT", "/demo/x", demoNS+"/controller/Demo", "hello")}},
		{"relative path", []Route{r("GET", "demo/x", demoNS+"/controller/Demo", "hello")}},
		{"handler outside namespace", []Route{r("GET", "/demo/x", "server/plugin/other/Demo", "hello")}},
		{"handler sibling namespace prefix", []Route{r("GET", "/demo/x", demoNS+"2/controller/Demo", "hello")}},
		{"handler equals namespace only", []Route{r("GET", "/demo/x", demoNS, "hello")}},
		{"missing action", []Route{r("GET", "/demo/x", demoNS+"/controller/Demo", "")}},
		{"missing class", []Route{r("GET", "/demo/x", "", "hello")}},
		{"double slash", []Route{r("GET", "/demo//x", demoNS+"/controller/Demo", "hello")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := base
			d.Routes = tc.routes
			err := svc.ValidateShape(d)
			if err == nil {
				t.Fatalf("expected plugin_route_invalid, got nil")
			}
			if !Is(err, CodeInvalid) {
				t.Fatalf("expected code %q, got %v", CodeInvalid, err)
			}
		})
	}
}

func TestValidateShapeRejectsInvalidDomain(t *testing.T) {
	svc := New(defaultCore())
	d := Declaration{Slug: "demo", Namespace: demoNS, Domain: "not a domain",
		Routes: []Route{r("GET", "/demo/x", demoNS+"/controller/Demo", "hello")}}
	err := svc.ValidateShape(d)
	if err == nil || !Is(err, CodeInvalid) {
		t.Fatalf("expected plugin_route_invalid for bad domain, got %v", err)
	}
}

func TestConflictsCoreFirstSegmentAndLanguage(t *testing.T) {
	svc := New(defaultCore())
	cases := []string{"/rss/x", "/admin/x", "/", "/en", "/zh-Hans"}
	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			d := Declaration{Slug: "demo", Namespace: demoNS,
				Routes: []Route{r("GET", path, demoNS+"/controller/Demo", "hello")}}
			conflicts := svc.Conflicts(d, nil)
			if len(conflicts) == 0 {
				t.Fatalf("expected conflict for %q, got none", path)
			}
			found := false
			for _, c := range conflicts {
				if c == "GET "+path {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected conflict entry %q, got %v", "GET "+path, conflicts)
			}
		})
	}
}

func TestConflictsURLRuleReverseResolution(t *testing.T) {
	core := defaultCore()
	svc := New(core)

	// /vod/1.html reverse-resolves against the default /vod/{id}.html.
	d := Declaration{Slug: "demo", Namespace: demoNS,
		Routes: []Route{r("GET", "/vod/1.html", demoNS+"/controller/Demo", "hello")}}
	if err := svc.Validate(d, nil); err == nil || !Is(err, CodeConflict) {
		t.Fatalf("expected plugin_route_conflict for /vod/1.html, got %v", err)
	}

	// The same path is fine when the template is switched away from it.
	core.URLRules = []string{"/movie/{id}.html"}
	svc2 := New(core)
	if err := svc2.Validate(d, nil); err != nil {
		t.Fatalf("expected no conflict with non-matching template, got %v", err)
	}

	// With /movie/{id}.html configured, /movie/1.html now conflicts.
	d2 := Declaration{Slug: "demo", Namespace: demoNS,
		Routes: []Route{r("GET", "/movie/1.html", demoNS+"/controller/Demo", "hello")}}
	if err := svc2.Validate(d2, nil); err == nil || !Is(err, CodeConflict) {
		t.Fatalf("expected plugin_route_conflict for /movie/1.html, got %v", err)
	}
}

func TestConflictsOtherPluginSameMethodPath(t *testing.T) {
	svc := New(defaultCore())
	other := Declaration{Slug: "other", Namespace: demoNS,
		Routes: []Route{r("GET", "/demo/hello", demoNS+"/controller/Demo", "hello")}}
	d := Declaration{Slug: "demo", Namespace: demoNS,
		Routes: []Route{r("GET", "/demo/hello", demoNS+"/controller/Demo", "hello")}}
	if err := svc.Validate(d, []Declaration{other}); err == nil || !Is(err, CodeConflict) {
		t.Fatalf("expected plugin_route_conflict for same method+path, got %v", err)
	}

	// Different method on the same path is not a collision.
	d2 := Declaration{Slug: "demo", Namespace: demoNS,
		Routes: []Route{r("POST", "/demo/hello", demoNS+"/controller/Demo", "hello")}}
	if err := svc.Validate(d2, []Declaration{other}); err != nil {
		t.Fatalf("expected no conflict for different method, got %v", err)
	}
}

func TestConflictsSameDomain(t *testing.T) {
	svc := New(defaultCore())
	other := Declaration{Slug: "other", Domain: "demo.example.test",
		Routes: []Route{r("GET", "/", demoNS+"/controller/Demo", "hello")}}
	d := Declaration{Slug: "demo", Domain: "DEMO.example.test",
		Routes: []Route{r("GET", "/", demoNS+"/controller/Demo", "hello")}}
	if err := svc.Validate(d, []Declaration{other}); err == nil || !Is(err, CodeConflict) {
		t.Fatalf("expected plugin_route_conflict for same domain (case-insensitive), got %v", err)
	}
}

func TestThemePluginsCoexist(t *testing.T) {
	svc := New(defaultCore())
	kanju := kanjuTheme()
	lulu := luluTheme()

	if err := svc.Validate(kanju, nil); err != nil {
		t.Fatalf("kanju alone should be conflict-free: %v", err)
	}
	if err := svc.Validate(lulu, []Declaration{kanju}); err != nil {
		t.Fatalf("lulu alongside kanju should be conflict-free: %v", err)
	}
}

// TestEnableDisableCombination drives the v11 "启停组合" scenarios: enable only
// one companion plugin, enable both theme plugins together, then disable them
// separately and verify the active set at each step.
func TestEnableDisableCombination(t *testing.T) {
	svc := New(defaultCore())
	kanju := kanjuTheme()
	lulu := luluTheme()

	var enabled []Declaration

	// Enable only kanju.
	var err error
	enabled, err = svc.Enable(enabled, kanju)
	if err != nil {
		t.Fatalf("enable kanju: %v", err)
	}
	if len(enabled) != 1 || enabled[0].Slug != "kanjutheme" || len(enabled[0].Routes) != 13 {
		t.Fatalf("after enabling kanju: got %d decls (routes=%d)", len(enabled), len(enabled[0].Routes))
	}

	// Enable lulu alongside kanju — both theme plugins active.
	enabled, err = svc.Enable(enabled, lulu)
	if err != nil {
		t.Fatalf("enable lulu alongside kanju: %v", err)
	}
	if len(enabled) != 2 {
		t.Fatalf("expected 2 enabled decls, got %d", len(enabled))
	}
	total := 0
	for _, e := range enabled {
		total += len(e.Routes)
	}
	if total != 13+6 {
		t.Fatalf("expected 19 active routes, got %d", total)
	}

	// Disable kanju only.
	enabled, found := svc.Disable(enabled, "kanjutheme")
	if !found || len(enabled) != 1 || enabled[0].Slug != "lulutheme" {
		t.Fatalf("after disabling kanju: found=%v got %d decls", found, len(enabled))
	}

	// Disable lulu only — nothing left.
	enabled, found = svc.Disable(enabled, "lulutheme")
	if !found || len(enabled) != 0 {
		t.Fatalf("after disabling lulu: found=%v got %d decls", found, len(enabled))
	}

	// Disabling an unknown slug reports not-found.
	_, found = svc.Disable(enabled, "lulutheme")
	if found {
		t.Fatalf("disabling unknown slug should report found=false")
	}
}

func TestEnableFailsWithoutMutatingSet(t *testing.T) {
	svc := New(defaultCore())
	enabled := []Declaration{kanjuTheme()}

	bad := Declaration{Slug: "demo", Namespace: demoNS,
		Routes: []Route{r("GET", "/rss/x", demoNS+"/controller/Demo", "hello")}}
	out, err := svc.Enable(enabled, bad)
	if err == nil || !Is(err, CodeConflict) {
		t.Fatalf("expected plugin_route_conflict, got %v", err)
	}
	if len(out) != 1 || out[0].Slug != "kanjutheme" {
		t.Fatalf("enable must not mutate the set on failure, got %d decls", len(out))
	}
}

func TestViolationErrorAndIs(t *testing.T) {
	v := newViolation(CodeConflict, "GET /rss/x", "GET /en")
	if got := v.Error(); got != "plugin_route_conflict: GET /rss/x, GET /en" {
		t.Fatalf("unexpected error string: %q", got)
	}
	if !Is(v, CodeConflict) || Is(v, CodeInvalid) {
		t.Fatalf("Is() misreported violation code")
	}
	if Is(errors.New("other"), CodeConflict) {
		t.Fatalf("Is() should be false for non-Violation")
	}
}

func TestURLRuleTemplateParse(t *testing.T) {
	cases := []struct {
		template string
		path     string
		want     bool
	}{
		{"/vod/{id}.html", "/vod/1.html", true},
		{"/vod/{id}.html", "/movie/1.html", false},
		{"/vod/{id}.html", "/vod/x.html", false},   // id is numeric
		{"/vod/{id}.html", "/vod/007.html", false}, // leading zero
		{"/type/{en}.html", "/type/comedy.html", true},
		{"/play/{id}/{sid}/{nid}.html", "/play/1/0/1.html", true},
		{"/play/{id}/{sid}/{nid}.html", "/play/1/0.html", false}, // segment count
		{"/vod/{id}", "/vod/1", true},
		{"/vod/{id}/", "/vod/1/", true}, // trailing slash (suffix_hide)
		{"/list/{page}", "/list", true}, // optional trailing page
		{"/list/{page}", "/list/2", true},
		{"/year/{year}", "/year/2026", true},
		{"/year/{year}", "/year/26", false}, // fixed width 4
		{"/month/{month}", "/month/12", true},
		{"/month/{month}", "/month/13", false}, // out of range
		{"/day/{day}", "/day/31", true},
		{"/day/{day}", "/day/00", false}, // 00 invalid (min 1)
		// multi-placeholder segment (v10 rewrite form)
		{"/vodplay/{id}-{sid}-{nid}", "/vodplay/1-0-1", true},
		{"/vodplay/{id}-{sid}-{nid}", "/vodplay/1-0", false},
		// invalid templates never match
		{"vod/{id}.html", "/vod/1.html", false},
		{"/vod/{id}.html", "/vod/1", false}, // .html suffix missing
	}
	for _, tc := range cases {
		if got := matchesTemplate(tc.template, tc.path); got != tc.want {
			t.Errorf("matchesTemplate(%q, %q) = %v, want %v", tc.template, tc.path, got, tc.want)
		}
	}
}

func TestConflictsURLRuleShortPathNoPanic(t *testing.T) {
	core := defaultCore()
	core.URLRules = []string{"/a{id}a"}
	svc := New(core)

	// The template is valid, and "/a" is a valid route path. Reverse-resolution
	// must simply report no conflict instead of panicking on prefix/suffix overlap.
	d := Declaration{Slug: "demo", Namespace: demoNS,
		Routes: []Route{r("GET", "/a", demoNS+"/controller/Demo", "hello")}}
	if conflicts := svc.Conflicts(d, nil); len(conflicts) != 0 {
		t.Fatalf("Conflicts(/a) = %v, want none", conflicts)
	}
	if err := svc.Validate(d, nil); err != nil {
		t.Fatalf("Validate(/a) = %v, want nil", err)
	}

	// A path that actually fills the placeholder still conflicts.
	d2 := Declaration{Slug: "demo", Namespace: demoNS,
		Routes: []Route{r("GET", "/a1a", demoNS+"/controller/Demo", "hello")}}
	if err := svc.Validate(d2, nil); err == nil || !Is(err, CodeConflict) {
		t.Fatalf("expected plugin_route_conflict for /a1a, got %v", err)
	}
}

func TestIsValidTemplate(t *testing.T) {
	valid := []string{
		"/vod/{id}.html",
		"/type/{en}.html",
		"/play/{id}/{sid}/{nid}.html",
		"/vod/{id}/",
		"/list/{page}",
	}
	invalid := []string{
		"",
		"/",
		"vod/{id}.html",       // no leading slash
		"/vod//x",             // double slash
		"/vod/../x",           // traversal
		"/vod?x=1",            // query string
		"/vod/{id}/{id}",      // duplicate placeholder
		"/vod/{unknown}.html", // unknown placeholder
		"/vod/{i{d}}.html",    // nested braces
		"/vod/{id}{page}",     // two adjacent placeholders without non-digit literal
	}
	for _, tmpl := range valid {
		if !isValidTemplate(tmpl) {
			t.Errorf("isValidTemplate(%q) = false, want true", tmpl)
		}
	}
	for _, tmpl := range invalid {
		if isValidTemplate(tmpl) {
			t.Errorf("isValidTemplate(%q) = true, want false", tmpl)
		}
	}
}
