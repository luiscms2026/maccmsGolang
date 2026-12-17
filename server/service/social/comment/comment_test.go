package comment

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"
)

func TestStatusValid(t *testing.T) {
	if !StatusHidden.Valid() || !StatusApproved.Valid() {
		t.Fatal("both defined statuses must be valid")
	}
	if Status(-1).Valid() || Status(2).Valid() {
		t.Fatal("out-of-range status must be invalid")
	}
	if StatusHidden.String() != "hidden" || StatusApproved.String() != "approved" {
		t.Fatalf("unexpected Status.String(): %q %q", StatusHidden.String(), StatusApproved.String())
	}
}

func TestIsKnownMid(t *testing.T) {
	for _, m := range KnownMIDs {
		if !IsKnownMid(m) {
			t.Fatalf("IsKnownMid(%d) = false, want true", m)
		}
	}
	for _, m := range []int8{0, 4, 5, 6, 7, 10, 13, 127} {
		if IsKnownMid(m) {
			t.Fatalf("IsKnownMid(%d) = true, want false", m)
		}
	}
}

func TestCodeHelper(t *testing.T) {
	if got := Code(&Error{Code: CodeCommentParentInvalid}); got != CodeCommentParentInvalid {
		t.Fatalf("Code() = %q, want %q", got, CodeCommentParentInvalid)
	}
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want empty", got)
	}
	if got := Code(context.Canceled); got != "" {
		t.Fatalf("Code(non-Error) = %q, want empty", got)
	}
}

func TestAssembleThread(t *testing.T) {
	base := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	top1 := Comment{ID: 10, PID: 0, CreatedAt: base.Add(2 * time.Minute)}
	top2 := Comment{ID: 11, PID: 0, CreatedAt: base.Add(1 * time.Minute)}

	replies := []Comment{
		{ID: 31, PID: 10, CreatedAt: base.Add(4 * time.Minute)}, // latest, sorted last
		{ID: 30, PID: 10, CreatedAt: base.Add(3 * time.Minute)},
		{ID: 32, PID: 11, CreatedAt: base.Add(5 * time.Minute)},
		{ID: 99, PID: 999, CreatedAt: base}, // orphan -> dropped
	}

	got := AssembleThread([]Comment{top1, top2}, replies)

	if len(got) != 2 {
		t.Fatalf("AssembleThread() len = %d, want 2", len(got))
	}
	// Top-level order preserved.
	if got[0].ID != 10 || got[1].ID != 11 {
		t.Fatalf("top-level order = [%d %d], want [10 11]", got[0].ID, got[1].ID)
	}
	// Replies grouped to the right parent, sorted by created_at then id.
	if len(got[0].Replies) != 2 || got[0].Replies[0].ID != 30 || got[0].Replies[1].ID != 31 {
		t.Fatalf("top10 replies = %+v, want [30 31] in order", got[0].Replies)
	}
	if len(got[1].Replies) != 1 || got[1].Replies[0].ID != 32 {
		t.Fatalf("top11 replies = %+v, want [32]", got[1].Replies)
	}
	// Reply items never carry nested Replies.
	for _, r := range got[0].Replies {
		if r.Replies != nil {
			t.Fatalf("reply %d carries nested Replies", r.ID)
		}
	}
}

func TestAssembleThreadEmpty(t *testing.T) {
	got := AssembleThread(nil, nil)
	if len(got) != 0 {
		t.Fatalf("AssembleThread(nil,nil) = %#v, want empty", got)
	}
}

// memRepo is an in-memory Repository. It models only the rows the service
// slice needs: status visibility, the exact parent gate, id assignment and
// batch status set.
type memRepo struct {
	mu       sync.Mutex
	nextID   int64
	now      time.Time
	comments map[int64]Comment
}

func newMemRepo(now time.Time) *memRepo {
	return &memRepo{nextID: 1, now: now, comments: map[int64]Comment{}}
}

func (m *memRepo) TopLevel(_ context.Context, mid int8, rid int32, offset, limit int) ([]Comment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := make([]Comment, 0)
	for _, c := range m.comments {
		if c.Mid == mid && c.Rid == rid && c.PID == 0 && c.Status == StatusApproved {
			rows = append(rows, c)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
			return rows[i].CreatedAt.After(rows[j].CreatedAt)
		}
		return rows[i].ID > rows[j].ID
	})
	if offset >= len(rows) {
		return nil, nil
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	return rows[offset:end], nil
}

func (m *memRepo) CountTopLevel(_ context.Context, mid int8, rid int32) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, c := range m.comments {
		if c.Mid == mid && c.Rid == rid && c.PID == 0 && c.Status == StatusApproved {
			n++
		}
	}
	return n, nil
}

