package vodcarousel

import "html/template"

// Item is the subset of the mac_pb_feed feed row that the vod_carousel
// template consumes: the display name, the content URL, the regular cover
// (pic), the wide cover (pic_wide) and the category id. The full v11 feed row
// (PageBuilderPbFeed::normalizeList) also carries blurb, class, remarks and
// bind; those fields are unused by this component and are not carried here.
//
// Pic/PicWide are handed to the template as-is from the feed row: the template
// compares them for the wide-image/orient rule and displays pic_wide when
// present, else pic. The actual image-URL rewrite (mac_url_img) is the shared
// SSR concern and is applied by the caller before Render.
type Item struct {
	// Name is the content title (v11 row.name), used for alt and caption.
	Name string
	// Pic is the regular cover (v11 row.pic).
	Pic string
	// PicWide is the wide cover (v11 row.pic_wide); empty when absent. When
	// non-empty and different from Pic it is used as the display image and
	// suppresses the orient detection.
	PicWide string
	// URL is the content detail/play URL (v11 row.url), also the fill-dedupe key.
	URL string
	// TypeID is the category id (v11 row.type_id), used for the vertical-cover
	// orientation detection on vod.
	TypeID int
}

// Cover is a category cover-ratio classification (v11 TypeCover::forType).
type Cover struct {
	// Orient is "h" (landscape, w > h) or "v" (portrait, w <= h including 1-1).
	Orient string
}

// Cover orientations (v11 TypeCover: w > h -> h, otherwise v).
const (
	OrientHorizontal = "h"
	OrientVertical   = "v"
)

// CoverResolver resolves the cover for a category type id (v11 mac_type_cover).
// It returns nil when the type has no configured cover. A nil CoverResolver
// means "no cover data available": vod slides then never get the vertical
// orientation (only manga/art slides do).
type CoverResolver func(typeID int) *Cover

// FeedQuery mirrors the mac_pb_feed args (v11 PageBuilderPbFeed::fetch($args)).
type FeedQuery struct {
	Bind  string // vod|manga|art
	Num   int    // item count
	By    string // sort key
	Type  int    // category filter, 0 = all
	Level string // recommend level; "" = omit (template's else branch)
}

// FeedResult mirrors the mac_pb_feed return ({list, bind, total}).
type FeedResult struct {
	List  []Item
	Bind  string
	Total int
}

// Plan is the feed plan the template derives from props. It mirrors the
// template's two mac_pb_feed calls: the primary pass (with the recommend level
// when non-empty) and, only when a level is in effect, the fill pass by
// fill_by used to top up under-filled recommend slots.
type Plan struct {
	Primary FeedQuery
	// Fill is nil when Level is empty (template.twig `{% if level != '' %}`).
	// After Normalize, Level is never empty, so Fill is set for normal props.
	Fill *FeedQuery
}

// Plan builds the feed plan for these props, using the normalized values.
func (p Props) Plan() Plan {
	p = p.Normalize()
	primary := FeedQuery{Bind: p.Bind, Num: p.Num, By: p.By, Type: p.Type, Level: p.Level}
	plan := Plan{Primary: primary}
	if p.Level != "" {
		fill := FeedQuery{Bind: p.Bind, Num: p.Num, By: p.FillBy, Type: p.Type}
		plan.Fill = &fill
	}
	return plan
}

// MergeFill reproduces the template's fill-and-dedupe: starting from the
// primary items, append fill items whose URL is non-empty and not already
// present (by URL) until num items are reached. It mirrors the template's
// `seen` accumulation exactly (primary URLs are seeded first; each appended
// fill item extends the seen set). It never mutates its inputs and returns a
// new slice.
func MergeFill(primary, fill []Item, num int) []Item {
	result := append([]Item(nil), primary...)
	seen := make(map[string]struct{}, len(primary))
	for _, it := range primary {
		seen[it.URL] = struct{}{}
	}
	for _, it := range fill {
		if len(result) >= num {
			break
		}
		if it.URL == "" {
			continue
		}
		if _, ok := seen[it.URL]; ok {
			continue
		}
		seen[it.URL] = struct{}{}
		result = append(result, it)
	}
	return result
}

// Slide is one carousel slide, mirroring the ad_interleave result shape the
// template iterates: {kind: 'item'|'ad', item?: row, ad?: adRow}.
type Slide struct {
	Kind string // SlideKindItem | SlideKindAd
	Item *Item  // set when Kind == SlideKindItem
	Ad   *Ad    // set when Kind == SlideKindAd
}

// Slide kinds.
const (
	SlideKindItem = "item"
	SlideKindAd   = "ad"
)

// Ad is one banner_swiper ad row (v11 ad_slot_rows('banner_swiper')), reduced
// to the fields the template reads. PicHTML is the pre-resolved ad
// <picture>/<img> HTML produced by the shared ad_pic_html helper (v11
// ThemeAdsService::rowHtml); the component slots it in verbatim exactly as the
// template's `ad_pic_html(...)|raw` does.
type Ad struct {
	// URL is the click target (v11 _ad.url), opened in a new tab.
	URL string
	// Note is the ad caption/title (v11 _ad.note); empty -> localized fallback
	// "轮播广告".
	Note string
	// PicHTML is the resolved ad picture HTML (safe, caller-supplied).
	PicHTML template.HTML
}

// SlideFromItem builds an item slide.
func SlideFromItem(it Item) Slide {
	return Slide{Kind: SlideKindItem, Item: &it}
}

// SlideFromAd builds an ad slide.
func SlideFromAd(ad Ad) Slide {
	return Slide{Kind: SlideKindAd, Ad: &ad}
}

// ItemSlides wraps items as item-only slides (the ad_interleave result when
// there are no ad rows).
func ItemSlides(items []Item) []Slide {
	slides := make([]Slide, 0, len(items))
	for _, it := range items {
		slides = append(slides, SlideFromItem(it))
	}
	return slides
}
