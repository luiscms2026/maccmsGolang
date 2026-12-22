package topicpage

// TopicData is the page.data.topics payload. It mirrors the v11 web controller
// data arrays (app/web/controller/Topic.php index/show); W07 maps it into
// resolve.PageData.Topics. The list view fills Items/Pagination/ListQuery, the
// detail view fills Topic/Related/RelatedPagination.
//
// Note: v11's detail template reads the related content from `items`/
// `pagination`, which collide with the list view's `items`/`pagination`. This
// model therefore names the detail related fields `related`/`related_pagination`;
// W07 maps those to the topic/detail template's `items`/`pagination`.
type TopicData struct {
	SiteName string `json:"site_name,omitempty"`
	Lang     string `json:"lang,omitempty"`

	// List view.
	ListQuery  map[string]string `json:"list_query,omitempty"`
	Pagination TopicPagination   `json:"pagination"`
	Items      []TopicCard       `json:"items,omitempty"`

	// Detail view.
	Topic             *TopicCard       `json:"topic,omitempty"`
	Related           []TopicRelated   `json:"related,omitempty"`
	RelatedPagination *TopicPagination `json:"related_pagination,omitempty"`

	Alternates []TopicAlternate `json:"alternates,omitempty"`
}

// TopicPagination is the list/related pagination. The detail related view uses
// `limit` (v11 `limit`, not `per_page`).
type TopicPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page,omitempty"`
	Limit      int   `json:"limit,omitempty"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

// TopicAlternate is one hreflang alternate.
type TopicAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TopicCard is the public topic list/detail projection. URL is server-generated.
type TopicCard struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	NameFallback  bool    `json:"name_fallback,omitempty"`
	En            string  `json:"en,omitempty"`
	Sub           string  `json:"sub,omitempty"`
	SubFallback   bool    `json:"sub_fallback,omitempty"`
	Letter        string  `json:"letter,omitempty"`
	Color         string  `json:"color,omitempty"`
	Blurb         string  `json:"blurb,omitempty"`
	BlurbFallback bool    `json:"blurb_fallback,omitempty"`
	Remarks       string  `json:"remarks,omitempty"`
	Pic           string  `json:"pic,omitempty"`
	PicThumb      string  `json:"pic_thumb,omitempty"`
	Score         float64 `json:"score,omitempty"`
	Hits          int64   `json:"hits,omitempty"`
	HitsDay       int64   `json:"hits_day,omitempty"`
	HitsWeek      int64   `json:"hits_week,omitempty"`
	HitsMonth     int64   `json:"hits_month,omitempty"`
	UpdatedAt     string  `json:"updated_at,omitempty"`
	URL           string  `json:"url,omitempty"`

	// Detail-only.
	Tpl              string   `json:"tpl,omitempty"`
	MidScope         string   `json:"mid_scope,omitempty"`
	Type             string   `json:"type,omitempty"`
	PicSlide         string   `json:"pic_slide,omitempty"`
	SeoKey           string   `json:"seo_key,omitempty"`
	SeoKeyFallback   bool     `json:"seo_key_fallback,omitempty"`
	SeoDes           string   `json:"seo_des,omitempty"`
	SeoDesFallback   bool     `json:"seo_des_fallback,omitempty"`
	SeoTitle         string   `json:"seo_title,omitempty"`
	SeoTitleFallback bool     `json:"seo_title_fallback,omitempty"`
	Content          string   `json:"content,omitempty"`
	ContentFallback  bool     `json:"content_fallback,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Up               int64    `json:"up,omitempty"`
	Down             int64    `json:"down,omitempty"`
	ScoreNum         int64    `json:"score_num,omitempty"`
}

// TopicRelated is one merged related-content item (v11 formatRelatedItem).
type TopicRelated struct {
	Mid       int    `json:"mid"`
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	En        string `json:"en,omitempty"`
	Pic       string `json:"pic,omitempty"`
	Hits      int64  `json:"hits,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// ListResult is the paginated topic list result.
type ListResult struct {
	Items   []TopicCard
	Total   int64
	Page    int
	PerPage int
}
