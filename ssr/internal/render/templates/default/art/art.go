// Package art is the default theme's art-page adapter: it maps the shared
// page.ArtData (page.data.arts) onto the self-contained default render slices
// (art_index / art_detail / art_read) and delegates. It mirrors the MOD01
// default/actor adapter's contract (RenderIndex / RenderDetail / RenderRead
// entry points driven by the shared render dispatcher).
package art

import (
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	artdetail "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/art_detail"
	artindex "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/art_index"
	artread "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/art_read"
)

// RenderIndex renders the default theme article channel home from the shared
// page model.
func RenderIndex(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	return artindex.Render(w, artindex.Page{
		SiteName:    a.SiteName,
		Title:       m.Title,
		Keywords:    m.Keywords,
		Description: m.Description,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		TypeRoot:    typeLink(a.TypeRoot),
		TypeItems:   typeLinks(a.TypeItems),
		HotItems:    artItems(a.HotItems),
		LatestItems: artItems(a.LatestItems),
		Alternates:  alts(a.Alternates),
	})
}

// RenderDetail renders the default theme article detail (or the detail_pwd
// password wall when the server marked Password.Pending).
func RenderDetail(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	card := a.Art
	if card == nil {
		card = &page.ArtCard{}
	}
	ad := artdetail.Art{
		ID:               card.ID,
		Name:             card.Name,
		Sub:              card.Sub,
		Pic:              card.Pic,
		ChapterCount:     card.PageCount,
		Remarks:          card.Remarks,
		Author:           card.Author,
		Hits:             card.Hits,
		UpdatedAt:        card.UpdatedAt,
		Tags:             card.Tags,
		Blurb:            card.Blurb,
		AccessRestricted: card.AccessRestricted,
		Up:               card.Up,
		Pages:            chapters(card.Pages),
	}
	if a.Type != nil {
		ad.TypeName = a.Type.Name
	}

	p := artdetail.DetailPage{
		SiteName:    a.SiteName,
		Title:       m.Title,
		Description: m.Description,
		Keywords:    m.Keywords,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		Alternates:  detailAlts(a.Alternates),
		Art:         ad,
		Prev:        sibling(a.PrevNext, true),
		Next:        sibling(a.PrevNext, false),
	}
	if a.Password != nil && a.Password.Pending {
		p.Password = &artdetail.PasswordGate{URL: a.Password.URL, Text: a.Password.Text}
	}
	return artdetail.Render(w, p)
}

// RenderRead renders the default theme article read page from the shared page
// model.
func RenderRead(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	card := a.Art
	if card == nil {
		card = &page.ArtCard{}
	}
	art := artread.Art{
		ID:         card.ID,
		Name:       card.Name,
		Blurb:      card.Blurb,
		SourceName: card.SourceName,
		Hits:       card.Hits,
		UpdatedAt:  card.UpdatedAt,
		Purchase:   artread.Purchase{Points: card.PurchasePoints},
		Pages:      readChapters(card.Pages),
	}
	var read artread.Read
	if a.ReadPage != nil {
		read = artread.Read{
			Page:       a.ReadPage.Page,
			PageCount:  a.ReadPage.PageCount,
			Title:      a.ReadPage.Title,
			Note:       a.ReadPage.Note,
			Content:    a.ReadPage.Content,
			Restricted: a.ReadPage.Restricted,
		}
		if a.ReadPage.Prev != nil {
			read.Prev = *a.ReadPage.Prev
		}
		if a.ReadPage.Next != nil {
			read.Next = *a.ReadPage.Next
		}
	}
	return artread.Render(w, artread.ReadPage{
		SiteName:    a.SiteName,
		Description: m.Description,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		Alternates:  readAlts(a.Alternates),
		Art:         art,
		Read:        read,
	})
}

func typeLink(t *page.ArtTypeRef) *artindex.TypeLink {
	if t == nil {
		return nil
	}
	return &artindex.TypeLink{ID: t.ID, En: t.En, Name: t.Name, URL: t.URL}
}

func typeLinks(ts []page.ArtTypeItem) []artindex.TypeLink {
	out := make([]artindex.TypeLink, 0, len(ts))
	for _, t := range ts {
		out = append(out, artindex.TypeLink{ID: t.ID, En: t.En, Name: t.Name, URL: t.URL})
	}
	return out
}

func artItems(cards []page.ArtCard) []artindex.ArtItem {
	out := make([]artindex.ArtItem, 0, len(cards))
	for _, c := range cards {
		out = append(out, artindex.ArtItem{
			Item:      page.Item{Title: c.Name, URL: c.URL},
			Pic:       c.Pic,
			Author:    c.Author,
			Remarks:   c.Remarks,
			Blurb:     c.Blurb,
			Hits:      c.Hits,
			UpdatedAt: c.UpdatedAt,
		})
	}
	return out
}

func chapters(pages []page.ArtPageMeta) []artdetail.Chapter {
	out := make([]artdetail.Chapter, 0, len(pages))
	for _, p := range pages {
		out = append(out, artdetail.Chapter{Page: p.Page, Title: p.Title})
	}
	return out
}

func readChapters(pages []page.ArtPageMeta) []artread.Chapter {
	out := make([]artread.Chapter, 0, len(pages))
	for _, p := range pages {
		out = append(out, artread.Chapter{Page: p.Page, Title: p.Title})
	}
	return out
}

func sibling(pn *page.ArtPrevNext, prev bool) *artdetail.Sibling {
	if pn == nil {
		return nil
	}
	var n *page.ArtNav
	if prev {
		n = pn.Prev
	} else {
		n = pn.Next
	}
	if n == nil {
		return nil
	}
	return &artdetail.Sibling{ID: n.ID, Name: n.Name}
}

func alts(in []page.ArtAlternate) []artindex.Alternate {
	out := make([]artindex.Alternate, 0, len(in))
	for _, a := range in {
		out = append(out, artindex.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}

func detailAlts(in []page.ArtAlternate) []artdetail.Alternate {
	out := make([]artdetail.Alternate, 0, len(in))
	for _, a := range in {
		out = append(out, artdetail.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}

func readAlts(in []page.ArtAlternate) []artread.Alternate {
	out := make([]artread.Alternate, 0, len(in))
	for _, a := range in {
		out = append(out, artread.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}
