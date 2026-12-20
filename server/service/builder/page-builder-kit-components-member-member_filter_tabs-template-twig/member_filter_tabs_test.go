package memberfiltertabs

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
	if m.ID != "member_filter_tabs" {
		t.Fatalf("ID = %q, want member_filter_tabs", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_member_filter_tabs" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("Category/Kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (component.json palette)")
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if got := m.Context.PageTypes; len(got) != 1 || got[0] != "member" {
		t.Fatalf("PageTypes = %v, want [member]", got)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 2 {
		t.Fatalf("schema prop count = %d, want 2", len(s))
	}

	preset := s["preset"]
	if preset.Type != "enum" || preset.Trait != "preset" {
		t.Fatalf("preset schema = %+v", preset)
	}
	if preset.Default != "favs" {
		t.Fatalf("preset default = %v, want favs", preset.Default)
	}
	if len(preset.Values) != 2 || preset.Values[0] != "favs" || preset.Values[1] != "plays" {
		t.Fatalf("preset values = %v, want [favs plays]", preset.Values)
	}

	active := s["active_mid"]
	if active.Type != "number" {
		t.Fatalf("active_mid schema = %+v", active)
	}
	if active.Default != 0 {
		t.Fatalf("active_mid default = %v, want 0", active.Default)
	}
	if active.Min == nil || *active.Min != 0 {
		t.Fatalf("active_mid min = %v, want 0", active.Min)
	}
	if active.Max == nil || *active.Max != 99 {
		t.Fatalf("active_mid max = %v, want 99", active.Max)
	}
}

// ---- default render (favs preset) -----------------------------------------

func TestRenderFavsDefault(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `class="member-tabs member-tabs--favs"`) {
		t.Fatalf("favs render missing modifier: %q", out)
	}
	if !strings.Contains(out, `data-component="member_filter_tabs"`) {
		t.Fatalf("favs render missing data-component")
	}
	if !strings.Contains(out, `data-lang-aria-label="str_shaixuan"`) {
		t.Fatalf("favs render missing default data-lang-aria-label")
	}
	if !strings.Contains(out, `aria-label="筛选"`) {
		t.Fatalf("favs render missing default aria-label")
	}
	// five fixed tabs in order
	order := []string{"全部", "视频", "小说", "专题", "漫画"}
	idx := -1
	for _, label := range order {
		i := strings.Index(out, ">"+label+"</a>")
		if i < 0 {
			t.Fatalf("favs render missing tab %q", label)
		}
		if i <= idx {
			t.Fatalf("favs tabs out of order at %q", label)
		}
		idx = i
	}
	if got := strings.Count(out, "member-tabs__link"); got != 5 {
		t.Fatalf("favs tab count = %d, want 5", got)
	}
	// hrefs: mid 0 → no query, others → ?mid=N
	for _, want := range []string{
		`href="/user/favs"`,
		`href="/user/favs?mid=1"`,
		`href="/user/favs?mid=2"`,
		`href="/user/favs?mid=3"`,
		`href="/user/favs?mid=12"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("favs render missing href %q", want)
		}
	}
	// data-lang on all five fixed tabs
	for _, want := range []string{
		`data-lang="string_all"`,
		`data-lang="string_vod"`,
		`data-lang="string_art"`,
		`data-lang="string_topic"`,
		`data-lang="string_manga"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("favs render missing data-lang %q", want)
		}
	}
}

func TestRenderFavsDefaultActiveIsAll(t *testing.T) {
	out := render(t, DefaultConfig())
	// param.mid 0 → the 全部 tab is active
	if !strings.Contains(out, `class="member-tabs__link is-on" aria-current="page" data-lang="string_all"`) {
		t.Fatalf("favs default must mark 全部 active: %q", out)
	}
}

// ---- plays preset ----------------------------------------------------------

