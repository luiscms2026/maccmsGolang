package kanjutheme

import "time"

// Playlist mirrors a plugin_kanjutheme_playlist row. SystemKey is nil for
// self-built playlists and "fav" for the system favorites playlist; ShareCode
// is nil until generated.
type Playlist struct {
	ID         int64
	UserID     int64
	Title      string
	Summary    string
	Cover      string
	Kind       string // movies|midnight
	IsSystem   bool
	SystemKey  *string
	Visibility int8 // 0 private, 1 public
	ShareCode  *string
	FavCount   int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// PlaylistPatch is the sparse update payload for UpdatePlaylist.
type PlaylistPatch struct {
	Title      *string
	Summary    *string
	Cover      *string
	Visibility *int8
}

// PlaylistItem mirrors a plugin_kanjutheme_playlist_item row (UK
// (playlist_id, vod_id)).
type PlaylistItem struct {
	ID         int64
	PlaylistID int64
	VodID      int64
	Sort       int
	CreatedAt  time.Time
}

// WatchCalendarSnapshot mirrors a plugin_kanjutheme_watch_calendar_snapshot row
// (UK week_start_date).
type WatchCalendarSnapshot struct {
	ID            int64
	WeekStartDate string
	GeneratedAt   time.Time
	ItemCount     int
}

// WatchCalendarItem mirrors a plugin_kanjutheme_watch_calendar_item row (UK
// (snapshot_id, bucket_date, vod_id)).
type WatchCalendarItem struct {
	ID                 int64
	SnapshotID         int64
	VodID              int64
	BucketDate         string
	ContentKind        string // series|anime|movie|variety
	Title              string
	PosterURL          string
	Year               int
	HeatScore          float64
	LatestEpisodeLabel string
	ForecastJSON       *string
	Source             string // auto|pin
	CreatedAt          time.Time
}

// SkipSetting mirrors a plugin_kanjutheme_skip_setting row (UK (user_id,
// vod_id)).
type SkipSetting struct {
	ID            int64
	UserID        int64
	VodID         int64
	IntroEndSec   int
	OutroStartSec int
	UpdatedAt     time.Time
}

// Vod is the read-only projection of a vod row this slice needs (scheduling
// pool + playlist item enrichment + pin lookup).
type Vod struct {
	ID       int64
	TypeID   int64
	Name     string
	Pic      string
	PicThumb string
	Remarks  string
	Hits     int64
	Year     int
	Area     string
	Status   int8
	Recycled bool
}

// VodView is the wire shape of a vod inside a playlist item (v11 listItems
// `vod` object).
type VodView struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Pic     string `json:"pic"`
	Remarks string `json:"remarks"`
	Hits    int64  `json:"hits"`
	Year    int    `json:"year"`
	Area    string `json:"area"`
	TypeID  int64  `json:"type_id"`
}

// toVodView projects a Vod into the playlist-item wire shape, with the v11
// pic → pic_thumb fallback.
func toVodView(v Vod) VodView {
	pic := v.Pic
	if pic == "" {
		pic = v.PicThumb
	}
	return VodView{
		ID:      v.ID,
		Name:    v.Name,
		Pic:     pic,
		Remarks: v.Remarks,
		Hits:    v.Hits,
		Year:    v.Year,
		Area:    v.Area,
		TypeID:  v.TypeID,
	}
}

// KindMap is the root type-id → content-kind mapping loaded once per
// materialization (v11 loadRootTypeIds).
type KindMap struct {
	Series  int64
	Anime   int64
	Movie   int64
	Variety int64
}

// Pin is one parsed cal_pins entry.
type Pin struct {
	BucketDate string
	VodID      int64
	Label      string
}

// CalendarRules is the resolved watch-calendar scheduling configuration
// (v11 watchCalendarRules).
type CalendarRules struct {
	AutoEnabled    bool
	SourceTypeIDs  []int64
	ExcludeTypeIDs []int64
	MaxPerDay      int
	DailyTarget    int
	Pins           []Pin
	ExcludeVodIDs  []int64
}

// Channel is one watch-calendar channel column (v11 resolveCalChannels).
type Channel struct {
	Key     string
	Name    string
	Match   string // kinds|hits|types
	Kinds   []string
	TypeIDs []int64
	More    string
}

// DefaultChannels returns the v11 default four channel columns (剧/电影/综艺/
// 热播). The returned slice is freshly allocated.
func DefaultChannels() []Channel {
	return []Channel{
		{Key: "series", Name: "电视剧", Match: "kinds", Kinds: []string{KindSeries, KindAnime}, More: "/type/tv.html"},
		{Key: "movie", Name: "电影", Match: "kinds", Kinds: []string{KindMovie}, More: "/type/movie.html"},
		{Key: "variety", Name: "综艺", Match: "kinds", Kinds: []string{KindVariety}, More: "/type/variety.html"},
		{Key: "hits", Name: "热播", Match: "hits", More: "/vod"},
	}
}
