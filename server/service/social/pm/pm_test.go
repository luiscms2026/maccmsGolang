package pm

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"
)

// memRepo is an in-memory Repository. It models only the rows the
// deletion/visibility slice needs: raw per-user listing, the two one-sided
// delete updates, and the filtered read update.
type memRepo struct {
	mu       sync.Mutex
	nextID   int64
	messages map[int64]Message
}

func newMemRepo(seed ...Message) *memRepo {
	m := &memRepo{nextID: 1, messages: map[int64]Message{}}
	for _, msg := range seed {
		m.insert(msg)
	}
	return m
}

func (m *memRepo) insert(msg Message) {
	if msg.ID >= m.nextID {
		m.nextID = msg.ID + 1
	}
	m.messages[msg.ID] = msg
}

func (m *memRepo) ListForUser(_ context.Context, userID int64) ([]Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Message, 0)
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

// snapshot returns a defensive copy of every row in ascending id order, for
// assertions.
func (m *memRepo) snapshot() []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Message, 0, len(m.messages))
	for _, msg := range m.messages {
		out = append(out, msg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// setStatus flips status on the given rows, for the admin-block part of the
// G3 flow.
func (m *memRepo) setStatus(ids []int64, status Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		if msg, ok := m.messages[id]; ok {
			msg.Status = status
			m.messages[id] = msg
		}
	}
}

func msg(id, from, to int64, status Status, isRead, delFrom, delTo bool) Message {
	return Message{
		ID:            id,
		FromUID:       from,
		ToUID:         to,
		Content:       "c" + strconv.FormatInt(id, 10),
		IsRead:        isRead,
		Status:        status,
		DeletedByFrom: delFrom,
		DeletedByTo:   delTo,
		CreatedAt:     time.Date(2026, 12, 15, 20, 0, int(id), 0, time.UTC),
	}
}

func TestStatusValid(t *testing.T) {
	if !StatusBlocked.Valid() || !StatusNormal.Valid() {
		t.Fatal("both defined statuses must be valid")
	}
	if Status(-1).Valid() || Status(2).Valid() {
		t.Fatal("out-of-range status must be invalid")
	}
	if StatusBlocked.String() != "blocked" || StatusNormal.String() != "normal" {
		t.Fatalf("unexpected Status.String(): %q %q", StatusBlocked.String(), StatusNormal.String())
	}
}

func TestVisibleTo(t *testing.T) {
	cases := []struct {
		name    string
		msg     Message
		viewer  int64
		visible bool
	}{
		{"sender normal sees", msg(1, 1, 2, StatusNormal, false, false, false), 1, true},
		{"recipient normal sees", msg(1, 1, 2, StatusNormal, false, false, false), 2, true},
		{"third party never sees", msg(1, 1, 2, StatusNormal, false, false, false), 3, false},
		{"blocked invisible to sender", msg(1, 1, 2, StatusBlocked, false, false, false), 1, false},
		{"blocked invisible to recipient", msg(1, 1, 2, StatusBlocked, false, false, false), 2, false},
		{"sender deleted hides sender only", msg(1, 1, 2, StatusNormal, false, true, false), 1, false},
		{"sender deleted leaves recipient", msg(1, 1, 2, StatusNormal, false, true, false), 2, true},
		{"recipient deleted hides recipient only", msg(1, 1, 2, StatusNormal, false, false, true), 2, false},
		{"recipient deleted leaves sender", msg(1, 1, 2, StatusNormal, false, false, true), 1, true},
		{"both deleted invisible to both", msg(1, 1, 2, StatusNormal, false, true, true), 1, false},
	}
	for _, tc := range cases {
		if got := tc.msg.VisibleTo(tc.viewer); got != tc.visible {
			t.Errorf("%s: VisibleTo(%d) = %v, want %v", tc.name, tc.viewer, got, tc.visible)
		}
	}
}

// TestVisibleToSelfMessage covers the v11 visibleClause parity for the
// from_uid==to_uid self-message edge (unreachable via the normal API, but
// reachable in migrated/abnormal data). v11 evaluates the two OR branches
// independently, so the row is visible unless BOTH side flags are set.
func TestVisibleToSelfMessage(t *testing.T) {
	cases := []struct {
		name    string
		msg     Message
		visible bool
	}{
		{"neither flag set", msg(1, 7, 7, StatusNormal, false, false, false), true},
		{"only sender deleted", msg(1, 7, 7, StatusNormal, false, true, false), true},
		{"only recipient deleted", msg(1, 7, 7, StatusNormal, false, false, true), true},
		{"both deleted", msg(1, 7, 7, StatusNormal, false, true, true), false},
		{"blocked", msg(1, 7, 7, StatusBlocked, false, false, false), false},
	}
	for _, tc := range cases {
		if got := tc.msg.VisibleTo(7); got != tc.visible {
			t.Errorf("%s: VisibleTo(7) = %v, want %v", tc.name, got, tc.visible)
		}
	}
}

func TestPeerOf(t *testing.T) {
	m := msg(1, 1, 2, StatusNormal, false, false, false)
	if got := m.PeerOf(1); got != 2 {
		t.Fatalf("PeerOf(1) = %d, want 2", got)
	}
	if got := m.PeerOf(2); got != 1 {
		t.Fatalf("PeerOf(2) = %d, want 1", got)
	}
}

func TestDeleteConversationOneSided(t *testing.T) {
	ctx := context.Background()
	// Two-way conversation: A(1) <-> B(2).
	repo := newMemRepo(
		msg(1, 1, 2, StatusNormal, true, false, false), // A -> B
		msg(2, 2, 1, StatusNormal, true, false, false), // B -> A
	)
	svc := New(repo)

	if err := svc.DeleteConversation(ctx, 2, 1); err != nil { // B deletes the A conversation
		t.Fatalf("DeleteConversation(B) error = %v", err)
	}

	rows := repo.snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	// msg1 (A->B): B is the recipient, so deleted_by_to=1; A's side untouched.
	if rows[0].ID != 1 || !rows[0].DeletedByTo || rows[0].DeletedByFrom {
		t.Fatalf("msg1 after B delete = %+v, want deleted_by_to=1, deleted_by_from=0", rows[0])
	}
	// msg2 (B->A): B is the sender, so deleted_by_from=1; A's side untouched.
	if rows[1].ID != 2 || !rows[1].DeletedByFrom || rows[1].DeletedByTo {
		t.Fatalf("msg2 after B delete = %+v, want deleted_by_from=1, deleted_by_to=0", rows[1])
	}

	// A still sees both; B sees neither.
	if got, _ := svc.Messages(ctx, 1, 2, 1, 10); got.Total != 2 {
		t.Fatalf("A Messages total = %d, want 2", got.Total)
	}
	if got, _ := svc.Messages(ctx, 2, 1, 1, 10); got.Total != 0 {
		t.Fatalf("B Messages total = %d, want 0", got.Total)
	}
}

func TestDeleteConversationIdempotent(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(msg(1, 1, 2, StatusNormal, false, false, false))
	svc := New(repo)

	for i := 0; i < 2; i++ {
		if err := svc.DeleteConversation(ctx, 2, 1); err != nil {
			t.Fatalf("DeleteConversation #%d error = %v", i, err)
		}
	}
	rows := repo.snapshot()
	if len(rows) != 1 || !rows[0].DeletedByTo {
		t.Fatalf("rows after double delete = %+v, want single row deleted_by_to=1", rows)
	}
}

// TestOneSidedDeleteVisibilityFlow reproduces the D11 G3 acceptance at the
// service level: A sends B a message, B deletes the conversation, B's side
// disappears while A's side stays visible (deleted_by_to=1), markRead after
// the delete is a no-op, and an admin status block hides A's side too.
func TestOneSidedDeleteVisibilityFlow(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(msg(1, 1, 2, StatusNormal, false, false, false)) // A -> B, unread
	svc := New(repo)

	// Before delete: B has one unread conversation from A.
	if got, _ := svc.UnreadCount(ctx, 2); got != 1 {
		t.Fatalf("B UnreadCount before = %d, want 1", got)
	}

	// B deletes the conversation.
	if err := svc.DeleteConversation(ctx, 2, 1); err != nil {
		t.Fatalf("DeleteConversation error = %v", err)
	}

	// B's side disappears; A's side still visible.
	bConv, _ := svc.Conversations(ctx, 2, 1, 10)
	if bConv.Total != 0 {
		t.Fatalf("B Conversations total = %d, want 0", bConv.Total)
	}
	aConv, _ := svc.Conversations(ctx, 1, 1, 10)
	if aConv.Total != 1 || len(aConv.Items) != 1 {
		t.Fatalf("A Conversations = total %d, %d items; want 1,1", aConv.Total, len(aConv.Items))
	}
	if aConv.Items[0].PeerID != 2 || aConv.Items[0].LastMessage != "c1" {
		t.Fatalf("A conversation item = %+v, want peer=2 last=c1", aConv.Items[0])
	}

	// B's unread is now zero (deleted side), and markRead is a no-op.
	if got, _ := svc.UnreadCount(ctx, 2); got != 0 {
		t.Fatalf("B UnreadCount after delete = %d, want 0", got)
	}
	if n, _ := svc.MarkRead(ctx, 2, 1); n != 0 {
		t.Fatalf("MarkRead after delete changed = %d, want 0", n)
	}

	// Admin blocks the message: A's side also disappears.
	repo.setStatus([]int64{1}, StatusBlocked)
	aConv, _ = svc.Conversations(ctx, 1, 1, 10)
	if aConv.Total != 0 {
		t.Fatalf("A Conversations after block = %d, want 0", aConv.Total)
	}
}

// TestUnreadCountSelfMessageDeleteFlags covers the v11 unreadCount parity for
// the abnormal self-message edge (from_uid==to_uid): unreadCount requires
// deleted_by_to=0 unconditionally, so a self-message the user deleted on the
// recipient side (deleted_by_to=1) must NOT be counted even when
// deleted_by_from=0 would still make the row visible through the from_uid
// branch of VisibleTo. This is the failure path flagged in the wave-7 review.
func TestUnreadCountSelfMessageDeleteFlags(t *testing.T) {
	ctx := context.Background()
	// msg1 is a normal A->B unread (deleted_by_to=0) and is counted; msg2 is a
	// self-message with deleted_by_to=1 (not counted); msg3 is a self-message
	// with deleted_by_to=0 and deleted_by_from=1 (counted, since unreadCount
	// ignores the sender-side flag).
	repo := newMemRepo(
		msg(1, 1, 2, StatusNormal, false, false, false),
		msg(2, 7, 7, StatusNormal, false, false, true),
		msg(3, 7, 7, StatusNormal, false, true, false),
	)
	svc := New(repo)

	if got, err := svc.UnreadCount(ctx, 2); err != nil || got != 1 {
		t.Fatalf("UnreadCount(2) = %d, err=%v; want 1, nil", got, err)
	}
	if got, err := svc.UnreadCount(ctx, 7); err != nil || got != 1 {
		t.Fatalf("UnreadCount(7) = %d, err=%v; want 1, nil", got, err)
	}
}

func TestMarkReadRespectsRecipientDelete(t *testing.T) {
	ctx := context.Background()
	// msg1 is not deleted; msg2 the recipient already deleted.
	repo := newMemRepo(
		msg(1, 1, 2, StatusNormal, false, false, false),
		msg(2, 1, 2, StatusNormal, false, false, true),
	)
	svc := New(repo)

	n, err := svc.MarkRead(ctx, 2, 1)
	if err != nil {
		t.Fatalf("MarkRead error = %v", err)
	}
	if n != 1 {
		t.Fatalf("MarkRead changed = %d, want 1", n)
	}
	rows := repo.snapshot()
	if !rows[0].IsRead || rows[1].IsRead {
		t.Fatalf("after MarkRead rows = %+v, want msg1 read, msg2 untouched", rows)
	}
}

func TestConversationsOrderingAndPagination(t *testing.T) {
	ctx := context.Background()
	// Peers 2 and 3; peer 3 has the latest message (id 3), peer 2 earlier.
	repo := newMemRepo(
		msg(1, 1, 2, StatusNormal, true, false, false),
		msg(2, 2, 1, StatusNormal, false, false, false), // unread from peer 2
		msg(3, 1, 3, StatusNormal, true, false, false),
	)
	svc := New(repo)

	got, err := svc.Conversations(ctx, 1, 1, 10)
	if err != nil {
		t.Fatalf("Conversations error = %v", err)
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("Conversations total/items = %d/%d, want 2/2", got.Total, len(got.Items))
	}
	// Ordered by latest message id desc: peer 3 first, then peer 2.
	if got.Items[0].PeerID != 3 || got.Items[1].PeerID != 2 {
		t.Fatalf("peer order = [%d %d], want [3 2]", got.Items[0].PeerID, got.Items[1].PeerID)
	}
	if got.Items[0].LastMessage != "c3" || got.Items[1].LastMessage != "c2" {
		t.Fatalf("last messages = %q/%q, want c3/c2", got.Items[0].LastMessage, got.Items[1].LastMessage)
	}
	// Unread counts: peer 2 has 1 unread (msg2 from=2 to=1), peer 3 has 0.
	if got.Items[0].UnreadCount != 0 || got.Items[1].UnreadCount != 1 {
		t.Fatalf("unread = [%d %d], want [0 1]", got.Items[0].UnreadCount, got.Items[1].UnreadCount)
	}

	// Pagination: page 2 holds peer 2; page 3 is empty.
	page2, _ := svc.Conversations(ctx, 1, 2, 1)
	if page2.Total != 2 || len(page2.Items) != 1 || page2.Items[0].PeerID != 2 {
		t.Fatalf("page2 = total %d items %d, want total 2, one item peer 2", page2.Total, len(page2.Items))
	}
	page3, _ := svc.Conversations(ctx, 1, 3, 1)
	if page3.Total != 2 || len(page3.Items) != 0 {
		t.Fatalf("page3 = total %d items %d, want total 2 items 0", page3.Total, len(page3.Items))
	}
}

func TestMessagesFilteringAndOrder(t *testing.T) {
	ctx := context.Background()
	// A(1) <-> B(2); B also chats with C(3) which must not leak into A's list.
	repo := newMemRepo(
		msg(1, 1, 2, StatusNormal, true, false, false),
		msg(2, 2, 1, StatusNormal, true, false, false),
		msg(3, 2, 3, StatusNormal, true, false, false),
	)
	svc := New(repo)

	got, err := svc.Messages(ctx, 1, 2, 1, 10)
	if err != nil {
		t.Fatalf("Messages error = %v", err)
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("Messages total/items = %d/%d, want 2/2", got.Total, len(got.Items))
	}
	// Newest first: msg2 (from B) then msg1 (from A).
	if got.Items[0].ID != 2 || got.Items[1].ID != 1 {
		t.Fatalf("message order ids = [%d %d], want [2 1]", got.Items[0].ID, got.Items[1].ID)
	}
	if got.Items[0].Mine || !got.Items[1].Mine {
		t.Fatalf("mine flags = %v/%v, want false/true", got.Items[0].Mine, got.Items[1].Mine)
	}
}
