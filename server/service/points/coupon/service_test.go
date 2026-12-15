package coupon

import (
	"context"
	"reflect"
	"testing"
)

func ctx() context.Context { return context.Background() }

func TestListClaimableFiltersAndSorts(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, Scene: SceneAll},                                                                       // in window (open)
		Coupon{ID: 2, Status: StatusDisabled, Scene: SceneAll},                                                                      // disabled
		Coupon{ID: 3, Status: StatusEnabled, Scene: SceneAll, StartAt: ts("2026-12-16 00:00:00")},                                   // not started
		Coupon{ID: 4, Status: StatusEnabled, Scene: SceneAll, EndAt: ts("2026-12-14 23:59:59")},                                     // expired
		Coupon{ID: 5, Status: StatusEnabled, Scene: SceneAll, StartAt: ts("2026-12-01 00:00:00"), EndAt: ts("2026-12-31 00:00:00")}, // in window
	)

	got, err := New(store).ListClaimable(ctx(), now(), 1, 10)
	if err != nil {
		t.Fatalf("ListClaimable: %v", err)
	}

	var ids []int64
	for _, c := range got.Items {
		ids = append(ids, c.ID)
	}
	// id desc: 5 then 1.
	if want := []int64{5, 1}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	if got.Total != 2 {
		t.Fatalf("Total = %d, want 2", got.Total)
	}
}

func TestListClaimablePagination(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled},
		Coupon{ID: 2, Status: StatusEnabled},
		Coupon{ID: 3, Status: StatusEnabled},
	)
	svc := New(store)

	page1, err := svc.ListClaimable(ctx(), now(), 1, 2)
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if page1.Total != 3 || len(page1.Items) != 2 || page1.Items[0].ID != 3 || page1.Items[1].ID != 2 {
		t.Fatalf("page1 = %+v", page1)
	}

	page2, err := svc.ListClaimable(ctx(), now(), 2, 2)
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if page2.Total != 3 || len(page2.Items) != 1 || page2.Items[0].ID != 1 {
		t.Fatalf("page2 = %+v", page2)
	}

	// A page past the end returns empty items but still the correct total.
	page3, err := svc.ListClaimable(ctx(), now(), 9, 2)
	if err != nil {
		t.Fatalf("page3: %v", err)
	}
	if page3.Total != 3 || len(page3.Items) != 0 {
		t.Fatalf("page3 = %+v", page3)
	}
}

func TestListClaimableEmpty(t *testing.T) {
	got, err := New(NewMemoryStore()).ListClaimable(ctx(), now(), 1, 10)
	if err != nil {
		t.Fatalf("ListClaimable: %v", err)
	}
	if got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("got = %+v", got)
	}
}

func TestUnavailableReasonService(t *testing.T) {
	store := NewMemoryStore(
		Coupon{ID: 1, Status: StatusEnabled, EndAt: ts("2026-12-14 23:59:59")}, // expired
		Coupon{ID: 2, Status: StatusEnabled},                                   // in window
	)
	svc := New(store)

	got, err := svc.UnavailableReason(ctx(), 1, now())
	if err != nil {
		t.Fatalf("UnavailableReason(1): %v", err)
	}
	if got != UnavailableExpired {
		t.Fatalf("UnavailableReason(1) = %q, want %q", got, UnavailableExpired)
	}

	got, err = svc.UnavailableReason(ctx(), 2, now())
	if err != nil {
		t.Fatalf("UnavailableReason(2): %v", err)
	}
	if got != UnavailableOutOfStock {
		t.Fatalf("UnavailableReason(2) = %q, want %q", got, UnavailableOutOfStock)
	}

	// Missing id → offline, mirroring v11's null-coupon branch.
	got, err = svc.UnavailableReason(ctx(), 999, now())
	if err != nil {
		t.Fatalf("UnavailableReason(999): %v", err)
	}
	if got != UnavailableOffline {
		t.Fatalf("UnavailableReason(999) = %q, want %q", got, UnavailableOffline)
	}
}
