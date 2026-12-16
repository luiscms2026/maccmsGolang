// Regression tests for the GORM Repository adapter (store.go): the real
// chatroom.Service is driven over the real SQLite-backed Store against the
// actual chat_message / chat_mute / user tables, replacing the in-memory
// fixture of chatroom_test.go with the persistence boundary the package
// declared as 待联调. Only synthetic data in t.TempDir() is used.
package chatroom

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// chatroomSchema is the minimal synthetic SQLite schema mirroring the v11
// migrations this slice touches: 20260910000011_create_social_tables.php
// (chat_message) and 20260917000001/00002 (chat_mute + action). Only the
// columns the adapter reads/writes are present.
var chatroomSchema = []string{
	`CREATE TABLE user (id INTEGER PRIMARY KEY)`,
	`CREATE TABLE chat_message (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		vod_id INTEGER NOT NULL DEFAULT 0,
		user_id INTEGER NOT NULL DEFAULT 0,
		user_name TEXT NOT NULL DEFAULT '',
		content TEXT NOT NULL DEFAULT '',
		ip TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 1,
		report INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME
	)`,
	`CREATE TABLE chat_mute (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL,
		action TEXT NOT NULL DEFAULT 'mute',
		admin_id INTEGER NOT NULL DEFAULT 0,
		minutes INTEGER NOT NULL,
		expires_at DATETIME NOT NULL,
		created_at DATETIME
	)`,
}

// newGormChatroom opens a temp-file SQLite database, creates the minimal
// tables, seeds the given members, and returns the real Service wired to the
// GORM Store plus the in-memory cache / recording broadcaster / logger fixtures
// defined in chatroom_test.go.
func newGormChatroom(t *testing.T, users ...int64) (*Service, *gorm.DB, *memCache, *recordingBroadcaster) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "chatroom.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	for _, ddl := range chatroomSchema {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	for _, u := range users {
		if err := db.Exec(`INSERT INTO user (id) VALUES (?)`, u).Error; err != nil {
			t.Fatalf("seed user %d: %v", u, err)
		}
	}

	cache := newMemCache()
	broadcast := &recordingBroadcaster{}
	logger := &recordingLogger{}
	cfg := func() Config {
		return Config{Enabled: true, Login: true, MaxLength: 500, HistoryLimitDefault: 50, HistoryLimitMax: 100, MuteDefaultMinutes: 60}
	}
	svc := New(NewStore(db), cache, broadcast, logger, cfg)
	svc.now = fixedNow
	return svc, db, cache, broadcast
}

