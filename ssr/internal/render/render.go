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
	defaultverify "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/html-public-verify-twig"
	kanjuactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/actor"
	kanjuverify "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/html-public-verify-twig"
	luluactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/actor"
	luluverify "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/html-public-verify-twig"
)

//go:embed templates/*.html
var templatesFS embed.FS

// ErrUnknownTemplate reports a template name that is not in the trusted set.
var ErrUnknownTemplate = errors.New("unknown template")

var templates = template.Must(i18n.New("pages", "default").ParseFS(templatesFS, "templates/*.html"))

// Render executes the model's template into w. Actor pages (template
// <theme>/actor/{index,detail}) are dispatched to the per-theme actor adapter
// entry points (RenderIndex/RenderDetail); every other template must match an
// embedded templates/*.html file.
func Render(w io.Writer, m page.Model) error {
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
		m.Data.ChannelNav = i18n.ChannelNav(m.Data.ChannelNav, r.Lang)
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

func renderPage(w io.Writer, m page.Model) error {
	switch m.Template {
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
