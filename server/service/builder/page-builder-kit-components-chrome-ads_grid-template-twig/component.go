package adsgrid

import (
	"fmt"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	// ComponentID is the component id ("ads_grid").
	ComponentID = "ads_grid"
	// LabelKey is the admin i18n key for the component label
	// (component.json label_key).
	LabelKey = "admin/themedesign/pb_block_ads_grid"
	// Category is the component category (component.json category).
	Category = "chrome"
	// Kind is the component kind (component.json kind).
	Kind = "content"
	// StyleMode is the component style mode (component.json styleMode).
	StyleMode = "component"
	// AssetCSS is the component stylesheet filename (component.json assets.css).
	AssetCSS = "style.css"
	// AssetJS is the component script filename (component.json assets.js).
	AssetJS = "script.js"
)

// variant values (component.json props.variant.options).
const (
	// VariantDefault is the default grid layout.
	VariantDefault = "default"
	// VariantSplash is the np2 splash ten-slot layout.
	VariantSplash = "splash"
)

// VariantValues are the allowed variant options, in declaration order.
var VariantValues = []string{VariantDefault, VariantSplash}

// maxItems mirrors the template's `items|slice(0, 10)`: only the first ten
// items are iterated.
const maxItems = 10

// Item is one ads_grid slot, mirroring component.json props.items elements and
// the template's per-item reads (id/label/lang/href/cover). Href and Cover are
// the designer-supplied values; empty hrefs are resolved at render time (route
// key by id, or splash feed), and bare covers go through the image resolver.
type Item struct {
	// ID is the slot id, used to derive the default route when href is empty.
	ID string `json:"id"`
	// Label is the slot caption (alt text and caption; truncated to 4 runes
	// for non-splash layouts when longer).
	Label string `json:"label"`
	// Lang is an optional i18n key (only the built-in example slots carry it),
	// used for the data-lang attribute (v11 item.lang).
	Lang string `json:"lang,omitempty"`
	// Href is the slot target; "" or "/" resolves from ID (or the splash feed).
	Href string `json:"href"`
	// Cover is the tile image source; "" renders a colour tile only.
	Cover string `json:"cover"`
}

// Props is the typed props for ads_grid, mirroring component.json props plus
// its defaults.
type Props struct {
	// Variant selects the layout: default|splash (default default).
	Variant string `json:"variant"`
	// Items is the slot list. nil means "unset" (the template falls back to the
	// ten built-in example slots); an empty non-nil slice means "explicitly
	// empty" (renders nothing, or the splash fallback partial in splash mode).
	Items []Item `json:"items,omitempty"`
}

// DefaultItems mirrors component.json props.items.default: the ten fixed slots
// with the designer-side placeholder covers.
var DefaultItems = []Item{
	{ID: "ad_vip", Label: "会员福利", Href: "", Cover: "/upload/images/20260824-1/ec798fdebb7e11fce71abd4a0f85135a.jpg"},
	{ID: "ad_hot", Label: "热播推荐", Href: "", Cover: "/upload/images/20260816-1/f92f968e8462ea96e0ac7a3bd7b7eb5f.jpg"},
	{ID: "ad_new", Label: "新片速递", Href: "", Cover: "/upload/images/20260816-1/fb53083c113cf64522a09a9067034f19.jpg"},
	{ID: "ad_rank", Label: "排行榜", Href: "", Cover: "/upload/images/20260816-1/c19344077e9658606e6b7d0933922f11.jpg"},
	{ID: "ad_coin", Label: "充值有礼", Href: "", Cover: "/upload/images/20260824-1/43a021b33a25035b30c170d55db63b27.jpg"},
	{ID: "ad_topic", Label: "精选专题", Href: "", Cover: "/upload/images/20260825-1/4bc50c7e1671ba0b486b062ff414b560.jpg"},
	{ID: "ad_manga", Label: "漫画专区", Href: "", Cover: "/upload/art/20260303-1/a0c736c4564c367ce1604777b1ea0d1b.png"},
	{ID: "ad_novel", Label: "小说专区", Href: "", Cover: "/upload/art/20260303-1/eacbc602204dc0900686df5f7a8e11eb.png"},
	{ID: "ad_live", Label: "限时活动", Href: "", Cover: "/upload/images/20260824-1/469fc9a6f1e960af7c38ebea4d00d881.png"},
	{ID: "ad_more", Label: "更多精彩", Href: "", Cover: "/upload/images/20260822-1/17b61e4b1625f3f88079586e9b04560b.png"},
}

