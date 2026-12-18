package publishgate

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func renderGate(t *testing.T, p GatePage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderGate(&sb, p); err != nil {
		t.Fatalf("RenderGate: %v", err)
	}
	return sb.String()
}

func renderGroup(t *testing.T, p GroupPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderGroup(&sb, p); err != nil {
		t.Fatalf("RenderGroup: %v", err)
	}
	return sb.String()
}

func assertNoScript(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Errorf("%s first screen must not depend on JavaScript:\n%s", name, html)
	}
}

// TestSanitizeURL locks the render-side SanitizeURL rule, which must mirror
// server publishgate.SanitizeURL (v11 PublishGate::sanitizeUrl): http(s)
// absolute URLs and site-relative "/" / "." paths pass; javascript:, data:,
// protocol-relative "//host", "/\host" and bare words are dropped.
func TestSanitizeURL(t *testing.T) {
	keep := []string{
		"https://example.test/",
		"http://example.test/a",
		"HTTP://EXAMPLE.TEST/a",
		"/site-publish/group/abc-1_2",
		"/relative/path",
		"./relative",
		"./",
		"  https://example.test/pad  ",
	}
	for _, in := range keep {
		if got := SanitizeURL(in); got == "" {
			t.Errorf("SanitizeURL(%q) dropped a legal URL", in)
		}
	}

	drop := []string{
		"",
		"   ",
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"data:text/html,hi",
		"DATA:text/html,hi",
		"//evil.example/",
		`/\evil.example`,
		"ftp://example.test/",
		"plainword",
	}
	for _, in := range drop {
		if got := SanitizeURL(in); got != "" {
			t.Errorf("SanitizeURL(%q) = %q, want empty", in, got)
		}
	}

	// Trimming: leading/trailing whitespace is stripped before the scheme
	// check (v11 trim).
	if got := SanitizeURL("  https://example.test/pad  "); got != "https://example.test/pad" {
		t.Errorf("SanitizeURL did not trim whitespace: %q", got)
	}
}

