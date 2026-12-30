// Package render renders a typed page model with html/template.
//
// Templates are trusted, versioned assets embedded in this module. They never
// execute user code; html/template applies contextual escaping to every model
// field, so first-screen content is safe and readable without JavaScript.
package render

import (
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	defaultactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/actor"
	defaultRSS "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/content_rss"
	defaultverify "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/html-public-verify-twig"
	kanjuactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/actor"
	kanjuRSS "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/content_rss"
	kanjuverify "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/html-public-verify-twig"
	lulu "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu"
	luluactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/actor"
	luluRSS "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/content_rss"
	luluverify "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/html-public-verify-twig"
)

//go:embed templates/*.html templates/default/home.html templates/kanju/home.html
var templatesFS embed.FS

// ErrUnknownTemplate reports a template name that is not in the trusted set.
var ErrUnknownTemplate = errors.New("unknown template")

var templates = template.Must(i18n.New("pages", "default").ParseFS(templatesFS, "templates/*.html"))

// Render executes a trusted template with the resolved site language.
func Render(w io.Writer, m page.Model) error {
	if module := m.Data.RSSModule; module != "" {
		if m.Language == nil || m.Title == "" || m.Canonical == "" {
			return ErrUnknownTemplate
		}
		lang := m.Language.Lang
		channel := defaultRSS.Channel{Title: m.Title, Link: m.Canonical, Description: m.Description, Language: lang, Generator: m.Data.Generator, Webmaster: m.Data.Webmaster}
		switch m.Template {
		case "default/content_rss":
			return defaultRSS.Render(w, defaultRSS.RssPage{Module: module, Lang: lang, RSS: channel})
		case "kanju/content_rss":
			return kanjuRSS.Render(w, kanjuRSS.RssPage{Module: module, Lang: lang, RSS: kanjuRSS.Channel(channel)})
		case "lulu/content_rss":
			return luluRSS.Render(w, luluRSS.RssPage{Module: module, Lang: lang, RSS: luluRSS.Channel(channel)})
		}
		return ErrUnknownTemplate
	}
	// Models predating the routing contract keep their script-free shell
	// when no alternate language is requested. Production always sends it.
	legacy := m.Language == nil
	r := i18n.Routing{}
	if m.Language != nil {
		r = *m.Language
	} else if a := m.Data.Actors; a != nil {
		r.Lang = a.Lang
		r.Routed = a.Lang != ""
	} else if v := m.Data.Verify; v != nil {
		r.Lang = v.Lang
		r.Routed = v.Lang != ""
	}
	if theme, _, ok := strings.Cut(m.Template, "/"); ok {
		r.Theme = theme
	}
	r = r.Normalize()
	m.Language = &r
	if m.Data.ChannelNav != "" {
		m.Data.ChannelNav = i18n.RoutedNav(m.Data.ChannelNav, r)
	}
	if a := m.Data.Actors; a != nil {
		copyActor := *a
		copyActor.Lang = r.Lang
		m.Data.Actors = &copyActor
		if strings.HasSuffix(m.Template, "/actor/index") && r.Lang != i18n.Default {
			if m.Title == "" || legacy && (m.Title == "演员" || m.Title == "演员首页") {
				m.Title = i18n.T(r.Theme, "pt_actor", r.Lang)
			}
			if m.Description == "" {
				m.Description = m.Title
			}
			if m.Keywords == "" {
				m.Keywords = m.Title
			}
		}
	}
	if m.Data.Verify == nil && strings.HasSuffix(m.Template, "/public/verify") {
		m.Data.Verify = &page.VerifyData{}
	}
	if v := m.Data.Verify; v != nil {
		copyVerify := *v
		copyVerify.Lang = r.Lang
		m.Data.Verify = &copyVerify
	}
	if legacy && r.Lang == i18n.Default {
		return renderPage(w, m)
	}
	return i18n.Document(w, r, func(out io.Writer) error { return renderPage(out, m) })
}

var homeDefault = template.Must(i18n.New("index", "default").ParseFS(templatesFS, "templates/default/home.html"))
var homeKanju = template.Must(i18n.New("index", "kanju").ParseFS(templatesFS, "templates/kanju/home.html"))

