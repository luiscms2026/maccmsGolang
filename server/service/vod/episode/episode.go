// Package episode implements the D02 「前台播放/下载线路与集号」 display slice
// (v11 VodPublicService::buildSources + episodePage,
// app/common/service/VodPublicService.php:1721 and :761) — the two display
// concerns that no other service slice owns yet:
//
//   - BuildSources enriches the play/download source lines for display: it
//     drops lines whose flag matches no enabled dictionary entry, fills
//     show_name (with the i18n fallback flag), tip (column for player, options
//     for downloader, overridden by a non-empty translation), target / is_parse
//     / parse_url (player only), note, sid and the (optionally blanked) urls,
//     and applies the v10 player_sort ordering.
//   - EpisodePage locates one play/download line (sid) and one episode (nid)
//     inside the buildSources-enriched source list. When the line or the
//     episode does not exist it emits v10's empty-line shape with missing=true
//     instead of failing (issue #1089): the page still renders, never 404. The
//     404 for an invisible/missing vod is the caller's job (webPlayPage/
//     webDownPage return null before reaching here).
//
// Like the sibling slices (sources, player, download) both functions are pure
// and self-contained — no database, cache or network. The caller fetches the
// dictionary rows and the play/download source lines and hands them here; only
// the enrichment and the episode-location rules live in this package. The
// enablement (status == 1) and the exact-code identity rule are read from the
// player slice (server/service/vod/player), which this package reuses rather
// than re-model; the source/episode model comes from the sources slice
// (server/service/vod/sources).
//
// EpisodePage consumes the output of BuildSources ([]EnrichedSource), not the
// raw []sources.Source, mirroring v11's buildDetail → buildSources → present →
// episodePage flow: buildSources already filtered out the lines whose player /
// downloader is disabled or unknown, so a sid that survived lookup is a line
// with an enabled dictionary entry and full display enrichment.
//
// 待联调 (pending wiring): the HTTP routes GET /play/{id}/{sid}/{nid} /
// /down/{id}/{sid}/{nid} and the webPlayPage/webDownPage composition
// (buildDetail → buildSources → present blanking → episodePage) are wired by
// the integration owner, not here.
package episode

import (
	"bytes"
	"encoding/json"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/player"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// Episode is one episode/address entry: the v11 url item of buildSources
// (`['name' => …, 'url' => …, 'nid' => …]`) and the located episode of
// episodePage.
type Episode struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	NID  int    `json:"nid"`
}

// Adjacent is episodePage's prev/next episode. v11 writes only `['nid' => …,
// 'name' => …]` — no url key — so it is a distinct type from Episode.
type Adjacent struct {
	NID  int    `json:"nid"`
	Name string `json:"name"`
}

// EnrichedSource is one display source line of buildSources.
//
// The enrichment fields (ShowName / ShowNameFallback / Tip / Target / IsParse /
// ParseURL) are pointers so that JSON output reproduces v11's key presence:
// buildSources always writes show_name / show_name_fallback / tip, writes
// target / is_parse / parse_url only for the play dimension (inside v11's
// `if ($isPlayer)`), and episodePage's missing-branch source emits none of
// them (it is a literal `{sid, flag, server, note, urls}`). Flag / Server /
// Note / SID / URLs are always present in both shapes.
type EnrichedSource struct {
	Flag             string    `json:"flag"`
	Server           string    `json:"server"`
	ShowName         *string   `json:"show_name,omitempty"`
	ShowNameFallback *bool     `json:"show_name_fallback,omitempty"`
	Tip              *string   `json:"tip,omitempty"`
	Target           *int      `json:"target,omitempty"`
	IsParse          *int      `json:"is_parse,omitempty"`
	ParseURL         *string   `json:"parse_url,omitempty"`
	Note             string    `json:"note"`
	SID              int       `json:"sid"`
	URLs             []Episode `json:"urls"`
}

// Page is the result of EpisodePage: the located source line, the located
// episode, the adjacent episodes and the missing flag. PlayerJS carries the
// player script path only when withPlayerJs was true (play page); the download
// page passes withPlayerJs=false and its Page omits the player_js key entirely
// (v11 episodePage only writes player_js inside `if ($withPlayerJs)`).
type Page struct {
	Source   EnrichedSource `json:"source"`
	Episode  Episode        `json:"episode"`
	Prev     *Adjacent      `json:"prev"`
	Next     *Adjacent      `json:"next"`
	Missing  bool           `json:"missing"`
	PlayerJS *string        `json:"player_js,omitempty"`
}

