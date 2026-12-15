package pm

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// memSendStore is an in-memory SendStore. It models the user lookup, user_block
// upsert/delete, user_pm insert and pm_allow_stranger update on synthetic maps.
type memSendStore struct {
	mu       sync.Mutex
	nextID   int64
	users    map[int64]bool // userID -> pm_allow_stranger
	blocks   map[[2]int64]time.Time
	msgs     map[int64]Message
	allow    map[int64]bool // persisted pm_allow_stranger (mirrors users)
	blockN   int
	unblockN int
}

func newMemSendStore() *memSendStore {
	return &memSendStore{
		nextID: 1,
		users:  map[int64]bool{},
		blocks: map[[2]int64]time.Time{},
		msgs:   map[int64]Message{},
		allow:  map[int64]bool{},
	}
}

func (m *memSendStore) seedUser(id int64, allowStranger bool) {
	m.users[id] = allowStranger
	m.allow[id] = allowStranger
}

func (m *memSendStore) LookupUser(_ context.Context, userID int64) (bool, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	allow, ok := m.users[userID]
	return ok, allow, nil
}

func (m *memSendStore) IsBlocked(_ context.Context, blockerID, blockedID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.blocks[[2]int64{blockerID, blockedID}]
	return ok, nil
}

func (m *memSendStore) InsertBlock(_ context.Context, blockerID, blockedID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.blocks[[2]int64{blockerID, blockedID}] = time.Now()
	m.blockN++
	return nil
}

func (m *memSendStore) DeleteBlock(_ context.Context, blockerID, blockedID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blocks, [2]int64{blockerID, blockedID})
	m.unblockN++
	return nil
}

func (m *memSendStore) InsertMessage(_ context.Context, msg *Message) (*Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *msg
	cp.ID = m.nextID
	m.nextID++
	m.msgs[cp.ID] = cp
	return &cp, nil
}

func (m *memSendStore) SetAllowStranger(_ context.Context, userID int64, allow bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.allow[userID] = allow
	m.users[userID] = allow
	return nil
}

func (m *memSendStore) snapshotMessages() []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Message, 0, len(m.msgs))
	for _, msg := range m.msgs {
		out = append(out, msg)
	}
	return out
}

func (m *memSendStore) blockRows() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.blocks)
}

// memFollow is an in-memory FollowReader: mutual pairs and any-direction
// relations are seeded as explicit sets.
type memFollow struct {
	mu       sync.Mutex
	mutual   map[[2]int64]bool
	relation map[[2]int64]bool
}

func newMemFollow() *memFollow {
	return &memFollow{mutual: map[[2]int64]bool{}, relation: map[[2]int64]bool{}}
}

func (f *memFollow) setMutual(a, b int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mutual[[2]int64{a, b}] = true
	f.relation[[2]int64{a, b}] = true
	f.relation[[2]int64{b, a}] = true
}

func (f *memFollow) setOneWay(a, b int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.relation[[2]int64{a, b}] = true
}

func (f *memFollow) IsMutual(_ context.Context, a, b int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mutual[[2]int64{a, b}], nil
}

func (f *memFollow) HasFollowRelation(_ context.Context, a, b int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.relation[[2]int64{a, b}] || f.relation[[2]int64{b, a}], nil
}

// rejectFilter is a WordFilter that rejects any text containing any of the
// given words; everything else passes through unchanged.
type rejectFilter struct {
	words []string
}

func (f rejectFilter) Filter(text string) FilterResult {
	for _, w := range f.words {
		if strings.Contains(text, w) {
			return FilterResult{Allowed: false}
		}
	}
	return FilterResult{Allowed: true, Text: text}
}

func (f rejectFilter) HitsBlackKeyword(subject string) bool {
	for _, w := range f.words {
		if strings.Contains(subject, w) {
			return true
		}
	}
	return false
}

// blockLimiter fails every Assert call (models an exhausted window).
type blockLimiter struct{}

func (blockLimiter) Assert(_, _ string, _, _ int) error { return &Error{Code: CodeTooManyRequests} }

// recBroadcaster records the pm.received publishes.
type recBroadcaster struct {
	mu     sync.Mutex
	events []pmEvent
	err    error // when set, Publish returns it
}

type pmEvent struct {
	Channel   string
	EventType string
	Data      map[string]any
}

func (b *recBroadcaster) Publish(_ context.Context, channel, eventType string, data map[string]any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, pmEvent{Channel: channel, EventType: eventType, Data: data})
	return b.err
}

func (b *recBroadcaster) eventsCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.events)
}

// recNotifier records the pm.new notifications.
type recNotifier struct {
	mu    sync.Mutex
	calls []notifyCall
	err   error // when set, Send returns it
}

type notifyCall struct {
	UserID  int64
	Type    string
	Title   string
	Content string
}

