// Regression tests for the GORM adapter (store.go): the real pm.Service and
// pm.SendService are driven over the real SQLite-backed Store against the
// actual user_pm / user_block / user tables, replacing the in-memory fakes of
// the wave-6 cross-package slice (integration/w6/t54) with the persistence
// boundary that slice declared as 待联调. Only synthetic data in t.TempDir() is
// used.
package pm

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newGormStore opens a temp-file SQLite database, creates the minimal `user`,
// `user_pm` and `user_block` tables (only the columns this slice touches,
// mirroring the v11 migrations), and returns the GORM Store.
func newGormStore(t *testing.T) (*Store, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "pm.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		`CREATE TABLE user (
			id INTEGER PRIMARY KEY,
			pm_allow_stranger INTEGER NOT NULL DEFAULT 1
		)`,
		`CREATE TABLE user_pm (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			from_uid INTEGER NOT NULL DEFAULT 0,
			to_uid INTEGER NOT NULL DEFAULT 0,
			content TEXT NOT NULL DEFAULT '',
			ip TEXT NOT NULL DEFAULT '',
			is_read INTEGER NOT NULL DEFAULT 0,
			status INTEGER NOT NULL DEFAULT 1,
			deleted_by_from INTEGER NOT NULL DEFAULT 0,
			deleted_by_to INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME
		)`,
		`CREATE TABLE user_block (
			blocker_id INTEGER NOT NULL,
			blocked_id INTEGER NOT NULL,
			created_at DATETIME,
			PRIMARY KEY (blocker_id, blocked_id)
		)`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return NewStore(db), db
}

// setCreatedAtLoc pins createdAtLoc for the duration of a test (package tests
// run sequentially, so a plain assignment + restore is race-free).
func setCreatedAtLoc(t *testing.T, loc *time.Location) {
	t.Helper()
	prev := createdAtLoc
	createdAtLoc = loc
	t.Cleanup(func() { createdAtLoc = prev })
}

// seedUser inserts a `user` row with the given pm_allow_stranger flag.
func seedUser(t *testing.T, db *gorm.DB, id int64, allowStranger bool) {
	t.Helper()
	allow := 0
	if allowStranger {
		allow = 1
	}
	if err := db.Exec(`INSERT INTO user (id, pm_allow_stranger) VALUES (?, ?)`, id, allow).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

// seedMessage inserts a user_pm row directly through raw SQL so the assertions
// below reflect the real database, not any in-memory state.
func seedMessage(t *testing.T, db *gorm.DB, m Message) {
	t.Helper()
	err := db.Exec(
		`INSERT INTO user_pm (id, from_uid, to_uid, content, ip, is_read, status, deleted_by_from, deleted_by_to, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.FromUID, m.ToUID, m.Content, m.IP, b2i(m.IsRead), int(m.Status), b2i(m.DeletedByFrom), b2i(m.DeletedByTo), m.CreatedAt.Format(createdAtFormat),
	).Error
	if err != nil {
		t.Fatalf("seed message %d: %v", m.ID, err)
	}
}

// b2i maps a bool to the 0/1 integer the tinyint columns store.
func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// readPMRows loads the persisted user_pm rows in id order.
func readPMRows(t *testing.T, db *gorm.DB) []userPMRow {
	t.Helper()
	var rows []userPMRow
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("read user_pm: %v", err)
	}
	return rows
}

// readBlockRows loads the persisted user_block rows in key order.
func readBlockRows(t *testing.T, db *gorm.DB) []userBlockRow {
	t.Helper()
	var rows []userBlockRow
	if err := db.Order("blocker_id, blocked_id").Find(&rows).Error; err != nil {
		t.Fatalf("read user_block: %v", err)
	}
	return rows
}