// EpisodePage locates the source line with the given sid and the episode with
// the given nid inside the buildSources-enriched source list, mirroring v11
// VodPublicService::episodePage. It never fails on a missing sid/nid: when the
// line or the episode is absent it returns the v10 empty-line shape with
// Missing=true — the source keeps only the requested sid with empty
// flag/server/note (and its urls when the sid matched but only the nid was
// missing), the episode address is empty, prev is the synthetic {nid-1, ""}
// when nid > 1, next is null, and player_js is "" (only when withPlayerJs).
// When found, prev/next are the real adjacent episodes (nid, name only) and
// player_js is "/player/{flag}.js" (only when withPlayerJs).
func EpisodePage(src []EnrichedSource, sid, nid int, withPlayerJs bool) Page {
	var source *EnrichedSource
	for i := range src {
		if src[i].SID == sid {
			source = &src[i]
			break
		}
	}

	var urls []Episode
	if source != nil {
		urls = source.URLs
	}

	episodeIndex := -1
	for i, u := range urls {
		if u.NID == nid {
			episodeIndex = i
			break
		}
	}

	if source == nil || episodeIndex == -1 {
		page := Page{
			Source: EnrichedSource{
				SID:    sid,
				Flag:   "",
				Server: "",
				Note:   "",
				URLs:   cloneEpisodes(urls),
			},
			Episode: Episode{NID: nid},
			Missing: true,
		}
		if nid > 1 {
			page.Prev = &Adjacent{NID: nid - 1}
		}
		if withPlayerJs {
			page.PlayerJS = strPtr("")
		}
		return page
	}

	page := Page{
		Source:  cloneSource(*source),
		Episode: urls[episodeIndex],
		Missing: false,
	}
	if episodeIndex > 0 {
		page.Prev = &Adjacent{NID: urls[episodeIndex-1].NID, Name: urls[episodeIndex-1].Name}
	}
	if episodeIndex+1 < len(urls) {
		page.Next = &Adjacent{NID: urls[episodeIndex+1].NID, Name: urls[episodeIndex+1].Name}
	}
	if withPlayerJs {
		page.PlayerJS = strPtr("/player/" + source.Flag + ".js")
	}
	return page
}

// cloneSource returns a copy of s whose URLs slice is deep-copied, so the
// returned Page never aliases the caller's backing arrays (the pointer fields
// point at immutable strings/ints and are safe to share).
func cloneSource(s EnrichedSource) EnrichedSource {
	s.URLs = cloneEpisodes(s.URLs)
	return s
}

// cloneEpisodes returns a fresh copy of urls (never nil, so JSON emits []).
func cloneEpisodes(urls []Episode) []Episode {
	out := make([]Episode, len(urls))
	copy(out, urls)
	return out
}

// Options is the decoded `options` JSON column of a player / downloader
// dictionary row (v11 decodeOptions). Tip is the downloader tip (issue #801);
// I18n is the per-language display text overlay (v10 mac_config_lang_overlay).
type Options struct {
	Tip  string          `json:"tip"`
	I18n map[string]I18n `json:"i18n"`
}

// I18n is one language's display text overlay inside options.i18n.
type I18n struct {
	ShowName string `json:"show_name"`
	Tip      string `json:"tip"`
}

// DecodeOptions decodes a raw options JSON column value, mirroring v11
// decodeOptions (`json_decode($raw, true)`): null, empty and invalid JSON all
// yield an empty Options (never an error). Unlike a direct unmarshal into a
// fixed struct, it survives a legal stored shape whose `i18n` is an empty
// array (`[]`) instead of an object — v11 keeps `options.tip` in that case, so
// a downloader tip must not be dropped just because `i18n` is `[]`.
func DecodeOptions(raw []byte) Options {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return Options{}
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(t, &top); err != nil {
		return Options{}
	}

	var o Options
	if v, ok := top["tip"]; ok {
		_ = json.Unmarshal(v, &o.Tip)
	}
	if v, ok := top["i18n"]; ok {
		var i18n map[string]json.RawMessage
		if err := json.Unmarshal(v, &i18n); err != nil {
			// `i18n` is not an object (e.g. the legal `[]` shape): no overlay,
			// mirroring v11's `(array)($options['i18n'] ?? [])`.
			return o
		}
		o.I18n = make(map[string]I18n, len(i18n))
		for lang, rawEntry := range i18n {
			var entry I18n
			var em map[string]json.RawMessage
			if err := json.Unmarshal(rawEntry, &em); err != nil {
				// A non-object per-language value (e.g. "en": "…"): v11's
				// `$i18n[$lang]['show_name'] ?? null` yields null, i.e. no
				// translation. Keep the empty entry.
				o.I18n[lang] = entry
				continue
			}
			if sv, ok := em["show_name"]; ok {
				_ = json.Unmarshal(sv, &entry.ShowName)
			}
			if tv, ok := em["tip"]; ok {
				_ = json.Unmarshal(tv, &entry.Tip)
			}
			o.I18n[lang] = entry
		}
	}
	return o
}