func (n *recNotifier) Send(_ context.Context, userID int64, typ, title, content string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, notifyCall{UserID: userID, Type: typ, Title: title, Content: content})
	return n.err
}

func (n *recNotifier) callsCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.calls)
}

// newTestSvc builds a SendService wired to the given fakes with the default
// enabled config.
func newTestSvc(store SendStore, follow FollowReader, cfg SendConfig, words WordFilter, limiter RateLimiter, bcast Broadcaster, notif Notifier) *SendService {
	provider := func() SendConfig { return cfg }
	return NewSendService(store, follow, provider, words, nil, limiter, bcast, notif)
}

func defaultConfig() SendConfig {
	return SendConfig{Enabled: true, AllowStranger: false, RateMax: 0, RateWindow: 0}
}

// wantCode asserts err carries the given machine code via Code().
func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if got := Code(err); got != code {
		t.Fatalf("code = %q, want %q (err=%v)", got, code, err)
	}
}

// TestSendRequiresMutualWhenStrangerClosed: allow_stranger=false and the pair is
// not mutual → pm_mutual_required, and no message is written.
func TestSendRequiresMutualWhenStrangerClosed(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, true)
	follow := newMemFollow() // no relation
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	_, err := svc.Send(context.Background(), 1, 2, "Alice", "hello", "127.0.0.1")
	wantCode(t, err, CodePmMutualRequired)
	if got := store.blockRows(); got != 0 {
		t.Fatalf("block rows = %d, want 0", got)
	}
	if got := len(store.snapshotMessages()); got != 0 {
		t.Fatalf("messages written = %d, want 0", got)
	}
}

// TestSendMutualAllowsSend: a mutual pair passes the gate and the message is
// persisted with the truncated content, plus the SSE + notify side effects.
func TestSendMutualAllowsSend(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, true)
	follow := newMemFollow()
	follow.setMutual(1, 2)
	bcast := &recBroadcaster{}
	notif := &recNotifier{}
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, bcast, notif)

	got, err := svc.Send(context.Background(), 1, 2, "Alice", "hello", "127.0.0.1")
	if err != nil {
		t.Fatalf("Send error = %v", err)
	}
	if got.ID != 1 || got.FromUID != 1 || got.ToUID != 2 || got.Content != "hello" || got.IsRead {
		t.Fatalf("Send result = %+v, want id=1 from=1 to=2 content=hello is_read=false", got)
	}

	msgs := store.snapshotMessages()
	if len(msgs) != 1 {
		t.Fatalf("messages = %d, want 1", len(msgs))
	}
	if msgs[0].Content != "hello" || msgs[0].IP != "127.0.0.1" || msgs[0].Status != StatusNormal {
		t.Fatalf("stored message = %+v, want content=hello ip set status=normal", msgs[0])
	}

	if bcast.eventsCount() != 1 {
		t.Fatalf("broadcast events = %d, want 1", bcast.eventsCount())
	}
	bcast.mu.Lock()
	ev := bcast.events[0]
	bcast.mu.Unlock()
	if ev.Channel != "user:2" || ev.EventType != EventTypePMReceived {
		t.Fatalf("broadcast event = %+v, want channel=user:2 type=%q", ev, EventTypePMReceived)
	}
	if ev.Data["pm_id"] != int64(1) || ev.Data["from_uid"] != int64(1) {
		t.Fatalf("broadcast data = %+v, want pm_id=1 from_uid=1", ev.Data)
	}
	if _, ok := ev.Data["created_at"].(string); !ok {
		t.Fatalf("broadcast data created_at = %v (%T), want string", ev.Data["created_at"], ev.Data["created_at"])
	}

	if notif.callsCount() != 1 {
		t.Fatalf("notify calls = %d, want 1", notif.callsCount())
	}
	notif.mu.Lock()
	call := notif.calls[0]
	notif.mu.Unlock()
	if call.UserID != 2 || call.Type != pmNewType || call.Title != pmNewTitle || call.Content != "Alice: hello" {
		t.Fatalf("notify call = %+v, want to=2 type=%q title=%q content=%q", call, pmNewType, pmNewTitle, "Alice: hello")
	}
}

// TestSendBlocked: the recipient has blocked the sender → pm_blocked, no write.
func TestSendBlocked(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, true)
	follow := newMemFollow()
	follow.setMutual(1, 2) // even mutual pairs are blocked
	_ = store.InsertBlock(context.Background(), 2, 1)
	bcast := &recBroadcaster{}
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, bcast, &recNotifier{})

	_, err := svc.Send(context.Background(), 1, 2, "Alice", "hello", "127.0.0.1")
	wantCode(t, err, CodePmBlocked)
	if got := len(store.snapshotMessages()); got != 0 {
		t.Fatalf("messages written = %d, want 0", got)
	}
	if bcast.eventsCount() != 0 {
		t.Fatalf("broadcast events = %d, want 0", bcast.eventsCount())
	}
}

