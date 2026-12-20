package section

import (
	"bytes"
	"io"
	"strconv"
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

// testResolvers returns deterministic resolvers for the URL-shaping tests.
func testResolvers() *Resolvers {
	return &Resolvers{
		MoreURL: func(child Block) string {
			switch blockComponent(child) {
			case "vod_list", "content_feed", "rank_list":
				return "/vod/index"
			}
			return ""
		},
		URL: func(route string, p URLParams) string {
			q := "by=" + p.By + "&order=" + p.Order
			if p.Page != 0 {
				q += "&page=1"
			}
			return "/" + route + "?" + q
		},
		TypeURL: func(t TypeInfo, p URLParams, route string) string {
			return "/type/" + strconv.Itoa(t.TypeID) + "?by=" + p.By + "&order=" + p.Order
		},
		TopTypes: func(mid, limit int) []TypeInfo {
			if mid == 2 {
				return []TypeInfo{{TypeID: 21, TypeMid: 2}}
			}
			return nil
		},
		LengthSort: func(typeID int) string {
			if typeID == 1 {
				return "episodes"
			}
			return "duration"
		},
		LangDefault: func(key string) string {
			if key == "string_type_content" {
				return "分类内容"
			}
			return ""
		},
		I18nKey: func(text, key string) string {
			known := map[string]bool{
				"string_sort_hits_week":  true,
				"string_sort_hits_month": true,
				"string_sort_hits":       true,
				"string_sort_episodes":   true,
				"string_sort_duration":   true,
				"string_type_content":    true,
			}
			if known[key] {
				return key
			}
			return ""
		},
		RenderChild: func(w io.Writer, child Block, path string) error {
			return nil
		},
	}
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "section" {
		t.Fatalf("ID = %q, want section", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_section" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "layout" || m.Kind != "section" {
		t.Fatalf("Category/Kind = %q/%q, want layout/section", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (component.json palette)")
	}
	if m.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", m.StyleMode)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if slots, ok := m.Slots["body"]; !ok || len(slots) != 0 {
		t.Fatalf("Slots = %v, want body:[]", m.Slots)
	}
	if got := m.Context.PageTypes; len(got) != 8 || got[0] != "home" || got[7] != "special" {
		t.Fatalf("PageTypes = %v, want 8 entries starting home ending special", got)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 9 {
		t.Fatalf("schema prop count = %d, want 9", len(s))
	}

	title := s["title"]
	if title.Type != "string" || title.Trait != "title" {
		t.Fatalf("title schema = %+v", title)
	}

	tm := s["title_mode"]
	if tm.Type != "enum" || tm.Trait != "title_mode" || tm.Default != "custom" {
		t.Fatalf("title_mode schema = %+v", tm)
	}
	if len(tm.Values) != 2 || tm.Values[0] != "custom" || tm.Values[1] != "type_name" {
		t.Fatalf("title_mode values = %v", tm.Values)
	}

	icon := s["icon"]
	if icon.Type != "enum" || icon.Default != "" || len(icon.Values) != 7 {
		t.Fatalf("icon schema = %+v", icon)
	}
	if icon.Values[0] != "" || icon.Values[1] != "fire" || icon.Values[6] != "broadcast" {
		t.Fatalf("icon values = %v", icon.Values)
	}

	variant := s["variant"]
	if variant.Type != "enum" || variant.Default != "plain" || len(variant.Values) != 2 {
		t.Fatalf("variant schema = %+v", variant)
	}

	if s["show_more"].Type != "boolean" || s["show_more"].Default != true {
		t.Fatalf("show_more schema = %+v, want boolean default true", s["show_more"])
	}

	hs := s["head_sort"]
	if hs.Type != "enum" || hs.Trait != "section_head_sort" || len(hs.Values) != 4 {
		t.Fatalf("head_sort schema = %+v", hs)
	}
	if hs.Values[0] != "" || hs.Values[1] != "vod_show" {
		t.Fatalf("head_sort values = %v", hs.Values)
	}

	sr := s["sort_route"]
	if sr.Type != "enum" || sr.Trait != "section_sort_route" || sr.Default != "show" {
		t.Fatalf("sort_route schema = %+v", sr)
	}

	// sort_aria is runtime-only and must not leak into the designer schema.
	if _, ok := s["sort_aria"]; ok {
		t.Fatalf("schema must not declare sort_aria (runtime-injected prop)")
	}
}

// ---- default render --------------------------------------------------------

func TestRenderDefaultEmptySection(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `<section class="bili-sec">`) {
		t.Fatalf("default render missing the plain section wrapper: %q", out)
	}
	if !strings.Contains(out, `<div class="bili-sec__body">`) {
		t.Fatalf("default render missing the body wrapper: %q", out)
	}
	// no title, no icon -> no head and no aria-labelledby.
	if strings.Contains(out, "bili-sec__head") {
		t.Fatalf("default render must not render a head (no title/icon): %q", out)
	}
	if strings.Contains(out, "aria-labelledby") {
		t.Fatalf("default render must not carry aria-labelledby (no head)")
	}
}

func TestRenderTitleHead(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门推荐"
	out := render(t, cfg)
	for _, want := range []string{
		`<section class="bili-sec" aria-labelledby="pb-热门推荐">`,
		`<h2 class="bili-sec__head" id="pb-热门推荐">`,
		`<span class="bili-sec__title">热门推荐</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("title render missing %q in %q", want, out)
		}
	}
}

func TestRenderTitleSecIDNormalization(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "Hot Picks"
	out := render(t, cfg)
	if !strings.Contains(out, `id="pb-hot-picks"`) {
		t.Fatalf("sec_id must lowercase and space->dash: %q", out)
	}
	if !strings.Contains(out, `aria-labelledby="pb-hot-picks"`) {
		t.Fatalf("aria-labelledby must reference the normalized id: %q", out)
	}
}

func TestRenderTitleKeyFallsBackToSec(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.TitleKey = "some_key"
	out := render(t, cfg)
	// title is empty, title_key set -> sec_id = pb-some_key, no head (title empty, no icon).
	if strings.Contains(out, "bili-sec__head") {
		t.Fatalf("empty title + title_key must not render a head")
	}
}

func TestRenderVariantCard(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Variant = VariantCard
	out := render(t, cfg)
	if !strings.Contains(out, `<section class="bili-sec bili-sec--card">`) {
		t.Fatalf("card variant missing modifier: %q", out)
	}
}

func TestRenderUnknownVariantFallsBackToPlain(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Variant = "not_a_variant"
	out := render(t, cfg)
	if strings.Contains(out, "bili-sec--not_a_variant") || strings.Contains(out, "bili-sec--card") {
		t.Fatalf("unknown variant must fall back to plain: %q", out)
	}
	if !strings.Contains(out, `<section class="bili-sec">`) {
		t.Fatalf("unknown variant must render plain section: %q", out)
	}
}

// ---- icon ------------------------------------------------------------------

func TestRenderIconFire(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Icon = IconFire
	cfg.Context.PathTpl = "/tpl/"
	out := render(t, cfg)
	for _, want := range []string{
		`class="bili-sec__ico bili-sec__ico--hot"`,
		`class="ts-icon ts-icon--img ts-icon--star bili-sec__ico-svg"`,
		`src="/tpl/page-builder-components/section/icons/star.svg"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("icon=fire render missing %q in %q", want, out)
		}
	}
}

func TestRenderIconMappings(t *testing.T) {
	cases := map[string]struct{ name, mod string }{
		IconFire:       {"star", "hot"},
		IconBook:       {"channel-manga", "art"},
		IconCollection: {"channel-topic", "c2"},
		IconBarChart:   {"channel-rank", "hot"},
		IconNewspaper:  {"channel-gbook", "art"},
		IconBroadcast:  {"channel-live", "hot"},
	}
	for icon, want := range cases {
		cfg := DefaultConfig()
		cfg.Props.Icon = icon
		out := render(t, cfg)
		if !strings.Contains(out, `bili-sec__ico--`+want.mod) {
			t.Fatalf("icon=%q must use modifier %q: %q", icon, want.mod, out)
		}
		if !strings.Contains(out, `ts-icon--`+want.name) {
			t.Fatalf("icon=%q must use name %q: %q", icon, want.name, out)
		}
	}
}

func TestRenderIconOnlyNoTitle(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Icon = IconFire
	out := render(t, cfg)
	if !strings.Contains(out, "bili-sec__head") {
		t.Fatalf("icon-only must render a head (no title but icon set)")
	}
	if !strings.Contains(out, "aria-labelledby") {
		t.Fatalf("icon-only must carry aria-labelledby")
	}
	// the title span is always emitted by sec_head.twig (empty when no title).
	if !strings.Contains(out, `<span class="bili-sec__title"></span>`) {
		t.Fatalf("icon-only must render an empty title span: %q", out)
	}
}

// ---- title_mode ------------------------------------------------------------

func TestRenderTitleModeTypeName(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.TitleMode = TitleModeTypeName
	cfg.Context.TypeName = "电影"
	out := render(t, cfg)
	if !strings.Contains(out, `<span class="bili-sec__title">电影</span>`) {
		t.Fatalf("type_name title missing obj.type_name: %q", out)
	}
	if !strings.Contains(out, `id="pb-type"`) {
		t.Fatalf("type_name sec_id must be pb-type: %q", out)
	}
}

func TestRenderTitleModeTypeNameEmptyFallsBackToLiteral(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.TitleMode = TitleModeTypeName
	out := render(t, cfg)
	if !strings.Contains(out, `<span class="bili-sec__title">分类内容</span>`) {
		t.Fatalf("empty type_name must fall back to 分类内容: %q", out)
	}
	if !strings.Contains(out, `id="pb-type"`) {
		t.Fatalf("empty type_name sec_id must be pb-type: %q", out)
	}
}

func TestRenderTitleModeTypeNamePrefersCustomTitleOverTypeName(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.TitleMode = TitleModeTypeName
	cfg.Props.Title = "自定义"
	cfg.Context.TypeName = "电影"
	out := render(t, cfg)
	// type_name present, so it wins over the custom title.
	if !strings.Contains(out, `<span class="bili-sec__title">电影</span>`) {
		t.Fatalf("type_name present must win over custom title: %q", out)
	}
}

// ---- more link -------------------------------------------------------------

func TestRenderMoreLinkFromBodyChild(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Body = []Block{{"component": "vod_list", "props": map[string]any{}}}
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	if !strings.Contains(out, `<a class="more" href="/vod/index">`) {
		t.Fatalf("body-derived more link missing: %q", out)
	}
	if !strings.Contains(out, `<span data-lang="string_more">更多</span>`) {
		t.Fatalf("more link label missing: %q", out)
	}
}

func TestRenderMoreLinkFromMoreURLProp(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.MoreURL = "topic/index"
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	if !strings.Contains(out, `<a class="more" href="/topic/index?by=&amp;order=">`) {
		t.Fatalf("props.more_url more link missing/incorrect: %q", out)
	}
}

func TestRenderMoreLinkArtShowSpecialCase(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "小说"
	cfg.Props.MoreURL = "art/show"
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	// top types resolved -> mac_url_type(first, {by:time}, show)
	if !strings.Contains(out, `href="/type/21?by=time&amp;order="`) {
		t.Fatalf("art/show more link must use mac_top_types first: %q", out)
	}
}

func TestRenderNoMoreLinkWithoutTitle(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.MoreURL = "vod/index"
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	// head requires title or icon; here neither -> no more link.
	if strings.Contains(out, `class="more"`) {
		t.Fatalf("more link must not render without a title: %q", out)
	}
}

func TestRenderShowMoreFalseHidesMoreLink(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.MoreURL = "vod/index"
	cfg.Props.ShowMore = boolPtr(false)
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	if strings.Contains(out, `class="more"`) {
		t.Fatalf("show_more=false must hide the more link: %q", out)
	}
}

// ---- sort links ------------------------------------------------------------

func TestRenderSortLinksVodShow(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.HeadSort = HeadSortVodShow
	cfg.Props.SortRoute = SortRouteShow
	cfg.Context.TypeID = 7
	cfg.Context.TypeMid = 1
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)

	if !strings.Contains(out, `bili-sec__head--sort`) {
		t.Fatalf("sort head must carry --sort modifier: %q", out)
	}
	if !strings.Contains(out, `<nav class="bili-sec__sort" aria-label="排序" data-lang-aria-label="string_px">`) {
		t.Fatalf("sort nav missing: %q", out)
	}
	for _, label := range []string{"周热度", "月热度", "总热度", "时长排序"} {
		if !strings.Contains(out, label) {
			t.Fatalf("vod_show sort nav missing %q: %q", label, out)
		}
	}
	if got := strings.Count(out, `class="bili-sec__sort-link`); got != 4 {
		t.Fatalf("vod_show sort link count = %d, want 4 (hits_week/hits_month/hits/duration)", got)
	}
	// duration appended because LengthSort returns "duration" for typeID 7.
	if !strings.Contains(out, `data-lang="string_sort_duration"`) {
		t.Fatalf("duration option data-lang missing: %q", out)
	}
}

