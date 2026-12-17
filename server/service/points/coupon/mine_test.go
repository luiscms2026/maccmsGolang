package coupon

import (
	"reflect"
	"testing"
	"time"
)

// seedClaimed issues one coupon_user row for (user, couponID) through the real
// Claim path (status 0) and returns the issued coupon_user.id.
func seedClaimed(t *testing.T, svc *Service, user, couponID int64) int64 {
	t.Helper()
	got, err := svc.Claim(ctx(), user, couponID, now())
	if err != nil {
		t.Fatalf("Claim(user=%d, coupon=%d): %v", user, couponID, err)
	}
	return got.ID
}

// mineKey is the comparison tuple for ListMine results (no time pointers, so
// reflect.DeepEqual on a slice of these is unambiguous).
type mineKey struct {
	id       int64
	couponID int64
	name     string
	status   int8
}

func mineKeys(items []MineItem) []mineKey {
	out := make([]mineKey, len(items))
	for i, it := range items {
		out[i] = mineKey{it.ID, it.CouponID, it.Name, it.Status}
	}
	return out
}

// TestListMineOwnOnly is the acceptance case "仅返回本人券、他人券不可见": two
// users each claim a different coupon, and each ListMine returns only their own
// row.
func TestListMineOwnOnly(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Name: "满减券A", Type: TypeAmount, Value: "10.00", MinPrice: "100.00", Status: StatusEnabled, Total: 10, PerUser: 1},
		Coupon{ID: 2, Name: "折扣券B", Type: TypeDiscount, Value: "0.90", MinPrice: "50.00", Status: StatusEnabled, Total: 10, PerUser: 1},
	)
	svc := New(store)
	seedClaimed(t, svc, 1, 1)
	seedClaimed(t, svc, 2, 2)

	got, err := svc.ListMine(ctx(), 1, now(), 1, 10)
	if err != nil {
		t.Fatalf("ListMine(1): %v", err)
	}
	if got.Total != 1 || len(got.Items) != 1 {
		t.Fatalf("ListMine(1) = total %d items %d, want 1/1", got.Total, len(got.Items))
	}
	item := got.Items[0]
	if item.CouponID != 1 || item.Name != "满减券A" || item.Value != "10.00" || item.MinPrice != "100.00" {
		t.Fatalf("ListMine(1) item = %+v, want coupon 1 满减券A 10.00/100.00", item)
	}

	got2, err := svc.ListMine(ctx(), 2, now(), 1, 10)
	if err != nil {
		t.Fatalf("ListMine(2): %v", err)
	}
	if got2.Total != 1 || len(got2.Items) != 1 || got2.Items[0].CouponID != 2 {
		t.Fatalf("ListMine(2) = %+v, want coupon 2 only (no cross-user leak)", got2)
	}
	if got2.Items[0].Name != "折扣券B" || got2.Items[0].Value != "0.90" || got2.Items[0].MinPrice != "50.00" {
		t.Fatalf("ListMine(2) item = %+v, want 折扣券B 0.90/50.00", got2.Items[0])
	}
}

// TestListMineStatusAndExpiry is the acceptance case "status 与过期判定正确":
// an unused in-window coupon reads 0, an unused coupon whose end_at has passed
// reads 2 (已过期, derived at query time, not persisted), and an already-used
// coupon reads 1 even if its end_at has passed.
func TestListMineStatusAndExpiry(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Name: "未过期", Value: "10.00", MinPrice: "100.00", Status: StatusEnabled, Total: 10, PerUser: 1, EndAt: ts("2026-12-31 23:59:59")},
		Coupon{ID: 2, Name: "已过期", Value: "20.00", MinPrice: "100.00", Status: StatusEnabled, Total: 10, PerUser: 1, EndAt: ts("2026-12-14 23:59:59")},
		Coupon{ID: 3, Name: "无期限", Value: "30.00", MinPrice: "100.00", Status: StatusEnabled, Total: 10, PerUser: 1},
	)
	svc := New(store)
	seedClaimed(t, svc, 7, 1) // coupon_user.id = 1
	// Coupon 2 was claimed while still inside its window (2026-12-01 < end_at
	// 2026-12-14) and has since expired — the "claimed then expired" row the
	// mine list must flag as status 2 at query time.
	if _, err := svc.Claim(ctx(), 7, 2, *ts("2026-12-01 00:00:00")); err != nil {
		t.Fatalf("Claim(user=7, coupon=2, at=2026-12-01): %v", err)
	}
	seedClaimed(t, svc, 7, 3) // coupon_user.id = 3

	// Simulate the trade-domain 核销 having marked coupon 1's row used.
	store.claims[claimKey{couponID: 1, userID: 7}][1].Status = CouponUserStatusUsed

	got, err := svc.ListMine(ctx(), 7, now(), 1, 10)
	if err != nil {
		t.Fatalf("ListMine(7): %v", err)
	}
	if got.Total != 3 {
		t.Fatalf("Total = %d, want 3 (expired coupons still listed, just flagged)", got.Total)
	}
	// id desc: 3 (无期限, 0), 2 (已过期, 2), 1 (已使用, 1).
	want := []mineKey{
		{id: 3, couponID: 3, name: "无期限", status: CouponUserStatusUnused},
		{id: 2, couponID: 2, name: "已过期", status: CouponUserStatusExpired},
		{id: 1, couponID: 1, name: "未过期", status: CouponUserStatusUsed},
	}
	if got := mineKeys(got.Items); !reflect.DeepEqual(got, want) {
		t.Fatalf("ListMine(7) keys = %+v, want %+v", got, want)
	}
}

