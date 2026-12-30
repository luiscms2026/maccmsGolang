package mangapage

// MangaData is the page.data.mangas payload. It mirrors the v11 web controller
// data arrays (app/web/controller/Manga.php index/show/chapter); W07 maps it
// into resolve.PageData.Mangas. Text is untrusted input.
type MangaData struct {
	SiteName string `json:"site_name,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Module   string `json:"module,omitempty"`

	// List view.
	ListQuery  map[string]string `json:"list_query,omitempty"`
	Pagination MangaPagination   `json:"pagination"`
	Items      []MangaCard       `json:"items,omitempty"`

	// Detail view.
	Manga          *MangaCard           `json:"manga,omitempty"`
	Type           *MangaTypeRef        `json:"type,omitempty"`
	ChapterSources []MangaChapterSource `json:"chapter_sources,omitempty"`
	PrevNext       *MangaPrevNext       `json:"prev_next,omitempty"`
	Password       *MangaPassword       `json:"password,omitempty"`

	// Chapter view.
	Chapter *MangaChapterRead `json:"chapter,omitempty"`
	Param   *MangaParam       `json:"param,omitempty"`
	Popedom *int              `json:"popedom,omitempty"`

	Alternates []MangaAlternate `json:"alternates,omitempty"`
}

type MangaPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type MangaAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type MangaCard struct {
	ID              int64    `json:"id"`
	TypeID          int64    `json:"type_id,omitempty"`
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
	Blurb           string   `json:"blurb,omitempty"`
	BlurbFallback   bool     `json:"blurb_fallback,omitempty"`
	Remarks         string   `json:"remarks,omitempty"`
	RemarksFallback bool     `json:"remarks_fallback,omitempty"`
	Score           float64  `json:"score,omitempty"`
	Hits            int64    `json:"hits,omitempty"`
	HitsDay         int64    `json:"hits_day,omitempty"`
	HitsWeek        int64    `json:"hits_week,omitempty"`
	HitsMonth       int64    `json:"hits_month,omitempty"`
	ChapterCount    int      `json:"chapter_count,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
	Classes         []string `json:"classes,omitempty"`
	URL             string   `json:"url,omitempty"`

	// Detail-only.
	Content          string   `json:"content,omitempty"`
	ContentFallback  bool     `json:"content_fallback,omitempty"`
	PicSlide         string   `json:"pic_slide,omitempty"`
	CopyrightInfo    string   `json:"copyright_info,omitempty"`
	JumpURL          string   `json:"jump_url,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	AccessRestricted bool     `json:"access_restricted,omitempty"`
	Up               int64    `json:"up,omitempty"`
	Down             int64    `json:"down,omitempty"`
	ScoreNum         int64    `json:"score_num,omitempty"`
}

type MangaChapterSource struct {
	Sid      int                `json:"sid"`
	Name     string             `json:"name,omitempty"`
	Chapters []MangaChapterMeta `json:"chapters,omitempty"`
}

type MangaChapterMeta struct {
	Nid  int    `json:"nid"`
	Name string `json:"name"`
}

type MangaChapterRead struct {
	Sid        int               `json:"sid"`
	Nid        int               `json:"nid"`
	SourceName string            `json:"source_name,omitempty"`
	Name       string            `json:"name"`
	URL        string            `json:"url,omitempty"`
	Pages      []string          `json:"pages,omitempty"`
	Restricted bool              `json:"restricted"`
	Prev       *MangaChapterMeta `json:"prev,omitempty"`
	Next       *MangaChapterMeta `json:"next,omitempty"`
}

type MangaTypeRef struct {
	ID           int64  `json:"id"`
	En           string `json:"en,omitempty"`
	Name         string `json:"name"`
	NameFallback bool   `json:"name_fallback,omitempty"`
}

type MangaPrevNext struct {
	Prev *MangaNav `json:"prev,omitempty"`
	Next *MangaNav `json:"next,omitempty"`
}

type MangaNav struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type MangaPassword struct {
	Pending bool   `json:"pending"`
	URL     string `json:"url,omitempty"`
	Text    string `json:"text,omitempty"`
}

type MangaParam struct {
	Sid int `json:"sid"`
	Nid int `json:"nid"`
}
