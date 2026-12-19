package mediarelatedpanel

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

// helpers ---------------------------------------------------------------------

func renderResolvers(t *testing.T, p Props, s Subject, items []Item, r *Resolvers) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, p, s, items, r); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

func renderItems(t *testing.T, p Props, items []Item) string {
	t.Helper()
	return renderResolvers(t, p, Subject{TypeID: 5}, items, &Resolvers{
		Card: stubCard(nil, nil),
	})
}

// stubCard returns a CardRenderer that writes a marker article. When kindOut or
// optsOut is non-nil it records the first invocation's kind/opts.
func stubCard(kindOut *CardKind, optsOut *CardOpts) CardRenderer {
	return func(w io.Writer, kind CardKind, item Item, opts CardOpts) error {
		if kindOut != nil {
			*kindOut = kind
		}
		if optsOut != nil {
			*optsOut = opts
		}
		_, err := fmt.Fprintf(w, `<article class="stub" data-kind="%s">%s</article>`, kind, item)
		return err
	}
}

func stubEmpty() EmptyRenderer {
	return func(w io.Writer) error {
		_, err := io.WriteString(w, `<div class="pb-empty-state">暂无内容</div>`)
		return err
	}
}

func strs() []Item { return []Item{"a", "b", "c"} }

// schema ----------------------------------------------------------------------

