package publicapi

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestD03 is the public-API acceptance umbrella for the N035 slice
// (reference/domains/03-catalog.md A5). It covers the art endpoints' V entries
// in reference/raw/trace.tsv plus the same read/count/vote/password surface
// across the other five kinds:
//
//   - V16410 GET /api/arts (list), V16604 GET /api/arts/{id} (detail),
//     V16758 GET /api/arts/{id}/pages/{page} (page);
//   - V16836 POST /api/arts/{id}/hit (hit snapshot, invisible -> not_found);
//   - V16877 POST /api/arts/{id}/password (unlock evidence);
//   - V16959 POST /api/arts/{id}/digg, V17008 POST /api/arts/{id}/score
//     (idempotent, no double counting).
//
// The umbrella must actually RUN and PASS; a missing entry would let the
// domain acceptance gate (`go test -run '^TestD03$'`) pass with zero tests.
func TestD03(t *testing.T) {
	t.Run("V16410", testD03List)
	t.Run("V16604", testD03Detail)
	t.Run("V16758", testD03Page)
	t.Run("V16836", testD03Hit)
	t.Run("V16877", testD03Password)
	t.Run("V16959", testD03Digg)
	t.Run("V17008", testD03Score)
	t.Run("all_kinds", testD03AllKinds)
}

func ctx() context.Context { return context.Background() }

func t0() time.Time { return time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC) }

func tm(h int) time.Time { return t0().Add(time.Duration(h) * time.Hour) }

func timePtr(t time.Time) *time.Time { return &t }

// seedArts returns the standard synthetic art set used by most subtests.
func seedArts() *MemoryStore {
	return NewMemoryStore(
		Row{Kind: KindArt, ID: 1, TypeID: 10, Name: "文章A", Status: 1, UpdatedAt: tm(0)},
		Row{Kind: KindArt, ID: 2, TypeID: 10, Name: "未审核", Status: 0, UpdatedAt: tm(5)},
		Row{Kind: KindArt, ID: 3, TypeID: 10, Name: "已回收", Status: 1, RecycledAt: timePtr(tm(0)), UpdatedAt: tm(6)},
		Row{Kind: KindArt, ID: 4, TypeID: 10, Name: "带密码", Status: 1, Pwd: "secret",
			Title: "t1$$$t2", Note: "n1$$$n2", Content: "c1$$$c2", UpdatedAt: tm(1)},
		Row{Kind: KindArt, ID: 5, TypeID: 20, Name: "文章B", Status: 1, UpdatedAt: tm(2)},
		Row{Kind: KindArt, ID: 6, TypeID: 30, TypeID1: 10, Name: "文章C", Status: 1, UpdatedAt: tm(3)},
	)
}

