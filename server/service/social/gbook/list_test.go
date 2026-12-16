package gbook

import "testing"

func TestListDisabled(t *testing.T) {
	svc := newSvc(Config{}, NewMemoryStore(), nil, nil, nil)
	if _, err := svc.List(ctx(), nil, 0, 1, 20); Code(err) != CodeGbookDisabled {
		t.Fatalf("List on disabled board = %v, want gbook_disabled", err)
	}
}

// TestListVisibilityOwnPendingRows is the core positive example: a logged-in
// member reads their own pending/blocked (status=0) rows, while those rows stay
// invisible to guests and to other members. Only status=1 rows are public.
func TestListVisibilityOwnPendingRows(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 1, RID: 0, UserID: 0, Status: 1, Name: "游客甲", Content: "public1", CreatedAt: "2026-01-01 00:00:01"},
		Row{ID: 2, RID: 0, UserID: 7, Status: 0, Name: "爱丽丝", Content: "my pending", CreatedAt: "2026-01-01 00:00:02"},
		Row{ID: 3, RID: 0, UserID: 7, Status: 1, Name: "爱丽丝", Content: "my approved", CreatedAt: "2026-01-01 00:00:03"},
		Row{ID: 4, RID: 0, UserID: 8, Status: 0, Name: "鲍勃", Content: "other pending", CreatedAt: "2026-01-01 00:00:04"},
	)
	svc := newSvc(enabledCfg(), store, nil, nil, nil)

	// The author of rows 2/3 sees their own pending row plus every status=1 row.
	got, err := svc.List(ctx(), &Viewer{ID: 7}, 0, 1, 100)
	if err != nil {
		t.Fatalf("List(viewer 7): %v", err)
	}
	if got.Total != 3 || len(got.Items) != 3 {
		t.Fatalf("viewer 7 total/items = %d/%d, want 3/3", got.Total, len(got.Items))
	}
	want := map[int64]bool{1: true, 2: true, 3: true}
	for _, it := range got.Items {
		if !want[it.ID] {
			t.Fatalf("viewer 7 saw unexpected id %d (status %d)", it.ID, it.Status)
		}
		if it.ID == 4 {
			t.Fatal("viewer 7 must not see another user's pending row")
		}
	}

	// A guest sees only status=1 rows.
	guest, err := svc.List(ctx(), nil, 0, 1, 100)
	if err != nil {
		t.Fatalf("List(guest): %v", err)
	}
	if guest.Total != 2 || len(guest.Items) != 2 {
		t.Fatalf("guest total/items = %d/%d, want 2/2", guest.Total, len(guest.Items))
	}
	for _, it := range guest.Items {
		if it.Status != 1 {
			t.Fatalf("guest saw non-approved id %d status %d", it.ID, it.Status)
		}
	}

	// A different member sees their own pending row but not user 7's.
	other, err := svc.List(ctx(), &Viewer{ID: 8}, 0, 1, 100)
	if err != nil {
		t.Fatalf("List(viewer 8): %v", err)
	}
	if other.Total != 3 || len(other.Items) != 3 {
		t.Fatalf("viewer 8 total/items = %d/%d, want 3/3", other.Total, len(other.Items))
	}
	for _, it := range other.Items {
		if it.ID == 2 {
			t.Fatal("viewer 8 must not see user 7's pending row")
		}
	}
}

func TestListOrderingAndPagination(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 1, RID: 0, UserID: 0, Status: 1, Name: "a", Content: "c1", CreatedAt: "2026-01-01 00:00:01"},
		Row{ID: 2, RID: 0, UserID: 0, Status: 1, Name: "b", Content: "c2", CreatedAt: "2026-01-01 00:00:03"},
		Row{ID: 3, RID: 0, UserID: 0, Status: 1, Name: "c", Content: "c3", CreatedAt: "2026-01-01 00:00:02"},
		Row{ID: 4, RID: 0, UserID: 0, Status: 1, Name: "d", Content: "c4", CreatedAt: "2026-01-01 00:00:03"},
	)
	svc := newSvc(enabledCfg(), store, nil, nil, nil)

	got, err := svc.List(ctx(), nil, 0, 1, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	// created_at desc, then id desc: [4, 2, 3, 1].
	want := []int64{4, 2, 3, 1}
	if len(got.Items) != len(want) {
		t.Fatalf("items = %d, want %d", len(got.Items), len(want))
	}
	for i, w := range want {
		if got.Items[i].ID != w {
			t.Fatalf("order[%d] = %d, want %d", i, got.Items[i].ID, w)
		}
	}

	// Page 2 of perPage=2 yields the tail [3, 1].
	page2, err := svc.List(ctx(), nil, 0, 2, 2)
	if err != nil {
		t.Fatalf("List(page 2): %v", err)
	}
	if page2.Total != 4 || page2.Page != 2 || page2.PerPage != 2 {
		t.Fatalf("page meta = %+v", page2)
	}
	if len(page2.Items) != 2 || page2.Items[0].ID != 3 || page2.Items[1].ID != 1 {
		t.Fatalf("page2 items = %+v", page2.Items)
	}
}

