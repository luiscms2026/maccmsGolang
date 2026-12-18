package publishgate

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Gate route constants (v11 app/web/controller/Index.php).
const (
	// EnterHref is the publish-gate "enter the site" link shown on the gate
	// page (Index::ENTER_HREF).
	EnterHref = "/site-publish/enter"

	// GroupHrefPrefix is the publish-group detail link prefix
	// (Index::GROUP_HREF_PREFIX).
	GroupHrefPrefix = "/site-publish/group/"
)

// Cookie names and lifetimes (PublishGate / Index::switchLang).
const (
	// EnteredCookieName is the "entered the site" cookie (PublishGate::
	// COOKIE_NAME), value "1", 365 days, path /.
	EnteredCookieName = "mac_publish_entered"
	// EnteredCookieTTL is PublishGate::COOKIE_TTL (365 days, seconds).
	EnteredCookieTTL = 31536000

	// LangCookieName is the content-language preference cookie written by
	// switchLang (Index::switchLang), 30 days, path /, httponly, samesite Lax.
	LangCookieName = "content_lang"
	// LangCookieTTL is switchLang's 30-day cookie lifetime (seconds).
	LangCookieTTL = 30 * 86400
)

// Group limits (PublishGate::parseGroups, copied from v10 PublishPage).
const (
	groupMax      = 20
	groupTitleMax = 80
	groupHintMax  = 500
	groupURLsMax  = 30
	linkMax       = 10
	switchBackMax = 512
)

// groupIDPattern is v11's group id regex: 1..32 chars of [a-z0-9_-]
// (route.php:371-372 and PublishGate::findGroupById).
var groupIDPattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// Group is one normalized publish group (PublishGate::parseGroups output
// shape: id, title, hint, urls).
type Group struct {
	ID    string
	Title string
	Hint  string
	URLs  []string
}

// Link is one legacy publish link (PublishGate::parseLinks output shape:
// display text + sanitized URL).
type Link struct {
	Name string
	URL  string
}

// ValidGroupID reports whether id matches the v11 group id regex
// [a-z0-9_-]{1,32}. It is the single validation used by both route matching
// and FindGroup, so a malformed id is a 404 at either layer.
func ValidGroupID(id string) bool {
	return groupIDPattern.MatchString(id)
}

// ParseGroups mirrors v11 PublishGate::parseGroups: it decodes the
// site.publish_groups JSON into a normalized group list. Syntax/structure
// errors yield an empty list (read-side semantics); each row is validated with
// the exact v10/v11 rules — id regex, title 1..80 UTF-8 chars (empty rejected),
// hint truncated to 500 UTF-8 chars, 1..30 sanitized URLs (a group with no
// surviving URL is dropped), at most 20 groups.
func ParseGroups(raw string) []Group {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	var data []map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil
	}

	out := make([]Group, 0, groupMax)
	for _, row := range data {
		if len(out) >= groupMax {
			break
		}
		if row == nil {
			continue
		}

		id, _ := row["id"].(string)
		if !ValidGroupID(id) {
			continue
		}

		title := strings.TrimSpace(strOr(row["title"]))
		if title == "" || utf8.RuneCountInString(title) > groupTitleMax {
			continue
		}

		hint := strings.TrimSpace(strOr(row["hint"]))
		if utf8.RuneCountInString(hint) > groupHintMax {
			hint = truncateRunes(hint, groupHintMax)
		}

		urls := groupURLs(row["urls"])
		if len(urls) == 0 {
			continue
		}

		out = append(out, Group{ID: id, Title: title, Hint: hint, URLs: urls})
	}
	return out
}

