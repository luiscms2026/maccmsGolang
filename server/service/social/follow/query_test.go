package follow

import (
	"context"
	"testing"
)

// seedRows seeds follow rows directly into the in-memory fixture for read-slice
// tests, bypassing the write path so the fixtures can contain cancelled rows and
// mutual flags without exercising Follow/Unfollow.
func seedRows(repo *memRepo, rows ...Row) {
	repo.seed(rows...)
}

// active is a shorthand for an active (status=1) row.
func active(userID, followUID int64, mutual bool, createdAt string) Row {
	return Row{UserID: userID, FollowUID: followUID, Status: StatusActive, Mutual: mutual, CreatedAt: createdAt}
}

// cancelled is a shorthand for a cancelled (status=0) row.
func cancelled(userID, followUID int64, createdAt string) Row {
	return Row{UserID: userID, FollowUID: followUID, Status: StatusCancelled, Mutual: false, CreatedAt: createdAt}
}

// TestFollowingListOnlyActiveAndOrdered covers the acceptance "following 分页只
// 含 status=1": a cancelled row toward user 5 must not appear, the three active
// followees appear ordered by created_at desc, and total reflects only active
// rows.
func TestFollowingListOnlyActiveAndOrdered(t *testing.T) {
	svc, repo, _ := newTestService(1, 2, 3, 4, 5)
	seedRows(repo,
		active(1, 2, false, "2026-12-15 22:00:01"),
		active(1, 3, false, "2026-12-15 22:00:03"),
		active(1, 4, false, "2026-12-15 22:00:02"),
		cancelled(1, 5, "2026-12-15 23:00:00"), // status=0: must be invisible
	)

	page, err := svc.Following(context.Background(), 1, 1, 20)
	if err != nil {
		t.Fatalf("Following() error = %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("Following() total = %d, want 3 (cancelled row excluded)", page.Total)
	}
	if len(page.Items) != 3 {
		t.Fatalf("Following() items = %+v, want 3", page.Items)
	}
	if page.Page != 1 || page.PerPage != 20 {
		t.Fatalf("Following() page/perPage = %d/%d, want 1/20", page.Page, page.PerPage)
	}
	// ordered by created_at desc: 3 (..03), 4 (..02), 2 (..01).
	want := []int64{3, 4, 2}
	for i, it := range page.Items {
		if it.UserID != want[i] {
			t.Fatalf("Following() items[%d].UserID = %d, want %d (created_at desc)", i, it.UserID, want[i])
		}
	}
	for _, it := range page.Items {
		if it.UserID == 5 {
			t.Fatal("Following() returned the cancelled row toward user 5")
		}
	}
}

// TestFollowersListOnlyActive covers the acceptance "followers 分页只含
// status=1" and confirms it is not confused with Following.
func TestFollowersListOnlyActive(t *testing.T) {
	svc, repo, _ := newTestService(1, 2, 3, 4)
	seedRows(repo,
		active(2, 1, false, "2026-12-15 22:00:01"),
		active(3, 1, false, "2026-12-15 22:00:02"),
		cancelled(4, 1, "2026-12-15 23:00:00"),
	)

	page, err := svc.Followers(context.Background(), 1, 1, 20)
	if err != nil {
		t.Fatalf("Followers() error = %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("Followers() total = %d, want 2 (cancelled row excluded)", page.Total)
	}
	if len(page.Items) != 2 {
		t.Fatalf("Followers() items = %+v, want 2", page.Items)
	}
	// ordered by created_at desc: 3 (..02), 2 (..01).
	if page.Items[0].UserID != 3 || page.Items[1].UserID != 2 {
		t.Fatalf("Followers() order = %+v, want [3 2]", page.Items)
	}
}

// TestFollowingFollowersNotConfused directly asserts the two directions are
// distinct for a user who both follows and is followed by different people.
func TestFollowingFollowersNotConfused(t *testing.T) {
	svc, repo, _ := newTestService(1, 2, 3)
	seedRows(repo,
		active(1, 2, false, "2026-12-15 22:00:01"), // 1 follows 2
		active(3, 1, false, "2026-12-15 22:00:01"), // 3 follows 1
	)

	following, err := svc.Following(context.Background(), 1, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	followers, err := svc.Followers(context.Background(), 1, 1, 20)
	if err != nil {
		t.Fatal(err)
	}

	if len(following.Items) != 1 || following.Items[0].UserID != 2 {
		t.Fatalf("Following(1) = %+v, want [{2}]", following.Items)
	}
	if len(followers.Items) != 1 || followers.Items[0].UserID != 3 {
		t.Fatalf("Followers(1) = %+v, want [{3}]", followers.Items)
	}
}

// TestListPagination covers page/per_page slicing and total.
func TestListPagination(t *testing.T) {
	svc, repo, _ := newTestService(1, 2, 3, 4, 5, 6)
	seedRows(repo,
		active(1, 2, false, "2026-12-15 22:00:05"),
		active(1, 3, false, "2026-12-15 22:00:04"),
		active(1, 4, false, "2026-12-15 22:00:03"),
		active(1, 5, false, "2026-12-15 22:00:02"),
		active(1, 6, false, "2026-12-15 22:00:01"),
	)

	page1, err := svc.Following(context.Background(), 1, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if page1.Total != 5 || len(page1.Items) != 2 {
		t.Fatalf("page1 total/len = %d/%d, want 5/2", page1.Total, len(page1.Items))
	}
	if page1.Items[0].UserID != 2 || page1.Items[1].UserID != 3 {
		t.Fatalf("page1 order = %+v, want [2 3]", page1.Items)
	}

	page2, err := svc.Following(context.Background(), 1, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Items) != 2 || page2.Items[0].UserID != 4 || page2.Items[1].UserID != 5 {
		t.Fatalf("page2 = %+v, want [4 5]", page2.Items)
	}

	page3, err := svc.Following(context.Background(), 1, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page3.Items) != 1 || page3.Items[0].UserID != 6 {
		t.Fatalf("page3 = %+v, want [6]", page3.Items)
	}
}

// TestListTargetMissing covers the acceptance "不存在 user → not_found": both
// list directions must map a missing target to the existing ErrNotFound sentinel.
func TestListTargetMissing(t *testing.T) {
	svc, _, _ := newTestService(1)

	if _, err := svc.Following(context.Background(), 999, 1, 20); Code(err) != CodeNotFound {
		t.Fatalf("Following(missing) code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
	if _, err := svc.Followers(context.Background(), 999, 1, 20); Code(err) != CodeNotFound {
		t.Fatalf("Followers(missing) code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
}

// TestListPageValidation covers the v11 pagination bounds: page>PageMax and
// perPage>PerPageMax are validation_failed; non-positive values fall back to
// defaults rather than erroring.
func TestListPageValidation(t *testing.T) {
	svc, repo, _ := newTestService(1, 2)
	seedRows(repo, active(1, 2, false, "2026-12-15 22:00:01"))

	if _, err := svc.Following(context.Background(), 1, PageMax+1, 20); Code(err) != CodeValidationFailed {
		t.Fatalf("Following(page>PageMax) code = %q, want %q", Code(err), CodeValidationFailed)
	}
	if _, err := svc.Following(context.Background(), 1, 1, PerPageMax+1); Code(err) != CodeValidationFailed {
		t.Fatalf("Following(perPage>max) code = %q, want %q", Code(err), CodeValidationFailed)
	}

	// page<=0 → 1, perPage<=0 → DefaultPageSize.
	page, err := svc.Following(context.Background(), 1, 0, 0)
	if err != nil {
		t.Fatalf("Following(page=0,perPage=0) error = %v", err)
	}
	if page.Page != 1 || page.PerPage != DefaultPageSize {
		t.Fatalf("Following(0,0) page/perPage = %d/%d, want 1/%d", page.Page, page.PerPage, DefaultPageSize)
	}
}

// TestMutualStates covers the acceptance "mutual 对未关注/已取消/互关返回正确
// 布尔": absent, cancelled, one-way, and mutual all yield the right boolean.
func TestMutualStates(t *testing.T) {
	svc, repo, _ := newTestService(1, 2)

	// Absent (never followed).
	if got, err := svc.Mutual(context.Background(), 1, 2); err != nil || got {
		t.Fatalf("Mutual(absent) = %v, %v; want false, nil", got, err)
	}

	// One-way active (1 follows 2, 2 does not follow 1) → mutual=false.
	seedRows(repo, active(1, 2, false, "2026-12-15 22:00:01"))
	if got, err := svc.Mutual(context.Background(), 1, 2); err != nil || got {
		t.Fatalf("Mutual(one-way) = %v, %v; want false, nil", got, err)
	}

	// Cancelled (status=0) → mutual=false even though the row exists.
	seedRows(repo, cancelled(1, 2, "2026-12-15 22:00:02"))
	if got, err := svc.Mutual(context.Background(), 1, 2); err != nil || got {
		t.Fatalf("Mutual(cancelled) = %v, %v; want false, nil", got, err)
	}

	// Mutual (both directions active, mutual=1).
	seedRows(repo, active(1, 2, true, "2026-12-15 22:00:03"), active(2, 1, true, "2026-12-15 22:00:03"))
	if got, err := svc.Mutual(context.Background(), 1, 2); err != nil || !got {
		t.Fatalf("Mutual(mutual) = %v, %v; want true, nil", got, err)
	}
}

// TestStatusStates covers the acceptance "status 对未关注/已取消/互关返回正确
// 布尔" plus the per-user counts.
func TestStatusStates(t *testing.T) {
	svc, repo, _ := newTestService(1, 2, 3)
	seedRows(repo,
		active(1, 2, true, "2026-12-15 22:00:01"),
		active(2, 1, true, "2026-12-15 22:00:01"),
		active(1, 3, false, "2026-12-15 22:00:02"), // 1 follows 3 one-way
	)

	// Viewer 1 → target 2: following && mutual.
	rel, err := svc.Status(context.Background(), 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !rel.Following || !rel.Mutual {
		t.Fatalf("Status(1,2) = %+v, want following=true mutual=true", rel)
	}
	// Viewer 1's own counts: follows 2 and 3 → following_count=2, fans: only 2 follows 1 → 1.
	if rel.FollowingCount != 2 || rel.FansCount != 1 {
		t.Fatalf("Status(1,2) counts = %d/%d, want 2/1", rel.FollowingCount, rel.FansCount)
	}

	// Viewer 1 → target 3: following but not mutual.
	rel, err = svc.Status(context.Background(), 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !rel.Following || rel.Mutual {
		t.Fatalf("Status(1,3) = %+v, want following=true mutual=false", rel)
	}

	// Viewer 2 → target 1: following && mutual (mirror).
	rel, err = svc.Status(context.Background(), 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !rel.Following || !rel.Mutual {
		t.Fatalf("Status(2,1) = %+v, want following=true mutual=true", rel)
	}
}

// TestStatusCancelledReportsFalse covers the "已取消" negative example for
// status: a cancelled row reports following=false AND mutual=false, while the
// counts still reflect only active rows.
func TestStatusCancelledReportsFalse(t *testing.T) {
	svc, repo, _ := newTestService(1, 2, 3)
	seedRows(repo,
		cancelled(1, 2, "2026-12-15 22:00:01"), // 1 unfollowed 2
		active(1, 3, false, "2026-12-15 22:00:02"),
	)

	rel, err := svc.Status(context.Background(), 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Following || rel.Mutual {
		t.Fatalf("Status(1,cancelled 2) = %+v, want following=false mutual=false", rel)
	}
	if rel.FollowingCount != 1 || rel.FansCount != 0 {
		t.Fatalf("Status(1,2) counts = %d/%d, want 1/0 (cancelled not counted)", rel.FollowingCount, rel.FansCount)
	}
}

// TestMutualStatusTargetMissingAndSelf covers "不存在 user 返回空": mutual and
// status short-circuit to false (not an error) for a missing target or a
// self-relation, mirroring v11 canCheckRelation. The list endpoints use
// ErrNotFound (asserted separately in TestListTargetMissing).
func TestMutualStatusTargetMissingAndSelf(t *testing.T) {
	svc, _, _ := newTestService(1)

	if got, err := svc.Mutual(context.Background(), 1, 999); err != nil || got {
		t.Fatalf("Mutual(missing target) = %v, %v; want false, nil", got, err)
	}
	if got, err := svc.Mutual(context.Background(), 1, 1); err != nil || got {
		t.Fatalf("Mutual(self) = %v, %v; want false, nil", got, err)
	}
	if got, err := svc.Mutual(context.Background(), 0, 1); err != nil || got {
		t.Fatalf("Mutual(viewer=0) = %v, %v; want false, nil", got, err)
	}

	rel, err := svc.Status(context.Background(), 1, 999)
	if err != nil {
		t.Fatalf("Status(missing target) error = %v, want nil", err)
	}
	if rel.Following || rel.Mutual {
		t.Fatalf("Status(missing target) = %+v, want following=false mutual=false", rel)
	}

	rel, err = svc.Status(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("Status(self) error = %v, want nil", err)
	}
	if rel.Following || rel.Mutual {
		t.Fatalf("Status(self) = %+v, want following=false mutual=false", rel)
	}
}

// TestReadSliceIsReadOnly covers the "只读不动 user_follow 行、不触发计数"
// requirement: exercising every read method must leave the stored rows and the
// counter sink untouched.
func TestReadSliceIsReadOnly(t *testing.T) {
	svc, repo, counters := newTestService(1, 2, 3)
	seedRows(repo,
		active(1, 2, true, "2026-12-15 22:00:01"),
		active(2, 1, true, "2026-12-15 22:00:01"),
		active(3, 1, false, "2026-12-15 22:00:02"),
	)
	before := repo.snapshot()

	if _, err := svc.Following(context.Background(), 1, 1, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Followers(context.Background(), 1, 1, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Mutual(context.Background(), 1, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Status(context.Background(), 1, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.FollowingCount(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.FansCount(context.Background(), 1); err != nil {
		t.Fatal(err)
	}

	after := repo.snapshot()
	if len(before) != len(after) {
		t.Fatalf("read slice mutated rows: before=%+v after=%+v", before, after)
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("read slice mutated row %d: before=%+v after=%+v", i, before[i], after[i])
		}
	}
	if calls := counters.snapshot(); len(calls) != 0 {
		t.Fatalf("read slice triggered counters = %+v, want none", calls)
	}
}

// TestFollowingCountAndFansCount covers the per-user aggregate primitives
// directly (the "按 user 维度聚合" slice).
func TestFollowingCountAndFansCount(t *testing.T) {
	svc, repo, _ := newTestService(1, 2, 3, 4)
	seedRows(repo,
		active(1, 2, false, "2026-12-15 22:00:01"),
		active(1, 3, false, "2026-12-15 22:00:02"),
		active(2, 1, false, "2026-12-15 22:00:03"),
		cancelled(1, 4, "2026-12-15 23:00:00"), // cancelled: not counted
	)

	fc, err := svc.FollowingCount(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if fc != 2 {
		t.Fatalf("FollowingCount(1) = %d, want 2 (cancelled excluded)", fc)
	}
	fans, err := svc.FansCount(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if fans != 1 {
		t.Fatalf("FansCount(1) = %d, want 1", fans)
	}
}
