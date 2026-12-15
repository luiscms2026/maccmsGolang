// Package chapters implements the D10 collect chapter-retention slice for
// non-film content: the art (mid=2) pagination merge and the manga (mid=12)
// chapter-source merge. It mirrors v11 CollectIngestService::mergeArtPages /
// parseMangaSources / mergeMangaSources (app/common/service/collect/
// CollectIngestService.php:1098-1360) and the PlayListCodec::splitGroups /
// parseEpisodes episode-codec they rely on
// (app/common/service/collect/PlayListCodec.php).
//
// It owns exactly the "缺章更新保留" rules named in the task — when an update
// feed arrives, already-known art pages and manga chapter sources are kept
// verbatim and only genuinely new ones are appended — and nothing else:
//
//   - art: remote `content` is "$$$"-split into pages; a page already present
//     (matched by unique title, or by position with title agreement) is
//     overwritten in place, a titled page that does not match any existing page
//     is appended at the end, and a title-less page that cannot be placed is
//     left alone. Empty pages never clear existing content, and a repeated
//     increment feed does not append duplicate pages (signature = title +
//     sanitized content). A title-less full snapshot whose old pages form a
//     prefix of the incoming content appends only the non-empty suffix pages.
//   - manga: incoming chapter sources are parsed from `play_from`/`play_url`;
//     a source whose name already exists is kept untouched (its chapters are
//     not overwritten), and only new source names are appended with a fresh
//     sequential sid. A one-chapter-many-images address list is split into
//     `pages` with the `url` left empty (issue #279).
//
// It is a pure, self-contained slice with no database, cache or network. The
// incoming-content sanitizer (v11 HtmlSanitizer::purify) is injected and must
// be idempotent; nil means identity. The caller (a later ingest-pipeline
// slice) persists the merged result through ArtService/MangaService.
package chapters

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

// Separator is the v11 page/group delimiter inside collect content fields
// (art title/note/content, manga play_from/play_url groups).
const Separator = "$$$"

// MaxNID is the smallint-unsigned column width of manga_chapter.nid; episodes
// past it are dropped by PlayListCodec::parseEpisodes (v11 MAX_NID).
const MaxNID = 65535

// Sanitizer mirrors v11 HtmlSanitizer::purify: it turns a raw incoming HTML
// fragment into the stored form. It must be idempotent — re-applying it to
// already-sanitized content is a no-op — exactly like HTMLPurifier::purify, so
// the slice can compare sanitized incoming content against already-stored
// pages. nil means identity (raw content used as-is); the HTTP adapter injects
// the real sanitizer before wiring this slice into the ingest pipeline.
type Sanitizer func(string) string

func (s Sanitizer) apply(raw string) string {
	if s == nil {
		return raw
	}
	return s(raw)
}

// Page is one art page after v11 "$$$"-splitting (the title/note/content
// triple stored by ArtService).
type Page struct {
	Title   string
	Note    string
	Content string
}

// Item is the normalized collect entry. For art, Title/Note/Content are the
// "$$$"-joined page lists; for manga, PlayFrom carries the source names
// ("$$$" or comma joined) and PlayURL carries the "#"-joined episode groups
// ("$$$"-joined per source). Other fields are not consumed by this slice.
type Item struct {
	Name     string
	Title    string
	Note     string
	Content  string
	PlayFrom string
	PlayURL  string
}

// MangaChapter is one parsed episode (v11 PlayListCodec::parseEpisodes plus
// the issue #279 one-chapter-many-images split). URL is empty when the episode
// was split into multiple Pages.
type MangaChapter struct {
	NID   int
	Name  string
	URL   string
	Pages []string
}

// MangaSource is one parsed chapter source line (sid + name + chapters).
type MangaSource struct {
	SID      int
	Name     string
	Chapters []MangaChapter
}