// TestRenderGateNoJSFirstScreen locks the default theme gate first screen: a
// standalone document whose <title>, noindex robots meta, canonical and
// hreflang alternates are server-rendered and escaped, with no <script>.
func TestRenderGateNoJSFirstScreen(t *testing.T) {
	got := renderGate(t, GatePage{
		SiteName:     `默认<站> & "测试"`,
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans", "en"},
		Lang:         "zh-Hans",
		Canonical:    "/",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "gate", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	const escapedName = "默认&lt;站&gt; &amp; &#34;测试&#34;"
	if !strings.Contains(got, "<title>"+escapedName+"</title>") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("noindex robots meta missing (v11 block meta):\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="/">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="detail-head__title">`+escapedName+`</h1>`) {
		t.Errorf("escaped site name missing from detail-head title:\n%s", got)
	}
	if !strings.Contains(got, "本站已启用地址访问门闸，请从下方任一入口进入。") {
		t.Errorf("gate message missing:\n%s", got)
	}
	if strings.Contains(got, "默认<站>") {
		t.Errorf("raw site name markup was not escaped:\n%s", got)
	}
}

// TestRenderGateGroupsCardGrid locks the group card grid branch: HasGroups
// renders the 域名组 heading and one sanitized card per group, with no legacy
// tag-list.
func TestRenderGateGroupsCardGrid(t *testing.T) {
	got := renderGate(t, GatePage{
		SiteName:  "默认站",
		HasGroups: true,
		Groups: []GateGroup{
			{ID: "main", Title: "主站入口", Href: GroupHrefPrefix + "main"},
			{ID: "mirror", Title: "镜像站", Href: GroupHrefPrefix + "mirror"},
		},
	})

	if !strings.Contains(got, `<h2 class="section-title">域名组</h2>`) {
		t.Errorf("domain-group heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="card-grid"`) {
		t.Errorf("card-grid container missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="card" href="/site-publish/group/main">`) {
		t.Errorf("group card link missing or not sanitized:\n%s", got)
	}
	if !strings.Contains(got, `<div class="card__title">主站入口</div>`) {
		t.Errorf("group card title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="card__title">镜像站</div>`) {
		t.Errorf("second group card title missing:\n%s", got)
	}
	if strings.Contains(got, "tag-list") {
		t.Errorf("legacy tag-list must not render when groups are configured:\n%s", got)
	}
	assertNoScript(t, "gate groups", got)
}

// TestRenderGateLegacyLinks locks the legacy links branch: when HasGroups is
// false but Links are present, the 域名组 heading renders a tag-list.
func TestRenderGateLegacyLinks(t *testing.T) {
	got := renderGate(t, GatePage{
		SiteName:  "默认站",
		HasGroups: false,
		Links: []Link{
			{Name: "主站", URL: "https://main.example/"},
			{Name: "镜像", URL: "https://mirror.example/"},
		},
	})

	if !strings.Contains(got, `<h2 class="section-title">域名组</h2>`) {
		t.Errorf("domain-group heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="tag-list"`) {
		t.Errorf("tag-list container missing:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="https://main.example/">主站</a></li>`) {
		t.Errorf("legacy link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="https://mirror.example/">镜像</a></li>`) {
		t.Errorf("second legacy link missing:\n%s", got)
	}
	if strings.Contains(got, "card-grid") {
		t.Errorf("card-grid must not render when only legacy links are configured:\n%s", got)
	}
	assertNoScript(t, "gate links", got)
}

// TestRenderGateEnterLink locks the "进入本站" link: it targets EnterHref and
// falls back to the constant when the model leaves EnterHref empty.
func TestRenderGateEnterLink(t *testing.T) {
	got := renderGate(t, GatePage{SiteName: "默认站", EnterHref: EnterHref})
	if !strings.Contains(got, `<a class="btn" href="/site-publish/enter">进入本站</a>`) {
		t.Errorf("enter link missing or wrong href:\n%s", got)
	}

	fallback := renderGate(t, GatePage{SiteName: "默认站"})
	if !strings.Contains(fallback, `<a class="btn" href="/site-publish/enter">进入本站</a>`) {
		t.Errorf("enter link must fall back to the constant when EnterHref is empty:\n%s", fallback)
	}
}

// TestRenderGatePermanentLink locks the permanent-address link: rendered only
// when HasPermanent and the sanitized URL is non-empty, with the text escaped.
func TestRenderGatePermanentLink(t *testing.T) {
	got := renderGate(t, GatePage{
		SiteName:      "默认站",
		HasPermanent:  true,
		PermanentText: "永久地址 & 入口",
		PermanentURL:  "https://permanent.example/",
	})
	if !strings.Contains(got, `<a class="btn btn-outline" href="https://permanent.example/">永久地址 &amp; 入口</a>`) {
		t.Errorf("permanent link missing or not escaped:\n%s", got)
	}
}

// TestRenderGateEmptyState locks the server-rendered empty gate: no permanent,
// no groups, no links render only the detail-head and the enter link, with no
// 域名组 heading and no JavaScript.
func TestRenderGateEmptyState(t *testing.T) {
	got := renderGate(t, GatePage{SiteName: "默认站"})

	if !strings.Contains(got, `<h1 class="detail-head__title">默认站</h1>`) {
		t.Errorf("empty gate detail-head missing:\n%s", got)
	}
	if strings.Contains(got, "域名组") {
		t.Errorf("empty gate must not render the domain-group heading:\n%s", got)
	}
	if strings.Contains(got, "card-grid") || strings.Contains(got, "tag-list") {
		t.Errorf("empty gate must not render any group/link container:\n%s", got)
	}
	if strings.Contains(got, "btn-outline") {
		t.Errorf("empty gate must not render a permanent link:\n%s", got)
	}
	if !strings.Contains(got, `<a class="btn" href="/site-publish/enter">进入本站</a>`) {
		t.Errorf("empty gate must still render the enter link:\n%s", got)
	}
	assertNoScript(t, "empty gate", got)
}

// TestRenderGateSanitizesGateLinks locks the 门闸链接经 SanitizeURL requirement:
// an unsafe permanent URL, group href or legacy link URL is dropped (never
// emitted as a javascript:/data: href), while safe URLs still render.
func TestRenderGateSanitizesGateLinks(t *testing.T) {
	got := renderGate(t, GatePage{
		SiteName:      "默认站",
		HasPermanent:  true,
		PermanentText: "坏链接",
		PermanentURL:  "javascript:alert(1)",
		HasGroups:     true,
		Groups: []GateGroup{
			{ID: "safe", Title: "安全组", Href: GroupHrefPrefix + "safe"},
			{ID: "evil", Title: "危险组", Href: "javascript:alert(2)"},
		},
	})

	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe javascript: URL emitted verbatim:\n%s", got)
	}
	if strings.Contains(got, "坏链接") {
		t.Errorf("permanent link with unsafe URL must be dropped:\n%s", got)
	}
	if strings.Contains(got, "危险组") {
		t.Errorf("group card with unsafe href must be dropped:\n%s", got)
	}
	if !strings.Contains(got, `<a class="card" href="/site-publish/group/safe">`) {
		t.Errorf("safe group card missing:\n%s", got)
	}

	// Legacy link URLs sanitized the same way.
	links := renderGate(t, GatePage{
		SiteName:  "默认站",
		HasGroups: false,
		Links: []Link{
			{Name: "安全", URL: "https://ok.example/"},
			{Name: "危险", URL: "data:text/html,hi"},
		},
	})
	if strings.Contains(links, "data:") || strings.Contains(links, "危险") {
		t.Errorf("legacy link with unsafe URL must be dropped:\n%s", links)
	}
	if !strings.Contains(links, `<li><a href="https://ok.example/">安全</a></li>`) {
		t.Errorf("safe legacy link missing:\n%s", links)
	}
}

// TestRenderGroupNoJSFirstScreen locks the default theme group detail first
// screen: title "group - site", noindex, canonical, alternates, breadcrumb,
// heading, hint, the 可用地址 list and the back-home link, all without JS.
func TestRenderGroupNoJSFirstScreen(t *testing.T) {
	got := renderGroup(t, GroupPage{
		SiteName:    `默认<站> & "测试"`,
		DefaultLang: "zh-Hans",
		Lang:        "zh-Hans",
		Canonical:   GroupHrefPrefix + "main",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: GroupHrefPrefix + "main"},
		},
		BackHref:   "/",
		GroupTitle: `主站入口 <b>&</b>`,
		GroupHint:  "请选择可用地址。",
		GroupURLs:  []string{"https://main.example/", "https://mirror.example/"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "group", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>主站入口 &lt;b&gt;&amp;&lt;/b&gt; - 默认&lt;站&gt; &amp; &#34;测试&#34;</title>") {
		t.Errorf("escaped group title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("noindex robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="/site-publish/group/main">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/site-publish/group/main">`) {
		t.Errorf("alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<nav class="breadcrumb"><a href="/">首页</a> › 主站入口 &lt;b&gt;&amp;&lt;/b&gt;</nav>`) {
		t.Errorf("breadcrumb missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<h1>主站入口 &lt;b&gt;&amp;&lt;/b&gt;</h1>`) {
		t.Errorf("group h1 missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, "请选择可用地址。") {
		t.Errorf("group hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="section-title">可用地址</h2>`) {
		t.Errorf("available-addresses heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="https://main.example/">https://main.example/</a></li>`) {
		t.Errorf("group address link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="https://mirror.example/">https://mirror.example/</a></li>`) {
		t.Errorf("second group address link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="btn" href="/">返回首页</a>`) {
		t.Errorf("back-home link missing:\n%s", got)
	}
	if strings.Contains(got, "默认<站>") || strings.Contains(got, "<b>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderGroupPermanentLink locks the group page permanent-address link.
func TestRenderGroupPermanentLink(t *testing.T) {
	got := renderGroup(t, GroupPage{
		SiteName:      "默认站",
		GroupTitle:    "主站入口",
		HasPermanent:  true,
		PermanentText: "永久地址",
		PermanentURL:  "https://permanent.example/",
	})
	if !strings.Contains(got, `<a class="btn btn-outline" href="https://permanent.example/">永久地址</a>`) {
		t.Errorf("permanent link missing:\n%s", got)
	}
}

// TestRenderGroupEmptyState locks the server-rendered empty group: heading,
// 可用地址 heading with an empty list, no hint, no permanent, and the back-home
// link, with no JavaScript.
func TestRenderGroupEmptyState(t *testing.T) {
	got := renderGroup(t, GroupPage{
		SiteName:   "默认站",
		GroupTitle: "空组",
		BackHref:   "/",
	})

	if !strings.Contains(got, `<h1>空组</h1>`) {
		t.Errorf("empty group h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="section-title">可用地址</h2>`) {
		t.Errorf("available-addresses heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<ul class="tag-list">`) {
		t.Errorf("tag-list ul missing:\n%s", got)
	}
	if strings.Contains(got, "<li>") {
		t.Errorf("empty group must render no address items:\n%s", got)
	}
	if strings.Contains(got, "btn-outline") {
		t.Errorf("empty group must not render a permanent link:\n%s", got)
	}
	if !strings.Contains(got, `<a class="btn" href="/">返回首页</a>`) {
		t.Errorf("empty group must still render the back-home link:\n%s", got)
	}
	assertNoScript(t, "empty group", got)
}

// TestRenderGroupSanitizesGateLinks locks the group page SanitizeURL rule: an
// unsafe group address or permanent URL is dropped, safe ones render.
func TestRenderGroupSanitizesGateLinks(t *testing.T) {
	got := renderGroup(t, GroupPage{
		SiteName:      "默认站",
		GroupTitle:    "主站入口",
		HasPermanent:  true,
		PermanentText: "坏链接",
		PermanentURL:  "javascript:alert(1)",
		GroupURLs: []string{
			"https://ok.example/",
			"javascript:alert(2)",
			"//evil.example/",
		},
	})

	if strings.Contains(got, "javascript:") || strings.Contains(got, "evil.example") {
		t.Errorf("unsafe group address or permanent URL emitted:\n%s", got)
	}
	if strings.Contains(got, "坏链接") {
		t.Errorf("permanent link with unsafe URL must be dropped:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="https://ok.example/">https://ok.example/</a></li>`) {
		t.Errorf("safe group address missing:\n%s", got)
	}
	if n := strings.Count(got, "<li>"); n != 1 {
		t.Errorf("want exactly 1 rendered address item, got %d:\n%s", n, got)
	}
}

// TestBackURLFallback locks the BackURL fallback: an empty BackHref renders the
// "/" back-home link.
func TestBackURLFallback(t *testing.T) {
	got := renderGroup(t, GroupPage{SiteName: "默认站", GroupTitle: "主站入口"})
	if !strings.Contains(got, `<a class="btn" href="/">返回首页</a>`) {
		t.Errorf("back-home link must fall back to / when BackHref is empty:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/">首页</a>`) {
		t.Errorf("breadcrumb home link must fall back to / when BackHref is empty:\n%s", got)
	}
}

// TestTemplateNames locks the lookup names: ParseFS names each template by its
// base name, the names the shared renderer must dispatch to once the embed
// glob includes templates/default/publish_gate/*.
func TestTemplateNames(t *testing.T) {
	if templates.Lookup("publish_gate.html") == nil {
		t.Errorf("Lookup(publish_gate.html) is nil")
	}
	if templates.Lookup("publish_group.html") == nil {
		t.Errorf("Lookup(publish_group.html) is nil")
	}
}

// TestGatePageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the gate page must populate, and that it round
// trips losslessly.
func TestGatePageJSONRoundTripContract(t *testing.T) {
	p := GatePage{
		SiteName:      "默认站",
		DefaultLang:   "zh-Hans",
		EnabledLangs:  []string{"zh-Hans", "en"},
		Lang:          "zh-Hans",
		Canonical:     "/",
		Alternates:    []Alternate{{Lang: "zh-Hans", Href: "/"}},
		EnterHref:     EnterHref,
		HasPermanent:  true,
		PermanentText: "永久地址",
		PermanentURL:  "https://example.test/",
		HasGroups:     true,
		Groups: []GateGroup{
			{ID: "main", Title: "主站入口", Href: GroupHrefPrefix + "main"},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back GatePage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// A minimal model must marshal to {} (all fields omitempty), matching the
	// sibling slices' contract.
	min, err := json.Marshal(GatePage{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{}` {
		t.Errorf("minimal GatePage = %s, want {}", min)
	}
}

// TestGroupPageJSONRoundTripContract locks the render-side typed model shape
// the internal page API adapter for the group page must populate, and that it
// round trips losslessly.
func TestGroupPageJSONRoundTripContract(t *testing.T) {
	p := GroupPage{
		SiteName:      "默认站",
		DefaultLang:   "zh-Hans",
		EnabledLangs:  []string{"zh-Hans"},
		Lang:          "zh-Hans",
		Canonical:     GroupHrefPrefix + "main",
		Alternates:    []Alternate{{Lang: "zh-Hans", Href: GroupHrefPrefix + "main"}},
		BackHref:      "/",
		GroupTitle:    "主站入口",
		GroupHint:     "请选择可用地址。",
		GroupURLs:     []string{"https://main.example/"},
		HasPermanent:  true,
		PermanentText: "永久地址",
		PermanentURL:  "https://example.test/",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back GroupPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	min, err := json.Marshal(GroupPage{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{}` {
		t.Errorf("minimal GroupPage = %s, want {}", min)
	}
}

// TestGatePageEnterURLAndGroupPageBackURL lock the constant fallback methods.
func TestGatePageEnterURLAndGroupPageBackURL(t *testing.T) {
	if got := (GatePage{}).EnterURL(); got != EnterHref {
		t.Errorf("EnterURL() = %q, want %q", got, EnterHref)
	}
	if got := (GatePage{EnterHref: "/custom"}).EnterURL(); got != "/custom" {
		t.Errorf("EnterURL() = %q, want %q", got, "/custom")
	}
	if got := (GroupPage{}).BackURL(); got != "/" {
		t.Errorf("BackURL() = %q, want %q", got, "/")
	}
	if got := (GroupPage{BackHref: "/home"}).BackURL(); got != "/home" {
		t.Errorf("BackURL() = %q, want %q", got, "/home")
	}
}