func TestRenderSortLinksVodIndexExcludesHits(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.HeadSort = HeadSortVodIndex
	cfg.Props.SortRoute = SortRouteIndex
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	if strings.Contains(out, "总热度") {
		t.Fatalf("vod_index sort must not include hits: %q", out)
	}
	if got := strings.Count(out, `class="bili-sec__sort-link`); got != 3 {
		t.Fatalf("vod_index sort link count = %d, want 3 (hits_week/hits_month/duration)", got)
	}
	// sort_route=index uses mac_url('vod/index', ...)
	if !strings.Contains(out, `href="/vod/index?by=hits_week&amp;order=desc&amp;page=1"`) {
		t.Fatalf("index route href missing: %q", out)
	}
}

func TestRenderSortActiveStateAndOrderToggle(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.HeadSort = HeadSortVodShow
	cfg.Props.SortRoute = SortRouteShow
	cfg.Context.TypeID = 1
	cfg.Context.Param = Param{By: "hits_week", Order: "desc"}
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)

	if !strings.Contains(out, `class="bili-sec__sort-link is-on is-desc"`) {
		t.Fatalf("active desc link class missing: %q", out)
	}
	if !strings.Contains(out, `data-order="desc"`) {
		t.Fatalf("active link data-order missing: %q", out)
	}
	// the active option toggles to asc.
	if !strings.Contains(out, `href="/type/1?by=hits_week&amp;order=asc"`) {
		t.Fatalf("active link must toggle to asc: %q", out)
	}
	// a non-active option stays desc.
	if !strings.Contains(out, `href="/type/1?by=hits_month&amp;order=desc"`) {
		t.Fatalf("non-active link must stay desc: %q", out)
	}
}

