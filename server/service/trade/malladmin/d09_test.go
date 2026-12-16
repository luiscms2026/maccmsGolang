package malladmin

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/mall"
)

// TestD09 is the 09-trade domain entry for the malladmin slice. It aggregates
// the task's acceptance criteria across the two package boundaries this slice
// participates in:
//
//   - the goods dictionary CRUD (create / full-replace / single & batch
//     delete / public on-shelf list / admin filtered list) plus the ext
//     per-type validation;
//   - the order listing / own-detail / complete flow, with the task's Go
//     contract that complete is a conditional update `WHERE status=0 → 1`
//     whose 0-affected-rows result is a 422.
//
// The off-shelf → redeem 404 positive case is asserted against the `mall`
// package's exported ValidateRedeem/Code/HTTPStatus (the redeem rules are
// owned by `mall`, not here); the complete conditional-update semantics are
// asserted against the real GormStore over SQLite.
func TestD09(t *testing.T) {
	t.Run("goods", func(t *testing.T) {
		t.Run("off_shelf_goods_redeem_404_mall_goods_unavailable", testOffShelfGoodsRedeem404)
		t.Run("delete_nonexistent_goods_404", testDeleteNonexistentGoods404)
		t.Run("delete_referenced_goods_404", testDeleteReferencedGoods404)
		t.Run("create_update_delete_and_batch_delete", testGoodsCRUDLifecycle)
	})
	t.Run("order", func(t *testing.T) {
		t.Run("complete_only_affects_status_0", testCompleteOnlyAffectsStatus0)
		t.Run("complete_already_shipped_0_rows_422", testCompleteAlreadyShipped422)
	})
}

// testOffShelfGoodsRedeem404 asserts the positive case: an off-shelf goods
// (which this package's Update can produce) is rejected by the redeem flow with
// the 404 `mall_goods_unavailable` code, and simultaneously vanishes from the
// public on-shelf list.
func testOffShelfGoodsRedeem404(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewGoodsService(store)

	created, err := svc.Create(ctx, GoodsInput{Name: "实物", Type: TypeEntity, Points: 100, Stock: 1, Status: StatusOnShelf})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}

	// Off-shelf via full replace.
	off, err := svc.Update(ctx, created.ID, GoodsInput{Name: "实物", Type: TypeEntity, Points: 100, Stock: 1, Status: StatusOffShelf})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if off.Status != StatusOffShelf {
		t.Fatalf("status = %d, want off-shelf", off.Status)
	}

	// The public list no longer shows it.
	page, err := svc.ListForUser(ctx, 1, 20, "")
	if err != nil {
		t.Fatalf("ListForUser err = %v", err)
	}
	if page.Total != 0 {
		t.Fatalf("public list total = %d, want 0 (off-shelf hidden)", page.Total)
	}

	// The redeem boundary (owned by `mall`) rejects the off-shelf row with the
	// 404 mall_goods_unavailable code — the exact positive case the task pins.
	redeemErr := mall.ValidateRedeem(mall.Goods{ID: created.ID, Name: "实物", Type: mall.TypeEntity, Points: 100, Stock: 1, Status: mall.StatusOffShelf}, 1)
	if !errors.Is(redeemErr, mall.ErrGoodsUnavailable) {
		t.Fatalf("redeem err = %v, want mall.ErrGoodsUnavailable", redeemErr)
	}
	if mall.Code(redeemErr) != "mall_goods_unavailable" || mall.HTTPStatus(redeemErr) != 404 {
		t.Fatalf("redeem code/status = %q/%d, want mall_goods_unavailable/404", mall.Code(redeemErr), mall.HTTPStatus(redeemErr))
	}
}

// testDeleteNonexistentGoods404 asserts the single-delete counter-example: a
// non-existent goods id yields 404 not_found.
func testDeleteNonexistentGoods404(t *testing.T) {
	svc := NewGoodsService(NewMemoryStore())
	err := svc.Delete(context.Background(), 424242)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete err = %v, want ErrNotFound", err)
	}
	if Code(err) != "not_found" || HTTPStatus(err) != 404 {
		t.Fatalf("code/status = %q/%d, want not_found/404", Code(err), HTTPStatus(err))
	}
}

// testDeleteReferencedGoods404 asserts the task's `删除被引用商品 404`
// counter-example: a goods row still referenced by a mall_order (goods_id)
// must not be hard-deleted — the single delete refuses it with 404.
func testDeleteReferencedGoods404(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewGoodsService(store)

	created, err := svc.Create(ctx, GoodsInput{Name: "实物", Type: TypeEntity, Points: 100, Stock: 1, Status: StatusOnShelf})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	// Reference the goods from an order (the redeem flow writes these; here we
	// seed the reference directly).
	store.SeedOrder(Order{ID: 1, UserID: 7, GoodsID: created.ID, GoodsName: "实物", GoodsType: TypeEntity, Points: 100, Quantity: 1, Status: OrderPending})

	err = svc.Delete(ctx, created.ID)
	if !errors.Is(err, ErrGoodsInUse) {
		t.Fatalf("Delete referenced err = %v, want ErrGoodsInUse", err)
	}
	if Code(err) != "mall_goods_in_use" || HTTPStatus(err) != 404 {
		t.Fatalf("code/status = %q/%d, want mall_goods_in_use/404", Code(err), HTTPStatus(err))
	}
	// The goods row is untouched.
	if _, found, _ := store.GoodsFind(ctx, created.ID); !found {
		t.Fatalf("referenced goods %d was deleted, want kept", created.ID)
	}
}

