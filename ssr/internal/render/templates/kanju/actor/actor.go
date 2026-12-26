// Package actor adapts the typed internal page model (page.Model with
// page.Data.Actors) to the kanju (看剧) theme actor list and detail renderers,
// exposing the two exported entrypoints required by the internal page
// contract:
//
//	RenderIndex(w io.Writer, m page.Model) error
//	RenderDetail(w io.Writer, m page.Model) error
//
// It is a thin, non-rendering adapter: the per-page first screen is owned by
// the sibling actor_index and actor_detail packages, which this package
// reuses so the theme keeps exactly one implementation of each page. The
// shared render dispatch that learns to select this entrypoint for
// template `kanju/actor/{index,detail}` (and the public CSS wiring) belongs
// to W07 and is intentionally not performed here.
//
// The SSR process never talks to business storage: m.Data.Actors is the only
// rendering input, produced by the internal page API. When m.Data.Actors is
// nil the adapter renders the same empty-state document the sibling packages
// produce for a zero model (actor list: "暂无内容"; actor detail: the
// "演员详情" fallback with the placeholder poster), so a missing projection
// degrades to a valid, no-JS first screen instead of panicking.
package actor

import (
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/actor_detail"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/actor_index"
)

// RenderIndex renders the kanju actor list first screen (/actor or
// /{lang}/actor) from the internal page model. It adapts page.Data.Actors
// (site_name, lang, keywords, alternates, items, pagination) plus the shared
// page-level SEO fields (title/description/canonical/robots) to the
// actor_index.Page model and delegates to actor_index.Render.
func RenderIndex(w io.Writer, m page.Model) error {
	var a page.ActorData
	if m.Data.Actors != nil {
		a = *m.Data.Actors
	}

	p := actor_index.Page{
		Routing:     m.Language,
		SiteName:    a.SiteName,
		Title:       m.Title,
		Description: m.Description,
		Keywords:    firstNonEmpty(m.Keywords, a.Keywords),
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		Alternates:  indexAlternates(a.Alternates),
		Items:       indexCards(a.Items),
		Pagination: actor_index.Pagination{
			Page:       a.Pagination.Page,
			PerPage:    a.Pagination.PerPage,
			Total:      int(a.Pagination.Total),
			TotalPages: a.Pagination.TotalPages,
		},
	}
	return actor_index.Render(w, p)
}

// RenderDetail renders the kanju actor detail first screen (/actor/{id} or
// /{lang}/actor/{id}) from the internal page model. It adapts page.Data.Actors
// (site_name, lang, and the actor object) plus the shared page-level SEO
// fields to the actor_detail.DetailPage model and delegates to
// actor_detail.Render.
//
// Faithful to v11: the kanju actor detail page renders the actor profile only
// (name, cover, remarks, class tags, area, blurb, content). The controller
// passes related_vods/roles to the template, but kanju's actor/detail.twig
// never reads them, so no related grid is rendered — related_vods/roles are
// therefore deliberately not mapped into the renderer here (per B02, the
// theme's own behaviour is preserved rather than normalised across themes).
func RenderDetail(w io.Writer, m page.Model) error {
	p := actor_detail.DetailPage{
		BodyHTML:    m.Data.BodyHTML,
		Routing:     m.Language,
		Description: m.Description,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
	}
	if m.Data.Actors != nil {
		p.SiteName = m.Data.Actors.SiteName
		p.Lang = m.Data.Actors.Lang
		p.Keywords = firstNonEmpty(m.Keywords, m.Data.Actors.Keywords)
		p.Alternates = detailAlternates(m.Data.Actors.Alternates)
		if m.Data.Actors.Actor != nil {
			p.Actor = detailActor(*m.Data.Actors.Actor)
		}
	}
	return actor_detail.Render(w, p)
}

// indexAlternates converts the internal page alternate projection to the
// actor_index alternate model (identical shape: lang + href).
func indexAlternates(alts []page.ActorAlternate) []actor_index.Alternate {
	out := make([]actor_index.Alternate, 0, len(alts))
	for _, a := range alts {
		out = append(out, actor_index.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}

// indexCards converts the internal page actor card projection to the
// actor_index card model. The kanju list card renders name/pic/remarks/
// blurb/area and resolves the link via the card's URL (server-resolved) with
// the url_play fallback; the remaining ActorCard fields are not read by the
// list renderer and are dropped.
func indexCards(items []page.ActorCard) []actor_index.Card {
	out := make([]actor_index.Card, 0, len(items))
	for _, c := range items {
		out = append(out, actor_index.Card{
			ID:      c.ID,
			Name:    c.Name,
			URL:     c.PlayURL,
			Pic:     c.Pic,
			Remarks: c.Remarks,
			Blurb:   c.Blurb,
			Area:    c.Area,
		})
	}
	return out
}

// detailAlternates converts the internal page alternate projection to the
// actor_detail alternate model (identical shape: lang + href).
func detailAlternates(alts []page.ActorAlternate) []actor_detail.Alternate {
	out := make([]actor_detail.Alternate, 0, len(alts))
	for _, a := range alts {
		out = append(out, actor_detail.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}

// detailActor converts the internal page actor card projection to the
// actor_detail actor model. It reproduces the v11 generic detail resolution:
// the cover uses pic with pic_thumb as fallback, the meta line uses area (the
// actor model has no year), and the sub line uses blurb with sub as fallback.
// The class tags map to the v11 classes array.
func detailActor(c page.ActorCard) actor_detail.Actor {
	pic := c.Pic
	if pic == "" {
		pic = c.PicThumb
	}
	blurb := c.Blurb
	if blurb == "" {
		blurb = c.Sub
	}
	return actor_detail.Actor{
		ID:      c.ID,
		Name:    c.Name,
		Pic:     pic,
		Remarks: c.Remarks,
		Tags:    c.Classes,
		Area:    c.Area,
		Blurb:   blurb,
		Content: c.Content,
	}
}

// firstNonEmpty returns a when non-empty, else b.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
