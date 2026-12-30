package websitepage

// WebsiteData is the page.data.websites payload. It mirrors the v11 web
// controller data arrays (app/web/controller/Website.php index/show); W07 maps
// it into resolve.PageData.Websites. Text is untrusted input.
type WebsiteData struct {
	SiteName string `json:"site_name,omitempty"`
	Lang     string `json:"lang,omitempty"`

	ListQuery  map[string]string `json:"list_query,omitempty"`
	Pagination WebsitePagination `json:"pagination"`
	Items      []WebsiteCard     `json:"items,omitempty"`

	Website *WebsiteCard `json:"website,omitempty"`

	Alternates []WebsiteAlternate `json:"alternates,omitempty"`
}

// WebsitePagination is the list pagination.
type WebsitePagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

// WebsiteAlternate is one hreflang alternate.
type WebsiteAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// WebsiteCard is the public website list/detail projection. URL is
// server-generated.
type WebsiteCard struct {
	ID           int64   `json:"id"`
	TypeID       int64   `json:"type_id,omitempty"`
	TypeID1      int64   `json:"type_id_1,omitempty"`
	Name         string  `json:"name"`
	NameFallback bool    `json:"name_fallback,omitempty"`
	Sub          string  `json:"sub,omitempty"`
	SubFallback  bool    `json:"sub_fallback,omitempty"`
	En           string  `json:"en,omitempty"`
	Letter       string  `json:"letter,omitempty"`
	Color        string  `json:"color,omitempty"`
	Pic          string  `json:"pic,omitempty"`
	Area         string  `json:"area,omitempty"`
	Lang         string  `json:"lang,omitempty"`
	Score        float64 `json:"score,omitempty"`
	Hits         int64   `json:"hits,omitempty"`
	HitsDay      int64   `json:"hits_day,omitempty"`
	HitsWeek     int64   `json:"hits_week,omitempty"`
	HitsMonth    int64   `json:"hits_month,omitempty"`
	UpdatedAt    string  `json:"updated_at,omitempty"`
	URL          string  `json:"url,omitempty"`

	// Detail-only.
	JumpURL         string   `json:"jump_url,omitempty"`
	PicScreenshot   []string `json:"pic_screenshot,omitempty"`
	Logo            string   `json:"logo,omitempty"`
	Remarks         string   `json:"remarks,omitempty"`
	Blurb           string   `json:"blurb,omitempty"`
	BlurbFallback   bool     `json:"blurb_fallback,omitempty"`
	Content         string   `json:"content,omitempty"`
	ContentFallback bool     `json:"content_fallback,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Classes         []string `json:"classes,omitempty"`
	Up              int64    `json:"up,omitempty"`
	Down            int64    `json:"down,omitempty"`
	ScoreNum        int64    `json:"score_num,omitempty"`
}

// ListResult is the paginated website list result.
type ListResult struct {
	Items   []WebsiteCard
	Total   int64
	Page    int
	PerPage int
}
