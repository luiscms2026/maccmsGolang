package malladmin

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// mallSchemaDDL is the minimal synthetic schema for the GormStore regression
// tests, mirroring the v11 mall_goods / mall_order / user_group column shapes
// (database/migrations/20260910000009_create_points_trade_tables.php). ext /
// snapshot / delivery are declared JSON (the v11 column type) so the tests
// exercise the same column shape that MySQL 8.4 enforces; SQLite stores the
// object text as-is, so the adapter's own JSON (de)serialization is what the
// tests verify.
var mallSchemaDDL = []string{
	`CREATE TABLE user_group (
		id INTEGER PRIMARY KEY,
		status INTEGER NOT NULL DEFAULT 1
	)`,
	`CREATE TABLE mall_goods (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		type TEXT NOT NULL DEFAULT 'entity',
		points INTEGER NOT NULL DEFAULT 0,
		stock INTEGER NOT NULL DEFAULT 0,
		sort INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		ext JSON,
		created_at datetime NULL,
		updated_at datetime NULL
	)`,
	`CREATE TABLE mall_order (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		goods_id INTEGER NOT NULL DEFAULT 0,
		goods_name TEXT NOT NULL DEFAULT '',
		goods_type TEXT NOT NULL DEFAULT 'entity',
		points INTEGER NOT NULL DEFAULT 0,
		quantity INTEGER NOT NULL DEFAULT 1,
		status INTEGER NOT NULL DEFAULT 0,
		snapshot JSON,
		delivery JSON,
		remarks TEXT NOT NULL DEFAULT '',
		completed_at datetime NULL,
		created_at datetime NULL
	)`,
}

// openMallTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait, so the complete conditional update genuinely
// overlaps rather than failing fast.
func openMallTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "malladmin.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range mallSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func TestGormStoreGoodsCRUDRoundTrip(t *testing.T) {
	db := openMallTestDB(t)
	store := NewGormStore(db)
	svc := NewGoodsService(store)
	ctx := context.Background()

	created, err := svc.Create(ctx, GoodsInput{Name: "卡", Type: TypeCard, Points: 300, Stock: 9, Sort: 2, Status: StatusOnShelf,
		Ext: map[string]any{"card_mode": "generate", "card_money": 50.5, "card_points": 500}})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if created.ID == 0 {
		t.Fatalf("ID = 0")
	}
	// JSON ext round-trips through the TEXT column.
	got, found, err := store.GoodsFind(ctx, created.ID)
	if err != nil || !found {
		t.Fatalf("GoodsFind = %v/%v", found, err)
	}
	if got.Ext["card_money"] != "50.50" || got.Ext["card_points"] != int64(500) || got.Ext["card_mode"] != "generate" {
		t.Fatalf("ext round-trip = %v", got.Ext)
	}

	// Full replace updates the ext (old keys gone).
	updated, err := svc.Update(ctx, created.ID, GoodsInput{Name: "额", Type: TypeDownloadQuota, Points: 200, Stock: 3, Sort: 1, Status: StatusOffShelf,
		Ext: map[string]any{"quota": 7}})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if updated.Type != TypeDownloadQuota || updated.Status != StatusOffShelf {
		t.Fatalf("updated = %+v", updated)
	}
	if _, ok := updated.Ext["card_mode"]; ok {
		t.Fatalf("stale card_mode survived full replace: %v", updated.Ext)
	}

	// Delete.
	if err := svc.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete err = %v", err)
	}
	if _, found, _ := store.GoodsFind(ctx, created.ID); found {
		t.Fatalf("goods still present after delete")
	}
}

