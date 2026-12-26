// Package actor adapts the shared page model (page.Model + page.ActorData)
// to the lulu (噜噜视频) theme actor list and actor detail renderers.
//
// The internal page contract (docs/reference/internal-page-contract.md) puts
// the actor page content under page.data.actors; the page shell fields
// (title/description/canonical/robots) live on page.Model and the actor fields
// (site_name/lang/keywords/alternates/list_query/pagination/items/actor/
// related_vods/roles) live on page.ActorData. This package is the single seam
// that turns that shared model into the two theme-owned render entrypoints the
// contract requires:
//
//	RenderIndex(w io.Writer, m page.Model) error   -> lulu actor list page
//	RenderDetail(w io.Writer, m page.Model) error  -> lulu actor detail page
//
// It reuses the existing, fully tested feature slices under
// templates/lulu/actor_index and templates/lulu/actor_detail (which own the
// embedded html/template and the v11-faithful rendering logic); it does not
// duplicate their templates or logic. W07 owns the explicit dispatch of the
// server-selected template name (lulu/actor/{index,detail}) to these two
// entrypoints and the cross-process contract integration test.
//
// Faithfulness notes (kept per-theme, per B02 "按 v11 现状复现"):
//
//   - The lulu actor list page renders no filter bar: the generic
//     _generic/list.twig only emits filter chips for the vod module or for
//     `categories`, and Actor::index() passes neither. Its pager is the
//     browse_pager non-template branch, so links are plain "?page=N" and do
//     not re-append list_query (v11 does not preserve filters in lulu actor
//     pager links). ActorData.ListQuery is therefore intentionally unused here
//     and is carried through the wire contract only.
//   - The lulu actor detail page renders no related grid: Actor::show() passes
//     `related_vods`/`roles`, but _generic/detail.twig reads `related`, which
//     the actor controller never sets. ActorData.RelatedVods and
//     ActorData.Roles are therefore not mapped into the detail page's related
//     grid (actor_detail.Page.Related stays empty). The default theme renders
//     them in dedicated sections; lulu does not — this is a theme difference,
//     not a defect.
//   - URL generation belongs to the server. When ActorCard.URL is empty the
//     theme slices apply v11's own content_card fallback chain (series type ->
//     /series/{id}, otherwise /play/{id}/1/1.html, otherwise "#"); the server
//     is expected to pre-resolve URL where a site overrides url_rule.
package actor

import (
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/actor_detail"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/actor_index"
)

// RenderIndex renders the lulu actor list first screen from the shared page
// model. A nil Data.Actors is treated as an empty actor list: the actor list
// page carries no identity or permission data, so an empty first screen is
// safe and readable without business storage.
func RenderIndex(w io.Writer, m page.Model) error {
	a := m.Data.Actors
	if a == nil {
		a = &page.ActorData{}
	}
	return actor_index.Render(w, actor_index.Page{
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
	})
}

// RenderDetail renders the lulu actor detail first screen from the shared page
// model. A nil Data.Actors (or a nil Data.Actors.Actor) renders the empty
// detail shell — the "演员详情" title fallback and the placeholder poster —
// rather than panicking; the contract requires the server to always provide
// `actor`, but the renderer stays total on malformed input.
func RenderDetail(w io.Writer, m page.Model) error {
	a := m.Data.Actors
	if a == nil {
		a = &page.ActorData{}
	}
	return actor_detail.Render(w, actor_detail.Page{
		BodyHTML:    m.Data.BodyHTML,
		Social:      m.Social,
		Routing:     m.Language,
		SiteName:    a.SiteName,
		Title:       m.Title,
		Description: m.Description,
		Keywords:    firstNonEmpty(m.Keywords, a.Keywords),
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		Alternates:  detailAlternates(a.Alternates),
		Actor:       detailActor(a.Actor),
	})
}

func indexAlternates(in []page.ActorAlternate) []actor_index.Alternate {
	if len(in) == 0 {
		return nil
	}
	out := make([]actor_index.Alternate, 0, len(in))
	for _, a := range in {
		out = append(out, actor_index.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}

func detailAlternates(in []page.ActorAlternate) []actor_detail.Alternate {
	if len(in) == 0 {
		return nil
	}
	out := make([]actor_detail.Alternate, 0, len(in))
	for _, a := range in {
		out = append(out, actor_detail.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}

// indexCards maps the shared ActorCard projection onto the lulu actor list
// card. The actor list item carries name/pic/remarks/blurb/area and no
// sub/year/pic_thumb, so the secondary line is blurb (fallback area).
func indexCards(in []page.ActorCard) []actor_index.Card {
	if len(in) == 0 {
		return nil
	}
	out := make([]actor_index.Card, 0, len(in))
	for _, c := range in {
		out = append(out, actor_index.Card{
			ID:      c.ID,
			TypeID:  c.TypeID,
			Name:    c.Name,
			URL:     c.PlayURL,
			Pic:     c.Pic,
			Blurb:   c.Blurb,
			Remarks: c.Remarks,
			Area:    c.Area,
		})
	}
	return out
}

// detailActor maps the shared ActorCard projection onto the lulu actor detail
// row. The shared projection has no `class` string (only resolved `classes`),
// and carries no cover-ratio dimensions (CoverW/CoverH), so the detail cover
// renders without an aspect-ratio style — the server owns url_rule and cover
// metadata and may add them to the wire contract later.
func detailActor(c *page.ActorCard) actor_detail.Actor {
	if c == nil {
		return actor_detail.Actor{}
	}
	return actor_detail.Actor{
		ID:       c.ID,
		TypeID:   c.TypeID,
		Name:     c.Name,
		Pic:      c.Pic,
		PicThumb: c.PicThumb,
		Classes:  c.Classes,
		Year:     c.Year,
		Area:     c.Area,
		Remarks:  c.Remarks,
		Blurb:    c.Blurb,
		Sub:      c.Sub,
		Content:  c.Content,
	}
}

// firstNonEmpty returns a when non-empty, else b.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
