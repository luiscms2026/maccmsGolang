package shortdrama

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type fakeConfig struct {
	tid int64
	err error
}

func (f *fakeConfig) ShortDramaTypeID(context.Context) (int64, error) { return f.tid, f.err }

func fixedNow(t time.Time) func() time.Time { return func() time.Time { return t } }

func TestNormalizeIDs(t *testing.T) {
	got := normalizeIDs([]int64{3, 0, -1, 3, 1, 2, 1})
	want := []int64{3, 1, 2}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeIDs = %v, want %v", got, want)
	}
}

func TestClampLimit(t *testing.T) {
	cases := []struct {
		in, want int
	}{
		{0, MinLimit}, {-5, MinLimit}, {1, 1}, {12, 12}, {50, 50}, {999, MaxLimit},
	}
	for _, c := range cases {
		if got := clampLimit(c.in); got != c.want {
			t.Errorf("clampLimit(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestCursorRoundTrip(t *testing.T) {
	c := Cursor{Hits: 42, ID: 7}
	s := encodeCursor(c)
	if s == "" {
		t.Fatal("encodeCursor returned empty")
	}
	got, ok := decodeCursor(s)
	if !ok || got != c {
		t.Fatalf("decodeCursor(encodeCursor(%+v)) = %+v (ok=%v)", c, got, ok)
	}
}

func TestDecodeCursorGarbage(t *testing.T) {
	for _, s := range []string{"", "!!!", "not-base64", "eyJo", "e30="} {
		if _, ok := decodeCursor(s); ok {
			t.Errorf("decodeCursor(%q) = ok, want false", s)
		}
	}
}

func TestFeedEmptyWhenTypeIDUnset(t *testing.T) {
	svc := New(NewMemoryStore(), &fakeConfig{tid: 0})
	svc.now = fixedNow(time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC))

	feed, err := svc.Feed(context.Background(), 12, "", 0, "")
	if err != nil {
		t.Fatalf("Feed = error %v", err)
	}
	if len(feed.Items) != 0 {
		t.Fatalf("items = %v, want empty", feed.Items)
	}
	if feed.NextCursor != nil {
		t.Fatalf("next_cursor = %v, want nil", *feed.NextCursor)
	}
	if feed.Source != "type_id:0" {
		t.Fatalf("source = %q, want %q", feed.Source, "type_id:0")
	}
}

func TestFeedEmptyDBEmptyList(t *testing.T) {
	svc := New(NewMemoryStore(), &fakeConfig{tid: 1})
	feed, err := svc.Feed(context.Background(), 12, "", 0, "")
	if err != nil {
		t.Fatalf("Feed = error %v", err)
	}
	if len(feed.Items) != 0 {
		t.Fatalf("items = %v, want empty (空库空列表)", feed.Items)
	}
	if feed.NextCursor != nil {
		t.Fatalf("next_cursor = %v, want nil", *feed.NextCursor)
	}
}

func TestFeedExcludesDelisted(t *testing.T) {
	store := NewMemoryStore()
	store.SeedVod(1, "已上架", 100, true)
	store.SeedVod(2, "已下架", 200, false) // delisted: must not be returned
	store.SeedVod(3, "已上架二", 50, true)
	svc := New(store, &fakeConfig{tid: 1})

	feed, err := svc.Feed(context.Background(), 12, "", 0, "")
	if err != nil {
		t.Fatalf("Feed = error %v", err)
	}
	var ids []int64
	for _, it := range feed.Items {
		ids = append(ids, it.VodID)
	}
	want := []int64{1, 3}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("returned ids = %v, want %v (下架短剧不返回)", ids, want)
	}
}

func TestFeedCursorPaginationNoDupNoGap(t *testing.T) {
	store := NewMemoryStore()
	// Distinct hits so the stable order is hits DESC, id DESC.
	for id, hits := range map[int64]int64{1: 100, 2: 90, 3: 80, 4: 70, 5: 60} {
		store.SeedVod(id, "vod", hits, true)
	}
	svc := New(store, &fakeConfig{tid: 1})

	var seen []int64
	cursor := ""
	for page := 0; page < 10; page++ {
		feed, err := svc.Feed(context.Background(), 2, cursor, 0, "")
		if err != nil {
			t.Fatalf("Feed page %d = error %v", page, err)
		}
		for _, it := range feed.Items {
			seen = append(seen, it.VodID)
		}
		if feed.NextCursor == nil {
			break
		}
		cursor = *feed.NextCursor
		if page == 9 {
			t.Fatal("pagination did not terminate")
		}
	}

	want := []int64{1, 2, 3, 4, 5} // hits desc
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("paged ids = %v, want %v (no dup/gap)", seen, want)
	}
}

