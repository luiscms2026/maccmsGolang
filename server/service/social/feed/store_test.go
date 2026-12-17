// GORM adapter regression tests: the real DynamicService/FeedService are
// driven over the real SQLite-backed Store against the actual `dynamic` plus
// the five source tables (user_record/comment/user_follow/danmaku/chat_message),
// replacing the in-memory double with the persistence boundary the service
// declares. Only synthetic data in t.TempDir() is used.
package feed

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newGormFeed opens a temp-file SQLite database, creates the minimal tables
// (only the columns this slice touches, mirroring
// database/migrations/20260910000011_create_social_tables.php and
// 20260910000008_create_user_tables.php), and returns the real FeedService and
// DynamicService wired to the GORM Store.
func newGormFeed(t *testing.T) (*FeedService, *DynamicService, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "feed.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	ddl := []string{
		`CREATE TABLE dynamic (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 0,
			type TEXT NOT NULL DEFAULT '',
			mid INTEGER NOT NULL DEFAULT 0,
			rid INTEGER NOT NULL DEFAULT 0,
			pid INTEGER NOT NULL DEFAULT 0,
			text TEXT NOT NULL DEFAULT '',
			extra TEXT,
			created_at DATETIME
		)`,
		`CREATE TABLE user_record (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 0,
			mid INTEGER NOT NULL DEFAULT 0,
			rid INTEGER NOT NULL DEFAULT 0,
			type INTEGER NOT NULL DEFAULT 1
		)`,
		`CREATE TABLE comment (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			status INTEGER NOT NULL DEFAULT 1
		)`,
		`CREATE TABLE danmaku (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			status INTEGER NOT NULL DEFAULT 1
		)`,
		`CREATE TABLE chat_message (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			status INTEGER NOT NULL DEFAULT 1
		)`,
		`CREATE TABLE user_follow (
			user_id INTEGER NOT NULL,
			follow_uid INTEGER NOT NULL,
			status INTEGER NOT NULL DEFAULT 1,
			PRIMARY KEY (user_id, follow_uid)
		)`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	dyn := NewDynamic(NewStore(db))
	return NewFeed(NewStore(db), dyn), dyn, db
}

// seedSourceStatus inserts or updates a source row's status (used to block /
// un-block a comment/danmaku/chat from the test).
func seedCommentStatus(t *testing.T, db *gorm.DB, id int64, status int8) {
	t.Helper()
	if err := db.Exec(`INSERT INTO comment (id, status) VALUES (?, ?)`, id, status).Error; err != nil {
		t.Fatalf("seed comment %d: %v", id, err)
	}
}

// TestD11 is the D11 domain entry for the dynamic-feed slice. It runs the
// V32003 (GET /api/feed/me) and V32034 (GET /api/feed/following) acceptance
// assertions from reference/raw/trace.tsv plus the three task-level assertions:
// cursor pagination has no duplicates and no gaps, a blocked/taken-down source
// never returns on an already-fetched cursor page (isVisible re-check), and the
// seven types are recorded into one append-only table.
func TestD11(t *testing.T) {
	t.Run("V32003/my_timeline_cursor_pagination_no_dup_no_gap", testMyTimelineCursorGorm)
	t.Run("V32003/my_timeline_invisible_page_does_not_skip", testInvisiblePageNoSkipGorm)
	t.Run("V32003/my_timeline_blocked_source_hidden_on_old_cursor", testBlockedSourceHiddenGorm)
	t.Run("V32003/seven_types_recorded_write_only", testSevenTypesWriteOnlyGorm)
	t.Run("V32034/following_timeline_cursor_and_unfollow", testFollowingTimelineGorm)
}

func testMyTimelineCursorGorm(t *testing.T) {
	svc, dyn, _ := newGormFeed(t)
	ctx := context.Background()

	// 10 share dynamics for user 1 (share is always visible, so every raw row
	// survives the filter and the cursor math is exercised end to end).
	for i := 0; i < 10; i++ {
		if _, err := dyn.Record(ctx, 1, TypeShare, 1, int64(i), 0, "s", nil); err != nil {
			t.Fatalf("seed share %d: %v", i, err)
		}
	}

	limit := 4
	ids := collectPages(t, func(cursor *int64) (*Page, error) {
		return svc.MyTimeline(ctx, 1, cursor, &limit)
	})

	if len(ids) != 10 {
		t.Fatalf("collected %d ids, want 10", len(ids))
	}
	seen := map[int64]bool{}
	for i, id := range ids {
		if seen[id] {
			t.Fatalf("duplicate id %d at position %d", id, i)
		}
		seen[id] = true
		if i > 0 && ids[i] >= ids[i-1] {
			t.Fatalf("ids[%d]=%d >= ids[%d]=%d (not strictly decreasing)", i, ids[i], i-1, ids[i-1])
		}
	}
	if ids[0] != 10 || ids[len(ids)-1] != 1 {
		t.Fatalf("first=%d last=%d, want 10 and 1", ids[0], ids[len(ids)-1])
	}
}