// TestParseCreatedAtAcceptsBothTimeFormats locks the created_at read path: the
// production MySQL dialector (parseTime=true) scans DATETIME columns as
// time.Time, which database/sql re-formats to RFC3339/RFC3339Nano when the
// destination is a string field; the SQLite regression schema returns the bare
// v11 'Y-m-d H:i:s' literal. Both must parse — a failure yields the zero time,
// which drops Messages.Items[].CreatedAt / Conversations.LastAt. createdAtLoc
// is pinned to UTC so the offset-less literal case is deterministic.
func TestParseCreatedAtAcceptsBothTimeFormats(t *testing.T) {
	setCreatedAtLoc(t, time.UTC)

	want := time.Date(2026, 12, 16, 4, 23, 35, 0, time.UTC)

	cases := []struct {
		name string
		in   string
		want time.Time
	}{
		{"v11 literal", "2026-12-16 04:23:35", want},
		{"rfc3339 z", "2026-12-16T04:23:35Z", want},
		{"rfc3339 nano z", "2026-12-16T04:23:35.000000000Z", want},
		{"rfc3339 local offset", "2026-12-16T12:23:35+08:00", want},
		{"rfc3339 nano local offset", "2026-12-16T12:23:35.123456789+08:00", want.Add(123456789)},
		{"empty", "", time.Time{}},
		{"unparseable", "not a time", time.Time{}},
	}
	for _, tc := range cases {
		got := parseCreatedAt(tc.in)
		if !got.Equal(tc.want) {
			t.Errorf("%s: parseCreatedAt(%q) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}
}

// TestParseCreatedAtV11LiteralUsesLocalLocation is the wave-10 S1103 P1
// regression: the offset-less v11 literal must be interpreted in createdAtLoc
// (time.Local by default, matching the production parseTime=true&loc=Local
// dialector), NOT as UTC. A UTC reading of the same wall clock is a different
// instant, so the two must differ by exactly the zone offset.
func TestParseCreatedAtV11LiteralUsesLocalLocation(t *testing.T) {
	loc := time.FixedZone("test", 8*3600)
	setCreatedAtLoc(t, loc)

	got := parseCreatedAt("2026-12-16 15:42:00")
	want := time.Date(2026, 12, 16, 15, 42, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("parseCreatedAt(v11 literal) = %v, want %v (in createdAtLoc)", got, want)
	}
	// The same wall clock read as UTC would be a different instant (8h apart).
	if got.Equal(time.Date(2026, 12, 16, 15, 42, 0, 0, time.UTC)) {
		t.Fatalf("parseCreatedAt(v11 literal) = %v must not equal the UTC reading", got)
	}
	// The production parseTime=true read re-formats the DATETIME as RFC3339
	// with the local offset; it must resolve to the same instant.
	if !parseCreatedAt("2026-12-16T15:42:00+08:00").Equal(got) {
		t.Fatalf("RFC3339 read %v must equal the InsertMessage return %v", parseCreatedAt("2026-12-16T15:42:00+08:00"), got)
	}
}

// TestToMessageParsesRFC3339 exercises the exact conversion ListForUser uses
// (toMessage → parseCreatedAt) with the RFC3339Nano text the production
// parseTime=true MySQL dialector produces, proving the offset is preserved at
// the row→domain boundary rather than only at the helper level.
func TestToMessageParsesRFC3339(t *testing.T) {
	want := time.Date(2026, 12, 16, 12, 23, 35, 0, time.FixedZone("", 8*3600))
	row := &userPMRow{
		ID:        1,
		FromUID:   1,
		ToUID:     2,
		Content:   "hi",
		Status:    1,
		CreatedAt: "2026-12-16T12:23:35+08:00",
	}
	got := toMessage(row)
	if !got.CreatedAt.Equal(want) {
		t.Fatalf("toMessage CreatedAt = %v, want %v", got.CreatedAt, want)
	}
}

// TestGormStoreOneSidedDelete reproduces the D11 G03 acceptance over the real
// GORM adapter: A↔B two-way conversation, B deletes their side, and only B's
// flags change (the A→B row gets deleted_by_to=1, the B→A row gets
// deleted_by_from=1) while A still sees both directions and B sees none.
func TestGormStoreOneSidedDelete(t *testing.T) {
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)
	seedUser(t, db, 2, true)
	seedMessage(t, db, msg(1, 1, 2, StatusNormal, true, false, false)) // A -> B
	seedMessage(t, db, msg(2, 2, 1, StatusNormal, true, false, false)) // B -> A
	svc := New(store)

	if err := svc.DeleteConversation(ctx, 2, 1); err != nil { // B deletes the A conversation
		t.Fatalf("DeleteConversation(B) error = %v", err)
	}

	rows := readPMRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	// A→B: B is the recipient, so deleted_by_to=1; A's sender flag untouched.
	if rows[0].ID != 1 || rows[0].DeletedByTo != 1 || rows[0].DeletedByFrom != 0 {
		t.Fatalf("A->B row after B delete = %+v, want deleted_by_to=1, deleted_by_from=0", rows[0])
	}
	// B→A: B is the sender, so deleted_by_from=1; A's recipient flag untouched.
	if rows[1].ID != 2 || rows[1].DeletedByFrom != 1 || rows[1].DeletedByTo != 0 {
		t.Fatalf("B->A row after B delete = %+v, want deleted_by_from=1, deleted_by_to=0", rows[1])
	}

	// A still sees both; B sees neither.
	if got, _ := svc.Messages(ctx, 1, 2, 1, 10); got.Total != 2 {
		t.Fatalf("A Messages total = %d, want 2", got.Total)
	}
	if got, _ := svc.Messages(ctx, 2, 1, 1, 10); got.Total != 0 {
		t.Fatalf("B Messages total = %d, want 0", got.Total)
	}
}

// TestGormStoreWrongSideDeleteUnaffected is the negative case: when A deletes
// their side, the recipient-side flag on the A→B row (deleted_by_to) must stay
// 0, so B's view is untouched — a "wrong side" delete must not hide the peer's
// copy.
func TestGormStoreWrongSideDeleteUnaffected(t *testing.T) {
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)
	seedUser(t, db, 2, true)
	seedMessage(t, db, msg(1, 1, 2, StatusNormal, false, false, false)) // A -> B
	svc := New(store)

	if err := svc.DeleteConversation(ctx, 1, 2); err != nil { // A deletes the B conversation
		t.Fatalf("DeleteConversation(A) error = %v", err)
	}

	rows := readPMRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	// A's delete sets only the sender-side flag; B's recipient flag is untouched.
	if rows[0].DeletedByFrom != 1 || rows[0].DeletedByTo != 0 {
		t.Fatalf("A->B row after A delete = %+v, want deleted_by_from=1, deleted_by_to=0", rows[0])
	}
	// B still sees the message.
	if got, _ := svc.Messages(ctx, 2, 1, 1, 10); got.Total != 1 {
		t.Fatalf("B Messages total = %d, want 1 (peer copy untouched)", got.Total)
	}
}

// TestGormStoreBlockedInvisibleToBoth verifies the status=0 (管理员屏蔽) rule
// over the real adapter: a blocked row is invisible to both participants, and
// unread counts exclude it.
func TestGormStoreBlockedInvisibleToBoth(t *testing.T) {
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)
	seedUser(t, db, 2, true)
	seedMessage(t, db, msg(1, 1, 2, StatusNormal, false, false, false)) // A -> B, unread
	svc := New(store)

	// Before block: B has one unread conversation from A.
	if got, _ := svc.UnreadCount(ctx, 2); got != 1 {
		t.Fatalf("B UnreadCount before block = %d, want 1", got)
	}

	// Admin blocks the row (status=0).
	if err := db.Exec(`UPDATE user_pm SET status = 0 WHERE id = 1`).Error; err != nil {
		t.Fatalf("block row: %v", err)
	}

	if got, _ := svc.Conversations(ctx, 1, 1, 10); got.Total != 0 {
		t.Fatalf("A Conversations after block = %d, want 0", got.Total)
	}
	if got, _ := svc.Conversations(ctx, 2, 1, 10); got.Total != 0 {
		t.Fatalf("B Conversations after block = %d, want 0", got.Total)
	}
	if got, _ := svc.UnreadCount(ctx, 2); got != 0 {
		t.Fatalf("B UnreadCount after block = %d, want 0", got)
	}
}

