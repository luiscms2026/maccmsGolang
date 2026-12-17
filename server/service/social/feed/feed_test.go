package feed

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"
)

// memoryRepo is the synthetic in-memory Repository double used by the service
// logic tests. It models the `dynamic` table plus the five source tables with
// plain maps, so the seven-type write and the read-time visibility re-check can
// be exercised without a database.
type memoryRepo struct {
	mu     sync.Mutex
	nextID int64
	rows   []Row

	favs     map[[3]int64]bool // key (user_id, mid, rid)
	comments map[int64]int8    // id → status
	follows  map[[2]int64]bool // key (user_id, follow_uid), true = status 1
	danmaku  map[int64]int8
	chats    map[int64]int8
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{
		favs:     map[[3]int64]bool{},
		comments: map[int64]int8{},
		follows:  map[[2]int64]bool{},
		danmaku:  map[int64]int8{},
		chats:    map[int64]int8{},
	}
}

func (m *memoryRepo) InsertDynamic(_ context.Context, r Row) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	r.ID = m.nextID
	m.rows = append(m.rows, r)
	return r.ID, nil
}

func (m *memoryRepo) ListTimeline(_ context.Context, userIDs []int64, cursor *int64, limit int) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	want := make(map[int64]bool, len(userIDs))
	for _, id := range userIDs {
		want[id] = true
	}

	var out []Row
	for _, r := range m.rows {
		if !want[r.UserID] {
			continue
		}
		if cursor != nil && r.ID >= *cursor {
			continue
		}
		out = append(out, r)
	}

	// id descending, matching the real store's ORDER BY id DESC.
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memoryRepo) FollowingIDs(_ context.Context, userID int64) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []int64
	for k, active := range m.follows {
		if k[0] == userID && active {
			ids = append(ids, k[1])
		}
	}
	return ids, nil
}

func (m *memoryRepo) FavActive(_ context.Context, userID, mid, rid int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.favs[[3]int64{userID, mid, rid}], nil
}

func (m *memoryRepo) CommentVisible(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.comments[id] == statusNormal, nil
}

func (m *memoryRepo) FollowActive(_ context.Context, userID, followUID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.follows[[2]int64{userID, followUID}], nil
}

func (m *memoryRepo) DanmakuVisible(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.danmaku[id] == statusNormal, nil
}

func (m *memoryRepo) ChatVisible(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.chats[id] == statusNormal, nil
}

func newService(t *testing.T, at time.Time) (*FeedService, *DynamicService, *memoryRepo) {
	t.Helper()
	repo := newMemoryRepo()
	dyn := NewDynamic(repo)
	dyn.now = func() time.Time { return at }
	return NewFeed(repo, dyn), dyn, repo
}

// collectPages walks a timeline from the first page to the end using
// NextCursor, returning the concatenated item ids and the sequence of cursors
// used, so tests can assert "no duplicates, no gaps" mechanically.
func collectPages(t *testing.T, next func(cursor *int64) (*Page, error)) []int64 {
	t.Helper()
	var ids []int64
	var cursor *int64
	guards := 0
	for {
		guards++
		if guards > 1000 {
			t.Fatalf("pagination did not terminate")
		}
		page, err := next(cursor)
		if err != nil {
			t.Fatalf("page error: %v", err)
		}
		for _, it := range page.Items {
			ids = append(ids, it.ID)
		}
		if page.NextCursor == nil {
			return ids
		}
		cursor = page.NextCursor
	}
}

