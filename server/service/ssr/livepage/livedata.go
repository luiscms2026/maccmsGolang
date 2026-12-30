package livepage

// LiveData is the page.data.lives payload. It mirrors the v11 web controller
// data arrays (app/web/controller/Live.php index/show); W07 maps it into
// resolve.PageData.Lives. Live has no multilingual support, so only the URL/
// canonical vary by language; the data is language-independent.
type LiveData struct {
	SiteName string `json:"site_name,omitempty"`
	Lang     string `json:"lang,omitempty"`

	// List view.
	LiveCategories []LiveCategory `json:"live_categories,omitempty"`
	CateID         int            `json:"cate_id,omitempty"`
	Items          []LiveCard     `json:"items,omitempty"`
	Pagination     LivePagination `json:"pagination"`

	// Detail view.
	Live     *LiveCard  `json:"live,omitempty"`
	Channels []LiveCard `json:"channels,omitempty"`

	Alternates []LiveAlternate `json:"alternates,omitempty"`
}

// LivePagination is the list pagination.
type LivePagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

// LiveAlternate is one hreflang alternate (live only ever emits the default
// language).
type LiveAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// LiveCard is the public live channel projection. URL is server-generated.
type LiveCard struct {
	ID        int64  `json:"id"`
	CateID    int64  `json:"cate_id,omitempty"`
	Name      string `json:"name"`
	Sub       string `json:"sub,omitempty"`
	En        string `json:"en,omitempty"`
	Pic       string `json:"pic,omitempty"`
	Blurb     string `json:"blurb,omitempty"`
	Hits      int64  `json:"hits,omitempty"`
	HitsDay   int64  `json:"hits_day,omitempty"`
	HitsWeek  int64  `json:"hits_week,omitempty"`
	HitsMonth int64  `json:"hits_month,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	URL       string `json:"url,omitempty"`

	// Detail-only.
	Content string    `json:"content,omitempty"`
	Urls    []LiveURL `json:"urls,omitempty"`
}

// LiveURL is one live stream line (v11 live_url).
type LiveURL struct {
	Sort     int    `json:"sort"`
	Quality  string `json:"quality,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	URL      string `json:"url"`
}

// LiveCategory is one enabled live category.
type LiveCategory struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	En   string `json:"en,omitempty"`
	Pic  string `json:"pic,omitempty"`
}

// ListResult is the paginated live list result.
type ListResult struct {
	Items   []LiveCard
	Total   int64
	Page    int
	PerPage int
}
