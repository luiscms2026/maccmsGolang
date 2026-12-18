package mangachapter

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// TestD03 is the manga-chapter public-read acceptance umbrella for the
// V17350 slice (reference/domains/03-catalog.md A3/A5; trace.tsv V17350:
// GET /api/mangas/{id}/chapters/{sid}/{nid}, 200/404/503). It covers the
// locate-by-(sid,nid), the sid/nid-ordered list with prev/next, the visibility
// gate and the (manga_id,sid,nid) unique-key invariant. The umbrella must
// actually RUN and PASS; a missing entry would let the domain acceptance gate
// (`go test -run '^TestD03$'`) pass with zero tests.
func TestD03(t *testing.T) {
	t.Run("V17350", testD03ChapterPage)
	t.Run("not_found", testD03NotFound)
	t.Run("invisible", testD03Invisible)
	t.Run("unique_key", testD03UniqueKey)
	t.Run("list_order", testD03ListOrder)
}

func ctx() context.Context { return context.Background() }

// seedStore returns a store with a visible two-line manga: sid=1 has episodes
// 1..3, sid=2 has a single episode 1. It is the standard positive fixture.
func seedStore() *MemoryStore {
	m := NewMemoryStore()
	m.SetMangaVisible(1, true)
	_ = m.Insert(1,
		Chapter{SID: 2, NID: 1, Name: "线路二-第1话", URL: "http://x/b1", Pages: []string{"b1-1"}},
		Chapter{SID: 1, NID: 2, Name: "第2话", URL: "http://x/2", Pages: []string{"p2-1", "p2-2"}},
		Chapter{SID: 1, NID: 1, Name: "第1话", URL: "http://x/1", Pages: []string{"p1"}},
		Chapter{SID: 1, NID: 3, Name: "第3话", URL: "http://x/3", Pages: []string{"p3"}},
	)
	return m
}

// testD03ChapterPage covers the positive V17350 shape: the located chapter
// carries name/url/pages and the correct prev/next neighbors within the same
// line (sid), never crossing into another line.
func testD03ChapterPage(t *testing.T) {
	svc := New(seedStore())

	t.Run("middle_chapter_has_prev_and_next", func(t *testing.T) {
		got, err := svc.Chapter(ctx(), 1, 1, 2)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got == nil {
			t.Fatal("Chapter(1,1,2) = nil, want a page")
		}
		if got.SID != 1 || got.NID != 2 || got.Name != "第2话" {
			t.Fatalf("Chapter identity = %+v, want sid 1 nid 2 name 第2话", got)
		}
		if got.URL != "http://x/2" {
			t.Fatalf("Chapter url = %q, want http://x/2", got.URL)
		}
		if !reflect.DeepEqual(got.Pages, []string{"p2-1", "p2-2"}) {
			t.Fatalf("Chapter pages = %v, want [p2-1 p2-2]", got.Pages)
		}
		if got.Prev == nil || got.Prev.NID != 1 || got.Prev.Name != "第1话" {
			t.Fatalf("Chapter prev = %+v, want nid 1 name 第1话", got.Prev)
		}
		if got.Next == nil || got.Next.NID != 3 || got.Next.Name != "第3话" {
			t.Fatalf("Chapter next = %+v, want nid 3 name 第3话", got.Next)
		}
	})

	t.Run("first_chapter_no_prev", func(t *testing.T) {
		got, err := svc.Chapter(ctx(), 1, 1, 1)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got == nil || got.Prev != nil {
			t.Fatalf("Chapter(1,1,1) prev = %+v, want nil", got)
		}
		if got.Next == nil || got.Next.NID != 2 {
			t.Fatalf("Chapter(1,1,1) next = %+v, want nid 2", got.Next)
		}
	})

	t.Run("last_chapter_no_next", func(t *testing.T) {
		got, err := svc.Chapter(ctx(), 1, 1, 3)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got == nil || got.Next != nil {
			t.Fatalf("Chapter(1,1,3) next = %+v, want nil", got)
		}
		if got.Prev == nil || got.Prev.NID != 2 {
			t.Fatalf("Chapter(1,1,3) prev = %+v, want nid 2", got.Prev)
		}
	})

	t.Run("prev_next_stay_within_line", func(t *testing.T) {
		// sid=2 has a single episode: no prev/next even though sid=1 has
		// neighbors — v11 never crosses lines.
		got, err := svc.Chapter(ctx(), 1, 2, 1)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got == nil || got.Prev != nil || got.Next != nil {
			t.Fatalf("Chapter(1,2,1) prev/next = %+v/%+v, want nil/nil", got.Prev, got.Next)
		}
	})
}

