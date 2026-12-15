package history

import (
	"reflect"
	"testing"
)

// The expectations below are transcribed from v11's
// tests/Unit/User/PlayHistoryMergeTest.php (read-only reference; not run), with
// synthetic data only.

func i1640Row(id int64, rid, nid int, createdAt string, position, duration int) Row {
	return Row{
		ID:        id,
		Mid:       1,
		Type:      4,
		Rid:       rid,
		Sid:       1,
		Nid:       nid,
		Position:  position,
		Duration:  duration,
		CreatedAt: createdAt,
	}
}

func TestMergeSameTitleManyEpisodesKeepsNewest(t *testing.T) {
	groups := Merge([]Row{
		i1640Row(13, 7, 3, "2026-10-31 10:00:00", 0, 0),
		i1640Row(12, 7, 2, "2026-10-30 10:00:00", 0, 0),
		i1640Row(11, 7, 1, "2026-10-29 10:00:00", 0, 0),
	})

	if len(groups) != 1 {
		t.Fatalf("len(Merge) = %d, want 1", len(groups))
	}

	page := Paginate(groups, 1, 20)
	if page.Total != 1 {
		t.Fatalf("Total = %d, want 1", page.Total)
	}
	if len(page.Items) != 1 {
		t.Fatalf("len(Items) = %d, want 1", len(page.Items))
	}
	item := page.Items[0]
	if item.Latest.ID != 13 {
		t.Fatalf("Latest.ID = %d, want 13", item.Latest.ID)
	}
	if item.Latest.Nid != 3 {
		t.Fatalf("Latest.Nid = %d, want 3", item.Latest.Nid)
	}
	if item.EpisodeWatched != 3 {
		t.Fatalf("EpisodeWatched = %d, want 3", item.EpisodeWatched)
	}
}

func TestMergeDifferentTitlesNewestDescPaginateByGroup(t *testing.T) {
	// 100 titles, 3 episodes each; smaller rid is newer (pre-sorted input).
	var rows []Row
	for i := 100; i >= 1; i-- {
		rows = append(rows,
			i1640Row(int64(i*10+3), i, 3, "2026-10-31 10:00:00", 0, 0),
			i1640Row(int64(i*10+2), i, 2, "2026-10-09 10:00:00", 0, 0),
			i1640Row(int64(i*10+1), i, 1, "2026-10-08 10:00:00", 0, 0),
		)
	}

	groups := Merge(rows)
	if len(groups) != 100 {
		t.Fatalf("len(Merge) = %d, want 100", len(groups))
	}

	page1 := Paginate(groups, 1, 20)
	page5 := Paginate(groups, 5, 20)
	page6 := Paginate(groups, 6, 20)
	if page1.Total != 100 {
		t.Fatalf("page1.Total = %d, want 100", page1.Total)
	}
	if len(page1.Items) != 20 {
		t.Fatalf("len(page1.Items) = %d, want 20", len(page1.Items))
	}
	if len(page6.Items) != 0 {
		t.Fatalf("len(page6.Items) = %d, want 0", len(page6.Items))
	}
	if len(page5.Items) != 20 {
		t.Fatalf("len(page5.Items) = %d, want 20", len(page5.Items))
	}

	// Every page row is that title's newest episode (nid=3), no duplicate rids.
	seen := make(map[int]bool, len(page1.Items))
	for _, item := range page1.Items {
		if item.Latest.Nid != 3 {
			t.Fatalf("Latest.Nid = %d, want 3", item.Latest.Nid)
		}
		if seen[item.Latest.Rid] {
			t.Fatalf("duplicate rid %d in page", item.Latest.Rid)
		}
		seen[item.Latest.Rid] = true
	}
}

func TestMergeAndPaginateEmptyInput(t *testing.T) {
	if got := Merge(nil); got == nil || len(got) != 0 {
		t.Fatalf("Merge(nil) = %#v, want empty", got)
	}

	page := Paginate([]Group{}, 1, 20)
	if len(page.Items) != 0 {
		t.Fatalf("len(Items) = %d, want 0", len(page.Items))
	}
	if page.Total != 0 {
		t.Fatalf("Total = %d, want 0", page.Total)
	}
	if page.Page != 1 || page.PerPage != 20 {
		t.Fatalf("Page/PerPage = %d/%d, want 1/20", page.Page, page.PerPage)
	}
}

func TestMergeSkipsDirtyRidZero(t *testing.T) {
	groups := Merge([]Row{
		i1640Row(1, 0, 1, "2026-10-31 10:00:00", 0, 0),
		i1640Row(2, 5, 1, "2026-10-30 10:00:00", 0, 0),
	})
	if len(groups) != 1 {
		t.Fatalf("len(Merge) = %d, want 1", len(groups))
	}
	if groups[0].Key != "1:5" {
		t.Fatalf("groups[0].Key = %q, want %q", groups[0].Key, "1:5")
	}
}

