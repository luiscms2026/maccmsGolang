package classes

import (
	"context"
	"errors"
	"testing"
)

func midPtr(m Mid) *Mid { return &m }

func TestListFiltersByMid(t *testing.T) {
	svc, _ := newSvc(
		Class{ID: 1, Name: "通用", Mid: Mid(0)},
		Class{ID: 2, Name: "动作", Mid: Mid(1)},
		Class{ID: 3, Name: "喜剧", Mid: Mid(1)},
		Class{ID: 4, Name: "连载", Mid: Mid(2)},
	)
	ctx := context.Background()

	got, err := svc.List(ctx, ListQuery{Mid: midPtr(Mid(1)), Page: 1, PerPage: 100})
	if err != nil {
		t.Fatalf("List(mid=1): %v", err)
	}
	if got.Total != 2 {
		t.Fatalf("mid=1 total = %d, want 2", got.Total)
	}
	if len(got.Items) != 2 {
		t.Fatalf("mid=1 items = %d, want 2", len(got.Items))
	}
	for _, c := range got.Items {
		if c.Mid != Mid(1) {
			t.Fatalf("mid=1 list leaked mid=%d class %q", c.Mid, c.Name)
		}
	}
	// Ordered by id asc: 2 then 3.
	if got.Items[0].ID != 2 || got.Items[1].ID != 3 {
		t.Fatalf("mid=1 order = %+v, want [2 3]", got.Items)
	}

	// No filter returns all four rows across every mid.
	all, err := svc.List(ctx, ListQuery{Page: 1, PerPage: 100})
	if err != nil {
		t.Fatalf("List(all): %v", err)
	}
	if all.Total != 4 || len(all.Items) != 4 {
		t.Fatalf("all total=%d items=%d, want 4/4", all.Total, len(all.Items))
	}
}

func TestListOrdersByIDAsc(t *testing.T) {
	svc, _ := newSvc(
		Class{ID: 9, Name: "九", Mid: Mid(1)},
		Class{ID: 3, Name: "三", Mid: Mid(1)},
		Class{ID: 7, Name: "七", Mid: Mid(1)},
		Class{ID: 1, Name: "一", Mid: Mid(1)},
	)
	got, err := svc.List(context.Background(), ListQuery{Page: 1, PerPage: 100})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	want := []int32{1, 3, 7, 9}
	if len(got.Items) != len(want) {
		t.Fatalf("items = %d, want %d", len(got.Items), len(want))
	}
	for i, w := range want {
		if got.Items[i].ID != w {
			t.Fatalf("items[%d].ID = %d, want %d (id asc)", i, got.Items[i].ID, w)
		}
	}
}

func TestListPagination(t *testing.T) {
	svc, _ := newSvc(
		Class{ID: 1, Name: "一", Mid: Mid(1)},
		Class{ID: 2, Name: "二", Mid: Mid(1)},
		Class{ID: 3, Name: "三", Mid: Mid(1)},
		Class{ID: 4, Name: "四", Mid: Mid(1)},
		Class{ID: 5, Name: "五", Mid: Mid(1)},
	)
	ctx := context.Background()

	p1, err := svc.List(ctx, ListQuery{Mid: midPtr(Mid(1)), Page: 1, PerPage: 2})
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if p1.Total != 5 || len(p1.Items) != 2 || p1.Items[0].ID != 1 || p1.Items[1].ID != 2 {
		t.Fatalf("page1 = total %d items %+v, want total 5 items [1 2]", p1.Total, p1.Items)
	}

	p2, err := svc.List(ctx, ListQuery{Mid: midPtr(Mid(1)), Page: 2, PerPage: 2})
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if p2.Total != 5 || len(p2.Items) != 2 || p2.Items[0].ID != 3 || p2.Items[1].ID != 4 {
		t.Fatalf("page2 = total %d items %+v, want total 5 items [3 4]", p2.Total, p2.Items)
	}

	// Last partial page still reports the full total.
	p3, err := svc.List(ctx, ListQuery{Mid: midPtr(Mid(1)), Page: 3, PerPage: 2})
	if err != nil {
		t.Fatalf("page3: %v", err)
	}
	if p3.Total != 5 || len(p3.Items) != 1 || p3.Items[0].ID != 5 {
		t.Fatalf("page3 = total %d items %+v, want total 5 items [5]", p3.Total, p3.Items)
	}

	// Page past the end: empty items but total still reflects the filtered set.
	p4, err := svc.List(ctx, ListQuery{Mid: midPtr(Mid(1)), Page: 4, PerPage: 2})
	if err != nil {
		t.Fatalf("page4: %v", err)
	}
	if p4.Total != 5 || len(p4.Items) != 0 {
		t.Fatalf("page4 = total %d items %+v, want total 5 items []", p4.Total, p4.Items)
	}
}

func TestListInvalidPageOrPerPageReturnsEmpty(t *testing.T) {
	svc, _ := newSvc(Class{ID: 1, Name: "一", Mid: Mid(1)})
	ctx := context.Background()

	for _, q := range []ListQuery{
		{Page: 0, PerPage: 2},
		{Page: 1, PerPage: 0},
		{Page: -1, PerPage: 2},
	} {
		got, err := svc.List(ctx, q)
		if err != nil {
			t.Fatalf("List(%+v): %v", q, err)
		}
		if len(got.Items) != 0 {
			t.Fatalf("List(%+v) items = %+v, want empty", q, got.Items)
		}
		// Total still counts the filtered rows; only the page window is empty.
		if got.Total != 1 {
			t.Fatalf("List(%+v) total = %d, want 1", q, got.Total)
		}
	}
}

func TestListOutOfSetMidMatchesNothing(t *testing.T) {
	svc, _ := newSvc(Class{ID: 1, Name: "一", Mid: Mid(1)})
	// Mid 99 is a valid int8 but not in AllowedMids. The service mirrors v11 by
	// not re-validating here (the HTTP layer rejects it): it just filters and
	// returns an empty page with total 0.
	got, err := svc.List(context.Background(), ListQuery{Mid: midPtr(Mid(99)), Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List(mid=99): %v", err)
	}
	if got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("List(mid=99) = total %d items %+v, want 0/[]", got.Total, got.Items)
	}
}

func TestListStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(failingStore{err: boom})

	if _, err := svc.List(context.Background(), ListQuery{Page: 1, PerPage: 20}); !errors.Is(err, boom) {
		t.Fatalf("List error = %v, want %v", err, boom)
	}
}
