package page

// ArtData is the public article-channel projection (page.data.arts), mirroring
// server/service/ssr/artpage.ArtData field-for-field (JSON names, omitempty
// tags) so the internal page API payload unmarshals verbatim.
type ArtData struct {
	SiteName string `json:"site_name,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Module   string `json:"module,omitempty"`

	// Channel home (index).
	HotItems    []ArtCard       `json:"hot_items,omitempty"`
	LatestItems []ArtCard       `json:"latest_items,omitempty"`
	TypeRoot    *ArtTypeRef     `json:"type_root,omitempty"`
	TypeItems   []ArtTypeItem   `json:"type_items,omitempty"`
	NovelFilter *ArtNovelFilter `json:"novel_filter,omitempty"`

	// Detail (show).
	Art      *ArtCard     `json:"art,omitempty"`
	Type     *ArtTypeRef  `json:"type,omitempty"`
	PrevNext *ArtPrevNext `json:"art_prevnext,omitempty"`
	Password *ArtPassword `json:"password,omitempty"`

	// Read (page).
	ReadPage *ArtReadPage `json:"read_page,omitempty"`
	Param    *ArtParam    `json:"param,omitempty"`
	Popedom  *int         `json:"popedom,omitempty"`

	Alternates []ArtAlternate `json:"alternates,omitempty"`
}

// ArtAlternate is one hreflang alternate link.
type ArtAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// ArtCard is one article list/detail projection.
type ArtCard struct {
	ID              int64    `json:"id"`
	TypeID          int64    `json:"type_id"`
	TypeID1         int64    `json:"type_id_1,omitempty"`
	Name            string   `json:"name"`
	NameFallback    bool     `json:"name_fallback,omitempty"`
	Sub             string   `json:"sub,omitempty"`
	SubFallback     bool     `json:"sub_fallback,omitempty"`
	En              string   `json:"en,omitempty"`
	Letter          string   `json:"letter,omitempty"`
	Author          string   `json:"author,omitempty"`
	Pic             string   `json:"pic,omitempty"`
	PicThumb        string   `json:"pic_thumb,omitempty"`
	Remarks         string   `json:"remarks,omitempty"`
	RemarksFallback bool     `json:"remarks_fallback,omitempty"`
	Blurb           string   `json:"blurb,omitempty"`
	BlurbFallback   bool     `json:"blurb_fallback,omitempty"`
	Score           float64  `json:"score,omitempty"`
	Hits            int64    `json:"hits,omitempty"`
	HitsDay         int64    `json:"hits_day,omitempty"`
	HitsWeek        int64    `json:"hits_week,omitempty"`
	HitsMonth       int64    `json:"hits_month,omitempty"`
	PageCount       int      `json:"page_count,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
	LatestChapter   string   `json:"latest_chapter,omitempty"`
	Classes         []string `json:"classes,omitempty"`
	URL             string   `json:"url,omitempty"`

	PicSlide         string        `json:"pic_slide,omitempty"`
	Color            string        `json:"color,omitempty"`
	SourceName       string        `json:"source_name,omitempty"`
	JumpURL          string        `json:"jump_url,omitempty"`
	Tags             []string      `json:"tags,omitempty"`
	AccessRestricted bool          `json:"access_restricted,omitempty"`
	Up               int64         `json:"up,omitempty"`
	Down             int64         `json:"down,omitempty"`
	ScoreNum         int64         `json:"score_num,omitempty"`
	PurchasePoints   int64         `json:"purchase_points,omitempty"`
	Pages            []ArtPageMeta `json:"pages,omitempty"`
}

// ArtPageMeta is one read-page TOC entry.
type ArtPageMeta struct {
	Page          int    `json:"page"`
	Title         string `json:"title"`
	TitleFallback bool   `json:"title_fallback,omitempty"`
}

// ArtTypeRef is the category reference.
type ArtTypeRef struct {
	ID           int64  `json:"id"`
	En           string `json:"en,omitempty"`
	Name         string `json:"name"`
	NameFallback bool   `json:"name_fallback,omitempty"`
	URL          string `json:"url,omitempty"`
}

// ArtTypeItem is one channel-home category chip.
type ArtTypeItem struct {
	ID    int64     `json:"id"`
	En    string    `json:"en,omitempty"`
	Name  string    `json:"name"`
	URL   string    `json:"url,omitempty"`
	Items []ArtCard `json:"items,omitempty"`
}

// ArtNovelFilter is the channel-home filter state.
type ArtNovelFilter struct {
	Tid  int    `json:"tid"`
	Sub  int    `json:"sub"`
	By   string `json:"by"`
	Page int    `json:"page"`
}

// ArtPrevNext is the same-category prev/next article.
type ArtPrevNext struct {
	Prev *ArtNav `json:"prev,omitempty"`
	Next *ArtNav `json:"next,omitempty"`
}

// ArtNav is one prev/next navigation entry.
type ArtNav struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// ArtPassword is the detail password-wall state.
type ArtPassword struct {
	Pending bool   `json:"pending"`
	URL     string `json:"url,omitempty"`
	Text    string `json:"text,omitempty"`
}

// ArtReadPage is the single-page read view.
type ArtReadPage struct {
	Page            int    `json:"page"`
	PageCount       int    `json:"page_count"`
	Title           string `json:"title"`
	TitleFallback   bool   `json:"title_fallback,omitempty"`
	Note            string `json:"note,omitempty"`
	Content         string `json:"content,omitempty"`
	ContentFallback bool   `json:"content_fallback,omitempty"`
	Restricted      bool   `json:"restricted"`
	Prev            *int   `json:"prev,omitempty"`
	Next            *int   `json:"next,omitempty"`
}

// ArtParam is the read-page request param echo.
type ArtParam struct {
	ID   int64 `json:"id"`
	Page int   `json:"page"`
}