func PasswordWall(out io.Writer, lang, action string) error {
	return templates.ExecuteTemplate(out, "password.html", struct{ Lang, Action string }{lang, action})
}

func renderPage(w io.Writer, m page.Model) error {
	switch m.Template {
	case "default/index":
		return homeDefault.ExecuteTemplate(w, "home.html", m)
	case "kanju/index":
		return homeKanju.ExecuteTemplate(w, "home.html", m)
	case "lulu/index":
		section := lulu.Section{Title: i18n.T("lulu", "pt_vod", m.Language.Lang, "视频"), MoreHref: m.Language.Prefix(m.Language.Lang) + "/vod"}
		for _, item := range m.Data.Items {
			section.Items = append(section.Items, lulu.Item{Title: item.Title, URL: item.URL, Pic: item.Pic})
		}
		return lulu.Render(w, lulu.HomePage{SiteName: m.Title, Title: m.DocumentTitle, Lang: m.Language.Lang, Canonical: m.Canonical, Description: m.Description, Keywords: m.Keywords, Robots: m.Robots, Sections: []lulu.Section{section}, ChannelNav: m.Data.ChannelNav, Prev: m.Data.Prev, Next: m.Data.Next, Prefix: m.Language.Prefix(m.Language.Lang)})
	case "default/actor/index":
		return defaultactor.RenderIndex(w, m)
	case "default/actor/detail":
		return defaultactor.RenderDetail(w, m)
	case "kanju/actor/index":
		return kanjuactor.RenderIndex(w, m)
	case "kanju/actor/detail":
		return kanjuactor.RenderDetail(w, m)
	case "lulu/actor/index":
		return luluactor.RenderIndex(w, m)
	case "lulu/actor/detail":
		return luluactor.RenderDetail(w, m)
	case "default/public/verify":
		return renderDefaultVerify(w, m)
	case "kanju/public/verify":
		return renderKanjuVerify(w, m)
	case "lulu/public/verify":
		return renderLuluVerify(w, m)
	}
	if theme, name, ok := strings.Cut(m.Template, "/"); ok {
		return renderPublic(w, theme, name, m)
	}
	if m.Template != "page.html" && m.Template != "verify.html" && m.Template != "publish.html" && m.Template != "member.html" && m.Template != "media.html" && m.Template != "updates.html" && m.Template != "midnight.html" {
		return ErrUnknownTemplate
	}
	t := templates.Lookup(m.Template)
	if t == nil {
		return fmt.Errorf("%w: %s", ErrUnknownTemplate, m.Template)
	}
	return t.Execute(w, m)
}

// renderDefaultVerify maps the verify-wall model onto the default theme
// public/verify captcha form (v11 VerifyWall::page).
func renderDefaultVerify(w io.Writer, m page.Model) error {
	v := m.Data.Verify
	if v == nil {
		v = &page.VerifyData{}
	}
	return defaultverify.Render(w, defaultverify.Page{
		SiteName:     v.SiteName,
		Lang:         v.Lang,
		VerifyType:   v.VerifyType,
		VerifyCookie: v.VerifyCookie,
	})
}

// renderKanjuVerify maps the verify-wall model onto the kanju public/verify
// notice page.
func renderKanjuVerify(w io.Writer, m page.Model) error {
	v := m.Data.Verify
	if v == nil {
		v = &page.VerifyData{}
	}
	return kanjuverify.Render(w, kanjuverify.Page{
		Routing:  m.Language,
		SiteName: v.SiteName,
		Lang:     v.Lang,
		Title:    v.Title,
	})
}

// renderLuluVerify maps the verify-wall model onto the lulu public/verify
// notice page.
func renderLuluVerify(w io.Writer, m page.Model) error {
	v := m.Data.Verify
	if v == nil {
		v = &page.VerifyData{}
	}
	return luluverify.Render(w, luluverify.Page{
		Routing:   m.Language,
		SiteName:  v.SiteName,
		Lang:      v.Lang,
		Title:     v.Title,
		PageTitle: v.Title,
	})
}
