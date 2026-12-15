// Package t54 is the D11 「私信单侧删除可见性」 cross-package integration
// (联调) test: it wires the already-implemented, read-only pm slice
// (server/service/social/pm) through its exported Repository contract and
// Service API, and asserts the v11 one-sided deletion visibility from the
// perspective of an external consumer.
//
// The pm slice deliberately owns no persistence adapter (the GORM `user_pm`
// adapter is 待联调). To exercise it across the package boundary without
// fabricating that adapter, this package provides its own in-memory
// implementation of the exported pm.Repository interface (memRepo below) and
// drives pm.Service purely through public symbols. The compile-time assertion
// `var _ pm.Repository = (*memRepo)(nil)` guards the contract: if the exported
// interface drifts, this package fails to build.
//
// All data is synthetic. No database, cache, network or external service is
// touched. Out of scope for this slice (send gates, block/unblock, pm settings,
// SSE `pm.received`, `pm.new` notify, admin list/status/delete endpoints) is
// documented in the pm package and left to the integrator; here the "A sent B
// a message" precondition is seeded directly through the fixture.
package t54

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/social/pm"
)

// memRepo is an in-memory pm.Repository. It models only the rows the
// deletion/visibility slice needs: raw per-user listing, the two one-sided
// delete updates, and the filtered read update. A single mutex serializes all
// operations, which is the correct serial model for these tests.
type memRepo struct {
	mu       sync.Mutex
	nextID   int64
	messages map[int64]pm.Message
}

// Compile-time contract check: memRepo must satisfy the exported pm.Repository
// interface. This is the cross-package guarantee that the interface is
// implementable from outside the pm package and has not silently changed.
var _ pm.Repository = (*memRepo)(nil)

func newMemRepo(seed ...pm.Message) *memRepo {
	m := &memRepo{nextID: 1, messages: map[int64]pm.Message{}}
	for _, msg := range seed {
		m.insert(msg)
	}
	return m
}

func (m *memRepo) insert(msg pm.Message) {
	if msg.ID >= m.nextID {
		m.nextID = msg.ID + 1
	}
	m.messages[msg.ID] = msg
}

func (m *memRepo) ListForUser(_ context.Context, userID int64) ([]pm.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]pm.Message, 0)
	for _, msg := range m.messages {
		if msg.FromUID == userID || msg.ToUID == userID {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (m *memRepo) DeleteForSender(_ context.Context, fromUID, toUID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, msg := range m.messages {
		if msg.FromUID == fromUID && msg.ToUID == toUID {
			msg.DeletedByFrom = true
			m.messages[id] = msg
		}
	}
	return nil
}

func (m *memRepo) DeleteForRecipient(_ context.Context, fromUID, toUID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, msg := range m.messages {
		if msg.FromUID == fromUID && msg.ToUID == toUID {
			msg.DeletedByTo = true
			m.messages[id] = msg
		}
	}
	return nil
}

func (m *memRepo) MarkRead(_ context.Context, toUID, fromUID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, msg := range m.messages {
		if msg.ToUID == toUID && msg.FromUID == fromUID && !msg.IsRead && !msg.DeletedByTo {
			msg.IsRead = true
			m.messages[id] = msg
			n++
		}
	}
	return n, nil
}

// snapshot returns a defensive copy of every stored row in ascending id order,
// so the test can assert the per-side delete flags directly on the fixture.
func (m *memRepo) snapshot() []pm.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]pm.Message, 0, len(m.messages))
	for _, msg := range m.messages {
		out = append(out, msg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// setStatus flips the admin moderation status on the given rows, standing in
// for the still-unwired `PATCH /admin/pm/status` adapter (status=0 blocks).
func (m *memRepo) setStatus(ids []int64, status pm.Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		if msg, ok := m.messages[id]; ok {
			msg.Status = status
			m.messages[id] = msg
		}
	}
}

// mkMsg builds a synthetic user_pm row. CreatedAt is derived from id so the
// conversation/message ordering stays deterministic.
func mkMsg(id, from, to int64, status pm.Status, isRead, delFrom, delTo bool) pm.Message {
	return pm.Message{
		ID:            id,
		FromUID:       from,
		ToUID:         to,
		Content:       "pm-" + string(rune('0'+id)),
		IsRead:        isRead,
		Status:        status,
		DeletedByFrom: delFrom,
		DeletedByTo:   delTo,
		CreatedAt:     time.Date(2026, 12, 15, 20, 0, int(id), 0, time.UTC),
	}
}

// TestD11 is the domain-11 integration entry for this slice. The pm
// one-sided-delete acceptance is G03 (私信软删与可见性, cases.tsv
// TestD11/G03): A sends B a message, B deletes the conversation, B's side
// disappears while A's side stays visible (deleted_by_to=1), and an admin
// status block afterwards hides A's side too (status=0).
func TestD11(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("one_sided_delete_visibility", testG03OneSidedDeleteVisibility)
		t.Run("independent_side_flags", testG03IndependentSideFlags)
	})
}