func TestSchema(t *testing.T) {
	s := Schema()
	if len(s) != 12 {
		t.Fatalf("Schema() has %d props, want 12", len(s))
	}
	bind, ok := s["bind"]
	if !ok || bind.Type != "enum" || bind.Trait != "bind" {
		t.Fatalf("bind schema = %+v, want enum/bind", bind)
	}
	if len(bind.Values) != 3 || bind.Values[0] != "vod" || bind.Values[1] != "art" || bind.Values[2] != "manga" {
		t.Fatalf("bind values = %v, want [vod art manga]", bind.Values)
	}
	num, ok := s["num"]
	if !ok || num.Type != "number" || num.Trait != "count" {
		t.Fatalf("num schema = %+v, want number/count", num)
	}
	if num.Min == nil || *num.Min != 4 || num.Max == nil || *num.Max != 24 {
		t.Fatalf("num bounds = min %v max %v, want 4/24", num.Min, num.Max)
	}
	typ, ok := s["type"]
	if !ok || typ.Type != "category" || typ.Trait != "category" || typ.Mid != 1 {
		t.Fatalf("type schema = %+v, want category/category/mid 1", typ)
	}
	for _, prop := range []string{"title", "title_lang", "ratio"} {
		if got, ok := s[prop]; !ok || got.Type != "string" {
			t.Fatalf("%s schema = %+v, want string", prop, got)
		}
	}
	for _, prop := range []string{"relation", "row_compact"} {
		if got, ok := s[prop]; !ok || got.Type != "boolean" {
			t.Fatalf("%s schema = %+v, want boolean", prop, got)
		}
	}
	if _, ok := s["text_only"]; ok {
		t.Fatalf("text_only must not be in Schema() (not declared in component.json)")
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "media_related_panel" {
		t.Fatalf("ID = %q, want media_related_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_media_related_panel" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" {
		t.Fatalf("category/kind = %q/%q, want detail/detail", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	if len(m.PageTypes) != 2 || m.PageTypes[0] != "detail" || m.PageTypes[1] != "play" {
		t.Fatalf("pageTypes = %v, want [detail play]", m.PageTypes)
	}
	if len(m.Props) != 12 {
		t.Fatalf("meta props = %d, want 12", len(m.Props))
	}
}

func TestDefaultProps(t *testing.T) {
	p := DefaultProps()
	want := Props{
		Title: "相关推荐", TitleLang: "string_xgtj", Num: 10, Relation: true,
		Bind: "vod", Type: 0, Layout: "grid", Context: "detail", By: "hits",
		Card: "poster-h", Ratio: "default", RowCompact: false, TextOnly: false,
	}
	if p != want {
		t.Fatalf("DefaultProps() = %+v, want %+v", p, want)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps() invalid: %v", err)
	}
}

// validate / normalize --------------------------------------------------------

func TestValidate(t *testing.T) {
	cases := []struct {
		name  string
		tweak func(*Props)
		want  bool
	}{
		{"default valid", func(*Props) {}, true},
		{"art rows valid", func(p *Props) {
			p.Bind = "art"
			p.Type = 3
			p.Num = 12
			p.By = "score"
			p.Layout = "rows"
			p.Context = "play"
			p.Card = "poster-v"
		}, true},
		{"type current valid", func(p *Props) { p.Type = "current" }, true},
		{"unknown bind", func(p *Props) { p.Bind = "foo" }, false},
		{"unknown by", func(p *Props) { p.By = "bogus" }, false},
		{"unknown layout", func(p *Props) { p.Layout = "masonry" }, false},
		{"unknown context", func(p *Props) { p.Context = "home" }, false},
		{"unknown card", func(p *Props) { p.Card = "wide" }, false},
		{"num below min", func(p *Props) { p.Num = 3 }, false},
		{"num above max", func(p *Props) { p.Num = 25 }, false},
		{"negative type", func(p *Props) { p.Type = -1 }, false},
		{"unknown type string", func(p *Props) { p.Type = "bogus" }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := DefaultProps()
			c.tweak(&p)
			err := p.Validate()
			if c.want && err != nil {
				t.Fatalf("Validate() = %v, want nil (props %+v)", err, p)
			}
			if !c.want && err == nil {
				t.Fatalf("Validate() = nil, want error for %+v", p)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	cases := []struct {
		name  string
		tweak func(*Props)
		want  func(*Props)
	}{
		{"defaults unchanged", func(*Props) {}, func(*Props) {}},
		{"unknown bind falls back to vod", func(p *Props) { p.Bind = "foo" }, func(*Props) {}},
		{"unknown by falls back to hits", func(p *Props) { p.By = "bogus" }, func(*Props) {}},
		{"num below min uses default 10", func(p *Props) { p.Num = 0 }, func(*Props) {}},
		{"num above max clamps to 24", func(p *Props) { p.Num = 100 }, func(p *Props) { p.Num = 24 }},
		{"art with empty layout defaults to rows", func(p *Props) { p.Bind = "art"; p.Layout = "" }, func(p *Props) { p.Bind = "art"; p.Layout = "rows" }},
		{"vod with empty layout defaults to grid", func(p *Props) { p.Layout = "" }, func(*Props) {}},
		{"explicit grid preserved on art", func(p *Props) { p.Bind = "art"; p.Layout = "grid" }, func(p *Props) { p.Bind = "art"; p.Layout = "grid" }},
		{"type current preserved", func(p *Props) { p.Type = "current" }, func(p *Props) { p.Type = "current" }},
		{"type numeric string coerced", func(p *Props) { p.Type = "7" }, func(p *Props) { p.Type = 7 }},
		{"negative type raised to 0", func(p *Props) { p.Type = -1 }, func(*Props) {}},
		{"empty title uses default", func(p *Props) { p.Title = "  " }, func(*Props) {}},
		{"unknown context falls back to detail", func(p *Props) { p.Context = "bogus" }, func(*Props) {}},
		{"unknown card falls back to poster-h", func(p *Props) { p.Card = "bogus" }, func(*Props) {}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := DefaultProps()
			c.tweak(&in)
			got := in.Normalize()
			want := DefaultProps()
			c.want(&want)
			if got != want {
				t.Fatalf("Normalize() = %+v, want %+v", got, want)
			}
		})
	}
}

// query -----------------------------------------------------------------------

func TestQueryPlayContext(t *testing.T) {
	s := Subject{TypeID: 5, VodID: 100, VodRelVod: "rel-v"}
	p := DefaultProps()
	p.Context = "play"
	args := p.Query(s)
	if args.Bind != "vod" || args.Num != 10 || args.Order != "desc" || args.By != "hits" {
		t.Fatalf("base args = %+v", args)
	}
	if args.Type != 5 || args.Not != 100 || args.Rel != "" {
		t.Fatalf("play args = %+v, want type 5 / not 100 / no rel", args)
	}
}

func TestQueryRelationRel(t *testing.T) {
	s := Subject{TypeID: 5, VodID: 100, VodRelVod: "rel-v"}
	args := DefaultProps().Query(s)
	if args.Rel != "rel-v" || args.Not != 100 || args.Type != 0 {
		t.Fatalf("relation args = %+v, want rel rel-v / not 100 / type 0", args)
	}
}

func TestQueryRelationType(t *testing.T) {
	s := Subject{TypeID: 5, VodID: 100} // no rel key
	args := DefaultProps().Query(s)
	if args.Rel != "" || args.Not != 100 || args.Type != 5 {
		t.Fatalf("relation type args = %+v, want rel '' / not 100 / type 5", args)
	}
}

func TestQueryFallbackType(t *testing.T) {
	s := Subject{TypeID: 5, VodID: 100}
	// relation=false -> fallback to the prop's category filter (0 follows subject).
	p := DefaultProps()
	p.Relation = false
	args := p.Query(s)
	if args.Rel != "" || args.Not != 0 || args.Type != 5 {
		t.Fatalf("fallback args = %+v, want no rel/not, type 5 (follow subject)", args)
	}
	// explicit positive id wins.
	p.Type = 7
	args = p.Query(s)
	if args.Type != 7 {
		t.Fatalf("explicit type args.Type = %d, want 7", args.Type)
	}
	// "current" follows the subject.
	p.Type = "current"
	args = p.Query(s)
	if args.Type != 5 {
		t.Fatalf("current type args.Type = %d, want 5", args.Type)
	}
}

func TestQueryArtMangaBind(t *testing.T) {
	s := Subject{TypeID: 9, ArtID: 200, ArtRelArt: "rel-a", MangaID: 300, MangaRelManga: "rel-m"}
	art := DefaultProps()
	art.Bind = "art"
	args := art.Query(s)
	if args.Bind != "art" || args.Rel != "rel-a" || args.Not != 200 {
		t.Fatalf("art args = %+v, want bind art / rel rel-a / not 200", args)
	}
	manga := DefaultProps()
	manga.Bind = "manga"
	args = manga.Query(s)
	if args.Bind != "manga" || args.Rel != "rel-m" || args.Not != 300 {
		t.Fatalf("manga args = %+v, want bind manga / rel rel-m / not 300", args)
	}
}

// render ----------------------------------------------------------------------

func TestRenderVodGrid(t *testing.T) {
	out := renderItems(t, DefaultProps(), strs())
	for _, want := range []string{
		`<section class="media-panel media-panel--cinema pb-media-related pb-media-related--detail pb-media-related--vod pb-media-related--grid`,
		`id="media-related"`,
		`data-component="media_related_panel"`,
		`<h2 class="media-panel__title">相关推荐</h2>`,
		`<div class="bili-grid bili-grid--related pb-media-related__grid" role="list">`,
		`data-kind="vod_card"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if got := strings.Count(out, `role="listitem"`); got != 3 {
		t.Errorf("listitem count = %d, want 3:\n%s", got, out)
	}
	if got := strings.Count(out, `<div class="pb-media-related__item" role="listitem">`); got != 3 {
		t.Errorf("item wrapper count = %d, want 3:\n%s", got, out)
	}
	if strings.Contains(out, "pb-media-related__empty") {
		t.Errorf("non-empty list must not render empty state:\n%s", out)
	}
}

func TestRenderMangaGrid(t *testing.T) {
	p := DefaultProps()
	p.Bind = "manga"
	out := renderItems(t, p, strs())
	if !strings.Contains(out, `bili-grid bili-grid--related bili-grid--poster pb-media-related__grid`) {
		t.Errorf("manga container class missing:\n%s", out)
	}
	if !strings.Contains(out, `data-kind="manga_card"`) {
		t.Errorf("manga card kind missing:\n%s", out)
	}
}

func TestRenderArtRows(t *testing.T) {
	var kind CardKind
	var opts CardOpts
	p := DefaultProps()
	p.Bind = "art"
	p.Layout = "rows"
	p.RowCompact = true
	p.TextOnly = true
	out := renderResolvers(t, p, Subject{TypeID: 5}, strs(), &Resolvers{
		Card: stubCard(&kind, &opts),
	})
	if kind != CardArt {
		t.Fatalf("card kind = %q, want %q", kind, CardArt)
	}
	if !opts.Compact || !opts.TextOnly {
		t.Fatalf("art row opts = %+v, want compact/text_only true", opts)
	}
	if !strings.Contains(out, `rows--art-related rows--art-text pb-media-related__rows`) {
		t.Errorf("art rows container class missing:\n%s", out)
	}
	if !strings.Contains(out, `data-kind="art_row"`) {
		t.Errorf("art row card kind missing:\n%s", out)
	}
}

func TestRenderArtGridUsesVodCard(t *testing.T) {
	// v11 quirk: art with layout==grid falls through to the vod_card branch.
	p := DefaultProps()
	p.Bind = "art"
	p.Layout = "grid"
	out := renderItems(t, p, strs())
	if !strings.Contains(out, `bili-grid bili-grid--related pb-media-related__grid`) {
		t.Errorf("art grid container class missing:\n%s", out)
	}
	if !strings.Contains(out, `data-kind="vod_card"`) {
		t.Errorf("art grid must use vod_card:\n%s", out)
	}
	if strings.Contains(out, `data-kind="art_row"`) {
		t.Errorf("art grid must not use art_row:\n%s", out)
	}
}

func TestRenderPlayContext(t *testing.T) {
	p := DefaultProps()
	p.Context = "play"
	out := renderItems(t, p, strs())
	if !strings.Contains(out, `bili-grid bili-grid--related bili-grid--play pb-media-related__grid`) {
		t.Errorf("play container class missing:\n%s", out)
	}
}

func TestRenderEmpty(t *testing.T) {
	out := renderResolvers(t, DefaultProps(), Subject{TypeID: 5}, nil, &Resolvers{
		Empty: stubEmpty(),
	})
	if !strings.Contains(out, `<div class="pb-media-related__empty">`) {
		t.Errorf("empty wrapper missing:\n%s", out)
	}
	if !strings.Contains(out, `class="pb-empty-state"`) {
		t.Errorf("empty state content missing:\n%s", out)
	}
	if strings.Contains(out, `role="listitem"`) {
		t.Errorf("empty list must not render items:\n%s", out)
	}
}

func TestRenderEmptyWithoutResolver(t *testing.T) {
	out := renderResolvers(t, DefaultProps(), Subject{TypeID: 5}, nil, nil)
	if !strings.Contains(out, `<div class="pb-media-related__empty"></div>`) {
		t.Errorf("empty wrapper (no resolver) missing:\n%s", out)
	}
}

func TestRenderTitleDataLang(t *testing.T) {
	known := func(title, lang string) bool { return lang == "string_xgtj" }
	out := renderResolvers(t, DefaultProps(), Subject{TypeID: 5}, strs(), &Resolvers{
		Card:      stubCard(nil, nil),
		LangKnown: known,
	})
	if !strings.Contains(out, `data-lang="string_xgtj"`) {
		t.Errorf("known title lang must emit data-lang:\n%s", out)
	}
	// Unknown lang key -> no data-lang.
	p := DefaultProps()
	p.TitleLang = "string_unknown"
	out = renderResolvers(t, p, Subject{TypeID: 5}, strs(), &Resolvers{
		Card:      stubCard(nil, nil),
		LangKnown: known,
	})
	if strings.Contains(out, `data-lang=`) {
		t.Errorf("unknown title lang must not emit data-lang:\n%s", out)
	}
}

func TestRenderCover(t *testing.T) {
	// Horizontal category cover (16-9) -> poster-h + ratio class + landscape,
	// no inline style (known token).
	cover := func(typeID int) *TypeCover {
		return &TypeCover{Ratio: "16-9", W: 16, H: 9, Orient: OrientHorizontal}
	}
	out := renderResolvers(t, DefaultProps(), Subject{TypeID: 5}, strs(), &Resolvers{
		Card:  stubCard(nil, nil),
		Cover: cover,
	})
	for _, want := range []string{"pb-cover--poster-h", "pb-cover--ratio-16-9", "pb-cover--landscape"} {
		if !strings.Contains(out, want) {
			t.Errorf("cover output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "style=") {
		t.Errorf("known ratio must not emit inline style:\n%s", out)
	}

	// Vertical custom ratio -> poster-v + inline style, no ratio class.
	cover = func(typeID int) *TypeCover {
		return &TypeCover{Ratio: "5-7", W: 5, H: 7, Orient: OrientVertical}
	}
	out = renderResolvers(t, DefaultProps(), Subject{TypeID: 5}, strs(), &Resolvers{
		Card:  stubCard(nil, nil),
		Cover: cover,
	})
	if !strings.Contains(out, "pb-cover--poster-v") {
		t.Errorf("vertical cover must use poster-v:\n%s", out)
	}
	if !strings.Contains(out, `style="--pb-cover-ratio: 5 / 7"`) {
		t.Errorf("custom ratio inline style missing:\n%s", out)
	}
	if strings.Contains(out, "pb-cover--ratio-5-7") {
		t.Errorf("custom ratio must not emit a ratio class:\n%s", out)
	}
}

func TestRenderNoCoverUsesProps(t *testing.T) {
	// Default card/ratio: poster-h + default ratio -> landscape, no style.
	out := renderItems(t, DefaultProps(), strs())
	if !strings.Contains(out, "pb-cover--poster-h pb-cover--landscape") {
		t.Errorf("default cover class missing:\n%s", out)
	}
	if strings.Contains(out, "style=") {
		t.Errorf("default ratio must not emit inline style:\n%s", out)
	}
}

func TestRenderNilCardRendersEmptyWrappers(t *testing.T) {
	out := renderResolvers(t, DefaultProps(), Subject{TypeID: 5}, strs(), nil)
	if got := strings.Count(out, `<div class="pb-media-related__item" role="listitem"></div>`); got != 3 {
		t.Errorf("empty item wrapper count = %d, want 3:\n%s", got, out)
	}
}

func TestRenderEscapesTitle(t *testing.T) {
	p := DefaultProps()
	p.Title = `<script>alert('x')</script>`
	p.TitleLang = `x" onmouseover="y`
	out := renderResolvers(t, p, Subject{TypeID: 5}, strs(), &Resolvers{
		Card:      stubCard(nil, nil),
		LangKnown: func(string, string) bool { return true },
	})
	if strings.Contains(out, "<script>") {
		t.Errorf("title not escaped, raw <script> present:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("title not HTML-escaped:\n%s", out)
	}
	if strings.Contains(out, `onmouseover="`) {
		t.Errorf("title_lang not attribute-escaped:\n%s", out)
	}
	if !strings.Contains(out, "&#34;") {
		t.Errorf("title_lang quotes not escaped:\n%s", out)
	}
}
