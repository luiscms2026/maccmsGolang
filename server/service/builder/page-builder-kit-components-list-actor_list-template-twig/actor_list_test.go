package actorlist

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

// ---- helpers ---------------------------------------------------------------

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// gridConfig returns a config with two actor items and a stub card renderer.
func gridConfig() Config {
	cfg := DefaultConfig()
	cfg.Items = []Item{map[string]any{"actor_id": 1}, map[string]any{"actor_id": 2}}
	cfg.Resolvers = &Resolvers{Card: stubCard(nil)}
	return cfg
}

// stubCard returns a CardRenderer emitting a fixed, already-escaped card
// fragment, mirroring the shared actor_card partial's output contract.
func stubCard(idOut *int) CardRenderer {
	return func(w io.Writer, item Item) error {
		if idOut != nil {
			if m, ok := item.(map[string]any); ok {
				if v, ok := m["actor_id"].(int); ok {
					*idOut = v
				}
			}
		}
		_, err := fmt.Fprintf(w, `<article class="pb-actor-card" data-id="%v"></article>`, item)
		return err
	}
}

// recordEmpty returns an EmptyRenderer that records the received props and
// emits a fixed marker.
func recordEmpty(out *EmptyProps) EmptyRenderer {
	return func(w io.Writer, p EmptyProps) error {
		if out != nil {
			*out = p
		}
		_, err := io.WriteString(w, `<div class="pb-empty-state"></div>`)
		return err
	}
}

func stubPaging() PagingRenderer {
	return func(w io.Writer) error {
		_, err := io.WriteString(w, `<nav class="pb-paging"></nav>`)
		return err
	}
}

