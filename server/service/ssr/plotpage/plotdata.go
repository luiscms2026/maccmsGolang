package plotpage

// PlotData is the page.data.plots payload (v11 Plot index/search/show).
type PlotData struct {
	SiteName string `json:"site_name,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Module   string `json:"module,omitempty"`

	ChannelBase string `json:"channel_base,omitempty"`
	Wd          string `json:"wd,omitempty"`

	Items      []PlotCard     `json:"items,omitempty"`
	Pagination PlotPagination `json:"pagination"`

	Vod  *PlotVod     `json:"vod,omitempty"`
	Type *PlotTypeRef `json:"type,omitempty"`

	Alternates []PlotAlternate `json:"alternates,omitempty"`
}

type PlotPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type PlotAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type PlotCard struct {
	ID        int64  `json:"id"`
	TypeID    int64  `json:"type_id,omitempty"`
	Name      string `json:"name"`
	Sub       string `json:"sub,omitempty"`
	En        string `json:"en,omitempty"`
	Pic       string `json:"pic,omitempty"`
	PicThumb  string `json:"pic_thumb,omitempty"`
	Blurb     string `json:"blurb,omitempty"`
	Area      string `json:"area,omitempty"`
	Year      string `json:"year,omitempty"`
	Hits      int64  `json:"hits,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	URL       string `json:"url,omitempty"`
}

type PlotVod struct {
	PlotCard
	Plots []PlotItem `json:"plots,omitempty"`
}

type PlotItem struct {
	Nid    int    `json:"nid"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

type PlotTypeRef struct {
	ID   int64  `json:"id"`
	En   string `json:"en,omitempty"`
	Name string `json:"name"`
}