func TestRecordSevenTypesWriteOnly(t *testing.T) {
	_, dyn, repo := newService(t, time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))

	inputs := []struct {
		typ   Type
		extra map[string]any
	}{
		{TypeFav, nil},
		{TypeComment, map[string]any{"source_id": int64(1)}},
		{TypeReply, map[string]any{"source_id": int64(2)}},
		{TypeFollow, nil},
		{TypeShare, nil},
		{TypeDanmaku, map[string]any{"source_id": int64(3)}},
		{TypeChat, map[string]any{"source_id": int64(4)}},
	}
	for i, in := range inputs {
		id, err := dyn.Record(context.Background(), 7, in.typ, 1, 100, 0, "hello", in.extra)
		if err != nil {
			t.Fatalf("Record[%d] type=%s: %v", i, in.typ, err)
		}
		if id != int64(i+1) {
			t.Fatalf("Record[%d] id = %d, want %d", i, id, i+1)
		}
	}

	if len(repo.rows) != 7 {
		t.Fatalf("row count = %d, want 7 (write-only: no delete/update)", len(repo.rows))
	}
	for i, r := range repo.rows {
		if r.Type != inputs[i].typ {
			t.Fatalf("rows[%d].Type = %s, want %s", i, r.Type, inputs[i].typ)
		}
		if r.UserID != 7 {
			t.Fatalf("rows[%d].UserID = %d, want 7", i, r.UserID)
		}
	}
}

func TestRecordRejectsUnknownType(t *testing.T) {
	_, dyn, repo := newService(t, time.Now())

	if _, err := dyn.Record(context.Background(), 7, "like", 1, 100, 0, "", nil); err != ErrInvalidType {
		t.Fatalf("Record(unknown type) err = %v, want ErrInvalidType", err)
	}
	if len(repo.rows) != 0 {
		t.Fatalf("row count = %d, want 0 (unknown type must not write)", len(repo.rows))
	}
}

func TestMyTimelineCursorNoDupNoGap(t *testing.T) {
	svc, dyn, _ := newService(t, time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))

	// 10 visible shares authored by user 1 (share is always visible, so the
	// pagination math is exercised with every row surviving the filter).
	for i := 0; i < 10; i++ {
		if _, err := dyn.Record(context.Background(), 1, TypeShare, 1, int64(i), 0, "s", nil); err != nil {
			t.Fatalf("seed share %d: %v", i, err)
		}
	}

	limit := 4
	ids := collectPages(t, func(cursor *int64) (*Page, error) {
		return svc.MyTimeline(context.Background(), 1, cursor, &limit)
	})

	if len(ids) != 10 {
		t.Fatalf("collected %d ids, want 10", len(ids))
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Fatalf("duplicate id %d across pages", id)
		}
		seen[id] = true
	}
	// ids must be exactly 1..10, and descending within each page but the
	// concatenation must be strictly decreasing (no gap, no dup).
	for i := 1; i < len(ids); i++ {
		if ids[i] >= ids[i-1] {
			t.Fatalf("ids[%d]=%d >= ids[%d]=%d (cursor must be strictly decreasing)", i, ids[i], i-1, ids[i-1])
		}
	}
	if ids[0] != 10 || ids[len(ids)-1] != 1 {
		t.Fatalf("first=%d last=%d, want 10 and 1", ids[0], ids[len(ids)-1])
	}
}

func TestMyTimelineBlockedSourceHiddenOnOldCursor(t *testing.T) {
	svc, dyn, repo := newService(t, time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))

	// One visible comment dynamic, then two shares after it.
	commentID, err := dyn.Record(context.Background(), 1, TypeComment, 1, 100, 0, "c", map[string]any{"source_id": int64(9)})
	if err != nil {
		t.Fatalf("record comment: %v", err)
	}
	repo.comments[9] = statusNormal
	if _, err := dyn.Record(context.Background(), 1, TypeShare, 1, 0, 0, "s", nil); err != nil {
		t.Fatalf("seed share: %v", err)
	}

	limit := 2
	first, err := svc.MyTimeline(context.Background(), 1, nil, &limit)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first.Items) != 2 || first.Items[1].ID != commentID {
		t.Fatalf("first page items = %+v, want the comment (%d) as the older row", first.Items, commentID)
	}

	// Block the comment (status=0). The SAME cursor page (first page) must no
	// longer return it — the read-time re-check applies to already-fetched
	// cursor positions, not just fresh reads.
	repo.comments[9] = 0
	refetched, err := svc.MyTimeline(context.Background(), 1, nil, &limit)
	if err != nil {
		t.Fatalf("refetch after block: %v", err)
	}
	for _, it := range refetched.Items {
		if it.ID == commentID {
			t.Fatalf("blocked comment %d still returned on the old cursor page", commentID)
		}
	}

	// Un-block: the already-existing dynamic row reappears with no write.
	repo.comments[9] = statusNormal
	again, err := svc.MyTimeline(context.Background(), 1, nil, &limit)
	if err != nil {
		t.Fatalf("refetch after unblock: %v", err)
	}
	found := false
	for _, it := range again.Items {
		if it.ID == commentID {
			found = true
		}
	}
	if !found {
		t.Fatalf("un-blocked comment %d did not reappear (no compensation write needed)", commentID)
	}
}