func TestFeedEnrichesLikeCountAndViewerVote(t *testing.T) {
	store := NewMemoryStore()
	store.SeedVod(1, "短剧A", 100, true)
	store.SetLikeCount(1, 5)
	store.SetViewerVote("u:9", 1, VoteUp)
	svc := New(store, &fakeConfig{tid: 1})

	feed, err := svc.Feed(context.Background(), 12, "", 9, "u:9")
	if err != nil {
		t.Fatalf("Feed = error %v", err)
	}
	if len(feed.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(feed.Items))
	}
	it := feed.Items[0]
	if it.LikeCount != 5 {
		t.Fatalf("like_count = %d, want 5", it.LikeCount)
	}
	if it.ViewerVote == nil || *it.ViewerVote != VoteUp {
		t.Fatalf("viewer_vote = %v, want up", it.ViewerVote)
	}
	if it.Heat != 100 {
		t.Fatalf("heat = %d, want 100", it.Heat)
	}
}

func TestFeedCardShape(t *testing.T) {
	store := NewMemoryStore()
	store.SeedVod(7, "短剧标题", 42, true)
	svc := New(store, &fakeConfig{tid: 3})

	feed, err := svc.Feed(context.Background(), 12, "", 0, "")
	if err != nil {
		t.Fatalf("Feed = error %v", err)
	}
	it := feed.Items[0]
	want := Card{
		ID:           "7",
		VodID:        7,
		Title:        "短剧标题",
		Name:         "短剧标题",
		PosterURL:    "",
		Pic:          "",
		Ep:           "正片",
		Heat:         42,
		CommentCount: 0,
		Href:         "/short-drama/7",
		PlayHref:     "/play/7/1/1.html",
		LikeCount:    0,
		ViewerVote:   nil,
	}
	if !reflect.DeepEqual(it, want) {
		t.Fatalf("card = %+v, want %+v", it, want)
	}
	if feed.Source != "type_id:3" {
		t.Fatalf("source = %q, want %q", feed.Source, "type_id:3")
	}
}

func TestLikeStatesBatchDedupAndDefaults(t *testing.T) {
	store := NewMemoryStore()
	store.SetLikeCount(1, 5)
	store.SetLikeCount(2, 0) // explicitly zero
	svc := New(store, &fakeConfig{tid: 1})

	// ids: duplicate 1, negative, zero, 2, 3 (no count)
	states := svc.LikeStates(context.Background(), []int64{1, -1, 0, 1, 2, 3}, 0, "")

	if len(states.Counts) != 3 {
		t.Fatalf("counts keys = %v, want exactly {1,2,3} (去重)", states.Counts)
	}
	if states.Counts[1] != 5 {
		t.Fatalf("counts[1] = %d, want 5", states.Counts[1])
	}
	if states.Counts[2] != 0 {
		t.Fatalf("counts[2] = %d, want 0", states.Counts[2])
	}
	if states.Counts[3] != 0 {
		t.Fatalf("counts[3] = %d, want 0 (missing default)", states.Counts[3])
	}
	if len(states.ViewerVotes) != 3 {
		t.Fatalf("viewer_votes keys = %v, want exactly {1,2,3}", states.ViewerVotes)
	}
	for _, id := range []int64{1, 2, 3} {
		if v, ok := states.ViewerVotes[id]; !ok || v != nil {
			t.Fatalf("viewer_votes[%d] = %v, want null (游客 like 态为空)", id, v)
		}
	}
}

