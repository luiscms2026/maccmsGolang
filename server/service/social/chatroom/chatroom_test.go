package chatroom

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- fakes ---

// memRepo is an in-memory Repository: messages keyed by id, an append-only
// chat_mute ledger, and a user set for the existence check.
type memRepo struct {
	mu         sync.Mutex
	messages   map[int64]Message
	nextMsgID  int64
	muteRows   []MuteRow
	nextMuteID int64
	users      map[int64]bool
	// failAppendMute, when true, makes AppendMute return an error (to prove the
	// Valkey key stays authoritative when the ledger append fails).
	failAppendMute bool
}

func newMemRepo(users ...int64) *memRepo {
	m := &memRepo{
		messages:   map[int64]Message{},
		nextMsgID:  1,
		nextMuteID: 1,
		users:      map[int64]bool{},
	}
	for _, u := range users {
		m.users[u] = true
	}
	return m
}

func (m *memRepo) InsertMessage(_ context.Context, msg Message) (*Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg.ID = m.nextMsgID
	m.nextMsgID++
	m.messages[msg.ID] = msg
	cp := msg
	return &cp, nil
}

func (m *memRepo) ListAfter(_ context.Context, vodID, afterID int64, limit int) ([]Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.filterLocked(vodID, func(id int64) bool { return id > afterID })
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return firstN(rows, limit), nil
}

func (m *memRepo) ListLatest(_ context.Context, vodID int64, limit int) ([]Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.filterLocked(vodID, func(id int64) bool { return true })
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	return firstN(rows, limit), nil
}

// filterLocked returns the status=1 rows for vodID whose id passes keep. Caller
// holds m.mu.
func (m *memRepo) filterLocked(vodID int64, keep func(id int64) bool) []Message {
	out := make([]Message, 0, len(m.messages))
	for id, r := range m.messages {
		if r.VodID != vodID || r.Status != StatusNormal || !keep(id) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func (m *memRepo) UserExists(_ context.Context, userID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.users[userID], nil
}

func (m *memRepo) AppendMute(_ context.Context, row MuteRow) (*MuteRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failAppendMute {
		return nil, errors.New("ledger append failed")
	}
	row.ID = m.nextMuteID
	m.nextMuteID++
	m.muteRows = append(m.muteRows, row)
	cp := row
	return &cp, nil
}

// seed inserts chat_message rows directly (status defaults to normal).
// firstN truncates rows to at most n elements (n <= 0 returns empty).
func firstN(rows []Message, n int) []Message {
	if n <= 0 {
		return nil
	}
	if len(rows) > n {
		return rows[:n]
	}
	return rows
}

func (m *memRepo) seed(rows ...Message) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range rows {
		if r.ID == 0 {
			r.ID = m.nextMsgID
			m.nextMsgID++
		} else if r.ID >= m.nextMsgID {
			m.nextMsgID = r.ID + 1
		}
		m.messages[r.ID] = r
	}
}

// messageSnapshot returns stored messages sorted by id.
func (m *memRepo) messageSnapshot() []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Message, 0, len(m.messages))
	for _, r := range m.messages {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// muteSnapshot returns the append-only chat_mute ledger in insertion order.
func (m *memRepo) muteSnapshot() []MuteRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]MuteRow, len(m.muteRows))
	copy(out, m.muteRows)
	return out
}

// memCache is an in-memory Cache: presence map plus recorded set/delete calls.
type memCache struct {
	mu          sync.Mutex
	muted       map[int64]bool
	setTTLs     map[int64]int
	deleteCalls []int64
}

func newMemCache() *memCache {
	return &memCache{muted: map[int64]bool{}, setTTLs: map[int64]int{}}
}

func (c *memCache) IsMuted(_ context.Context, userID int64) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.muted[userID], nil
}

func (c *memCache) SetMute(_ context.Context, userID int64, ttlSec int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.muted[userID] = true
	c.setTTLs[userID] = ttlSec
	return nil
}

func (c *memCache) DeleteMute(_ context.Context, userID int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.muted, userID)
	c.deleteCalls = append(c.deleteCalls, userID)
	return nil
}

// muted reports whether userID is currently muted.
func (c *memCache) mutedNow(userID int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.muted[userID]
}

// ttlOf returns the recorded TTL for the last SetMute(userID), or -1.
func (c *memCache) ttlOf(userID int64) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.setTTLs[userID]; ok {
		return v
	}
	return -1
}