func TestFollowingTimelineOnlyCurrentFollows(t *testing.T) {
	svc, dyn, repo := newService(t, time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))

	// A follows B and C.
	repo.follows[[2]int64{1, 2}] = true
	repo.follows[[2]int64{1, 3}] = true

	// B, C and (unfollowed) D each post a share.
	if _, err := dyn.Record(context.Background(), 2, TypeShare, 1, 1, 0, "b", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Record(context.Background(), 3, TypeShare, 1, 1, 0, "c", nil); err != nil {
		t.Fatal(err)
	}
	dID, err := dyn.Record(context.Background(), 4, TypeShare, 1, 1, 0, "d", nil)
	if err != nil {
		t.Fatal(err)
	}

	ids := collectPages(t, func(cursor *int64) (*Page, error) {
		return svc.FollowingTimeline(context.Background(), 1, cursor, nil)
	})
	if len(ids) != 2 {
		t.Fatalf("FollowingTimeline collected %d ids, want 2 (B and C only)", len(ids))
	}
	for _, id := range ids {
		if id == dID {
			t.Fatalf("unfollowed D's dynamic %d leaked into the timeline", dID)
		}
	}

	// Unfollow B: B's historical dynamic disappears immediately (no cleanup
	// write — the candidate set is the real-time user_follow.status=1 rows).
	repo.follows[[2]int64{1, 2}] = false
	ids = collectPages(t, func(cursor *int64) (*Page, error) {
		return svc.FollowingTimeline(context.Background(), 1, cursor, nil)
	})
	if len(ids) != 1 {
		t.Fatalf("after unfollow collected %d ids, want 1 (C only)", len(ids))
	}
	if ids[0] != 2 { // C's dynamic is id 2
		t.Fatalf("after unfollow the surviving id = %d, want C's dynamic (2)", ids[0])
	}
}