func TestRenderPlaysPreset(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Preset = PresetPlays
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-tabs member-tabs--plays"`) {
		t.Fatalf("plays render missing modifier: %q", out)
	}
	// four tabs, no 专题
	if got := strings.Count(out, "member-tabs__link"); got != 4 {
		t.Fatalf("plays tab count = %d, want 4", got)
	}
	if strings.Contains(out, "专题") {
		t.Fatalf("plays render must not include the 专题 tab")
	}
	for _, want := range []string{`href="/user/plays"`, `href="/user/plays?mid=1"`, `href="/user/plays?mid=2"`, `href="/user/plays?mid=12"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("plays render missing href %q", want)
		}
	}
}

// ---- active tab from param.mid --------------------------------------------

func TestRenderActiveFromParamMid(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ParamMid = 2
	out := render(t, cfg)
	// the 小说 (mid 2) tab is active even though active_mid prop is 0
	if !strings.Contains(out, `class="member-tabs__link is-on" aria-current="page" data-lang="string_art"`) {
		t.Fatalf("param.mid=2 must mark the 小说 tab active: %q", out)
	}
	if strings.Contains(out, `class="member-tabs__link is-on" aria-current="page" data-lang="string_all"`) {
		t.Fatalf("param.mid=2 must not mark 全部 active")
	}
}

// ---- custom items override -------------------------------------------------

func TestRenderCustomItemsOverride(t *testing.T) {
	cfg := DefaultConfig() // preset favs
	cfg.Props.Items = []TabItem{
		{Mid: 0, Label: "全部", Lang: "string_all"},
		{Mid: 7, Label: "自定义", Lang: ""},
	}
	out := render(t, cfg)
	// custom items replace the favs fixed list entirely
	if strings.Contains(out, "视频") || strings.Contains(out, "小说") || strings.Contains(out, "漫画") || strings.Contains(out, "专题") {
		t.Fatalf("custom items must override the preset list")
	}
	if got := strings.Count(out, "member-tabs__link"); got != 2 {
		t.Fatalf("custom tab count = %d, want 2", got)
	}
	if !strings.Contains(out, "全部") || !strings.Contains(out, "自定义") {
		t.Fatalf("custom items missing labels")
	}
	// custom items override the list, not the action: the action stays the
	// preset default user/favs (the v11 template only switches _action in the
	// preset branch, then `if _custom|length` overwrites _items only).
	if !strings.Contains(out, `href="/user/favs"`) || !strings.Contains(out, `href="/user/favs?mid=7"`) {
		t.Fatalf("custom items keep the preset action user/favs")
	}
	// data-lang: "全部"+"string_all" matches the default zh → emitted;
	// an empty lang → none
	if !strings.Contains(out, `data-lang="string_all"`) {
		t.Fatalf("custom item with matching lang must carry data-lang")
	}
	if strings.Contains(out, `data-lang=""`) {
		t.Fatalf("custom item with empty lang must not carry data-lang")
	}
}

func TestRenderCustomItemLangMismatchDropsDataLang(t *testing.T) {
	// a custom label that no longer matches the default zh for its key must
	// not carry data-lang (mac_i18n_key gate).
	cfg := DefaultConfig()
	cfg.Props.Items = []TabItem{{Mid: 1, Label: "综合", Lang: "string_all"}}
	out := render(t, cfg)
	if !strings.Contains(out, "综合") {
		t.Fatalf("custom label missing")
	}
	if strings.Contains(out, `data-lang="string_all"`) {
		t.Fatalf("mismatched custom label must not carry data-lang")
	}
}

func TestRenderCustomItemsUseActiveMid(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Preset = "" // custom branch
	cfg.Props.Items = []TabItem{
		{Mid: 0, Label: "全部", Lang: "string_all"},
		{Mid: 7, Label: "自定义", Lang: ""},
	}
	cfg.Props.ActiveMid = intPtr(7)
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-tabs__link is-on" aria-current="page">自定义</a>`) {
		t.Fatalf("custom preset must use active_mid for the active tab: %q", out)
	}
	// the custom (non-favs/plays) branch defaults the action to user/index
	if !strings.Contains(out, `href="/user/index?mid=7"`) {
		t.Fatalf("custom preset must default the action to user/index")
	}
}

// ---- action override -------------------------------------------------------

func TestRenderActionOverride(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Action = "user/custom"
	out := render(t, cfg)
	if !strings.Contains(out, `href="/user/custom"`) {
		t.Fatalf("action override must change the href base")
	}
}

// ---- mod modifier ----------------------------------------------------------

func TestRenderModOverride(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Mod = "compact"
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-tabs member-tabs--compact"`) {
		t.Fatalf("mod override missing modifier: %q", out)
	}
}

// ---- aria label ------------------------------------------------------------

func TestRenderCustomAriaLabelSuppressesHint(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.AriaLabel = strPtr("选择分类")
	out := render(t, cfg)
	if !strings.Contains(out, `aria-label="选择分类"`) {
		t.Fatalf("custom aria-label must render")
	}
	if strings.Contains(out, `data-lang-aria-label="str_shaixuan"`) {
		t.Fatalf("custom aria-label must suppress the default data-lang-aria-label hint")
	}
}

// ---- module label rename ---------------------------------------------------