// DictEntry is one raw player / downloader dictionary row with the display
// enrichment columns buildSources consumes. Status and Sort are the enable flag
// and the player_sort ordering key (shared with the player slice); ShowName is
// the top-level show_name column; Tip is the player tip column (downloaders
// take tip from Options.Tip instead); Target / IsParse / ParseURL are the
// player-only columns; Options is the raw options JSON (i18n / downloader tip).
type DictEntry struct {
	Code     string
	Status   player.Status
	Sort     int
	ShowName string
	Tip      string
	Target   int
	IsParse  int
	ParseURL string
	Options  []byte
}

// BuildParams selects the dimension and the display knobs of BuildSources.
type BuildParams struct {
	// IsPlayer selects the play dimension (dict=player, tip from the tip
	// column, target/is_parse/parse_url populated) versus the download
	// dimension (dict=downloader, tip from options.tip).
	IsPlayer bool
	// BlankURLs blanks every episode url (v11 present()'s cleared addresses).
	BlankURLs bool
	// Lang / DefaultLang drive the show_name i18n fallback and the tip
	// translation overlay (v11 pick + mac_config_lang_overlay).
	Lang        string
	DefaultLang string
	// PlayerSort re-orders the surviving lines by (dict sort asc, sid asc) when
	// more than one survives (v10 player_sort); off keeps sid order.
	PlayerSort bool
}

// BuildSources enriches the play/download source lines for display, mirroring
// v11 VodPublicService::buildSources. It drops any line whose flag matches no
// enabled dictionary entry (v11 `continue`), enriches the survivors with
// show_name / show_name_fallback / tip / target / is_parse / parse_url / note /
// sid / urls, and applies the player_sort ordering. The input is not mutated:
// the canonical sid-ascending (and nid-ascending within a line) read order is
// restored on a deep copy, matching v11's ORDER BY sid ASC, nid ASC.
func BuildSources(src []sources.Source, dict []DictEntry, p BuildParams) []EnrichedSource {
	if len(src) == 0 {
		return []EnrichedSource{}
	}

	dictByCode := make(map[string]DictEntry, len(dict))
	for _, d := range dict {
		if d.Status.Enabled() {
			dictByCode[d.Code] = d
		}
	}

	ordered := make([]sources.Source, len(src))
	for i, s := range src {
		ordered[i] = s
		ordered[i].URLs = make([]sources.URL, len(s.URLs))
		copy(ordered[i].URLs, s.URLs)
	}
	sources.Sort(ordered)

	result := make([]EnrichedSource, 0, len(ordered))
	sortBySid := make(map[int]int)

	for _, s := range ordered {
		d, ok := dictByCode[s.Flag]
		if !ok {
			continue
		}

		opts := DecodeOptions(d.Options)
		i18n := opts.I18n[p.Lang]

		showName, showNameFallback := pick(p.Lang == p.DefaultLang, d.ShowName, i18n.ShowName)

		tip := d.Tip
		if !p.IsPlayer {
			tip = opts.Tip
		}
		if p.Lang != p.DefaultLang && i18n.Tip != "" {
			tip = i18n.Tip
		}

		urls := make([]Episode, 0, len(s.URLs))
		for _, u := range s.URLs {
			urlStr := u.URL
			if p.BlankURLs {
				urlStr = ""
			}
			urls = append(urls, Episode{Name: u.Name, URL: urlStr, NID: u.NID})
		}

		entry := EnrichedSource{
			Flag:             s.Flag,
			Server:           s.Server,
			ShowName:         strPtr(showName),
			ShowNameFallback: boolPtr(showNameFallback),
			Tip:              strPtr(tip),
			Note:             s.Note,
			SID:              s.SID,
			URLs:             urls,
		}
		if p.IsPlayer {
			entry.Target = intPtr(d.Target)
			entry.IsParse = intPtr(d.IsParse)
			entry.ParseURL = strPtr(d.ParseURL)
		}

		result = append(result, entry)
		sortBySid[s.SID] = d.Sort
	}

	if p.PlayerSort && len(result) > 1 {
		bySid := make(map[int]EnrichedSource, len(result))
		for _, e := range result {
			bySid[e.SID] = e
		}
		orderedSids := player.OrderSids(sortBySid)
		out := make([]EnrichedSource, 0, len(orderedSids))
		for _, sid := range orderedSids {
			out = append(out, bySid[sid])
		}
		return out
	}

	return result
}

// pick mirrors v11 VodPublicService::pick: when the default language is in use,
// or the translation is missing/empty, the default value is returned and the
// fallback flag is the negation of useDefault; otherwise the translation is
// returned with fallback=false.
func pick(useDefault bool, defaultValue, translated string) (string, bool) {
	if useDefault || translated == "" {
		return defaultValue, !useDefault
	}
	return translated, false
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }
func intPtr(i int) *int       { return &i }
