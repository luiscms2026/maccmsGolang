package sitenav

import (
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "site_nav" {
		t.Fatalf("ID = %q, want site_nav", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_site_nav" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "chrome" || m.Kind != "chrome" {
		t.Fatalf("category/kind = %q/%q, want chrome/chrome", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
	}
	if m.StyleMode != "component" {
		t.Fatalf("styleMode = %q, want component", m.StyleMode)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 3 {
		t.Fatalf("Schema() = %d entries, want 3 (max/show_search/logo): %v", len(s), s)
	}

	max, ok := s["max"]
	if !ok || max.Type != "number" || max.Default != 8 || max.Trait != "nav_max" {
		t.Fatalf("max schema = %+v", max)
	}
	if max.Min == nil || *max.Min != 1 || max.Max == nil || *max.Max != 20 {
		t.Fatalf("max min/max = %v/%v, want 1/20", max.Min, max.Max)
	}

	ss, ok := s["show_search"]
	if !ok || ss.Type != "boolean" || ss.Default != true || ss.Trait != "nav_search" {
		t.Fatalf("show_search schema = %+v", ss)
	}

	logo, ok := s["logo"]
	if !ok || logo.Type != "image" || logo.Default != "" {
		t.Fatalf("logo schema = %+v", logo)
	}
}

func TestComponentMetaAssetsAndContext(t *testing.T) {
	m := Component()

	if !reflect.DeepEqual(m.PeerStyles, []string{"shared/css/type_nav_cards.css"}) {
		t.Fatalf("peer_styles = %v", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets css/js = %v/%v", m.Assets["css"], m.Assets["js"])
	}
	svg, ok := m.Assets["svg"].([]string)
	if !ok || !reflect.DeepEqual(svg, []string{"icon-search.svg", "icon-menu.svg", "icon-close.svg"}) {
		t.Fatalf("assets svg = %v (%T)", m.Assets["svg"], m.Assets["svg"])
	}

	wantTypes := []string{"home", "list", "detail", "member", "rank", "gbook", "play", "special", "gate"}
	if !reflect.DeepEqual(m.Context.PageTypes, wantTypes) {
		t.Fatalf("context pageTypes = %v, want %v", m.Context.PageTypes, wantTypes)
	}
	if !reflect.DeepEqual(m.Context.Requires, []string{"maccms"}) {
		t.Fatalf("context requires = %v", m.Context.Requires)
	}
}

func TestDefaultProps(t *testing.T) {
	p := DefaultProps()
	if p.Max != 8 || p.ShowSearch == nil || *p.ShowSearch != true || p.Logo != "" || len(p.TypeIDs) != 0 {
		t.Fatalf("DefaultProps() = %+v", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func TestNormalizePropsDefaults(t *testing.T) {
	got := NormalizeProps(Props{})
	if got.Max != 8 || got.ShowSearch == nil || *got.ShowSearch != true || got.Logo != "" {
		t.Fatalf("empty props normalize = %+v, want max=8 show_search=true", got)
	}

	// An unset max (0) and a blank logo follow the default chain.
	got = NormalizeProps(Props{Max: 0, Logo: "  "})
	if got.Max != 8 || got.Logo != "" {
		t.Fatalf("unset normalize = %+v, want max=8 logo empty", got)
	}

	// An explicit false show_search must be preserved (not defaulted).
	got = NormalizeProps(Props{ShowSearch: boolPtr(false)})
	if got.ShowSearch == nil || *got.ShowSearch != false {
		t.Fatalf("explicit false show_search must be preserved, got %+v", got.ShowSearch)
	}

	// A valid max is kept verbatim.
	if got := NormalizeProps(Props{Max: 12}); got.Max != 12 {
		t.Fatalf("max 12 normalize = %d", got.Max)
	}
}

func TestNormalizePropsDoesNotMutate(t *testing.T) {
	in := Props{Max: 0, ShowSearch: nil, Logo: "  /logo.webp  ", TypeIDs: []int{1, 2}}
	_ = NormalizeProps(in)
	if in.Max != 0 || in.ShowSearch != nil || in.Logo != "  /logo.webp  " {
		t.Fatalf("NormalizeProps mutated its input: %+v", in)
	}
	if len(in.TypeIDs) != 2 || in.TypeIDs[0] != 1 || in.TypeIDs[1] != 2 {
		t.Fatalf("NormalizeProps mutated TypeIDs: %v", in.TypeIDs)
	}
}

func TestResolveLogoChain(t *testing.T) {
	if got := ResolveLogo("", "", ""); got != "" {
		t.Fatalf("ResolveLogo(empty) = %q, want empty", got)
	}
	if got := ResolveLogo("/props.webp", "/theme.webp", "/site.webp"); got != "/props.webp" {
		t.Fatalf("props must win = %q", got)
	}
	if got := ResolveLogo("", "/theme.webp", "/site.webp"); got != "/theme.webp" {
		t.Fatalf("theme must win when props empty = %q", got)
	}
	if got := ResolveLogo("", "", "/site.webp"); got != "/site.webp" {
		t.Fatalf("site must win when props/theme empty = %q", got)
	}
	// Each candidate is trimmed before the fallback chain.
	if got := ResolveLogo("  ", "  /theme.webp  ", "/site.webp"); got != "/theme.webp" {
		t.Fatalf("trim then fallback = %q", got)
	}
	if got := ResolveLogo("  /props.webp  ", "/theme.webp", "/site.webp"); got != "/props.webp" {
		t.Fatalf("props trimmed = %q", got)
	}
}

func TestResolveTypeIDsFallback(t *testing.T) {
	if got := ResolveTypeIDs(nil, nil); got == nil || len(got) != 0 {
		t.Fatalf("ResolveTypeIDs(nil,nil) = %v, want empty non-nil slice", got)
	}
	if got := ResolveTypeIDs([]int{3, 1}, []int{9, 8}); !reflect.DeepEqual(got, []int{3, 1}) {
		t.Fatalf("props type_ids must win = %v", got)
	}
	if got := ResolveTypeIDs(nil, []int{9, 8}); !reflect.DeepEqual(got, []int{9, 8}) {
		t.Fatalf("theme navbar fallback = %v", got)
	}
	if got := ResolveTypeIDs([]int{}, []int{9, 8}); !reflect.DeepEqual(got, []int{9, 8}) {
		t.Fatalf("empty props falls back to navbar = %v", got)
	}
}

func TestResolveTypeIDsDeepCopy(t *testing.T) {
	src := []int{1, 2}
	got := ResolveTypeIDs(src, nil)
	got[0] = 99
	if src[0] != 1 {
		t.Fatalf("ResolveTypeIDs returned the input slice (mutated to %v)", src)
	}
}

func TestResolveFull(t *testing.T) {
	cfg := Config{
		Props: Props{Max: 12, ShowSearch: boolPtr(false), Logo: "/props.webp", TypeIDs: []int{1, 2}},
		Theme: ThemeDesign{Logo: "/theme.webp", Navbar: NavbarDesign{TypeIDs: []int{9}}},
		Site:  SiteContext{SiteLogo: "/site.webp"},
	}
	got := Resolve(cfg)
	if got.Max != 12 || got.ShowSearch != false || got.Logo != "/props.webp" {
		t.Fatalf("Resolve() = %+v", got)
	}
	if !reflect.DeepEqual(got.TypeIDs, []int{1, 2}) {
		t.Fatalf("Resolve().TypeIDs = %v", got.TypeIDs)
	}
}

func TestResolveDefaultsAndThemeFallbacks(t *testing.T) {
	// No props, theme-design logo + navbar type_ids, site logo present.
	cfg := Config{
		Theme: ThemeDesign{Logo: "/theme.webp", Navbar: NavbarDesign{TypeIDs: []int{4, 5}}},
		Site:  SiteContext{SiteLogo: "/site.webp"},
	}
	got := Resolve(cfg)
	if got.Max != 8 {
		t.Fatalf("default max = %d, want 8", got.Max)
	}
	if got.ShowSearch != true {
		t.Fatalf("default show_search = %v, want true", got.ShowSearch)
	}
	if got.Logo != "/theme.webp" {
		t.Fatalf("theme logo = %q", got.Logo)
	}
	if !reflect.DeepEqual(got.TypeIDs, []int{4, 5}) {
		t.Fatalf("navbar type_ids = %v", got.TypeIDs)
	}
}

func TestResolveLogoSiteFallback(t *testing.T) {
	cfg := Config{Site: SiteContext{SiteLogo: "/site.webp"}}
	if got := Resolve(cfg).Logo; got != "/site.webp" {
		t.Fatalf("site logo fallback = %q", got)
	}
}

func TestValidateRejectsOutOfRangeMax(t *testing.T) {
	for _, m := range []int{21, 100, 0} {
		// 0 is "unset" and valid; only >MaxMax and negative are rejected.
		if m == 0 {
			continue
		}
		if err := (Props{Max: m}).Validate(); err == nil {
			t.Fatalf("Validate(max=%d) = nil, want error", m)
		}
	}
	if err := (Props{Max: -1}).Validate(); err == nil {
		t.Fatalf("Validate(max=-1) = nil, want error")
	}
}

func TestValidateAcceptsUnsetAndBounds(t *testing.T) {
	if err := (Props{Max: 0}).Validate(); err != nil {
		t.Fatalf("Validate(max=0 unset) = %v, want nil", err)
	}
	for _, m := range []int{1, 8, 20} {
		if err := (Props{Max: m}).Validate(); err != nil {
			t.Fatalf("Validate(max=%d) = %v, want nil", m, err)
		}
	}
}

func TestValidateRejectsNonPositiveTypeIDs(t *testing.T) {
	cases := [][]int{{0}, {-1}, {1, 0}, {3, -2}}
	for _, ids := range cases {
		if err := (Props{TypeIDs: ids}).Validate(); err == nil {
			t.Fatalf("Validate(type_ids=%v) = nil, want error", ids)
		}
	}
	if err := (Props{TypeIDs: []int{1, 2, 3}}).Validate(); err != nil {
		t.Fatalf("Validate(positive type_ids) = %v, want nil", err)
	}
}

// fakeHeaderBar captures the resolved "with" params passed by Render.
type fakeHeaderBar struct {
	called bool
	p      Resolved
	err    error
}

func (f *fakeHeaderBar) render(w io.Writer, p Resolved) error {
	f.called = true
	f.p = p
	if f.err != nil {
		return f.err
	}
	_, _ = io.WriteString(w, "<header class=\"hd\"></header>")
	return nil
}

func TestRenderDelegatesResolvedParams(t *testing.T) {
	fake := &fakeHeaderBar{}
	var sb strings.Builder
	cfg := Config{
		Props: Props{Max: 10, ShowSearch: boolPtr(false), Logo: "/props.webp", TypeIDs: []int{7}},
		Theme: ThemeDesign{Logo: "/theme.webp", Navbar: NavbarDesign{TypeIDs: []int{9}}},
		Site:  SiteContext{SiteLogo: "/site.webp"},
	}

	if err := Render(&sb, cfg, fake.render); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	if !fake.called {
		t.Fatalf("Render() did not delegate to the header bar renderer")
	}
	if fake.p.Max != 10 || fake.p.ShowSearch != false || fake.p.Logo != "/props.webp" {
		t.Fatalf("delegated params = %+v", fake.p)
	}
	if !reflect.DeepEqual(fake.p.TypeIDs, []int{7}) {
		t.Fatalf("delegated type_ids = %v", fake.p.TypeIDs)
	}
	if sb.String() != "<header class=\"hd\"></header>" {
		t.Fatalf("delegated output = %q", sb.String())
	}
}

func TestRenderDelegatesDefaults(t *testing.T) {
	fake := &fakeHeaderBar{}
	var sb strings.Builder
	if err := Render(&sb, DefaultConfig(), fake.render); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	if fake.p.Max != 8 || fake.p.ShowSearch != true || fake.p.Logo != "" {
		t.Fatalf("default delegated params = %+v", fake.p)
	}
	if fake.p.TypeIDs == nil || len(fake.p.TypeIDs) != 0 {
		t.Fatalf("default delegated type_ids = %v, want empty non-nil", fake.p.TypeIDs)
	}
}

func TestRenderNilHeaderBarErrors(t *testing.T) {
	var sb strings.Builder
	err := Render(&sb, DefaultConfig(), nil)
	if err == nil {
		t.Fatalf("Render(nil renderer) = nil, want error")
	}
	if !strings.Contains(err.Error(), "F01019") {
		t.Fatalf("Render(nil renderer) error should name the site_header_bar task, got %q", err)
	}
}

func TestRenderPropagatesHeaderBarError(t *testing.T) {
	want := errors.New("header render failed")
	fake := &fakeHeaderBar{err: want}
	var sb strings.Builder
	if err := Render(&sb, DefaultConfig(), fake.render); err != want {
		t.Fatalf("Render() error = %v, want the header bar error", err)
	}
}

func TestPropsJSONContract(t *testing.T) {
	p := Props{Max: 8, ShowSearch: boolPtr(true), Logo: "", TypeIDs: []int{1, 2}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"max":8,"show_search":true,"type_ids":[1,2]}`
	if string(b) != want {
		t.Fatalf("props marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}
