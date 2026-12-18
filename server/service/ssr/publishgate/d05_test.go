package publishgate

import (
	"errors"
	"testing"
)

// TestD05 is the domain acceptance entry for the D05 site publish gate /
// home-language routing slice (docs/AGENTS.md requires a TestDxx entry; run
// with -run '^TestD05$'). It aggregates the card's acceptance assertions
// (05-ssr.md A6 / G01 / V10405): the group id regex, the home/language
// routing, the disabled-language alternate rule, and the public site info.
func TestD05(t *testing.T) {
	cfg := SiteConfig{
		Name:          "测试站",
		PublishStatus: true,
		PublishGroups: `[{"id":"group-a","title":"主站","hint":"","urls":["https://a.example","/mirror"]}]`,
		PublishLinks:  "备用|https://b.example",
		Langs: LanguageConfig{
			Default: "zh-Hans",
			Enabled: []string{"zh-Hans"},
		},
	}

	t.Run("A6/group_id_regex_invalid_is_404", func(t *testing.T) {
		svc := New(cfg)

		// Route-match layer: a malformed id is 404 before any group lookup.
		for _, id := range []string{"UPPER", "has space", "a/b", "", "0123456789abcdef0123456789abcdef0", ".", "-a.b"} {
			if kind, got, ok := MatchRoute(GroupHrefPrefix + id); ok || kind == RouteGroup || got != "" {
				t.Fatalf("MatchRoute(%q) = (%q,%q,%v), want not-matched", GroupHrefPrefix+id, kind, got, ok)
			}
		}
		for _, id := range []string{"UPPER", "has space", "a/b", ""} {
			if _, ok := FindGroup(ParseGroups(cfg.PublishGroups), id); ok {
				t.Fatalf("FindGroup(malformed %q) = ok, want false", id)
			}
		}
		// Service layer: a malformed id is ErrNotFound (404), never a page.
		if _, err := svc.Group("UPPER"); !errors.Is(err, ErrNotFound) || Code(err) != CodeNotFound {
			t.Fatalf("Group(UPPER) err = %v code=%q, want not_found", err, Code(err))
		}
		// A well-formed but unknown id is also 404.
		if _, err := svc.Group("no-such-group"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Group(no-such-group) err = %v, want not_found", err)
		}
		// The boundary id is valid (matches the regex) but not configured.
		if !ValidGroupID("a-b_c-1") {
			t.Fatalf("ValidGroupID(a-b_c-1) = false, want true")
		}
	})

	t.Run("A6/valid_group_route_and_page", func(t *testing.T) {
		svc := New(cfg)

		kind, id, ok := MatchRoute("/site-publish/group/group-a")
		if !ok || kind != RouteGroup || id != "group-a" {
			t.Fatalf("MatchRoute = (%q,%q,%v), want (group,group-a,true)", kind, id, ok)
		}
		page, err := svc.Group("group-a")
		if err != nil {
			t.Fatalf("Group(group-a) err = %v, want nil", err)
		}
		if page.Canonical != "/site-publish/group/group-a" || page.GroupTitle != "主站" {
			t.Fatalf("Group page = %+v, want canonical /site-publish/group/group-a title 主站", page)
		}
		if len(page.Alternates) != 1 || page.Alternates[0].Lang != "zh-Hans" {
			t.Fatalf("group alternates = %+v, want exactly the default lang", page.Alternates)
		}
		if len(page.GroupURLs) != 2 || page.GroupURLs[0] != "https://a.example" || page.GroupURLs[1] != "/mirror" {
			t.Fatalf("group urls = %v, want [https://a.example /mirror]", page.GroupURLs)
		}
	})

	t.Run("G01/home_and_lang_route_both_200", func(t *testing.T) {
		svc := New(cfg)

		// GET / (lang="") -> 200, active default.
		home, err := svc.Home("")
		if err != nil {
			t.Fatalf("Home(\"\") err = %v, want nil (200)", err)
		}
		if home.ActiveLang != "zh-Hans" || home.DefaultLang != "zh-Hans" || home.Canonical != "/" {
			t.Fatalf("Home(\"\") = %+v, want active/default zh-Hans canonical /", home)
		}

		// GET /zh-Hans -> 200, lang=zh-Hans.
		zh, err := svc.Home("zh-Hans")
		if err != nil {
			t.Fatalf("Home(zh-Hans) err = %v, want nil (200)", err)
		}
		if zh.ActiveLang != "zh-Hans" || zh.Canonical != "/" {
			t.Fatalf("Home(zh-Hans) = %+v, want active zh-Hans canonical /", zh)
		}
	})

	t.Run("G01/disabled_language_no_english_alternate", func(t *testing.T) {
		svc := New(cfg) // zh-Hans only

		home, err := svc.Home("")
		if err != nil {
			t.Fatalf("Home err = %v", err)
		}
		for _, a := range home.Alternates {
			if a.Lang == "en" {
				t.Fatalf("alternates = %+v, must not contain disabled en", home.Alternates)
			}
		}

		// The disabled English route itself is 404 (not silently routed).
		if _, err := svc.Home("en"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Home(en) err = %v, want not_found", err)
		}

		// Enabling en makes it appear, proving the gate is the enabled set.
		en := New(SiteConfig{Langs: LanguageConfig{Default: "zh-Hans", Enabled: []string{"zh-Hans", "en"}}})
		enHome, err := en.Home("")
		if err != nil {
			t.Fatalf("en Home err = %v", err)
		}
		var sawEN bool
		for _, a := range enHome.Alternates {
			if a.Lang == "en" {
				sawEN = true
				if a.Href != "/en" {
					t.Fatalf("en alternate href = %q, want /en", a.Href)
				}
			}
		}
		if !sawEN {
			t.Fatalf("enabled en missing from alternates: %+v", enHome.Alternates)
		}
	})

	t.Run("A6/enter_and_switch_lang", func(t *testing.T) {
		svc := New(cfg)

		v := svc.Enter()
		if v.Location != "/" || v.Status == 0 {
			t.Fatalf("Enter = %+v, want redirect / (302)", v)
		}
		if len(v.Cookies) != 1 || v.Cookies[0].Name != EnteredCookieName || v.Cookies[0].Value != "1" {
			t.Fatalf("Enter cookies = %+v, want mac_publish_entered=1", v.Cookies)
		}

		// Disabled target -> 404.
		if _, err := svc.SwitchLang("en", "/"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("SwitchLang(en) err = %v, want not_found", err)
		}

		// Default-language target -> unprefixed back path.
		v, err := svc.SwitchLang("zh-Hans", "/vod/1.html")
		if err != nil {
			t.Fatalf("SwitchLang(zh-Hans) err = %v", err)
		}
		if v.Location != "/vod/1.html" {
			t.Fatalf("SwitchLang(zh-Hans) location = %q, want /vod/1.html", v.Location)
		}
		if v.Cookies[0].Name != LangCookieName || v.Cookies[0].Value != "zh-Hans" {
			t.Fatalf("SwitchLang cookie = %+v, want content_lang=zh-Hans", v.Cookies[0])
		}
		if v.Headers["Cache-Control"] == "" {
			t.Fatalf("SwitchLang headers = %+v, want no-store", v.Headers)
		}

		// A non-default language prefixes the location.
		en := New(SiteConfig{Langs: LanguageConfig{Default: "zh-Hans", Enabled: []string{"zh-Hans", "en"}}})
		v, err = en.SwitchLang("en", "/vod/1.html")
		if err != nil {
			t.Fatalf("en SwitchLang err = %v", err)
		}
		if v.Location != "/en/vod/1.html" {
			t.Fatalf("en SwitchLang location = %q, want /en/vod/1.html", v.Location)
		}
	})

	t.Run("V10405/public_site_info", func(t *testing.T) {
		svc := New(cfg)
		info := svc.SiteInfo()
		if info.Name != "测试站" || info.DefaultLang != "zh-Hans" {
			t.Fatalf("SiteInfo = %+v, want name 测试站 default zh-Hans", info)
		}
		if len(info.EnabledLangs) != 1 || info.EnabledLangs[0] != "zh-Hans" {
			t.Fatalf("SiteInfo enabled = %v, want [zh-Hans]", info.EnabledLangs)
		}
	})

	t.Run("A6/gate_page_and_front_door", func(t *testing.T) {
		svc := New(cfg)

		if !svc.GateActive("", map[string][]string{}, false) {
			t.Fatalf("GateActive(bare home, no cookie) = false, want true (publish on)")
		}
		if svc.GateActive("", map[string][]string{}, true) {
			t.Fatalf("GateActive(bare home, entered cookie) = true, want false")
		}
		if svc.GateActive("zh-Hans", map[string][]string{}, false) {
			t.Fatalf("GateActive(zh-Hans) = true, want false (gate is bare home only)")
		}
		if svc.GateActive("", map[string][]string{"page": {"2"}}, false) {
			t.Fatalf("GateActive(page=2) = true, want false (deep link)")
		}
		if New(SiteConfig{Langs: LanguageConfig{Default: "zh-Hans", Enabled: []string{"zh-Hans"}}}).GateActive("", nil, false) {
			t.Fatalf("GateActive with publish off = true, want false")
		}

		gp := svc.GatePage()
		if gp.Canonical != "/" || gp.EnterHref != EnterHref || !gp.HasGroups || len(gp.Groups) != 1 {
			t.Fatalf("GatePage = %+v, want canonical / enter /site-publish/enter one group", gp)
		}
		if gp.Groups[0].Href != "/site-publish/group/group-a" {
			t.Fatalf("GatePage group href = %q", gp.Groups[0].Href)
		}

		// No groups -> legacy links branch.
		linksOnly := New(SiteConfig{PublishLinks: "备用|https://b.example", Langs: LanguageConfig{Default: "zh-Hans", Enabled: []string{"zh-Hans"}}})
		lp := linksOnly.GatePage()
		if lp.HasGroups || len(lp.Links) != 1 || lp.Links[0].Name != "备用" || lp.Links[0].URL != "https://b.example" {
			t.Fatalf("GatePage(links) = %+v, want one link", lp)
		}
	})
}