// testG03OneSidedDeleteVisibility reproduces the D11 G03 acceptance across the
// package boundary: the external fixture seeds A's sent message, the pm.Service
// is driven only through its public API, and the per-side visibility is
// asserted before and after deletion and after an admin block.
func testG03OneSidedDeleteVisibility(t *testing.T) {
	ctx := context.Background()
	const (
		a = int64(1)
		b = int64(2)
	)

	// Precondition: A sent B one unread message (status=1).
	repo := newMemRepo(mkMsg(1, a, b, pm.StatusNormal, false, false, false))
	svc := pm.New(repo)

	// Before delete: B sees the conversation and has one unread message.
	if got, err := svc.UnreadCount(ctx, b); err != nil || got != 1 {
		t.Fatalf("B UnreadCount before delete = %d, err=%v; want 1, nil", got, err)
	}
	if got, err := svc.Conversations(ctx, b, 1, 10); err != nil || got.Total != 1 {
		t.Fatalf("B Conversations before delete = total %d, err=%v; want 1, nil", got.Total, err)
	}

	// Action: B deletes the conversation with A.
	if err := svc.DeleteConversation(ctx, b, a); err != nil {
		t.Fatalf("B DeleteConversation error = %v", err)
	}

	// The A->B row now carries deleted_by_to=1 (B's side); A's sender flag is
	// untouched. This is the observable column state behind "B 侧消失 A 侧可见".
	rows := repo.snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows after B delete = %d, want 1", len(rows))
	}
	if !rows[0].DeletedByTo || rows[0].DeletedByFrom {
		t.Fatalf("A->B row after B delete = %+v, want deleted_by_to=1, deleted_by_from=0", rows[0])
	}

	// B's side disappears; A's side remains visible.
	if got, err := svc.Conversations(ctx, b, 1, 10); err != nil || got.Total != 0 {
		t.Fatalf("B Conversations after delete = total %d, err=%v; want 0, nil", got.Total, err)
	}
	if got, err := svc.Messages(ctx, b, a, 1, 10); err != nil || got.Total != 0 {
		t.Fatalf("B Messages after delete = total %d, err=%v; want 0, nil", got.Total, err)
	}
	if got, err := svc.Conversations(ctx, a, 1, 10); err != nil || got.Total != 1 || len(got.Items) != 1 {
		t.Fatalf("A Conversations after B delete = total %d items %d, err=%v; want 1,1,nil", got.Total, len(got.Items), err)
	}
	if got, err := svc.Messages(ctx, a, b, 1, 10); err != nil || got.Total != 1 {
		t.Fatalf("A Messages after B delete = total %d, err=%v; want 1, nil", got.Total, err)
	}

	// MarkRead (POST /api/pm/conversations/{A}/read from B's side) is a no-op
	// after the delete, and B's unread count is now zero.
	if n, err := svc.MarkRead(ctx, b, a); err != nil || n != 0 {
		t.Fatalf("MarkRead after delete = %d, err=%v; want 0, nil", n, err)
	}
	if got, err := svc.UnreadCount(ctx, b); err != nil || got != 0 {
		t.Fatalf("B UnreadCount after delete = %d, err=%v; want 0, nil", got, err)
	}

	// Admin blocks the row (status=0): A's remaining side now disappears too.
	repo.setStatus([]int64{1}, pm.StatusBlocked)
	if got, err := svc.Conversations(ctx, a, 1, 10); err != nil || got.Total != 0 {
		t.Fatalf("A Conversations after admin block = total %d, err=%v; want 0, nil", got.Total, err)
	}
	if got, err := svc.Messages(ctx, a, b, 1, 10); err != nil || got.Total != 0 {
		t.Fatalf("A Messages after admin block = total %d, err=%v; want 0, nil", got.Total, err)
	}
}

