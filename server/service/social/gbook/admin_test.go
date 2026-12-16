package gbook

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestReplyOnlyWritesReplyAndRepliedAt is the core positive + negative example:
// the admin reply writes exactly reply/replied_at and never the content (正文).
// There is no content argument on Reply, so neither an admin nor a non-admin
// can rewrite the body through this slice.
func TestReplyOnlyWritesReplyAndRepliedAt(t *testing.T) {
	origContent := ForStorage("原始正文 <a>")
	store := NewMemoryStore(Row{
		ID: 1, RID: 0, UserID: 7, Status: 1, Name: "爱丽丝",
		IP: "1.2.3.4", Content: origContent, CreatedAt: "2026-01-01 00:00:00",
	})
	svc := newSvc(enabledCfg(), store, nil, nil, nil)
	svc.now = func() time.Time { return time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC) }

	dto, err := svc.Reply(ctx(), 1, "管理员回复 <b>")
	if err != nil {
		t.Fatalf("Reply: %v", err)
	}

	row := store.Snapshot()[0]
	// content, name, ip, rid, user_id, status, created_at are all untouched.
	if row.Content != origContent {
		t.Fatalf("content was modified: %q != %q", row.Content, origContent)
	}
	if row.Name != "爱丽丝" || row.IP != "1.2.3.4" || row.Status != 1 || row.RID != 0 || row.UserID != 7 || row.CreatedAt != "2026-01-01 00:00:00" {
		t.Fatalf("row mutated beyond reply/replied_at: %+v", row)
	}
	if row.Reply != FilterXss("管理员回复 <b>") {
		t.Fatalf("stored reply = %q, want %q", row.Reply, FilterXss("管理员回复 <b>"))
	}
	if row.RepliedAt == nil || *row.RepliedAt != "2026-01-02 10:00:00" {
		t.Fatalf("replied_at = %v, want 2026-01-02 10:00:00", row.RepliedAt)
	}

	if dto.Content != Restore(origContent) {
		t.Fatalf("dto content = %q, want %q", dto.Content, Restore(origContent))
	}
	if dto.Reply != Restore(FilterXss("管理员回复 <b>")) {
		t.Fatalf("dto reply = %q", dto.Reply)
	}
	if dto.RepliedAt != "2026-01-02 10:00:00" {
		t.Fatalf("dto replied_at = %q", dto.RepliedAt)
	}
}

func TestReplyNotFound(t *testing.T) {
	svc := newSvc(enabledCfg(), NewMemoryStore(), nil, nil, nil)
	_, err := svc.Reply(ctx(), 999, "回复")
	wantCode(t, err, CodeNotFound)
}

// TestReplyEmptyClearsReplyLeavesRepliedAt mirrors v11 adminUpdate's empty-reply
// branch (the HTTP layer rejects empty reply, but the service clears it and
// leaves replied_at untouched when called that way).
func TestReplyEmptyClearsReplyLeavesRepliedAt(t *testing.T) {
	ts := "2026-01-01 08:00:00"
	store := NewMemoryStore(Row{ID: 1, RID: 0, Status: 1, Name: "a", Content: "c", Reply: "旧回复", RepliedAt: &ts, CreatedAt: "2026-01-01 00:00:00"})
	svc := newSvc(enabledCfg(), store, nil, nil, nil)
	svc.now = func() time.Time { return time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC) }

	dto, err := svc.Reply(ctx(), 1, "")
	if err != nil {
		t.Fatalf("Reply empty: %v", err)
	}
	row := store.Snapshot()[0]
	if row.Reply != "" {
		t.Fatalf("reply = %q, want cleared", row.Reply)
	}
	if row.RepliedAt == nil || *row.RepliedAt != ts {
		t.Fatalf("replied_at = %v, want unchanged %q", row.RepliedAt, ts)
	}
	if dto.Reply != "" || dto.RepliedAt != ts {
		t.Fatalf("dto = %+v", dto)
	}
}

// TestApproveIdempotent: approve only flips status=0 rows; a repeated call
// returns 0 and leaves the rows approved.
func TestApproveIdempotent(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 1, RID: 0, Status: 0, Name: "a", Content: "c1", CreatedAt: "t1"},
		Row{ID: 2, RID: 0, Status: 0, Name: "b", Content: "c2", CreatedAt: "t2"},
		Row{ID: 3, RID: 0, Status: 1, Name: "c", Content: "c3", CreatedAt: "t3"},
	)
	svc := newSvc(enabledCfg(), store, nil, nil, nil)

	n, err := svc.Approve(ctx(), []int64{1, 2, 3})
	if err != nil || n != 2 {
		t.Fatalf("first approve = %d, %v; want 2", n, err)
	}
	n, err = svc.Approve(ctx(), []int64{1, 2, 3})
	if err != nil || n != 0 {
		t.Fatalf("second approve = %d, %v; want 0 (idempotent)", n, err)
	}
	for _, r := range store.Snapshot() {
		if r.Status != 1 {
			t.Fatalf("row %d status = %d, want 1", r.ID, r.Status)
		}
	}
}

