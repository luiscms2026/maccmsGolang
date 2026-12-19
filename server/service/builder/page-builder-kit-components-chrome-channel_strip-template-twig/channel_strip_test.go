package channelstrip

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

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "channel_strip" {
		t.Fatalf("ID = %q, want channel_strip", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_channel_strip" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "chrome" || m.Kind != "chrome" {
		t.Fatalf("Category/Kind = %q/%q, want chrome/chrome", m.Category, m.Kind)
	}
	if !m.Palette {
		t.Fatalf("Palette = false, want true (component.json palette)")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if got := m.Context.PageTypes; len(got) != 3 || got[0] != "home" || got[1] != "list" || got[2] != "detail" {
		t.Fatalf("PageTypes = %v, want [home list detail]", got)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 7 {
		t.Fatalf("schema prop count = %d, want 7", len(s))
	}
	if s["compact"].Type != "boolean" || s["compact"].Trait != "channel_compact" {
		t.Fatalf("compact schema = %+v", s["compact"])
	}
	if s["compact"].Default != false {
		t.Fatalf("compact default = %v, want false", s["compact"].Default)
	}

	chip := s["chip_limit"]
	if chip.Type != "number" || chip.Trait != "channel_chips" {
		t.Fatalf("chip_limit schema = %+v", chip)
	}
	if chip.Default != 11 {
		t.Fatalf("chip_limit default = %v, want 11", chip.Default)
	}
	if chip.Min == nil || *chip.Min != 3 {
		t.Fatalf("chip_limit min = %v, want 3", chip.Min)
	}
	if chip.Max == nil || *chip.Max != 20 {
		t.Fatalf("chip_limit max = %v, want 20", chip.Max)
	}

	for _, key := range []string{"show_icons", "show_more", "show_gbook", "show_map"} {
		if s[key].Type != "boolean" || s[key].Default != true {
			t.Fatalf("%s schema = %+v, want boolean default true", key, s[key])
		}
	}
	if s["show_live"].Type != "boolean" || s["show_live"].Default != false {
		t.Fatalf("show_live schema = %+v, want boolean default false", s["show_live"])
	}

	// type_ids is runtime-injected and must not leak into the designer schema.
	if _, ok := s["type_ids"]; ok {
		t.Fatalf("schema must not declare type_ids (runtime-injected prop)")
	}
}

// ---- default render --------------------------------------------------------

func TestRenderDefaultStructure(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, want := range []string{
		`<nav class="bili-channel" aria-label="频道"`,
		`data-lang-aria-label="string_type_channel"`,
		`data-channel-nav`,
		`class="bili-channel__desk"`,
		`class="bili-channel__mob"`,
		`class="bili-channel__icons"`,
		`class="bili-channel__more"`,
		`class="bili-channel__panel-more"`,
		`aria-controls="channel-panel-home"`,
		`id="channel-panel-home"`,
		`data-lang="string_home_today_new"`,
		`data-lang="string_rank"`,
		`data-lang="string_topic"`,
		`data-lang="string_gbook"`,
		`data-lang="string_map"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("default render missing %q", want)
		}
	}
	// compact is off by default
	if strings.Contains(out, "bili-channel--compact") {
		t.Fatalf("default render must not carry the compact modifier")
	}
	// show_live is off by default, so the 直播 more link must be absent
	if strings.Contains(out, `data-lang="string_live"`) {
		t.Fatalf("default render must not render the live more link (show_live default false)")
	}
}

func TestRenderNoChipsWhenNoData(t *testing.T) {
	out := render(t, DefaultConfig())
	// With no type_ids and no top types, the chip rows must be empty (no
	// bili-channel__chip anchors, no panel chips).
	if strings.Contains(out, `<a class="bili-channel__chip`) {
		t.Fatalf("no-data render must not emit desktop chips")
	}
	if strings.Contains(out, `<a class="bili-channel__panel-chip`) {
		t.Fatalf("no-data render must not emit panel chips")
	}
}

// ---- props behavior --------------------------------------------------------

func TestRenderCompact(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Compact = true
	out := render(t, cfg)
	if !strings.Contains(out, `class="bili-channel bili-channel--compact"`) {
		t.Fatalf("compact render missing modifier: %q", out)
	}
	if !strings.Contains(out, `aria-controls="channel-panel-compact"`) || !strings.Contains(out, `id="channel-panel-compact"`) {
		t.Fatalf("compact render must use channel-panel-compact")
	}
}

func TestRenderTopTypesFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.TopTypes = []TypeRow{
		{TypeID: 1, TypeName: "电影", URL: "/type/1"},
		{TypeID: 2, TypeName: "电视剧", URL: "/type/2"},
		{TypeID: 3, TypeName: "动漫", URL: "/type/3"},
	}
	out := render(t, cfg)
	for _, want := range []string{"电影", "电视剧", "动漫"} {
		if !strings.Contains(out, want) {
			t.Fatalf("top-types render missing chip %q", want)
		}
	}
	if got := strings.Count(out, `<a class="bili-channel__chip`); got != 3 {
		t.Fatalf("desktop chip count = %d, want 3", got)
	}
	if got := strings.Count(out, `<a class="bili-channel__panel-chip`); got != 3 {
		t.Fatalf("panel chip count = %d, want 3", got)
	}
}

func TestRenderTypeIDsHonored(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.TypeIDs = []int{5, 7}
	cfg.Types = []TypeRow{
		{TypeID: 5, TypeName: "电影", TypePID: 0, URL: "/type/5"},
		{TypeID: 7, TypeName: "综艺", TypePID: 0, URL: "/type/7"},
	}
	// also provide top types that must NOT be used when type_ids is set
	cfg.TopTypes = []TypeRow{{TypeID: 1, TypeName: "不该出现", URL: "/type/1"}}
	out := render(t, cfg)
	if strings.Contains(out, "不该出现") {
		t.Fatalf("type_ids render must not fall back to top types")
	}
	for _, want := range []string{"电影", "综艺"} {
		if !strings.Contains(out, want) {
			t.Fatalf("type_ids render missing chip %q", want)
		}
	}
	if got := strings.Count(out, `<a class="bili-channel__chip`); got != 2 {
		t.Fatalf("desktop chip count = %d, want 2", got)
	}
}

func TestRenderTypeIDsOrderPreserved(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.TypeIDs = []int{9, 4}
	cfg.Types = []TypeRow{
		{TypeID: 4, TypeName: "B", URL: "/type/4"},
		{TypeID: 9, TypeName: "A", URL: "/type/9"},
	}
	out := render(t, cfg)
	ia := strings.Index(out, `href="/type/9"`)
	ib := strings.Index(out, `href="/type/4"`)
	if ia < 0 || ib < 0 || ia > ib {
		t.Fatalf("chips must follow type_ids order [9,4], got A@%d B@%d", ia, ib)
	}
}

func TestRenderChipLimit(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.ChipLimit = 3
	cfg.Props.TypeIDs = []int{1, 2, 3, 4, 5}
	cfg.Types = []TypeRow{
		{TypeID: 1, TypeName: "一", URL: "/t/1"},
		{TypeID: 2, TypeName: "二", URL: "/t/2"},
		{TypeID: 3, TypeName: "三", URL: "/t/3"},
		{TypeID: 4, TypeName: "四", URL: "/t/4"},
		{TypeID: 5, TypeName: "五", URL: "/t/5"},
	}
	out := render(t, cfg)
	if got := strings.Count(out, `<a class="bili-channel__chip`); got != 3 {
		t.Fatalf("chip_limit=3 desktop chip count = %d, want 3", got)
	}
	if strings.Contains(out, "四") || strings.Contains(out, "五") {
		t.Fatalf("chip_limit must slice the chip list to 3")
	}
}

func TestRenderShowIconsFalse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.ShowIcons = boolPtr(false)
	out := render(t, cfg)
	if strings.Contains(out, `class="bili-channel__icons"`) {
		t.Fatalf("show_icons=false must hide the desktop icon row")
	}
	// the 首页/排行榜 mobile tabs remain; the icon tabs are hidden.
	if !strings.Contains(out, `data-lang="string_home"`) {
		t.Fatalf("mobile home tab must remain when show_icons=false")
	}
}