// testD03List covers V16410: only publicly visible rows are listed, ordering
// and pagination hold, and the query/filter validation rejects bad inputs.
func testD03List(t *testing.T) {
	svc := New(seedArts())

	t.Run("visible_only_default_order", func(t *testing.T) {
		got, err := svc.List(ctx(), KindArt, ListFilter{}, ListQuery{Page: 1, PerPage: 100})
		if err != nil {
			t.Fatalf("List err = %v", err)
		}
		if got.Total != 4 {
			t.Fatalf("List total = %d, want 4 (status=0 and recycled rows excluded)", got.Total)
		}
		// updated_at DESC, id DESC -> 6(3h),5(2h),4(1h),1(0h).
		want := []int32{6, 5, 4, 1}
		if len(got.Items) != len(want) {
			t.Fatalf("List items = %d, want %d", len(got.Items), len(want))
		}
		for i, w := range want {
			if got.Items[i].ID != w {
				t.Fatalf("List items[%d].ID = %d, want %d", i, got.Items[i].ID, w)
			}
		}
	})

	t.Run("pagination", func(t *testing.T) {
		got, err := svc.List(ctx(), KindArt, ListFilter{}, ListQuery{Page: 2, PerPage: 2})
		if err != nil {
			t.Fatalf("List err = %v", err)
		}
		if got.Total != 4 || len(got.Items) != 2 {
			t.Fatalf("List page2 = total %d items %d, want 4/2", got.Total, len(got.Items))
		}
		if got.Items[0].ID != 4 || got.Items[1].ID != 1 {
			t.Fatalf("List page2 ids = [%d %d], want [4 1]", got.Items[0].ID, got.Items[1].ID)
		}
	})

	t.Run("type_id_matches_type_id_or_type_id_1", func(t *testing.T) {
		tid := int32(10)
		got, err := svc.List(ctx(), KindArt, ListFilter{TypeID: &tid}, ListQuery{Page: 1, PerPage: 100})
		if err != nil {
			t.Fatalf("List err = %v", err)
		}
		// art 1/4 (type_id=10) and art 6 (type_id_1=10); art 2/3 are invisible.
		if got.Total != 3 {
			t.Fatalf("List type_id=10 total = %d, want 3", got.Total)
		}
		want := map[int32]bool{1: true, 4: true, 6: true}
		for _, it := range got.Items {
			if !want[it.ID] {
				t.Fatalf("List type_id=10 returned unexpected id %d", it.ID)
			}
		}
	})

	t.Run("wd_keyword", func(t *testing.T) {
		wd := "文章C"
		got, err := svc.List(ctx(), KindArt, ListFilter{Wd: &wd}, ListQuery{Page: 1, PerPage: 100})
		if err != nil {
			t.Fatalf("List err = %v", err)
		}
		if got.Total != 1 || got.Items[0].ID != 6 {
			t.Fatalf("List wd=文章C = total %d, want 1 (id 6)", got.Total)
		}
	})

	t.Run("invalid_query_validation_failed", func(t *testing.T) {
		for _, q := range []ListQuery{
			{Page: 0, PerPage: 20},
			{Page: 1, PerPage: 0},
			{Page: 1, PerPage: 101},
			{Page: 1, PerPage: 20, Order: "bogus"},
			{Page: 1, PerPage: 20, Sort: "sideways"},
		} {
			if _, err := svc.List(ctx(), KindArt, ListFilter{}, q); !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("List(%+v) err = %v, want ErrValidationFailed", q, err)
			}
		}
		bad := int32(0)
		if _, err := svc.List(ctx(), KindArt, ListFilter{TypeID: &bad}, ListQuery{Page: 1, PerPage: 20}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("List(type_id=0) err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("unknown_kind_validation_failed", func(t *testing.T) {
		if _, err := svc.List(ctx(), Kind(99), ListFilter{}, ListQuery{Page: 1, PerPage: 20}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("List(kind 99) err = %v, want ErrValidationFailed", err)
		}
	})
}

// testD03Detail covers V16604: visible detail returns the row (with art pages
// and the password-lock flag), invisible/missing -> not_found.
func testD03Detail(t *testing.T) {
	svc := New(seedArts())

	t.Run("visible_detail_with_pages", func(t *testing.T) {
		got, err := svc.Detail(ctx(), KindArt, 4, "ip:1")
		if err != nil {
			t.Fatalf("Detail err = %v", err)
		}
		if got.ID != 4 || got.Name != "带密码" {
			t.Fatalf("Detail = %+v, want id 4 name 带密码", got)
		}
		if !got.PwdSet || !got.Restricted {
			t.Fatalf("Detail pwd flags = %v/%v, want true/true (password set, not yet unlocked)", got.PwdSet, got.Restricted)
		}
		if len(got.Pages) != 2 || got.Pages[0].Title != "t1" || got.Pages[1].Title != "t2" {
			t.Fatalf("Detail pages = %+v, want [t1 t2]", got.Pages)
		}
	})

	t.Run("unlocked_detail_not_restricted", func(t *testing.T) {
		if err := svc.VerifyPassword(ctx(), KindArt, 4, "secret", "ip:1"); err != nil {
			t.Fatalf("VerifyPassword err = %v", err)
		}
		got, err := svc.Detail(ctx(), KindArt, 4, "ip:1")
		if err != nil {
			t.Fatalf("Detail err = %v", err)
		}
		if got.Restricted {
			t.Fatalf("Detail restricted = true after unlock, want false")
		}
	})

	t.Run("status_zero_not_found", func(t *testing.T) {
		if _, err := svc.Detail(ctx(), KindArt, 2, "ip:1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Detail(status=0) err = %v, want ErrNotFound", err)
		}
	})

	t.Run("recycled_not_found", func(t *testing.T) {
		if _, err := svc.Detail(ctx(), KindArt, 3, "ip:1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Detail(recycled) err = %v, want ErrNotFound", err)
		}
	})

	t.Run("missing_not_found", func(t *testing.T) {
		if _, err := svc.Detail(ctx(), KindArt, 999, "ip:1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Detail(999) err = %v, want ErrNotFound", err)
		}
	})
}

