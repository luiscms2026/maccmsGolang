// Package i18n owns the local, immutable theme resources used by SSR. Only
// routing state and business data travel over the internal page API.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
)

const Default = "zh-Hans"

func Supported(lang string) bool {
	switch lang {
	case Default, "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt":
		return true
	}
	return false
}

// messages.json: v11 5dea46f1e widget/i18n.twig (identical entries shared,
// differences theme-qualified) and default strings_*.properties. client.json
// contains the message data, not executable code, from the two app-i18n packs.
//
//go:embed messages.json client.json labels.json
var resources embed.FS

func load[T any](name string) T {
	var out T
	data, err := resources.ReadFile(name)
	if err != nil {
		panic(err)
	}
	if err = json.Unmarshal(data, &out); err != nil {
		panic(err)
	}
	return out
}

var messages = load[map[string]map[string]string]("messages.json")
var labels = load[map[string]map[string]string]("labels.json")

// T mirrors T.t(key, lang): requested language, simplified Chinese, key.
// The optional fallback is the original default-theme template literal.
func T(theme, key, lang string, fallback ...string) string {
	if theme == "default" {
		switch key {
		case "pt_actor":
			key = "ui_696204cd45"
		case "pt_manga":
			key = "title_manga"
		case "read_toc":
			key = "art_read_toc"
		}
	}
	row := messages[theme+":"+key]
	if row == nil && (theme == "kanju" || theme == "lulu") {
		row = messages[key]
	}
	if row == nil && strings.HasPrefix(key, "default:") {
		row = messages[key]
	}
	if row == nil {
		row = labels[key]
	}
	if lang == "" {
		lang = Default
	}
	if len(fallback) > 0 && lang == Default {
		return fallback[0]
	}
	if s := row[lang]; s != "" {
		return s
	}
	if len(fallback) > 0 && theme == "default" && !(lang == "zh-Hant" && row[Default] != "") {
		return fallback[0]
	}
	if s := row[Default]; s != "" {
		return s
	}
	if len(fallback) > 0 {
		return fallback[0]
	}
	return key
}

// Template-only labels are addressed by their source text. This is used for
// the fixed filter choices, never a reverse lookup of CMS-provided strings.
var filters = func() map[string]string {
	out := map[string]string{}
	for k, row := range messages {
		if strings.HasPrefix(k, "default:ui_") || strings.HasPrefix(k, "default:string_show_") {
			text := row[Default]
			if out[text] == "" || k < out[text] {
				out[text] = k
			}
		}
	}
	return out
}()

func UI(lang, text string) string {
	if key := filters[text]; key != "" {
		return T("default", key, lang, text)
	}
	return T("default", text, lang, text)
}

func Count(theme, key, lang string, n any) string {
	return strings.ReplaceAll(T(theme, key, lang), "{n}", fmt.Sprint(n))
}

// Chapter formats only a missing title, never a title supplied by the CMS.
func Chapter(theme, lang, title string, n any) string {
	if title != "" {
		return title
	}
	if theme == "default" {
		theme = "kanju"
	}
	return strings.ReplaceAll(T(theme, "read_chapter_n", lang), "{n}", fmt.Sprint(n))
}

// New installs language-neutral functions at parse time. The active locale is
// always a template argument, never mutable state on a shared template.
func New(name, theme string) *template.Template {
	return template.New(name).Funcs(template.FuncMap{
		"t":       func(key, lang string, fallback ...string) string { return T(theme, key, lang, fallback...) },
		"chapter": func(lang, title string, n any) string { return Chapter(theme, lang, title, n) },
		"ui":      UI,
		"pageCount": func(lang string, n, total any) string {
			return strings.ReplaceAll(Count(theme, "第 {n} 页 / 共 {total} 页", lang, n), "{total}", fmt.Sprint(total))
		},
		"pageAlt": func(lang, name string, n any) string {
			return strings.ReplaceAll(Count(theme, "manga_page_alt", lang, n), "{name}", name)
		},
		"formatCount": func(key, lang string, n any) string { return Count(theme, key, lang, n) },
	})
}