func TestRenderShowIconsTrueIsDefault(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `class="bili-channel__icons"`) {
		t.Fatalf("show_icons unset must default to true")
	}
}

func TestRenderShowMoreFalse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.ShowMore = boolPtr(false)
	out := render(t, cfg)
	if strings.Contains(out, `class="bili-channel__more"`) || strings.Contains(out, `class="bili-channel__panel-more"`) {
		t.Fatalf("show_more=false must hide the more links row and panel more")
	}
}

func TestRenderShowLiveTrue(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.ShowLive = boolPtr(true)
	out := render(t, cfg)
	if !strings.Contains(out, `data-lang="string_live"`) {
		t.Fatalf("show_live=true must render the 直播 more link")
	}
}

func TestRenderShowGbookFalse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.ShowGbook = boolPtr(false)
	out := render(t, cfg)
	if strings.Contains(out, `data-lang="string_gbook"`) {
		t.Fatalf("show_gbook=false must hide the 留言 more link")
	}
}

func TestRenderShowMapFalse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.ShowMap = boolPtr(false)
	out := render(t, cfg)
	if strings.Contains(out, `data-lang="string_map"`) {
		t.Fatalf("show_map=false must hide the 地图 more link")
	}
}

// ---- navbar fallback (issue #1684 semantics) --------------------------------

