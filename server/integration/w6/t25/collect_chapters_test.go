// Package t25 is the D10 cross-package integration slice for the read-only
// collect chapter-retention module (service/collect/chapters). It verifies the
// contract between the collect *write* merge (chapters.MergeArtPages /
// MergeMangaSources) and the catalog packages that persist and read the same
// data:
//
//   - art (mid=2): the merged page list is serialized back into the v11
//     "$$$"-joined title/note/content columns and read through
//     service/catalog/article (the D03 read model) — the exact round-trip the
//     pipeline performs when ArtService::update stores pages and
//     ArtPublicService::splitPages reads them back.
//   - manga (mid=12): the merged chapter sources are converted to the catalog
//     write slice service/catalog/manga and persisted through its real
//     Service.SaveChapters / MemoryStore, proving the collect merge's sid/nid
//     allocation and chapter rows are accepted by the manga_chapter write path
//     without duplicate-key or validation failure.
//
// The chapters module is not modified here. No database, cache, network or
// external service is involved: the article model is pure and the manga store
// is the in-memory store shipped by the manga package for tests. All inputs are
// synthetic. The tiny adapters below (toChaptersPages / joinColumns /
// toMangaSources) only express the column/source mapping between the two
// layers; they are test glue, not a re-implementation of either slice.
package t25

import (
	"context"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/article"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/manga"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/chapters"
)

// toChaptersPages maps the catalog article read model's split bodies back into
// the collect merge input shape (v11 ArtService::detail()['pages']).
func toChaptersPages(bodies []article.Body) []chapters.Page {
	pages := make([]chapters.Page, len(bodies))
	for i, b := range bodies {
		pages[i] = chapters.Page{Title: b.Title, Note: b.Note, Content: b.Content}
	}
	return pages
}

// joinColumns serializes merged pages into the v11 "$$$"-joined title/note/
// content columns (v11 ArtService::update stores exactly these three columns).
func joinColumns(pages []chapters.Page) (title, note, content string) {
	titles := make([]string, len(pages))
	notes := make([]string, len(pages))
	contents := make([]string, len(pages))
	for i, p := range pages {
		titles[i] = p.Title
		notes[i] = p.Note
		contents[i] = p.Content
	}
	return strings.Join(titles, chapters.Separator),
		strings.Join(notes, chapters.Separator),
		strings.Join(contents, chapters.Separator)
}

// toMangaSources converts collect chapter sources into the catalog manga write
// slice's Source shape. SIDs/NIDs are already allocated by the collect merge,
// so they are passed as explicit (non-nil) values to be preserved verbatim.
func toMangaSources(srcs []chapters.MangaSource) []manga.Source {
	out := make([]manga.Source, len(srcs))
	for i, s := range srcs {
		sid := s.SID
		out[i] = manga.Source{SID: &sid, Name: s.Name}
		for _, c := range s.Chapters {
			nid := c.NID
			out[i].Chapters = append(out[i].Chapters, manga.Chapter{
				NID:   &nid,
				Name:  c.Name,
				URL:   c.URL,
				Pages: append([]string(nil), c.Pages...),
			})
		}
	}
	return out
}

// TestD10 is the D10 domain entry. G5 covers the art "缺章更新保留" flow and
// the manga "只追加不覆盖" flow, each verified end to end across the collect
// merge and the catalog persist/read boundary.
func TestD10(t *testing.T) {
	t.Run("art", func(t *testing.T) {
		t.Run("missing_chapter_append_roundtrip", testArtMissingChapterAppendRoundtrip)
		t.Run("fewer_chapters_no_delete", testArtFewerChaptersNoDelete)
		t.Run("replay_idempotent", testArtReplayIdempotent)
	})
	t.Run("manga", func(t *testing.T) {
		t.Run("append_only_persist", testMangaAppendOnlyPersist)
		t.Run("replay_no_new_source", testMangaReplayNoNewSource)
		t.Run("multi_image_chapter_persist", testMangaMultiImageChapterPersist)
	})
}