// ExampleItems mirrors the template's "items unset" fallback: the same ten
// slots with empty href/cover and the i18n lang keys attached. These are only
// used when items is nil (never when items is an explicit empty array).
var ExampleItems = []Item{
	{ID: "ad_vip", Label: "会员福利", Lang: "pb_ad_vip"},
	{ID: "ad_hot", Label: "热播推荐", Lang: "pb_ad_hot"},
	{ID: "ad_new", Label: "新片速递", Lang: "pb_ad_new"},
	{ID: "ad_rank", Label: "排行榜", Lang: "pb_ad_rank"},
	{ID: "ad_coin", Label: "充值有礼", Lang: "pb_ad_coin"},
	{ID: "ad_topic", Label: "精选专题", Lang: "pb_ad_topic"},
	{ID: "ad_manga", Label: "漫画专区", Lang: "pb_ad_manga"},
	{ID: "ad_novel", Label: "小说专区", Lang: "pb_ad_novel"},
	{ID: "ad_live", Label: "限时活动", Lang: "pb_ad_live"},
	{ID: "ad_more", Label: "更多精彩", Lang: "pb_ad_more"},
}

// DefaultProps returns the component defaults, mirroring component.json
// defaults (variant "default" + the designer-side DefaultItems).
func DefaultProps() Props {
	return Props{Variant: VariantDefault, Items: append([]Item(nil), DefaultItems...)}
}

// PropSchema is one component.json props entry. Only the fields the component
// definition and designer read are kept: type, trait, default and the select
// options (variant). The items default lives in DefaultItems, carried through
// the schema's Default for the designer catalog.
type PropSchema struct {
	Type    string   `json:"type"`              // string|array
	Trait   string   `json:"trait,omitempty"`   // select|ads_grid_items
	Default any      `json:"default,omitempty"` // variant: string; items: []Item
	Options []string `json:"options,omitempty"` // variant select options
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"variant": {Type: "string", Trait: "select", Default: VariantDefault, Options: VariantValues},
		"items":   {Type: "array", Trait: "ads_grid_items", Default: append([]Item(nil), DefaultItems...)},
	}
}

// Meta is the component.json-equivalent definition.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	StyleMode  string                `json:"style_mode"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	// Context mirrors component.json context.
	PageTypes []string `json:"page_types"`
	Requires  []string `json:"requires"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		Palette:    true,
		StyleMode:  StyleMode,
		PeerStyles: []string{},
		Assets:     map[string]string{"css": AssetCSS, "js": AssetJS},
		Props:      Schema(),
		PageTypes:  []string{"home", "list", "detail", "play", "member", "rank", "gbook"},
		Requires:   []string{"maccms"},
	}
}

// Validate performs a strict schema check. It returns an error for an unknown
// variant value — the props-schema half of the contract, the opposite of
// Normalize's silent coercion. Item structure is validated by the shared
// pagebuilder sanitizer (sanitizeAdsGridItems), out of this component's scope.
func (p Props) Validate() error {
	if !contains(VariantValues, p.Variant) {
		return fmt.Errorf("props.variant: %q not in %v", p.Variant, VariantValues)
	}
	return nil
}

// Normalize applies the render-time defaults, mirroring the v11 template's
// `props.variant|default('default')|trim`. Empty or unknown variant values fall
// back to "default"; whitespace is trimmed. Items are left untouched: nil means
// "unset" (render uses ExampleItems) and an empty slice means "explicitly
// empty", both of which are render-significant. It never returns an error — the
// strict counterpart is Validate.
func (p Props) Normalize() Props {
	p.Variant = normalizeVariant(p.Variant)
	return p
}

func normalizeVariant(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || !contains(VariantValues, v) {
		return VariantDefault
	}
	return v
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