// seedChatRows inserts chat_message rows directly (bypassing the service) so
// pull assertions exercise the adapter's ListAfter/ListLatest over a known set.
// An empty CreatedAt is inserted as NULL (the column is nullable in the v11
// migration).
func seedChatRows(t *testing.T, db *gorm.DB, rows ...Message) {
	t.Helper()
	for _, r := range rows {
		var createdAt any // nil → NULL
		if r.CreatedAt != "" {
			createdAt = r.CreatedAt
		}
		if err := db.Exec(
			`INSERT INTO chat_message (id, vod_id, user_id, user_name, content, ip, status, report, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ID, r.VodID, r.UserID, r.UserName, r.Content, r.IP, int8(r.Status), r.Report, createdAt,
		).Error; err != nil {
			t.Fatalf("seed chat_message %d: %v", r.ID, err)
		}
	}
}

// readChatRows loads the persisted chat_message rows in id order as domain
// Messages (so assertions see the v11 "Y-m-d H:i:s" created_at string).
func readChatRows(t *testing.T, db *gorm.DB) []Message {
	t.Helper()
	var rows []chatMessageRow
	if err := db.Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatalf("read chat_message: %v", err)
	}
	return toMessages(rows)
}

// readMuteRows loads the persisted chat_mute ledger rows in id order as domain
// MuteRows (so assertions see the v11 "Y-m-d H:i:s" datetime strings).
func readMuteRows(t *testing.T, db *gorm.DB) []MuteRow {
	t.Helper()
	var rows []chatMuteRow
	if err := db.Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatalf("read chat_mute: %v", err)
	}
	out := make([]MuteRow, len(rows))
	for i := range rows {
		out[i] = toMuteRow(&rows[i])
	}
	return out
}

// TestGormStoreSendPersistsRow drives Service.Send over the real SQLite Store:
// a member send persists exactly one chat_message row with status=1 (no
// pre-submit review), the public DTO carries the assigned id, and the publish
// is recorded.
func TestGormStoreSendPersistsRow(t *testing.T) {
	svc, db, _, broadcast := newGormChatroom(t, 1)
	viewer := &Viewer{ID: 1, Name: "alice", NickName: "爱丽丝"}

	dto, err := svc.Send(context.Background(), viewer, "10.0.0.1", SendRequest{VodID: 42, Content: "你好"})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if dto.ID != 1 || dto.UserID != 1 || dto.UserName != "爱丽丝" || dto.Content != "你好" {
		t.Fatalf("Send() DTO = %+v", dto)
	}

	rows := readChatRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("chat_message rows = %+v, want exactly 1", rows)
	}
	if rows[0].Status != StatusNormal || rows[0].VodID != 42 || rows[0].UserID != 1 || rows[0].Content != "你好" {
		t.Fatalf("stored row = %+v, want status=1 vod=42 user=1 content=你好", rows[0])
	}
	if rows[0].CreatedAt != "2026-12-15 22:00:00" {
		t.Fatalf("stored created_at = %q, want the service now() value", rows[0].CreatedAt)
	}

	if calls := broadcast.snapshot(); len(calls) != 1 || calls[0].vodID != 42 || calls[0].msg.ID != 1 {
		t.Fatalf("publish calls = %+v, want one chat.message_created for room 42", calls)
	}
}

// TestGormStorePullIncremental drives Pull(after_id>0) over the SQLite Store:
// id>after_id ascending, no duplicates, no omissions, and status=0 rows never
// returned.
func TestGormStorePullIncremental(t *testing.T) {
	svc, db, _, _ := newGormChatroom(t, 1)
	seedChatRows(t, db,
		Message{ID: 1, VodID: 42, UserID: 1, UserName: "a", Content: "1", Status: StatusNormal},
		Message{ID: 2, VodID: 42, UserID: 1, UserName: "a", Content: "2", Status: StatusNormal},
		Message{ID: 3, VodID: 42, UserID: 1, UserName: "a", Content: "3", Status: StatusBlocked},
		Message{ID: 4, VodID: 42, UserID: 1, UserName: "a", Content: "4", Status: StatusNormal},
		Message{ID: 5, VodID: 42, UserID: 1, UserName: "a", Content: "5", Status: StatusNormal},
		Message{ID: 6, VodID: 7, UserID: 1, UserName: "a", Content: "other room", Status: StatusNormal},
	)

	got, err := svc.Pull(context.Background(), 42, 2, 100)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	var ids []int64
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	want := []int64{4, 5}
	if len(ids) != len(want) {
		t.Fatalf("Pull ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("Pull ids = %v, want %v (blocked id=3 and other-room id=6 excluded)", ids, want)
		}
	}
}

// TestGormStorePullFirstLoadLatestAscending drives Pull(after_id=0) over the
// SQLite Store: the latest N status=1 rows flipped back to ascending (v10 issue
// #818), blocked rows excluded.
func TestGormStorePullFirstLoadLatestAscending(t *testing.T) {
	svc, db, _, _ := newGormChatroom(t, 1)
	for i := 1; i <= 10; i++ {
		st := StatusNormal
		if i == 7 {
			st = StatusBlocked
		}
		seedChatRows(t, db, Message{ID: int64(i), VodID: 42, UserID: 1, UserName: "a", Content: "m", Status: st})
	}

	got, err := svc.Pull(context.Background(), 42, 0, 3)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	if len(got) != 3 || got[0].ID != 8 || got[1].ID != 9 || got[2].ID != 10 {
		t.Fatalf("Pull(after=0, limit=3) ids = %+v, want [8 9 10]", got)
	}
}

// TestGormStoreMuteAuthorityAndAppendOnlyLedger is the positive-example anchor
// over the real Store: Mute sets the (cache) authority and appends exactly one
// action='mute' ledger row; the authority is what rejects a subsequent Send
// (not the table); Unmute deletes the authority and appends an action='unmute'
// row, leaving the earlier mute row untouched (two rows total, never updated or
// deleted).
func TestGormStoreMuteAuthorityAndAppendOnlyLedger(t *testing.T) {
	svc, db, cache, _ := newGormChatroom(t, 1)

	dto, err := svc.Mute(context.Background(), 1, 9, 10)
	if err != nil {
		t.Fatalf("Mute() error = %v", err)
	}
	if dto.ID != 1 || dto.Minutes != 10 || dto.ExpiresAt != "2026-12-15 22:10:00" {
		t.Fatalf("Mute() DTO = %+v", dto)
	}
	if !cache.mutedNow(1) {
		t.Fatal("authority key must be set after Mute")
	}
	if ttl := cache.ttlOf(1); ttl != 600 {
		t.Fatalf("mute TTL = %d, want 600 (10*60)", ttl)
	}

	// The authority (cache), not the ledger table, is what gates Send.
	if _, err := svc.Send(context.Background(), &Viewer{ID: 1, Name: "alice"}, "10.0.0.1", SendRequest{VodID: 42, Content: "hi"}); Code(err) != CodeChatroomMuted {
		t.Fatalf("Send(muted) code = %q, want %q (err=%v)", Code(err), CodeChatroomMuted, err)
	}

	rows := readMuteRows(t, db)
	if len(rows) != 1 || rows[0].Action != ActionMute || rows[0].UserID != 1 || rows[0].AdminID != 9 || rows[0].Minutes != 10 {
		t.Fatalf("chat_mute ledger = %+v, want exactly one action=mute row", rows)
	}

	if _, err := svc.Unmute(context.Background(), 1, 9); err != nil {
		t.Fatalf("Unmute() error = %v", err)
	}
	if cache.mutedNow(1) {
		t.Fatal("authority key must be deleted after Unmute")
	}

	rows = readMuteRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("chat_mute ledger has %d rows, want exactly 2 (append-only)", len(rows))
	}
	if rows[0].Action != ActionMute || rows[0].Minutes != 10 {
		t.Fatalf("first ledger row = %+v, want the untouched action=mute row", rows[0])
	}
	if rows[1].Action != ActionUnmute || rows[1].Minutes != 0 || rows[1].ExpiresAt != rows[1].CreatedAt {
		t.Fatalf("second ledger row = %+v, want action=unmute with minutes=0 and expires_at=created_at", rows[1])
	}
}

// TestGormStoreMuteUnknownUser exercises the GORM UserExists through
// Service.Mute: a missing member maps to not_found and writes nothing.
func TestGormStoreMuteUnknownUser(t *testing.T) {
	svc, db, _, _ := newGormChatroom(t, 1)

	if _, err := svc.Mute(context.Background(), 999, 9, 10); Code(err) != CodeNotFound {
		t.Fatalf("Mute(missing) code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
	if rows := readMuteRows(t, db); len(rows) != 0 {
		t.Fatalf("unknown-user mute wrote ledger = %+v, want none", rows)
	}
}
