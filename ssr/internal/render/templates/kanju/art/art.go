// Package art is the kanju theme's art-page adapter: it maps the shared
// page.ArtData onto the kanju render slices (art_index / art_detail /
// art_detail_pwd / art_read) and delegates.
package art

import (
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	artdetail "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/art_detail"
	artindex "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/art_index"
	artread "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/art_read"
)

// RenderIndex renders the kanju article channel home.
func RenderIndex(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	return artindex.Render(w, artindex.ArtIndexPage{
		SiteName:    a.SiteName,
		Title:       m.Title,
		Description: m.Description,
		Keywords:    m.Keywords,
		Robots:      m.Robots,
		Lang:        a.Lang,
		Canonical:   m.Canonical,
		Alternates:  indexAlts(a.Alternates),
		TypeItems:   typeItems(a.TypeItems),
		LatestItems: items(a.LatestItems),
		HotItems:    items(a.HotItems),
	})
}

// RenderDetail renders the kanju article detail.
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
		Alternates:  detailAlts(a.Alternates),
		Art: artdetail.Art{
			ID:       card.ID,
			Name:     card.Name,
			Sub:      card.Sub,
			Pic:      card.Pic,
			PicThumb: card.PicThumb,
			Remarks:  card.Remarks,
			Blurb:    card.Blurb,
			Classes:  card.Classes,
			Pages:    chapters(card.Pages),
		},
	})
}

// RenderDetailPwd renders the kanju article password-wall shell.
func RenderDetailPwd(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	return artdetail.RenderDetailPwd(w, artdetail.DetailPwdPage{
		SiteName:   a.SiteName,
		Title:      m.Title,
		Lang:       a.Lang,
		Canonical:  m.Canonical,
		Alternates: detailAlts(a.Alternates),
	})
}

// RenderRead renders the kanju article read page.
func RenderRead(w io.Writer, m page.Model) error {
	a := m.Data.Arts
	if a == nil {
		a = &page.ArtData{}
	}
	card := a.Art
	if card == nil {
		card = &page.ArtCard{}
	}
	art := artread.ReadArt{ID: card.ID, Name: card.Name, Tags: card.Tags, Purchase: &artread.ReadPurchase{Points: card.PurchasePoints}}
	var body artread.ReadBody
	if a.ReadPage != nil {
		body = artread.ReadBody{
			Page:       a.ReadPage.Page,
			PageCount:  a.ReadPage.PageCount,
			Title:      a.ReadPage.Title,
			Content:    a.ReadPage.Content,
			Note:       a.ReadPage.Note,
			Restricted: a.ReadPage.Restricted,
			Prev:       a.ReadPage.Prev,
			Next:       a.ReadPage.Next,
		}
	}
	return artread.RenderRead(w, artread.ReadPage{
		SiteName:    a.SiteName,
		Title:       m.Title,
		Lang:        a.Lang,
		Description: m.Description,
		Keywords:    m.Keywords,
		Canonical:   m.Canonical,
		Robots:      m.Robots,
		Alternates:  readAlts(a.Alternates),
		Art:         art,
		Body:        body,
	})
}

func typeItems(ts []page.ArtTypeItem) []artindex.TypeItem {
	out := make([]artindex.TypeItem, 0, len(ts))
	for _, t := range ts {
		out = append(out, artindex.TypeItem{ID: t.ID, En: t.En, Name: t.Name})
	}
	return out
}

func items(cards []page.ArtCard) []artindex.Item {
	out := make([]artindex.Item, 0, len(cards))
	for _, c := range cards {
		out = append(out, artindex.Item{
			ID:       c.ID,
			Name:     c.Name,
			Pic:      c.Pic,
			PicThumb: c.PicThumb,
			Remarks:  c.Remarks,
			Sub:      c.Sub,
			Blurb:    c.Blurb,
			Href:     c.URL,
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

func indexAlts(in []page.ArtAlternate) []artindex.Alternate {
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

func readAlts(in []page.ArtAlternate) []artread.ReadAlternate {
	out := make([]artread.ReadAlternate, 0, len(in))
	for _, a := range in {
		out = append(out, artread.ReadAlternate{Lang: a.Lang, Href: a.Href})
	}
	return out
}
