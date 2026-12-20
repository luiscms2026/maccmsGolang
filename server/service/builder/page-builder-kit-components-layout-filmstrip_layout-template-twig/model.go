package filmstiplayout

import (
	"fmt"
	"io"
)

// Props is the typed filmstrip_layout props (component.json "props"). The only
// designer-facing prop is "type": the single vod category both the carousel
// and the list are anchored to (issue #1473 — same category keeps the cover
// ratio uniform across the surround layout).
type Props struct {
	// Type is the mid-1 category id. 0 means unset: Render falls back to the
	// first top-level vod category (Config.TopTypeID). Negative values are
	// invalid (allow_all is false, so a negative value is a data-loss signal).
	Type int `json:"type"`
}

// DefaultProps returns the component.json props default (type 0), mirroring
// fixtures/default.json.
func DefaultProps() Props { return Props{Type: 0} }

// Validate performs a strict schema check on the designer-facing props. type is
// a category id and must be >= 0; a negative value would be dropped by the
// compiler (`max(0, (int)$props['type'])`), so it is reported as an error
// rather than silently clamped.
func (p Props) Validate() error {
	if p.Type < 0 {
		return fmt.Errorf("filmstrip_layout: props.type must be >= 0, got %d", p.Type)
	}
	return nil
}

// Child is one slot child block (a slots.banner / slots.feed entry). The layout
// reads only the component id (for the feed dispatch) and the raw props "type"
// (for inheritance); every other prop is passed through to the child component
// unchanged.
type Child struct {
	// Component is the child component id ("vod_carousel" / "vod_list" /
	// "content_feed"); empty is equivalent to "vod_list" for a feed child.
	Component string `json:"component,omitempty"`
	// Props are the child's raw designer props.
	Props map[string]any `json:"props,omitempty"`
}

// ChildKind selects the child component to include (the v11 template's
// {% include %} target).
type ChildKind string

const (
	// KindCarousel is the vod_carousel include (banner slot).
	KindCarousel ChildKind = ChildCarousel
	// KindList is the vod_list include (feed slot default).
	KindList ChildKind = ChildList
	// KindFeed is the content_feed include (feed slot when component == content_feed).
	KindFeed ChildKind = ChildFeed
)

// ChildRenderer renders one child block via the matching child component
// (vod_carousel / vod_list / content_feed). It must write already-escaped HTML;
// filmstrip_layout injects the result verbatim. The child it receives has the
// inherited layout type already applied (see inheritType).
type ChildRenderer func(w io.Writer, kind ChildKind, c Child) error

// Resolvers bundles the SSR/shared concerns the template delegates to: the
// actual child component rendering. A nil Resolvers (or a nil Child) means the
// child components are unavailable, in which case each slot renders empty —
// exactly as the v11 template would for a slot with no children.
type Resolvers struct {
	// Child renders one child block. nil = render nothing for that child.
	Child ChildRenderer
}

// Config is the full render input for filmstrip_layout: the designer props,
// the resolved first top-level vod category id (the mac_type fallback), the
// banner/feed slot children, and the child renderer.
type Config struct {
	Props Props `json:"props"`

	// TopTypeID is the resolved first top-level vod category id (mac_type
	// {mid:1, parent:0, num:1, order:'asc', by:'sort'}).list[0].type_id, the
	// fallback when props.type is unset. 0 means no fallback is available (the
	// section then carries no data-pb-surround-type).
	TopTypeID int `json:"top_type_id,omitempty"`

	// Banner are the slots.banner children (vod_carousel).
	Banner []Child `json:"banner,omitempty"`
	// Feed are the slots.feed children (vod_list / content_feed).
	Feed []Child `json:"feed,omitempty"`

	// Resolvers delegates child rendering; nil is equivalent to empty slots.
	// It is not part of the JSON contract.
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the default props, no fallback type
// and no slot children.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}