// TestGormStoreMarkReadFiltered verifies MarkRead's v11 WHERE clause over the
// real adapter: only unread, not-deleted-by-recipient rows are flipped.
func TestGormStoreMarkReadFiltered(t *testing.T) {
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)
	seedUser(t, db, 2, true)
	seedMessage(t, db, msg(1, 1, 2, StatusNormal, false, false, false)) // unread, not deleted
	seedMessage(t, db, msg(2, 1, 2, StatusNormal, false, false, true))  // unread, recipient deleted
	seedMessage(t, db, msg(3, 1, 2, StatusNormal, true, false, false))  // already read
	svc := New(store)

	n, err := svc.MarkRead(ctx, 2, 1)
	if err != nil {
		t.Fatalf("MarkRead error = %v", err)
	}
	if n != 1 {
		t.Fatalf("MarkRead changed = %d, want 1", n)
	}
	rows := readPMRows(t, db)
	if rows[0].IsRead != 1 || rows[1].IsRead != 0 || rows[2].IsRead != 1 {
		t.Fatalf("after MarkRead rows = %+v, want msg1 read, msg2 untouched, msg3 already read", rows)
	}
}

// TestGormStoreBlockIdempotent verifies the composite-key duplicate insert:
// three Block calls keep exactly one user_block row (v11
// `duplicate(['created_at'])->insert`).
func TestGormStoreBlockIdempotent(t *testing.T) {
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)
	seedUser(t, db, 2, true)
	svc := newTestSvc(store, newMemFollow(), defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	for i := 0; i < 3; i++ {
		if err := svc.Block(ctx, 1, 2); err != nil {
			t.Fatalf("Block #%d error = %v", i, err)
		}
	}
	rows := readBlockRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("user_block rows after 3 blocks = %+v, want exactly 1", rows)
	}
	if rows[0].BlockerID != 1 || rows[0].BlockedID != 2 {
		t.Fatalf("user_block row = %+v, want (1,2)", rows[0])
	}
	if rows[0].CreatedAt == "" {
		t.Fatalf("user_block created_at must be persisted")
	}
}