// testD03NotFound covers the null -> 404 branches: a (sid, nid) that does not
// exist (unknown sid, unknown nid within a known line) yields a nil page.
func testD03NotFound(t *testing.T) {
	svc := New(seedStore())

	t.Run("unknown_nid_in_known_line", func(t *testing.T) {
		got, err := svc.Chapter(ctx(), 1, 1, 99)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got != nil {
			t.Fatalf("Chapter(1,1,99) = %+v, want nil", got)
		}
	})

	t.Run("unknown_sid", func(t *testing.T) {
		got, err := svc.Chapter(ctx(), 1, 9, 1)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got != nil {
			t.Fatalf("Chapter(1,9,1) = %+v, want nil", got)
		}
	})

	t.Run("unknown_nid_in_known_other_line", func(t *testing.T) {
		got, err := svc.Chapter(ctx(), 1, 2, 2)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got != nil {
			t.Fatalf("Chapter(1,2,2) = %+v, want nil", got)
		}
	})
}

// testD03Invisible covers the visibility gate: a missing, disabled or recycled
// manga yields a nil page and a nil list, indistinguishable from a missing
// (sid, nid) — the two cases are not distinguished (both map to 404).
func testD03Invisible(t *testing.T) {
	m := NewMemoryStore()
	m.SetMangaVisible(3, false) // exists but disabled/recycled
	_ = m.Insert(3, Chapter{SID: 1, NID: 1, Name: "隐形", URL: "http://x/h", Pages: []string{"h"}})
	m.SetMangaVisible(4, true) // visible but no chapters
	svc := New(m)

	t.Run("missing_manga_null", func(t *testing.T) {
		got, err := svc.Chapter(ctx(), 2, 1, 1)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got != nil {
			t.Fatalf("Chapter(missing manga) = %+v, want nil", got)
		}
	})

	t.Run("invisible_manga_null_even_with_chapters", func(t *testing.T) {
		got, err := svc.Chapter(ctx(), 3, 1, 1)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got != nil {
			t.Fatalf("Chapter(invisible manga) = %+v, want nil", got)
		}
	})

	t.Run("visible_manga_without_chapters_null", func(t *testing.T) {
		got, err := svc.Chapter(ctx(), 4, 1, 1)
		if err != nil {
			t.Fatalf("Chapter err = %v", err)
		}
		if got != nil {
			t.Fatalf("Chapter(no chapters) = %+v, want nil", got)
		}
	})

	t.Run("list_nil_for_invisible", func(t *testing.T) {
		for _, id := range []int32{2, 3} {
			got, err := svc.List(ctx(), id)
			if err != nil {
				t.Fatalf("List(%d) err = %v", id, err)
			}
			if got != nil {
				t.Fatalf("List(%d) = %v, want nil", id, got)
			}
		}
	})

	t.Run("list_empty_for_visible_no_chapters", func(t *testing.T) {
		got, err := svc.List(ctx(), 4)
		if err != nil {
			t.Fatalf("List err = %v", err)
		}
		if got == nil || len(got) != 0 {
			t.Fatalf("List(visible no chapters) = %v, want empty non-nil", got)
		}
	})
}