func TestGormStoreGoodsListFilteringAndOrder(t *testing.T) {
	db := openMallTestDB(t)
	store := NewGormStore(db)
	svc := NewGoodsService(store)
	ctx := context.Background()

	for _, g := range []GoodsInput{
		{Name: "bob", Type: TypeCard, Points: 20, Stock: 1, Sort: 1, Status: StatusOnShelf, Ext: map[string]any{"card_points": 1}},
		{Name: "alice", Type: TypeEntity, Points: 10, Stock: 1, Sort: 2, Status: StatusOnShelf},
		{Name: "carol", Type: TypeEntity, Points: 30, Stock: 1, Sort: 1, Status: StatusOffShelf},
	} {
		if _, err := svc.Create(ctx, g); err != nil {
			t.Fatalf("Create %s err = %v", g.Name, err)
		}
	}

	// Admin list wd filter uses SQL LIKE with escaped wildcards.
	page, err := svc.AdminList(ctx, GoodsFilter{Wd: "ali"}, 1, 20)
	if err != nil || page.Total != 1 || page.Items[0].Name != "alice" {
		t.Fatalf("wd=ali = %+v/%v, want alice", page, err)
	}
	// User list only on-shelf, ordered sort asc id desc.
	page, err = svc.ListForUser(ctx, 1, 20, "")
	if err != nil || page.Total != 2 {
		t.Fatalf("user list total = %d/%v, want 2", page.Total, err)
	}
	if page.Items[0].Name != "bob" || page.Items[1].Name != "alice" {
		t.Fatalf("user list order = %s,%s, want bob,alice", page.Items[0].Name, page.Items[1].Name)
	}
}

