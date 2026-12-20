package filmstiplayout

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the filmstrip_layout template. The only dynamic value the component
// itself owns is LayoutType (an integer, rendered in attribute context where
// html/template escapes it); the child HTML is injected verbatim because each
// child component escapes its own output (the media_related_panel convention).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the template data model. Banner/Feed hold the pre-rendered child HTML
// (already escaped by each child component), in slot order.
type view struct {
	HasType    bool
	LayoutType int
	Banner     []template.HTML
	Feed       []template.HTML
}

// Render executes the filmstrip_layout template into w for cfg. It mirrors the
// v11 template: layout_type resolves props.type → first top-level vod category
// → 0, banner children are dispatched to vod_carousel and feed children to
// vod_list (or content_feed when the child's component is "content_feed"), each
// with type inheritance applied, and every child is rendered through the
// injected resolver. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	layoutType := resolveLayoutType(cfg)

	v := view{
		HasType:    layoutType > 0,
		LayoutType: layoutType,
	}
	for _, c := range cfg.Banner {
		v.Banner = append(v.Banner, renderChild(cfg.Resolvers, KindCarousel, inheritType(c, layoutType)))
	}
	for _, c := range cfg.Feed {
		kind := KindList
		if c.Component == ChildFeed {
			kind = KindFeed
		}
		v.Feed = append(v.Feed, renderChild(cfg.Resolvers, kind, inheritType(c, layoutType)))
	}
	return tmpl.Execute(w, v)
}

// resolveLayoutType mirrors the template's layout_type chain: props.type when
// positive, else the first top-level vod category (Config.TopTypeID), else 0.
func resolveLayoutType(cfg Config) int {
	if cfg.Props.Type > 0 {
		return cfg.Props.Type
	}
	if cfg.TopTypeID > 0 {
		return cfg.TopTypeID
	}
	return 0
}

// normalizeConfig clamps a negative props.type to 0 (the compiler's
// `max(0, (int)$props['type'])`) and ignores a negative fallback.
func normalizeConfig(cfg Config) Config {
	if cfg.Props.Type < 0 {
		cfg.Props.Type = 0
	}
	if cfg.TopTypeID < 0 {
		cfg.TopTypeID = 0
	}
	return cfg
}

// childInherits mirrors the template's inheritance test (template.twig):
// child_props.type is absent / 0 / "0" / null / "" → inherit the layout type.
// JSON numbers decode as float64, strings as string and null as nil; int/int64
// cover callers building Child directly in Go.
func childInherits(props map[string]any) bool {
	t, ok := props["type"]
	if !ok {
		return true
	}
	switch v := t.(type) {
	case nil:
		return true
	case string:
		return v == "" || v == "0"
	case int:
		return v == 0
	case int64:
		return v == 0
	case float64:
		return v == 0
	default:
		return false
	}
}

// inheritType applies the layout type to a child whose own type is
// unset/empty/zero (the template's `child_props|merge({type: layout_type})`).
// A child with an explicit non-zero type is returned unchanged. The input child
// is never mutated: the returned child owns a fresh props map.
func inheritType(c Child, layoutType int) Child {
	if !childInherits(c.Props) {
		return c
	}
	merged := make(map[string]any, len(c.Props)+1)
	for k, v := range c.Props {
		merged[k] = v
	}
	merged["type"] = layoutType
	return Child{Component: c.Component, Props: merged}
}

// renderChild renders one child via the resolver; a nil resolver or a renderer
// error yields empty output, mirroring a slot with no child (the template's
// `slots.banner|default([])` empty loop).
func renderChild(r *Resolvers, kind ChildKind, c Child) template.HTML {
	if r == nil || r.Child == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Child(&buf, kind, c); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
