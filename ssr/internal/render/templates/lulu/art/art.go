// Package art is the lulu theme's art-page adapter: it maps the shared
// page.ArtData onto the lulu render slices (art_index / art_detail /
// art_detail_pwd / art_read) and delegates.
package art

import (
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	artdetail "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/art_detail"
	artindex "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/art_index"
	artread "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/art_read"
)

// RenderIndex renders the lulu article channel home.
func RenderIndex(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	return artindex.Render(w, artindex.Page{
		SiteName:    a.SiteName,
		Title:       m.Title,
		PageTitle:   "文章",
		Description: m.Description,
		Keywords:    m.Keywords,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		Alternates:  indexAlts(a.Alternates),
		Latest:      cards(a.LatestItems),
		Hot:         cards(a.HotItems),
		Types:       typeSections(a.TypeItems),
	})
}

// RenderDetail renders the lulu article detail.
func RenderDetail(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	card := a.Art
	if card == nil {
		card = &page.ArtCard{}
	}
	return artdetail.Render(w, artdetail.DetailPage{
		SiteName:    a.SiteName,
		Title:       m.Title,
		Description: m.Description,
		Keywords:    m.Keywords,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		Art: artdetail.Art{
			ID:        card.ID,
			Name:      card.Name,
			Pic:       card.Pic,
			PicThumb:  card.PicThumb,
			Remarks:   card.Remarks,
			Blurb:     card.Blurb,
			Hits:      card.Hits,
			UpdatedAt: card.UpdatedAt,
			Pages:     detailPages(card.Pages),
		},
	})
}

// RenderDetailPwd renders the lulu article password-wall shell.
func RenderDetailPwd(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	return artdetail.RenderPwd(w, artdetail.PwdPage{
		SiteName:    a.SiteName,
		Title:       m.Title,
		Description: m.Description,
		Keywords:    m.Keywords,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Lang:        a.Lang,
		PageTitle:   "文章",
		Alternates:  pwdAlts(a.Alternates),
	})
}

// RenderRead renders the lulu article read page.
func RenderRead(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	card := a.Art
	if card == nil {
		card = &page.ArtCard{}
	}
	art := artread.Art{ID: card.ID, Name: card.Name, Tags: card.Tags, URL: card.URL, Purchase: artread.Purchase{Points: card.PurchasePoints}, Pages: readChapters(card.Pages)}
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
	return artread.Render(w, artread.Page{
		Title:      m.Title,
		SiteName:   a.SiteName,
		Canonical:  m.Canonical,
		Robots:     m.Robots,
		Lang:       a.Lang,
		Alternates: readAlts(a.Alternates),
		Art:        art,
		Read:       read,
	})
}

func cards(in []page.ArtCard) []artindex.Card {
	out := make([]artindex.Card, 0, len(in))
	for _, c := range in {
		out = append(out, artindex.Card{
			ID:            c.ID,
			Name:          c.Name,
			URL:           c.URL,
			Pic:           c.Pic,
			PicThumb:      c.PicThumb,
			Remarks:       c.Remarks,
			LatestChapter: c.LatestChapter,
		})
	}
	return out
}

func typeSections(in []page.ArtTypeItem) []artindex.TypeSection {
	out := make([]artindex.TypeSection, 0, len(in))
	for _, t := range in {
		out = append(out, artindex.TypeSection{ID: t.ID, En: t.En, Name: t.Name, MoreHref: t.URL, Items: cards(t.Items)})
	}
	return out
}

func detailPages(in []page.ArtPageMeta) []artdetail.Page {
	out := make([]artdetail.Page, 0, len(in))
	for _, p := range in {
		out = append(out, artdetail.Page{Page: p.Page, Title: p.Title})
	}
	return out
}

func readChapters(in []page.ArtPageMeta) []artread.Chapter {
	out := make([]artread.Chapter, 0, len(in))
	for _, p := range in {
		out = append(out, artread.Chapter{Page: p.Page, Title: p.Title})
	}
	return out
}

func indexAlts(in []page.ArtAlternate) []artindex.Alternate {
	out := make([]artindex.Alternate, 0, len(in))
	for _, a := range in {
		out = append(out, artindex.Alternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}

func pwdAlts(in []page.ArtAlternate) []artdetail.PwdAlternate {
	out := make([]artdetail.PwdAlternate, 0, len(in))
	for _, a := range in {
		out = append(out, artdetail.PwdAlternate{Lang: a.Lang, Href: a.Href})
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