func testInvisiblePageNoSkipGorm(t *testing.T) {
	svc, dyn, db := newGormFeed(t)
	ctx := context.Background()

	// ids 1,4,5 are always-visible shares; ids 2,3 are comments that get
	// blocked (a whole page of them is invisible).
	for i := int64(1); i <= 5; i++ {
		if i == 2 || i == 3 {
			seedCommentStatus(t, db, i, 1)
			if _, err := dyn.Record(ctx, 1, TypeComment, 1, 100, 0, "c", map[string]any{"source_id": i}); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := dyn.Record(ctx, 1, TypeShare, 1, i, 0, "s", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, id := range []int64{2, 3} {
		if err := db.Exec(`UPDATE comment SET status = 0 WHERE id = ?`, id).Error; err != nil {
			t.Fatalf("block comment %d: %v", id, err)
		}
	}

	limit := 2
	ids := collectPages(t, func(cursor *int64) (*Page, error) {
		return svc.MyTimeline(ctx, 1, cursor, &limit)
	})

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

func testBlockedSourceHiddenGorm(t *testing.T) {
	svc, dyn, db := newGormFeed(t)
	ctx := context.Background()

	// A comment dynamic referencing source comment id 9 (status=1 visible),
	// followed by one share.
	seedCommentStatus(t, db, 9, 1)
	commentID, err := dyn.Record(ctx, 1, TypeComment, 1, 100, 0, "c", map[string]any{"source_id": int64(9)})
	if err != nil {
		t.Fatalf("record comment: %v", err)
	}
	if _, err := dyn.Record(ctx, 1, TypeShare, 1, 0, 0, "s", nil); err != nil {
		t.Fatalf("seed share: %v", err)
	}

	limit := 2
	first, err := svc.MyTimeline(ctx, 1, nil, &limit)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first.Items) != 2 || first.Items[1].ID != commentID {
		t.Fatalf("first page items = %+v, want comment %d as older row", first.Items, commentID)
	}

	// Block the source comment (status=0): the same first page must no longer
	// return the comment dynamic.
	if err := db.Exec(`UPDATE comment SET status = 0 WHERE id = ?`, 9).Error; err != nil {
		t.Fatalf("block comment: %v", err)
	}
	refetched, err := svc.MyTimeline(ctx, 1, nil, &limit)
	if err != nil {
		t.Fatalf("refetch after block: %v", err)
	}
	for _, it := range refetched.Items {
		if it.ID == commentID {
			t.Fatalf("blocked comment %d still returned on the old cursor page", commentID)
		}
	}

	// Un-block: the existing dynamic row reappears with no compensation write.
	if err := db.Exec(`UPDATE comment SET status = 1 WHERE id = ?`, 9).Error; err != nil {
		t.Fatalf("unblock comment: %v", err)
	}
	again, err := svc.MyTimeline(ctx, 1, nil, &limit)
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
		t.Fatalf("un-blocked comment %d did not reappear", commentID)
	}
}

func testSevenTypesWriteOnlyGorm(t *testing.T) {
	_, dyn, db := newGormFeed(t)
	ctx := context.Background()

	inputs := []Type{TypeFav, TypeComment, TypeReply, TypeFollow, TypeShare, TypeDanmaku, TypeChat}
	for i, typ := range inputs {
		if _, err := dyn.Record(ctx, 7, typ, 1, 100, 0, "x", map[string]any{"source_id": int64(i + 1)}); err != nil {
			t.Fatalf("Record %s: %v", typ, err)
		}
	}

	// All seven rows are persisted in the single append-only `dynamic` table:
	// exactly one row per type, in insertion (id) order, with no delete/update
	// side channel. The Repository exposes no delete, so the table can only
	// grow — this assertion locks in the count.
	var stored []struct {
		ID   int64
		Type string
	}
	if err := db.Order("id ASC").Table("dynamic").Select("id, type").Find(&stored).Error; err != nil {
		t.Fatalf("read dynamic: %v", err)
	}
	if len(stored) != 7 {
		t.Fatalf("dynamic row count = %d, want 7", len(stored))
	}
	for i, row := range stored {
		if row.Type != string(inputs[i]) {
			t.Fatalf("dynamic[%d].type = %q, want %q", i, row.Type, inputs[i])
		}
	}

	// The timeline returns only the currently-visible rows (here the share is
	// the only one whose source is always visible; the others reference source
	// rows this test never seeds, so they are correctly filtered out — the
	// write-only invariant is about the table, not the timeline).
}

func testFollowingTimelineGorm(t *testing.T) {
	svc, dyn, db := newGormFeed(t)
	ctx := context.Background()

	// A (id 1) follows B (2) and C (3).
	for _, f := range [][2]int64{{1, 2}, {1, 3}} {
		if err := db.Exec(`INSERT INTO user_follow (user_id, follow_uid, status) VALUES (?, ?, 1)`, f[0], f[1]).Error; err != nil {
			t.Fatalf("seed follow %v: %v", f, err)
		}
	}

	// B, C and (unfollowed) D each post.
	if _, err := dyn.Record(ctx, 2, TypeShare, 1, 1, 0, "b", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Record(ctx, 3, TypeShare, 1, 1, 0, "c", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Record(ctx, 4, TypeShare, 1, 1, 0, "d", nil); err != nil {
		t.Fatal(err)
	}

	ids := collectPages(t, func(cursor *int64) (*Page, error) {
		return svc.FollowingTimeline(ctx, 1, cursor, nil)
	})
	if len(ids) != 2 {
		t.Fatalf("FollowingTimeline collected %d ids, want 2 (B and C only): %v", len(ids), ids)
	}

	// Unfollow B (status=0): B's historical dynamic disappears immediately.
	if err := db.Exec(`UPDATE user_follow SET status = 0 WHERE user_id = 1 AND follow_uid = 2`).Error; err != nil {
		t.Fatalf("unfollow B: %v", err)
	}
	ids = collectPages(t, func(cursor *int64) (*Page, error) {
		return svc.FollowingTimeline(ctx, 1, cursor, nil)
	})
	if len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("after unfollow ids = %v, want exactly C's dynamic (id 2)", ids)
	}
}