// testD03Page covers V16758: the article page returns the body for a visible
// article, blanks content when restricted, and 404s on missing/invisible/
// out-of-range.
func testD03Page(t *testing.T) {
	svc := New(seedArts())

	t.Run("page_body", func(t *testing.T) {
		got, err := svc.ArticlePage(ctx(), 4, 2, "ip:1")
		if err != nil {
			t.Fatalf("ArticlePage err = %v", err)
		}
		if got.Page != 2 || got.PageCount != 2 || got.Title != "t2" {
			t.Fatalf("ArticlePage = %+v, want page 2/2 title t2", got)
		}
		// Password locked and not unlocked -> note/content blanked.
		if !got.Restricted || got.Content != "" || got.Note != "" {
			t.Fatalf("ArticlePage restricted body = %+v, want restricted with empty note/content", got)
		}
	})

	t.Run("unlocked_page_body", func(t *testing.T) {
		if err := svc.VerifyPassword(ctx(), KindArt, 4, "secret", "ip:2"); err != nil {
			t.Fatalf("VerifyPassword err = %v", err)
		}
		got, err := svc.ArticlePage(ctx(), 4, 1, "ip:2")
		if err != nil {
			t.Fatalf("ArticlePage err = %v", err)
		}
		if got.Restricted || got.Content != "c1" || got.Note != "n1" {
			t.Fatalf("ArticlePage = %+v, want unrestricted with content c1 note n1", got)
		}
	})

	t.Run("out_of_range_not_found", func(t *testing.T) {
		if _, err := svc.ArticlePage(ctx(), 4, 3, "ip:1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ArticlePage(page 3) err = %v, want ErrNotFound", err)
		}
	})

	t.Run("invisible_or_missing_not_found", func(t *testing.T) {
		for _, id := range []int32{2, 3, 999} {
			if _, err := svc.ArticlePage(ctx(), id, 1, "ip:1"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("ArticlePage(%d) err = %v, want ErrNotFound", id, err)
			}
		}
	})
}

// testD03Hit covers V16836: a visible row returns the post-increment snapshot;
// invisible/missing -> not_found.
func testD03Hit(t *testing.T) {
	svc := New(NewMemoryStore(
		Row{Kind: KindArt, ID: 1, TypeID: 10, Name: "可见", Status: 1,
			Hits: 5, HitsDay: 1, HitsWeek: 2, HitsMonth: 3, UpdatedAt: tm(0)},
		Row{Kind: KindArt, ID: 2, TypeID: 10, Name: "未审核", Status: 0, UpdatedAt: tm(1)},
		Row{Kind: KindArt, ID: 3, TypeID: 10, Name: "已回收", Status: 1, RecycledAt: timePtr(tm(1)), UpdatedAt: tm(2)},
	))

	t.Run("visible_success_snapshot", func(t *testing.T) {
		snap, err := svc.Hit(ctx(), KindArt, 1)
		if err != nil {
			t.Fatalf("Hit err = %v", err)
		}
		want := HitSnapshot{Hits: 6, HitsDay: 2, HitsWeek: 3, HitsMonth: 4}
		if *snap != want {
			t.Fatalf("Hit snapshot = %+v, want %+v", *snap, want)
		}
	})

	t.Run("status_zero_not_found", func(t *testing.T) {
		if _, err := svc.Hit(ctx(), KindArt, 2); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Hit(status=0) err = %v, want ErrNotFound", err)
		}
	})

	t.Run("recycled_not_found", func(t *testing.T) {
		if _, err := svc.Hit(ctx(), KindArt, 3); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Hit(recycled) err = %v, want ErrNotFound", err)
		}
	})

	t.Run("missing_not_found", func(t *testing.T) {
		if _, err := svc.Hit(ctx(), KindArt, 999); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Hit(999) err = %v, want ErrNotFound", err)
		}
	})
}

