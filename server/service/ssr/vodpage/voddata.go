package vodpage

// VodData is the page.data.vods payload (v11 Vod index/show/play).
type VodData struct {
	SiteName string `json:"site_name,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Module   string `json:"module,omitempty"`

	ListQuery  map[string]string `json:"list_query,omitempty"`
	Pagination VodPagination     `json:"pagination"`
	Items      []VodCard         `json:"items,omitempty"`

	Vod         *VodDetail      `json:"vod,omitempty"`
	Type        *VodTypeRef     `json:"type,omitempty"`
	PlaySources []VodPlaySource `json:"play_sources,omitempty"`
	Password    *VodPassword    `json:"password,omitempty"`

	Play *VodPlayPage `json:"play,omitempty"`

	Alternates []VodAlternate `json:"alternates,omitempty"`
}

type VodPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type VodAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type VodCard struct {
	ID        int64   `json:"id"`
	TypeID    int64   `json:"type_id,omitempty"`
	TypeID1   int64   `json:"type_id_1,omitempty"`
	Name      string  `json:"name"`
	NameFall  bool    `json:"name_fallback,omitempty"`
	Sub       string  `json:"sub,omitempty"`
	SubFall   bool    `json:"sub_fallback,omitempty"`
	En        string  `json:"en,omitempty"`
	Pic       string  `json:"pic,omitempty"`
	PicThumb  string  `json:"pic_thumb,omitempty"`
	Remarks   string  `json:"remarks,omitempty"`
	RemFall   bool    `json:"remarks_fallback,omitempty"`
	Year      int64   `json:"year,omitempty"`
	Area      string  `json:"area,omitempty"`
	Lang      string  `json:"lang,omitempty"`
	State     string  `json:"state,omitempty"`
	Version   string  `json:"version,omitempty"`
	Score     float64 `json:"score,omitempty"`
	Hits      int64   `json:"hits,omitempty"`
	HitsDay   int64   `json:"hits_day,omitempty"`
	HitsWeek  int64   `json:"hits_week,omitempty"`
	HitsMonth int64   `json:"hits_month,omitempty"`
	IsEnd     int64   `json:"is_end,omitempty"`
	UpdatedAt string  `json:"updated_at,omitempty"`
	URL       string  `json:"url,omitempty"`
}

type VodDetail struct {
	VodCard
	Content          string       `json:"content,omitempty"`
	ContentFall      bool         `json:"content_fallback,omitempty"`
	Blurb            string       `json:"blurb,omitempty"`
	BlurbFall        bool         `json:"blurb_fallback,omitempty"`
	Total            int64        `json:"total,omitempty"`
	Serial           string       `json:"serial,omitempty"`
	TV               string       `json:"tv,omitempty"`
	Weekday          string       `json:"weekday,omitempty"`
	Duration         string       `json:"duration,omitempty"`
	Pubdate          string       `json:"pubdate,omitempty"`
	JumpURL          string       `json:"jump_url,omitempty"`
	Up               int64        `json:"up,omitempty"`
	Down             int64        `json:"down,omitempty"`
	ScoreNum         int64        `json:"score_num,omitempty"`
	Persons          PersonGroups `json:"persons"`
	Plots            []Plot       `json:"plots,omitempty"`
	Tags             []string     `json:"tags,omitempty"`
	Classes          []string     `json:"classes,omitempty"`
	AccessRestricted bool         `json:"access_restricted,omitempty"`
}

type PersonGroups struct {
	Actor    []string `json:"actor"`
	Director []string `json:"director"`
	Writer   []string `json:"writer"`
	Behind   []string `json:"behind"`
}

type Plot struct {
	Nid    int    `json:"nid"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

type VodTypeRef struct {
	ID   int64  `json:"id"`
	En   string `json:"en,omitempty"`
	Name string `json:"name"`
}

type VodPlaySource struct {
	Sid        int          `json:"sid"`
	Flag       string       `json:"flag,omitempty"`
	Name       string       `json:"name,omitempty"`
	Note       string       `json:"note,omitempty"`
	EpisodeNum int          `json:"episode_num,omitempty"`
	Urls       []VodPlayURL `json:"urls,omitempty"`
}

type VodPlayURL struct {
	Nid  int    `json:"nid"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

type VodPassword struct {
	Pending bool   `json:"pending"`
	URL     string `json:"url,omitempty"`
	Text    string `json:"text,omitempty"`
}

type VodPlayPage struct {
	Sid        int    `json:"sid"`
	Nid        int    `json:"nid"`
	Name       string `json:"name"`
	URL        string `json:"url,omitempty"`
	Restricted bool   `json:"restricted"`
}