// groupURLs sanitizes a group's url list exactly like the v11 inner loop:
// at most groupURLsMax entries, each sanitized with SanitizeURL, empty results
// dropped.
func groupURLs(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, groupURLsMax)
	for _, u := range raw {
		if len(out) >= groupURLsMax {
			break
		}
		clean := SanitizeURL(strOr(u))
		if clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

// strOr returns the string form of a JSON value, defaulting to "" for nil,
// numbers/bools (the v11 (string) cast over a non-string would be "" since
// parseGroups only trusts string-shaped fields; a number id is simply not
// matched by the id regex anyway).
func strOr(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

// truncateRunes truncates s to at most n UTF-8 characters, mirroring
// v11 mb_substr($hint, 0, 500, 'UTF-8') (character count, not bytes).
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= n {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

// FindGroup mirrors v11 PublishGate::findGroupById: an id that does not match
// the group regex is treated exactly like a missing group (found=false, a
// 404), and otherwise the first group with the equal id is returned.
func FindGroup(groups []Group, id string) (Group, bool) {
	if !ValidGroupID(id) {
		return Group{}, false
	}
	for _, g := range groups {
		if g.ID == id {
			return g, true
		}
	}
	return Group{}, false
}

// SanitizeURL mirrors v11 PublishGate::sanitizeUrl: it allows http(s) absolute
// URLs and site-relative paths starting with "/" or ".", rejects
// javascript:/data: schemes, and — unlike v10 — also rejects the protocol-
// relative "//host" and "/\host" prefixes so a configured URL can never
// escape the site. An empty result means the URL must be dropped by the
// caller.
func SanitizeURL(url string) string {
	url = strings.TrimSpace(url)
	if url == "" {
		return ""
	}

	lower := asciiLower(url)
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") {
		return ""
	}

	if isSchemeURL(url) {
		return url
	}

	switch url[0] {
	case '.':
		return url
	case '/':
		if len(url) > 1 && (url[1] == '/' || url[1] == '\\') {
			return ""
		}
		return url
	default:
		return ""
	}
}

// isSchemeURL reports whether url starts with http:// or https:// (ASCII
// case-insensitive), mirroring v11 preg_match('#^https?://#i').
func isSchemeURL(url string) bool {
	if len(url) < 7 {
		return false
	}
	lower := asciiLower(url)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// asciiLower lowercases only A-Z, mirroring PHP strtolower on a byte string.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// ParseLinks mirrors v11 PublishGate::parseLinks: the legacy multi-line
// "name|url" publish-links text, at most 10 entries, each line "display|url"
// with both parts non-empty and the url surviving SanitizeURL. Malformed
// lines are skipped, never an error.
func ParseLinks(raw string) []Link {
	raw = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(raw)
	lines := strings.Split(raw, "\n")
	out := make([]Link, 0, linkMax)
	for _, line := range lines {
		if len(out) >= linkMax {
			break
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		url := SanitizeURL(parts[1])
		if name == "" || url == "" {
			continue
		}
		out = append(out, Link{Name: name, URL: url})
	}
	return out
}

// Front-door filter keys (PublishGate::BLOCK_KEYS / INT_FILTER_KEYS, copied
// verbatim from v10 PublishPage::isFrontDoor).
var frontDoorIntKeys = map[string]bool{
	"tid": true, "rid": true, "pid": true, "sid": true, "nid": true,
}

var frontDoorBlockKeys = []string{
	"id", "ids", "wd", "tid", "rid", "pid", "sid", "nid", "class", "type",
	"file", "name", "en", "state", "area", "year", "lang", "letter",
	"actor", "director", "tag", "order", "by", "url", "sex", "version",
	"blood", "starsign", "domain",
}

// IsFrontDoor mirrors v11 PublishGate::isFrontDoor: the home root entry is a
// "front door" (triggers the publish gate) only when it is the first page, not
// an ajax request, and carries none of the common list/filter parameters with
// a non-zero (integer keys) or non-empty (other keys) value. query uses the
// PHP scalar semantics: the last value for a repeated key.
func IsFrontDoor(query map[string][]string) bool {
	page := 1
	if v, ok := scalarQueryValue(query, "page"); ok {
		page = phpInt(v)
	}
	if page != 1 {
		return false
	}

	ajax := 0
	if v, ok := scalarQueryValue(query, "ajax"); ok {
		ajax = phpInt(v)
	}
	if ajax != 0 {
		return false
	}

	for _, key := range frontDoorBlockKeys {
		vals, ok := query[key]
		if !ok || len(vals) == 0 {
			continue
		}
		value := vals[len(vals)-1]
		if frontDoorIntKeys[key] {
			if phpInt(value) != 0 {
				return false
			}
			continue
		}
		if value != "" {
			return false
		}
	}
	return true
}

// NoStoreHeaders mirrors v11 PublishGate::noStoreHeaders: the gate root entry
// and the group detail page forbid CDN / reverse-proxy / browser caching.
func NoStoreHeaders() map[string]string {
	return map[string]string{
		"Cache-Control": "no-store, private, max-age=0",
		"Pragma":        "no-cache",
	}
}
