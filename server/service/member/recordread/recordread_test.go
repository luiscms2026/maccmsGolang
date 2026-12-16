package recordread

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
)

func ctx() context.Context { return context.Background() }

// t0 is a fixed base clock so seeded rows have deterministic ordering.
var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// row is a shorthand for a stored Row. createdAt defaults to t0 when zero.
func row(id int64, userID uint32, mid, typ uint8, rid uint32, sid uint8, nid uint16) Row {
	return Row{
		ID: id, UserID: userID, Mid: mid, Type: typ, Rid: rid, Sid: sid, Nid: nid,
		CreatedAt: t0,
	}
}

// play is a type=4 row for play-history / read-chapters tests.
func play(id int64, userID uint32, mid uint8, rid uint32, sid uint8, nid uint16) Row {
	r := row(id, userID, mid, records.TypePlay, rid, sid, nid)
	r.Touch = uint64(id)
	return r
}

func ptr8(v uint8) *uint8 { return &v }

func newSvc() (*MemoryStore, *Service) {
	store := NewMemoryStore()
	return store, New(store)
}

// --- List ---

func TestListFourTypesNotConfused(t *testing.T) {
	store, svc := newSvc()
	seed := []Row{
		row(1, 7, records.MIDVod, records.TypeCollect, 101, 0, 0),
		row(2, 7, records.MIDVod, records.TypeWant, 102, 0, 0),
		row(3, 7, records.MIDVod, records.TypePlay, 103, 1, 1),
		row(4, 7, records.MIDVod, records.TypeDownload, 104, 1, 1),
	}
	for _, r := range seed {
		store.Seed(r)
	}

	want := map[uint8]int64{
		records.TypeCollect:  1,
		records.TypeWant:     2,
		records.TypePlay:     3,
		records.TypeDownload: 4,
	}
	for typ, wantID := range want {
		page, err := svc.List(ctx(), ListQuery{UserID: 7, Type: ptr8(typ)})
		if err != nil {
			t.Fatalf("List(type=%d) err = %v, want nil", typ, err)
		}
		if page.Total != 1 || len(page.Items) != 1 {
			t.Fatalf("List(type=%d) total/len = %d/%d, want 1/1", typ, page.Total, len(page.Items))
		}
		it := page.Items[0]
		if it.ID != wantID || it.Type != typ {
			t.Fatalf("List(type=%d) item = (id=%d,type=%d), want (id=%d,type=%d)", typ, it.ID, it.Type, wantID, typ)
		}
	}
}

func TestListDefaultAggregationWritableOnly(t *testing.T) {
	store, svc := newSvc()
	for _, r := range []Row{
		row(1, 7, records.MIDVod, records.TypeBrowse, 101, 0, 0),   // excluded (clear-only)
		row(2, 7, records.MIDVod, records.TypeCollect, 102, 0, 0),  // in
		row(3, 7, records.MIDVod, records.TypeWant, 103, 0, 0),     // in
		row(4, 7, records.MIDVod, records.TypePlay, 104, 1, 1),     // in
		row(5, 7, records.MIDVod, records.TypeDownload, 105, 1, 1), // excluded (readable-only)
	} {
		store.Seed(r)
	}

	page, err := svc.List(ctx(), ListQuery{UserID: 7})
	if err != nil {
		t.Fatalf("List() err = %v, want nil", err)
	}
	if page.Total != 3 || len(page.Items) != 3 {
		t.Fatalf("List() total/len = %d/%d, want 3/3", page.Total, len(page.Items))
	}
	for _, it := range page.Items {
		if it.Type == records.TypeBrowse || it.Type == records.TypeDownload {
			t.Fatalf("default aggregation leaked type=%d", it.Type)
		}
	}
}

func TestListExplicitBrowseAllowed(t *testing.T) {
	// v11 list() accepts an explicit type=1 (browse) even though it is not in
	// the default aggregation.
	store, svc := newSvc()
	store.Seed(row(1, 7, records.MIDVod, records.TypeBrowse, 101, 0, 0))

	page, err := svc.List(ctx(), ListQuery{UserID: 7, Type: ptr8(records.TypeBrowse)})
	if err != nil {
		t.Fatalf("List(type=1) err = %v, want nil", err)
	}
	if page.Total != 1 || page.Items[0].Type != records.TypeBrowse {
		t.Fatalf("List(type=1) = %+v, want one browse row", page)
	}
}