func (m *memRepo) Replies(_ context.Context, parentIDs []int64) ([]Comment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := make(map[int64]struct{}, len(parentIDs))
	for _, id := range parentIDs {
		want[id] = struct{}{}
	}
	rows := make([]Comment, 0)
	for _, c := range m.comments {
		if _, ok := want[c.PID]; ok && c.Status == StatusApproved {
			rows = append(rows, c)
		}
	}
	return rows, nil
}

func (m *memRepo) FindParent(_ context.Context, pid int64, mid int8, rid int32) (*Comment, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.comments {
		if c.ID == pid && c.Mid == mid && c.Rid == rid && c.PID == 0 && c.Status == StatusApproved {
			cc := c
			return &cc, true, nil
		}
	}
	return nil, false, nil
}

func (m *memRepo) Insert(_ context.Context, c Comment) (*Comment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.ID = m.nextID
	m.nextID++
	c.CreatedAt = m.now
	m.comments[c.ID] = c
	cc := c
	return &cc, nil
}

func (m *memRepo) SetStatus(_ context.Context, ids []int64, status Status) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, id := range ids {
		if c, ok := m.comments[id]; ok && c.Status != status {
			c.Status = status
			m.comments[id] = c
			n++
		}
	}
	return n, nil
}

func (m *memRepo) Exists(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.comments[id]
	return ok, nil
}

func TestCreateInitialStatusByAuditFlag(t *testing.T) {
	repo := newMemRepo(time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC))
	svc := New(repo)
	ctx := context.Background()

	direct, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, Content: "hello", Audit: false})
	if err != nil {
		t.Fatalf("Create(audit=false) error = %v", err)
	}
	if direct.Status != StatusApproved {
		t.Fatalf("audit=false status = %v, want approved", direct.Status)
	}

	pending, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, Content: "hello", Audit: true})
	if err != nil {
		t.Fatalf("Create(audit=true) error = %v", err)
	}
	if pending.Status != StatusHidden {
		t.Fatalf("audit=true status = %v, want hidden", pending.Status)
	}
	if pending.ID == 0 || pending.CreatedAt.IsZero() {
		t.Fatalf("Create did not fill id/created_at: %+v", pending)
	}
	// Content is trimmed on store.
	if direct.Content != "hello" {
		t.Fatalf("stored content = %q, want %q", direct.Content, "hello")
	}
}

func TestCreateValidationFailures(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()

	cases := []struct {
		name string
		req  CreateRequest
	}{
		{"unknown mid", CreateRequest{Mid: 4, Rid: 1, Content: "x"}},
		{"empty content", CreateRequest{Mid: 1, Rid: 1, Content: "   "}},
		{"negative pid", CreateRequest{Mid: 1, Rid: 1, Content: "x", PID: -1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Create(ctx, tc.req)
			if got := Code(err); got != CodeValidationFailed {
				t.Fatalf("Create() code = %q, want %q (err=%v)", got, CodeValidationFailed, err)
			}
		})
	}
}

func TestCreateParentRule(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()

	// Approved top-level parent on mid=1,rid=1001.
	parent, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, Content: "parent", Audit: false})
	if err != nil {
		t.Fatalf("seed parent error = %v", err)
	}
	// A pending parent on the same target.
	pending, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, Content: "pending", Audit: true})
	if err != nil {
		t.Fatalf("seed pending error = %v", err)
	}

	t.Run("reply to approved parent ok", func(t *testing.T) {
		reply, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, PID: parent.ID, Content: "child", Audit: false})
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if reply.PID != parent.ID || reply.Status != StatusApproved {
			t.Fatalf("reply = %+v, want pid=%d approved", reply, parent.ID)
		}
	})

	t.Run("reply to pending parent rejected", func(t *testing.T) {
		_, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, PID: pending.ID, Content: "child", Audit: false})
		if got := Code(err); got != CodeCommentParentInvalid {
			t.Fatalf("code = %q, want %q", got, CodeCommentParentInvalid)
		}
	})

	t.Run("reply to missing parent rejected", func(t *testing.T) {
		_, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, PID: 9999, Content: "child"})
		if got := Code(err); got != CodeCommentParentInvalid {
			t.Fatalf("code = %q, want %q", got, CodeCommentParentInvalid)
		}
	})

	t.Run("reply with wrong mid rejected", func(t *testing.T) {
		_, err := svc.Create(ctx, CreateRequest{Mid: 2, Rid: 1001, PID: parent.ID, Content: "child"})
		if got := Code(err); got != CodeCommentParentInvalid {
			t.Fatalf("code = %q, want %q", got, CodeCommentParentInvalid)
		}
	})

	t.Run("reply with wrong rid rejected", func(t *testing.T) {
		_, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 9999, PID: parent.ID, Content: "child"})
		if got := Code(err); got != CodeCommentParentInvalid {
			t.Fatalf("code = %q, want %q", got, CodeCommentParentInvalid)
		}
	})

	t.Run("reply to a reply rejected", func(t *testing.T) {
		child, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, PID: parent.ID, Content: "child", Audit: false})
		if err != nil {
			t.Fatalf("seed child error = %v", err)
		}
		_, err = svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, PID: child.ID, Content: "grandchild"})
		if got := Code(err); got != CodeCommentParentInvalid {
			t.Fatalf("code = %q, want %q", got, CodeCommentParentInvalid)
		}
	})
}