func TestRenderSortOrderDefaultsToDesc(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.HeadSort = HeadSortVodShow
	cfg.Context.Param = Param{By: "hits_month", Order: "bogus"}
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	if !strings.Contains(out, `class="bili-sec__sort-link is-on is-desc"`) {
		t.Fatalf("bogus order must default to desc: %q", out)
	}
}

func TestRenderSortEpisodesOption(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.HeadSort = HeadSortVodShow
	cfg.Context.TypeID = 1 // LengthSort returns "episodes" for typeID 1
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	if !strings.Contains(out, "集数排序") {
		t.Fatalf("episodes option missing: %q", out)
	}
	if strings.Contains(out, "时长排序") {
		t.Fatalf("episodes must replace duration: %q", out)
	}
}

func TestRenderSortLengthHideSuppressesOption(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.HeadSort = HeadSortVodShow
	r := testResolvers()
	r.LengthSort = func(typeID int) string { return "hide" }
	cfg.Resolvers = r
	out := render(t, cfg)
	if strings.Contains(out, "集数排序") || strings.Contains(out, "时长排序") {
		t.Fatalf("length_sort=hide must suppress the length option: %q", out)
	}
	if got := strings.Count(out, `class="bili-sec__sort-link`); got != 3 {
		t.Fatalf("hide length sort link count = %d, want 3", got)
	}
}