// testD03Password covers V16877: verifyPassword writes unlock evidence on a
// correct password and surfaces the negative branches.
func testD03Password(t *testing.T) {
	svc := New(seedArts())

	t.Run("correct_writes_unlock_evidence", func(t *testing.T) {
		if err := svc.VerifyPassword(ctx(), KindArt, 4, "secret", "ip:1"); err != nil {
			t.Fatalf("VerifyPassword err = %v", err)
		}
		ok, err := svc.IsUnlocked(ctx(), KindArt, 4, "ip:1")
		if err != nil || !ok {
			t.Fatalf("IsUnlocked = %v, %v, want true", ok, err)
		}
		// A different identity is still locked.
		ok, err = svc.IsUnlocked(ctx(), KindArt, 4, "ip:2")
		if err != nil || ok {
			t.Fatalf("IsUnlocked(other) = %v, %v, want false", ok, err)
		}
	})

	t.Run("wrong_password_incorrect_no_evidence", func(t *testing.T) {
		if err := svc.VerifyPassword(ctx(), KindArt, 4, "nope", "ip:2"); !errors.Is(err, ErrPasswordIncorrect) {
			t.Fatalf("VerifyPassword(wrong) err = %v, want ErrPasswordIncorrect", err)
		}
		ok, _ := svc.IsUnlocked(ctx(), KindArt, 4, "ip:2")
		if ok {
			t.Fatalf("IsUnlocked after wrong password = true, want false")
		}
	})

	t.Run("empty_password_not_required", func(t *testing.T) {
		if err := svc.VerifyPassword(ctx(), KindArt, 1, "x", "ip:3"); !errors.Is(err, ErrPasswordNotRequired) {
			t.Fatalf("VerifyPassword(no pwd) err = %v, want ErrPasswordNotRequired", err)
		}
	})

	t.Run("missing_or_recycled_not_found", func(t *testing.T) {
		for _, id := range []int32{3, 999} {
			if err := svc.VerifyPassword(ctx(), KindArt, id, "x", "ip:4"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("VerifyPassword(%d) err = %v, want ErrNotFound", id, err)
			}
		}
	})

	t.Run("empty_or_overlong_pwd_validation_failed", func(t *testing.T) {
		if err := svc.VerifyPassword(ctx(), KindArt, 4, "", "ip:5"); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("VerifyPassword(empty) err = %v, want ErrValidationFailed", err)
		}
		if err := svc.VerifyPassword(ctx(), KindArt, 4, "01234567890", "ip:5"); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("VerifyPassword(overlong) err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("kind_without_password_validation_failed", func(t *testing.T) {
		if err := svc.VerifyPassword(ctx(), KindActor, 1, "x", "ip:6"); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("VerifyPassword(actor) err = %v, want ErrValidationFailed", err)
		}
	})
}

