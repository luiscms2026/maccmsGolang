package artpage

import (
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/article"
)

// pageCountFromTitle returns the v11 list `page_count` expression: the number
// of $$$-joined segments in the title column (0 for an empty title).
func pageCountFromTitle(title string) int {
	if title == "" {
		return 0
	}
	return strings.Count(title, article.Separator) + 1
}

// formatUpdatedAt renders the v11 updated_at display string (RFC3339; empty for
// a nil time).
func formatUpdatedAt(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// overlay reproduces v11 pick / ContentI18nOverlay::text: a non-empty
// translation replaces the main-table value.
func overlay(translated, original string) string {
	if translated == "" {
		return original
	}
	return translated
}

// overlayNames reproduces ContentI18nOverlay::names: a non-empty comma-joined
// translation replaces the name list, otherwise the original list is kept.
func overlayNames(translated string, original []string) []string {
	if translated == "" {
		return original
	}
	parts := strings.Split(translated, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return original
	}
	return out
}

// body is one page's raw content/note pair (internal; not part of the JSON
// model — it feeds the read-page view).
type body struct {
	content         string
	note            string
	contentFallback bool
}

// splitArt derives the page TOC and bodies from the art columns, mirroring v11
// ArtPublicService::splitPages + buildDetail's translated branch.
func splitArt(row artRow, tr artI18nRow, name string, nameFallback bool, useDefault, useTranslated bool) ([]ArtPageMeta, []body) {
	if useTranslated {
		// The whole translation is one unpaged article; only content is
		// authoritative for the page count, title/note overlay per-column.
		titleFallback := tr.Title == ""
		titles := splitColumn(overlay(tr.Title, row.Title))
		notes := splitColumn(overlay(tr.Note, row.Note))
		contents := splitColumn(tr.Content)
		singleUntitled := len(contents) == 1 && titleFallback

		pages := make([]ArtPageMeta, 0, len(contents))
		bodies := make([]body, 0, len(contents))
		for i, c := range contents {
			t := ""
			tf := titleFallback
			if singleUntitled {
				t = name
				tf = nameFallback
			} else if i < len(titles) {
				t = titles[i]
			}
			pages = append(pages, ArtPageMeta{Page: i + 1, Title: t, TitleFallback: tf})
			n := ""
			if i < len(notes) {
				n = notes[i]
			}
			bodies = append(bodies, body{content: c, note: n, contentFallback: false})
		}
		return pages, bodies
	}

	defaultPages := article.Split(row.Title, row.Note, row.Content)
	fallback := !useDefault
	pages := make([]ArtPageMeta, 0, len(defaultPages))
	bodies := make([]body, 0, len(defaultPages))
	for i, p := range defaultPages {
		pages = append(pages, ArtPageMeta{Page: i + 1, Title: p.Title, TitleFallback: fallback})
		bodies = append(bodies, body{content: p.Content, note: p.Note, contentFallback: fallback})
	}
	return pages, bodies
}

// splitColumn mirrors v11: empty -> nil, else split on "$$$".
func splitColumn(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, article.Separator)
}

// cardFromArtRow projects an art row + translation into an ArtCard. detail
// fills the detail-only fields; list cards keep remarks/area in the main form.
func (s *Service) cardFromArtRow(row artRow, tr artI18nRow, url string, detail bool, classes, tags []string) ArtCard {
	card := ArtCard{
		ID:             int64(row.ID),
		TypeID:         int64(row.TypeID),
		TypeID1:        int64(row.TypeID1),
		Name:           overlay(tr.Name, row.Name),
		NameFallback:   tr.Name == "" && tr.ArtID != 0,
		Sub:            overlay(tr.Sub, row.Sub),
		SubFallback:    tr.Sub == "" && tr.ArtID != 0,
		En:             row.En,
		Letter:         row.Letter,
		Author:         row.Author,
		Pic:            s.imageProtocol(row.Pic),
		PicThumb:       s.imageProtocol(row.PicThumb),
		Remarks:        overlay(tr.Remarks, row.Remarks),
		Blurb:          overlay(tr.Blurb, row.Blurb),
		Score:          row.Score,
		Hits:           int64(row.Hits),
		HitsDay:        int64(row.HitsDay),
		HitsWeek:       int64(row.HitsWeek),
		HitsMonth:      int64(row.HitsMonth),
		LatestChapter:  article.LatestChapter(row.Title),
		Classes:        classes,
		URL:            url,
		PageCount:      pageCountFromTitle(row.Title),
		UpdatedAt:      formatUpdatedAt(row.UpdatedAt),
		PurchasePoints: int64(s.effectivePoints(row)),
	}
	if detail {
		card.PicSlide = s.imageProtocol(row.PicSlide)
		card.Color = row.Color
		card.SourceName = row.SourceName
		card.JumpURL = row.JumpURL
		card.Tags = tags
		card.Up = int64(row.Up)
		card.Down = int64(row.Down)
		card.ScoreNum = int64(row.ScoreNum)
	}
	return card
}

// typeRefFromRow projects a type row + translation into a TypeRef.
func typeRefFromRow(t typeRow, tr typeI18nRow) TypeRef {
	return TypeRef{
		ID:           int64(t.ID),
		En:           t.En,
		Name:         overlay(tr.Name, t.Name),
		NameFallback: tr.Name == "" && tr.TypeID != 0,
	}
}
