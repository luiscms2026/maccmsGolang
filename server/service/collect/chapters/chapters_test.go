package chapters

import (
	"reflect"
	"strings"
	"testing"
)

// art returns a Page with the given title/note/content.
func art(title, note, content string) Page {
	return Page{Title: title, Note: note, Content: content}
}

func pagesEqual(t *testing.T, got []Page, want []Page) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pages = %#v, want %#v", got, want)
	}
}

func mergeArt(t *testing.T, existing []Page, item Item) ([]Page, bool) {
	t.Helper()
	return MergeArtPages(existing, item, nil)
}

func TestMergeArtPagesEmptyContent(t *testing.T) {
	for _, content := range []string{"", "$$$", "   ", "0"} {
		pages, changed := mergeArt(t, []Page{art("第1章", "", "<p>正文1</p>")}, Item{Content: content})
		if pages != nil || changed {
			t.Fatalf("content %q: pages=%v changed=%v, want nil,false", content, pages, changed)
		}
	}
}

func TestMergeArtPagesUnchangedSinglePage(t *testing.T) {
	existing := []Page{art("标题", "", "<p>同一份正文</p>")}
	pages, changed := mergeArt(t, existing, Item{Name: "x", Content: "<p>同一份正文</p>"})
	if changed {
		t.Fatalf("changed = true, want false")
	}
	pagesEqual(t, pages, existing)
}

func TestMergeArtPagesAppendFourthChapter(t *testing.T) {
	existing := []Page{
		art("第1章", "备注1", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
	}
	item := Item{
		Title:   "第1章$$$第2章$$$第3章$$$第4章",
		Content: "<p>正文1</p>$$$<p>正文2</p>$$$<p>正文3</p>$$$<p>正文4</p>",
	}

	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	want := []Page{
		art("第1章", "备注1", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
		art("第4章", "", "<p>正文4</p>"),
	}
	pagesEqual(t, pages, want)

	// Replaying the same feed must not append duplicates.
	again, changed := mergeArt(t, pages, item)
	if changed {
		t.Fatalf("replay changed = true, want false")
	}
	pagesEqual(t, again, want)
}

func TestMergeArtPagesFewerChaptersNoDelete(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
	}
	item := Item{
		Title:   "第1章$$$第2章",
		Content: "<p>正文1改</p>$$$<p>正文2</p>",
	}
	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	pagesEqual(t, pages, []Page{
		art("第1章", "", "<p>正文1改</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
	})
}

func TestMergeArtPagesTitleMismatchAppends(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
	}
	item := Item{
		Title:   "第1章$$$第9章",
		Content: "<p>正文1</p>$$$<p>正文9</p>",
	}
	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	pagesEqual(t, pages, []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第9章", "", "<p>正文9</p>"),
	})
}

func TestMergeArtPagesEmptyFeedPageSkipped(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
	}
	item := Item{
		Title:   "第1章$$$$$$第3章",
		Content: "<p>正文1改</p>$$$$$$<p>正文3改</p>",
	}
	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	pagesEqual(t, pages, []Page{
		art("第1章", "", "<p>正文1改</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3改</p>"),
	})
}

func TestMergeArtPagesNoTitleShortResponseIgnored(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
	}
	// A single title-less page cannot be placed into a multi-page article.
	pages, changed := mergeArt(t, existing, Item{Content: "<p>只有一页的未知章节</p>"})
	if changed {
		t.Fatalf("changed = true, want false")
	}
	pagesEqual(t, pages, existing)
}

func TestMergeArtPagesSinglePageTitleChangeKeepsTitleNote(t *testing.T) {
	existing := []Page{art("原标题", "原备注", "<p>旧正文</p>")}
	pages, changed := mergeArt(t, existing, Item{
		Title:   "源站标题",
		Note:    "源站备注",
		Content: "<p>新正文</p>",
	})
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	pagesEqual(t, pages, []Page{art("原标题", "原备注", "<p>新正文</p>")})
}

func TestMergeArtPagesTitleMatchedPageNotWrittenTwice(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
	}
	item := Item{
		Title:   "第2章$$$",
		Content: "<p>正文2改</p>$$$<p>正文未定</p>",
	}
	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	pagesEqual(t, pages, []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2改</p>"),
	})
}

func TestMergeArtPagesDuplicateTitlesPositional(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第1章", "", "<p>正文2</p>"),
	}
	item := Item{
		Title:   "第1章$$$第1章",
		Content: "<p>正文1改</p>$$$<p>正文2改</p>",
	}
	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	pagesEqual(t, pages, []Page{
		art("第1章", "", "<p>正文1改</p>"),
		art("第1章", "", "<p>正文2改</p>"),
	})
}