func TestAuditAndBlock(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()

	a, _ := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1, Content: "a", Audit: true})
	b, _ := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1, Content: "b", Audit: true})

	// Audit approves both; duplicates collapse to one effect.
	n, err := svc.Audit(ctx, []int64{a.ID, b.ID, b.ID, 9999})
	if err != nil {
		t.Fatalf("Audit() error = %v", err)
	}
	if n != 2 {
		t.Fatalf("Audit() changed = %d, want 2", n)
	}
	if got, _, _ := repo.FindParent(ctx, a.ID, 1, 1); got == nil {
		t.Fatalf("a not approved after Audit")
	}

	// Block hides both.
	n, err = svc.Block(ctx, []int64{a.ID, b.ID})
	if err != nil {
		t.Fatalf("Block() error = %v", err)
	}
	if n != 2 {
		t.Fatalf("Block() changed = %d, want 2", n)
	}
	if got, _, _ := repo.FindParent(ctx, a.ID, 1, 1); got != nil {
		t.Fatalf("a still approved after Block")
	}

	// Idempotent: re-blocking changes nothing.
	n, _ = svc.Block(ctx, []int64{a.ID})
	if n != 0 {
		t.Fatalf("re-Block() changed = %d, want 0", n)
	}
}

// TestReplyFlow reproduces the G1 acceptance sequence at the service level:
// pending parent blocks replies until audited, then the approved thread
// assembles into 楼中楼.
func TestReplyFlow(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	ctx := context.Background()

	// A submits a top-level comment under audit=true -> hidden.
	a, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, UserID: 1, Content: "hello", Audit: true})
	if err != nil {
		t.Fatalf("A create error = %v", err)
	}
	if a.Status != StatusHidden {
		t.Fatalf("A status = %v, want hidden", a.Status)
	}

	// B replies to A's still-pending comment -> parent invalid.
	if _, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, UserID: 2, PID: a.ID, Content: "hi", Audit: true}); Code(err) != CodeCommentParentInvalid {
		t.Fatalf("B reply before audit code = %q, want %q", Code(err), CodeCommentParentInvalid)
	}

	// Admin audits A.
	if _, err := svc.Audit(ctx, []int64{a.ID}); err != nil {
		t.Fatalf("Audit error = %v", err)
	}

	// B replies again -> accepted (still pending itself, since audit=true).
	b, err := svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, UserID: 2, PID: a.ID, Content: "hi", Audit: true})
	if err != nil {
		t.Fatalf("B reply after audit error = %v", err)
	}
	if b.PID != a.ID {
		t.Fatalf("B reply pid = %d, want %d", b.PID, a.ID)
	}

	// List shows A's top-level thread; B's pending reply is not yet public.
	page, err := svc.List(ctx, 1, 1001, 0, 10)
	if err != nil {
		t.Fatalf("List error = %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("List = total %d, %d items; want 1,1", page.Total, len(page.Items))
	}
	if len(page.Items[0].Replies) != 0 {
		t.Fatalf("pending reply leaked into public thread: %+v", page.Items[0].Replies)
	}

	// Admin audits B's reply -> now the thread contains it.
	if _, err := svc.Audit(ctx, []int64{b.ID}); err != nil {
		t.Fatalf("Audit B error = %v", err)
	}
	page, err = svc.List(ctx, 1, 1001, 0, 10)
	if err != nil {
		t.Fatalf("List error = %v", err)
	}
	if len(page.Items) != 1 || len(page.Items[0].Replies) != 1 || page.Items[0].Replies[0].ID != b.ID {
		t.Fatalf("thread after B audit = %+v, want top A with reply B", page.Items)
	}
}

func TestListUnknownMid(t *testing.T) {
	repo := newMemRepo(time.Now())
	svc := New(repo)
	_, err := svc.List(context.Background(), 0, 1001, 0, 10)
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("List() code = %q, want %q", got, CodeValidationFailed)
	}
}