// TestRejectIdempotent: reject only flips status=1 rows; a repeated call
// returns 0. It also covers "撤回一条已通过留言" (status 1 -> 0).
func TestRejectIdempotent(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 1, RID: 0, Status: 1, Name: "a", Content: "c1", CreatedAt: "t1"},
		Row{ID: 2, RID: 0, Status: 1, Name: "b", Content: "c2", CreatedAt: "t2"},
		Row{ID: 3, RID: 0, Status: 0, Name: "c", Content: "c3", CreatedAt: "t3"},
	)
	svc := newSvc(enabledCfg(), store, nil, nil, nil)

	n, err := svc.Reject(ctx(), []int64{1, 2, 3})
	if err != nil || n != 2 {
		t.Fatalf("first reject = %d, %v; want 2", n, err)
	}
	n, err = svc.Reject(ctx(), []int64{1, 2, 3})
	if err != nil || n != 0 {
		t.Fatalf("second reject = %d, %v; want 0 (idempotent)", n, err)
	}
	for _, r := range store.Snapshot() {
		if r.Status != 0 {
			t.Fatalf("row %d status = %d, want 0", r.ID, r.Status)
		}
	}
}

func TestApproveRejectMissingIDsNoop(t *testing.T) {
	store := NewMemoryStore(Row{ID: 1, RID: 0, Status: 0, Name: "a", Content: "c1", CreatedAt: "t1"})
	svc := newSvc(enabledCfg(), store, nil, nil, nil)

	if n, err := svc.Approve(ctx(), []int64{1, 42}); err != nil || n != 1 {
		t.Fatalf("approve with missing id = %d, %v; want 1", n, err)
	}
	if n, err := svc.Reject(ctx(), []int64{42}); err != nil || n != 0 {
		t.Fatalf("reject missing id = %d, %v; want 0", n, err)
	}
}

// replyFailingStore fails the reply write to exercise the dependency-failure
// path: the error must propagate and the stored row must stay unchanged (no
// partial reply write, content never touched).
type replyFailingStore struct {
	*MemoryStore
}

func (replyFailingStore) UpdateReply(context.Context, int64, string, *string) (*Row, error) {
	return nil, errors.New("db down")
}

func TestReplyStoreFailurePropagates(t *testing.T) {
	orig := ForStorage("原文")
	store := NewMemoryStore(Row{ID: 1, RID: 0, Status: 1, Name: "a", Content: orig, CreatedAt: "t1"})
	svc := newSvc(enabledCfg(), replyFailingStore{store}, nil, nil, nil)

	if _, err := svc.Reply(ctx(), 1, "回复"); err == nil {
		t.Fatal("Reply must surface the store failure")
	}
	row := store.Snapshot()[0]
	if row.Content != orig || row.Reply != "" {
		t.Fatalf("store failure left a partial write: %+v", row)
	}
}

func TestDeleteIdsAndClearAll(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 1, RID: 0, Status: 1, Name: "a", Content: "x", CreatedAt: "t1"},
		Row{ID: 2, RID: 0, Status: 1, Name: "b", Content: "y", CreatedAt: "t2"},
		Row{ID: 3, RID: 0, Status: 1, Name: "c", Content: "z", CreatedAt: "t3"},
	)
	svc := newSvc(enabledCfg(), store, nil, nil, nil)

	n, err := svc.Delete(ctx(), []int64{1, 3})
	if err != nil || n != 2 {
		t.Fatalf("Delete([1,3]) = %d, %v; want 2", n, err)
	}
	remaining := store.Snapshot()
	if len(remaining) != 1 || remaining[0].ID != 2 {
		t.Fatalf("remaining = %+v, want only row 2", remaining)
	}

	// nil ids = 一键清空.
	n, err = svc.Delete(ctx(), nil)
	if err != nil || n != 1 {
		t.Fatalf("Delete(nil) = %d, %v; want 1", n, err)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatalf("after clear all, rows = %+v", store.Snapshot())
	}
}