func TestRenderNoSortLinksWithoutHeadSort(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	if strings.Contains(out, "bili-sec__sort") {
		t.Fatalf("no head_sort must not render sort nav: %q", out)
	}
}

func TestRenderSortInlineIconsPresent(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.HeadSort = HeadSortVodShow
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	for _, want := range []string{
		"ts-icon--sort-hits-week",
		"ts-icon--sort-hits-month",
		"ts-icon--sort-hits",
		"ts-icon--sort-duration",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("sort render missing icon class %q", want)
		}
	}
	if !strings.Contains(out, `<path d="M13 2L4.5 13.5H11L10 22l8.5-11.5H13L13 2z"/>`) {
		t.Fatalf("sort render missing inline sort-hits svg body")
	}
}

// ---- child body rendering --------------------------------------------------

func TestRenderChildren(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Body = []Block{
		{"component": "vod_list", "props": map[string]any{"num": 12}},
		{"component": "topic_list", "props": map[string]any{}},
	}
	var rendered []string
	cfg.Resolvers = testResolvers()
	cfg.Resolvers.RenderChild = func(w io.Writer, child Block, path string) error {
		rendered = append(rendered, blockComponent(child)+"@"+path)
		_, _ = io.WriteString(w, `<div class="child">`+blockComponent(child)+`</div>`)
		return nil
	}
	out := render(t, cfg)
	if !strings.Contains(out, `<div class="child">vod_list</div>`) {
		t.Fatalf("child 1 not rendered: %q", out)
	}
	if !strings.Contains(out, `<div class="child">topic_list</div>`) {
		t.Fatalf("child 2 not rendered: %q", out)
	}
	if len(rendered) != 2 {
		t.Fatalf("renderer called %d times, want 2", len(rendered))
	}
	if rendered[0] != "vod_list@/body/0" || rendered[1] != "topic_list@/body/1" {
		t.Fatalf("child paths = %v, want /body/0 and /body/1", rendered)
	}
}

