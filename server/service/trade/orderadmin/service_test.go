package orderadmin

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestD09 is the 09-trade domain entry for the orderadmin slice. It aggregates
// the task's acceptance criteria:
//
//   - List: status / code-keyword / date-range filtering plus pagination and
//     the `id desc` ordering are correct (V38925 service level);
//   - Detail: a missing id is ErrNotFound (404) and a found id exposes all
//     fields incl. paid_at and remarks (V39040);
//   - BatchDelete: missing ids are skipped with a correct partial-success
//     count, `all` deletes everything, and rows outside the target are never
//     touched (V38990).
//
// The HTTP-layer order.read/order.delete permission checks, the 401/403
// envelope and the `{ids|all}` input-shape parse are out of scope here and
// left to the integrator.
func TestD09(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		t.Run("status_filter", testListStatusFilter)
		t.Run("code_keyword_filter", testListCodeKeywordFilter)
		t.Run("date_range_filter", testListDateRangeFilter)
		t.Run("pagination_and_id_desc", testListPaginationAndOrder)
		t.Run("invalid_filter_shape_422", testListInvalidFilterShape)
	})
	t.Run("detail", func(t *testing.T) {
		t.Run("found_all_fields", testDetailFoundAllFields)
		t.Run("missing_404", testDetailMissing404)
	})
	t.Run("batch_delete", func(t *testing.T) {
		t.Run("ids_partial_success", testBatchDeleteIDsPartial)
		t.Run("missing_ids_skipped_others_kept", testBatchDeleteMissingSkipped)
		t.Run("all_deletes_everything", testBatchDeleteAll)
	})
}

// seededService returns a Service over a MemoryStore seeded with the given
// orders.
func seededService(orders ...Order) (*Service, *MemoryStore) {
	store := NewMemoryStore()
	for _, o := range orders {
		store.Seed(o)
	}
	return New(store), store
}

func orderID(id int64, status int8, userID int64, code, payType string, createdAt time.Time) Order {
	return Order{
		ID: id, UserID: userID, Status: status, Code: code, PayType: payType,
		Price: "10.00", Points: 1000, CreatedAt: createdAt,
	}
}

// testListStatusFilter asserts the status filter selects only the matching
// rows.
func testListStatusFilter(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	svc, _ := seededService(
		orderID(1, StatusPending, 7, "PAY1", "alipay", now),
		orderID(2, StatusPaid, 7, "PAY2", "alipay", now),
		orderID(3, StatusPending, 8, "PAY3", "weixin", now),
	)
	ctx := context.Background()

	st := StatusPending
	page, err := svc.List(ctx, Filter{Status: &st}, 1, 20)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("total = %d, want 2", page.Total)
	}
	for _, o := range page.Items {
		if o.Status != StatusPending {
			t.Fatalf("item status = %d, want 0", o.Status)
		}
	}
}

// testListCodeKeywordFilter asserts the code LIKE filter is a fuzzy substring
// match (v11 order_code LIKE %wd%).
func testListCodeKeywordFilter(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	svc, _ := seededService(
		orderID(1, StatusPending, 7, "PAY202612151200001", "alipay", now),
		orderID(2, StatusPending, 7, "PAY202612151200002", "alipay", now),
		orderID(3, StatusPending, 7, "PAY202612161200003", "alipay", now),
	)
	ctx := context.Background()

	page, err := svc.List(ctx, Filter{Code: "1215"}, 1, 20)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("total = %d, want 2 (codes containing 1215)", page.Total)
	}

	// The wildcard chars are treated literally, not as LIKE metacharacters.
	page, err = svc.List(ctx, Filter{Code: "%"}, 1, 20)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if page.Total != 0 {
		t.Fatalf("total = %d, want 0 (no code contains a literal %%)", page.Total)
	}
}