func TestMergeSkipsDirtyMidZero(t *testing.T) {
	groups := Merge([]Row{
		{Mid: 0, Rid: 5, ID: 1, Nid: 1},
		{Mid: 1, Rid: 5, ID: 2, Nid: 1},
	})
	if len(groups) != 1 {
		t.Fatalf("len(Merge) = %d, want 1", len(groups))
	}
	if groups[0].Key != "1:5" {
		t.Fatalf("groups[0].Key = %q, want %q", groups[0].Key, "1:5")
	}
}

func TestMaxRowsAndWarnIfTruncated(t *testing.T) {
	if MaxRows != 3000 {
		t.Fatalf("MaxRows = %d, want 3000", MaxRows)
	}

	if WarnIfTruncated(1, MaxRows) {
		t.Fatalf("WarnIfTruncated(1, %d) = true, want false", MaxRows)
	}
	if !WarnIfTruncated(1, MaxRows+1) {
		t.Fatalf("WarnIfTruncated(1, %d) = false, want true", MaxRows+1)
	}

	// A full MaxRows of distinct titles still groups without error.
	rows := make([]Row, MaxRows)
	for i := 0; i < MaxRows; i++ {
		rows[i] = i1640Row(int64(i+1), i+1, 1, "2026-10-31 10:00:00", 0, 0)
	}
	if got := len(Merge(rows)); got != MaxRows {
		t.Fatalf("len(Merge(MaxRows rows)) = %d, want %d", got, MaxRows)
	}
}

func TestGroupIDsCommaJoinsAllGroupIDs(t *testing.T) {
	groups := Merge([]Row{
		i1640Row(30, 9, 3, "2026-10-31 10:00:00", 0, 0),
		i1640Row(29, 9, 2, "2026-10-30 10:00:00", 0, 0),
	})
	if len(groups) != 1 {
		t.Fatalf("len(Merge) = %d, want 1", len(groups))
	}
	if got := GroupIDs(groups[0]); got != "30,29" {
		t.Fatalf("GroupIDs = %q, want %q", got, "30,29")
	}
}

func TestMergeDedupsNidsAndDropsNonPositiveIDs(t *testing.T) {
	// Same nid repeated should count once; id <= 0 rows should not join IDs.
	groups := Merge([]Row{
		{Mid: 1, Rid: 7, ID: 10, Nid: 2},
		{Mid: 1, Rid: 7, ID: 0, Nid: 2},  // dirty id, same nid
		{Mid: 1, Rid: 7, ID: -1, Nid: 2}, // dirty id, same nid
		{Mid: 1, Rid: 7, ID: 9, Nid: 3},
	})
	if len(groups) != 1 {
		t.Fatalf("len(Merge) = %d, want 1", len(groups))
	}
	g := groups[0]
	if g.EpisodeWatched != 2 {
		t.Fatalf("EpisodeWatched = %d, want 2", g.EpisodeWatched)
	}
	if want := []int64{10, 9}; !reflect.DeepEqual(g.IDs, want) {
		t.Fatalf("IDs = %v, want %v", g.IDs, want)
	}
}

func TestMergeSameNidDifferentSidCountsOnceKeepsNewest(t *testing.T) {
	// v11 硬约束 3：换线路时 sid 变化在 user_record 里是两行（uk_user_obj 含 sid），
	// 合并展示按 nid 去重只算「看过 1 集」，但两行的 id 都要进 group_ids（一次删整部剧），
	// 展示行取更新（sid=2，created_at/id 更大）的那一行。
	rows := []Row{
		{ID: 102, Mid: 1, Type: 4, Rid: 7, Sid: 2, Nid: 3, CreatedAt: "2026-10-31 11:00:00"}, // 换线路后（新）
		{ID: 101, Mid: 1, Type: 4, Rid: 7, Sid: 1, Nid: 3, CreatedAt: "2026-10-31 10:00:00"}, // 原线路（旧）
	}

	groups := Merge(rows)
	if len(groups) != 1 {
		t.Fatalf("len(Merge) = %d, want 1", len(groups))
	}
	g := groups[0]
	if g.Latest.ID != 102 || g.Latest.Sid != 2 {
		t.Fatalf("Latest = (id=%d,sid=%d), want (102,2)", g.Latest.ID, g.Latest.Sid)
	}
	if g.EpisodeWatched != 1 {
		t.Fatalf("EpisodeWatched = %d, want 1 (nid 去重忽略 sid)", g.EpisodeWatched)
	}
	if want := []int64{102, 101}; !reflect.DeepEqual(g.IDs, want) {
		t.Fatalf("IDs = %v, want %v (两条线路记录都可一次删除)", g.IDs, want)
	}
}

func TestPaginateClampsPageAndPerPage(t *testing.T) {
	groups := Merge([]Row{
		i1640Row(1, 1, 1, "2026-10-31 10:00:00", 0, 0),
	})
	// page=0 and perPage=0 clamp to 1 and still return the single group.
	page := Paginate(groups, 0, 0)
	if page.Page != 1 || page.PerPage != 1 {
		t.Fatalf("Page/PerPage = %d/%d, want 1/1", page.Page, page.PerPage)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("Total/len = %d/%d, want 1/1", page.Total, len(page.Items))
	}
}