// TestSendTruncatesOver500: content longer than 500 runes is truncated to 500
// before filtering/persisting.
func TestSendTruncatesOver500(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, true)
	follow := newMemFollow()
	follow.setMutual(1, 2)
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	long := strings.Repeat("字", 600)
	got, err := svc.Send(context.Background(), 1, 2, "Alice", long, "127.0.0.1")
	if err != nil {
		t.Fatalf("Send error = %v", err)
	}
	if want := strings.Repeat("字", ContentMaxLen); got.Content != want {
		t.Fatalf("content length = %d runes, want %d", len([]rune(got.Content)), ContentMaxLen)
	}
	if len([]rune(got.Content)) != ContentMaxLen {
		t.Fatalf("stored content rune length = %d, want %d", len([]rune(got.Content)), ContentMaxLen)
	}
}

// TestSendStrangerBlocked: allow_stranger=true, recipient pm_allow_stranger=0,
// no follow relation → pm_stranger_blocked.
func TestSendStrangerBlocked(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, false) // recipient closed stranger PMs
	follow := newMemFollow() // no relation
	cfg := SendConfig{Enabled: true, AllowStranger: true}
	svc := newTestSvc(store, follow, cfg, nil, nil, &recBroadcaster{}, &recNotifier{})

	_, err := svc.Send(context.Background(), 1, 2, "Alice", "hello", "127.0.0.1")
	wantCode(t, err, CodePmStrangerBlocked)
}

// TestSendStrangerWithFollowRelation: allow_stranger=true, recipient closed
// stranger PMs, but a one-way follow relation exists → allowed.
func TestSendStrangerWithFollowRelation(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, false)
	follow := newMemFollow()
	follow.setOneWay(1, 2)
	cfg := SendConfig{Enabled: true, AllowStranger: true}
	svc := newTestSvc(store, follow, cfg, nil, nil, &recBroadcaster{}, &recNotifier{})

	got, err := svc.Send(context.Background(), 1, 2, "Alice", "hello", "127.0.0.1")
	if err != nil {
		t.Fatalf("Send error = %v", err)
	}
	if got.ID != 1 {
		t.Fatalf("Send result id = %d, want 1", got.ID)
	}
}

// TestSendWordFilterRejected: strategy=reject word hit → word_filter_rejected.
func TestSendWordFilterRejected(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, true)
	follow := newMemFollow()
	follow.setMutual(1, 2)
	words := rejectFilter{words: []string{"spam"}}
	svc := newTestSvc(store, follow, defaultConfig(), words, nil, &recBroadcaster{}, &recNotifier{})

	_, err := svc.Send(context.Background(), 1, 2, "Alice", "this is spam", "127.0.0.1")
	wantCode(t, err, CodeWordFilterRejected)
	if got := len(store.snapshotMessages()); got != 0 {
		t.Fatalf("messages written = %d, want 0", got)
	}
}

// TestSendSelfRejected: self-send is validation_failed before any lookup.
func TestSendSelfRejected(t *testing.T) {
	store := newMemSendStore()
	follow := newMemFollow()
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	_, err := svc.Send(context.Background(), 1, 1, "Alice", "hello", "127.0.0.1")
	wantCode(t, err, CodeValidationFailed)
}

// TestSendRecipientNotFound: missing recipient is not_found after the mutual
// gate.
func TestSendRecipientNotFound(t *testing.T) {
	store := newMemSendStore()
	// no user 2
	follow := newMemFollow()
	follow.setMutual(1, 2)
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	_, err := svc.Send(context.Background(), 1, 2, "Alice", "hello", "127.0.0.1")
	wantCode(t, err, CodeNotFound)
}

// TestSendDisabled: pm.enabled=false → pm_disabled before everything else.
func TestSendDisabled(t *testing.T) {
	store := newMemSendStore()
	follow := newMemFollow()
	cfg := SendConfig{Enabled: false}
	svc := newTestSvc(store, follow, cfg, nil, nil, &recBroadcaster{}, &recNotifier{})

	_, err := svc.Send(context.Background(), 1, 2, "Alice", "hello", "127.0.0.1")
	wantCode(t, err, CodePmDisabled)
}

// TestSendRateLimited: an exhausted limiter maps to too_many_requests (after
// the mutual/block gates, before the word filter) and writes nothing.
func TestSendRateLimited(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, true)
	follow := newMemFollow()
	follow.setMutual(1, 2)
	cfg := SendConfig{Enabled: true, AllowStranger: false, RateMax: 5, RateWindow: 60}
	svc := newTestSvc(store, follow, cfg, nil, blockLimiter{}, &recBroadcaster{}, &recNotifier{})

	_, err := svc.Send(context.Background(), 1, 2, "Alice", "hello", "127.0.0.1")
	wantCode(t, err, CodeTooManyRequests)
	if got := len(store.snapshotMessages()); got != 0 {
		t.Fatalf("messages written = %d, want 0", got)
	}
}