// testG03IndependentSideFlags verifies the two soft-delete flags are fully
// independent across a two-way conversation: each participant deleting their
// own side never touches the peer's flag, both can delete independently, and
// re-deleting is idempotent — the core "单侧删除不误删对方" invariant.
func testG03IndependentSideFlags(t *testing.T) {
	ctx := context.Background()
	const (
		a = int64(1)
		b = int64(2)
	)

	// Two-way conversation: A->B (id 1) and B->A (id 2).
	repo := newMemRepo(
		mkMsg(1, a, b, pm.StatusNormal, true, false, false),
		mkMsg(2, b, a, pm.StatusNormal, true, false, false),
	)
	svc := pm.New(repo)

	// B deletes their side.
	if err := svc.DeleteConversation(ctx, b, a); err != nil {
		t.Fatalf("B DeleteConversation error = %v", err)
	}
	rows := repo.snapshot()
	if rows[0].ID != 1 || !rows[0].DeletedByTo || rows[0].DeletedByFrom {
		t.Fatalf("A->B row after B delete = %+v, want deleted_by_to=1, deleted_by_from=0", rows[0])
	}
	if rows[1].ID != 2 || !rows[1].DeletedByFrom || rows[1].DeletedByTo {
		t.Fatalf("B->A row after B delete = %+v, want deleted_by_from=1, deleted_by_to=0", rows[1])
	}

	// B sees nothing; A still sees both directions.
	if got, _ := svc.Messages(ctx, b, a, 1, 10); got.Total != 0 {
		t.Fatalf("B Messages after B delete = %d, want 0", got.Total)
	}
	if got, _ := svc.Messages(ctx, a, b, 1, 10); got.Total != 2 {
		t.Fatalf("A Messages after B delete = %d, want 2", got.Total)
	}

	// A now deletes their own side: both flags become set, both sides hidden.
	if err := svc.DeleteConversation(ctx, a, b); err != nil {
		t.Fatalf("A DeleteConversation error = %v", err)
	}
	rows = repo.snapshot()
	if rows[0].ID != 1 || !rows[0].DeletedByTo || !rows[0].DeletedByFrom {
		t.Fatalf("A->B row after A delete = %+v, want both flags set", rows[0])
	}
	if rows[1].ID != 2 || !rows[1].DeletedByFrom || !rows[1].DeletedByTo {
		t.Fatalf("B->A row after A delete = %+v, want both flags set", rows[1])
	}
	if got, _ := svc.Messages(ctx, a, b, 1, 10); got.Total != 0 {
		t.Fatalf("A Messages after A delete = %d, want 0", got.Total)
	}

	// Re-deleting is idempotent: no flag changes, still hidden.
	for i := 0; i < 2; i++ {
		if err := svc.DeleteConversation(ctx, b, a); err != nil {
			t.Fatalf("re-delete #%d error = %v", i, err)
		}
	}
	after := repo.snapshot()
	if len(after) != 2 || after[0] != rows[0] || after[1] != rows[1] {
		t.Fatalf("rows changed on idempotent re-delete: before %+v after %+v", rows, after)
	}
}