func (c *memCache) deleteSnapshot() []int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]int64, len(c.deleteCalls))
	copy(out, c.deleteCalls)
	return out
}

type publishCall struct {
	vodID int64
	msg   MessageDTO
}

// recordingBroadcaster records publishes and can be told to fail.
type recordingBroadcaster struct {
	mu    sync.Mutex
	calls []publishCall
	err   error
}

func (b *recordingBroadcaster) Publish(_ context.Context, vodID int64, msg MessageDTO) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, publishCall{vodID: vodID, msg: msg})
	return b.err
}

func (b *recordingBroadcaster) snapshot() []publishCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]publishCall, len(b.calls))
	copy(out, b.calls)
	return out
}

// recordingLogger captures the swallow log line.
type recordingLogger struct {
	mu     sync.Mutex
	errors []string
}

func (l *recordingLogger) Error(msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.errors = append(l.errors, msg)
}

func (l *recordingLogger) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.errors))
	copy(out, l.errors)
	return out
}

// --- wiring ---

type testEnv struct {
	svc       *Service
	repo      *memRepo
	cache     *memCache
	broadcast *recordingBroadcaster
	logger    *recordingLogger
}

var fixedNow = func() time.Time { return time.Date(2026, 12, 15, 22, 0, 0, 0, time.UTC) }

func newTestEnv(users ...int64) *testEnv {
	repo := newMemRepo(users...)
	cache := newMemCache()
	broadcast := &recordingBroadcaster{}
	logger := &recordingLogger{}
	cfg := func() Config {
		return Config{Enabled: true, Login: true, MaxLength: 500, HistoryLimitDefault: 50, HistoryLimitMax: 100, MuteDefaultMinutes: 60}
	}
	svc := New(repo, cache, broadcast, logger, cfg)
	svc.now = fixedNow
	return &testEnv{svc: svc, repo: repo, cache: cache, broadcast: broadcast, logger: logger}
}

func seedMessages(repo *memRepo, vodID int64, contents ...string) {
	rows := make([]Message, len(contents))
	for i, c := range contents {
		rows[i] = Message{VodID: vodID, UserID: 1, UserName: "alice", Content: c, Status: StatusNormal, CreatedAt: "2026-12-15 21:00:00"}
	}
	repo.seed(rows...)
}

// --- tests ---

func TestStatusAndActionValidity(t *testing.T) {
	if !StatusNormal.Valid() || !StatusBlocked.Valid() {
		t.Fatal("both statuses must be valid")
	}
	if Status(-1).Valid() || Status(2).Valid() {
		t.Fatal("out-of-range status must be invalid")
	}
	if !ActionMute.Valid() || !ActionUnmute.Valid() {
		t.Fatal("both actions must be valid")
	}
	if Action("ban").Valid() {
		t.Fatal("unknown action must be invalid")
	}
	if MuteKey(42) != "chatroom:mute:42" {
		t.Fatalf("MuteKey(42) = %q", MuteKey(42))
	}
	if RoomChannel(7) != "room:vod:7" {
		t.Fatalf("RoomChannel(7) = %q", RoomChannel(7))
	}
}

func TestCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrChatroomDisabled, CodeChatroomDisabled},
		{ErrUnauthenticated, CodeUnauthenticated},
		{ErrChatroomMuted, CodeChatroomMuted},
		{ErrValidationFailed, CodeValidationFailed},
		{ErrNotFound, CodeNotFound},
		{nil, ""},
		{context.Canceled, ""},
	}
	for _, tc := range cases {
		if got := Code(tc.err); got != tc.want {
			t.Fatalf("Code(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

// TestSendStatusNormalNoAudit anchors "无提交前审核即 status=1": a member send
// stores status=1 immediately and publishes the event.
func TestSendStatusNormalNoAudit(t *testing.T) {
	env := newTestEnv(1)
	viewer := &Viewer{ID: 1, Name: "alice", NickName: "爱丽丝"}

	dto, err := env.svc.Send(context.Background(), viewer, "10.0.0.1", SendRequest{VodID: 42, Content: "你好"})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if dto.ID != 1 || dto.UserID != 1 || dto.UserName != "爱丽丝" || dto.Content != "你好" || dto.VodID != 42 {
		t.Fatalf("Send() DTO = %+v", dto)
	}

	rows := env.repo.messageSnapshot()
	if len(rows) != 1 {
		t.Fatalf("messages = %+v, want exactly 1", rows)
	}
	if rows[0].Status != StatusNormal {
		t.Fatalf("stored status = %v, want StatusNormal (no pre-submit review)", rows[0].Status)
	}
	if rows[0].UserID != 1 || rows[0].Content != "你好" {
		t.Fatalf("stored row = %+v", rows[0])
	}

	calls := env.broadcast.snapshot()
	if len(calls) != 1 || calls[0].vodID != 42 || calls[0].msg.ID != 1 || calls[0].msg.Content != "你好" {
		t.Fatalf("publish calls = %+v, want one chat.message_created for room 42", calls)
	}
}

// TestSendMutedMemberRejected is the acceptance anchor "禁言会员发送被拒": a
// muted member's send returns chatroom_muted and writes nothing.
func TestSendMutedMemberRejected(t *testing.T) {
	env := newTestEnv(1)
	if err := env.cache.SetMute(context.Background(), 1, 600); err != nil {
		t.Fatal(err)
	}

	viewer := &Viewer{ID: 1, Name: "alice"}
	_, err := env.svc.Send(context.Background(), viewer, "10.0.0.1", SendRequest{VodID: 42, Content: "你好"})
	if got := Code(err); got != CodeChatroomMuted {
		t.Fatalf("Send(muted) code = %q, want %q (err=%v)", got, CodeChatroomMuted, err)
	}
	if rows := env.repo.messageSnapshot(); len(rows) != 0 {
		t.Fatalf("muted send wrote messages = %+v, want none", rows)
	}
	if calls := env.broadcast.snapshot(); len(calls) != 0 {
		t.Fatalf("muted send published %+v, want none", calls)
	}
}

// TestSendGuestLoginGate: a guest is rejected when login=true, before any mute
// or write.
func TestSendGuestLoginGate(t *testing.T) {
	env := newTestEnv()
	_, err := env.svc.Send(context.Background(), nil, "10.0.0.1", SendRequest{VodID: 42, Name: "路人", Content: "hi"})
	if got := Code(err); got != CodeUnauthenticated {
		t.Fatalf("Send(guest, login=true) code = %q, want %q (err=%v)", got, CodeUnauthenticated, err)
	}
}

// TestSendDisabled: config.status=false rejects send with chatroom_disabled.
func TestSendDisabled(t *testing.T) {
	env := newTestEnv(1)
	env.svc.config = func() Config { return Config{} } // zero value = disabled
	_, err := env.svc.Send(context.Background(), &Viewer{ID: 1}, "10.0.0.1", SendRequest{VodID: 42, Content: "hi"})
	if got := Code(err); got != CodeChatroomDisabled {
		t.Fatalf("code = %q, want %q (err=%v)", got, CodeChatroomDisabled, err)
	}
}

func TestSendContentTooLong(t *testing.T) {
	env := newTestEnv(1)
	env.svc.config = func() Config { return Config{Enabled: true, Login: false, MaxLength: 5} }
	long := "123456"
	_, err := env.svc.Send(context.Background(), nil, "10.0.0.1", SendRequest{VodID: 42, Name: "路人", Content: long})
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("code = %q, want %q (err=%v)", got, CodeValidationFailed, err)
	}
}

func TestSendGuestNameTooLong(t *testing.T) {
	env := newTestEnv()
	env.svc.config = func() Config { return Config{Enabled: true, Login: false, MaxLength: 500} }
	name := strings.Repeat("x", GuestNameMaxLen+1)
	_, err := env.svc.Send(context.Background(), nil, "10.0.0.1", SendRequest{VodID: 42, Name: name, Content: "hi"})
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("code = %q, want %q (err=%v)", got, CodeValidationFailed, err)
	}
}

// TestPullIncrementalNoDupNoOmission is the acceptance anchor
// "after_id 增量拉取无重复无遗漏": after_id=3 returns exactly ids 4..N in
// ascending order.
func TestPullIncrementalNoDupNoOmission(t *testing.T) {
	env := newTestEnv(1)
	seedMessages(env.repo, 42, "1", "2", "3", "4", "5", "6", "7", "8", "9", "10")

	got, err := env.svc.Pull(context.Background(), 42, 3, 100)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	ids := make([]int64, len(got))
	for i, m := range got {
		ids[i] = m.ID
	}
	want := []int64{4, 5, 6, 7, 8, 9, 10}
	if len(ids) != len(want) {
		t.Fatalf("Pull ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("Pull ids = %v, want %v (no duplicates, no omissions, ascending)", ids, want)
		}
	}
}

// TestPullIncrementalRespectsLimit: the incremental branch honours the limit.
func TestPullIncrementalRespectsLimit(t *testing.T) {
	env := newTestEnv(1)
	seedMessages(env.repo, 42, "1", "2", "3", "4", "5")

	got, err := env.svc.Pull(context.Background(), 42, 2, 2)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	if len(got) != 2 || got[0].ID != 3 || got[1].ID != 4 {
		t.Fatalf("Pull(after=2, limit=2) = %+v, want ids 3,4", got)
	}
}

// TestPullFirstLoadLatestAscending: after_id=0 returns the latest N messages
// flipped back to ascending (v10 issue #818).
func TestPullFirstLoadLatestAscending(t *testing.T) {
	env := newTestEnv(1)
	seedMessages(env.repo, 42, "1", "2", "3", "4", "5", "6", "7", "8", "9", "10")

	got, err := env.svc.Pull(context.Background(), 42, 0, 3)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	if len(got) != 3 || got[0].ID != 8 || got[1].ID != 9 || got[2].ID != 10 {
		t.Fatalf("Pull(after=0, limit=3) ids = %+v, want [8 9 10]", got)
	}
}

// TestPullOnlyStatusNormal: blocked (status=0) rows are never returned.
func TestPullOnlyStatusNormal(t *testing.T) {
	env := newTestEnv(1)
	repo := env.repo
	repo.seed(
		Message{VodID: 42, UserID: 1, UserName: "a", Content: "ok", Status: StatusNormal},
		Message{VodID: 42, UserID: 1, UserName: "a", Content: "blocked", Status: StatusBlocked},
	)

	got, err := env.svc.Pull(context.Background(), 42, 0, 100)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	if len(got) != 1 || got[0].Content != "ok" {
		t.Fatalf("Pull() = %+v, want only the status=1 row", got)
	}
}

func TestPullDisabled(t *testing.T) {
	env := newTestEnv()
	env.svc.config = func() Config { return Config{} }
	_, err := env.svc.Pull(context.Background(), 42, 0, 50)
	if got := Code(err); got != CodeChatroomDisabled {
		t.Fatalf("code = %q, want %q (err=%v)", got, CodeChatroomDisabled, err)
	}
}

// TestMuteSetsTTLAndAppendsLedger: mute sets the Valkey TTL key as the
// authority and appends one action=mute ledger row.
func TestMuteSetsTTLAndAppendsLedger(t *testing.T) {
	env := newTestEnv(1)

	dto, err := env.svc.Mute(context.Background(), 1, 9, 10)
	if err != nil {
		t.Fatalf("Mute() error = %v", err)
	}
	if dto.ID != 1 || dto.UserID != 1 || dto.Minutes != 10 || dto.ExpiresAt != "2026-12-15 22:10:00" {
		t.Fatalf("Mute() DTO = %+v", dto)
	}

	if !env.cache.mutedNow(1) {
		t.Fatal("Valkey key must be set after Mute")
	}
	if ttl := env.cache.ttlOf(1); ttl != 600 {
		t.Fatalf("mute TTL = %d, want 600 (10*60)", ttl)
	}

	rows := env.repo.muteSnapshot()
	if len(rows) != 1 || rows[0].Action != ActionMute || rows[0].UserID != 1 || rows[0].AdminID != 9 || rows[0].Minutes != 10 {
		t.Fatalf("chat_mute ledger = %+v, want exactly one action=mute row", rows)
	}
}

// TestMuteUnknownUser maps a missing member to not_found.
func TestMuteUnknownUser(t *testing.T) {
	env := newTestEnv()
	_, err := env.svc.Mute(context.Background(), 999, 9, 10)
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("code = %q, want %q (err=%v)", got, CodeNotFound, err)
	}
	if rows := env.repo.muteSnapshot(); len(rows) != 0 {
		t.Fatalf("unknown-user mute wrote ledger = %+v, want none", rows)
	}
}

