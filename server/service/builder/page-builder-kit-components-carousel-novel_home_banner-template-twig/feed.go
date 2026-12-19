package novelhomebanner

// Item is the subset of the mac_pb_feed feed row that the novel_home_banner
// template consumes: the display name, the content URL, the cover image and the
// plain-text blurb. The full v11 feed row (PageBuilderPbFeed::normalizeList)
// also carries pic_wide, type_id, class, remarks and bind; those fields are
// unused by this component and are not carried here.
//
// Pic is handed to the template as-is from the feed row: the actual image-URL
// rewrite (mac_url_img) is the shared SSR concern and is applied by the caller
// before Render. Blurb is already plain text (v11 DisplayText::plain); the
// template slices it directly without striptags.
type Item struct {
	// Name is the content title (v11 row.name), used for alt and the title.
	Name string
	// Pic is the resolved cover image URL (v11 mac_url_img(row.pic)).
	Pic string
	// URL is the content detail/play URL (v11 row.url).
	URL string
	// Blurb is the plain-text summary (v11 row.blurb), truncated to 42 runes at
	// render time (v11 `a.blurb|slice(0, 42)` with a trailing "…" when longer).
	Blurb string
}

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