// MergeArtPages merges an incoming art feed into the existing pages, returning
// the merged pages and whether anything changed. A nil pages result (with
// changed=false) means the incoming content was empty and there is nothing to
// do. Existing pages are never deleted or reordered; only their content (and,
// in the narrow multi-page note case) is updated in place, and new pages are
// appended at the end.
func MergeArtPages(existing []Page, item Item, sanitize Sanitizer) ([]Page, bool) {
	contents := strings.Split(item.Content, Separator)
	if !filled(strings.Join(contents, "")) {
		return nil, false
	}

	var titles, notes []string
	if phpTrim(item.Title) != "" {
		titles = strings.Split(item.Title, Separator)
	}
	if phpTrim(item.Note) != "" {
		notes = strings.Split(item.Note, Separator)
	}

	// byTitle indexes the pages whose title is unique across the article; a
	// duplicate title cannot locate a specific page, so those fall back to
	// positional matching.
	counts := make(map[string]int, len(existing))
	for _, p := range existing {
		counts[p.Title]++
	}
	byTitle := make(map[string]int, len(existing))
	for i, p := range existing {
		if p.Title != "" && counts[p.Title] == 1 {
			byTitle[p.Title] = i
		}
	}

	single := len(existing) == 1
	positional := single || len(contents) >= len(existing)

	// Title-less full snapshot: when the old pages' sanitized content is a
	// prefix of the incoming content, only the non-empty suffix pages are
	// appended (old XML/JSON sources often omit art_title).
	if len(titles) == 0 && len(contents) > len(existing) {
		snapshot := true
		for i := 0; i < len(existing); i++ {
			if sanitize.apply(contents[i]) != sanitize.apply(existing[i].Content) {
				snapshot = false
				break
			}
		}
		if snapshot {
			pages := append([]Page(nil), existing...)
			for _, raw := range contents[len(existing):] {
				content := sanitize.apply(raw)
				if filled(content) {
					pages = append(pages, Page{Title: "", Note: "", Content: content})
				}
			}
			return pages, !reflect.DeepEqual(pages, existing)
		}
	}

	// seen counts how many times each "title + sanitized content" signature
	// already exists, so a repeated increment feed does not append the same
	// page again.
	seen := make(map[string]int, len(existing))
	for _, p := range existing {
		sig := p.Title + "\x00" + sanitize.apply(p.Content)
		seen[sig]++
	}

	singlePage := single && len(contents) == 1
	pages := append([]Page(nil), existing...)
	written := make(map[int]bool, len(contents))
	var appended []Page

	for index, raw := range contents {
		content := sanitize.apply(raw)
		// Empty pages (including "" between "$$$" separators) never clear
		// existing content.
		if !filled(content) {
			continue
		}
		title := ""
		if index < len(titles) {
			title = phpTrim(titles[index])
		}
		note := ""
		if index < len(notes) {
			note = phpTrim(notes[index])
		}

		sameTitle := index < len(existing) && title != "" && title == existing[index].Title

		var target int
		matched := false
		targetSet := false

		if title != "" {
			if idx, ok := byTitle[title]; ok {
				target, matched, targetSet = idx, true, true
			}
		}
		if !targetSet && positional && index < len(existing) && (singlePage || sameTitle) {
			target, matched, targetSet = index, false, true
		}
		if !targetSet {
			// A titled page that matches nothing is a new chapter: append it,
			// unless this exact signature was already present (repeat feed).
			if title != "" {
				sig := title + "\x00" + content
				if seen[sig] > 0 {
					seen[sig]--
					continue
				}
				appended = append(appended, Page{Title: title, Note: note, Content: content})
			}
			continue
		}

		if written[target] {
			continue // the same page must not be written twice in one response
		}
		written[target] = true
		pages[target].Content = content
		// The title is always preserved (v11 keeps the existing title). The
		// note is only replaced when the page was located by unique title and
		// this is not a single-page-to-single-page update and the feed carries
		// a non-empty note; otherwise the original note is kept.
		if matched && !singlePage && note != "" {
			pages[target].Note = note
		}
	}

	result := pages
	if len(appended) > 0 {
		result = append(pages, appended...)
	}
	return result, !reflect.DeepEqual(result, existing)
}

// ParseMangaSources parses the incoming manga feed into chapter sources
// (v11 CollectIngestService::parseMangaSources). Source names are deduplicated
// in order and assigned sequential sids starting at 1. An empty play_from
// yields no sources.
func ParseMangaSources(item Item) []MangaSource {
	from := phpTrim(item.PlayFrom)
	if phpEmpty(from) {
		return nil
	}

	var names []string
	if strings.Contains(from, Separator) {
		names = strings.Split(from, Separator)
	} else {
		names = strings.Split(from, ",")
	}
	groups := splitGroups(item.PlayURL)

	result := make([]MangaSource, 0)
	seen := make(map[string]bool)
	for index, name := range names {
		name = phpTrim(name)
		if name == "" || seen[name] {
			continue
		}
		var group string
		if index < len(groups) {
			group = groups[index]
		}
		episodes := parseEpisodes(group)
		chapters := make([]MangaChapter, 0, len(episodes))
		for _, ep := range episodes {
			pages := splitChapterPages(ep.URL)
			ch := MangaChapter{NID: ep.NID, Name: ep.Name, Pages: []string{}}
			if len(pages) == 0 {
				ch.URL = ep.URL
			} else {
				ch.Pages = pages
			}
			chapters = append(chapters, ch)
		}
		result = append(result, MangaSource{
			SID:      len(result) + 1,
			Name:     name,
			Chapters: chapters,
		})
		seen[name] = true
	}
	return result
}