// testD03Digg covers V16959: digg is idempotent (re-submission does not
// double-count), swaps on a changed direction, cancels, accepts pending/hidden
// (status=0) rows (vote visibility excludes only the recycle bin), and 404s on
// recycled/missing rows.
func testD03Digg(t *testing.T) {
	svc := New(seedArts())

	t.Run("idempotent_replay_no_double_count", func(t *testing.T) {
		d1, err := svc.Digg(ctx(), KindArt, 1, DirectionUp, "ip:1")
		if err != nil {
			t.Fatalf("Digg err = %v", err)
		}
		if d1 != (VoteDelta{Up: 1}) {
			t.Fatalf("first Digg delta = %+v, want {Up:1}", d1)
		}
		d2, err := svc.Digg(ctx(), KindArt, 1, DirectionUp, "ip:1")
		if err != nil {
			t.Fatalf("replay Digg err = %v", err)
		}
		if d2 != (VoteDelta{}) {
			t.Fatalf("replay Digg delta = %+v, want zero", d2)
		}
		row, _ := svc.store.FindPublic(ctx(), KindArt, 1)
		if row.Up != 1 || row.Down != 0 {
			t.Fatalf("row after replay = up %d down %d, want up 1 down 0", row.Up, row.Down)
		}
	})

	t.Run("swap_direction", func(t *testing.T) {
		if _, err := svc.Digg(ctx(), KindArt, 1, DirectionDown, "ip:1"); err != nil {
			t.Fatalf("swap Digg err = %v", err)
		}
		row, _ := svc.store.FindPublic(ctx(), KindArt, 1)
		if row.Up != 0 || row.Down != 1 {
			t.Fatalf("row after swap = up %d down %d, want up 0 down 1", row.Up, row.Down)
		}
	})

	t.Run("distinct_identity_counts_once_each", func(t *testing.T) {
		if _, err := svc.Digg(ctx(), KindArt, 1, DirectionDown, "ip:2"); err != nil {
			t.Fatalf("Digg err = %v", err)
		}
		row, _ := svc.store.FindPublic(ctx(), KindArt, 1)
		if row.Down != 2 {
			t.Fatalf("row down after second identity = %d, want 2", row.Down)
		}
	})

	t.Run("cancel_clears_own_vote", func(t *testing.T) {
		if _, err := svc.Digg(ctx(), KindArt, 1, DirectionCancel, "ip:2"); err != nil {
			t.Fatalf("cancel Digg err = %v", err)
		}
		row, _ := svc.store.FindPublic(ctx(), KindArt, 1)
		if row.Down != 1 {
			t.Fatalf("row down after cancel = %d, want 1", row.Down)
		}
		// Cancel again is a no-op (never voted).
		d, err := svc.Digg(ctx(), KindArt, 1, DirectionCancel, "ip:2")
		if err != nil || d != (VoteDelta{}) {
			t.Fatalf("cancel replay = %+v %v, want zero", d, err)
		}
	})

	t.Run("pending_hidden_still_accepted", func(t *testing.T) {
		// v11 digg/score only excludes the recycle bin: a status=0 (pending/
		// hidden) row still accepts the vote (204), unlike the read/hit paths.
		d, err := svc.Digg(ctx(), KindArt, 2, DirectionUp, "ip:9")
		if err != nil {
			t.Fatalf("Digg(status=0) err = %v, want success", err)
		}
		if d != (VoteDelta{Up: 1}) {
			t.Fatalf("Digg(status=0) delta = %+v, want {Up:1}", d)
		}
		// Idempotent replay does not double-count.
		if d2, err := svc.Digg(ctx(), KindArt, 2, DirectionUp, "ip:9"); err != nil || d2 != (VoteDelta{}) {
			t.Fatalf("Digg(status=0) replay = %+v, %v, want zero", d2, err)
		}
		// Swapping direction proves the counter actually moved.
		if d3, err := svc.Digg(ctx(), KindArt, 2, DirectionDown, "ip:9"); err != nil || d3 != (VoteDelta{Up: -1, Down: 1}) {
			t.Fatalf("Digg(status=0) swap = %+v, %v, want {Up:-1 Down:1}", d3, err)
		}
	})

	t.Run("recycled_or_missing_not_found", func(t *testing.T) {
		for _, id := range []int32{3, 999} {
			if _, err := svc.Digg(ctx(), KindArt, id, DirectionUp, "ip:9"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("Digg(%d) err = %v, want ErrNotFound", id, err)
			}
		}
	})

	t.Run("invalid_direction_validation_failed", func(t *testing.T) {
		if _, err := svc.Digg(ctx(), KindArt, 1, Direction("side"), "ip:9"); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Digg(side) err = %v, want ErrValidationFailed", err)
		}
	})
}

