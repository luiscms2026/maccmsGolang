// Package render renders a typed page model with html/template.
//
// Templates are trusted, versioned assets embedded in this module. They never
// execute user code; html/template applies contextual escaping to every model
// field, so first-screen content is safe and readable without JavaScript.
package render

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	defaultactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/actor"
	defaultart "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/art"
	defaultverify "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/html-public-verify-twig"
	kanjuactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/actor"
	kanjuart "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/art"
	kanjuverify "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/html-public-verify-twig"
	luluactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/actor"
	luluart "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/art"
	luluverify "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/html-public-verify-twig"
)

//go:embed templates/*.html
var templatesFS embed.FS

// ErrUnknownTemplate reports a template name that is not in the trusted set.
var ErrUnknownTemplate = errors.New("unknown template")

var templates = template.Must(template.ParseFS(templatesFS, "templates/*.html"))

// Render executes the model's template into w. Actor pages (template
// <theme>/actor/{index,detail}) are dispatched to the per-theme actor adapter
// entry points (RenderIndex/RenderDetail); every other template must match an
// embedded templates/*.html file.
func Render(w io.Writer, m page.Model) error {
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
	case "default/art_index":
		return renderArtWithPrefix(w, m, defaultart.RenderIndex)
	case "default/art_detail":
		return renderArtWithPrefix(w, m, defaultart.RenderDetail)
	case "default/art_read":
		return renderArtWithPrefix(w, m, defaultart.RenderRead)
	case "kanju/art_index":
		return renderArtWithPrefix(w, m, kanjuart.RenderIndex)
	case "kanju/art_detail":
		if isArtPassword(m) {
			return renderArtWithPrefix(w, m, kanjuart.RenderDetailPwd)
		}
		return renderArtWithPrefix(w, m, kanjuart.RenderDetail)
	case "kanju/art_read":
		return renderArtWithPrefix(w, m, kanjuart.RenderRead)
	case "lulu/art_index":
		return renderArtWithPrefix(w, m, luluart.RenderIndex)
	case "lulu/art_detail":
		if isArtPassword(m) {
			return renderArtWithPrefix(w, m, luluart.RenderDetailPwd)
		}
		return renderArtWithPrefix(w, m, luluart.RenderDetail)
	case "lulu/art_read":
		return renderArtWithPrefix(w, m, luluart.RenderRead)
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

// renderArtWithPrefix renders an article page into a buffer and, for a
// non-default language request, rewrites internal href/action/data-* URLs with
// the `/{lang}` prefix (v11 LangPrefixedLinks::apply) before writing to w.
func renderArtWithPrefix(w io.Writer, m page.Model, render func(io.Writer, page.Model) error) error {
	var buf bytes.Buffer
	if err := render(&buf, m); err != nil {
		return err
	}
	lang := ""
	if m.Data.Arts != nil {
		lang = m.Data.Arts.Lang
	}
	_, err := io.WriteString(w, langPrefixLinks(buf.String(), lang))
	return err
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
		SiteName:  v.SiteName,
		Lang:      v.Lang,
		Title:     v.Title,
		PageTitle: v.Title,
	})
}

// isArtPassword reports whether the article detail page is in the password-wall
// state (v11 Art.php::show detail_pwd branch), so kanju/lulu dispatch to their
// detail_pwd shell instead of the normal detail renderer.
func isArtPassword(m page.Model) bool {
	return m.Data.Arts != nil && m.Data.Arts.Password != nil && m.Data.Arts.Password.Pending
}