// MergeMangaSources appends incoming chapter sources whose name is not already
// present, keeping every existing source verbatim (v11
// CollectIngestService::mergeMangaSources). New sources get the next free sid
// (max existing sid + 1, then incremented). A nil result means no new source,
// i.e. nothing changed.
func MergeMangaSources(existing []MangaSource, item Item) ([]MangaSource, bool) {
	incoming := ParseMangaSources(item)

	names := make(map[string]bool, len(existing))
	maxSID := 0
	for _, s := range existing {
		names[s.Name] = true
		if s.SID > maxSID {
			maxSID = s.SID
		}
	}

	changed := false
	result := append([]MangaSource(nil), existing...)
	for _, src := range incoming {
		if names[src.Name] {
			continue
		}
		maxSID++
		src.SID = maxSID
		result = append(result, src)
		names[src.Name] = true
		changed = true
	}

	if !changed {
		return nil, false
	}
	return result, true
}

// splitGroups mirrors PlayListCodec::splitGroups: "$$$"-split of a group list,
// with PHP empty() semantics on the raw string (empty or "0" yields no groups).
func splitGroups(raw string) []string {
	if phpEmpty(raw) {
		return nil
	}
	return strings.Split(raw, Separator)
}

// parseEpisodes mirrors PlayListCodec::parseEpisodes: "#"-split episode list,
// each "name$url" (an optional third "$from" segment is ignored). A missing or
// empty url segment means the whole segment is the url and the name is the
// generated "第N集".
func parseEpisodes(urlOne string) []MangaChapter {
	var eps []MangaChapter
	for key, val := range strings.Split(urlOne, "#") {
		if phpEmpty(val) {
			continue
		}
		nid := key + 1
		if nid > MaxNID {
			break
		}
		seg := strings.Split(val, "$")
		title := seg[0]
		urlPart := ""
		if len(seg) > 1 {
			urlPart = seg[1]
		}
		name, url := "", ""
		if phpEmpty(urlPart) {
			name = fmt.Sprintf("第%d集", nid)
			url = title
		} else {
			name = title
			url = urlPart
		}
		eps = append(eps, MangaChapter{NID: nid, Name: name, URL: url})
	}
	return eps
}

// schemePrefix matches v11 splitChapterPages' address shape test
// (CollectIngestService.php:1326): a scheme ("scheme:") or a leading "/".
var schemePrefix = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.\-]*:|/)`)

// splitChapterPages mirrors CollectIngestService::splitChapterPages (issue
// #279): a comma-separated list of two or more address-like segments is split
// into pages (so a one-chapter-many-images list fits the pages column with the
// url left empty); otherwise the address stays a single url.
func splitChapterPages(url string) []string {
	raw := strings.Split(url, ",")
	parts := make([]string, 0, len(raw))
	for _, p := range raw {
		p = phpTrim(p)
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) < 2 {
		return nil
	}
	for _, p := range parts {
		if !schemePrefix.MatchString(p) {
			return nil
		}
	}
	return parts
}

// phpEmpty mirrors PHP empty() on strings: both "" and "0" are empty.
func phpEmpty(s string) bool {
	return s == "" || s == "0"
}

// phpTrim mirrors PHP trim() without an explicit character mask: it strips
// exactly the six characters PHP strips by default (space, \t, \n, \r, NUL and
// vertical tab) and leaves everything else — including the Unicode whitespace
// (NBSP, full-width space, form feed, ...) that strings.TrimSpace would also
// strip. The collect fields come from v11 whose guards call trim(), so
// matching that exact set keeps titles/notes/sources containing such characters
// from being silently emptied.
func phpTrim(s string) string {
	return strings.Trim(s, " \t\n\r\x00\x0B")
}

// filled mirrors v11 CollectIngestService::filled: trimmed, non-empty and not
// the literal "0".
func filled(s string) bool {
	s = phpTrim(s)
	return s != "" && s != "0"
}