// TestGormStoreBlockRefreshesCreatedAt pins the idempotent-insert semantics:
// re-blocking an existing row refreshes created_at instead of inserting a
// second row. The comparison parses created_at into time.Time (the SQLite
// driver re-formats the DATETIME column, so string equality against the seed
// literal is meaningless) and asserts the refreshed value is strictly later
// than the year-2000 seed — the wave-10 S1103 P2.
func TestGormStoreBlockRefreshesCreatedAt(t *testing.T) {
	setCreatedAtLoc(t, time.UTC)
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)
	seedUser(t, db, 2, true)
	const seed = "2000-01-01 00:00:00"
	if err := db.Exec(`INSERT INTO user_block (blocker_id, blocked_id, created_at) VALUES (1, 2, ?)`, seed).Error; err != nil {
		t.Fatalf("seed block: %v", err)
	}

	if err := store.InsertBlock(ctx, 1, 2); err != nil {
		t.Fatalf("InsertBlock error = %v", err)
	}

	rows := readBlockRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("user_block rows = %+v, want exactly 1", rows)
	}
	seedTime := parseCreatedAt(seed)
	gotTime := parseCreatedAt(rows[0].CreatedAt)
	if gotTime.IsZero() {
		t.Fatalf("created_at after re-block = %q, want a parseable timestamp", rows[0].CreatedAt)
	}
	if !gotTime.After(seedTime) {
		t.Fatalf("created_at not refreshed: seed %v, got %v (%q)", seedTime, gotTime, rows[0].CreatedAt)
	}
}

