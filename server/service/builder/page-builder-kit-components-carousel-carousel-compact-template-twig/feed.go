package carouselcompact

// Item is the subset of the mac_pb_feed feed row that the carousel-compact
// template consumes: the display name (alt/title/label), the cover image URL
// and the content URL. The full v11 feed row
// (PageBuilderPbFeed::normalizeList) also carries pic_wide, blurb, class,
// remarks and bind; those fields are unused by this component and are not
// carried here.
type Item struct {
	// Name is the content title (v11 row.name), used for alt, data-title and
	// the footer label.
	Name string
	// Pic is the resolved cover image URL (v11 mac_url_img(row.pic)).
	Pic string
	// URL is the content detail/play URL (v11 row.url).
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
// It returns nil when the type has no configured cover (follow the component's
// own frame). A nil CoverResolver means "no cover data available": vod slides
// then never get the vertical orientation (only manga/art slides do).
type CoverResolver func(typeID int) *Cover

// FeedQuery mirrors the mac_pb_feed args (v11 PageBuilderPbFeed::fetch($args)).
type FeedQuery struct {
	Bind string // vod|manga|art
	Num  int    // item count
	By   string // sort key
	Type int    // category filter, 0 = all
}

// FeedResult mirrors the mac_pb_feed return ({list, bind, total}).
type FeedResult struct {
	List  []Item
	Bind  string
	Total int
}
