package t44

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/history"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newFixture opens a temp-file SQLite database and creates the `user_record`
// table with the real column shape (v11 migration
// 20260910000008_create_user_tables.php:102). Only the columns the play-history
// read path touches are meaningful; points/touch are declared for fidelity and
// default to 0. All data is synthetic; the file lives in t.TempDir().
func newFixture(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "w6t44.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.Exec(`
		CREATE TABLE user_record (
			id INTEGER PRIMARY KEY,
			user_id INTEGER NOT NULL DEFAULT 0,
			mid INTEGER NOT NULL DEFAULT 0,
			type INTEGER NOT NULL DEFAULT 1,
			rid INTEGER NOT NULL DEFAULT 0,
			sid INTEGER NOT NULL DEFAULT 0,
			nid INTEGER NOT NULL DEFAULT 0,
			points INTEGER NOT NULL DEFAULT 0,
			position INTEGER NOT NULL DEFAULT 0,
			duration INTEGER NOT NULL DEFAULT 0,
			touch INTEGER NOT NULL DEFAULT 0,
			created_at TEXT
		)
	`).Error; err != nil {
		t.Fatalf("create table user_record: %v", err)
	}
	return db
}

// seedRecord inserts one synthetic user_record row. userID is supplied
// separately from the Row (the row itself is the object half of the
// uk_user_obj key plus progress).
func seedRecord(t *testing.T, db *gorm.DB, userID uint32, r history.Row) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO user_record (id, user_id, mid, type, rid, sid, nid, position, duration, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, userID, r.Mid, r.Type, r.Rid, r.Sid, r.Nid, r.Position, r.Duration, r.CreatedAt,
	).Error; err != nil {
		t.Fatalf("seed record id=%d: %v", r.ID, err)
	}
}

// play returns a type=4 (records.TypePlay) play-history row with the given
// episode coordinates and timestamp.
func play(id int64, mid, rid, nid int, createdAt string) history.Row {
	return history.Row{
		ID: id, Mid: mid, Type: int(records.TypePlay), Rid: rid,
		Sid: 1, Nid: nid, Position: 0, Duration: 0, CreatedAt: createdAt,
	}
}

// TestListPlayMergedKeepsNewestEpisodePerTitle verifies the cross-package
// de-duplication contract over a real store: one title's three episode rows
// collapse into a single page row whose Latest is the newest episode
// (created_at DESC, id DESC), episode_watched counts the distinct episodes, and
// group_ids lists every episode id newest-first for the one-shot delete.
func TestListPlayMergedKeepsNewestEpisodePerTitle(t *testing.T) {
	db := newFixture(t)
	const userID = uint32(1)

	// Insert the title's episodes newest-first so the SQL ordering (not the
	// insertion order) is what decides the display row.
	seedRecord(t, db, userID, play(13, 1, 100, 3, "2026-10-31 10:00:00"))
	seedRecord(t, db, userID, play(12, 1, 100, 2, "2026-10-30 10:00:00"))
	seedRecord(t, db, userID, play(11, 1, 100, 1, "2026-10-29 10:00:00"))
	// A second title with one episode proves total counts groups, not rows.
	seedRecord(t, db, userID, play(21, 1, 200, 1, "2026-10-30 09:00:00"))

	page, truncated, err := ListPlayMerged(db, userID, nil, 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged: %v", err)
	}
	if truncated {
		t.Fatalf("truncated = true, want false for 4 rows")
	}
	if page.Total != 2 {
		t.Fatalf("Total = %d, want 2 (groups, not 4 rows)", page.Total)
	}
	if len(page.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2", len(page.Items))
	}

	first := page.Items[0]
	if first.Latest.Rid != 100 {
		t.Fatalf("Items[0].Rid = %d, want 100 (newest title first)", first.Latest.Rid)
	}
	if first.Latest.ID != 13 || first.Latest.Nid != 3 {
		t.Fatalf("Items[0].Latest = (id=%d,nid=%d), want (13,3)", first.Latest.ID, first.Latest.Nid)
	}
	if first.EpisodeWatched != 3 {
		t.Fatalf("EpisodeWatched = %d, want 3", first.EpisodeWatched)
	}
	// group_ids come from the SQL-ordered fetch (created_at DESC, id DESC) so
	// the one-shot delete id list is newest-first.
	wantIDs := []int64{13, 12, 11}
	if len(first.GroupIDs) != len(wantIDs) {
		t.Fatalf("len(GroupIDs) = %d, want %d", len(first.GroupIDs), len(wantIDs))
	}
	for i, id := range wantIDs {
		if first.GroupIDs[i] != id {
			t.Fatalf("GroupIDs[%d] = %d, want %d (full list = %v)", i, first.GroupIDs[i], id, first.GroupIDs)
		}
	}

	second := page.Items[1]
	if second.Latest.Rid != 200 || second.EpisodeWatched != 1 {
		t.Fatalf("Items[1] = (rid=%d,watched=%d), want (200,1)", second.Latest.Rid, second.EpisodeWatched)
	}
}

// TestListPlayMergedFiltersPlayTypeAndOptionalMid verifies the read-side
// filter contract: only type=4 rows participate (browse/collect/want/download
// are excluded by records.TypePlay), the optional mid narrows to one module,
// and each member's rows are isolated.
func TestListPlayMergedFiltersPlayTypeAndOptionalMid(t *testing.T) {
	db := newFixture(t)
	const userID = uint32(1)

	seedRecord(t, db, userID, play(1, 1, 1, 1, "2026-10-31 10:00:00"))
	seedRecord(t, db, userID, history.Row{ID: 2, Mid: 1, Type: int(records.TypeCollect), Rid: 1, CreatedAt: "2026-10-31 09:00:00"})
	seedRecord(t, db, userID, history.Row{ID: 3, Mid: 1, Type: int(records.TypeWant), Rid: 1, CreatedAt: "2026-10-31 08:00:00"})
	seedRecord(t, db, userID, history.Row{ID: 4, Mid: 1, Type: int(records.TypeDownload), Rid: 1, CreatedAt: "2026-10-31 07:00:00"})
	seedRecord(t, db, userID, history.Row{ID: 5, Mid: 1, Type: int(records.TypeBrowse), Rid: 1, CreatedAt: "2026-10-31 06:00:00"})
	seedRecord(t, db, userID, play(6, 2, 1, 1, "2026-10-31 05:00:00")) // art play
	seedRecord(t, db, 2, play(7, 1, 9, 1, "2026-10-31 04:00:00"))      // other member

	all, _, err := ListPlayMerged(db, userID, nil, 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged(all): %v", err)
	}
	if all.Total != 2 {
		t.Fatalf("Total(all) = %d, want 2 (only mid=1 and mid=2 play rows)", all.Total)
	}

	midVod := uint8(records.MIDVod)
	vod, _, err := ListPlayMerged(db, userID, &midVod, 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged(mid=1): %v", err)
	}
	if vod.Total != 1 || vod.Items[0].Latest.Rid != 1 {
		t.Fatalf("Total(mid=1) = %d, want 1 (rid=1)", vod.Total)
	}

	midArt := uint8(records.MIDArt)
	art, _, err := ListPlayMerged(db, userID, &midArt, 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged(mid=2): %v", err)
	}
	if art.Total != 1 || art.Items[0].Latest.Mid != int(records.MIDArt) {
		t.Fatalf("Total(mid=2) = %d, want 1 (mid=2)", art.Total)
	}

	other, _, err := ListPlayMerged(db, 2, nil, 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged(user=2): %v", err)
	}
	if other.Total != 1 || other.Items[0].Latest.Rid != 9 {
		t.Fatalf("Total(user=2) = %d, want 1 (rid=9)", other.Total)
	}

	// A member with no rows yields an empty (non-nil) page.
	empty, truncated, err := ListPlayMerged(db, 99, nil, 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged(user=99): %v", err)
	}
	if truncated || empty.Total != 0 || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("empty page = (total=%d,truncated=%v,items=%v), want (0,false,non-nil empty)", empty.Total, truncated, empty.Items)
	}
}

// TestListPlayMergedOrdersGroupsByCreatedAtDescIDDesc verifies the order
// preservation across the SQL boundary: groups follow created_at DESC with id
// DESC as the tie-break, regardless of insertion order.
func TestListPlayMergedOrdersGroupsByCreatedAtDescIDDesc(t *testing.T) {
	db := newFixture(t)
	const userID = uint32(1)

	// Inserted out of order on purpose: rid=1 (oldest), rid=2 (newest),
	// rid=3 and rid=4 (tie on created_at, broken by id DESC).
	seedRecord(t, db, userID, play(10, 1, 1, 1, "2026-10-29 08:00:00"))
	seedRecord(t, db, userID, play(20, 1, 2, 1, "2026-10-31 08:00:00"))
	seedRecord(t, db, userID, play(30, 1, 3, 1, "2026-10-30 08:00:00"))
	seedRecord(t, db, userID, play(40, 1, 4, 1, "2026-10-30 08:00:00"))

	page, _, err := ListPlayMerged(db, userID, nil, 1, 20)
	if err != nil {
		t.Fatalf("ListPlayMerged: %v", err)
	}

	want := []int{2, 4, 3, 1} // created_at DESC, id DESC on the 10-30 tie
	if len(page.Items) != len(want) {
		t.Fatalf("len(Items) = %d, want %d", len(page.Items), len(want))
	}
	for i, rid := range want {
		if page.Items[i].Latest.Rid != rid {
			t.Fatalf("Items[%d].Rid = %d, want %d (order = %v)", i, page.Items[i].Latest.Rid, rid, want)
		}
	}
}

// TestListPlayMergedTruncatesAtMaxRows verifies the MAX_ROWS+1 truncation glue:
// fetching one row more than MAX_ROWS trips WarnIfTruncated and the merge drops
// only the oldest title, never erroring.
func TestListPlayMergedTruncatesAtMaxRows(t *testing.T) {
	db := newFixture(t)
	const userID = uint32(1)

	base := time.Date(2026, 10, 31, 23, 59, 59, 0, time.UTC)
	rows := make([]recordRow, 0, history.MaxRows+1)
	for i := 1; i <= history.MaxRows+1; i++ {
		rows = append(rows, recordRow{
			ID: int64(i), UserID: userID, Mid: uint8(records.MIDVod),
			Type: uint8(records.TypePlay), Rid: uint32(i), Sid: 1, Nid: 1,
			CreatedAt: base.Add(-time.Duration(i-1) * time.Second).Format("2006-01-02 15:04:05"),
		})
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("bulk seed %d rows: %v", len(rows), err)
	}

	page, truncated, err := ListPlayMerged(db, userID, nil, 1, 10)
	if err != nil {
		t.Fatalf("ListPlayMerged: %v", err)
	}
	if !truncated {
		t.Fatalf("truncated = false, want true for %d rows", history.MaxRows+1)
	}
	if page.Total != history.MaxRows {
		t.Fatalf("Total = %d, want %d (oldest title dropped)", page.Total, history.MaxRows)
	}
	if len(page.Items) != 10 {
		t.Fatalf("len(Items) = %d, want 10 (perPage)", len(page.Items))
	}
	if page.Items[0].Latest.Rid != 1 {
		t.Fatalf("Items[0].Rid = %d, want 1 (newest title survives)", page.Items[0].Latest.Rid)
	}

	// The dropped title (rid = MaxRows+1, oldest) must not appear anywhere.
	full, _, err := ListPlayMerged(db, userID, nil, 1, history.MaxRows)
	if err != nil {
		t.Fatalf("ListPlayMerged(full page): %v", err)
	}
	for _, it := range full.Items {
		if it.Latest.Rid == history.MaxRows+1 {
			t.Fatalf("oldest title rid=%d present after truncation", history.MaxRows+1)
		}
	}
	if full.Total != history.MaxRows || len(full.Items) != history.MaxRows {
		t.Fatalf("full page = (total=%d,len=%d), want (%d,%d)", full.Total, len(full.Items), history.MaxRows, history.MaxRows)
	}
}

// TestListPlayMergedPaginatesGroupsNotEpisodes verifies the merge-before-page
// invariant across the SQL boundary: a title with several episodes counts as
// one list row, so per_page=1 must surface the second title on page 2 instead
// of returning an empty page after the first episode row.
func TestListPlayMergedPaginatesGroupsNotEpisodes(t *testing.T) {
	db := newFixture(t)
	const userID = uint32(1)

	seedRecord(t, db, userID, play(13, 1, 100, 3, "2026-10-31 10:00:00"))
	seedRecord(t, db, userID, play(12, 1, 100, 2, "2026-10-30 10:00:00"))
	seedRecord(t, db, userID, play(11, 1, 100, 1, "2026-10-29 10:00:00"))
	seedRecord(t, db, userID, play(21, 1, 200, 1, "2026-10-28 10:00:00"))

	page1, _, err := ListPlayMerged(db, userID, nil, 1, 1)
	if err != nil {
		t.Fatalf("ListPlayMerged(page 1): %v", err)
	}
	if page1.Total != 2 || len(page1.Items) != 1 {
		t.Fatalf("page1 = (total=%d,len=%d), want (2,1)", page1.Total, len(page1.Items))
	}
	if page1.Items[0].Latest.Rid != 100 || page1.Items[0].EpisodeWatched != 3 {
		t.Fatalf("page1 item = (rid=%d,watched=%d), want (100,3)", page1.Items[0].Latest.Rid, page1.Items[0].EpisodeWatched)
	}
	wantIDs := []int64{13, 12, 11}
	if len(page1.Items[0].GroupIDs) != len(wantIDs) {
		t.Fatalf("page1 group ids = %v, want %v", page1.Items[0].GroupIDs, wantIDs)
	}
	for i, id := range wantIDs {
		if page1.Items[0].GroupIDs[i] != id {
			t.Fatalf("page1 group ids = %v, want %v", page1.Items[0].GroupIDs, wantIDs)
		}
	}

	page2, _, err := ListPlayMerged(db, userID, nil, 2, 1)
	if err != nil {
		t.Fatalf("ListPlayMerged(page 2): %v", err)
	}
	if page2.Total != 2 || len(page2.Items) != 1 || page2.Items[0].Latest.Rid != 200 {
		t.Fatalf("page2 = (total=%d,len=%d,rid=%d), want (2,1,200)", page2.Total, len(page2.Items), func() int {
			if len(page2.Items) == 0 {
				return 0
			}
			return page2.Items[0].Latest.Rid
		}())
	}

	page3, _, err := ListPlayMerged(db, userID, nil, 3, 1)
	if err != nil {
		t.Fatalf("ListPlayMerged(page 3): %v", err)
	}
	if page3.Total != 2 || page3.Items == nil || len(page3.Items) != 0 {
		t.Fatalf("page3 = (total=%d,items=%v), want (2, non-nil empty)", page3.Total, page3.Items)
	}
}
