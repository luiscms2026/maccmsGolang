package down

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed down.html
var downFS embed.FS

var downTmpl = template.Must(template.ParseFS(downFS, "down.html"))

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// DownPage is the typed model for the default theme 下载页 (`/down/{id}/{sid}/
// {nid}`, v11 Down::show → vod/down.twig, which extends layout/base.twig). Every
// field that reaches the browser is escaped contextually by html/template.
//
// Unlike the standalone downer page (this package's downer.go), the full
// download page is crawlable and carries the document shell (title/description/
// keywords/canonical/robots/alternates), the vod hero, the download list across
// all lines, the gate states (closed/locked/ok) and the prev/next navigation.
type DownPage struct {
	// SiteName is site.name, the <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; empty falls back to
	// "{vod.name}{episode.name}下载 - {site.name}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 down_des + vod.name下载 +
	// vod.content stripped/truncated 150).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 down_key + "," + vod.name).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Vod is the video being downloaded.
	Vod DownVod `json:"vod"`
	// TypeName is the category display name (v11 type.name).
	TypeName string `json:"type_name,omitempty"`
	// Source is the current download line (v11 source, matched by sid).
	Source DownSource `json:"source"`
	// Episode is the current episode (v11 episode, matched by nid).
	Episode DownEpisode `json:"episode"`
	// Prev is the previous episode in the current line ({nid, name}); nil when
	// the current episode is the first.
	Prev *DownEpisode `json:"prev,omitempty"`
	// Next is the next episode in the current line ({nid, name}); nil when the
	// current episode is the last.
	Next *DownEpisode `json:"next,omitempty"`

	// DownSources are all download lines with their episode lists (v11
	// vod.down_sources). Each episode URL is the resolved download address
	// (magnet/ed2k/thunder), empty when locked or missing.
	DownSources []DownSource `json:"down_sources,omitempty"`

	// Gate is down_gate ({state, copyright_notice, points, downer_url}).
	Gate DownGate `json:"down_gate"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the download list.
	Error string `json:"error,omitempty"`
}

// DownVod is the video subset rendered on the download page.
type DownVod struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Pic     string  `json:"pic,omitempty"`
	Score   float64 `json:"score,omitempty"`
	Year    int     `json:"year,omitempty"`
	Area    string  `json:"area,omitempty"`
	Content string  `json:"content,omitempty"`
	// PlayURL is the pre-resolved 播放 link (v11 url_play(id, sid, 1)); empty
	// hides the 播放 button.
	PlayURL string `json:"play_url,omitempty"`
}

// DownSource is one download line (v11 vod.down_sources row).
type DownSource struct {
	SID int `json:"sid"`
	// ShowName is the line display name.
	ShowName string `json:"show_name,omitempty"`
	// Episodes is the episode list (v11 source.urls).
	Episodes []DownEpisode `json:"urls,omitempty"`
}

// Name returns the line display name, falling back to the empty string.
func (s DownSource) Name() string { return s.ShowName }

// DownEpisode is one episode entry (v11 source.urls row / episode).
type DownEpisode struct {
	NID  int    `json:"nid,omitempty"`
	Name string `json:"name,omitempty"`
	// URL is the resolved download address; empty means the episode is locked
	// or missing (v11 u.locked).
	URL string `json:"url,omitempty"`
	// Locked reports a per-episode purchase lock (v11 u.locked).
	Locked bool `json:"locked,omitempty"`
}

// SafeURL returns the pre-resolved download address as a trusted URL for direct
// template output. The address (magnet/ed2k/thunder) is resolved and scheme-
// validated by the server (v11 vod.down_sources u.url); html/template would
// otherwise neutralize the non-http scheme to #ZgotmplZ. Empty (locked/missing)
// returns "" so the template omits the link.
func (e DownEpisode) SafeURL() template.URL { return template.URL(e.URL) }

// DownGate is the download page gate (v11 down_gate). State is one of
// closed/locked/embed/ok.
type DownGate struct {
	State string `json:"state,omitempty"`
	// CopyrightNotice is the 版权提示 text (closed state).
	CopyrightNotice string `json:"copyright_notice,omitempty"`
	// Points is the purchase price (locked state); 0 means member-only.
	Points int `json:"points,omitempty"`
	// DownerURL is the standalone downloader iframe URL (embed state).
	DownerURL string `json:"downer_url,omitempty"`
}

// StateOr returns the gate state, defaulting to "ok" (v11 `down_gate.state ?:
// 'ok'`).
func (g DownGate) StateOr() string {
	if g.State == "" {
		return "ok"
	}
	return g.State
}

// IsClosed reports the copyright-closed state.
func (g DownGate) IsClosed() bool { return g.StateOr() == "closed" }

// IsLocked reports the purchase-locked state.
func (g DownGate) IsLocked() bool { return g.StateOr() == "locked" }

// IsEmbed reports the standalone-downloader iframe state.
func (g DownGate) IsEmbed() bool { return g.StateOr() == "embed" }

// CopyrightOr returns the copyright notice, falling back to the v11 default
// (resources_closed 应版权方要求！本片相关资源已关闭！).
func (g DownGate) CopyrightOr() string {
	if g.CopyrightNotice != "" {
		return g.CopyrightNotice
	}
	return "应版权方要求！本片相关资源已关闭！"
}

// DocumentTitle returns the document <title>: an explicit Title wins; otherwise
// "{vod.name}{episode.name}下载 - {site.name}" (v11 title block).
func (p DownPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	base := p.Vod.Name + p.Episode.Name + "下载"
	if p.SiteName != "" {
		return base + " - " + p.SiteName
	}
	return base
}

// MetaDescription returns the SEO meta description: the pre-resolved
// Description when set, else "{vod.name}下载，{content stripped 150}".
func (p DownPage) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return p.Vod.Name + "下载，" + truncateRunes(stripTags(p.Vod.Content), 150)
}

// MetaKeywords returns the SEO meta keywords: the pre-resolved Keywords when
// set, else vod.name.
func (p DownPage) MetaKeywords() string {
	if p.Keywords != "" {
		return p.Keywords
	}
	return p.Vod.Name
}

// LangOr returns the html lang, defaulting to zh-Hans.
func (p DownPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// HasError reports whether the page must render the error state.
func (p DownPage) HasError() bool { return p.Error != "" }

// HasPrev reports whether the previous episode link renders.
func (p DownPage) HasPrev() bool { return p.Prev != nil }

// HasNext reports whether the next episode link renders.
func (p DownPage) HasNext() bool { return p.Next != nil }

// EpisodeURL builds the no-JS episode download link for the given sid/nid
// (v11 url_down(vod.id, sid, nid), factory-default /down/{id}/{sid}/{nid}.html).
func (p DownPage) EpisodeURL(sid, nid int) string {
	return fmt.Sprintf("/down/%d/%d/%d.html", p.Vod.ID, sid, nid)
}

// RenderDown executes the default theme 下载页 (down.twig) template into w.
func RenderDown(w io.Writer, p DownPage) error {
	return downTmpl.Execute(w, p)
}

// stripTags removes HTML tags from s — a minimal approximation of PHP
// strip_tags, used only to derive the meta description from content.
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// truncateRunes truncates s to at most n runes.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