// testD03Score covers V17008: score is idempotent (re-submission does not
// double-count), a changed score moves score_all without re-counting score_num,
// accepts pending/hidden (status=0) rows, and rejects recycled/missing rows and
// invalid values.
func testD03Score(t *testing.T) {
	svc := New(seedArts())

	t.Run("first_score", func(t *testing.T) {
		d, err := svc.Score(ctx(), KindArt, 1, 5, "ip:1")
		if err != nil {
			t.Fatalf("Score err = %v", err)
		}
		if d != (ScoreDelta{ScoreAll: 5, ScoreNum: 1}) {
			t.Fatalf("first Score delta = %+v, want {5 1}", d)
		}
		row, _ := svc.store.FindPublic(ctx(), KindArt, 1)
		if row.ScoreAll != 5 || row.ScoreNum != 1 || row.Score() != 5 {
			t.Fatalf("row score = %d/%d/%.1f, want 5/1/5", row.ScoreAll, row.ScoreNum, row.Score())
		}
	})

	t.Run("replay_same_score_no_double_count", func(t *testing.T) {
		d, err := svc.Score(ctx(), KindArt, 1, 5, "ip:1")
		if err != nil {
			t.Fatalf("replay Score err = %v", err)
		}
		if d != (ScoreDelta{}) {
			t.Fatalf("replay Score delta = %+v, want zero", d)
		}
		row, _ := svc.store.FindPublic(ctx(), KindArt, 1)
		if row.ScoreAll != 5 || row.ScoreNum != 1 {
			t.Fatalf("row after replay = %d/%d, want 5/1", row.ScoreAll, row.ScoreNum)
		}
	})

	t.Run("change_score_moves_score_all_keeps_score_num", func(t *testing.T) {
		if _, err := svc.Score(ctx(), KindArt, 1, 8, "ip:1"); err != nil {
			t.Fatalf("change Score err = %v", err)
		}
		row, _ := svc.store.FindPublic(ctx(), KindArt, 1)
		if row.ScoreAll != 8 || row.ScoreNum != 1 {
			t.Fatalf("row after change = %d/%d, want 8/1", row.ScoreAll, row.ScoreNum)
		}
	})

	t.Run("second_identity_counts", func(t *testing.T) {
		if _, err := svc.Score(ctx(), KindArt, 1, 4, "ip:2"); err != nil {
			t.Fatalf("Score err = %v", err)
		}
		row, _ := svc.store.FindPublic(ctx(), KindArt, 1)
		if row.ScoreAll != 12 || row.ScoreNum != 2 {
			t.Fatalf("row after second identity = %d/%d, want 12/2", row.ScoreAll, row.ScoreNum)
		}
	})

	t.Run("pending_hidden_still_accepted", func(t *testing.T) {
		// v11 digg/score only excludes the recycle bin: a status=0 (pending/
		// hidden) row still accepts the score (204), unlike the read/hit paths.
		d, err := svc.Score(ctx(), KindArt, 2, 5, "ip:9")
		if err != nil {
			t.Fatalf("Score(status=0) err = %v, want success", err)
		}
		if d != (ScoreDelta{ScoreAll: 5, ScoreNum: 1}) {
			t.Fatalf("Score(status=0) delta = %+v, want {5 1}", d)
		}
		// Idempotent replay does not double-count.
		if d2, err := svc.Score(ctx(), KindArt, 2, 5, "ip:9"); err != nil || d2 != (ScoreDelta{}) {
			t.Fatalf("Score(status=0) replay = %+v, %v, want zero", d2, err)
		}
		// A changed score moves score_all without re-counting score_num.
		if d3, err := svc.Score(ctx(), KindArt, 2, 8, "ip:9"); err != nil || d3 != (ScoreDelta{ScoreAll: 3}) {
			t.Fatalf("Score(status=0) change = %+v, %v, want {ScoreAll:3}", d3, err)
		}
	})

	t.Run("recycled_or_missing_not_found", func(t *testing.T) {
		for _, id := range []int32{3, 999} {
			if _, err := svc.Score(ctx(), KindArt, id, 5, "ip:9"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("Score(%d) err = %v, want ErrNotFound", id, err)
			}
		}
	})

	t.Run("invalid_score_validation_failed", func(t *testing.T) {
		for _, v := range []int32{0, -1, maxScoreValue + 1} {
			if _, err := svc.Score(ctx(), KindArt, 1, v, "ip:9"); !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("Score(%d) err = %v, want ErrValidationFailed", v, err)
			}
		}
	})
}