func TestRenderNavbarSecondLevelOnly(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ThemeDesign.NavbarTypeIDs = []int{10, 11, 12}
	cfg.Types = []TypeRow{
		{TypeID: 10, TypeName: "视频", TypePID: 0, URL: "/t/10"},
		{TypeID: 11, TypeName: "电影", TypePID: 0, URL: "/t/11"},
		{TypeID: 12, TypeName: "动作片", TypePID: 10, URL: "/t/12"},
	}
	out := render(t, cfg)
	// only second-level categories occupy chips (top-level lives in the top nav)
	if strings.Contains(out, `href="/t/10"`) || strings.Contains(out, `href="/t/11"`) {
		t.Fatalf("navbar fallback must drop top-level categories (type_pid 0)")
	}
	if !strings.Contains(out, "动作片") {
		t.Fatalf("navbar fallback must keep the second-level category")
	}
	if got := strings.Count(out, `<a class="bili-channel__chip`); got != 1 {
		t.Fatalf("desktop chip count = %d, want 1", got)
	}
}

func TestRenderNavbarTopLevelOnlyFallsBackToTopTypes(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ThemeDesign.NavbarTypeIDs = []int{10, 11}
	cfg.Types = []TypeRow{
		{TypeID: 10, TypeName: "视频", TypePID: 0, URL: "/t/10"},
		{TypeID: 11, TypeName: "电影", TypePID: 0, URL: "/t/11"},
	}
	cfg.TopTypes = []TypeRow{{TypeID: 1, TypeName: "电影", URL: "/type/1"}}
	out := render(t, cfg)
	// the navbar only selected top-level categories: fall back to top types
	// instead of rendering an empty strip.
	if !strings.Contains(out, `href="/type/1"`) {
		t.Fatalf("navbar top-level-only must fall back to mac_top_types")
	}
	if strings.Contains(out, `href="/t/10"`) {
		t.Fatalf("fallback must not render the dropped navbar ids")
	}
}

func TestRenderEmptyTypeIDsNoFallbackWhenExplicit(t *testing.T) {
	// props.type_ids explicitly set (non-empty) but all ids unresolved: the
	// template does NOT fall back to top types (only the navbar branch does).
	cfg := DefaultConfig()
	cfg.Props.TypeIDs = []int{99}
	cfg.Types = nil
	cfg.TopTypes = []TypeRow{{TypeID: 1, TypeName: "电影", URL: "/type/1"}}
	out := render(t, cfg)
	if strings.Contains(out, `href="/type/1"`) {
		t.Fatalf("explicit unresolved type_ids must not fall back to top types")
	}
	if got := strings.Count(out, `<a class="bili-channel__chip`); got != 0 {
		t.Fatalf("explicit unresolved type_ids must render zero chips, got %d", got)
	}
}

// ---- current-highlight & escaping ------------------------------------------

