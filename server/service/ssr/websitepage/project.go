package websitepage

import (
	"encoding/json"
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

// cardFromWebsiteRow projects a website row + translation into a WebsiteCard.
func cardFromWebsiteRow(row websiteRow, tr websiteI18nRow, url string, detail bool, tags, classes []string) WebsiteCard {
	card := WebsiteCard{
		ID:           int64(row.ID),
		TypeID:       int64(row.TypeID),
		TypeID1:      int64(row.TypeID1),
		Name:         overlay(tr.Name, row.Name),
		NameFallback: tr.Name == "" && tr.WebsiteID != 0,
		Sub:          overlay(tr.Sub, row.Sub),
		SubFallback:  tr.Sub == "" && tr.WebsiteID != 0,
		En:           row.En,
		Letter:       row.Letter,
		Color:        row.Color,
		Pic:          row.Pic,
		Area:         row.Area,
		Lang:         row.Lang,
		Score:        row.Score,
		Hits:         int64(row.Hits),
		HitsDay:      int64(row.HitsDay),
		HitsWeek:     int64(row.HitsWeek),
		HitsMonth:    int64(row.HitsMonth),
		UpdatedAt:    fmtTime(row.UpdatedAt),
		URL:          url,
	}
	if detail {
		card.JumpURL = row.JumpURL
		card.PicScreenshot = parsePicScreenshot(row.PicScreenshot)
		card.Logo = row.Logo
		card.Remarks = overlay(tr.Remarks, row.Remarks)
		card.Area = overlay(tr.Area, row.Area)
		card.Lang = overlay(tr.Language, row.Lang)
		card.Blurb = overlay(tr.Blurb, row.Blurb)
		card.BlurbFallback = tr.Blurb == "" && tr.WebsiteID != 0
		card.Content = overlay(tr.Content, row.Content)
		card.ContentFallback = tr.Content == "" && tr.WebsiteID != 0
		card.Tags = overlayNames(tr.Tag, tags)
		card.Classes = overlayNames(tr.Class, classes)
		card.Up = int64(row.Up)
		card.Down = int64(row.Down)
		card.ScoreNum = int64(row.ScoreNum)
	}
	return card
}

// parsePicScreenshot decodes the JSON screenshot column into a []string.
func parsePicScreenshot(raw *string) []string {
	if raw == nil || *raw == "" || *raw == "null" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(*raw), &out); err != nil {
		return nil
	}
	return out
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}
