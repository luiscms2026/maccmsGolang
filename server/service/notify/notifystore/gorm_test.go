package notifystore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/admin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/inbox"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/message"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 migration
// (database/migrations/20260910000010_create_notify_tables.php) column shapes:
// notify.id bigint identity, notify.user_id unsigned default 0, notify.is_read
// tinyint, notify_read composite primary key (user_id, notify_id), and
// push_queue status/counter/cursor columns. The adapter never AutoMigrates; the
// schema here is test-owned.
var schemaDDL = []string{
	`CREATE TABLE notify (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		type TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL DEFAULT '',
		content TEXT,
		is_read INTEGER NOT NULL DEFAULT 0,
		link TEXT NOT NULL DEFAULT '',
		created_at TEXT
	)`,
	`CREATE INDEX idx_user_read ON notify (user_id, is_read, created_at)`,
	`CREATE INDEX idx_type_time ON notify (type, created_at)`,
	`CREATE TABLE notify_read (
		user_id INTEGER NOT NULL,
		notify_id INTEGER NOT NULL,
		read_at TEXT,
		PRIMARY KEY (user_id, notify_id)
	)`,
	`CREATE INDEX idx_notify ON notify_read (notify_id)`,
	`CREATE TABLE push_queue (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		title TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL DEFAULT '',
		url TEXT NOT NULL DEFAULT '',
		icon TEXT NOT NULL DEFAULT '',
		sent INTEGER NOT NULL DEFAULT 0,
		failed INTEGER NOT NULL DEFAULT 0,
		last_id INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE INDEX idx_status ON push_queue (status)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "notify.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func ctx() context.Context { return context.Background() }

// seedNotifyRow inserts one notify row with an explicit id (admin-slice
// fixtures use deterministic ids/created_at for order assertions).
func seedNotifyRow(t *testing.T, db *gorm.DB, id, userID int64, typ, title, link, createdAt string, isRead bool) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO notify (id, user_id, type, title, content, is_read, link, created_at) VALUES (?, ?, ?, ?, '', ?, ?, ?)",
		id, userID, typ, title, boolToInt8(isRead), link, createdAt,
	).Error; err != nil {
		t.Fatalf("seed notify %d: %v", id, err)
	}
}

func seedRead(t *testing.T, db *gorm.DB, userID, notifyID int64, readAt string) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO notify_read (user_id, notify_id, read_at) VALUES (?, ?, ?)",
		userID, notifyID, readAt,
	).Error; err != nil {
		t.Fatalf("seed read (%d,%d): %v", userID, notifyID, err)
	}
}

func countRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM " + table).Row().Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// grantAuthorizer grants every permission (the admin slice's authorization
// boundary is unit-tested in its own package; here we exercise the GORM store).
type grantAuthorizer struct{}

func (grantAuthorizer) Assert(context.Context, admin.Permission) error { return nil }

// ——— G01：广播不写人头副本，单会员已读不影响其余人 ———

func TestG01BroadcastSingleRowVisibleToAllAndIndependentRead(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	msgSvc := message.New(store, message.NewFixedWindowLimiter(time.Now))
	inboxSvc := inbox.New(store, inbox.NewMemoryCache(), inbox.Config{})

	const memberCount = 50
	id, err := msgSvc.Broadcast(ctx(), 1, "announce", "系统公告", "全体会员请注意", "/news/1", false)
	if err != nil {
		t.Fatalf("Broadcast: %v", err)
	}
	if id <= 0 {
		t.Fatalf("Broadcast id = %d, want > 0", id)
	}

	// 广播只落 1 行，user_id=0，绝不按 50 人展开。
	if n := countRows(t, db, "notify"); n != 1 {
		t.Fatalf("notify 行数 = %d, want 1（50 会员不是 50 份正文）", n)
	}
	var uid, isRead int64
	if err := db.Raw("SELECT user_id, is_read FROM notify WHERE id = ?", id).Row().Scan(&uid, &isRead); err != nil {
		t.Fatalf("read notify row: %v", err)
	}
	if uid != 0 || isRead != 0 {
		t.Fatalf("broadcast user_id/is_read = %d/%d, want 0/0", uid, isRead)
	}

	// 50 人各自可见，未读数各为 1。
	for uid := int64(1); uid <= memberCount; uid++ {
		unread, err := inboxSvc.UnreadCount(ctx(), uid)
		if err != nil {
			t.Fatalf("UnreadCount(%d): %v", uid, err)
		}
		if unread != 1 {
			t.Fatalf("UnreadCount(%d) = %d, want 1", uid, unread)
		}
		page, err := inboxSvc.List(ctx(), uid, inbox.ListQuery{Page: 1, PerPage: 100})
		if err != nil {
			t.Fatalf("List(%d): %v", uid, err)
		}
		if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != id {
			t.Fatalf("List(%d) = total %d items %d, want 1/1/id %d", uid, page.Total, len(page.Items), id)
		}
	}

	// 会员 1 标记已读只影响自己；其余 49 人未读不变。
	if err := inboxSvc.MarkRead(ctx(), 1, id); err != nil {
		t.Fatalf("MarkRead(1): %v", err)
	}
	if unread, _ := inboxSvc.UnreadCount(ctx(), 1); unread != 0 {
		t.Fatalf("UnreadCount(1) after mark = %d, want 0", unread)
	}
	for uid := int64(2); uid <= memberCount; uid++ {
		if unread, _ := inboxSvc.UnreadCount(ctx(), uid); unread != 1 {
			t.Fatalf("UnreadCount(%d) after member 1 read = %d, want 1（已读相互独立）", uid, unread)
		}
	}
	// notify 仍 1 行，notify_read 仅 1 行（会员 1 的已读标记）。
	if n := countRows(t, db, "notify"); n != 1 {
		t.Fatalf("notify 行数 = %d, want 1", n)
	}
	if n := countRows(t, db, "notify_read"); n != 1 {
		t.Fatalf("notify_read 行数 = %d, want 1", n)
	}
}

// ——— G02：未登记 type 不落库（校验先于写） ———

func TestG02UnregisteredTypeNoWrite(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	msgSvc := message.New(store, message.NewFixedWindowLimiter(time.Now))

	// 广播：未登记短名。
	for _, typ := range []string{"system.broadcast", "comment.reply", "unknown", ""} {
		if _, err := msgSvc.Broadcast(ctx(), 1, typ, "标题", "内容", "", false); message.Code(err) != message.CodeNotifyTypeInvalid {
			t.Fatalf("Broadcast(%q) code = %q, want notify_type_invalid", typ, message.Code(err))
		}
	}
	if n := countRows(t, db, "notify"); n != 0 {
		t.Fatalf("未登记广播后 notify 行数 = %d, want 0", n)
	}

	// 定向：未登记全名。
	for _, typ := range []string{"announce", "activity", "unknown.type", ""} {
		if _, err := msgSvc.Send(ctx(), 1, 10, typ, "标题", "内容", "", false); message.Code(err) != message.CodeNotifyTypeInvalid {
			t.Fatalf("Send(%q) code = %q, want notify_type_invalid", typ, message.Code(err))
		}
	}
	if n := countRows(t, db, "notify"); n != 0 {
		t.Fatalf("未登记定向后 notify 行数 = %d, want 0", n)
	}
}

// ——— EnqueuePush：also_push 广播落 push_queue status=0（零网络） ———

func TestEnqueuePushPendingZeroNetwork(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	msgSvc := message.New(store, message.NewFixedWindowLimiter(time.Now))

	if _, err := msgSvc.Broadcast(ctx(), 1, "announce", "推送标题", "正文", "/news/1", true); err != nil {
		t.Fatalf("Broadcast(also_push): %v", err)
	}

	var title, body, url string
	var status, sent, failed, lastID int64
	if err := db.Raw(
		"SELECT title, body, url, status, sent, failed, last_id FROM push_queue",
	).Row().Scan(&title, &body, &url, &status, &sent, &failed, &lastID); err != nil {
		t.Fatalf("read push_queue: %v", err)
	}
	if status != 0 || sent != 0 || failed != 0 || lastID != 0 {
		t.Fatalf("push status/sent/failed/last_id = %d/%d/%d/%d, want 0/0/0/0", status, sent, failed, lastID)
	}
	if title != "推送标题" || url != "/news/1" {
		t.Fatalf("push title/url = %q/%q, want 推送标题//news/1", title, url)
	}
	if countRows(t, db, "push_queue") != 1 {
		t.Fatalf("push_queue 行数 = %d, want 1", countRows(t, db, "push_queue"))
	}
}

// ——— inbox：unread=1 用 NOT EXISTS 下推，HasReadRow 正确 ———

func TestBroadcastItemsUnreadOnlyNotExistsPushdown(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	// 两条广播：1 已读（会员 7 有 notify_read 行），2 未读。
	seedNotifyRow(t, db, 1, 0, "system.broadcast", "公告一", "", "2026-12-15 10:00:00", false)
	seedNotifyRow(t, db, 2, 0, "system.activity", "活动一", "", "2026-12-15 11:00:00", false)
	seedRead(t, db, 7, 1, "2026-12-15 12:00:00")

	// 全量：两条都返回，id 2 在前（created_at DESC），HasReadRow 正确。
	items, err := store.BroadcastItems(ctx(), 7, 10, false, nil)
	if err != nil {
		t.Fatalf("BroadcastItems: %v", err)
	}
	if len(items) != 2 || items[0].ID != 2 || items[1].ID != 1 {
		t.Fatalf("BroadcastItems order = %+v, want [2 1]", items)
	}
	if items[0].HasReadRow || !items[1].HasReadRow {
		t.Fatalf("HasReadRow = %t/%t, want false/true for ids 2/1", items[0].HasReadRow, items[1].HasReadRow)
	}

	// unread=1：只返回 id 2（NOT EXISTS 下推，不是取回后跳过）。
	items, err = store.BroadcastItems(ctx(), 7, 10, true, nil)
	if err != nil {
		t.Fatalf("BroadcastItems(unread): %v", err)
	}
	if len(items) != 1 || items[0].ID != 2 {
		t.Fatalf("BroadcastItems(unread) = %+v, want only id 2", items)
	}
	cnt, err := store.BroadcastCount(ctx(), 7, true, nil)
	if err != nil || cnt != 1 {
		t.Fatalf("BroadcastCount(unread) = %d (err=%v), want 1", cnt, err)
	}

	// 另一会员 8 没读过任何广播：unread 两条都可见。
	items, err = store.BroadcastItems(ctx(), 8, 10, true, nil)
	if err != nil || len(items) != 2 {
		t.Fatalf("BroadcastItems(member 8 unread) = %d (err=%v), want 2", len(items), err)
	}
}

func TestTargetedItemsAndTypeFilter(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	seedNotifyRow(t, db, 1, 7, "comment.reply", "回复", "", "2026-12-15 10:00:00", false)
	seedNotifyRow(t, db, 2, 7, "trade.order", "订单", "", "2026-12-15 11:00:00", false)
	seedNotifyRow(t, db, 3, 8, "comment.reply", "他人", "", "2026-12-15 12:00:00", false)

	items, err := store.TargetedItems(ctx(), 7, 10, false, nil)
	if err != nil || len(items) != 2 {
		t.Fatalf("TargetedItems(7) = %d (err=%v), want 2", len(items), err)
	}
	if items[0].ID != 2 || items[1].ID != 1 {
		t.Fatalf("TargetedItems order = %+v, want [2 1]", items)
	}
	for _, it := range items {
		if it.HasReadRow {
			t.Fatalf("targeted row must never carry HasReadRow: %+v", it)
		}
	}

	// type 过滤精确匹配。
	items, err = store.TargetedItems(ctx(), 7, 10, false, []string{"comment.reply"})
	if err != nil || len(items) != 1 || items[0].ID != 1 {
		t.Fatalf("TargetedItems(type) = %+v (err=%v), want only id 1", items, err)
	}
	cnt, err := store.TargetedCount(ctx(), 7, false, []string{"comment.reply"})
	if err != nil || cnt != 1 {
		t.Fatalf("TargetedCount(type) = %d (err=%v), want 1", cnt, err)
	}
}

// ——— readstate：NOT EXISTS 未读计数 + 幂等 upsert + MarkAllRead ———

func TestReadStateUnreadCountAndIdempotentUpsert(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	svc := readstate.New(store)

	seedNotifyRow(t, db, 1, 0, "system.broadcast", "广播", "", "2026-12-15 10:00:00", false)
	seedNotifyRow(t, db, 2, 7, "comment.reply", "定向", "", "2026-12-15 10:00:00", false)

	// 未读：广播 1 + 定向 1 = 2。
	if unread, err := svc.UnreadCount(ctx(), 7); err != nil || unread != 2 {
		t.Fatalf("UnreadCount(7) = %d (err=%v), want 2", unread, err)
	}

	// 标记广播已读：upsert notify_read，幂等（重复调用不增行、刷新 read_at）。
	if err := svc.MarkRead(ctx(), 7, 1); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if err := svc.MarkRead(ctx(), 7, 1); err != nil {
		t.Fatalf("MarkRead replay: %v", err)
	}
	if n := countRows(t, db, "notify_read"); n != 1 {
		t.Fatalf("notify_read 行数 = %d, want 1（复合 PK 幂等）", n)
	}
	if unread, _ := svc.UnreadCount(ctx(), 7); unread != 1 {
		t.Fatalf("UnreadCount after read = %d, want 1 (定向仍未读)", unread)
	}

	// 标记定向已读。
	if err := svc.MarkRead(ctx(), 7, 2); err != nil {
		t.Fatalf("MarkRead targeted: %v", err)
	}
	if unread, _ := svc.UnreadCount(ctx(), 7); unread != 0 {
		t.Fatalf("UnreadCount = %d, want 0", unread)
	}
}

func TestMarkAllReadIdempotentBatch(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	svc := readstate.New(store)

	seedNotifyRow(t, db, 1, 0, "system.broadcast", "广播1", "", "2026-12-15 10:00:00", false)
	seedNotifyRow(t, db, 2, 0, "system.activity", "广播2", "", "2026-12-15 11:00:00", false)
	seedNotifyRow(t, db, 3, 7, "comment.reply", "定向", "", "2026-12-15 12:00:00", false)

	if err := svc.MarkAllRead(ctx(), 7); err != nil {
		t.Fatalf("MarkAllRead: %v", err)
	}
	// 定向 is_read=1；广播各自一行 notify_read。
	if unread, _ := svc.UnreadCount(ctx(), 7); unread != 0 {
		t.Fatalf("UnreadCount after MarkAllRead = %d, want 0", unread)
	}
	var targetedIsRead int64
	if err := db.Raw("SELECT is_read FROM notify WHERE id = 3").Row().Scan(&targetedIsRead); err != nil || targetedIsRead != 1 {
		t.Fatalf("targeted is_read = %d (err=%v), want 1", targetedIsRead, err)
	}
	if n := countRows(t, db, "notify_read"); n != 2 {
		t.Fatalf("notify_read 行数 = %d, want 2", n)
	}

	// 重复调用幂等：不产生重复行。
	if err := svc.MarkAllRead(ctx(), 7); err != nil {
		t.Fatalf("MarkAllRead replay: %v", err)
	}
	if n := countRows(t, db, "notify_read"); n != 2 {
		t.Fatalf("notify_read after replay = %d, want 2", n)
	}
}

func TestUnreadBroadcastIDsAscendingAndFindAccessible(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)

	seedNotifyRow(t, db, 10, 0, "system.broadcast", "b", "", "2026-12-15 10:00:00", false)
	seedNotifyRow(t, db, 3, 0, "system.broadcast", "a", "", "2026-12-15 10:00:00", false)
	seedNotifyRow(t, db, 20, 7, "comment.reply", "定向", "", "2026-12-15 10:00:00", false)
	seedRead(t, db, 7, 3, "2026-12-15 12:00:00")

	ids, err := store.UnreadBroadcastIDs(ctx(), 7)
	if err != nil {
		t.Fatalf("UnreadBroadcastIDs: %v", err)
	}
	// 广播 3 已读，只剩广播 10；定向 20 不计入广播。
	if len(ids) != 1 || ids[0] != 10 {
		t.Fatalf("UnreadBroadcastIDs = %v, want [10]", ids)
	}

	// FindAccessible：自己的定向、广播都可见；他人定向不可见；不存在不可见。
	if n, ok, _ := store.FindAccessible(ctx(), 7, 10); !ok || n.UserID != 0 {
		t.Fatalf("FindAccessible(7,10) = %+v/%t, want broadcast/true", n, ok)
	}
	if n, ok, _ := store.FindAccessible(ctx(), 7, 20); !ok || n.UserID != 7 {
		t.Fatalf("FindAccessible(7,20) = %+v/%t, want targeted/true", n, ok)
	}
	if _, ok, _ := store.FindAccessible(ctx(), 8, 20); ok {
		t.Fatalf("FindAccessible(8,20) = true, want false（他人定向不可见）")
	}
	if _, ok, _ := store.FindAccessible(ctx(), 7, 999); ok {
		t.Fatalf("FindAccessible(7,999) = true, want false（不存在）")
	}
}

// ——— admin：列表过滤/排序 + 删除级联 + 广播全删清孤儿 ———

func TestAdminListFiltersAndOrder(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	svc := admin.New(store, admin.NewMemoryCache(), grantAuthorizer{})

	seedNotifyRow(t, db, 1, 0, "system.broadcast", "系统公告", "", "2026-12-15 10:00:00", true)
	seedNotifyRow(t, db, 2, 0, "system.activity", "活动通知", "", "2026-12-15 11:00:00", false)
	seedNotifyRow(t, db, 3, 7, "comment.reply", "你有新回复", "", "2026-12-15 11:00:00", false)

	res, err := svc.AdminList(ctx(), admin.AdminListQuery{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("AdminList: %v", err)
	}
	if res.Total != 3 || len(res.Items) != 3 {
		t.Fatalf("AdminList = total %d items %d, want 3/3", res.Total, len(res.Items))
	}
	// created_at DESC, id DESC：11:00 里 id 3 > id 2，然后 10:00 的 id 1。
	if res.Items[0].ID != 3 || res.Items[1].ID != 2 || res.Items[2].ID != 1 {
		t.Fatalf("AdminList order = %+v, want [3 2 1]", res.Items)
	}

	// user_id=0 只筛广播。
	res, err = svc.AdminList(ctx(), admin.AdminListQuery{UserID: int64Ptr(0)})
	if err != nil || res.Total != 2 {
		t.Fatalf("user_id=0 filter = total %d (err=%v), want 2", res.Total, err)
	}

	// is_read=false。
	res, err = svc.AdminList(ctx(), admin.AdminListQuery{IsRead: boolPtr(false)})
	if err != nil || res.Total != 2 || res.Items[0].ID != 3 || res.Items[1].ID != 2 {
		t.Fatalf("is_read=false filter = %+v (err=%v), want ids [3 2]", res.Items, err)
	}

	// keyword 标题模糊。
	res, err = svc.AdminList(ctx(), admin.AdminListQuery{Keyword: "公告"})
	if err != nil || res.Total != 1 || res.Items[0].ID != 1 {
		t.Fatalf("keyword filter = %+v (err=%v), want only id 1", res.Items, err)
	}

	// type 精确。
	res, err = svc.AdminList(ctx(), admin.AdminListQuery{Type: "comment.reply"})
	if err != nil || res.Total != 1 || res.Items[0].ID != 3 {
		t.Fatalf("type filter = %+v (err=%v), want only id 3", res.Items, err)
	}
}

func TestAdminDeleteBroadcastCascadesNotifyRead(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	svc := admin.New(store, admin.NewMemoryCache(), grantAuthorizer{})

	seedNotifyRow(t, db, 1, 0, "system.broadcast", "公告", "", "2026-12-15 10:00:00", false)
	seedNotifyRow(t, db, 2, 0, "system.activity", "活动", "", "2026-12-15 11:00:00", false)
	seedRead(t, db, 7, 1, "2026-12-15 12:00:00")
	seedRead(t, db, 8, 1, "2026-12-15 12:00:00")
	seedRead(t, db, 8, 2, "2026-12-15 12:00:00") // 另一广播，不该被删

	deleted, err := svc.AdminDelete(ctx(), 1)
	if err != nil || deleted != 1 {
		t.Fatalf("AdminDelete = %d (err=%v), want 1", deleted, err)
	}
	if n := countRows(t, db, "notify"); n != 1 {
		t.Fatalf("notify 行数 = %d, want 1（只剩 id 2）", n)
	}
	// 广播 1 的 notify_read 被级联清，广播 2 的保留。
	var notifyID int64
	if err := db.Raw("SELECT notify_id FROM notify_read").Row().Scan(&notifyID); err != nil || notifyID != 2 {
		t.Fatalf("notify_read 残留 = %d (err=%v), want 2", notifyID, err)
	}
	if n := countRows(t, db, "notify_read"); n != 1 {
		t.Fatalf("notify_read 行数 = %d, want 1", n)
	}
}

func TestAdminDeleteTargetedDoesNotTouchReads(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	svc := admin.New(store, admin.NewMemoryCache(), grantAuthorizer{})

	seedNotifyRow(t, db, 5, 7, "comment.reply", "定向", "", "2026-12-15 10:00:00", false)
	seedRead(t, db, 7, 5, "2026-12-15 12:00:00") // 定向不会有 notify_read；此处验证删除不级联误删

	if _, err := svc.AdminDelete(ctx(), 5); err != nil {
		t.Fatalf("AdminDelete targeted: %v", err)
	}
	if n := countRows(t, db, "notify"); n != 0 {
		t.Fatalf("notify 行数 = %d, want 0", n)
	}
	// 定向删除不调用 DeleteReadsByNotify（见 admin 服务），notify_read 若存在也保留。
	if n := countRows(t, db, "notify_read"); n != 1 {
		t.Fatalf("notify_read 行数 = %d, want 1", n)
	}
}

// TestDeleteAllBroadcastsClearsOrphanReads 对应验收：DeleteAllBroadcasts 级联清
// notify_read，不产生孤儿行。
func TestDeleteAllBroadcastsClearsOrphanReads(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	svc := admin.New(store, admin.NewMemoryCache(), grantAuthorizer{})

	seedNotifyRow(t, db, 1, 0, "system.broadcast", "公告", "", "2026-12-15 10:00:00", false)
	seedNotifyRow(t, db, 2, 0, "system.activity", "活动", "", "2026-12-15 11:00:00", false)
	seedNotifyRow(t, db, 3, 7, "comment.reply", "定向", "", "2026-12-15 12:00:00", false)
	seedRead(t, db, 7, 1, "2026-12-15 12:00:00")
	seedRead(t, db, 8, 2, "2026-12-15 12:00:00")

	deleted, err := svc.AdminBatchDelete(ctx(), nil, true)
	if err != nil || deleted != 2 {
		t.Fatalf("AdminBatchDelete(all) = %d (err=%v), want 2", deleted, err)
	}
	// 广播全删、定向保留；notify_read 全清，无孤儿行。
	if n := countRows(t, db, "notify"); n != 1 {
		t.Fatalf("notify 行数 = %d, want 1（只剩定向 id 3）", n)
	}
	var uid, nid int64
	if err := db.Raw("SELECT user_id, id FROM notify").Row().Scan(&uid, &nid); err != nil || uid != 7 || nid != 3 {
		t.Fatalf("保留行 = %d/%d (err=%v), want user 7 / id 3", uid, nid, err)
	}
	if n := countRows(t, db, "notify_read"); n != 0 {
		t.Fatalf("notify_read 行数 = %d, want 0（孤儿行已清）", n)
	}
}

func TestAdminBatchDeleteIDsCascadesAndKeepsOthers(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	svc := admin.New(store, admin.NewMemoryCache(), grantAuthorizer{})

	seedNotifyRow(t, db, 1, 0, "system.broadcast", "公告", "", "2026-12-15 10:00:00", false)
	seedNotifyRow(t, db, 2, 0, "system.activity", "活动", "", "2026-12-15 11:00:00", false)
	seedNotifyRow(t, db, 3, 7, "comment.reply", "定向", "", "2026-12-15 12:00:00", false)
	seedRead(t, db, 7, 1, "2026-12-15 12:00:00")
	seedRead(t, db, 8, 2, "2026-12-15 12:00:00")

	deleted, err := svc.AdminBatchDelete(ctx(), []int64{1, 3}, false)
	if err != nil || deleted != 2 {
		t.Fatalf("AdminBatchDelete(ids) = %d (err=%v), want 2", deleted, err)
	}
	// 广播 1 的 read 被级联删；广播 2 的 read 保留。
	if n := countRows(t, db, "notify"); n != 1 {
		t.Fatalf("notify 行数 = %d, want 1", n)
	}
	var notifyID int64
	if err := db.Raw("SELECT notify_id FROM notify_read").Row().Scan(&notifyID); err != nil || notifyID != 2 {
		t.Fatalf("notify_read 残留 = %d (err=%v), want 2", notifyID, err)
	}
}

func TestAdminSetRead(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	svc := admin.New(store, admin.NewMemoryCache(), grantAuthorizer{})

	seedNotifyRow(t, db, 1, 0, "system.broadcast", "公告", "", "2026-12-15 10:00:00", false)

	v, err := svc.AdminSetRead(ctx(), 1, true)
	if err != nil || !v.IsRead || !v.IsBroadcast {
		t.Fatalf("AdminSetRead = %+v (err=%v), want is_read=true is_broadcast=true", v, err)
	}
	var isRead int64
	if err := db.Raw("SELECT is_read FROM notify WHERE id = 1").Row().Scan(&isRead); err != nil || isRead != 1 {
		t.Fatalf("stored is_read = %d (err=%v), want 1", isRead, err)
	}

	if _, err := svc.AdminSetRead(ctx(), 1, false); err != nil {
		t.Fatalf("AdminSetRead(unset): %v", err)
	}
	if err := db.Raw("SELECT is_read FROM notify WHERE id = 1").Row().Scan(&isRead); err != nil || isRead != 0 {
		t.Fatalf("stored is_read after unset = %d (err=%v), want 0", isRead, err)
	}

	// 不存在 → 404。
	if _, err := svc.AdminSetRead(ctx(), 999, true); admin.Code(err) != "not_found" {
		t.Fatalf("AdminSetRead(missing) code = %q, want not_found", admin.Code(err))
	}
}

// ——— normalizeDatetime：RFC3339 扫描值归一为 v11 字面量 ———

func TestNormalizeDatetime(t *testing.T) {
	cases := map[string]string{
		"":                          "",
		"2026-12-15 10:00:00":       "2026-12-15 10:00:00",
		"2026-12-15T10:00:00Z":      "2026-12-15 10:00:00",
		"2026-12-15T10:00:00+08:00": "2026-12-15 10:00:00",
		"not-a-time":                "not-a-time",
	}
	for in, want := range cases {
		if got := normalizeDatetime(in); got != want {
			t.Errorf("normalizeDatetime(%q) = %q, want %q", in, got, want)
		}
	}
}

// ——— 小工具（本包内复用 admin 测试的指针辅助） ———

func int64Ptr(v int64) *int64 { return &v }
func boolPtr(v bool) *bool    { return &v }
