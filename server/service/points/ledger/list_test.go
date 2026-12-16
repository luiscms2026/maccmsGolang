package ledger

import (
	"context"
	"errors"
	"testing"
	"time"
)

// recordAt records one entry at a fixed created_at instant for deterministic
// date-range tests. The idempotency key is derived from the instant so every
// distinct timestamp is a distinct key.
func recordAt(t *testing.T, store *MemoryStore, svc *Service, uid int64, bizType string, delta int64, at time.Time) *Entry {
	t.Helper()
	store.Now = func() time.Time { return at }
	e, err := svc.Record(context.Background(), uid, bizType, at.Format("20060102150405.000000000"), delta, "", "")
	if err != nil {
		t.Fatalf("recordAt(%s): %v", at, err)
	}
	return e
}

func list(t *testing.T, svc *Service, uid int64, bizType, start, end string, page, perPage int) *ListResult {
	t.Helper()
	r, err := svc.List(context.Background(), uid, bizType, start, end, page, perPage)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return r
}

// TestListFiltersByBizType locks the biz_type filter: an empty value returns
// all types, a specific type returns only that type.
func TestListFiltersByBizType(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 0, 0)

	recordAt(t, store, svc, 1, BizSignIn, 5, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	recordAt(t, store, svc, 1, BizTaskReward, 10, time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC))
	recordAt(t, store, svc, 1, BizSignIn, 5, time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))

	if got := list(t, svc, 1, "", "", "", 1, 20); got.Total != 3 || len(got.Items) != 3 {
		t.Fatalf("all biz types: total=%d items=%d, want 3/3", got.Total, len(got.Items))
	}
	if got := list(t, svc, 1, BizSignIn, "", "", 1, 20); got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("biz_type=sign_in: total=%d items=%d, want 2/2", got.Total, len(got.Items))
	}
	for _, e := range list(t, svc, 1, BizSignIn, "", "", 1, 20).Items {
		if e.BizType != BizSignIn {
			t.Fatalf("biz_type filter leaked %q", e.BizType)
		}
	}
	if got := list(t, svc, 1, BizRecharge, "", "", 1, 20); got.Total != 0 {
		t.Fatalf("biz_type=recharge: total=%d, want 0", got.Total)
	}
}

// TestListDateRangeInclusive locks the inclusive [start 00:00:00, end 23:59:59]
// created_at window, including both boundaries.
func TestListDateRangeInclusive(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 0, 0)

	recordAt(t, store, svc, 1, BizSignIn, 5, time.Date(2026, 12, 16, 23, 59, 59, 0, time.UTC))     // out (before)
	recordAt(t, store, svc, 1, BizSignIn, 5, time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC))        // in (lower bound)
	recordAt(t, store, svc, 1, BizTaskReward, 5, time.Date(2026, 12, 17, 23, 59, 59, 0, time.UTC)) // in (upper bound)
	recordAt(t, store, svc, 1, BizSignIn, 5, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC))        // out (after)

	got := list(t, svc, 1, "", "2026-12-17", "2026-12-17", 1, 20)
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("date range: total=%d items=%d, want 2/2", got.Total, len(got.Items))
	}
	for _, e := range got.Items {
		if e.CreatedAt < "2026-12-17 00:00:00" || e.CreatedAt > "2026-12-17 23:59:59" {
			t.Fatalf("date range leaked %q", e.CreatedAt)
		}
	}
}

// TestListPagination locks 1-based pagination and the running total.
func TestListPagination(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 0, 0)

	for i := 0; i < 5; i++ {
		recordAt(t, store, svc, 1, BizSignIn, int64(i+1), time.Date(2026, 12, 17, 0, 0, i, 0, time.UTC))
	}

	got := list(t, svc, 1, "", "", "", 2, 2)
	if got.Total != 5 || got.Page != 2 || got.PerPage != 2 || len(got.Items) != 2 {
		t.Fatalf("page 2/2: total=%d page=%d per_page=%d items=%d, want 5/2/2/2", got.Total, got.Page, got.PerPage, len(got.Items))
	}
	// id DESC over ids 5..1: page 1 holds [5,4], page 2 holds [3,2].
	if got.Items[0].ID != 3 || got.Items[1].ID != 2 {
		t.Fatalf("page 2 ids = [%d,%d], want [3,2]", got.Items[0].ID, got.Items[1].ID)
	}

	last := list(t, svc, 1, "", "", "", 3, 2)
	if last.Total != 5 || len(last.Items) != 1 {
		t.Fatalf("page 3/2: total=%d items=%d, want 5/1", last.Total, len(last.Items))
	}
	if last.Items[0].ID != 1 {
		t.Fatalf("last page id = %d, want 1", last.Items[0].ID)
	}

	past := list(t, svc, 1, "", "", "", 9, 2)
	if len(past.Items) != 0 {
		t.Fatalf("past-end page items=%d, want 0", len(past.Items))
	}
}