// testArtMissingChapterAppendRoundtrip drives a 3-page article through the
// collect merge with a feed that adds a 4th chapter, then serializes the merged
// pages back to columns and reads them through the catalog article model. The
// existing chapters must stay in place and the new chapter must be appended and
// readable via the single-page view and the "latest chapter" list field.
func testArtMissingChapterAppendRoundtrip(t *testing.T) {
	existing := toChaptersPages(article.New(
		"第1章$$$第2章$$$第3章",
		"备注1$$$$$$",
		"<p>正文1</p>$$$<p>正文2</p>$$$<p>正文3</p>",
		false,
	).Bodies())
	if len(existing) != 3 {
		t.Fatalf("seed page count = %d, want 3", len(existing))
	}

	feed := chapters.Item{
		Title:   "第1章$$$第2章$$$第3章$$$第4章",
		Content: "<p>正文1</p>$$$<p>正文2</p>$$$<p>正文3</p>$$$<p>正文4</p>",
	}
	merged, changed := chapters.MergeArtPages(existing, feed, nil)
	if !changed {
		t.Fatalf("changed = false, want true")
	}

	title, note, content := joinColumns(merged)
	model := article.New(title, note, content, false)
	if model.Count() != 4 {
		t.Fatalf("page count = %d, want 4", model.Count())
	}
	bodies := model.Bodies()
	if bodies[0] != (article.Body{Title: "第1章", Note: "备注1", Content: "<p>正文1</p>"}) {
		t.Fatalf("page 1 = %#v, want preserved in place", bodies[0])
	}
	if bodies[1] != (article.Body{Title: "第2章", Note: "", Content: "<p>正文2</p>"}) {
		t.Fatalf("page 2 = %#v, want preserved in place", bodies[1])
	}
	if bodies[3] != (article.Body{Title: "第4章", Note: "", Content: "<p>正文4</p>"}) {
		t.Fatalf("page 4 = %#v, want appended chapter", bodies[3])
	}
	if got := article.LatestChapter(title); got != "第4章" {
		t.Fatalf("LatestChapter = %q, want 第4章", got)
	}
	p4, ok := model.Page(4, false)
	if !ok || p4.Content != "<p>正文4</p>" || p4.PageCount != 4 || p4.Title != "第4章" {
		t.Fatalf("Page(4) = %+v, ok=%v; want the appended chapter readable", p4, ok)
	}
}

// testArtFewerChaptersNoDelete verifies the "缺章更新保留" half that matters
// when the update feed carries fewer pages than the stored article: the trailing
// chapters must survive the merge and remain readable through the catalog model.
func testArtFewerChaptersNoDelete(t *testing.T) {
	existing := toChaptersPages(article.New(
		"第1章$$$第2章$$$第3章",
		"",
		"<p>正文1</p>$$$<p>正文2</p>$$$<p>正文3</p>",
		false,
	).Bodies())

	feed := chapters.Item{
		Title:   "第1章$$$第2章",
		Content: "<p>正文1改</p>$$$<p>正文2</p>",
	}
	merged, changed := chapters.MergeArtPages(existing, feed, nil)
	if !changed {
		t.Fatalf("changed = false, want true")
	}

	title, note, content := joinColumns(merged)
	model := article.New(title, note, content, false)
	if model.Count() != 3 {
		t.Fatalf("page count = %d, want 3 (no chapter deleted)", model.Count())
	}
	bodies := model.Bodies()
	if bodies[0].Content != "<p>正文1改</p>" {
		t.Fatalf("page 1 content = %q, want updated", bodies[0].Content)
	}
	if bodies[2] != (article.Body{Title: "第3章", Note: "", Content: "<p>正文3</p>"}) {
		t.Fatalf("page 3 = %#v, want preserved verbatim", bodies[2])
	}
}

// testArtReplayIdempotent verifies that re-applying the same increment feed does
// not append the chapter again — the merged page list and its column round-trip
// stay stable.
func testArtReplayIdempotent(t *testing.T) {
	existing := toChaptersPages(article.New(
		"第1章$$$第2章$$$第3章",
		"",
		"<p>正文1</p>$$$<p>正文2</p>$$$<p>正文3</p>",
		false,
	).Bodies())

	feed := chapters.Item{
		Title:   "第1章$$$第2章$$$第3章$$$第4章",
		Content: "<p>正文1</p>$$$<p>正文2</p>$$$<p>正文3</p>$$$<p>正文4</p>",
	}
	merged, changed := chapters.MergeArtPages(existing, feed, nil)
	if !changed {
		t.Fatalf("first merge changed = false, want true")
	}
	again, changed := chapters.MergeArtPages(merged, feed, nil)
	if changed {
		t.Fatalf("replay changed = true, want false")
	}
	if len(again) != len(merged) {
		t.Fatalf("replay page count = %d, want %d", len(again), len(merged))
	}
	title, note, content := joinColumns(again)
	if got := article.New(title, note, content, false).Count(); got != 4 {
		t.Fatalf("replay round-trip page count = %d, want 4", got)
	}
}

