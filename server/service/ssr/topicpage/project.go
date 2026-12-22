package topicpage

import (
	"strings"
	"time"
)

// overlay reproduces v11 pick / ContentI18nOverlay::text.
func overlay(translated, original string) string {
	if translated == "" {
		return original
	}
	return translated
}

// overlayNames reproduces ContentI18nOverlay::names.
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

// cardFromTopicRow projects a topic row + translation into a TopicCard.
func cardFromTopicRow(row topicRow, tr topicI18nRow, url string, detail bool, tags []string) TopicCard {
	card := TopicCard{
		ID:            int64(row.ID),
		Name:          overlay(tr.Name, row.Name),
		NameFallback:  tr.Name == "" && tr.TopicID != 0,
		En:            row.En,
		Sub:           overlay(tr.Sub, row.Sub),
		SubFallback:   tr.Sub == "" && tr.TopicID != 0,
		Letter:        row.Letter,
		Color:         row.Color,
		Blurb:         overlay(tr.Blurb, row.Blurb),
		BlurbFallback: tr.Blurb == "" && tr.TopicID != 0,
		Remarks:       row.Remarks,
		Pic:           row.Pic,
		PicThumb:      row.PicThumb,
		Score:         row.Score,
		Hits:          int64(row.Hits),
		HitsDay:       int64(row.HitsDay),
		HitsWeek:      int64(row.HitsWeek),
		HitsMonth:     int64(row.HitsMonth),
		UpdatedAt:     fmtTime(row.UpdatedAt),
		URL:           url,
	}
	if detail {
		card.Tpl = row.Tpl
		card.MidScope = row.MidScope
		card.Type = overlay(tr.Type, row.MidScope)
		card.PicSlide = row.PicSlide
		card.SeoKey = overlay(tr.SeoKey, row.SeoKey)
		card.SeoKeyFallback = tr.SeoKey == "" && tr.TopicID != 0
		card.SeoDes = overlay(tr.SeoDes, row.SeoDes)
		card.SeoDesFallback = tr.SeoDes == "" && tr.TopicID != 0
		card.SeoTitle = overlay(tr.SeoTitle, row.SeoTitle)
		card.SeoTitleFallback = tr.SeoTitle == "" && tr.TopicID != 0
		card.Content = overlay(tr.Content, row.Content)
		card.ContentFallback = tr.Content == "" && tr.TopicID != 0
		card.Remarks = overlay(tr.Remarks, row.Remarks)
		card.Tags = overlayNames(tr.Tag, tags)
		card.Up = int64(row.Up)
		card.Down = int64(row.Down)
		card.ScoreNum = int64(row.ScoreNum)
	}
	return card
}

// relatedItem formats one merged related-content row.
func relatedItem(mid int8, row relatedRow) TopicRelated {
	return TopicRelated{
		Mid:       int(mid),
		ID:        int64(row.ID),
		Name:      row.Name,
		En:        row.En,
		Pic:       row.Pic,
		Hits:      int64(row.Hits),
		UpdatedAt: fmtTime(row.UpdatedAt),
	}
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}
