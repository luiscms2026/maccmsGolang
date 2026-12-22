// Full play page (v11 GET /play/:id/:sid/:nid → Play::show →
// theme/kanju/html/vod/play.twig) rendered as a server-side, JavaScript-free
// first screen. This file lives in the same `play` package as the standalone
// player page (player.twig); it owns the full watch page, so every symbol is
// PlayPage-prefixed.
//
// Faithful to v11: the first screen is the watch head (back to the vod detail,
// title, year·area sub line), the episode line tabs, the play gate (password/
// copyright/points lock) or the player mount with a noscript fallback, and the
// server-rendered episode list. The artplayer instantiation, fav/playlist/theme
// toggles and episode switching are progressive enhancement (data-k-* hooks)
// and are intentionally absent here, so the first screen stays readable and
// navigable without JavaScript.
package play

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed play_page.html
var playPageFS embed.FS

var playPageTmpl = template.Must(template.ParseFS(playPageFS, "play_page.html"))

// PlayPage is the typed model for the full play page first screen. Every field
// that reaches the browser is escaped contextually by html/template.
type PlayPage struct {
	SiteName    string      `json:"site_name,omitempty"`
	Title       string      `json:"title,omitempty"`
	Description string      `json:"description,omitempty"`
	Keywords    string      `json:"keywords,omitempty"`
	Canonical   string      `json:"canonical,omitempty"`
	Robots      string      `json:"robots,omitempty"`
	Lang        string      `json:"lang,omitempty"`
	Alternates  []Alternate `json:"alternates,omitempty"`

	// Vod is the video entity (id/name/year/area).
	Vod PlayVod `json:"vod"`
	// Sources are the play lines (sid + name + episodes).
	Sources []PlaySource `json:"sources,omitempty"`
	// CurrentSID is the active line (v11 player_aaaa.sid).
	CurrentSID int `json:"current_sid,omitempty"`
	// CurrentNID is the active episode (v11 player_aaaa.nid).
	CurrentNID int `json:"current_nid,omitempty"`
	// Prev / Next are the prev/next episode nids in the same line (0 = none).
	Prev int `json:"prev,omitempty"`
	Next int `json:"next,omitempty"`
	// Gate is the play gate state (ok/locked/closed/embed).
	Gate PlayGate `json:"gate,omitempty"`
}

// PlayVod is the video entity on the play page.
type PlayVod struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Year string `json:"year,omitempty"`
	Area string `json:"area,omitempty"`
}

// PlaySource is one play line (v11 vod.play_sources entry: sid, name, urls).
type PlaySource struct {
	SID  int           `json:"sid"`
	Name string        `json:"name,omitempty"`
	URLs []PlayEpisode `json:"urls,omitempty"`
}

// PlayEpisode is one episode (v11 source.urls entry: nid, name, url).
type PlayEpisode struct {
	NID  int    `json:"nid"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}

// PlayGate is the play gate state (v11 play_gate: state/reason/points/player_url).
type PlayGate struct {
	State     string `json:"state,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Points    int64  `json:"points,omitempty"`
	PlayerURL string `json:"player_url,omitempty"`
}

// LangOr returns Lang, falling back to DefaultLang.
func (p PlayPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// DocTitle returns the document <title>: "{name} - {site}".
func (p PlayPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.Vod.Name != "" {
		if p.SiteName != "" {
			return p.Vod.Name + " - " + p.SiteName
		}
		return p.Vod.Name
	}
	return defaultPageTitle
}

// Sub returns the year·area sub line (v11 `_sub`).
func (p PlayPage) Sub() string {
	var parts []string
	if p.Vod.Year != "" && p.Vod.Year != "0" {
		parts = append(parts, p.Vod.Year)
	}
	if p.Vod.Area != "" && p.Vod.Area != "0" {
		parts = append(parts, p.Vod.Area)
	}
	return joinDot(parts)
}

// CurrentSource returns the active line, or nil when not found.
func (p PlayPage) CurrentSource() *PlaySource {
	for i := range p.Sources {
		if p.Sources[i].SID == p.CurrentSID {
			return &p.Sources[i]
		}
	}
	if len(p.Sources) > 0 {
		return &p.Sources[0]
	}
	return nil
}

// Episodes returns the active line's episode list.
func (p PlayPage) Episodes() []PlayEpisode {
	if s := p.CurrentSource(); s != nil {
		return s.URLs
	}
	return nil
}

// GateShown reports whether the play gate renders (v11 `_show_gate`).
func (p PlayPage) GateShown() bool {
	switch p.Gate.State {
	case "locked", "closed":
		return true
	case "embed":
		return p.Gate.Reason != "trysee"
	}
	return false
}

// BackHref returns the back link: the vod detail when id > 0, else /vod.
func (p PlayPage) BackHref() string {
	if p.Vod.ID > 0 {
		return "/vod/" + strconv.FormatInt(p.Vod.ID, 10) + ".html"
	}
	return "/vod"
}

// EpisodeHref returns the play URL for an episode in the current line.
func (p PlayPage) EpisodeHref(nid int) string {
	if p.Vod.ID <= 0 {
		return "#"
	}
	return "/play/" + strconv.FormatInt(p.Vod.ID, 10) + "/" +
		strconv.Itoa(p.CurrentSID) + "/" + strconv.Itoa(nid) + ".html"
}

// PrevHref / NextHref return the prev/next episode links.
func (p PlayPage) PrevHref() string {
	if p.Prev <= 0 {
		return ""
	}
	return p.EpisodeHref(p.Prev)
}

func (p PlayPage) NextHref() string {
	if p.Next <= 0 {
		return ""
	}
	return p.EpisodeHref(p.Next)
}

// DisplayName returns the episode label (v11 `ep.name|default('第N集')`).
func (e PlayEpisode) DisplayName() string {
	if e.Name != "" {
		return e.Name
	}
	return "第" + strconv.Itoa(e.NID) + "集"
}

// IsActive reports whether the episode is the current one.
func (e PlayEpisode) IsActive(currentNID int) bool { return e.NID == currentNID }

// RenderPlay executes the full play page template into w.
func RenderPlay(w io.Writer, p PlayPage) error {
	return playPageTmpl.Execute(w, p)
}

func joinDot(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " · "
		}
		out += p
	}
	return out
}
