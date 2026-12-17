package rssfeed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// render mirrors v11 RssFeedService::render: an XMLWriter-driven document whose
// root is <rss version="2.0" xmlns:atom=...> for index and <urlset> otherwise
// (google adds the sitemap/image/video namespaces). The content rows iterate
// vod then art — the same order v11's `['vod' => ..., 'art' => ...]` map yields.
func (s *Service) render(ctx context.Context, variant, base, name, description string, hidden []int64) (string, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	b.WriteString("\n")

	root := "urlset"
	if variant == "index" {
		root = "rss"
	}
	b.WriteString("<" + root)
	switch variant {
	case "index":
		b.WriteString(` version="2.0" xmlns:atom="http://www.w3.org/2005/Atom"`)
	case "google":
		b.WriteString(` xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"` +
			` xmlns:image="http://www.google.com/schemas/sitemap-image/1.1"` +
			` xmlns:video="http://www.google.com/schemas/sitemap-video/1.1"`)
	}
	b.WriteString(">")

	if variant == "index" {
		b.WriteString("<channel>")
		element(&b, "title", name)
		element(&b, "language", "zh-cn")
		element(&b, "pubDate", s.now().Format("2006-01-02 15:04:05"))
		element(&b, "generator", "Rss Powered By "+hostOf(base))
		element(&b, "description", description)
		element(&b, "link", base)
	}

	for _, kind := range []urlrule.Kind{urlrule.KindVod, urlrule.KindArt} {
		rows, err := s.feed(ctx, kind, hidden)
		if err != nil {
			return "", err
		}
		for _, row := range rows {
			if err := s.writeEntry(ctx, &b, variant, kind, base, row); err != nil {
				return "", err
			}
		}
	}

	if variant == "index" {
		b.WriteString("</channel>")
	}
	b.WriteString("</" + root + ">")
	return b.String(), nil
}

// feed calls the content feeder for a kind, degrading a nil feeder to an empty
// result (a site with no content still serves an empty feed, never an error).
func (s *Service) feed(ctx context.Context, kind urlrule.Kind, hidden []int64) ([]FeedRow, error) {
	if s.feeder == nil {
		return nil, nil
	}
	return s.feeder.Feed(ctx, kind, hidden)
}

// writeEntry renders one content row as an <item> (index) or <url> (others),
// mirroring v11 RssFeedService::render's per-row block, including the google
// image/video sub-elements and the vod-only video:video block.
func (s *Service) writeEntry(ctx context.Context, b *strings.Builder, variant string, kind urlrule.Kind, base string, row FeedRow) error {
	params := urlrule.Params{
		"id":      row.ID,
		"type_id": row.TypeID,
		"year":    int64(row.UpdatedAt.Year()),
		"month":   int64(row.UpdatedAt.Month()),
		"day":     int64(row.UpdatedAt.Day()),
		"page":    int64(1),
		"sid":     int64(1),
		"nid":     int64(1),
	}
	en, err := s.urlRule.ResolveAlias(kind, row.ID, row.En)
	if err != nil {
		return err
	}
	params["en"] = en
	typeEn, err := s.urlRule.ResolveAlias(urlrule.KindType, row.TypeID, row.TypeEn)
	if err != nil {
		return err
	}
	params["type_en"] = typeEn

	path, err := s.urlRule.Build(ctx, kind, params)
	if err != nil {
		return err
	}
	// v11 $url = $base . build(...): every emitted item/url address is the
	// absolute URL, base + the url_rule-built path.
	loc := base + path

	item := "url"
	if variant == "index" {
		item = "item"
	}
	b.WriteString("<" + item + ">")
	if variant == "index" {
		element(b, "title", row.Name+" "+row.Remarks)
		element(b, "link", loc)
		element(b, "guid", loc)
		element(b, "description", stripTags(row.Content))
		element(b, "pubDate", row.UpdatedAt.Format("2006-01-02 15:04:05"))
	} else {
		element(b, "loc", loc)
		if variant == "google" {
			b.WriteString("<image:image>")
			element(b, "image:loc", row.Pic)
			b.WriteString("</image:image>")
			if kind == urlrule.KindVod {
				playURL, err := s.urlRule.Build(ctx, urlrule.KindPlay, params)
				if err != nil {
					return err
				}
				b.WriteString("<video:video>")
				element(b, "video:title", row.Name)
				element(b, "video:content_loc", base+playURL)
				element(b, "video:category", row.TypeName)
				element(b, "video:view_count", strconv.FormatInt(row.Hits, 10))
				element(b, "video:description", stripTags(row.Content))
				b.WriteString("</video:video>")
			}
		} else {
			element(b, "lastmod", row.UpdatedAt.Format("2006-01-02 15:04:05"))
			element(b, "changefreq", "always")
			element(b, "priority", "1.0")
		}
	}
	b.WriteString("</" + item + ">")
	return nil
}

// element writes <name>escaped(scrubbed(value))</name>, mirroring v11
// RssFeedService::element: mb_scrub the value to valid UTF-8, drop code points
// outside the XML 1.0 character range, then escape &, < and > exactly as
// XMLWriter::writeElement does for text content.
func element(b *strings.Builder, name, value string) {
	b.WriteString("<" + name + ">")
	b.WriteString(xmlEscapeText(scrubXMLText(value)))
	b.WriteString("</" + name + ">")
}

// scrubXMLText mirrors v11 RssFeedService::element's two-step sanitization:
// mb_scrub replaces invalid UTF-8 byte sequences with U+FFFD, then the regex
// strips every code point outside the XML 1.0 Char production
// (#x9 | #xA | #xD | [#x20-#xD7FF] | [#xE000-#xFFFD] | [#x10000-#x10FFFF]).
func scrubXMLText(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if validXMLRune(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func validXMLRune(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD ||
		(r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD) ||
		(r >= 0x10000 && r <= 0x10FFFF)
}

// xmlEscapeText escapes &, < and > for text content, matching libxml2's
// text-content escaping used by PHP XMLWriter::writeElement (no quote escaping
// in text context; attributes are all fixed constants in this slice).
func xmlEscapeText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// stripTags mirrors PHP strip_tags(): it removes HTML/PHP tag spans (<...>)
// while keeping the text between them. A < only starts a tag when the byte
// after it is not ASCII whitespace (so "2 < 3" keeps its "<"); a lone trailing
// "<" is stripped; HTML comments are removed to the closing "-->"; a ">" is
// ignored while inside a quoted attribute value. This is a faithful port of the
// same helper the metadata package carries (unexported there).
func stripTags(s string) string {
	var b strings.Builder
	i, n := 0, len(s)
	for i < n {
		if s[i] == '<' {
			if i+3 < n && s[i+1] == '!' && s[i+2] == '-' && s[i+3] == '-' {
				i += 4
				for i < n {
					if i+2 < n && s[i] == '-' && s[i+1] == '-' && s[i+2] == '>' {
						i += 3
						break
					}
					i++
				}
				continue
			}
		}
		if s[i] == '<' && !(i+1 < n && isASCIISpace(s[i+1])) {
			i++
			quote := byte(0)
			for i < n {
				c := s[i]
				if c == '\'' || c == '"' {
					if quote == 0 {
						quote = c
					} else if quote == c {
						quote = 0
					}
				} else if c == '>' && quote == 0 {
					i++
					break
				}
				i++
			}
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isASCIISpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	default:
		return false
	}
}

// hostOf returns the host of base (v11 parse_url($base, PHP_URL_HOST)).
func hostOf(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