// TestGormStoreSendPersistsAndVisibility drives the full send path over the
// GORM adapter and then the delete/visibility path over the same Store: a
// mutual send persists exactly one user_pm row (status=1, unread, both flags 0),
// then the recipient deletes and their side disappears while the sender's side
// stays visible.
func TestGormStoreSendPersistsAndVisibility(t *testing.T) {
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)
	seedUser(t, db, 2, true)
	follow := newMemFollow()
	follow.setMutual(1, 2)
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	got, err := svc.Send(ctx, 1, 2, "Alice", "hello", "127.0.0.1")
	if err != nil {
		t.Fatalf("Send error = %v", err)
	}
	if got.ID != 1 || got.FromUID != 1 || got.ToUID != 2 || got.Content != "hello" || got.IsRead {
		t.Fatalf("Send result = %+v, want id=1 from=1 to=2 content=hello is_read=false", got)
	}

	rows := readPMRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("user_pm rows = %+v, want exactly 1", rows)
	}
	if rows[0].FromUID != 1 || rows[0].ToUID != 2 || rows[0].Content != "hello" ||
		rows[0].IP != "127.0.0.1" || rows[0].Status != int8(StatusNormal) ||
		rows[0].IsRead != 0 || rows[0].DeletedByFrom != 0 || rows[0].DeletedByTo != 0 {
		t.Fatalf("persisted user_pm row = %+v", rows[0])
	}
	if rows[0].CreatedAt == "" {
		t.Fatal("persisted created_at must be set")
	}

	// Recipient deletes their side through the read/delete adapter.
	del := New(store)
	if err := del.DeleteConversation(ctx, 2, 1); err != nil {
		t.Fatalf("DeleteConversation(B) error = %v", err)
	}
	if got, _ := del.Messages(ctx, 2, 1, 1, 10); got.Total != 0 {
		t.Fatalf("B Messages after delete = %d, want 0", got.Total)
	}
	if got, _ := del.Messages(ctx, 1, 2, 1, 10); got.Total != 1 {
		t.Fatalf("A Messages after delete = %d, want 1", got.Total)
	}
}

// TestGormStoreInsertMessageTruncatesToSeconds pins the send-side P2: the
// persisted created_at holds second precision, so InsertMessage returns the
// re-read (truncated) time — not the caller's nanosecond-bearing value — and a
// subsequent ListForUser read matches it exactly. createdAtLoc is pinned to UTC
// so the write/read locations agree (the SQLite driver scans the DATETIME
// column as UTC).
func TestGormStoreInsertMessageTruncatesToSeconds(t *testing.T) {
	setCreatedAtLoc(t, time.UTC)
	ctx := context.Background()
	store, _ := newGormStore(t)

	in := &Message{
		FromUID:   1,
		ToUID:     2,
		Content:   "hi",
		Status:    StatusNormal,
		CreatedAt: time.Date(2026, 12, 16, 4, 23, 35, 123456789, time.UTC),
	}
	got, err := store.InsertMessage(ctx, in)
	if err != nil {
		t.Fatalf("InsertMessage error = %v", err)
	}
	if got.ID == 0 {
		t.Fatal("InsertMessage id = 0, want assigned")
	}
	if got.CreatedAt.Nanosecond() != 0 {
		t.Fatalf("InsertMessage CreatedAt = %v, want second precision", got.CreatedAt)
	}

	rows, err := store.ListForUser(ctx, 1)
	if err != nil {
		t.Fatalf("ListForUser error = %v", err)
	}
	if len(rows) != 1 || !rows[0].CreatedAt.Equal(got.CreatedAt) {
		t.Fatalf("read-back CreatedAt = %+v, want equal to SendResult %v", rows, got.CreatedAt)
	}
}