func TestMergeArtPagesNoTitleSnapshotAppend(t *testing.T) {
	existing := []Page{
		art("第1章", "备注1", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
	}
	item := Item{Content: "<p>正文1</p>$$$<p>正文2</p>$$$<p>正文3</p>$$$<p>正文4</p>"}

	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	want := []Page{
		art("第1章", "备注1", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
		art("", "", "<p>正文4</p>"),
	}
	pagesEqual(t, pages, want)

	again, changed := mergeArt(t, pages, item)
	if changed {
		t.Fatalf("replay changed = true, want false")
	}
	pagesEqual(t, again, want)
}

func TestMergeArtPagesNoTitleSnapshotEmptySuffix(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
	}
	item := Item{Content: "<p>正文1</p>$$$<p>正文2</p>$$$$$$<p>正文3</p>"}
	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	pagesEqual(t, pages, []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("", "", "<p>正文3</p>"),
	})
}

func TestMergeArtPagesSingleToSingleSameTitleKeepsNote(t *testing.T) {
	existing := []Page{art("第1章", "原备注", "<p>旧正文</p>")}
	pages, changed := mergeArt(t, existing, Item{
		Title:   "第1章",
		Note:    "新备注",
		Content: "<p>新正文</p>",
	})
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	pagesEqual(t, pages, []Page{art("第1章", "原备注", "<p>新正文</p>")})
}

func TestMergeArtPagesNewestFirst(t *testing.T) {
	existing := []Page{art("第1章", "原备注", "<p>正文1</p>")}
	item := Item{
		Title:   "第2章$$$第1章",
		Content: "<p>正文2</p>$$$<p>正文1</p>",
	}
	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	want := []Page{
		art("第1章", "原备注", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
	}
	pagesEqual(t, pages, want)

	again, changed := mergeArt(t, pages, item)
	if changed {
		t.Fatalf("replay changed = true, want false")
	}
	pagesEqual(t, again, want)
}

func TestMergeArtPagesNoTitleTrailingSeparator(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
	}
	// [D, 空, 空]: same page count as existing, no titles, no prefix — nothing
	// can be placed, so nothing changes.
	pages, changed := mergeArt(t, existing, Item{Content: "<p>未知章节</p>$$$$$$"})
	if changed {
		t.Fatalf("changed = true, want false")
	}
	pagesEqual(t, pages, existing)
}

func TestMergeArtPagesNoTitlePrefixMismatch(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
	}
	pages, changed := mergeArt(t, existing, Item{Content: "<p>正文甲</p>$$$<p>正文乙</p>$$$<p>正文丙</p>"})
	if changed {
		t.Fatalf("changed = true, want false")
	}
	pagesEqual(t, pages, existing)
}

func TestMergeArtPagesDuplicateNewChapterDedupAcrossRounds(t *testing.T) {
	existing := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
	}
	item := Item{
		Title:   "第4章$$$第4章",
		Content: "<p>正文4a</p>$$$<p>正文4b</p>",
	}
	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	want := []Page{
		art("第1章", "", "<p>正文1</p>"),
		art("第2章", "", "<p>正文2</p>"),
		art("第3章", "", "<p>正文3</p>"),
		art("第4章", "", "<p>正文4a</p>"),
		art("第4章", "", "<p>正文4b</p>"),
	}
	pagesEqual(t, pages, want)

	for round := 0; round < 2; round++ {
		again, changed := mergeArt(t, pages, item)
		if changed {
			t.Fatalf("round %d: changed = true, want false", round)
		}
		pagesEqual(t, again, want)
	}
}

