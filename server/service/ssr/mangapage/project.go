package mangapage

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

func overlay(translated, original string) string {
	if translated == "" {
		return original
	}
	return translated
}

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

func cardFromMangaRow(row mangaRow, tr mangaI18nRow, url string, detail bool, tags, classes []string, chapterCount int) MangaCard {
	card := MangaCard{
		ID:            int64(row.ID),
		TypeID:        int64(row.TypeID),
		TypeID1:       int64(row.TypeID1),
		Name:          overlay(tr.Name, row.Name),
		NameFallback:  tr.Name == "" && tr.MangaID != 0,
		Sub:           overlay(tr.Sub, row.Sub),
		SubFallback:   tr.Sub == "" && tr.MangaID != 0,
		En:            row.En,
		Letter:        row.Letter,
		Author:        row.Author,
		Pic:           row.Pic,
		PicThumb:      row.PicThumb,
		Blurb:         overlay(tr.Blurb, row.Blurb),
		BlurbFallback: tr.Blurb == "" && tr.MangaID != 0,
		Remarks:       overlay(tr.Remarks, row.Remarks),
		Score:         row.Score,
		Hits:          int64(row.Hits),
		HitsDay:       int64(row.HitsDay),
		HitsWeek:      int64(row.HitsWeek),
		HitsMonth:     int64(row.HitsMonth),
		ChapterCount:  chapterCount,
		UpdatedAt:     fmtTime(row.UpdatedAt),
		Classes:       classes,
		URL:           url,
	}
	if detail {
		card.Content = overlay(tr.Content, row.Content)
		card.ContentFallback = tr.Content == "" && tr.MangaID != 0
		card.PicSlide = row.PicSlide
		card.CopyrightInfo = row.Copyright
		card.JumpURL = row.JumpURL
		card.Tags = tags
		card.Up = int64(row.Up)
		card.Down = int64(row.Down)
		card.ScoreNum = int64(row.ScoreNum)
	}
	return card
}

// buildChapterSources groups manga_chapter rows by sid and derives source
// names from the $$$-joined chapter_from string (v11 buildChapterSources).
func buildChapterSources(chapterFrom string, rows []mangaChapterRow) []MangaChapterSource {
	segments := []string{}
	if chapterFrom != "" {
		segments = strings.Split(chapterFrom, "$$$")
	}
	namedSids := map[int]string{}
	for i, seg := range segments {
		if seg != "" {
			namedSids[i+1] = seg
		}
	}
	bySid := map[int][]mangaChapterRow{}
	for _, r := range rows {
		bySid[int(r.Sid)] = append(bySid[int(r.Sid)], r)
	}
	sids := map[int]bool{}
	for sid := range namedSids {
		sids[sid] = true
	}
	for sid := range bySid {
		sids[sid] = true
	}
	allSids := make([]int, 0, len(sids))
	for sid := range sids {
		allSids = append(allSids, sid)
	}
	sort.Ints(allSids)

	out := make([]MangaChapterSource, 0, len(allSids))
	for _, sid := range allSids {
		rs := bySid[sid]
		sort.Slice(rs, func(i, j int) bool { return rs[i].Nid < rs[j].Nid })
		chapters := make([]MangaChapterMeta, 0, len(rs))
		for _, r := range rs {
			chapters = append(chapters, MangaChapterMeta{Nid: int(r.Nid), Name: r.Name})
		}
		out = append(out, MangaChapterSource{Sid: sid, Name: namedSids[sid], Chapters: chapters})
	}
	return out
}

// parsePages decodes the JSON pages column into a []string.
func parsePages(raw *string) []string {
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