func TestRenderModuleLabelRename(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Resolvers = &Resolvers{
		ModuleLabel: func(mid int) ModuleLabel {
			if mid == 2 {
				return ModuleLabel{Name: "文学", Lang: ""}
			}
			return DefaultModuleLabel(mid)
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, "文学") {
		t.Fatalf("renamed art module label must render its new name")
	}
	if strings.Contains(out, `data-lang="string_art"`) {
		t.Fatalf("renamed art module must not carry data-lang=string_art")
	}
}

// ---- escaping --------------------------------------------------------------

func TestRenderEscapesLabel(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = []TabItem{{Mid: 1, Label: `<script>alert(1)</script>`, Lang: ""}}
	out := render(t, cfg)
	if strings.Contains(out, "<script>") {
		t.Fatalf("tab label must be escaped, got raw <script>")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("tab label must be HTML-escaped")
	}
}

func TestRenderEscapesModAndAria(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Mod = `x" onmouseover="alert(1)`
	cfg.Props.AriaLabel = strPtr(`y" onmouseover="alert(2)`)
	out := render(t, cfg)
	// the injected double quote must be escaped to &#34; so the attribute
	// breakout `onmouseover="` (with a real quote) never appears.
	if strings.Contains(out, `onmouseover="`) {
		t.Fatalf("mod/aria_label must be attribute-escaped, got: %q", out)
	}
	if !strings.Contains(out, `&#34;`) {
		t.Fatalf("expected quote escaping to &#34;")
	}
}

// ---- validation (negative cases) ------------------------------------------

func TestValidatePreset(t *testing.T) {
	for _, c := range []struct {
		preset string
		ok     bool
	}{
		{"", true},
		{"favs", true},
		{"plays", true},
		{"bogus", false},
	} {
		err := (Props{Preset: c.preset}).Validate()
		if c.ok && err != nil {
			t.Fatalf("preset %q: unexpected error %v", c.preset, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("preset %q: expected error, got nil", c.preset)
		}
	}
}

func TestValidateActiveMid(t *testing.T) {
	cases := []struct {
		mid int
		ok  bool
	}{
		{0, true},
		{99, true},
		{-1, false},
		{100, false},
	}
	for _, c := range cases {
		err := (Props{ActiveMid: intPtr(c.mid)}).Validate()
		if c.ok && err != nil {
			t.Fatalf("active_mid %d: unexpected error %v", c.mid, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("active_mid %d: expected error, got nil", c.mid)
		}
	}
}

// ---- legacy aliases --------------------------------------------------------

func TestRenderLegacyPresetAndAction(t *testing.T) {
	cfg := Config{
		Legacy: Legacy{Preset: PresetPlays, Action: "user/legacy"},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-tabs member-tabs--plays"`) {
		t.Fatalf("legacy preset must be honored: %q", out)
	}
	if !strings.Contains(out, `href="/user/legacy"`) {
		t.Fatalf("legacy action must be honored")
	}
}

func TestRenderLegacyActiveMidChain(t *testing.T) {
	// custom branch: legacy active_mid beats legacy current; current is the
	// fallback when active_mid is unset.
	cfg := Config{
		Props:  Props{Preset: "", Items: []TabItem{{Mid: 3, Label: "X", Lang: ""}, {Mid: 9, Label: "Y", Lang: ""}}},
		Legacy: Legacy{ActiveMid: intPtr(3)},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-tabs__link is-on" aria-current="page">X</a>`) {
		t.Fatalf("legacy active_mid must drive the active tab: %q", out)
	}

	cfg2 := Config{
		Props:  Props{Preset: "", Items: []TabItem{{Mid: 3, Label: "X", Lang: ""}, {Mid: 9, Label: "Y", Lang: ""}}},
		Legacy: Legacy{Current: intPtr(9)},
	}
	out2 := render(t, cfg2)
	if !strings.Contains(out2, `class="member-tabs__link is-on" aria-current="page">Y</a>`) {
		t.Fatalf("legacy current must fall back for the active tab: %q", out2)
	}
}

// ---- empty custom preset ---------------------------------------------------

func TestRenderEmptyPresetNoTabs(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Preset = ""
	out := render(t, cfg)
	if !strings.Contains(out, `data-component="member_filter_tabs"`) {
		t.Fatalf("empty preset must still render the nav wrapper")
	}
	if strings.Contains(out, "member-tabs__link") {
		t.Fatalf("empty preset with no items must render zero tabs")
	}
	if strings.Contains(out, "member-tabs--") {
		t.Fatalf("empty preset must not carry a modifier")
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_module_label(", "mac_i18n_key("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