func TestMergeArtPagesMultiPageNoteReplacedByUniqueTitle(t *testing.T) {
	existing := []Page{
		art("第1章", "旧备注1", "<p>正文1</p>"),
		art("第2章", "旧备注2", "<p>正文2</p>"),
	}
	item := Item{
		Title:   "第1章$$$第2章",
		Note:    "新备注1$$$新备注2",
		Content: "<p>正文1改</p>$$$<p>正文2改</p>",
	}
	pages, changed := mergeArt(t, existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	// Multi-page, matched by unique title, non-empty note -> note replaced.
	pagesEqual(t, pages, []Page{
		art("第1章", "新备注1", "<p>正文1改</p>"),
		art("第2章", "新备注2", "<p>正文2改</p>"),
	})
}

func TestMergeArtPagesSanitizerApplied(t *testing.T) {
	// A sanitizer that strips <script> proves the hook is applied to incoming
	// content (and to existing for the signature comparison).
	strip := func(s string) string {
		for strings.Contains(s, "<script>") {
			i := strings.Index(s, "<script>")
			j := strings.Index(s, "</script>")
			s = s[:i] + s[j+len("</script>"):]
		}
		return s
	}
	existing := []Page{art("第1章", "", "<p>正文</p>")}
	item := Item{
		Title:   "第1章",
		Content: "<p>正文</p><script>alert(1)</script>",
	}
	pages, changed := MergeArtPages(existing, item, strip)
	if changed {
		t.Fatalf("changed = true, want false (script stripped to equal content)")
	}
	pagesEqual(t, pages, existing)
}

func TestParseMangaSourcesEmpty(t *testing.T) {
	if got := ParseMangaSources(Item{}); got != nil {
		t.Fatalf("ParseMangaSources(empty) = %#v, want nil", got)
	}
	if got := ParseMangaSources(Item{PlayFrom: "0"}); got != nil {
		t.Fatalf("ParseMangaSources(play_from=0) = %#v, want nil", got)
	}
}

func TestParseMangaSources(t *testing.T) {
	item := Item{
		PlayFrom: "原来源$$$新来源$$$新来源",
		PlayURL:  "恶意替换$https://img.test/bad$$$新章$https://img.test/new$$$重复$https://img.test/duplicate",
	}
	got := ParseMangaSources(item)
	want := []MangaSource{
		{SID: 1, Name: "原来源", Chapters: []MangaChapter{
			{NID: 1, Name: "恶意替换", URL: "https://img.test/bad", Pages: []string{}},
		}},
		{SID: 2, Name: "新来源", Chapters: []MangaChapter{
			{NID: 1, Name: "新章", URL: "https://img.test/new", Pages: []string{}},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseMangaSources = %#v, want %#v", got, want)
	}
}

func TestParseMangaSourcesSparseNIDAndEmptyChapters(t *testing.T) {
	// "#第二章$..." gives the second episode nid=2; an empty play_url yields
	// empty-chapter sources.
	got := ParseMangaSources(Item{PlayFrom: "来源甲$$$来源甲$$$来源乙", PlayURL: ""})
	want := []MangaSource{
		{SID: 1, Name: "来源甲", Chapters: []MangaChapter{}},
		{SID: 2, Name: "来源乙", Chapters: []MangaChapter{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseMangaSources = %#v, want %#v", got, want)
	}

	got = ParseMangaSources(Item{PlayFrom: "新来源", PlayURL: "#第二章$https://img.test/2"})
	if len(got) != 1 || len(got[0].Chapters) != 1 || got[0].Chapters[0].NID != 2 {
		t.Fatalf("ParseMangaSources sparse = %#v, want one chapter nid=2", got)
	}
}

func TestMergeMangaSourcesAppendPreservesExisting(t *testing.T) {
	existing := []MangaSource{
		{SID: 3, Name: "原来源", Chapters: []MangaChapter{
			{NID: 2, Name: "一", URL: "https://img.test/1", Pages: []string{"https://img.test/1.jpg"}},
			{NID: 5, Name: "二", URL: "https://img.test/2", Pages: []string{"https://img.test/2.jpg"}},
			{NID: 9, Name: "三", URL: "https://img.test/3", Pages: []string{"https://img.test/3.jpg"}},
		}},
	}
	item := Item{
		PlayFrom: "原来源$$$新来源$$$新来源",
		PlayURL:  "恶意替换$https://img.test/bad$$$新章$https://img.test/new$$$重复$https://img.test/duplicate",
	}
	got, changed := MergeMangaSources(existing, item)
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if !reflect.DeepEqual(got[0], existing[0]) {
		t.Fatalf("existing source modified: %#v", got[0])
	}
	want := MangaSource{SID: 4, Name: "新来源", Chapters: []MangaChapter{
		{NID: 1, Name: "新章", URL: "https://img.test/new", Pages: []string{}},
	}}
	if !reflect.DeepEqual(got[1], want) {
		t.Fatalf("appended source = %#v, want %#v", got[1], want)
	}
}

func TestMergeMangaSourcesNoNewSource(t *testing.T) {
	existing := []MangaSource{
		{SID: 3, Name: "原来源", Chapters: []MangaChapter{
			{NID: 2, Name: "一", URL: "https://img.test/1"},
		}},
	}
	got, changed := MergeMangaSources(existing, Item{PlayFrom: "原来源", PlayURL: "恶意替换$https://img.test/bad"})
	if changed || got != nil {
		t.Fatalf("got=%v changed=%v, want nil,false", got, changed)
	}
}

func TestMergeMangaSourcesEmptyChaptersSourceAppended(t *testing.T) {
	existing := []MangaSource{
		{SID: 3, Name: "原来源", Chapters: []MangaChapter{
			{NID: 2, Name: "一", URL: "https://img.test/1"},
		}},
	}
	got, changed := MergeMangaSources(existing, Item{PlayFrom: "空章来源", PlayURL: ""})
	if !changed {
		t.Fatalf("changed = false, want true")
	}
	want := []MangaSource{
		existing[0],
		{SID: 4, Name: "空章来源", Chapters: []MangaChapter{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got = %#v, want %#v", got, want)
	}
}

func TestSplitChapterPages(t *testing.T) {
	cases := []struct {
		name string
		url  string
		want []string
	}{
		{"single url", "https://img.test/a.jpg", nil},
		{"trailing comma", "https://img.test/a.jpg,", nil},
		{"query comma", "https://img.test/a.jpg?size=1,2", nil},
		{"mixed non-url", "https://img.test/a.jpg,notaurl", nil},
		{"two images", "https://img.test/a.jpg,https://img.test/b.jpg", []string{"https://img.test/a.jpg", "https://img.test/b.jpg"}},
		{"trim and drop empty", "https://img.test/a.jpg , https://img.test/b.jpg,,", []string{"https://img.test/a.jpg", "https://img.test/b.jpg"}},
		{"relative path", "/local/1.jpg,/local/2.jpg", []string{"/local/1.jpg", "/local/2.jpg"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := splitChapterPages(c.url)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("splitChapterPages(%q) = %#v, want %#v", c.url, got, c.want)
			}
		})
	}
}

func TestParseMangaSourcesMultiImageIntoPages(t *testing.T) {
	item := Item{
		PlayFrom: "maccms_spider",
		PlayURL:  "第1话$https://img.i279.test/a.jpg,https://img.i279.test/b.jpg#第2话$https://img.i279.test/only.jpg#第3话$/local/1.jpg,/local/2.jpg",
	}
	got := ParseMangaSources(item)
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	chapters := got[0].Chapters
	if len(chapters) != 3 {
		t.Fatalf("chapters = %d, want 3", len(chapters))
	}
	if chapters[0].URL != "" || !reflect.DeepEqual(chapters[0].Pages, []string{"https://img.i279.test/a.jpg", "https://img.i279.test/b.jpg"}) {
		t.Fatalf("chapters[0] = %#v", chapters[0])
	}
	if chapters[1].URL != "https://img.i279.test/only.jpg" || len(chapters[1].Pages) != 0 {
		t.Fatalf("chapters[1] = %#v", chapters[1])
	}
	if chapters[2].URL != "" || !reflect.DeepEqual(chapters[2].Pages, []string{"/local/1.jpg", "/local/2.jpg"}) {
		t.Fatalf("chapters[2] = %#v", chapters[2])
	}
}

// TestPHPTrimMatchesPHPDefault verifies phpTrim strips exactly PHP trim()'s
// default character set and nothing more. The collect guards mirror v11's
// trim() calls, so the wider Unicode whitespace that strings.TrimSpace also
// strips (NBSP, full-width space, form feed) must be preserved — otherwise a
// title/note/source consisting of such a character would be silently emptied.
func TestPHPTrimMatchesPHPDefault(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"  \t\n\r\x00\x0B", ""},                 // all six default chars stripped
		{"\x00abc\x0B", "abc"},                   // interior kept, edges stripped
		{"\u00a0", "\u00a0"},                     // NBSP: not in PHP trim set
		{"\u3000", "\u3000"},                     // full-width space: not stripped
		{"\f", "\f"},                             // form feed: not in PHP trim set
		{" \t\u3000x\u3000\t ", "\u3000x\u3000"}, // only the ASCII set trimmed
	}
	for _, c := range cases {
		if got := phpTrim(c.in); got != c.want {
			t.Fatalf("phpTrim(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestFilledPHPTrimBoundary verifies filled() treats only the PHP trim set as
// blank: Unicode whitespace and form feed are non-empty in v11, so a content
// field holding them is "filled" rather than silently dropped.
func TestFilledPHPTrimBoundary(t *testing.T) {
	for _, blank := range []string{"", "0", " \t\n\r\x00\x0B"} {
		if filled(blank) {
			t.Fatalf("filled(%q) = true, want false", blank)
		}
	}
	for _, keep := range []string{"\u00a0", "\u3000", "\f", " \u3000"} {
		if !filled(keep) {
			t.Fatalf("filled(%q) = false, want true (PHP trim keeps it)", keep)
		}
	}
}
