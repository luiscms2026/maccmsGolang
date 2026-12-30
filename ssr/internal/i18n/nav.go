package i18n

import (
	"html"
	"html/template"
	"regexp"
)

// ChannelNav is an already escaped page-builder fragment, not page source.
// Like lang-switch.js only translate explicitly marked text/ARIA slots;
// dynamic category names and custom, unmarked module labels stay untouched.
var navSlot = regexp.MustCompile(`(<span data-lang="([a-zA-Z0-9_]+)">)([^<]*)(</span>)|(aria-label=")([^"]*)(" data-lang-aria-label="([a-zA-Z0-9_]+)")`)

var localRoute = regexp.MustCompile(` href="/(?:actor|role|art|vod|type|live|manga|website|search|map|topic|plot|label|gbook|comment|ai-chat)(?:[/"?])`)

func RoutedNav(nav template.HTML, routing Routing) template.HTML {
	localized := ChannelNav(nav, routing.Lang)
	prefix := routing.Prefix(routing.Lang)
	if prefix == "" {
		return localized
	}
	return template.HTML(localRoute.ReplaceAllStringFunc(string(localized), func(link string) string {
		return ` href="` + prefix + link[len(` href="`):]
	}))
}

func ChannelNav(nav template.HTML, lang string) template.HTML {
	if lang == Default || !Supported(lang) {
		return nav
	}
	out := navSlot.ReplaceAllStringFunc(string(nav), func(slot string) string {
		m := navSlot.FindStringSubmatch(slot)
		prefix, key, suffix := m[1], m[2], m[4]
		if key == "" {
			prefix, key, suffix = m[5], m[8], m[7]
		}
		switch key {
		case "string_manga":
			key = "title_manga"
		case "string_live":
			key = "title_live"
		}
		if text := T("default", key, lang, ""); text != "" {
			return prefix + html.EscapeString(text) + suffix
		}
		return slot
	})
	return template.HTML(out)
}
