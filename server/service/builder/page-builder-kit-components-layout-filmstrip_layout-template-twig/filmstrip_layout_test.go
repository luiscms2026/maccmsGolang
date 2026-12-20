package filmstiplayout

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// helpers ---------------------------------------------------------------------

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

type capture struct {
	kind  ChildKind
	child Child
}

// stubChild returns a ChildRenderer that records the (kind, child) it receives
// and writes a marker element whose data-kind is the child kind and whose text
// is the child's (already inherited) props.type value.
func stubChild(captures *[]capture) ChildRenderer {
	return func(w io.Writer, kind ChildKind, c Child) error {
		if captures != nil {
			*captures = append(*captures, capture{kind: kind, child: c})
		}
		_, err := fmt.Fprintf(w, `<div class="stub" data-kind="%s">%v</div>`, kind, c.Props["type"])
		return err
	}
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "filmstrip_layout" {
		t.Fatalf("ID = %q, want filmstrip_layout", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_filmstrip_layout" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "layout" || m.Kind != "filmstrip" {
		t.Fatalf("Category/Kind = %q/%q, want layout/filmstrip", m.Category, m.Kind)
	}
	if m.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", m.StyleMode)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" {
		t.Fatalf("Assets = %v, want css=style.css", m.Assets)
	}
	if _, ok := m.Assets["js"]; ok {
		t.Fatalf("Assets must not declare js (component.json assets has css only): %v", m.Assets)
	}
	if got := m.Context.PageTypes; len(got) != 2 || got[0] != "home" || got[1] != "list" {
		t.Fatalf("PageTypes = %v, want [home list]", got)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 1 {
		t.Fatalf("schema prop count = %d, want 1", len(s))
	}
	typ, ok := s["type"]
	if !ok {
		t.Fatalf("schema missing type prop: %v", s)
	}
	if typ.Type != "category" {
		t.Fatalf("type schema Type = %q, want category", typ.Type)
	}
	if typ.Mid != 1 {
		t.Fatalf("type schema Mid = %d, want 1", typ.Mid)
	}
	if typ.Default != 0 {
		t.Fatalf("type schema Default = %v, want 0", typ.Default)
	}
	if typ.Trait != "category" {
		t.Fatalf("type schema Trait = %q, want category", typ.Trait)
	}
	if typ.AllowAll {
		t.Fatalf("type schema AllowAll = true, want false")
	}
}

func TestSlotsSchemaMirrorComponentJSON(t *testing.T) {
	s := Slots()
	if len(s) != 2 {
		t.Fatalf("slot count = %d, want 2", len(s))
	}
	banner, ok := s["banner"]
	if !ok {
		t.Fatalf("missing banner slot: %v", s)
	}
	if len(banner.Accept) != 1 || banner.Accept[0] != "vod_carousel" {
		t.Fatalf("banner accept = %v, want [vod_carousel]", banner.Accept)
	}
	if banner.Max != 1 {
		t.Fatalf("banner max = %d, want 1", banner.Max)
	}
	feed, ok := s["feed"]
	if !ok {
		t.Fatalf("missing feed slot: %v", s)
	}
	if len(feed.Accept) != 1 || feed.Accept[0] != "vod_list" {
		t.Fatalf("feed accept = %v, want [vod_list]", feed.Accept)
	}
	if feed.Max != 1 {
		t.Fatalf("feed max = %d, want 1", feed.Max)
	}
}

// ---- default render --------------------------------------------------------

func TestRenderDefaultStructure(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, want := range []string{
		`<section class="bili-feed pb-cf"`,
		`aria-label="推荐"`,
		`data-lang-aria-label="string_vod_recommend"`,
		`data-pb-surround-layout`,
		`</section>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("default render missing %q:\n%s", want, out)
		}
	}
	// type is unset and no fallback: no data-pb-surround-type attribute.
	if strings.Contains(out, "data-pb-surround-type") {
		t.Fatalf("default render must not carry data-pb-surround-type:\n%s", out)
	}
	// no children: no stub markers.
	if strings.Contains(out, `class="stub"`) {
		t.Fatalf("default render must not emit children:\n%s", out)
	}
}

// ---- layout type resolution ------------------------------------------------

func TestRenderPropsType(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Type = 7
	out := render(t, cfg)
	if !strings.Contains(out, `data-pb-surround-type="7"`) {
		t.Fatalf("props.type=7 must emit data-pb-surround-type=7:\n%s", out)
	}
}

func TestRenderFallbackTopType(t *testing.T) {
	cfg := DefaultConfig()
	cfg.TopTypeID = 3
	out := render(t, cfg)
	if !strings.Contains(out, `data-pb-surround-type="3"`) {
		t.Fatalf("TopTypeID=3 must emit data-pb-surround-type=3:\n%s", out)
	}
}

func TestRenderPropsTypeWinsOverFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Type = 7
	cfg.TopTypeID = 3
	out := render(t, cfg)
	if !strings.Contains(out, `data-pb-surround-type="7"`) {
		t.Fatalf("props.type must win over fallback:\n%s", out)
	}
	if strings.Contains(out, `data-pb-surround-type="3"`) {
		t.Fatalf("fallback must not leak when props.type is set:\n%s", out)
	}
}

func TestRenderNegativeTypeClamped(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Type = -5
	out := render(t, cfg)
	if strings.Contains(out, "data-pb-surround-type") {
		t.Fatalf("negative type must be clamped to 0 (no data-pb-surround-type):\n%s", out)
	}
}

// ---- child dispatch --------------------------------------------------------

func TestRenderBannerDispatchesCarousel(t *testing.T) {
	var caps []capture
	cfg := DefaultConfig()
	cfg.Props.Type = 7
	cfg.Banner = []Child{{Component: "vod_carousel", Props: map[string]any{"type": float64(0)}}}
	cfg.Resolvers = &Resolvers{Child: stubChild(&caps)}
	out := render(t, cfg)
	if len(caps) != 1 {
		t.Fatalf("banner child dispatch count = %d, want 1", len(caps))
	}
	if caps[0].kind != KindCarousel {
		t.Fatalf("banner child kind = %q, want vod_carousel", caps[0].kind)
	}
	if !strings.Contains(out, `data-kind="vod_carousel"`) {
		t.Fatalf("banner child marker missing:\n%s", out)
	}
}

func TestRenderFeedDispatchesListByDefault(t *testing.T) {
	var caps []capture
	cfg := DefaultConfig()
	cfg.Props.Type = 7
	cfg.Feed = []Child{{Component: "", Props: map[string]any{"type": float64(0)}}}
	cfg.Resolvers = &Resolvers{Child: stubChild(&caps)}
	out := render(t, cfg)
	if len(caps) != 1 {
		t.Fatalf("feed child dispatch count = %d, want 1", len(caps))
	}
	if caps[0].kind != KindList {
		t.Fatalf("feed child kind = %q, want vod_list (default)", caps[0].kind)
	}
	if !strings.Contains(out, `data-kind="vod_list"`) {
		t.Fatalf("feed child marker missing:\n%s", out)
	}
}

func TestRenderFeedDispatchesContentFeed(t *testing.T) {
	var caps []capture
	cfg := DefaultConfig()
	cfg.Feed = []Child{{Component: "content_feed", Props: map[string]any{}}}
	cfg.Resolvers = &Resolvers{Child: stubChild(&caps)}
	out := render(t, cfg)
	if len(caps) != 1 {
		t.Fatalf("feed child dispatch count = %d, want 1", len(caps))
	}
	if caps[0].kind != KindFeed {
		t.Fatalf("content_feed child kind = %q, want content_feed", caps[0].kind)
	}
	if !strings.Contains(out, `data-kind="content_feed"`) {
		t.Fatalf("content_feed child marker missing:\n%s", out)
	}
}

func TestRenderChildOrderBannerBeforeFeed(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Type = 7
	cfg.Banner = []Child{{Component: "vod_carousel", Props: map[string]any{"type": float64(0)}}}
	cfg.Feed = []Child{{Component: "vod_list", Props: map[string]any{"type": float64(0)}}}
	cfg.Resolvers = &Resolvers{Child: stubChild(nil)}
	out := render(t, cfg)
	ib := strings.Index(out, `data-kind="vod_carousel"`)
	il := strings.Index(out, `data-kind="vod_list"`)
	if ib < 0 || il < 0 || ib > il {
		t.Fatalf("banner must render before feed (banner@%d feed@%d):\n%s", ib, il, out)
	}
}

// ---- type inheritance ------------------------------------------------------

func TestRenderChildTypeInheritance(t *testing.T) {
	cases := []struct {
		name       string
		childType  any
		layoutType int
		want       any // the props.type the child renderer must receive
	}{
		{"absent inherits", nil, 7, 7},
		{"zero int inherits", 0, 7, 7},
		{"zero float inherits", float64(0), 7, 7},
		{"string 0 inherits", "0", 7, 7},
		{"empty string inherits", "", 7, 7},
		{"explicit type preserved", 5, 7, 5},
		{"explicit string type preserved", "9", 7, "9"},
		{"layout zero leaves zero", float64(0), 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var caps []capture
			cfg := DefaultConfig()
			cfg.Props.Type = c.layoutType
			props := map[string]any{}
			if c.childType != nil {
				props["type"] = c.childType
			}
			cfg.Feed = []Child{{Component: "vod_list", Props: props}}
			cfg.Resolvers = &Resolvers{Child: stubChild(&caps)}
			render(t, cfg)
			if len(caps) != 1 {
				t.Fatalf("dispatch count = %d, want 1", len(caps))
			}
			got := caps[0].child.Props["type"]
			if got != c.want {
				t.Fatalf("inherited type = %v (%T), want %v (%T)", got, got, c.want, c.want)
			}
		})
	}
}

func TestRenderChildPropsNotMutated(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Type = 7
	original := map[string]any{"type": float64(0), "num": float64(6)}
	cfg.Feed = []Child{{Component: "vod_list", Props: original}}
	cfg.Resolvers = &Resolvers{Child: stubChild(nil)}
	render(t, cfg)
	if original["type"] != float64(0) {
		t.Fatalf("input child props mutated: type = %v, want 0", original["type"])
	}
	if len(original) != 2 {
		t.Fatalf("input child props map must not gain keys: %v", original)
	}
}

// ---- degradation / faults --------------------------------------------------

func TestRenderNoResolverRendersEmptyChildren(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Type = 7
	cfg.Banner = []Child{{Component: "vod_carousel", Props: map[string]any{"type": float64(0)}}}
	cfg.Feed = []Child{{Component: "vod_list", Props: map[string]any{"type": float64(0)}}}
	// no Resolvers: children must render empty, wrapper intact.
	out := render(t, cfg)
	if !strings.Contains(out, `data-pb-surround-type="7"`) {
		t.Fatalf("wrapper must still carry type:\n%s", out)
	}
	if strings.Contains(out, `class="stub"`) {
		t.Fatalf("no-resolver render must not emit children:\n%s", out)
	}
}

func TestRenderResolverErrorOmitsChild(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Feed = []Child{{Component: "vod_list", Props: map[string]any{"type": float64(0)}}}
	cfg.Resolvers = &Resolvers{Child: func(io.Writer, ChildKind, Child) error {
		return errors.New("child unavailable")
	}}
	out := render(t, cfg)
	if strings.Contains(out, `class="stub"`) {
		t.Fatalf("renderer error must omit the child:\n%s", out)
	}
	if !strings.Contains(out, "data-pb-surround-layout") {
		t.Fatalf("wrapper must survive a renderer error:\n%s", out)
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Type = 7
	cfg.Banner = []Child{{Component: "vod_carousel", Props: map[string]any{"type": float64(0)}}}
	cfg.Resolvers = &Resolvers{Child: stubChild(nil)}
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_type(", "mac_url("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q:\n%s", forbidden, out)
		}
	}
}

func TestRenderChildHTMLInjectedVerbatim(t *testing.T) {
	// The child renderer is the escaping boundary; its HTML must be injected
	// unchanged (already escaped by the child component).
	cfg := DefaultConfig()
	cfg.Props.Type = 7
	cfg.Feed = []Child{{Component: "vod_list", Props: map[string]any{"type": float64(0)}}}
	cfg.Resolvers = &Resolvers{Child: func(w io.Writer, kind ChildKind, c Child) error {
		_, err := io.WriteString(w, `<a class="pb-vod-card" href="/vod/1">&amp;ok</a>`)
		return err
	}}
	out := render(t, cfg)
	if !strings.Contains(out, `<a class="pb-vod-card" href="/vod/1">&amp;ok</a>`) {
		t.Fatalf("child HTML must be injected verbatim:\n%s", out)
	}
}

// ---- validation ------------------------------------------------------------

func TestValidateType(t *testing.T) {
	cases := []struct {
		typ int
		ok  bool
	}{
		{0, true},
		{7, true},
		{-1, false},
		{-100, false},
	}
	for _, c := range cases {
		err := (Props{Type: c.typ}).Validate()
		if c.ok && err != nil {
			t.Fatalf("type %d: unexpected error %v", c.typ, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("type %d: expected error, got nil", c.typ)
		}
	}
}
