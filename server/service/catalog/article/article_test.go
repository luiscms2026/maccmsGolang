package article

import "testing"

func intPtr(v int) *int { return &v }

func TestSplitPageCountIsMaxAcrossColumns(t *testing.T) {
	// 3 title segments, 2 note segments, 4 content segments → 4 pages; missing
	// segments in shorter columns are padded with "".
	got := Split("t1$$$t2$$$t3", "n1$$$n2", "c1$$$c2$$$c3$$$c4")
	if len(got) != 4 {
		t.Fatalf("page count = %d, want 4", len(got))
	}
	if got[0].Title != "t1" || got[0].Note != "n1" || got[0].Content != "c1" {
		t.Fatalf("page 1 = %#v", got[0])
	}
	if got[1].Title != "t2" || got[1].Note != "n2" || got[1].Content != "c2" {
		t.Fatalf("page 2 = %#v", got[1])
	}
	if got[2].Title != "t3" || got[2].Note != "" || got[2].Content != "c3" {
		t.Fatalf("page 3 note must be padded empty: %#v", got[2])
	}
	if got[3].Title != "" || got[3].Note != "" || got[3].Content != "c4" {
		t.Fatalf("page 4 title/note must be padded empty: %#v", got[3])
	}
}

func TestSplitEmptyColumnsYieldZeroPages(t *testing.T) {
	if got := Split("", "", ""); len(got) != 0 {
		t.Fatalf("empty article page count = %d, want 0", len(got))
	}
}

func TestSplitSingleSegment(t *testing.T) {
	got := Split("Title", "", "Body")
	if len(got) != 1 {
		t.Fatalf("page count = %d, want 1", len(got))
	}
	if got[0] != (Body{Title: "Title", Note: "", Content: "Body"}) {
		t.Fatalf("page = %#v", got[0])
	}
}

func TestSplitTrailingSeparatorKeepsEmptySegment(t *testing.T) {
	// v11 explode("$$$", "a$$$") == ["a", ""]; the trailing empty page must be
	// preserved, not dropped.
	got := Split("a$$$", "", "x$$$")
	if len(got) != 2 {
		t.Fatalf("page count = %d, want 2", len(got))
	}
	if got[1] != (Body{Title: "", Note: "", Content: ""}) {
		t.Fatalf("trailing page = %#v, want all-empty", got[1])
	}
}

func TestModelInBounds(t *testing.T) {
	m := New("a$$$b$$$c", "", "1$$$2$$$3", false)

	for page, want := range map[int]bool{
		0:  false,
		-1: false,
		1:  true,
		2:  true,
		3:  true,
		4:  false,
	} {
		if got := m.InBounds(page); got != want {
			t.Errorf("InBounds(%d) = %v, want %v", page, got, want)
		}
	}
}

func TestModelPagePrevNextBoundary(t *testing.T) {
	m := New("T1$$$T2$$$T3", "N1$$$N2$$$N3", "C1$$$C2$$$C3", false)

	tests := []struct {
		page int
		prev *int
		next *int
	}{
		{1, nil, intPtr(2)},
		{2, intPtr(1), intPtr(3)},
		{3, intPtr(2), nil},
	}
	for _, tc := range tests {
		p, ok := m.Page(tc.page, false)
		if !ok {
			t.Fatalf("Page(%d) not ok", tc.page)
		}
		if p.PageCount != 3 {
			t.Errorf("Page(%d).PageCount = %d, want 3", tc.page, p.PageCount)
		}
		if (p.Prev == nil) != (tc.prev == nil) || (p.Prev != nil && *p.Prev != *tc.prev) {
			t.Errorf("Page(%d).Prev = %v, want %v", tc.page, p.Prev, tc.prev)
		}
		if (p.Next == nil) != (tc.next == nil) || (p.Next != nil && *p.Next != *tc.next) {
			t.Errorf("Page(%d).Next = %v, want %v", tc.page, p.Next, tc.next)
		}
	}
}

func TestModelPageOutOfBounds(t *testing.T) {
	m := New("T", "", "C", false)
	for _, page := range []int{0, -1, 2, 99} {
		if _, ok := m.Page(page, false); ok {
			t.Errorf("Page(%d) ok = true, want false (out of bounds)", page)
		}
	}
}

func TestModelPageRestrictedBlanksTextButKeepsStructure(t *testing.T) {
	m := New("T1$$$T2", "N1$$$N2", "C1$$$C2", false)

	p, ok := m.Page(1, true)
	if !ok {
		t.Fatalf("Page(1) not ok")
	}
	if p.Title != "T1" {
		t.Errorf("restricted must keep title, got %q", p.Title)
	}
	if p.Note != "" || p.Content != "" {
		t.Errorf("restricted must blank note/content, got note=%q content=%q", p.Note, p.Content)
	}
	if p.PageCount != 2 {
		t.Errorf("restricted must keep page_count, got %d", p.PageCount)
	}
	if p.Next == nil || *p.Next != 2 {
		t.Errorf("restricted must keep next, got %v", p.Next)
	}
	if !p.Restricted {
		t.Error("Restricted flag must be true")
	}
}

func TestModelFallbackFlags(t *testing.T) {
	got := New("T", "", "C", true)
	if !got.Fallback() {
		t.Error("Fallback() = false, want true")
	}
	meta := got.Meta()
	if len(meta) != 1 || meta[0].TitleFallback != true {
		t.Fatalf("Meta() = %#v, want single page with TitleFallback true", meta)
	}
	p, ok := got.Page(1, false)
	if !ok {
		t.Fatalf("Page(1) not ok")
	}
	if !p.TitleFallback || !p.ContentFallback {
		t.Errorf("fallback page must set TitleFallback/ContentFallback, got %#v", p)
	}

	def := New("T", "", "C", false).Meta()
	if def[0].TitleFallback {
		t.Error("default language page must not set TitleFallback")
	}
}