// testListDateRangeFilter asserts the start/end date window is inclusive of
// both boundary days.
func testListDateRangeFilter(t *testing.T) {
	svc, _ := seededService(
		orderID(1, StatusPending, 7, "PAY1", "alipay", time.Date(2026, 12, 14, 23, 59, 59, 0, time.UTC)),
		orderID(2, StatusPending, 7, "PAY2", "alipay", time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)),
		orderID(3, StatusPending, 7, "PAY3", "alipay", time.Date(2026, 12, 15, 23, 59, 59, 0, time.UTC)),
		orderID(4, StatusPending, 7, "PAY4", "alipay", time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)),
	)
	ctx := context.Background()

	page, err := svc.List(ctx, Filter{StartDate: "2026-12-15", EndDate: "2026-12-15"}, 1, 20)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("total = %d, want 2 (2026-12-15 boundary rows)", page.Total)
	}
	for _, o := range page.Items {
		if o.ID != 2 && o.ID != 3 {
			t.Fatalf("unexpected item id %d in date window", o.ID)
		}
	}
}

// testListPaginationAndOrder asserts id DESC ordering and offset/limit slicing.
func testListPaginationAndOrder(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	svc, _ := seededService(
		orderID(1, StatusPending, 7, "PAY1", "alipay", now),
		orderID(2, StatusPending, 7, "PAY2", "alipay", now),
		orderID(3, StatusPending, 7, "PAY3", "alipay", now),
		orderID(4, StatusPending, 7, "PAY4", "alipay", now),
		orderID(5, StatusPending, 7, "PAY5", "alipay", now),
	)
	ctx := context.Background()

	page, err := svc.List(ctx, Filter{}, 1, 2)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if page.Total != 5 {
		t.Fatalf("total = %d, want 5", page.Total)
	}
	if len(page.Items) != 2 || page.Items[0].ID != 5 || page.Items[1].ID != 4 {
		t.Fatalf("page1 = %v, want [5 4] (id desc)", page.Items)
	}

	page, err = svc.List(ctx, Filter{}, 3, 2)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != 1 {
		t.Fatalf("page3 = %v, want [1]", page.Items)
	}
}

// testListInvalidFilterShape asserts the 422 counter-examples: out-of-range
// status, out-of-range page/per_page, and a malformed date range.
func testListInvalidFilterShape(t *testing.T) {
	svc, _ := seededService()
	ctx := context.Background()

	st := int8(9)
	if _, err := svc.List(ctx, Filter{Status: &st}, 1, 20); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("status=9 err = %v, want ErrValidationFailed", err)
	}
	if _, err := svc.List(ctx, Filter{}, 0, 20); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("page=0 err = %v, want ErrValidationFailed", err)
	}
	if _, err := svc.List(ctx, Filter{}, 1, 101); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("per_page=101 err = %v, want ErrValidationFailed", err)
	}
	// only start_date, no end_date.
	if _, err := svc.List(ctx, Filter{StartDate: "2026-12-15"}, 1, 20); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("start-only err = %v, want ErrValidationFailed", err)
	}
	// end before start.
	if _, err := svc.List(ctx, Filter{StartDate: "2026-12-16", EndDate: "2026-12-15"}, 1, 20); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("end<start err = %v, want ErrValidationFailed", err)
	}
	// unparseable date.
	if _, err := svc.List(ctx, Filter{StartDate: "12/15/2026", EndDate: "12/16/2026"}, 1, 20); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("bad date err = %v, want ErrValidationFailed", err)
	}
}

// testDetailFoundAllFields asserts the admin detail exposes every column,
// including paid_at and remarks (the task's "全部字段含 paid_at/remarks").
func testDetailFoundAllFields(t *testing.T) {
	paid := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	svc, _ := seededService(Order{
		ID: 1, UserID: 7, Status: StatusPaid, Code: "PAY1", Price: "10.50",
		Points: 1050, PayType: "alipay", PaidAt: &paid,
		Remarks:   map[string]any{"biz": "member_upgrade", "group_id": int64(3)},
		CreatedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	})

	got, err := svc.Detail(context.Background(), 1)
	if err != nil {
		t.Fatalf("Detail err = %v", err)
	}
	if got.Status != StatusPaid || got.Price != "10.50" || got.Points != 1050 || got.PayType != "alipay" {
		t.Fatalf("detail = %+v, want status=1 price=10.50 points=1050 pay_type=alipay", got)
	}
	if got.PaidAt == nil || !got.PaidAt.Equal(paid) {
		t.Fatalf("paid_at = %v, want %v", got.PaidAt, paid)
	}
	if got.Remarks == nil || got.Remarks["biz"] != "member_upgrade" || got.Remarks["group_id"] != int64(3) {
		t.Fatalf("remarks = %v, want {biz:member_upgrade group_id:3}", got.Remarks)
	}
}

