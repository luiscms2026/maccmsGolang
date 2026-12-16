package taskboard

import (
	"context"
	"strings"
	"testing"
)

func intPtr(i int) *int { return &i }

func TestAdminListDefaultsAndOrder(t *testing.T) {
	store := NewMemoryStore()
	svc := NewFeedback(store)
	store.SeedFeedback(FeedbackRow{ID: 1, ResponseID: "resp_000000000000000000000001", Kind: KindFeedback, Rating: "up"})
	store.SeedFeedback(FeedbackRow{ID: 2, ResponseID: "resp_000000000000000000000002", Kind: KindBugReport})

	page, err := svc.AdminList(context.Background(), FeedbackQuery{})
	if err != nil {
		t.Fatalf("AdminList() error = %v", err)
	}
	if page.Page != 1 || page.PerPage != FeedbackPerPageDefault {
		t.Fatalf("page/per_page = %d/%d, want 1/20 defaults", page.Page, page.PerPage)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("total=%d items=%d, want 2/2", page.Total, len(page.Items))
	}
	// id DESC.
	if page.Items[0].ID != 2 || page.Items[1].ID != 1 {
		t.Fatalf("order = [%d, %d], want [2, 1]", page.Items[0].ID, page.Items[1].ID)
	}
}

func TestAdminListValidation(t *testing.T) {
	store := NewMemoryStore()
	svc := NewFeedback(store)

	kind := "bogus"
	rating := "sideways"
	responseID := "not-a-response-id"
	cases := []struct {
		name string
		q    FeedbackQuery
	}{
		{"page below 1", FeedbackQuery{Page: intPtr(-1)}},
		{"page zero", FeedbackQuery{Page: intPtr(0)}},
		{"per_page below 1", FeedbackQuery{PerPage: intPtr(-1)}},
		{"per_page zero", FeedbackQuery{PerPage: intPtr(0)}},
		{"per_page above 100", FeedbackQuery{PerPage: intPtr(101)}},
		{"bad kind", FeedbackQuery{Kind: &kind}},
		{"bad rating", FeedbackQuery{Rating: &rating}},
		{"bad response_id", FeedbackQuery{ResponseID: &responseID}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := svc.AdminList(context.Background(), c.q); Code(err) != "validation_failed" {
				t.Fatalf("code = %q, want validation_failed (err=%v)", Code(err), err)
			}
		})
	}
}