func TestRenderChipCurrentHighlight(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.TypeIDs = []int{5, 7}
	cfg.Types = []TypeRow{
		{TypeID: 5, TypeName: "电影", URL: "/type/5"},
		{TypeID: 7, TypeName: "综艺", URL: "/type/7"},
	}
	cfg.Context.TypeID = 7
	out := render(t, cfg)
	if !strings.Contains(out, `<a class="bili-channel__chip on" href="/type/7"`) {
		t.Fatalf("current type 7 chip must be highlighted")
	}
	if strings.Contains(out, `<a class="bili-channel__chip on" href="/type/5"`) {
		t.Fatalf("non-current type 5 chip must not be highlighted")
	}
	// mobile tab carries aria-current="page"
	if !strings.Contains(out, `<a class="bili-channel__tab on" href="/type/7" role="tab" aria-current="page"`) {
		t.Fatalf("current mobile tab must carry aria-current=page")
	}
}

func TestRenderIconHighlightByAid(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Context.Aid = 25 // art range 20..29
	out := render(t, cfg)
	if !strings.Contains(out, `<a class="bili-channel__ico on" href="/art"`) {
		t.Fatalf("aid=25 must highlight the art icon")
	}
}

func TestRenderModuleLabelRename(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ModuleLabels.Art = ModuleLabel{Name: "文学", Lang: ""}
	out := render(t, cfg)
	if !strings.Contains(out, "文学") {
		t.Fatalf("renamed art module label must render its new name")
	}
	// a renamed module drops its data-lang key (no load-time flash)
	if strings.Contains(out, `data-lang="string_art"`) {
		t.Fatalf("renamed art module must not carry data-lang=string_art")
	}
}

func TestRenderEscapesChipName(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.TypeIDs = []int{1}
	cfg.Types = []TypeRow{{TypeID: 1, TypeName: `<script>alert(1)</script>`, URL: "/type/1"}}
	out := render(t, cfg)
	if strings.Contains(out, "<script>") {
		t.Fatalf("chip name must be escaped, got raw <script>")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("chip name must be HTML-escaped")
	}
}

func TestRenderEscapesURL(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.TypeIDs = []int{1}
	cfg.Types = []TypeRow{{TypeID: 1, TypeName: "电影", URL: `javascript:alert(1)`}}
	out := render(t, cfg)
	// html/template neutralizes javascript: URLs in href attributes.
	if strings.Contains(out, `href="javascript:`) {
		t.Fatalf("javascript: href must be neutralized")
	}
}

// ---- validation ------------------------------------------------------------

func TestValidateChipLimit(t *testing.T) {
	cases := []struct {
		limit int
		ok    bool
	}{
		{0, true},
		{3, true},
		{11, true},
		{20, true},
		{2, false},
		{21, false},
		{-1, false},
	}
	for _, c := range cases {
		err := (Props{ChipLimit: c.limit}).Validate()
		if c.ok && err != nil {
			t.Fatalf("chip_limit %d: unexpected error %v", c.limit, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("chip_limit %d: expected error, got nil", c.limit)
		}
	}
}

func TestValidateTypeIDs(t *testing.T) {
	if err := (Props{TypeIDs: []int{0}}).Validate(); err == nil {
		t.Fatalf("type_ids [0] must fail validation")
	}
	if err := (Props{TypeIDs: []int{-3}}).Validate(); err == nil {
		t.Fatalf("type_ids [-3] must fail validation")
	}
	if err := (Props{TypeIDs: []int{5, 7}}).Validate(); err != nil {
		t.Fatalf("type_ids [5,7]: unexpected error %v", err)
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	cfg.TopTypes = []TypeRow{{TypeID: 1, TypeName: "电影", URL: "/type/1"}}
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_type("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}

func TestRenderInlineIconsPresent(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, want := range []string{
		"ts-icon--chevron-down",
		"ts-icon--channel-gbook",
		"ts-icon--channel-map",
		"ts-icon--channel-hot",
		"ts-icon--channel-rank",
		"ts-icon--channel-manga",
		"ts-icon--channel-art",
		"ts-icon--channel-topic",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing icon class %q", want)
		}
	}
	// inline svg fragments are embedded verbatim
	for _, want := range []string{`<path d="M6 9l6 6 6-6"/>`, `viewBox="0 0 24 24"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing inline svg %q", want)
		}
	}
}