// TestSendBroadcastNotifyFailureDoesNotFailSend: a failing broadcaster and
// notifier must not fail an already-persisted send (issue #757 fault
// injection).
func TestSendBroadcastNotifyFailureDoesNotFailSend(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, true)
	follow := newMemFollow()
	follow.setMutual(1, 2)
	bcast := &recBroadcaster{err: &Error{Code: "boom"}}
	notif := &recNotifier{err: &Error{Code: "boom"}}
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, bcast, notif)

	got, err := svc.Send(context.Background(), 1, 2, "Alice", "hello", "127.0.0.1")
	if err != nil {
		t.Fatalf("Send error = %v, want nil (broadcast/notify failures swallowed)", err)
	}
	if got.ID != 1 {
		t.Fatalf("Send result id = %d, want 1", got.ID)
	}
	if len(store.snapshotMessages()) != 1 {
		t.Fatalf("messages written = %d, want 1", len(store.snapshotMessages()))
	}
}

// TestBlockIdempotent: repeated Block calls keep exactly one user_block row
// (composite-key upsert) and succeed every time.
func TestBlockIdempotent(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, true)
	follow := newMemFollow()
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	for i := 0; i < 3; i++ {
		if err := svc.Block(context.Background(), 1, 2); err != nil {
			t.Fatalf("Block #%d error = %v", i, err)
		}
	}
	if got := store.blockRows(); got != 1 {
		t.Fatalf("block rows after 3 blocks = %d, want 1", got)
	}
}

// TestBlockSelfRejected: self-block is validation_failed and writes nothing.
func TestBlockSelfRejected(t *testing.T) {
	store := newMemSendStore()
	follow := newMemFollow()
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	err := svc.Block(context.Background(), 1, 1)
	wantCode(t, err, CodeValidationFailed)
	if got := store.blockRows(); got != 0 {
		t.Fatalf("block rows = %d, want 0", got)
	}
}

// TestBlockTargetNotFound: blocking a missing user is not_found.
func TestBlockTargetNotFound(t *testing.T) {
	store := newMemSendStore()
	follow := newMemFollow()
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	err := svc.Block(context.Background(), 1, 99)
	wantCode(t, err, CodeNotFound)
}

// TestUnblockIdempotent: unblocking an absent row is a no-op success, and a
// block→unblock cycle removes the row.
func TestUnblockIdempotent(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(2, true)
	follow := newMemFollow()
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	if err := svc.Block(context.Background(), 1, 2); err != nil {
		t.Fatalf("Block error = %v", err)
	}
	if err := svc.Unblock(context.Background(), 1, 2); err != nil {
		t.Fatalf("Unblock error = %v", err)
	}
	if err := svc.Unblock(context.Background(), 1, 2); err != nil {
		t.Fatalf("second Unblock error = %v", err)
	}
	if got := store.blockRows(); got != 0 {
		t.Fatalf("block rows after unblock = %d, want 0", got)
	}
}

// TestUpdateSettings: updateSettings flips pm_allow_stranger and returns it.
func TestUpdateSettings(t *testing.T) {
	store := newMemSendStore()
	store.seedUser(1, true)
	follow := newMemFollow()
	svc := newTestSvc(store, follow, defaultConfig(), nil, nil, &recBroadcaster{}, &recNotifier{})

	got, err := svc.UpdateSettings(context.Background(), 1, false)
	if err != nil {
		t.Fatalf("UpdateSettings error = %v", err)
	}
	if got.AllowStranger {
		t.Fatalf("UpdateSettings = %+v, want allow_stranger=false", got)
	}

	store.mu.Lock()
	persisted := store.allow[1]
	store.mu.Unlock()
	if persisted {
		t.Fatalf("persisted pm_allow_stranger = %v, want false", persisted)
	}

	got, err = svc.UpdateSettings(context.Background(), 1, true)
	if err != nil || !got.AllowStranger {
		t.Fatalf("UpdateSettings(true) = %+v, err=%v; want allow_stranger=true, nil", got, err)
	}
}

// TestTruncateRunes covers the mb_substr rune semantics including the no-op
// path and multi-byte runes.
func TestTruncateRunes(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 5, "abc"},
		{"abc", 3, "abc"},
		{"abcde", 3, "abc"},
		{"字字字", 2, "字字"},
		{"", 3, ""},
		{"hello", -1, ""},
	}
	for _, tc := range cases {
		if got := truncateRunes(tc.in, tc.n); got != tc.want {
			t.Errorf("truncateRunes(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}