// testMangaAppendOnlyPersist verifies the manga "只追加不覆盖" flow end to end:
// an update feed that tries to replace a known source's chapters and adds a new
// source must keep the known source verbatim and append the new one, and the
// merged result must persist through the catalog manga write slice without
// validation or duplicate-key failure.
func testMangaAppendOnlyPersist(t *testing.T) {
	existing := []chapters.MangaSource{
		{SID: 3, Name: "原来源", Chapters: []chapters.MangaChapter{
			{NID: 1, Name: "一", URL: "https://img.test/1", Pages: []string{}},
			{NID: 2, Name: "二", URL: "https://img.test/2", Pages: []string{}},
			{NID: 3, Name: "三", URL: "https://img.test/3", Pages: []string{}},
		}},
	}
	// "恶意替换$bad" targets the existing source (must be ignored); "新章"
	// belongs to a new source (must be appended).
	feed := chapters.Item{
		PlayFrom: "原来源$$$新来源",
		PlayURL:  "恶意替换$https://img.test/bad$$$新章$https://img.test/new",
	}
	merged, changed := chapters.MergeMangaSources(existing, feed)
	if !changed {
		t.Fatalf("changed = false, want true")
	}

	svc := manga.New(manga.NewMemoryStore())
	rows, err := svc.SaveChapters(context.Background(), 120, toMangaSources(merged))
	if err != nil {
		t.Fatalf("SaveChapters: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("persisted rows = %d, want 4 (3 kept + 1 new)", len(rows))
	}
	// Known source chapters kept verbatim (the malicious URL never lands).
	for i, want := range []struct {
		name, url string
	}{
		{"一", "https://img.test/1"},
		{"二", "https://img.test/2"},
		{"三", "https://img.test/3"},
	} {
		if rows[i].SID != 3 || rows[i].NID != i+1 || rows[i].Name != want.name || rows[i].URL != want.url {
			t.Fatalf("row[%d] = %+v, want sid=3 nid=%d %s %s", i, rows[i], i+1, want.name, want.url)
		}
	}
	// New source appended with the next free sid and its chapter.
	if rows[3].SID != 4 || rows[3].NID != 1 || rows[3].Name != "新章" || rows[3].URL != "https://img.test/new" {
		t.Fatalf("row[3] = %+v, want sid=4 nid=1 新章 https://img.test/new", rows[3])
	}
}

// testMangaReplayNoNewSource verifies that re-applying the same feed yields no
// new source, so nothing new would be written to the manga_chapter table.
func testMangaReplayNoNewSource(t *testing.T) {
	existing := []chapters.MangaSource{
		{SID: 3, Name: "原来源", Chapters: []chapters.MangaChapter{
			{NID: 2, Name: "一", URL: "https://img.test/1", Pages: []string{}},
		}},
	}
	feed := chapters.Item{
		PlayFrom: "原来源$$$新来源",
		PlayURL:  "恶意替换$https://img.test/bad$$$新章$https://img.test/new",
	}
	merged, changed := chapters.MergeMangaSources(existing, feed)
	if !changed {
		t.Fatalf("first merge changed = false, want true")
	}
	again, changed := chapters.MergeMangaSources(merged, feed)
	if changed || again != nil {
		t.Fatalf("replay = %#v, changed=%v; want nil,false (no new source)", again, changed)
	}
}

// testMangaMultiImageChapterPersist verifies issue #279 across the boundary: a
// chapter whose address is a comma-separated image list is split into Pages with
// an empty URL, and that shape is accepted and carried by the catalog manga
// write slice.
func testMangaMultiImageChapterPersist(t *testing.T) {
	feed := chapters.Item{
		PlayFrom: "多图来源",
		PlayURL:  "第1话$https://img.i279.test/a.jpg,https://img.i279.test/b.jpg",
	}
	merged, changed := chapters.MergeMangaSources(nil, feed)
	if !changed {
		t.Fatalf("changed = false, want true")
	}

	svc := manga.New(manga.NewMemoryStore())
	rows, err := svc.SaveChapters(context.Background(), 279, toMangaSources(merged))
	if err != nil {
		t.Fatalf("SaveChapters: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("persisted rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.SID != 1 || row.NID != 1 || row.Name != "第1话" || row.URL != "" {
		t.Fatalf("row = %+v, want sid=1 nid=1 第1话 url empty", row)
	}
	if len(row.Pages) != 2 || row.Pages[0] != "https://img.i279.test/a.jpg" || row.Pages[1] != "https://img.i279.test/b.jpg" {
		t.Fatalf("row.Pages = %#v, want the two split images", row.Pages)
	}
}