func TestCursorDoesNotSkipInvisiblePage(t *testing.T) {
	svc, dyn, repo := newService(t, time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))

	// Five rows for user 1, id order 1..5. The middle two (ids 2,3) are
	// comments that get blocked — a full page of them is invisible — while 1,4,5
	// are always-visible shares. next_cursor is the RAW last row id, so an
	// all-invisible page still yields a non-nil cursor and the rows beneath it
	// are never skipped.
	for i := int64(1); i <= 5; i++ {
		if i == 2 || i == 3 {
			if _, err := dyn.Record(context.Background(), 1, TypeComment, 1, 100, 0, "c", map[string]any{"source_id": i}); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := dyn.Record(context.Background(), 1, TypeShare, 1, i, 0, "s", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Block both comments.
	repo.comments[2] = 0
	repo.comments[3] = 0

	limit := 2
	ids := collectPages(t, func(cursor *int64) (*Page, error) {
		return svc.MyTimeline(context.Background(), 1, cursor, &limit)
	})

	// Visible rows are ids 5, 4, 1 in descending order; the invisible page
	// (ids 3,2) must not terminate the stream early.
	want := []int64{5, 4, 1}
	if len(ids) != len(want) {
		t.Fatalf("collected %v, want %v (all-invisible page must not skip rows)", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("collected %v, want %v", ids, want)
		}
	}
}

func TestFollowingTimelineEmptyFollowSet(t *testing.T) {
	svc, _, _ := newService(t, time.Now())

	page, err := svc.FollowingTimeline(context.Background(), 99, nil, nil)
	if err != nil {
		t.Fatalf("FollowingTimeline(no follows): %v", err)
	}
	if len(page.Items) != 0 || page.NextCursor != nil {
		t.Fatalf("empty-follow page = %+v, want empty items and nil next_cursor", page)
	}
}

func TestIsVisibleTypeRules(t *testing.T) {
	_, dyn, repo := newService(t, time.Now())
	ctx := context.Background()

	// fav: only user_record type=2 makes it visible.
	repo.favs[[3]int64{1, 1, 10}] = true
	vis, err := dyn.IsVisible(ctx, Row{Type: TypeFav, UserID: 1, MID: 1, RID: 10})
	if err != nil || !vis {
		t.Fatalf("fav with user_record type=2 = %v,%v want true", vis, err)
	}
	vis, err = dyn.IsVisible(ctx, Row{Type: TypeFav, UserID: 1, MID: 1, RID: 11})
	if err != nil || vis {
		t.Fatalf("fav without user_record = %v,%v want false", vis, err)
	}

	// comment/reply/danmaku/chat: missing source_id is invisible (v11 isset gate).
	for _, typ := range []Type{TypeComment, TypeReply, TypeDanmaku, TypeChat} {
		vis, err = dyn.IsVisible(ctx, Row{Type: typ})
		if err != nil || vis {
			t.Fatalf("%s without source_id = %v,%v want false", typ, vis, err)
		}
	}

	// share is always visible.
	vis, err = dyn.IsVisible(ctx, Row{Type: TypeShare})
	if err != nil || !vis {
		t.Fatalf("share = %v,%v want true", vis, err)
	}

	// follow: pid is the followed uid.
	repo.follows[[2]int64{1, 2}] = true
	vis, err = dyn.IsVisible(ctx, Row{Type: TypeFollow, UserID: 1, PID: 2})
	if err != nil || !vis {
		t.Fatalf("active follow = %v,%v want true", vis, err)
	}
	vis, err = dyn.IsVisible(ctx, Row{Type: TypeFollow, UserID: 1, PID: 3})
	if err != nil || vis {
		t.Fatalf("inactive follow = %v,%v want false", vis, err)
	}

	// unknown type fast-fails.
	if _, err := dyn.IsVisible(ctx, Row{Type: "like"}); err != ErrInvalidType {
		t.Fatalf("IsVisible(unknown) err = %v, want ErrInvalidType", err)
	}
}

func TestNormalizeLimit(t *testing.T) {
	cases := []struct {
		name  string
		in    *int
		want  int
		isErr bool
	}{
		{"nil_default", nil, DefaultLimit, false},
		{"one", intp(1), 1, false},
		{"max", intp(MaxLimit), MaxLimit, false},
		{"zero", intp(0), 0, true},
		{"negative", intp(-1), 0, true},
		{"above_max", intp(MaxLimit + 1), 0, true},
	}
	for _, c := range cases {
		got, err := normalizeLimit(c.in)
		if c.isErr {
			if err != ErrValidationFailed {
				t.Fatalf("%s: err = %v, want ErrValidationFailed", c.name, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("%s: got (%d, %v), want (%d, nil)", c.name, got, err, c.want)
		}
	}
}

func TestTimelineLimitRejected(t *testing.T) {
	svc, _, _ := newService(t, time.Now())
	bad := 0
	if _, err := svc.MyTimeline(context.Background(), 1, nil, &bad); Code(err) != CodeValidationFailed {
		t.Fatalf("limit=0 code = %q, want validation_failed", Code(err))
	}
	over := MaxLimit + 1
	if _, err := svc.FollowingTimeline(context.Background(), 1, nil, &over); Code(err) != CodeValidationFailed {
		t.Fatalf("limit=%d code = %q, want validation_failed", over, Code(err))
	}
}

func intp(i int) *int { return &i }
