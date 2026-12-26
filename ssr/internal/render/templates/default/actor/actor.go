// Package actor is the default theme's actor-page adapter. It implements the
// two internal-page contract entry points that the shared render dispatcher
// routes to:
//
//	RenderIndex(w io.Writer, m page.Model) error
//	RenderDetail(w io.Writer, m page.Model) error
//
// (see $DOCS/reference/internal-page-contract.md: each theme provides these two
// exported functions under ssr/internal/render/templates/<theme>/actor).
//
// The adapter owns the page.Model → typed-page projection only: it reads the
// shared, permission-filtered page.ActorData (ssr/internal/page/actor.go),
// maps it onto the self-contained render slices (actor_index and actor_detail)
// and delegates. It builds no URLs of its own beyond the v11 base-path default
// ("/actor", or "/{lang}/actor" for a non-default language) used as a link
// fallback when the canonical URL is absent; every card URL arrives
// pre-resolved in the model. It never talks to business storage, the admin
// backend or any external service.
//
// The shared render dispatch and the public CSS wiring are owned by the
// integrator (W07) and are intentionally not touched here. See the
// "Unwired / gaps" notes in each render slice for what remains pending.
package actor

import (
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	actordetail "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/actor_detail"
	actorindex "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/actor_index"
)

// Default language prefix used for the index base-path fallback. The only
// enabled site language in this round is zh-Hans (site default), so the base
// path is "/actor"; any other Lang is prefixed "/{lang}/actor" (v11 joins
// an empty default-lang prefix, else '/' + lang, then '/actor').
const defaultLang = "zh-Hans"

// defaultActorBase is the v11 actor index base path for the default language.
const defaultActorBase = "/actor"

var (
	// ErrMissingActorData reports a page.Model without Data.Actors — the page
	// is not an actor page and must not render as one.
	ErrMissingActorData = errors.New("actor page: data.actors is nil")
	// ErrMissingActor reports an actor detail page without Data.Actors.Actor —
	// a missing actor is answered with 404 by the resolver before rendering, so
	// reaching here means a malformed model.
	ErrMissingActor = errors.New("actor detail: data.actors.actor is nil")
)

// RenderIndex renders the default theme actor index (演员页, /actor) from the
// shared page.Model. It returns ErrMissingActorData when the model carries no
// actor projection.
func RenderIndex(w io.Writer, m page.Model) error {
	a := m.Data.Actors
	if a == nil {
		return ErrMissingActorData
	}

	base := indexBase(m.Canonical, a.Lang)
	if m.Language != nil && m.Canonical == "" {
		base = m.Language.Prefix(a.Lang) + defaultActorBase
	}
	p := actorindex.Page{
		Routing:     m.Language,
		SiteName:    a.SiteName,
		Title:       m.Title,
		Keywords:    firstNonEmpty(m.Keywords, a.Keywords),
		Description: m.Description,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		Base:        base,
		Query:       a.ListQuery,
		Items:       indexItems(a.Items, base),
		Pager: actorindex.Pager{
			Page:       a.Pagination.Page,
			TotalPages: a.Pagination.TotalPages,
			Total:      a.Pagination.Total,
		},
		Alternates: indexAlternates(a.Alternates),
	}
	return actorindex.Render(w, p)
}

// RenderDetail renders the default theme actor detail (演员详情, /actor/{id})
// from the shared page.Model. It returns ErrMissingActor when the model carries
// no actor entity.
func RenderDetail(w io.Writer, m page.Model) error {
	a := m.Data.Actors
	if a == nil {
		return ErrMissingActorData
	}
	if a.Actor == nil {
		return ErrMissingActor
	}

	p := actordetail.Page{
		BodyHTML:    m.Data.BodyHTML,
		Social:      m.Social,
		SiteName:    a.SiteName,
		Title:       m.Title,
		Description: m.Description,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		Alternates:  detailAlternates(a.Alternates),
		Actor:       detailActor(a.Actor),
		RelatedVods: detailRelatedVods(a.RelatedVods),
		Roles:       detailRoles(a.Roles),
	}
	return actordetail.Render(w, p)
}

// indexBase derives the actor index base path from the canonical URL's path,
// falling back to "/actor" (or "/{lang}/actor" for a non-default language) when
// the canonical is absent or does not carry an absolute path. Only an absolute
// path (starting with '/') is trusted — v11's canonical is always such a path.
func indexBase(canonical, lang string) string {
	if canonical != "" {
		if u, err := url.Parse(canonical); err == nil && strings.HasPrefix(u.Path, "/") {
			return u.Path
		}
	}
	if lang != "" && lang != defaultLang {
		return "/" + lang + "/actor"
	}
	return defaultActorBase
}

// thumb resolves the v11 `pic_thumb|default(pic)` poster/portrait URL.
func thumb(c page.ActorCard) string {
	if c.PicThumb != "" {
		return c.PicThumb
	}
	return c.Pic
}

func indexAlternates(as []page.ActorAlternate) []actorindex.Alternate {
	out := make([]actorindex.Alternate, 0, len(as))
	for _, a := range as {
		out = append(out, actorindex.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}

func detailAlternates(as []page.ActorAlternate) []actordetail.Alternate {
	out := make([]actordetail.Alternate, 0, len(as))
	for _, a := range as {
		out = append(out, actordetail.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}

func indexItems(items []page.ActorCard, base string) []actorindex.Item {
	out := make([]actorindex.Item, 0, len(items))
	for _, c := range items {
		// The server resolves the actor detail URL (url_rule.actor + lang
		// prefix); the base fallback is only for a nil model (never in prod).
		u := c.URL
		if u == "" && c.ID > 0 {
			u = base + "/" + strconv.FormatInt(c.ID, 10) + ".html"
		}
		out = append(out, actorindex.Item{
			Item:    page.Item{Title: c.Name, URL: u},
			Remarks: c.Remarks,
			Sub:     c.Sub,
			Thumb:   thumb(c),
		})
	}
	return out
}

func detailActor(c *page.ActorCard) actordetail.Actor {
	return actordetail.Actor{
		ID:        c.ID,
		Name:      c.Name,
		URL:       c.URL,
		Pic:       c.Pic,
		Content:   c.Content,
		Sex:       c.Sex,
		Area:      c.Area,
		Birthday:  c.Birthday,
		BirthArea: c.BirthArea,
		Height:    c.Height,
		Weight:    c.Weight,
		Blood:     c.Blood,
		Starsign:  c.Starsign,
		School:    c.School,
		Alias:     c.Alias,
		Works:     c.Works,
		Up:        c.Up,
	}
}

func detailRelatedVods(vods []page.ActorCard) []actordetail.RelatedVod {
	out := make([]actordetail.RelatedVod, 0, len(vods))
	for _, c := range vods {
		out = append(out, actordetail.RelatedVod{
			ID:      c.ID,
			Name:    c.Name,
			URL:     c.URL,
			Thumb:   thumb(c),
			Remarks: c.Remarks,
			Sub:     c.Sub,
		})
	}
	return out
}

func detailRoles(roles []page.ActorCard) []actordetail.Role {
	out := make([]actordetail.Role, 0, len(roles))
	for _, c := range roles {
		out = append(out, actordetail.Role{
			ID:      c.ID,
			Name:    c.Name,
			URL:     c.URL,
			Pic:     c.Pic,
			VodName: c.VodName,
			Remarks: c.Remarks,
			Content: c.Content,
		})
	}
	return out
}

// firstNonEmpty returns a when non-empty, else b.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