func TestLikeStatesMemberVote(t *testing.T) {
	store := NewMemoryStore()
	store.SetViewerVote("u:9", 1, VoteUp)
	store.SetViewerVote("u:9", 2, VoteDown)
	svc := New(store, &fakeConfig{tid: 1})

	states := svc.LikeStates(context.Background(), []int64{1, 2, 3}, 9, "u:9")

	if v := states.ViewerVotes[1]; v == nil || *v != VoteUp {
		t.Fatalf("viewer_votes[1] = %v, want up", v)
	}
	if v := states.ViewerVotes[2]; v == nil || *v != VoteDown {
		t.Fatalf("viewer_votes[2] = %v, want down", v)
	}
	if v := states.ViewerVotes[3]; v != nil {
		t.Fatalf("viewer_votes[3] = %v, want null (never voted)", v)
	}
}

func TestLikeStatesGuestWithIdentity(t *testing.T) {
	// A guest with a recorded ip-bucket vote still gets that direction (v11
	// viewerDiggDirections guest path); the minimal store models it by identity.
	store := NewMemoryStore()
	store.SetViewerVote("ip:10.0.0.1", 1, VoteUp)
	svc := New(store, &fakeConfig{tid: 1})

	states := svc.LikeStates(context.Background(), []int64{1}, 0, "ip:10.0.0.1")
	if v := states.ViewerVotes[1]; v == nil || *v != VoteUp {
		t.Fatalf("viewer_votes[1] = %v, want up", v)
	}
}

func TestLikeStatesStoreFailureDegrades(t *testing.T) {
	store := NewMemoryStore()
	store.SetLikeCount(1, 5)
	store.SetLikeErr(errors.New("boom"))
	store.SetVoteErr(errors.New("boom"))
	svc := New(store, &fakeConfig{tid: 1})

	states := svc.LikeStates(context.Background(), []int64{1}, 0, "")
	if states.Counts[1] != 0 {
		t.Fatalf("counts[1] = %d, want 0 (回显失败仍返回计数)", states.Counts[1])
	}
	if states.ViewerVotes[1] != nil {
		t.Fatalf("viewer_votes[1] = %v, want null", states.ViewerVotes[1])
	}
}

func TestFeedStoreFailurePropagates(t *testing.T) {
	store := NewMemoryStore()
	store.SetFeedErr(errors.New("db down"))
	svc := New(store, &fakeConfig{tid: 1})

	if _, err := svc.Feed(context.Background(), 12, "", 0, ""); err == nil {
		t.Fatal("Feed = nil error, want the store error to propagate")
	}
}

func TestFeedConfigFailurePropagates(t *testing.T) {
	svc := New(NewMemoryStore(), &fakeConfig{err: errors.New("cfg down")})
	if _, err := svc.Feed(context.Background(), 12, "", 0, ""); err == nil {
		t.Fatal("Feed = nil error, want the config error to propagate")
	}
}

func TestFeedLimitClamp(t *testing.T) {
	store := NewMemoryStore()
	for id, hits := range map[int64]int64{1: 100, 2: 90, 3: 80} {
		store.SeedVod(id, "vod", hits, true)
	}
	svc := New(store, &fakeConfig{tid: 1})

	// limit 0 -> clamped to 1.
	feed, err := svc.Feed(context.Background(), 0, "", 0, "")
	if err != nil {
		t.Fatalf("Feed = error %v", err)
	}
	if len(feed.Items) != 1 {
		t.Fatalf("limit=0 -> items = %d, want 1", len(feed.Items))
	}
	// limit 999 -> clamped to 50, but only 3 exist so no next cursor.
	feed, err = svc.Feed(context.Background(), 999, "", 0, "")
	if err != nil {
		t.Fatalf("Feed = error %v", err)
	}
	if len(feed.Items) != 3 {
		t.Fatalf("limit=999 -> items = %d, want 3", len(feed.Items))
	}
}
