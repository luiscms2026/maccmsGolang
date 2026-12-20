package websitedetail

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// websiteConfig returns a config with a minimal non-zero website (id 1).
func websiteConfig() Config {
	cfg := DefaultConfig()
	cfg.Website = Website{ID: 1, Name: "测试网址", Logo: "/logo/a.png", Content: "<p>网址简介</p>"}
	return cfg
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "website_detail" {
		t.Fatalf("ID = %q, want website_detail", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_website_detail" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" {
		t.Fatalf("Category/Kind = %q/%q, want detail/detail", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (component.json palette)")
	}
	if m.StyleMode != "peer_only" {
		t.Fatalf("StyleMode = %q, want peer_only", m.StyleMode)
	}
	if len(m.PeerStyles) != 1 || m.PeerStyles[0] != "shared/css/entity_detail.css" {
		t.Fatalf("PeerStyles = %v, want [shared/css/entity_detail.css]", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if got := m.Context.PageTypes; len(got) != 1 || got[0] != "detail" {
		t.Fatalf("PageTypes = %v, want [detail]", got)
	}
	if got := m.Context.Requires; len(got) != 1 || got[0] != "obj.website_id" {
		t.Fatalf("Requires = %v, want [obj.website_id]", got)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 1 {
		t.Fatalf("schema prop count = %d, want 1", len(s))
	}
	si, ok := s["show_intro"]
	if !ok {
		t.Fatalf("show_intro missing from schema")
	}
	if si.Type != "boolean" || si.Trait != "show_intro" || si.Default != true {
		t.Fatalf("show_intro schema = %+v", si)
	}
}

// ---- guard ---------------------------------------------------------------

func TestRenderNothingWhenNoWebsite(t *testing.T) {
	out := render(t, DefaultConfig()) // Website.ID == 0
	if out != "" {
		t.Fatalf("website_id=0 must render nothing, got %q", out)
	}
}

// ---- default structure ------------------------------------------------------

func TestRenderDefaultStructure(t *testing.T) {
	out := render(t, websiteConfig())
	for _, want := range []string{
		`<div class="pb-entity-detail" data-component="website_detail">`,
		`class="pb-entity-detail__crumb mac-crumb"`,
		`aria-label="breadcrumb"`,
		`data-lang="string_home"`,
		`data-lang="string_website_short"`,
		`class="pb-entity-detail__crumb-cur"`,
		`class="pb-entity-detail__head"`,
		`class="pb-entity-detail__pic pb-entity-detail__pic--logo"`,
		`width="120" height="120"`,
		`decoding="async" fetchpriority="high"`,
		`class="pb-entity-detail__body"`,
		`class="pb-entity-detail__title"`,
		`class="pb-entity-detail__meta-dl"`,
		`class="pb-entity-detail__actions"`,
		`class="pb-entity-detail__cta"`,
		`target="_blank" rel="nofollow noopener"`,
		`data-lang="string_website_go"`,
		`id="website-intro"`,
		`data-lang="string_website_intro"`,
		`class="pb-entity-detail__panel-body prose"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("default render missing %q:\n%s", want, out)
		}
	}
}

func TestRenderCrumbAndHeaderValues(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Name = "优酷"
	cfg.Website.Logo = "/logo/youku.png"
	out := render(t, cfg)
	if !strings.Contains(out, `<img src="/logo/youku.png" alt="优酷" width="120" height="120"`) {
		t.Fatalf("logo img not rendered correctly:\n%s", out)
	}
	if !strings.Contains(out, `<h1 class="pb-entity-detail__title">优酷</h1>`) {
		t.Fatalf("title not rendered correctly")
	}
	if !strings.Contains(out, `<span class="pb-entity-detail__crumb-cur">优酷</span>`) {
		t.Fatalf("crumb current not rendered correctly")
	}
}

func TestRenderDefaultRoutes(t *testing.T) {
	out := render(t, websiteConfig())
	if !strings.Contains(out, `<a href="/" data-lang="string_home">首页</a>`) {
		t.Fatalf("default home path / not rendered")
	}
	if !strings.Contains(out, `<a href="/website" data-lang="string_website_short">网址</a>`) {
		t.Fatalf("default website index /website not rendered")
	}
	// default CTA href = bare /website, icon src = path_tpl + channel-map.svg.
	if !strings.Contains(out, `<a class="pb-entity-detail__cta" href="/website"`) {
		t.Fatalf("default CTA href /website not rendered:\n%s", out)
	}
	if !strings.Contains(out, `src="/template/_shared/starter/page-builder-components/website_detail/icons/channel-map.svg"`) {
		t.Fatalf("default icon src not rendered:\n%s", out)
	}
}

func TestRenderRouteOverrides(t *testing.T) {
	cfg := websiteConfig()
	cfg.HomePath = "/zh-Hans"
	cfg.WebsiteIndexURL = "/nav"
	cfg.PathTpl = "/theme/custom/"
	out := render(t, cfg)
	if !strings.Contains(out, `<a href="/zh-Hans" data-lang="string_home">首页</a>`) {
		t.Fatalf("home path override not rendered")
	}
	if !strings.Contains(out, `<a href="/nav" data-lang="string_website_short">网址</a>`) {
		t.Fatalf("website index override not rendered")
	}
	if !strings.Contains(out, `src="/theme/custom/page-builder-components/website_detail/icons/channel-map.svg"`) {
		t.Fatalf("path_tpl override not applied to icon src:\n%s", out)
	}
}

// ---- type breadcrumb ---------------------------------------------------------

func TestRenderTypeBreadcrumb(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Type = &WebsiteType{TypeName: "视频站"}
	cfg.Resolvers = &Resolvers{TypeURL: func(*WebsiteType) string { return "/type/video" }}
	out := render(t, cfg)
	if !strings.Contains(out, `<a href="/type/video">视频站</a>`) {
		t.Fatalf("type breadcrumb not rendered:\n%s", out)
	}
	// 首页 / 网址 / 视频站 / title -> 3 separators.
	if got := strings.Count(out, `class="pb-entity-detail__crumb-sep"`); got != 3 {
		t.Fatalf("type crumb separator count = %d, want 3:\n%s", got, out)
	}
}

func TestRenderNoTypeBreadcrumbWhenNil(t *testing.T) {
	out := render(t, websiteConfig()) // Type == nil
	// 首页 / 网址 / title -> exactly 2 separators, no type crumb.
	if got := strings.Count(out, `class="pb-entity-detail__crumb-sep"`); got != 2 {
		t.Fatalf("crumb separator count = %d, want 2 (no type crumb):\n%s", got, out)
	}
}

func TestRenderNoTypeBreadcrumbWhenEmptyName(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Type = &WebsiteType{TypeName: ""}
	out := render(t, cfg)
	if got := strings.Count(out, `class="pb-entity-detail__crumb-sep"`); got != 2 {
		t.Fatalf("empty type_name must not add a crumb segment, separators = %d:\n%s", got, out)
	}
}

// ---- intro panel -------------------------------------------------------------

func TestRenderIntroShown(t *testing.T) {
	out := render(t, websiteConfig()) // content = "<p>网址简介</p>"
	if !strings.Contains(out, `<div class="pb-entity-detail__panel-body prose"><p>网址简介</p></div>`) {
		t.Fatalf("intro panel body not rendered verbatim:\n%s", out)
	}
}

func TestRenderIntroHiddenWhenShowIntroFalse(t *testing.T) {
	cfg := websiteConfig()
	cfg.Props.ShowIntro = boolPtr(false)
	out := render(t, cfg)
	if strings.Contains(out, `id="website-intro"`) {
		t.Fatalf("show_intro=false must hide the intro panel")
	}
}

func TestRenderIntroHiddenWhenContentEmpty(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Content = "   "
	out := render(t, cfg)
	if strings.Contains(out, `id="website-intro"`) {
		t.Fatalf("whitespace-only content must hide the intro panel")
	}
}

func TestRenderIntroShownWhenContentWhitespaceTrimmed(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Content = "\n\t<p>内容</p>\n"
	out := render(t, cfg)
	if !strings.Contains(out, `id="website-intro"`) {
		t.Fatalf("non-whitespace-trimmed content must show the intro panel")
	}
}

// ---- meta rows --------------------------------------------------------------

func TestRenderMetaRowsPresent(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Area = "中国大陆"
	cfg.Website.Lang = "简体中文"
	cfg.Website.Remarks = "备注说明"
	out := render(t, cfg)
	for _, want := range []string{
		`<dt data-lang="string_show_dq">地区</dt><dd>中国大陆</dd>`,
		`<dt data-lang="string_show_yy">语言</dt><dd>简体中文</dd>`,
		`<dt data-lang="mall_remarks">备注</dt><dd>备注说明</dd>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("meta render missing %q:\n%s", want, out)
		}
	}
}

func TestRenderMetaRowsAbsentWhenEmpty(t *testing.T) {
	out := render(t, websiteConfig()) // no meta fields set
	for _, forbidden := range []string{
		`data-lang="string_show_dq"`,
		`data-lang="string_show_yy"`,
		`data-lang="mall_remarks"`,
	} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("empty meta field must not render %q", forbidden)
		}
	}
}

// ---- logo fallback ------------------------------------------------------------

func TestRenderLogoFallsBackToPic(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Logo = ""
	cfg.Website.Pic = "/pic/b.png"
	out := render(t, cfg)
	if !strings.Contains(out, `src="/pic/b.png"`) {
		t.Fatalf("logo must fall back to pic:\n%s", out)
	}
}

func TestRenderEmptyLogoNoSrc(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Logo = "  "
	cfg.Website.Pic = ""
	out := render(t, cfg)
	if !strings.Contains(out, `src=""`) {
		t.Fatalf("empty logo/pic must render empty src:\n%s", out)
	}
}

// ---- resolvers ----------------------------------------------------------------

func TestRenderImgURLResolver(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Logo = "logo/youku.png"
	cfg.Resolvers = &Resolvers{ImgURL: func(p string) string { return "https://cdn.test/" + p }}
	out := render(t, cfg)
	if !strings.Contains(out, `src="https://cdn.test/logo/youku.png"`) {
		t.Fatalf("ImgURL resolver not applied:\n%s", out)
	}
}

func TestRenderVisitURLResolver(t *testing.T) {
	cfg := websiteConfig()
	cfg.Resolvers = &Resolvers{VisitURL: func(w *Website) string {
		if w.ID == 1 {
			return "https://example.com/?from=pb"
		}
		return ""
	}}
	out := render(t, cfg)
	if !strings.Contains(out, `href="https://example.com/?from=pb"`) {
		t.Fatalf("VisitURL resolver not applied:\n%s", out)
	}
}

func TestRenderVisitURLResolverEmptyHidesCTA(t *testing.T) {
	cfg := websiteConfig()
	cfg.Resolvers = &Resolvers{VisitURL: func(*Website) string { return "" }}
	out := render(t, cfg)
	if strings.Contains(out, `class="pb-entity-detail__actions"`) {
		t.Fatalf("empty visit URL must hide the CTA")
	}
}

// ---- escaping ---------------------------------------------------------------

func TestRenderEscapesWebsiteName(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Name = `<script>alert(1)</script>`
	out := render(t, cfg)
	if strings.Contains(out, "<script>alert(1)</script>") {
		t.Fatalf("website name must be escaped, got raw <script>")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("website name must be HTML-escaped")
	}
}

func TestRenderEscapesMeta(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Area = `<img src=x onerror=alert(1)>`
	out := render(t, cfg)
	if strings.Contains(out, `<dd><img src=x onerror=alert(1)></dd>`) {
		t.Fatalf("meta value must be escaped, got raw <img>")
	}
}

func TestRenderEscapesTypeName(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Type = &WebsiteType{TypeName: `<b>分类</b>`}
	out := render(t, cfg)
	if strings.Contains(out, `<a href=""><b>分类</b></a>`) {
		t.Fatalf("type name must be escaped")
	}
	if !strings.Contains(out, `&lt;b&gt;分类&lt;/b&gt;`) {
		t.Fatalf("type name must be HTML-escaped")
	}
}

func TestRenderNeutralizesJavascriptLogo(t *testing.T) {
	cfg := websiteConfig()
	cfg.Website.Logo = `javascript:alert(1)`
	out := render(t, cfg)
	if strings.Contains(out, `src="javascript:`) {
		t.Fatalf("javascript: src must be neutralized")
	}
}

func TestRenderNeutralizesJavascriptHref(t *testing.T) {
	cfg := websiteConfig()
	cfg.WebsiteIndexURL = `javascript:alert(1)`
	out := render(t, cfg)
	if strings.Contains(out, `href="javascript:`) {
		t.Fatalf("javascript: href must be neutralized")
	}
}

// ---- validation / normalize ---------------------------------------------------

func TestValidateAlwaysOK(t *testing.T) {
	for _, p := range []Props{
		{},
		{ShowIntro: boolPtr(true)},
		{ShowIntro: boolPtr(false)},
	} {
		if err := p.Validate(); err != nil {
			t.Fatalf("Validate(%+v) = %v, want nil", p, err)
		}
	}
}

func TestNormalizeDefaults(t *testing.T) {
	p := (Props{}).Normalize()
	if p.ShowIntro == nil || !*p.ShowIntro {
		t.Fatalf("ShowIntro not defaulted to true")
	}
}

func TestNormalizeExplicitFalsePreserved(t *testing.T) {
	p := (Props{ShowIntro: boolPtr(false)}).Normalize()
	if p.ShowIntro == nil || *p.ShowIntro {
		t.Fatalf("explicit false must be preserved")
	}
}

// ---- hygiene -------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := websiteConfig()
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, websiteConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_url_img(", "mac_url_website_index("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