func TestBodiesReturnsCopy(t *testing.T) {
	m := New("A", "", "C", false)
	cp := m.Bodies()
	cp[0].Content = "mutated"
	if m.Bodies()[0].Content != "C" {
		t.Error("Bodies() must return a copy, not the internal slice")
	}
}

func TestLatestChapter(t *testing.T) {
	tests := []struct {
		title string
		want  string
	}{
		{"", ""},
		{"Chapter One", "Chapter One"},
		{"C1$$$C2$$$C3", "C3"},
		{"C1$$$C2$$$", "C2"},   // trailing empty segment skipped
		{"C1$$$  $$$C3", "C3"}, // whitespace-only segment skipped
		{"$$$", ""},            // no non-empty segment
	}
	for _, tc := range tests {
		if got := LatestChapter(tc.title); got != tc.want {
			t.Errorf("LatestChapter(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}

func TestModelEmptyArticleRegression(t *testing.T) {
	// 空章节回归：三列全空 → 0 页，而非 1 个空页或越界/panic。
	m := New("", "", "", false)
	if got := m.Count(); got != 0 {
		t.Fatalf("Count() = %d, want 0", got)
	}
	if m.InBounds(1) {
		t.Error("InBounds(1) = true, want false for empty article")
	}
	if _, ok := m.Page(1, false); ok {
		t.Error("Page(1) ok = true, want false for empty article")
	}
	if got := m.Meta(); len(got) != 0 {
		t.Errorf("Meta() = %#v, want empty", got)
	}
	if got := m.Bodies(); len(got) != 0 {
		t.Errorf("Bodies() = %#v, want empty", got)
	}
}

func TestModelSinglePageHasNoPrevNext(t *testing.T) {
	// 分页边界：单页文章 prev 与 next 同时为 nil（首尾边界重合）。
	p, ok := New("T", "N", "C", false).Page(1, false)
	if !ok {
		t.Fatalf("Page(1) not ok")
	}
	if p.PageCount != 1 {
		t.Errorf("PageCount = %d, want 1", p.PageCount)
	}
	if p.Prev != nil || p.Next != nil {
		t.Errorf("single page prev=%v next=%v, want both nil", p.Prev, p.Next)
	}
}

func TestModelPageHugePageNumberDoesNotOverflow(t *testing.T) {
	// 分页边界：超大页码不得因 page-1 溢出而误判为存在。
	m := New("T1$$$T2", "", "C1$$$C2", false)
	maxInt := int(^uint(0) >> 1)
	for _, page := range []int{maxInt, maxInt - 1, 1 << 30} {
		if m.InBounds(page) {
			t.Errorf("InBounds(%d) = true, want false", page)
		}
		if _, ok := m.Page(page, false); ok {
			t.Errorf("Page(%d) ok = true, want false", page)
		}
	}
}

func TestSplitWhitespaceColumnIsNotEmpty(t *testing.T) {
	// 边界：仅空字符串视为“无段”；纯空白列仍是一段（v11 用 === '' 判断）。
	got := Split("  ", "", "")
	if len(got) != 1 {
		t.Fatalf("page count = %d, want 1", len(got))
	}
	if got[0].Title != "  " {
		t.Errorf("whitespace title must be preserved, got %q", got[0].Title)
	}
}

func TestSplitInteriorEmptySegmentPreserved(t *testing.T) {
	// 空章节回归：中间空段（a$$$$$$b → [a, "", b]）必须保留为空页，不跳过。
	got := Split("a$$$$$$b", "", "")
	if len(got) != 3 {
		t.Fatalf("page count = %d, want 3", len(got))
	}
	if got[1].Title != "" {
		t.Errorf("interior empty segment title = %q, want empty", got[1].Title)
	}
}

func TestSplitSeparatorOnlyColumnYieldsEmptyPages(t *testing.T) {
	// 空章节回归："$$$" 拆成两个空段，均保留。
	got := Split("$$$", "", "")
	if len(got) != 2 {
		t.Fatalf("page count = %d, want 2", len(got))
	}
	if got[0].Title != "" || got[1].Title != "" {
		t.Errorf("separator-only pages = %#v, want both empty titles", got)
	}
}

func TestSplitEmptyTitleWithContentPagesExist(t *testing.T) {
	// 空章节回归：标题整列为空但正文有段 → 页结构由正文驱动，标题为空。
	got := Split("", "", "C1$$$C2")
	if len(got) != 2 {
		t.Fatalf("page count = %d, want 2", len(got))
	}
	if got[0].Title != "" || got[0].Content != "C1" {
		t.Errorf("page 1 = %#v, want empty title and C1", got[0])
	}
	if got[1].Title != "" || got[1].Content != "C2" {
		t.Errorf("page 2 = %#v, want empty title and C2", got[1])
	}
}

func TestModelMetaPagesSequential(t *testing.T) {
	// 分页边界：Meta() 输出 1..N 连续页码且标题对应各段。
	m := New("T1$$$T2$$$T3", "", "", false)
	meta := m.Meta()
	if len(meta) != 3 {
		t.Fatalf("len(Meta()) = %d, want 3", len(meta))
	}
	for i, want := range []string{"T1", "T2", "T3"} {
		if meta[i].Page != i+1 || meta[i].Title != want {
			t.Errorf("Meta()[%d] = %#v, want page %d title %q", i, meta[i], i+1, want)
		}
	}
}