func TestListInvalidType(t *testing.T) {
	_, svc := newSvc()
	for _, typ := range []uint8{0, 6, 7, 200} {
		_, err := svc.List(ctx(), ListQuery{UserID: 7, Type: ptr8(typ)})
		if !errors.Is(err, ErrInvalidType) {
			t.Fatalf("List(type=%d) err = %v, want ErrInvalidType", typ, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code(type=%d) = %q, want %q", typ, Code(err), CodeValidationFailed)
		}
	}
}

func TestListEmptyUserID(t *testing.T) {
	_, svc := newSvc()
	if _, err := svc.List(ctx(), ListQuery{UserID: 0}); !errors.Is(err, ErrEmptyUserID) {
		t.Fatalf("List(user_id=0) err = %v, want ErrEmptyUserID", err)
	}
}

func TestListPaginationAndTotal(t *testing.T) {
	store, svc := newSvc()
	for i := int64(1); i <= 5; i++ {
		r := row(i, 7, records.MIDVod, records.TypeCollect, uint32(i), 0, 0)
		r.CreatedAt = t0.Add(time.Duration(i) * time.Minute)
		store.Seed(r)
	}

	page, err := svc.List(ctx(), ListQuery{UserID: 7, Type: ptr8(records.TypeCollect), Page: 2, PerPage: 2})
	if err != nil {
		t.Fatalf("List() err = %v, want nil", err)
	}
	if page.Total != 5 {
		t.Fatalf("Total = %d, want 5", page.Total)
	}
	if len(page.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2", len(page.Items))
	}
	if page.Page != 2 || page.PerPage != 2 {
		t.Fatalf("Page/PerPage = %d/%d, want 2/2", page.Page, page.PerPage)
	}
	// Newest first (rid 5..1): page 2 (per_page 2) holds the 3rd and 4th newest.
	if page.Items[0].Rid != 3 || page.Items[1].Rid != 2 {
		t.Fatalf("page 2 rids = %d,%d, want 3,2", page.Items[0].Rid, page.Items[1].Rid)
	}
}

func TestListDefaultsClampPagePerPage(t *testing.T) {
	store, svc := newSvc()
	store.Seed(row(1, 7, records.MIDVod, records.TypeCollect, 101, 0, 0))

	page, err := svc.List(ctx(), ListQuery{UserID: 7, Page: 0, PerPage: 0})
	if err != nil {
		t.Fatalf("List() err = %v, want nil", err)
	}
	if page.Page != 1 || page.PerPage != 20 {
		t.Fatalf("clamped Page/PerPage = %d/%d, want 1/20", page.Page, page.PerPage)
	}
}

func TestListHideFinishedDropsOnlyFinishedVodPlay(t *testing.T) {
	store, svc := newSvc()
	finishedVod := row(1, 7, records.MIDVod, records.TypePlay, 101, 1, 1)
	finishedVod.Position, finishedVod.Duration = 100, 100 // 100% -> finished
	unfinishedVod := row(2, 7, records.MIDVod, records.TypePlay, 102, 1, 2)
	unfinishedVod.Position, unfinishedVod.Duration = 50, 100 // 50% -> not finished
	finishedArt := row(3, 7, records.MIDArt, records.TypePlay, 103, 0, 3)
	finishedArt.Position, finishedArt.Duration = 100, 100 // non-vod: unaffected by hide_finished
	for _, r := range []Row{finishedVod, unfinishedVod, finishedArt} {
		store.Seed(r)
	}

	page, err := svc.List(ctx(), ListQuery{UserID: 7, Type: ptr8(records.TypePlay), HideFinished: true})
	if err != nil {
		t.Fatalf("List() err = %v, want nil", err)
	}
	if page.Total != 2 {
		t.Fatalf("hide_finished Total = %d, want 2 (drop finished vod play only)", page.Total)
	}
	for _, it := range page.Items {
		if it.ID == 1 {
			t.Fatalf("finished vod play row leaked past hide_finished")
		}
	}
}

func TestListFormatsPercentAndFinished(t *testing.T) {
	store, svc := newSvc()
	r := row(1, 7, records.MIDVod, records.TypePlay, 101, 1, 1)
	r.Position, r.Duration = 95, 100
	store.Seed(r)

	page, err := svc.List(ctx(), ListQuery{UserID: 7, Type: ptr8(records.TypePlay)})
	if err != nil {
		t.Fatalf("List() err = %v, want nil", err)
	}
	it := page.Items[0]
	if it.Percent != 95 {
		t.Fatalf("Percent = %d, want 95", it.Percent)
	}
	if !it.Finished {
		t.Fatalf("Finished = false, want true (95%% >= 95%%)")
	}
}

// --- Clear ---

func TestClearTypeDoesNotAffectOtherType(t *testing.T) {
	store, svc := newSvc()
	store.Seed(row(1, 7, records.MIDVod, records.TypeCollect, 101, 0, 0))
	store.Seed(row(2, 7, records.MIDVod, records.TypeCollect, 102, 0, 0))
	store.Seed(row(3, 7, records.MIDVod, records.TypePlay, 103, 1, 1))
	store.Seed(row(4, 7, records.MIDVod, records.TypePlay, 104, 1, 2))

	if err := svc.Clear(ctx(), ClearQuery{UserID: 7, Type: records.TypeCollect}); err != nil {
		t.Fatalf("Clear(type=2) err = %v, want nil", err)
	}
	if store.Count() != 2 {
		t.Fatalf("rows after clear(type=2) = %d, want 2 (type=4 untouched)", store.Count())
	}
	for _, id := range []int64{3, 4} {
		if _, ok := store.Get(id); !ok {
			t.Fatalf("type=4 row %d was wrongly cleared", id)
		}
	}
}

func TestClearTypeWhitelist(t *testing.T) {
	_, svc := newSvc()
	for _, typ := range []uint8{0, 6, 7} {
		err := svc.Clear(ctx(), ClearQuery{UserID: 7, Type: typ})
		if !errors.Is(err, ErrInvalidType) {
			t.Fatalf("Clear(type=%d) err = %v, want ErrInvalidType", typ, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code(type=%d) = %q, want %q", typ, Code(err), CodeValidationFailed)
		}
	}
	// All five known types are clearable.
	for _, typ := range []uint8{1, 2, 3, 4, 5} {
		if err := svc.Clear(ctx(), ClearQuery{UserID: 7, Type: typ}); err != nil {
			t.Fatalf("Clear(type=%d) err = %v, want nil", typ, err)
		}
	}
}

func TestClearEmptyUserID(t *testing.T) {
	_, svc := newSvc()
	if err := svc.Clear(ctx(), ClearQuery{UserID: 0, Type: records.TypeCollect}); !errors.Is(err, ErrEmptyUserID) {
		t.Fatalf("Clear(user_id=0) err = %v, want ErrEmptyUserID", err)
	}
}

func TestClearWithMidFilter(t *testing.T) {
	store, svc := newSvc()
	store.Seed(row(1, 7, records.MIDVod, records.TypePlay, 101, 1, 1))
	store.Seed(row(2, 7, records.MIDArt, records.TypePlay, 102, 0, 2))
	store.Seed(row(3, 7, records.MIDVod, records.TypePlay, 103, 1, 3))

	if err := svc.Clear(ctx(), ClearQuery{UserID: 7, Type: records.TypePlay, Mid: ptr8(records.MIDVod)}); err != nil {
		t.Fatalf("Clear(mid=1) err = %v, want nil", err)
	}
	if store.Count() != 1 {
		t.Fatalf("rows after clear(type=4,mid=1) = %d, want 1 (art row untouched)", store.Count())
	}
	if _, ok := store.Get(2); !ok {
		t.Fatalf("art play row was wrongly cleared")
	}
}

func TestClearOwnedByOtherUserUntouched(t *testing.T) {
	store, svc := newSvc()
	store.Seed(row(1, 7, records.MIDVod, records.TypeCollect, 101, 0, 0))
	store.Seed(row(2, 9, records.MIDVod, records.TypeCollect, 101, 0, 0))

	if err := svc.Clear(ctx(), ClearQuery{UserID: 7, Type: records.TypeCollect}); err != nil {
		t.Fatalf("Clear() err = %v, want nil", err)
	}
	if _, ok := store.Get(2); !ok {
		t.Fatalf("another user's row was wrongly cleared")
	}
}

// --- Delete ---

func TestDeleteIdempotent(t *testing.T) {
	store, svc := newSvc()
	store.Seed(row(1, 7, records.MIDVod, records.TypeCollect, 101, 0, 0))

	if err := svc.Delete(ctx(), 7, 1); err != nil {
		t.Fatalf("Delete(existing) err = %v, want nil", err)
	}
	if _, ok := store.Get(1); ok {
		t.Fatal("row 1 still present after delete")
	}
	// Deleting the now-missing id is idempotent (204), not an error.
	if err := svc.Delete(ctx(), 7, 1); err != nil {
		t.Fatalf("Delete(missing again) err = %v, want nil (idempotent)", err)
	}
	// A never-existing id is also a no-op.
	if err := svc.Delete(ctx(), 7, 9999); err != nil {
		t.Fatalf("Delete(never existed) err = %v, want nil", err)
	}
}

func TestDeleteOtherUsersRowUntouched(t *testing.T) {
	store, svc := newSvc()
	store.Seed(row(1, 9, records.MIDVod, records.TypeCollect, 101, 0, 0))

	if err := svc.Delete(ctx(), 7, 1); err != nil {
		t.Fatalf("Delete(other user's row) err = %v, want nil", err)
	}
	if _, ok := store.Get(1); !ok {
		t.Fatalf("another user's row was wrongly deleted")
	}
}

func TestDeleteEmptyUserID(t *testing.T) {
	_, svc := newSvc()
	if err := svc.Delete(ctx(), 0, 1); !errors.Is(err, ErrEmptyUserID) {
		t.Fatalf("Delete(user_id=0) err = %v, want ErrEmptyUserID", err)
	}
}

// --- Read paths do not write ---

func TestReadPathsDoNotWrite(t *testing.T) {
	store, svc := newSvc()
	store.Seed(row(1, 7, records.MIDVod, records.TypeCollect, 101, 0, 0))
	store.Seed(play(2, 7, records.MIDVod, 102, 1, 1))
	store.Seed(play(3, 7, records.MIDArt, 103, 0, 2))
	before := store.Snapshot()

	if _, err := svc.List(ctx(), ListQuery{UserID: 7}); err != nil {
		t.Fatalf("List() err = %v", err)
	}
	if _, err := svc.ListPlayMerged(ctx(), 7, nil, 1, 20); err != nil {
		t.Fatalf("ListPlayMerged() err = %v", err)
	}
	if _, err := svc.ReadChapters(ctx(), ReadChaptersQuery{UserID: 7, Mid: records.MIDArt, Rid: 103, Sid: 0}); err != nil {
		t.Fatalf("ReadChapters() err = %v", err)
	}

	after := store.Snapshot()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("read paths mutated the store:\nbefore=%+v\nafter =%+v", before, after)
	}
}

// --- ListPlayMerged ---

func TestPlayMergedMergeByMidRidPreservesOrder(t *testing.T) {
	store, svc := newSvc()
	// Title 6 (single episode) is watched most recently; title 5 was watched
	// over three episodes earlier. The store orders created_at DESC, id DESC,
	// so title 6 must come first and title 5 must collapse to one group with
	// its newest episode (nid 3) as the display row.
	r4 := play(4, 7, records.MIDVod, 6, 1, 1)
	r4.CreatedAt = t0.Add(10 * time.Minute)
	r3 := play(3, 7, records.MIDVod, 5, 1, 3)
	r3.CreatedAt = t0.Add(3 * time.Minute)
	r2 := play(2, 7, records.MIDVod, 5, 1, 2)
	r2.CreatedAt = t0.Add(2 * time.Minute)
	r1 := play(1, 7, records.MIDVod, 5, 1, 1)
	r1.CreatedAt = t0.Add(1 * time.Minute)
	for _, r := range []Row{r4, r3, r2, r1} {
		store.Seed(r)
	}

	page, err := svc.ListPlayMerged(ctx(), 7, nil, 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged() err = %v, want nil", err)
	}
	if page.Total != 2 {
		t.Fatalf("Total = %d, want 2 (one row per title)", page.Total)
	}
	if len(page.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2", len(page.Items))
	}
	// Newest title first (title 6, id=4).
	first := page.Items[0]
	if first.Item.ID != 4 || first.Item.Rid != 6 || first.Item.Nid != 1 {
		t.Fatalf("first group latest = (id=%d,rid=%d,nid=%d), want (4,6,1)", first.Item.ID, first.Item.Rid, first.Item.Nid)
	}
	if first.EpisodeWatched != 1 {
		t.Fatalf("first EpisodeWatched = %d, want 1", first.EpisodeWatched)
	}
	if !reflect.DeepEqual(first.GroupIDs, []int64{4}) {
		t.Fatalf("first GroupIDs = %v, want [4]", first.GroupIDs)
	}
	second := page.Items[1]
	if second.Item.ID != 3 || second.Item.Rid != 5 || second.Item.Nid != 3 {
		t.Fatalf("second group latest = (id=%d,rid=%d,nid=%d), want (3,5,3)", second.Item.ID, second.Item.Rid, second.Item.Nid)
	}
	if second.EpisodeWatched != 3 {
		t.Fatalf("second EpisodeWatched = %d, want 3", second.EpisodeWatched)
	}
	if !reflect.DeepEqual(second.GroupIDs, []int64{3, 2, 1}) {
		t.Fatalf("second GroupIDs = %v, want [3 2 1]", second.GroupIDs)
	}
}

func TestPlayMergedMidFilter(t *testing.T) {
	store, svc := newSvc()
	store.Seed(play(1, 7, records.MIDVod, 101, 1, 1))
	store.Seed(play(2, 7, records.MIDArt, 102, 0, 2))

	page, err := svc.ListPlayMerged(ctx(), 7, ptr8(records.MIDVod), 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged(mid=1) err = %v, want nil", err)
	}
	if page.Total != 1 || page.Items[0].Item.Rid != 101 {
		t.Fatalf("mid filter = %+v, want only vod title 101", page)
	}

	// mid=0 is treated as "no filter" (v11 `mid !== null && mid > 0`).
	page, err = svc.ListPlayMerged(ctx(), 7, ptr8(0), 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged(mid=0) err = %v, want nil", err)
	}
	if page.Total != 2 {
		t.Fatalf("mid=0 Total = %d, want 2 (no filter)", page.Total)
	}
}

func TestPlayMergedEmptyUserID(t *testing.T) {
	_, svc := newSvc()
	if _, err := svc.ListPlayMerged(ctx(), 0, nil, 1, 20); !errors.Is(err, ErrEmptyUserID) {
		t.Fatalf("ListPlayMerged(user_id=0) err = %v, want ErrEmptyUserID", err)
	}
}

// --- ReadChapters ---

func TestReadChaptersChaptersAndLast(t *testing.T) {
	store, svc := newSvc()
	// Art: pages 1,3 read; page 3 read most recently (highest touch among
	// nid>0 rows). Page 1 is read twice (dup nid); nid=0 excluded.
	p1 := play(1, 7, records.MIDArt, 50, 0, 1)
	p1.Touch = 100
	p3 := play(2, 7, records.MIDArt, 50, 0, 3)
	p3.Touch = 300
	dup := play(3, 7, records.MIDArt, 50, 0, 1) // dup nid, ignored in read_chapters
	dup.Touch = 200
	zero := play(4, 7, records.MIDArt, 50, 0, 0)
	zero.Touch = 999 // nid=0 row must be excluded regardless of touch
	for _, r := range []Row{p1, p3, dup, zero} {
		store.Seed(r)
	}

	got, err := svc.ReadChapters(ctx(), ReadChaptersQuery{UserID: 7, Mid: records.MIDArt, Rid: 50, Sid: 0})
	if err != nil {
		t.Fatalf("ReadChapters() err = %v, want nil", err)
	}
	if got.Mid != records.MIDArt || got.Rid != 50 || got.Sid != 0 {
		t.Fatalf("ReadChapters echo = %+v, want mid=2 rid=50 sid=0", got)
	}
	if !reflect.DeepEqual(got.ReadChapters, []uint16{1, 3}) {
		t.Fatalf("ReadChapters = %v, want [1 3] asc", got.ReadChapters)
	}
	if got.ReadCount != 2 {
		t.Fatalf("ReadCount = %d, want 2", got.ReadCount)
	}
	// Highest touch among nid>0 rows is p3 (touch=300), i.e. page 3.
	if got.LastChapter != 3 {
		t.Fatalf("LastChapter = %d, want 3", got.LastChapter)
	}
	if got.LastReadAt == nil || !got.LastReadAt.Equal(t0) {
		t.Fatalf("LastReadAt = %v, want t0", got.LastReadAt)
	}
}

func TestReadChaptersLastOrderTouchDesc(t *testing.T) {
	store, svc := newSvc()
	// Older created_at but higher touch wins for last_chapter (v11 order: touch
	// desc first).
	a := play(1, 7, records.MIDArt, 60, 0, 2)
	a.CreatedAt = t0.Add(10 * time.Minute)
	a.Touch = 100
	b := play(2, 7, records.MIDArt, 60, 0, 9)
	b.CreatedAt = t0
	b.Touch = 200
	store.Seed(a)
	store.Seed(b)

	got, err := svc.ReadChapters(ctx(), ReadChaptersQuery{UserID: 7, Mid: records.MIDArt, Rid: 60, Sid: 0})
	if err != nil {
		t.Fatalf("ReadChapters() err = %v", err)
	}
	if got.LastChapter != 9 {
		t.Fatalf("LastChapter = %d, want 9 (touch desc wins over created_at)", got.LastChapter)
	}
}

func TestReadChaptersArtSidFoldsToZero(t *testing.T) {
	store, svc := newSvc()
	// Art rows are always stored with sid=0; a client-sent sid=1 must fold to 0.
	store.Seed(play(1, 7, records.MIDArt, 70, 0, 5))

	got, err := svc.ReadChapters(ctx(), ReadChaptersQuery{UserID: 7, Mid: records.MIDArt, Rid: 70, Sid: 1})
	if err != nil {
		t.Fatalf("ReadChapters(sid=1) err = %v, want nil", err)
	}
	if got.Sid != 0 {
		t.Fatalf("ReadChapters.Sid = %d, want 0 (art sid folded)", got.Sid)
	}
	if !reflect.DeepEqual(got.ReadChapters, []uint16{5}) {
		t.Fatalf("ReadChapters = %v, want [5]", got.ReadChapters)
	}
}

func TestReadChaptersMangaKeepsSid(t *testing.T) {
	store, svc := newSvc()
	store.Seed(play(1, 7, records.MIDManga, 80, 2, 7))

	got, err := svc.ReadChapters(ctx(), ReadChaptersQuery{UserID: 7, Mid: records.MIDManga, Rid: 80, Sid: 2})
	if err != nil {
		t.Fatalf("ReadChapters(manga) err = %v, want nil", err)
	}
	if got.Sid != 2 || got.LastChapter != 7 {
		t.Fatalf("ReadChapters(manga) = sid=%d last=%d, want sid=2 last=7", got.Sid, got.LastChapter)
	}
}

func TestReadChaptersEmptyResult(t *testing.T) {
	_, svc := newSvc()
	got, err := svc.ReadChapters(ctx(), ReadChaptersQuery{UserID: 7, Mid: records.MIDArt, Rid: 99, Sid: 0})
	if err != nil {
		t.Fatalf("ReadChapters(empty) err = %v, want nil", err)
	}
	if len(got.ReadChapters) != 0 || got.ReadCount != 0 || got.LastChapter != 0 || got.LastReadAt != nil {
		t.Fatalf("ReadChapters(empty) = %+v, want zero result", got)
	}
}

func TestReadChaptersInvalidTarget(t *testing.T) {
	_, svc := newSvc()
	cases := []ReadChaptersQuery{
		{UserID: 7, Mid: records.MIDVod, Rid: 1, Sid: 0}, // vod not a read-chapter mid
		{UserID: 7, Mid: records.MIDTopic, Rid: 1, Sid: 0},
		{UserID: 7, Mid: records.MIDArt, Rid: 0, Sid: 0},   // rid < 1
		{UserID: 7, Mid: records.MIDManga, Rid: 1, Sid: 0}, // manga sid < 1
	}
	for i, q := range cases {
		_, err := svc.ReadChapters(ctx(), q)
		if !errors.Is(err, ErrInvalidReadTarget) {
			t.Fatalf("case %d ReadChapters(%+v) err = %v, want ErrInvalidReadTarget", i, q, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("case %d Code = %q, want %q", i, Code(err), CodeValidationFailed)
		}
	}
}

// --- Store failure propagation (fault injection) ---

func TestStoreFailurePropagates(t *testing.T) {
	sentinel := errors.New("db down")
	store, svc := newSvc()
	store.Seed(row(1, 7, records.MIDVod, records.TypeCollect, 101, 0, 0))

	store.FailList(sentinel)
	if _, err := svc.List(ctx(), ListQuery{UserID: 7}); !errors.Is(err, sentinel) {
		t.Fatalf("List() err = %v, want sentinel", err)
	}
	store.FailList(nil)

	store.FailPlayRows(sentinel)
	if _, err := svc.ListPlayMerged(ctx(), 7, nil, 1, 20); !errors.Is(err, sentinel) {
		t.Fatalf("ListPlayMerged() err = %v, want sentinel", err)
	}
	store.FailPlayRows(nil)

	store.FailReadChapters(sentinel)
	if _, err := svc.ReadChapters(ctx(), ReadChaptersQuery{UserID: 7, Mid: records.MIDArt, Rid: 101, Sid: 0}); !errors.Is(err, sentinel) {
		t.Fatalf("ReadChapters() err = %v, want sentinel", err)
	}
	store.FailReadChapters(nil)

	store.FailDelete(sentinel)
	if err := svc.Delete(ctx(), 7, 1); !errors.Is(err, sentinel) {
		t.Fatalf("Delete() err = %v, want sentinel", err)
	}
	store.FailDelete(nil)

	store.FailClear(sentinel)
	if err := svc.Clear(ctx(), ClearQuery{UserID: 7, Type: records.TypeCollect}); !errors.Is(err, sentinel) {
		t.Fatalf("Clear() err = %v, want sentinel", err)
	}
	// A store failure must not be mapped to a recordread sentinel code.
	if Code(sentinel) != "" {
		t.Fatalf("Code(store error) = %q, want \"\"", Code(sentinel))
	}
}

// --- nil store ---

func TestNilStoreFailsClosed(t *testing.T) {
	svc := New(nil)
	if _, err := svc.List(ctx(), ListQuery{UserID: 7}); !errors.Is(err, errNotConfigured) {
		t.Fatalf("nil store List() err = %v, want errNotConfigured", err)
	}
	if _, err := svc.ListPlayMerged(ctx(), 7, nil, 1, 20); !errors.Is(err, errNotConfigured) {
		t.Fatalf("nil store ListPlayMerged() err = %v, want errNotConfigured", err)
	}
	if _, err := svc.ReadChapters(ctx(), ReadChaptersQuery{UserID: 7, Mid: records.MIDArt, Rid: 1}); !errors.Is(err, errNotConfigured) {
		t.Fatalf("nil store ReadChapters() err = %v, want errNotConfigured", err)
	}
	if err := svc.Delete(ctx(), 7, 1); !errors.Is(err, errNotConfigured) {
		t.Fatalf("nil store Delete() err = %v, want errNotConfigured", err)
	}
	if err := svc.Clear(ctx(), ClearQuery{UserID: 7, Type: records.TypeCollect}); !errors.Is(err, errNotConfigured) {
		t.Fatalf("nil store Clear() err = %v, want errNotConfigured", err)
	}
}

// --- Code mapping ---

func TestCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrEmptyUserID, CodeValidationFailed},
		{ErrInvalidType, CodeValidationFailed},
		{ErrInvalidReadTarget, CodeValidationFailed},
		{records.ErrRID, records.CodeValidationFailed},
		{records.ErrPageNotFound, records.CodeNotFound},
		{errors.New("other"), ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