// TestGormStoreInsertMessageCreatedAtMatchesProductionReadNonUTC is the wave-10
// S1103 P1 regression at the adapter level: under a non-UTC createdAtLoc
// (mirroring production loc=Local with a non-UTC server), InsertMessage must
// return the same instant a subsequent parseTime=true read yields — the bare
// v11 wall clock written by fromMessage, interpreted in createdAtLoc, must
// equal the RFC3339-with-offset text the production dialector produces.
func TestGormStoreInsertMessageCreatedAtMatchesProductionReadNonUTC(t *testing.T) {
	loc := time.FixedZone("test", 8*3600)
	setCreatedAtLoc(t, loc)
	ctx := context.Background()
	store, _ := newGormStore(t)

	in := &Message{
		FromUID:   1,
		ToUID:     2,
		Content:   "hi",
		Status:    StatusNormal,
		CreatedAt: time.Date(2026, 12, 16, 15, 42, 0, 123456789, loc),
	}
	got, err := store.InsertMessage(ctx, in)
	if err != nil {
		t.Fatalf("InsertMessage error = %v", err)
	}
	want := time.Date(2026, 12, 16, 15, 42, 0, 0, loc)
	if !got.CreatedAt.Equal(want) {
		t.Fatalf("InsertMessage CreatedAt = %v, want %v (second-truncated local instant)", got.CreatedAt, want)
	}
	// The production parseTime=true read returns the DATETIME re-formatted with
	// the local offset; it must resolve to the same instant as the return value.
	if !parseCreatedAt("2026-12-16T15:42:00+08:00").Equal(got.CreatedAt) {
		t.Fatalf("production read %v != InsertMessage return %v", parseCreatedAt("2026-12-16T15:42:00+08:00"), got.CreatedAt)
	}
}

// TestGormStoreUnblockIdempotent verifies DeleteBlock over the real adapter: a
// block→unblock cycle removes the row and a second unblock is a no-op success.
func TestGormStoreUnblockIdempotent(t *testing.T) {
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)
	seedUser(t, db, 2, true)
	svc := newTestSvc(store, newMemFollow(), defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	if err := svc.Block(ctx, 1, 2); err != nil {
		t.Fatalf("Block error = %v", err)
	}
	if err := svc.Unblock(ctx, 1, 2); err != nil {
		t.Fatalf("Unblock error = %v", err)
	}
	if err := svc.Unblock(ctx, 1, 2); err != nil {
		t.Fatalf("second Unblock error = %v", err)
	}
	if rows := readBlockRows(t, db); len(rows) != 0 {
		t.Fatalf("user_block rows after unblock = %+v, want 0", rows)
	}
}

// TestGormStoreSendBlocked verifies the block gate reads the real user_block
// table: a recipient who blocked the sender gets pm_blocked and nothing is
// written.
func TestGormStoreSendBlocked(t *testing.T) {
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)
	seedUser(t, db, 2, true)
	follow := newMemFollow()
	follow.setMutual(1, 2)
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	if err := store.InsertBlock(ctx, 2, 1); err != nil { // 2 blocks 1
		t.Fatalf("InsertBlock error = %v", err)
	}

	_, err := svc.Send(ctx, 1, 2, "Alice", "hello", "127.0.0.1")
	wantCode(t, err, CodePmBlocked)
	if rows := readPMRows(t, db); len(rows) != 0 {
		t.Fatalf("user_pm rows = %+v, want 0", rows)
	}
}

// TestGormStoreLookupUserAndSettings verifies the user projection and the
// pm_allow_stranger write over the real adapter.
func TestGormStoreLookupUserAndSettings(t *testing.T) {
	ctx := context.Background()
	store, db := newGormStore(t)
	seedUser(t, db, 1, true)

	exists, allow, err := store.LookupUser(ctx, 1)
	if err != nil || !exists || !allow {
		t.Fatalf("LookupUser(1) = (%v, %v, %v), want (true, true, nil)", exists, allow, err)
	}

	exists, _, err = store.LookupUser(ctx, 99)
	if err != nil || exists {
		t.Fatalf("LookupUser(99) = (%v, %v), want (false, nil)", exists, err)
	}

	if err := store.SetAllowStranger(ctx, 1, false); err != nil {
		t.Fatalf("SetAllowStranger error = %v", err)
	}
	_, allow, err = store.LookupUser(ctx, 1)
	if err != nil || allow {
		t.Fatalf("LookupUser(1) after SetAllowStranger(false) = allow %v, err %v; want false, nil", allow, err)
	}
}