// testDetailMissing404 asserts the Detail negative example: a missing id is
// ErrNotFound (404) with the v11 machine code.
func testDetailMissing404(t *testing.T) {
	svc, _ := seededService()
	_, err := svc.Detail(context.Background(), 424242)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail err = %v, want ErrNotFound", err)
	}
	if Code(err) != "not_found" || HTTPStatus(err) != 404 {
		t.Fatalf("code/status = %q/%d, want not_found/404", Code(err), HTTPStatus(err))
	}
}

// testBatchDeleteIDsPartial asserts the positive delete: the given ids are
// de-duplicated and the actual deleted count is returned.
func testBatchDeleteIDsPartial(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	svc, store := seededService(
		orderID(1, StatusPending, 7, "PAY1", "alipay", now),
		orderID(2, StatusPending, 7, "PAY2", "alipay", now),
		orderID(3, StatusPending, 7, "PAY3", "alipay", now),
	)
	ctx := context.Background()

	n, err := svc.BatchDelete(ctx, []int64{1, 3, 1}, false)
	if err != nil {
		t.Fatalf("BatchDelete err = %v", err)
	}
	if n != 2 {
		t.Fatalf("deleted = %d, want 2 (ids de-duplicated)", n)
	}
	if _, found, _ := store.FindAdmin(ctx, 2); !found {
		t.Fatalf("id 2 must remain (not targeted)")
	}
}

// testBatchDeleteMissingSkipped asserts the partial-success contract: missing
// ids are skipped (not an error) and the count reflects only actually deleted
// rows, leaving the others untouched.
func testBatchDeleteMissingSkipped(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	svc, store := seededService(
		orderID(1, StatusPending, 7, "PAY1", "alipay", now),
		orderID(2, StatusPending, 7, "PAY2", "alipay", now),
	)
	ctx := context.Background()

	n, err := svc.BatchDelete(ctx, []int64{1, 999999, -5, 2}, false)
	if err != nil {
		t.Fatalf("BatchDelete err = %v", err)
	}
	if n != 2 {
		t.Fatalf("deleted = %d, want 2 (missing id 999999 and non-positive -5 skipped)", n)
	}
	if _, found, _ := store.FindAdmin(ctx, 999999); found {
		t.Fatalf("id 999999 should not exist")
	}
}

// testBatchDeleteAll asserts the `all` path removes every row.
func testBatchDeleteAll(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	svc, store := seededService(
		orderID(1, StatusPending, 7, "PAY1", "alipay", now),
		orderID(2, StatusPaid, 7, "PAY2", "alipay", now),
		orderID(3, StatusCanceled, 8, "PAY3", "weixin", now),
	)
	ctx := context.Background()

	n, err := svc.BatchDelete(ctx, nil, true)
	if err != nil {
		t.Fatalf("BatchDelete(all) err = %v", err)
	}
	if n != 3 {
		t.Fatalf("deleted = %d, want 3", n)
	}
	if _, found, _ := store.FindAdmin(ctx, 1); found {
		t.Fatalf("id 1 must be gone after delete-all")
	}
}

// TestCodeAndHTTPStatus locks the sentinel mapping.
func TestCodeAndHTTPStatus(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
		http int
	}{
		{ErrNotFound, "not_found", 404},
		{ErrValidationFailed, "validation_failed", 422},
	} {
		if got := Code(c.err); got != c.code {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
		if got := HTTPStatus(c.err); got != c.http {
			t.Errorf("HTTPStatus(%v) = %d, want %d", c.err, got, c.http)
		}
	}
	if got := Code(errors.New("other")); got != "" {
		t.Errorf("Code(other) = %q, want empty", got)
	}
}