func TestAdminListFilters(t *testing.T) {
	store := NewMemoryStore()
	svc := NewFeedback(store)
	store.SeedFeedback(FeedbackRow{ID: 1, ResponseID: "resp_000000000000000000000001", Kind: KindFeedback, Rating: "up"})
	store.SeedFeedback(FeedbackRow{ID: 2, ResponseID: "resp_000000000000000000000002", Kind: KindFeedback, Rating: "down"})
	store.SeedFeedback(FeedbackRow{ID: 3, ResponseID: "resp_000000000000000000000003", Kind: KindBugReport, Rating: "down"})

	kind := KindFeedback
	page, err := svc.AdminList(context.Background(), FeedbackQuery{Kind: &kind})
	if err != nil {
		t.Fatalf("AdminList(kind) error = %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("kind filter total=%d items=%d, want 2/2", page.Total, len(page.Items))
	}

	rating := "down"
	page, err = svc.AdminList(context.Background(), FeedbackQuery{Rating: &rating})
	if err != nil {
		t.Fatalf("AdminList(rating) error = %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("rating filter total=%d, want 2", page.Total)
	}

	rid := "resp_000000000000000000000003"
	page, err = svc.AdminList(context.Background(), FeedbackQuery{ResponseID: &rid})
	if err != nil {
		t.Fatalf("AdminList(response_id) error = %v", err)
	}
	if page.Total != 1 || page.Items[0].ID != 3 {
		t.Fatalf("response_id filter total=%d items=%v, want id 3", page.Total, page.Items)
	}
}

func TestAdminListAnswerTruncationAndUserID(t *testing.T) {
	store := NewMemoryStore()
	svc := NewFeedback(store)
	rid := "resp_000000000000000000000001"
	long := strings.Repeat("答", 250)
	store.SeedAnswer(rid, long)
	store.SeedFeedback(FeedbackRow{ID: 1, ResponseID: rid, Kind: KindFeedback, Rating: "up", UserID: 42})

	page, err := svc.AdminList(context.Background(), FeedbackQuery{})
	if err != nil {
		t.Fatalf("AdminList() error = %v", err)
	}
	got := page.Items[0]
	if got.UserID != 42 {
		t.Fatalf("user_id = %d, want 42", got.UserID)
	}
	if len([]rune(got.Answer)) != AnswerTruncate {
		t.Fatalf("answer runes = %d, want truncated to %d", len([]rune(got.Answer)), AnswerTruncate)
	}
	if got.Answer != strings.Repeat("答", AnswerTruncate) {
		t.Fatalf("answer prefix mismatch")
	}
}

func TestAdminListAnswerMissing(t *testing.T) {
	store := NewMemoryStore()
	svc := NewFeedback(store)
	store.SeedFeedback(FeedbackRow{ID: 1, ResponseID: "resp_000000000000000000000001", Kind: KindFeedback})

	page, err := svc.AdminList(context.Background(), FeedbackQuery{})
	if err != nil {
		t.Fatalf("AdminList() error = %v", err)
	}
	if page.Items[0].Answer != "" {
		t.Fatalf("answer = %q, want empty (no assistant message)", page.Items[0].Answer)
	}
}

func TestAdminListDetailDecode(t *testing.T) {
	store := NewMemoryStore()
	svc := NewFeedback(store)
	store.SeedFeedback(FeedbackRow{ID: 1, ResponseID: "resp_000000000000000000000001", Kind: KindFeedback, Detail: sPtr(`{"browser":"safari"}`)})
	store.SeedFeedback(FeedbackRow{ID: 2, ResponseID: "resp_000000000000000000000002", Kind: KindFeedback, Detail: nil})
	store.SeedFeedback(FeedbackRow{ID: 3, ResponseID: "resp_000000000000000000000003", Kind: KindFeedback, Detail: sPtr(`{}`)})

	page, err := svc.AdminList(context.Background(), FeedbackQuery{})
	if err != nil {
		t.Fatalf("AdminList() error = %v", err)
	}
	byID := map[int64]FeedbackItem{}
	for _, it := range page.Items {
		byID[it.ID] = it
	}
	if m, ok := byID[1].Detail.(map[string]any); !ok || m["browser"] != "safari" {
		t.Fatalf("detail[1] = %#v, want decoded {browser:safari}", byID[1].Detail)
	}
	for _, id := range []int64{2, 3} {
		if m, ok := byID[id].Detail.(map[string]any); !ok || len(m) != 0 {
			t.Fatalf("detail[%d] = %#v, want empty object", id, byID[id].Detail)
		}
	}
}

func TestAdminListRatingNull(t *testing.T) {
	store := NewMemoryStore()
	svc := NewFeedback(store)
	store.SeedFeedback(FeedbackRow{ID: 1, ResponseID: "resp_000000000000000000000001", Kind: KindBugReport, Rating: ""})

	page, err := svc.AdminList(context.Background(), FeedbackQuery{})
	if err != nil {
		t.Fatalf("AdminList() error = %v", err)
	}
	if page.Items[0].Rating != nil {
		t.Fatalf("rating = %v, want nil (empty rating is null outward)", *page.Items[0].Rating)
	}
}

func TestAdminListPagination(t *testing.T) {
	store := NewMemoryStore()
	svc := NewFeedback(store)
	for i := 1; i <= 5; i++ {
		store.SeedFeedback(FeedbackRow{ID: int64(i), ResponseID: "resp_00000000000000000000000" + string(rune('0'+i)), Kind: KindFeedback})
	}

	page, err := svc.AdminList(context.Background(), FeedbackQuery{Page: intPtr(2), PerPage: intPtr(2)})
	if err != nil {
		t.Fatalf("AdminList() error = %v", err)
	}
	if page.Total != 5 || len(page.Items) != 2 {
		t.Fatalf("total=%d items=%d, want 5/2", page.Total, len(page.Items))
	}
	// id DESC: page 2 of size 2 = ids 3 and 2.
	if page.Items[0].ID != 3 || page.Items[1].ID != 2 {
		t.Fatalf("page 2 ids = [%d, %d], want [3, 2]", page.Items[0].ID, page.Items[1].ID)
	}
}