// TestListMineEmpty is the acceptance case "空列表返回空集合": a user with no
// claims (or a user id with no rows) gets empty items and total 0, not an error.
func TestListMineEmpty(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Name: "券", Value: "10.00", MinPrice: "100.00", Status: StatusEnabled, Total: 10, PerUser: 1},
	)
	svc := New(store)
	seedClaimed(t, svc, 1, 1) // user 1 has a row; user 99 has none.

	got, err := svc.ListMine(ctx(), 99, now(), 1, 10)
	if err != nil {
		t.Fatalf("ListMine(99): %v", err)
	}
	if got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("ListMine(99) = total %d items %d, want 0/0", got.Total, len(got.Items))
	}
}

// TestListMinePagination verifies page/per_page slicing and the total counting
// all rows (not just the current page).
func TestListMinePagination(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Name: "券1", Value: "1.00", MinPrice: "10.00", Status: StatusEnabled, Total: 10, PerUser: 1},
		Coupon{ID: 2, Name: "券2", Value: "2.00", MinPrice: "10.00", Status: StatusEnabled, Total: 10, PerUser: 1},
		Coupon{ID: 3, Name: "券3", Value: "3.00", MinPrice: "10.00", Status: StatusEnabled, Total: 10, PerUser: 1},
	)
	svc := New(store)
	seedClaimed(t, svc, 5, 1)
	seedClaimed(t, svc, 5, 2)
	seedClaimed(t, svc, 5, 3)

	page1, err := svc.ListMine(ctx(), 5, now(), 1, 2)
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if page1.Total != 3 || len(page1.Items) != 2 || page1.Items[0].CouponID != 3 || page1.Items[1].CouponID != 2 {
		t.Fatalf("page1 = %+v", page1)
	}

	page2, err := svc.ListMine(ctx(), 5, now(), 2, 2)
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if page2.Total != 3 || len(page2.Items) != 1 || page2.Items[0].CouponID != 1 {
		t.Fatalf("page2 = %+v", page2)
	}

	// A page past the end returns empty items but still the correct total.
	page9, err := svc.ListMine(ctx(), 5, now(), 9, 2)
	if err != nil {
		t.Fatalf("page9: %v", err)
	}
	if page9.Total != 3 || len(page9.Items) != 0 {
		t.Fatalf("page9 = %+v", page9)
	}
}

// TestEffectiveCouponUserStatus locks the query-time expiry rule at the unit
// level, including the end_at == now inclusive boundary and the "used stays
// used" invariant.
func TestEffectiveCouponUserStatus(t *testing.T) {
	cases := []struct {
		name   string
		stored int8
		endAt  *time.Time
		want   int8
	}{
		{"unused open end", CouponUserStatusUnused, nil, CouponUserStatusUnused},
		{"unused future end", CouponUserStatusUnused, ts("2026-12-31 23:59:59"), CouponUserStatusUnused},
		{"unused past end", CouponUserStatusUnused, ts("2026-12-14 23:59:59"), CouponUserStatusExpired},
		{"unused end equals now", CouponUserStatusUnused, ts("2026-12-15 12:00:00"), CouponUserStatusUnused},
		{"used past end stays used", CouponUserStatusUsed, ts("2026-12-14 23:59:59"), CouponUserStatusUsed},
		{"stored expired preserved", CouponUserStatusExpired, nil, CouponUserStatusExpired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := effectiveCouponUserStatus(c.stored, c.endAt, now()); got != c.want {
				t.Fatalf("effectiveCouponUserStatus(%d, %v) = %d, want %d", c.stored, c.endAt, got, c.want)
			}
		})
	}
}

// TestListMineDomain is the D18 A5 mine-list aggregation referenced by the
// package's TestD18 domain entry, so `go test -run '^TestD18$'` exercises the
// mine list and never passes with zero tests.
func TestListMineDomain(t *testing.T) {
	t.Run("OwnOnly", TestListMineOwnOnly)
	t.Run("StatusAndExpiry", TestListMineStatusAndExpiry)
	t.Run("Empty", TestListMineEmpty)
	t.Run("Pagination", TestListMinePagination)
	t.Run("EffectiveCouponUserStatus", TestEffectiveCouponUserStatus)
}