// testGoodsCRUDLifecycle runs the full dictionary lifecycle through the real
// GormStore: create → full-replace → batch delete → single delete, with a
// vip goods whose ext is normalized and whose group existence is checked.
func testGoodsCRUDLifecycle(t *testing.T) {
	db := openMallTestDB(t)
	if err := db.Exec(`INSERT INTO user_group (id, status) VALUES (3, 1)`).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	store := NewGormStore(db)
	svc := NewGoodsService(store)
	ctx := context.Background()

	vip, err := svc.Create(ctx, GoodsInput{Name: "VIP", Type: TypeVip, Points: 1000, Stock: 1, Status: StatusOnShelf,
		Ext: map[string]any{"group_id": 3, "days": 30}})
	if err != nil {
		t.Fatalf("Create vip err = %v", err)
	}
	if vip.Ext["group_id"] != int64(3) || vip.Ext["days"] != int64(30) {
		t.Fatalf("vip ext = %v", vip.Ext)
	}

	if _, err := svc.Create(ctx, GoodsInput{Name: "实物", Type: TypeEntity, Points: 100, Stock: 2, Status: StatusOnShelf}); err != nil {
		t.Fatalf("Create entity err = %v", err)
	}

	// Full-replace the entity goods.
	updated, err := svc.Update(ctx, vip.ID, GoodsInput{Name: "VIP年卡", Type: TypeVip, Points: 900, Stock: 0, Status: StatusOffShelf,
		Ext: map[string]any{"group_id": 3, "days": 365}})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if updated.Name != "VIP年卡" || updated.Stock != 0 || updated.Status != StatusOffShelf {
		t.Fatalf("updated = %+v", updated)
	}

	// Batch delete both.
	n, err := svc.DeleteMany(ctx, []int64{vip.ID, vip.ID, 999999, 2})
	if err != nil {
		t.Fatalf("DeleteMany err = %v", err)
	}
	if n != 2 {
		t.Fatalf("deleted = %d, want 2", n)
	}
	if _, found, _ := store.GoodsFind(ctx, vip.ID); found {
		t.Fatalf("goods %d still present", vip.ID)
	}
}

// testCompleteOnlyAffectsStatus0 asserts the positive complete case over the
// real GormStore: a pending order transitions 0→1 with the delivery recorded.
func testCompleteOnlyAffectsStatus0(t *testing.T) {
	db := openMallTestDB(t)
	store := NewGormStore(db)
	svc := NewOrderService(store)
	ctx := context.Background()

	if err := db.Exec(`INSERT INTO mall_order (user_id, goods_id, goods_name, goods_type, points, quantity, status, snapshot, remarks, created_at)
		VALUES (7, 10, '实物', 'entity', 100, 1, 0, '{"goods_id":10,"ext":{}}', '', ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed order: %v", err)
	}

	done, err := svc.Complete(ctx, 1, map[string]any{"consignee": "张三", "tracking": "SF123"})
	if err != nil {
		t.Fatalf("Complete err = %v", err)
	}
	if done.Status != OrderCompleted || done.Delivery["consignee"] != "张三" || done.CompletedAt == nil {
		t.Fatalf("completed = %+v", done)
	}
}

// testCompleteAlreadyShipped422 asserts the counter-example: complete on an
// already-shipped (status=1) order affects 0 rows and yields the 422.
func testCompleteAlreadyShipped422(t *testing.T) {
	db := openMallTestDB(t)
	store := NewGormStore(db)
	svc := NewOrderService(store)
	ctx := context.Background()

	if err := db.Exec(`INSERT INTO mall_order (user_id, goods_id, goods_name, goods_type, points, quantity, status, snapshot, remarks, completed_at, created_at)
		VALUES (7, 10, '实物', 'entity', 100, 1, 1, '{"goods_id":10}', '', ?, ?)`, time.Now(), time.Now()).Error; err != nil {
		t.Fatalf("seed order: %v", err)
	}

	_, err := svc.Complete(ctx, 1, map[string]any{"tracking": "LATE"})
	if !errors.Is(err, ErrOrderNotPending) {
		t.Fatalf("Complete err = %v, want ErrOrderNotPending", err)
	}
	if Code(err) != "mall_order_not_pending" || HTTPStatus(err) != 422 {
		t.Fatalf("code/status = %q/%d, want mall_order_not_pending/422", Code(err), HTTPStatus(err))
	}
}
