package malladmin

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOrderCompleteOnlyStatus0(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewOrderService(store)

	store.SeedOrder(Order{ID: 1, UserID: 7, GoodsID: 10, GoodsName: "实物", GoodsType: TypeEntity, Points: 100, Quantity: 1, Status: OrderPending, Snapshot: map[string]any{"goods_id": int64(10), "name": "实物", "type": "entity", "points": int64(100)}, CreatedAt: time.Now()})

	done, err := svc.Complete(ctx, 1, map[string]any{"tracking": "SF123"})
	if err != nil {
		t.Fatalf("Complete err = %v, want nil", err)
	}
	if done.Status != OrderCompleted {
		t.Fatalf("status = %d, want 1", done.Status)
	}
	if done.Delivery["tracking"] != "SF123" {
		t.Fatalf("delivery = %v, want tracking", done.Delivery)
	}
	if done.CompletedAt == nil {
		t.Fatalf("completed_at = nil, want set")
	}

	// Complete a pending order only affects status=0: the completed order above
	// must not be overwritten by a second complete.
	_, err = svc.Complete(ctx, 1, map[string]any{"tracking": "OTHER"})
	if !errors.Is(err, ErrOrderNotPending) {
		t.Fatalf("second Complete err = %v, want ErrOrderNotPending", err)
	}
	if Code(err) != "mall_order_not_pending" || HTTPStatus(err) != 422 {
		t.Fatalf("code/status = %q/%d, want mall_order_not_pending/422", Code(err), HTTPStatus(err))
	}
}

func TestOrderCompleteNotFoundAndCancelled(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewOrderService(store)

	store.SeedOrder(Order{ID: 1, UserID: 7, GoodsID: 10, GoodsName: "实物", GoodsType: TypeEntity, Points: 100, Quantity: 1, Status: OrderFailed, CreatedAt: time.Now()})

	// Non-existent → 404.
	_, err := svc.Complete(ctx, 999, map[string]any{})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Complete missing err = %v, want ErrNotFound", err)
	}
	// Cancelled (status=2) → 0 rows → 422.
	if _, err := svc.Complete(ctx, 1, map[string]any{}); !errors.Is(err, ErrOrderNotPending) {
		t.Fatalf("Complete cancelled err = %v, want ErrOrderNotPending", err)
	}
}

func TestOrderListOwnAndShowOwn(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewOrderService(store)

	now := time.Now()
	store.SeedOrder(Order{ID: 1, UserID: 7, GoodsID: 10, GoodsName: "a", GoodsType: TypeEntity, Points: 10, Quantity: 1, Status: OrderPending,
		Snapshot: map[string]any{"goods_id": int64(10), "ext": map[string]any{"card_mode": "generate", "role_no": "letter", "note": "keep"}}, CreatedAt: now})
	store.SeedOrder(Order{ID: 2, UserID: 7, GoodsID: 11, GoodsName: "b", GoodsType: TypeCard, Points: 20, Quantity: 1, Status: OrderCompleted,
		Snapshot: map[string]any{"goods_id": int64(11), "ext": map[string]any{"card_mode": "assign"}}, CreatedAt: now.Add(time.Second)})
	store.SeedOrder(Order{ID: 3, UserID: 8, GoodsID: 12, GoodsName: "other", GoodsType: TypeEntity, Points: 30, Quantity: 1, Status: OrderPending, CreatedAt: now})

	page, err := svc.ListOwn(ctx, 7, 1, 20)
	if err != nil {
		t.Fatalf("ListOwn err = %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("total = %d, want 2 (user 8 excluded)", page.Total)
	}
	// id desc → [2, 1].
	if page.Items[0].ID != 2 || page.Items[1].ID != 1 {
		t.Fatalf("order = %d,%d, want 2,1", page.Items[0].ID, page.Items[1].ID)
	}

	// Snapshot ext delivery-rule keys stripped from the member view.
	ext := page.Items[0].Snapshot["ext"].(map[string]any)
	if _, ok := ext["card_mode"]; ok {
		t.Fatalf("snapshot ext leaked card_mode: %v", ext)
	}

	// showOwn: own order → ok with filtered snapshot.
	o, err := svc.ShowOwn(ctx, 7, 1)
	if err != nil {
		t.Fatalf("ShowOwn err = %v", err)
	}
	ext = o.Snapshot["ext"].(map[string]any)
	if _, ok := ext["card_mode"]; ok {
		t.Fatalf("showOwn ext leaked card_mode: %v", ext)
	}
	if ext["note"] != "keep" {
		t.Fatalf("showOwn ext note = %v, want keep", ext["note"])
	}

	// showOwn: another user's order → 404 (merged semantics).
	if _, err := svc.ShowOwn(ctx, 7, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ShowOwn cross-user err = %v, want ErrNotFound", err)
	}
	if _, err := svc.ShowOwn(ctx, 7, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ShowOwn missing err = %v, want ErrNotFound", err)
	}
}

func TestOrderAdminListFilters(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewOrderService(store)

	now := time.Now()
	store.SeedOrder(Order{ID: 1, UserID: 7, GoodsID: 10, GoodsName: "a", GoodsType: TypeEntity, Points: 10, Quantity: 1, Status: OrderPending, CreatedAt: now})
	store.SeedOrder(Order{ID: 2, UserID: 8, GoodsID: 11, GoodsName: "b", GoodsType: TypeEntity, Points: 20, Quantity: 1, Status: OrderCompleted, CreatedAt: now})
	store.SeedOrder(Order{ID: 3, UserID: 7, GoodsID: 12, GoodsName: "c", GoodsType: TypeEntity, Points: 30, Quantity: 1, Status: OrderFailed, CreatedAt: now})

	pending := OrderPending
	page, err := svc.AdminList(ctx, OrderFilter{Status: &pending}, 1, 20)
	if err != nil || page.Total != 1 || page.Items[0].ID != 1 {
		t.Fatalf("status filter = %+v/%v, want 1/[1]", page, err)
	}

	page, err = svc.AdminList(ctx, OrderFilter{UserID: 7}, 1, 20)
	if err != nil || page.Total != 2 {
		t.Fatalf("user_id filter total = %d/%v, want 2", page.Total, err)
	}

	// Invalid status → 422.
	bad := int8(5)
	if _, err = svc.AdminList(ctx, OrderFilter{Status: &bad}, 1, 20); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("bad status err = %v, want ErrValidationFailed", err)
	}
}

func TestValidatePage(t *testing.T) {
	for _, tc := range []struct {
		page, per int
		wantErr   bool
	}{
		{1, 20, false},
		{0, 20, true},
		{-1, 20, true},
		{1, 0, true},
		{1, 101, true},
	} {
		err := validatePage(tc.page, tc.per)
		if (err != nil) != tc.wantErr {
			t.Fatalf("validatePage(%d,%d) = %v, wantErr=%v", tc.page, tc.per, err, tc.wantErr)
		}
	}
}