// testD03UniqueKey covers the (manga_id, sid, nid) unique-key invariant: a
// duplicate within the same manga is rejected, the same (sid, nid) coexists
// across mangas, and a batch containing a duplicate is rejected atomically.
func testD03UniqueKey(t *testing.T) {
	m := NewMemoryStore()
	if err := m.Insert(1, Chapter{SID: 1, NID: 1, Name: "a1"}); err != nil {
		t.Fatalf("seed Insert err = %v", err)
	}

	t.Run("duplicate_same_manga_rejected", func(t *testing.T) {
		err := m.Insert(1, Chapter{SID: 1, NID: 1, Name: "a1-dup"})
		if !errors.Is(err, ErrDuplicateChapter) {
			t.Fatalf("Insert dup err = %v, want ErrDuplicateChapter", err)
		}
	})

	t.Run("same_sid_nid_different_manga_coexists", func(t *testing.T) {
		if err := m.Insert(2, Chapter{SID: 1, NID: 1, Name: "m2"}); err != nil {
			t.Fatalf("Insert different manga err = %v", err)
		}
	})

	t.Run("batch_duplicate_rejected_atomically", func(t *testing.T) {
		err := m.Insert(1,
			Chapter{SID: 1, NID: 2, Name: "new"},
			Chapter{SID: 1, NID: 1, Name: "dup"},
		)
		if !errors.Is(err, ErrDuplicateChapter) {
			t.Fatalf("Insert batch dup err = %v, want ErrDuplicateChapter", err)
		}
		// The new row must not have been partially committed.
		chapters, _ := m.Chapters(ctx(), 1)
		for _, ch := range chapters {
			if ch.NID == 2 {
				t.Fatalf("batch duplicate left partial insert of nid 2")
			}
		}
	})

	t.Run("in_batch_duplicate_rejected", func(t *testing.T) {
		err := m.Insert(1,
			Chapter{SID: 2, NID: 1, Name: "x"},
			Chapter{SID: 2, NID: 1, Name: "y"},
		)
		if !errors.Is(err, ErrDuplicateChapter) {
			t.Fatalf("Insert in-batch dup err = %v, want ErrDuplicateChapter", err)
		}
	})
}

// testD03ListOrder covers the chapter-list ordering: sid ASC then nid ASC,
// regardless of insertion order.
func testD03ListOrder(t *testing.T) {
	m := NewMemoryStore()
	m.SetMangaVisible(1, true)
	// Insert out of order on purpose; the store must sort.
	_ = m.Insert(1,
		Chapter{SID: 2, NID: 1, Name: "b1"},
		Chapter{SID: 1, NID: 3, Name: "a3"},
		Chapter{SID: 1, NID: 1, Name: "a1"},
		Chapter{SID: 2, NID: 2, Name: "b2"},
		Chapter{SID: 1, NID: 2, Name: "a2"},
	)
	svc := New(m)

	got, err := svc.List(ctx(), 1)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	want := []struct{ sid, nid int }{
		{1, 1}, {1, 2}, {1, 3}, {2, 1}, {2, 2},
	}
	if len(got) != len(want) {
		t.Fatalf("List len = %d, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].SID != w.sid || got[i].NID != w.nid {
			t.Fatalf("List[%d] = (%d,%d), want (%d,%d)", i, got[i].SID, got[i].NID, w.sid, w.nid)
		}
	}
}

// failingStore returns a fixed error, simulating a storage failure (e.g. DB
// unreachable), for the error-propagation test.
type failingStore struct {
	err error
}

func (f failingStore) MangaVisible(context.Context, int32) (bool, error) { return false, f.err }
func (f failingStore) Chapters(context.Context, int32) ([]Chapter, error) {
	return nil, f.err
}

// TestStoreFailurePropagates proves a store failure surfaces as an error rather
// than being mistaken for a nil page (404) — a dependency failure must be
// observable, not silently swallowed (v11 would raise a 503 dependency failure
// from the read-through cache; here the store error propagates for the adapter
// to map).
func TestStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(failingStore{err: boom})

	if _, err := svc.Chapter(ctx(), 1, 1, 1); !errors.Is(err, boom) {
		t.Fatalf("Chapter error = %v, want %v", err, boom)
	}
	if _, err := svc.List(ctx(), 1); !errors.Is(err, boom) {
		t.Fatalf("List error = %v, want %v", err, boom)
	}
}