// TestMuteLedgerFailureKeepsKeySet proves the Valkey authority is independent
// of the audit ledger: an append failure still leaves the key set (v11 "即使
// 这行插入失败 Valkey key 仍独立生效").
func TestMuteLedgerFailureKeepsKeySet(t *testing.T) {
	env := newTestEnv(1)
	env.repo.failAppendMute = true

	_, err := env.svc.Mute(context.Background(), 1, 9, 10)
	if err == nil {
		t.Fatal("Mute() error = nil, want ledger append error")
	}
	if !env.cache.mutedNow(1) {
		t.Fatal("Valkey key must still be set even though the ledger append failed")
	}
}

// TestUnmuteDeletesKeyAndAppendsLedger is the acceptance anchor
// "unmute 删除 TTL key 且 chat_mute 仅追加台账": unmute deletes the authority
// key and only appends an action=unmute row, leaving the earlier mute row
// untouched (two rows total, never updated/deleted).
func TestUnmuteDeletesKeyAndAppendsLedger(t *testing.T) {
	env := newTestEnv(1)

	if _, err := env.svc.Mute(context.Background(), 1, 9, 10); err != nil {
		t.Fatal(err)
	}
	dto, err := env.svc.Unmute(context.Background(), 1, 9)
	if err != nil {
		t.Fatalf("Unmute() error = %v", err)
	}
	if dto.ID != 2 || dto.UserID != 1 || dto.Minutes != 0 {
		t.Fatalf("Unmute() DTO = %+v", dto)
	}

	if env.cache.mutedNow(1) {
		t.Fatal("Valkey key must be deleted after Unmute")
	}
	if dels := env.cache.deleteSnapshot(); len(dels) != 1 || dels[0] != 1 {
		t.Fatalf("delete calls = %v, want a single delete for user 1", dels)
	}

	rows := env.repo.muteSnapshot()
	if len(rows) != 2 {
		t.Fatalf("chat_mute ledger has %d rows, want exactly 2 (mute + unmute, append-only)", len(rows))
	}
	if rows[0].Action != ActionMute || rows[0].Minutes != 10 {
		t.Fatalf("first ledger row = %+v, want the untouched action=mute row", rows[0])
	}
	if rows[1].Action != ActionUnmute || rows[1].Minutes != 0 || rows[1].ExpiresAt != rows[1].CreatedAt {
		t.Fatalf("second ledger row = %+v, want an action=unmute row (minutes=0, expires_at=created_at)", rows[1])
	}
}

