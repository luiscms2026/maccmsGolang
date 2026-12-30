package rolepage

// RoleData is the page.data.roles payload for the role pages. It mirrors the
// v11 web controller data arrays (app/web/controller/Role.php index/show);
// W07 maps this type into resolve.PageData.Roles. Text is untrusted input.
type RoleData struct {
	SiteName string `json:"site_name,omitempty"`
	Lang     string `json:"lang,omitempty"`

	// List.
	ListQuery  map[string]string `json:"list_query,omitempty"`
	Pagination RolePagination    `json:"pagination"`
	Items      []RoleCard        `json:"items,omitempty"`

	// Detail.
	Role         *RoleCard  `json:"role,omitempty"`
	Vod          *RoleVod   `json:"vod,omitempty"`
	RelatedRoles []RoleCard `json:"related_roles,omitempty"`

	Alternates []RoleAlternate `json:"alternates,omitempty"`
}

// RolePagination is the list pagination.
type RolePagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

// RoleAlternate is one hreflang alternate.
type RoleAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// RoleCard is the public role list/detail projection. URL is server-generated.
type RoleCard struct {
	ID              int64   `json:"id"`
	VodID           int64   `json:"vod_id,omitempty"`
	ActorID         int64   `json:"actor_id,omitempty"`
	ActorName       string  `json:"actor_name,omitempty"`
	Name            string  `json:"name"`
	NameFallback    bool    `json:"name_fallback,omitempty"`
	En              string  `json:"en,omitempty"`
	Letter          string  `json:"letter,omitempty"`
	Color           string  `json:"color,omitempty"`
	Remarks         string  `json:"remarks,omitempty"`
	RemarksFallback bool    `json:"remarks_fallback,omitempty"`
	Pic             string  `json:"pic,omitempty"`
	Sort            int     `json:"sort,omitempty"`
	Score           float64 `json:"score,omitempty"`
	Hits            int64   `json:"hits,omitempty"`
	HitsDay         int64   `json:"hits_day,omitempty"`
	HitsWeek        int64   `json:"hits_week,omitempty"`
	HitsMonth       int64   `json:"hits_month,omitempty"`
	UpdatedAt       string  `json:"updated_at,omitempty"`
	URL             string  `json:"url,omitempty"`

	// Detail-only.
	JumpURL         string `json:"jump_url,omitempty"`
	Content         string `json:"content,omitempty"`
	ContentFallback bool   `json:"content_fallback,omitempty"`
	Up              int64  `json:"up,omitempty"`
	Down            int64  `json:"down,omitempty"`
	ScoreNum        int64  `json:"score_num,omitempty"`
}

// RoleVod is the role's owning film card (v11 VodPublicService::cardForRole).
type RoleVod struct {
	ID       int64  `json:"id"`
	TypeID   int64  `json:"type_id,omitempty"`
	TypeName string `json:"type_name,omitempty"`
	Name     string `json:"name"`
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	URL      string `json:"url,omitempty"`
}

// ListResult is the paginated role list result.
type ListResult struct {
	Items   []RoleCard
	Total   int64
	Page    int
	PerPage int
}