func TestListRidPartition(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 1, RID: 0, UserID: 0, Status: 1, Name: "a", Content: "p0", CreatedAt: "2026-01-01 00:00:01"},
		Row{ID: 2, RID: 1001, UserID: 0, Status: 1, Name: "b", Content: "p1001", CreatedAt: "2026-01-01 00:00:02"},
	)
	svc := newSvc(enabledCfg(), store, nil, nil, nil)

	got, err := svc.List(ctx(), nil, 1001, 1, 100)
	if err != nil {
		t.Fatalf("List(rid=1001): %v", err)
	}
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != 2 {
		t.Fatalf("rid=1001 got %+v, want only row 2", got)
	}

	// A negative or oversized rid matches no partition (it is not clamped to 0,
	// unlike the submit path's normalizeRID).
	for _, rid := range []int64{-1, RidMax + 1} {
		got, err := svc.List(ctx(), nil, rid, 1, 100)
		if err != nil {
			t.Fatalf("List(rid=%d): %v", rid, err)
		}
		if got.Total != 0 || len(got.Items) != 0 {
			t.Fatalf("List(rid=%d) = %+v, want empty", rid, got)
		}
	}
}

func TestListRestoresContentAndReply(t *testing.T) {
	repliedAt := "2026-01-02 10:00:00"
	store := NewMemoryStore(
		Row{ID: 1, RID: 0, UserID: 0, Status: 1, Name: "游客", Content: ForStorage(`A&B<C`), Reply: FilterXss("回复<em>"), RepliedAt: &repliedAt, CreatedAt: "2026-01-01 00:00:01"},
	)
	svc := newSvc(enabledCfg(), store, nil, nil, nil)
	got, err := svc.List(ctx(), nil, 0, 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(got.Items))
	}
	it := got.Items[0]
	// Content restored one level from the double-escaped stored form.
	if it.Content != Restore(ForStorage(`A&B<C`)) {
		t.Fatalf("content = %q, want %q", it.Content, Restore(ForStorage(`A&B<C`)))
	}
	// Reply restored one level from the single-escaped admin stored form.
	if it.Reply != Restore(FilterXss("回复<em>")) {
		t.Fatalf("reply = %q, want %q", it.Reply, Restore(FilterXss("回复<em>")))
	}
	if it.RepliedAt != repliedAt {
		t.Fatalf("replied_at = %q, want %q", it.RepliedAt, repliedAt)
	}
	if it.UserName != "游客" {
		t.Fatalf("user_name = %q, want 游客", it.UserName)
	}
}

func TestListPageBounds(t *testing.T) {
	svc := newSvc(enabledCfg(), NewMemoryStore(), nil, nil, nil)
	if _, err := svc.List(ctx(), nil, 0, PageMax+1, 20); Code(err) != CodeValidationFailed {
		t.Fatalf("page > PageMax = %v, want validation_failed", err)
	}
	if _, err := svc.List(ctx(), nil, 0, 1, PerPageMax+1); Code(err) != CodeValidationFailed {
		t.Fatalf("perPage > PerPageMax = %v, want validation_failed", err)
	}
}

// Ensure the list uses config.gbook.pagesize as the per_page default.
func TestListPerPageConfigDefault(t *testing.T) {
	cfg := enabledCfg()
	cfg.PageSize = 3
	store := NewMemoryStore(
		Row{ID: 1, RID: 0, UserID: 0, Status: 1, Name: "a", Content: "c1", CreatedAt: "2026-01-01 00:00:01"},
		Row{ID: 2, RID: 0, UserID: 0, Status: 1, Name: "b", Content: "c2", CreatedAt: "2026-01-01 00:00:02"},
		Row{ID: 3, RID: 0, UserID: 0, Status: 1, Name: "c", Content: "c3", CreatedAt: "2026-01-01 00:00:03"},
		Row{ID: 4, RID: 0, UserID: 0, Status: 1, Name: "d", Content: "c4", CreatedAt: "2026-01-01 00:00:04"},
	)
	svc := newSvc(cfg, store, nil, nil, nil)

	got, err := svc.List(ctx(), nil, 0, 1, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got.PerPage != 3 {
		t.Fatalf("perPage = %d, want config default 3", got.PerPage)
	}
	if len(got.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(got.Items))
	}
	if got.Total != 4 {
		t.Fatalf("total = %d, want 4", got.Total)
	}
}