// testD03AllKinds exercises the same read/count/vote surface across manga,
// actor, role, topic and website, proving the component is kind-generic rather
// than art-only (V17058/V17230/V17430/V17471/V17545/V17595 and the actor/role/
// topic/website V entries).
func testD03AllKinds(t *testing.T) {
	mangaRow := Row{Kind: KindManga, ID: 1, TypeID: 10, Name: "漫画A", Status: 1, Pwd: "mpwd", UpdatedAt: tm(0)}
	mangaHidden := Row{Kind: KindManga, ID: 2, TypeID: 10, Name: "漫画未审核", Status: 0, UpdatedAt: tm(1)}
	actorRow := Row{Kind: KindActor, ID: 1, TypeID: 10, Name: "演员A", Status: 1, UpdatedAt: tm(0)}
	roleRow := Row{Kind: KindRole, ID: 1, Name: "角色A", Status: 1, UpdatedAt: tm(0)}
	topicRow := Row{Kind: KindTopic, ID: 1, Name: "专题A", Status: 1, UpdatedAt: tm(0)}
	websiteRow := Row{Kind: KindWebsite, ID: 1, TypeID: 10, Name: "网站A", Status: 1, UpdatedAt: tm(0)}
	svc := New(NewMemoryStore(mangaRow, mangaHidden, actorRow, roleRow, topicRow, websiteRow))

	t.Run("list_detail_per_kind", func(t *testing.T) {
		cases := []struct {
			kind Kind
			id   int32
		}{
			{KindManga, 1}, {KindActor, 1}, {KindRole, 1}, {KindTopic, 1}, {KindWebsite, 1},
		}
		for _, c := range cases {
			got, err := svc.List(ctx(), c.kind, ListFilter{}, ListQuery{Page: 1, PerPage: 100})
			if err != nil {
				t.Fatalf("List(%s) err = %v", c.kind, err)
			}
			if got.Total != 1 || got.Items[0].ID != c.id {
				t.Fatalf("List(%s) = total %d id %d, want 1/%d", c.kind, got.Total, got.Items[0].ID, c.id)
			}
			if _, err := svc.Detail(ctx(), c.kind, c.id, "ip:1"); err != nil {
				t.Fatalf("Detail(%s) err = %v", c.kind, err)
			}
		}
	})

	t.Run("hit_per_kind", func(t *testing.T) {
		for _, k := range []Kind{KindManga, KindActor, KindRole, KindTopic, KindWebsite} {
			snap, err := svc.Hit(ctx(), k, 1)
			if err != nil {
				t.Fatalf("Hit(%s) err = %v", k, err)
			}
			if snap.Hits != 1 {
				t.Fatalf("Hit(%s).Hits = %d, want 1", k, snap.Hits)
			}
		}
		// Manga hidden row -> not_found.
		if _, err := svc.Hit(ctx(), KindManga, 2); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Hit(manga hidden) err = %v, want ErrNotFound", err)
		}
	})

	t.Run("digg_score_per_kind", func(t *testing.T) {
		for _, k := range []Kind{KindManga, KindActor, KindRole, KindTopic, KindWebsite} {
			if _, err := svc.Digg(ctx(), k, 1, DirectionUp, "ip:1"); err != nil {
				t.Fatalf("Digg(%s) err = %v", k, err)
			}
			if _, err := svc.Score(ctx(), k, 1, 7, "ip:1"); err != nil {
				t.Fatalf("Score(%s) err = %v", k, err)
			}
			row, _ := svc.store.FindPublic(ctx(), k, 1)
			if row.Up != 1 || row.ScoreNum != 1 || row.ScoreAll != 7 {
				t.Fatalf("%s counters = up %d score %d/%d, want 1 and 7/1", k, row.Up, row.ScoreAll, row.ScoreNum)
			}
		}
		// The status=0 manga hidden row accepts digg/score (vote visibility
		// excludes only the recycle bin), while hit rejected it above.
		if _, err := svc.Digg(ctx(), KindManga, 2, DirectionUp, "ip:2"); err != nil {
			t.Fatalf("Digg(manga hidden) err = %v, want success", err)
		}
		if _, err := svc.Score(ctx(), KindManga, 2, 6, "ip:2"); err != nil {
			t.Fatalf("Score(manga hidden) err = %v, want success", err)
		}
	})

	t.Run("manga_password", func(t *testing.T) {
		if err := svc.VerifyPassword(ctx(), KindManga, 1, "mpwd", "ip:1"); err != nil {
			t.Fatalf("VerifyPassword(manga) err = %v", err)
		}
		ok, _ := svc.IsUnlocked(ctx(), KindManga, 1, "ip:1")
		if !ok {
			t.Fatalf("IsUnlocked(manga) = false, want true")
		}
	})
}