// ---- schema / identity -----------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "actor_list" {
		t.Fatalf("ID = %q, want actor_list", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_actor_list" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "list" || m.Kind != "content" {
		t.Fatalf("Category/Kind = %q/%q, want list/content", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false")
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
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
	if len(s) != 8 {
		t.Fatalf("schema prop count = %d, want 8", len(s))
	}

	typ := s["type"]
	if typ.Type != "category" || typ.Mid != 8 || typ.Trait != "category" {
		t.Fatalf("type schema = %+v", typ)
	}
	if d, ok := typ.Default.(int); !ok || d != 0 {
		t.Fatalf("type default = %v, want 0", typ.Default)
	}

	num := s["num"]
	if num.Type != "number" || num.Trait != "count" {
		t.Fatalf("num schema = %+v", num)
	}
	if d, ok := num.Default.(int); !ok || d != 12 {
		t.Fatalf("num default = %v, want 12 (component.json)", num.Default)
	}
	if num.Min == nil || *num.Min != 1 || num.Max == nil || *num.Max != 50 {
		t.Fatalf("num bounds = min %v max %v, want 1/50", num.Min, num.Max)
	}

	by := s["by"]
	if by.Type != "enum" || by.Trait != "sort" {
		t.Fatalf("by schema = %+v", by)
	}
	if got := strings.Join(by.Values, ","); got != "time,hits,hits_day,hits_week,hits_month,score" {
		t.Fatalf("by values = %v", by.Values)
	}
	if by.Default != "time" {
		t.Fatalf("by default = %v, want time", by.Default)
	}

	order := s["order"]
	if order.Type != "enum" || strings.Join(order.Values, ",") != "desc,asc" || order.Default != "desc" {
		t.Fatalf("order schema = %+v", order)
	}

	paging := s["paging"]
	if paging.Type != "boolean" || paging.Trait != "paging" || paging.Default != false {
		t.Fatalf("paging schema = %+v", paging)
	}

	pageurl := s["pageurl"]
	if pageurl.Type != "string" || pageurl.Trait != "pageurl" || pageurl.Default != "actor/show" {
		t.Fatalf("pageurl schema = %+v", pageurl)
	}

	card := s["card"]
	if card.Type != "enum" || card.Trait != "card" || strings.Join(card.Values, ",") != "poster-h,poster-v" || card.Default != "poster-h" {
		t.Fatalf("card schema = %+v", card)
	}

	ratio := s["ratio"]
	if ratio.Type != "string" || ratio.Trait != "cover_ratio" || ratio.Default != "default" {
		t.Fatalf("ratio schema = %+v", ratio)
	}
}

// ---- props defaults / normalize / validate ---------------------------------

func TestDefaultProps(t *testing.T) {
	p := DefaultProps()
	if p.Type != 0 || p.Num != 12 || p.By != "time" || p.Order != "desc" {
		t.Fatalf("DefaultProps scalar mismatch: %+v", p)
	}
	if p.Paging || p.PageURL != "actor/show" || p.Card != "poster-h" || p.Ratio != "default" {
		t.Fatalf("DefaultProps rest mismatch: %+v", p)
	}
}

func TestNormalizeRenderDefaults(t *testing.T) {
	// An absent num prop (0) falls back to the template's 24, not the schema 12.
	p := (Props{}).Normalize()
	if p.Num != 24 {
		t.Fatalf("Num = %d, want 24 (template props.num|default(24))", p.Num)
	}
	if p.By != "time" || p.Order != "desc" || p.Card != "poster-h" || p.Ratio != "default" || p.PageURL != "actor/show" {
		t.Fatalf("Normalize defaults mismatch: %+v", p)
	}
	if p.Type != 0 {
		t.Fatalf("Type = %v, want 0", p.Type)
	}
}

func TestNormalizeNumSchemaDefaultPreserved(t *testing.T) {
	p := (Props{Num: 12}).Normalize()
	if p.Num != 12 {
		t.Fatalf("Num = %d, want 12 (component.json default kept verbatim)", p.Num)
	}
}

func TestNormalizeTrimsAndDefaults(t *testing.T) {
	p := (Props{By: "  hits  ", Order: " asc ", Card: " poster-v ", Ratio: " 3-4 ", PageURL: " actor/show "}).Normalize()
	if p.By != "hits" || p.Order != "asc" || p.Card != "poster-v" || p.Ratio != "3-4" || p.PageURL != "actor/show" {
		t.Fatalf("Normalize trim mismatch: %+v", p)
	}
}

func TestValidateNum(t *testing.T) {
	cases := []struct {
		num int
		ok  bool
	}{
		{1, true},
		{12, true},
		{50, true},
		{0, false},
		{51, false},
		{-1, false},
	}
	for _, c := range cases {
		p := DefaultProps()
		p.Num = c.num
		err := p.Validate()
		if c.ok && err != nil {
			t.Fatalf("num %d: unexpected error %v", c.num, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("num %d: expected error, got nil", c.num)
		}
	}
}

func TestValidateEnums(t *testing.T) {
	p := DefaultProps()
	p.By = "nope"
	if err := p.Validate(); err == nil {
		t.Fatalf("invalid by must error")
	}
	p = DefaultProps()
	p.Order = "sideways"
	if err := p.Validate(); err == nil {
		t.Fatalf("invalid order must error")
	}
	p = DefaultProps()
	p.Card = "poster-x"
	if err := p.Validate(); err == nil {
		t.Fatalf("invalid card must error")
	}
}

func TestValidateType(t *testing.T) {
	for _, ok := range []any{0, 8, int64(3), float64(5), "current"} {
		p := DefaultProps()
		p.Type = ok
		if err := p.Validate(); err != nil {
			t.Fatalf("type %v (%T): unexpected error %v", ok, ok, err)
		}
	}
	for _, bad := range []any{-1, "foo", 3.5} {
		p := DefaultProps()
		p.Type = bad
		if err := p.Validate(); err == nil {
			t.Fatalf("type %v (%T): expected error, got nil", bad, bad)
		}
	}
}

func TestNormalizeType(t *testing.T) {
	cases := []struct {
		in   any
		want any
	}{
		{nil, 0},
		{"current", "current"},
		{"8", 8},
		{"-3", 0},
		{"foo", 0},
		{5, 5},
		{-1, 0},
		{int64(9), 9},
		{float64(7), 7},
		{3.5, 0},
	}
	for _, c := range cases {
		if got := normalizeType(c.in); got != c.want {
			t.Fatalf("normalizeType(%v) = %v (%T), want %v (%T)", c.in, got, got, c.want, c.want)
		}
	}
}

// ---- type resolution (pb_list_type_id) -------------------------------------

func TestTypeIDResolution(t *testing.T) {
	cases := []struct {
		name    string
		typeRaw any
		cur     int
		want    int
	}{
		{"zero follows current", 0, 5, 5},
		{"zero with no current", 0, 0, 0},
		{"current follows current", "current", 5, 5},
		{"positive id verbatim", 8, 5, 8},
		{"string zero follows current", "0", 5, 5},
	}
	for _, c := range cases {
		if got := listTypeID(c.typeRaw, c.cur); got != c.want {
			t.Fatalf("%s: listTypeID(%v,%d) = %d, want %d", c.name, c.typeRaw, c.cur, got, c.want)
		}
	}
}

// ---- grid rounding / query ---------------------------------------------------

func TestGridNum(t *testing.T) {
	cases := []struct {
		in, want int
	}{
		{0, 60},
		{1, 60},
		{24, 60},
		{59, 60},
		{60, 60},
		{61, 120},
		{120, 120},
		{121, 180},
	}
	for _, c := range cases {
		if got := gridNum(c.in); got != c.want {
			t.Fatalf("gridNum(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestActorQueryDefaults(t *testing.T) {
	args := (Props{Num: 12}).ActorQuery(Context{TypeID: 5})
	if args.Num != 12 {
		t.Fatalf("Num = %d, want 12", args.Num)
	}
	if args.Type != 5 {
		t.Fatalf("Type = %d, want 5 (zero type follows current)", args.Type)
	}
	if args.Order != "desc" || args.By != "time" {
		t.Fatalf("Order/By = %q/%q, want desc/time", args.Order, args.By)
	}
	if args.Paging {
		t.Fatalf("Paging must be false when paging off")
	}
	if args.PageURL != "" || args.Area != "" || args.Letter != "" || args.WD != "" {
		t.Fatalf("paging-only fields must be empty: %+v", args)
	}
}

func TestActorQueryPaging(t *testing.T) {
	args := (Props{
		Num: 12, Paging: true, PageURL: "actor/show",
		By: "hits_week", Order: "asc",
	}).ActorQuery(Context{TypeID: 3, Area: "香港", Letter: "a", WD: "成龙"})
	if args.Num != 60 {
		t.Fatalf("Num = %d, want 60 (grid-rounded)", args.Num)
	}
	if args.Type != 3 {
		t.Fatalf("Type = %d, want 3", args.Type)
	}
	if args.By != "hits_week" || args.Order != "asc" {
		t.Fatalf("By/Order = %q/%q", args.By, args.Order)
	}
	if !args.Paging || args.PageURL != "actor/show" {
		t.Fatalf("Paging/PageURL = %v/%q", args.Paging, args.PageURL)
	}
	if args.Area != "香港" || args.Letter != "a" || args.WD != "成龙" {
		t.Fatalf("paging filters = %+v", args)
	}
}

func TestActorQueryTypeCurrent(t *testing.T) {
	args := (Props{Type: "current", Num: 24}).ActorQuery(Context{TypeID: 9})
	if args.Type != 9 {
		t.Fatalf("Type = %d, want 9 (current follows current)", args.Type)
	}
}

// ---- cover helpers -----------------------------------------------------------

func TestCoverClassesPosterHDefault(t *testing.T) {
	got := coverClasses(coverProps{Card: "poster-h", Ratio: "default"})
	if got != "pb-cover pb-cover--poster-h pb-cover--landscape" {
		t.Fatalf("coverClasses = %q", got)
	}
}

func TestCoverClassesPosterV(t *testing.T) {
	got := coverClasses(coverProps{Card: "poster-v", Ratio: "default"})
	if got != "pb-cover pb-cover--poster-v" {
		t.Fatalf("coverClasses = %q", got)
	}
}

func TestCoverClassesKnownRatio(t *testing.T) {
	got := coverClasses(coverProps{Card: "poster-v", Ratio: "3-4"})
	if got != "pb-cover pb-cover--poster-v pb-cover--ratio-3-4" {
		t.Fatalf("coverClasses = %q", got)
	}
}

func TestCoverStyleCustomRatio(t *testing.T) {
	got := coverStyle(coverProps{Card: "poster-h", Ratio: "5-7"})
	if got != "--pb-cover-ratio: 5 / 7" {
		t.Fatalf("coverStyle = %q", got)
	}
}

func TestCoverStyleKnownRatioEmpty(t *testing.T) {
	if got := coverStyle(coverProps{Card: "poster-v", Ratio: "3-4"}); got != "" {
		t.Fatalf("coverStyle known ratio = %q, want empty", got)
	}
}

func TestCoverStyleMaliciousRatioIgnored(t *testing.T) {
	// A non "w-h" ratio cannot be parsed into sides, so no inline style is
	// emitted — a hostile ratio string cannot inject CSS.
	for _, ratio := range []string{`1;background:url(x)`, `"><script>`, `16-9-4`, `abc`} {
		if got := coverStyle(coverProps{Card: "poster-h", Ratio: ratio}); got != "" {
			t.Fatalf("coverStyle(%q) = %q, want empty", ratio, got)
		}
	}
}

// ---- render: grid -----------------------------------------------------------

func TestRenderGridStructure(t *testing.T) {
	out := render(t, gridConfig())
	for _, want := range []string{
		`<div class="bili-grid pb-actor-list pb-cover pb-cover--poster-h pb-cover--landscape" data-component="actor_list">`,
		`</div>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("grid render missing %q; got %q", want, out)
		}
	}
}

func TestRenderCardsInjectedVerbatim(t *testing.T) {
	out := render(t, gridConfig())
	if got := strings.Count(out, `<article class="pb-actor-card"`); got != 2 {
		t.Fatalf("card count = %d, want 2", got)
	}
	if !strings.Contains(out, `<article class="pb-actor-card" data-id="map[actor_id:1]"></article>`) {
		t.Fatalf("first card not injected verbatim: %q", out)
	}
}

func TestRenderCardsNotEscaped(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Items = []Item{"vo"}
	cfg.Resolvers = &Resolvers{Card: stubCard(nil)}
	// stubCard emits a raw <article> that must NOT be re-escaped.
	out := render(t, cfg)
	if !strings.Contains(out, `<article class="pb-actor-card"`) {
		t.Fatalf("card HTML must be injected verbatim (not re-escaped): %q", out)
	}
}

func TestRenderPosterVCard(t *testing.T) {
	cfg := gridConfig()
	cfg.Props.Card = "poster-v"
	out := render(t, cfg)
	if !strings.Contains(out, `class="bili-grid pb-actor-list pb-cover pb-cover--poster-v"`) {
		t.Fatalf("poster-v cover classes not rendered: %q", out)
	}
}

func TestRenderCustomRatioInlineStyle(t *testing.T) {
	cfg := gridConfig()
	cfg.Props.Card = "poster-h"
	cfg.Props.Ratio = "5-7"
	out := render(t, cfg)
	if !strings.Contains(out, `style="--pb-cover-ratio: 5 / 7"`) {
		t.Fatalf("custom ratio inline style not rendered: %q", out)
	}
}

func TestRenderTypeCoverOverridesProps(t *testing.T) {
	cfg := gridConfig()
	cfg.Props.Card = "poster-v"
	cfg.Props.Ratio = "3-4"
	cfg.Context.TypeID = 8
	cfg.Props.Type = 0
	cfg.Resolvers.Cover = func(id int) *TypeCover {
		if id != 8 {
			t.Fatalf("cover resolver got id %d, want 8", id)
		}
		return &TypeCover{Ratio: "16-9", Orient: OrientHorizontal}
	}
	out := render(t, cfg)
	if !strings.Contains(out, `class="bili-grid pb-actor-list pb-cover pb-cover--poster-h pb-cover--ratio-16-9 pb-cover--landscape"`) {
		t.Fatalf("type cover override not applied: %q", out)
	}
}

func TestRenderNoCoverOverrideWhenTypeZero(t *testing.T) {
	cfg := gridConfig()
	cfg.Context.TypeID = 0
	called := false
	cfg.Resolvers.Cover = func(id int) *TypeCover {
		called = true
		return &TypeCover{Ratio: "16-9", Orient: OrientHorizontal}
	}
	out := render(t, cfg)
	if called {
		t.Fatalf("cover resolver must not be called when type_id is 0")
	}
	if !strings.Contains(out, `pb-cover pb-cover--poster-h pb-cover--landscape"`) {
		t.Fatalf("default cover classes expected when no type cover: %q", out)
	}
}

// ---- render: paging footer ---------------------------------------------------

func TestRenderPagingFooter(t *testing.T) {
	cfg := gridConfig()
	cfg.Props.Paging = true
	cfg.Resolvers.Paging = stubPaging()
	out := render(t, cfg)
	if !strings.Contains(out, `<nav class="pb-paging"></nav>`) {
		t.Fatalf("paging footer not rendered: %q", out)
	}
}

func TestRenderNoPagingFooterWhenPagingOff(t *testing.T) {
	cfg := gridConfig()
	cfg.Resolvers.Paging = stubPaging()
	out := render(t, cfg)
	if strings.Contains(out, `pb-paging`) {
		t.Fatalf("paging footer must not render when paging off: %q", out)
	}
}

// ---- render: empty state ------------------------------------------------------

func TestRenderEmptyStateDefault(t *testing.T) {
	cfg := DefaultConfig() // paging off, no items
	var got EmptyProps
	cfg.Resolvers = &Resolvers{Empty: recordEmpty(&got)}
	out := render(t, cfg)
	if !strings.Contains(out, `<div class="pb-empty-state"></div>`) {
		t.Fatalf("empty state not rendered: %q", out)
	}
	if got != (EmptyProps{Preset: "", Title: "暂无演员", TitleLang: "actor_empty_default"}) {
		t.Fatalf("empty props = %+v, want default empty state", got)
	}
	if strings.Contains(out, `data-component="actor_list"`) {
		t.Fatalf("grid must not render when list is empty: %q", out)
	}
}

func TestRenderEmptyStateFilter(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Paging = true
	var got EmptyProps
	cfg.Resolvers = &Resolvers{Empty: recordEmpty(&got)}
	out := render(t, cfg)
	if !strings.Contains(out, `<div class="pb-empty-state"></div>`) {
		t.Fatalf("empty state not rendered: %q", out)
	}
	if got != (EmptyProps{Preset: "filter", Title: "暂无符合条件的演员", TitleLang: "actor_empty_filter"}) {
		t.Fatalf("empty props = %+v, want filter empty state", got)
	}
}

// ---- render: degradation / negative -----------------------------------------

func TestRenderNilResolversYieldsEmptyCards(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Items = []Item{"a", "b"}
	out := render(t, cfg) // no resolvers
	if !strings.Contains(out, `data-component="actor_list"`) {
		t.Fatalf("grid must render even with nil card renderer: %q", out)
	}
	if strings.Contains(out, `pb-actor-card`) {
		t.Fatalf("nil card renderer must yield empty card content: %q", out)
	}
	if strings.Contains(out, `pb-paging`) || strings.Contains(out, `pb-empty-state`) {
		t.Fatalf("nil footer resolvers must yield no footer: %q", out)
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := gridConfig()
	cfg.Props.Paging = true
	cfg.Resolvers.Paging = stubPaging()
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, gridConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_actor(", "mac_paging(", "mac_type_cover(", "mac_url_"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