// TestUnmuteIdempotentAppends: unmuting a not-currently-muted member still
// appends an unmute row (the ledger records the operator's action honestly).
func TestUnmuteIdempotentAppends(t *testing.T) {
	env := newTestEnv(1)
	if _, err := env.svc.Unmute(context.Background(), 1, 9); err != nil {
		t.Fatalf("Unmute() error = %v", err)
	}
	rows := env.repo.muteSnapshot()
	if len(rows) != 1 || rows[0].Action != ActionUnmute {
		t.Fatalf("ledger = %+v, want one action=unmute row even when not muted", rows)
	}
}

func TestUnmuteUnknownUser(t *testing.T) {
	env := newTestEnv()
	_, err := env.svc.Unmute(context.Background(), 999, 9)
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("code = %q, want %q (err=%v)", got, CodeNotFound, err)
	}
}

// TestPublishFailureSwallowed is the acceptance anchor "发布失败只记日志不回滚
// 已写库（吞错不返 503）": a failing broadcaster does not roll back the stored
// message, does not surface an error, and only emits a log line.
func TestPublishFailureSwallowed(t *testing.T) {
	env := newTestEnv(1)
	env.broadcast.err = errors.New("sse down")

	dto, err := env.svc.Send(context.Background(), &Viewer{ID: 1, Name: "alice"}, "10.0.0.1", SendRequest{VodID: 42, Content: "你好"})
	if err != nil {
		t.Fatalf("Send() error = %v, want nil (publish failure must be swallowed, not a 503)", err)
	}
	if dto == nil || dto.ID != 1 {
		t.Fatalf("Send() DTO = %+v, want the persisted message", dto)
	}

	rows := env.repo.messageSnapshot()
	if len(rows) != 1 || rows[0].Content != "你好" {
		t.Fatalf("messages = %+v, want the message still persisted (no rollback)", rows)
	}

	logs := env.logger.snapshot()
	if len(logs) != 1 {
		t.Fatalf("log lines = %v, want exactly one swallow log", logs)
	}
}