func TestRenderNoChildrenWithoutRenderer(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Body = []Block{{"component": "vod_list"}}
	out := render(t, cfg)
	// nil renderer -> empty body (shared renderer unavailable), no child output.
	if !strings.Contains(out, `<div class="bili-sec__body">`) {
		t.Fatalf("nil renderer must render a body wrapper: %q", out)
	}
	if strings.Contains(out, `class="child"`) {
		t.Fatalf("nil renderer must not render child blocks: %q", out)
	}
}

// ---- escaping --------------------------------------------------------------

func TestRenderEscapesTitle(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = `<script>alert(1)</script>`
	out := render(t, cfg)
	if strings.Contains(out, "<script>alert(1)</script>") {
		t.Fatalf("title must be escaped, got raw <script>: %q", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("title must be HTML-escaped: %q", out)
	}
}

// ---- validation ------------------------------------------------------------

func TestValidateEnums(t *testing.T) {
	valid := Props{
		TitleMode: TitleModeCustom,
		Icon:      IconFire,
		Variant:   VariantPlain,
		HeadSort:  HeadSortVodShow,
		SortRoute: SortRouteShow,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid props rejected: %v", err)
	}
	// empty values are valid (unset -> default chain at render).
	if err := (Props{}).Validate(); err != nil {
		t.Fatalf("zero props must be valid: %v", err)
	}

	bad := []Props{
		{TitleMode: "bogus"},
		{Icon: "bogus"},
		{Variant: "bogus"},
		{HeadSort: "bogus"},
		{SortRoute: "bogus"},
	}
	for i, p := range bad {
		if err := p.Validate(); err == nil {
			t.Fatalf("bad props #%d (%+v) must fail validation", i, p)
		}
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门推荐"
	cfg.Props.Icon = IconFire
	cfg.Resolvers = testResolvers()
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "热门"
	cfg.Props.HeadSort = HeadSortVodShow
	cfg.Resolvers = testResolvers()
	out := render(t, cfg)
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_type("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