func TestGormStoreOrderCompleteConditionalUpdate(t *testing.T) {
	db := openMallTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	// Seed a pending order directly (the redeem flow writes these; this slice
	// only reads/updates them).
	if err := db.Exec(`INSERT INTO mall_order (user_id, goods_id, goods_name, goods_type, points, quantity, status, snapshot, delivery, remarks, created_at)
		VALUES (7, 10, '实物', 'entity', 100, 1, 0, '{"goods_id":10}', '', '', ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed order: %v", err)
	}

	done, err := store.OrderComplete(ctx, 1, map[string]any{"tracking": "SF1"}, time.Now())
	if err != nil {
		t.Fatalf("OrderComplete err = %v", err)
	}
	if done.Status != OrderCompleted || done.Delivery["tracking"] != "SF1" || done.CompletedAt == nil {
		t.Fatalf("completed = %+v", done)
	}

	// 0 rows → ErrOrderNotPending (already completed).
	if _, err := store.OrderComplete(ctx, 1, map[string]any{}, time.Now()); !errors.Is(err, ErrOrderNotPending) {
		t.Fatalf("second complete err = %v, want ErrOrderNotPending", err)
	}
	// Missing id → ErrNotFound.
	if _, err := store.OrderComplete(ctx, 999, map[string]any{}, time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing complete err = %v, want ErrNotFound", err)
	}
}

func TestGormStoreGoodsDeleteReferenced(t *testing.T) {
	db := openMallTestDB(t)
	store := NewGormStore(db)
	svc := NewGoodsService(store)
	ctx := context.Background()

	created, err := svc.Create(ctx, GoodsInput{Name: "实物", Type: TypeEntity, Points: 100, Stock: 1, Status: StatusOnShelf})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	// Reference the goods from an order row.
	if err := db.Exec(`INSERT INTO mall_order (user_id, goods_id, goods_name, goods_type, points, quantity, status, snapshot, remarks, created_at)
		VALUES (7, ?, '实物', 'entity', 100, 1, 0, '{"goods_id":?}', '', ?)`, created.ID, created.ID, time.Now()).Error; err != nil {
		t.Fatalf("seed order: %v", err)
	}

	err = svc.Delete(ctx, created.ID)
	if !errors.Is(err, ErrGoodsInUse) {
		t.Fatalf("Delete referenced err = %v, want ErrGoodsInUse", err)
	}
	if Code(err) != "mall_goods_in_use" || HTTPStatus(err) != 404 {
		t.Fatalf("code/status = %q/%d, want mall_goods_in_use/404", Code(err), HTTPStatus(err))
	}
	if _, found, _ := store.GoodsFind(ctx, created.ID); !found {
		t.Fatalf("referenced goods %d was deleted, want kept", created.ID)
	}

	// Once the reference is gone, the delete succeeds.
	if err := db.Exec(`DELETE FROM mall_order WHERE goods_id = ?`, created.ID).Error; err != nil {
		t.Fatalf("remove order ref: %v", err)
	}
	if err := svc.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete after unreferenced err = %v, want nil", err)
	}
	if _, found, _ := store.GoodsFind(ctx, created.ID); found {
		t.Fatalf("goods %d still present after delete", created.ID)
	}
}

func TestGormStoreGroupEnabled(t *testing.T) {
	db := openMallTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	if err := db.Exec(`INSERT INTO user_group (id, status) VALUES (3, 1), (4, 0)`).Error; err != nil {
		t.Fatalf("seed groups: %v", err)
	}
	if ok, _ := store.GroupEnabled(ctx, 3); !ok {
		t.Fatalf("group 3 = disabled, want enabled")
	}
	if ok, _ := store.GroupEnabled(ctx, 4); ok {
		t.Fatalf("group 4 = enabled, want disabled")
	}
	if ok, _ := store.GroupEnabled(ctx, 999); ok {
		t.Fatalf("group 999 = enabled, want disabled")
	}
}

// TestEncodeJSONMapEmptyIsValidJSONObject locks the P1 fix: a nil/empty ext or
// delivery must encode as the JSON object "{}" — never the empty string —
// because the v11 columns it feeds (mall_goods.ext, mall_order.delivery,
// mall_order.snapshot) are JSON-typed in MySQL 8.4 and reject an empty string with
// ERROR 3140 (Invalid JSON text: the document is empty).
func TestEncodeJSONMapEmptyIsValidJSONObject(t *testing.T) {
	for name, m := range map[string]map[string]any{
		"nil":   nil,
		"empty": {},
	} {
		got := encodeJSONMap(m)
		if got != "{}" {
			t.Fatalf("encodeJSONMap(%s) = %q, want \"{}\"", name, got)
		}
		if !json.Valid([]byte(got)) {
			t.Fatalf("encodeJSONMap(%s) = %q is not valid JSON", name, got)
		}
	}
	if got := encodeJSONMap(map[string]any{"a": int64(1)}); got != `{"a":1}` || !json.Valid([]byte(got)) {
		t.Fatalf("encodeJSONMap(populated) = %q, want valid {\"a\":1}", got)
	}
}

// TestGormStoreWritesJSONObjectForEmptyExtAndDelivery exercises the two write
// paths that used to persist an empty string into a JSON column: a goods create/update with
// no ext and an order complete with no delivery. Both must now persist the
// JSON object "{}" so a MySQL 8.4 JSON column accepts the write.
func TestGormStoreWritesJSONObjectForEmptyExtAndDelivery(t *testing.T) {
	db := openMallTestDB(t)
	store := NewGormStore(db)
	gsvc := NewGoodsService(store)
	osvc := NewOrderService(store)
	ctx := context.Background()

	created, err := gsvc.Create(ctx, GoodsInput{Name: "实物", Type: TypeEntity, Points: 100, Stock: 1, Status: StatusOnShelf})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	var ext string
	if err := db.Raw(`SELECT ext FROM mall_goods WHERE id = ?`, created.ID).Scan(&ext).Error; err != nil {
		t.Fatalf("read ext: %v", err)
	}
	if ext != "{}" || !json.Valid([]byte(ext)) {
		t.Fatalf("persisted ext = %q, want valid JSON object \"{}\"", ext)
	}

	// Full-replace with no ext must persist "{}" too.
	if _, err := gsvc.Update(ctx, created.ID, GoodsInput{Name: "实物2", Type: TypeEntity, Points: 50, Stock: 1, Status: StatusOnShelf}); err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if err := db.Raw(`SELECT ext FROM mall_goods WHERE id = ?`, created.ID).Scan(&ext).Error; err != nil {
		t.Fatalf("read ext after update: %v", err)
	}
	if ext != "{}" || !json.Valid([]byte(ext)) {
		t.Fatalf("persisted ext after update = %q, want \"{}\"", ext)
	}

	// Complete a pending order with a nil delivery: the persisted delivery
	// column must be "{}".
	if err := db.Exec(`INSERT INTO mall_order (user_id, goods_id, goods_name, goods_type, points, quantity, status, snapshot, delivery, remarks, created_at)
		VALUES (7, ?, '实物', 'entity', 100, 1, 0, '{}', '{}', '', ?)`, created.ID, time.Now()).Error; err != nil {
		t.Fatalf("seed order: %v", err)
	}
	if _, err := osvc.Complete(ctx, 1, nil); err != nil {
		t.Fatalf("Complete err = %v", err)
	}
	var delivery string
	if err := db.Raw(`SELECT delivery FROM mall_order WHERE id = 1`).Scan(&delivery).Error; err != nil {
		t.Fatalf("read delivery: %v", err)
	}
	if delivery != "{}" || !json.Valid([]byte(delivery)) {
		t.Fatalf("persisted delivery = %q, want valid JSON object \"{}\"", delivery)
	}
}