// TestListOrderByIdDesc locks the id-DESC ordering.
func TestListOrderByIdDesc(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 0, 0)

	for i := 0; i < 4; i++ {
		recordAt(t, store, svc, 1, BizSignIn, int64(i+1), time.Date(2026, 12, 17, 0, 0, i, 0, time.UTC))
	}
	got := list(t, svc, 1, "", "", "", 1, 20)
	if len(got.Items) != 4 {
		t.Fatalf("items=%d, want 4", len(got.Items))
	}
	for i := 1; i < len(got.Items); i++ {
		if got.Items[i-1].ID <= got.Items[i].ID {
			t.Fatalf("not id DESC: [%d]=%d then [%d]=%d", i-1, got.Items[i-1].ID, i, got.Items[i].ID)
		}
	}
}

// TestListDoesNotLeakOtherUsers locks the cross-user isolation at the store
// boundary (the API layer still owns authorization).
func TestListDoesNotLeakOtherUsers(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 0, 0)
	seed(store, 2, 0, 0)

	recordAt(t, store, svc, 1, BizSignIn, 5, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	recordAt(t, store, svc, 2, BizSignIn, 99, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))

	got := list(t, svc, 1, "", "", "", 1, 20)
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].UserID != 1 {
		t.Fatalf("uid=1 list = total %d items %d, want 1/1 with only uid 1", got.Total, len(got.Items))
	}
}

// TestListDateValidation locks the assertDateRange failure branches: unpaired
// dates, inverted dates, unparseable dates, and page/per_page below 1.
func TestListDateValidation(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 0, 0)
	recordAt(t, store, svc, 1, BizSignIn, 5, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))

	cases := []struct {
		name                string
		bizType, start, end string
		page, perPage       int
	}{
		{"unpaired start", "", "2026-12-17", "", 1, 20},
		{"unpaired end", "", "", "2026-12-17", 1, 20},
		{"inverted", "", "2026-12-18", "2026-12-17", 1, 20},
		{"bad start", "", "not-a-date", "2026-12-17", 1, 20},
		{"bad end", "", "2026-12-17", "not-a-date", 1, 20},
		{"page zero", "", "", "", 0, 20},
		{"per_page zero", "", "", "", 1, 0},
		{"page negative", "", "", "", -1, 20},
	}
	for _, c := range cases {
		if _, err := svc.List(context.Background(), 1, c.bizType, c.start, c.end, c.page, c.perPage); !errors.Is(err, ErrValidation) {
			t.Fatalf("%s: err = %v, want ErrValidation", c.name, err)
		}
	}
}

// TestListReadOnly locks that List never mutates the balance or the ledger.
func TestListReadOnly(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 42, 7)
	recordAt(t, store, svc, 1, BizSignIn, 5, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))

	before := store.RowCount()
	_ = list(t, svc, 1, "", "", "", 1, 20)
	if store.RowCount() != before {
		t.Fatalf("List wrote rows: %d -> %d", before, store.RowCount())
	}
	if p, f, _ := store.Account(1); p != 47 || f != 7 {
		t.Fatalf("List changed balance: points=%d frozen=%d, want 47/7", p, f)
	}
}

// TestListEmptyLedger locks the empty-ledger and empty-result shapes.
func TestListEmptyLedger(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	seed(store, 1, 0, 0)

	got := list(t, svc, 1, "", "", "", 1, 20)
	if got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("empty ledger: total=%d items=%d, want 0/0", got.Total, len(got.Items))
	}
}

// storeWithoutLister wraps a Store without exposing a LedgerLister, so List
// must fail closed with ErrInternal. It embeds the Store interface (whose method
// set does not include ListEntries), not the concrete MemoryStore, so no
// ListEntries is promoted.
type storeWithoutLister struct{ Store }

// TestListUnsupportedStore locks the fail-closed behaviour when the backing
// store cannot list.
func TestListUnsupportedStore(t *testing.T) {
	svc := New(&storeWithoutLister{Store: NewMemoryStore()}, nil, nil)
	if _, err := svc.List(context.Background(), 1, "", "", "", 1, 20); !errors.Is(err, ErrInternal) {
		t.Fatalf("err = %v, want ErrInternal", err)
	}
}
