package danmaku

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
)

func TestStatusValid(t *testing.T) {
	if !StatusHidden.Valid() || !StatusApproved.Valid() {
		t.Fatal("both defined statuses must be valid")
	}
	if Status(-1).Valid() || Status(2).Valid() {
		t.Fatal("out-of-range status must be invalid")
	}
}

func TestCodeHelper(t *testing.T) {
	if got := Code(&Error{Code: CodeDanmakuDisabled}); got != CodeDanmakuDisabled {
		t.Fatalf("Code() = %q, want %q", got, CodeDanmakuDisabled)
	}
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want empty", got)
	}
	if got := Code(context.Canceled); got != "" {
		t.Fatalf("Code(non-Error) = %q, want empty", got)
	}
}

func TestEpisodeChannel(t *testing.T) {
	if got := EpisodeChannel(42, 1, 3); got != "room:dm:42:1:3" {
		t.Fatalf("EpisodeChannel() = %q, want %q", got, "room:dm:42:1:3")
	}
}

func TestNormalizeColor(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"#FFFFFF", "#FFFFFF"},
		{"  #fff  ", "#fff"},
		{"#ff00aabb", "#ff00aabb"},
		{"red", DefaultColor},
		{"", DefaultColor},
		{"#FFFFF", "#FFFFF"},         // 5 digits valid (3-8 range)
		{"#FFFFFFF", "#FFFFFFF"},     // 7 digits valid (3-8 range)
		{"#FF", DefaultColor},        // 2 digits invalid (<3)
		{"#ff00aabbc", DefaultColor}, // 9 digits invalid (>8)
		{"FFFFFF", DefaultColor},     // no leading #
		{"#gggggg", DefaultColor},    // non-hex
	}
	for _, tc := range cases {
		if got := normalizeColor(tc.in); got != tc.want {
			t.Errorf("normalizeColor(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHexColorToDecimal(t *testing.T) {
	if got := hexColorToDecimal("#FFFFFF"); got != 16777215 {
		t.Fatalf("hexColorToDecimal(#FFFFFF) = %d, want 16777215", got)
	}
	if got := hexColorToDecimal("#000000"); got != 0 {
		t.Fatalf("hexColorToDecimal(#000000) = %d, want 0", got)
	}
	if got := hexColorToDecimal("zzz"); got != 0 {
		t.Fatalf("hexColorToDecimal(non-hex) = %d, want 0", got)
	}
}

// memRepo is an in-memory Repository. It models only the rows the service
// slice needs: status=1 visibility, episode ordering, id assignment, status
// lookup and report counting.
type memRepo struct {
	mu      sync.Mutex
	nextID  int64
	rows    map[int64]Danmaku
	reports map[int64]int32
}

func newMemRepo() *memRepo {
	return &memRepo{nextID: 1, rows: map[int64]Danmaku{}, reports: map[int64]int32{}}
}

func (m *memRepo) List(_ context.Context, vodID int64, sid, nid int32, limit int) ([]Danmaku, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Danmaku, 0)
	for _, d := range m.rows {
		if d.VodID == vodID && d.SID == sid && d.NID == nid && d.Status == StatusApproved {
			out = append(out, d)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PlayTime != out[j].PlayTime {
			return out[i].PlayTime < out[j].PlayTime
		}
		return out[i].ID < out[j].ID
	})
	if limit >= 0 && limit < len(out) {
		out = out[:limit]
	}
	return out, nil
}

func (m *memRepo) Insert(_ context.Context, d Danmaku) (*Danmaku, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d.ID = m.nextID
	m.nextID++
	m.rows[d.ID] = d
	cp := d
	return &cp, nil
}

func (m *memRepo) FindStatus(_ context.Context, id int64) (Status, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.rows[id]
	if !ok {
		return 0, false, nil
	}
	return d.Status, true, nil
}

func (m *memRepo) IncrReport(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[id]; !ok {
		return errors.New("danmaku: missing row")
	}
	m.reports[id]++
	return nil
}

func (m *memRepo) reportCount(id int64) int32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reports[id]
}

func (m *memRepo) statusOf(id int64) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rows[id].Status
}

func (m *memRepo) snapshot() []Danmaku {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Danmaku, 0, len(m.rows))
	for _, d := range m.rows {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// recordingBroadcaster records every publish call and can be told to fail.
type recordingBroadcaster struct {
	mu    sync.Mutex
	calls []broadcastCall
	fail  error
}

type broadcastCall struct {
	vodID int64
	sid   int32
	nid   int32
	ev    CreatedEvent
}

func (b *recordingBroadcaster) Publish(_ context.Context, vodID int64, sid, nid int32, ev CreatedEvent) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, broadcastCall{vodID: vodID, sid: sid, nid: nid, ev: ev})
	return b.fail
}

func (b *recordingBroadcaster) snapshot() []broadcastCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]broadcastCall(nil), b.calls...)
}

// memLimiter is an in-memory RateLimiter: it remembers claimed identities and
// can simulate an unavailable authority (fail-closed).
type memLimiter struct {
	mu      sync.Mutex
	claimed map[string]bool
	down    bool
}

func newMemLimiter() *memLimiter {
	return &memLimiter{claimed: map[string]bool{}}
}

func (m *memLimiter) ClaimOnce(_ context.Context, _, identity string, _ int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.down {
		return false, errors.New("valkey unavailable")
	}
	if m.claimed[identity] {
		return false, nil
	}
	m.claimed[identity] = true
	return true, nil
}

func defaultConfig() Config {
	return Config{
		Enabled:          true,
		Audit:            false,
		Login:            true,
		MaxLength:        TextColumnMax,
		PullLimitDefault: DefaultPullLimit,
		PullLimitMax:     MaxPullLimit,
	}
}

func newService(repo Repository, b *recordingBroadcaster, l *memLimiter, cfg Config) *Service {
	return New(repo, b, l, nil, nil, nil, func() Config { return cfg })
}

// TestListOnlyApprovedOrdered covers V33038: the one-shot status=1 pull is
// ordered play_time ASC then id ASC and only returns approved rows.
func TestListOnlyApprovedOrdered(t *testing.T) {
	repo := newMemRepo()
	svc := newService(repo, &recordingBroadcaster{}, newMemLimiter(), defaultConfig())
	ctx := context.Background()

	// Seed rows out of id order and with a pending row that must be hidden.
	repo.Insert(ctx, Danmaku{VodID: 1, SID: 1, NID: 1, PlayTime: 30, Type: 0, Color: "#FFFFFF", Text: "third", Status: StatusApproved})
	repo.Insert(ctx, Danmaku{VodID: 1, SID: 1, NID: 1, PlayTime: 10, Type: 0, Color: "#FFFFFF", Text: "first", Status: StatusApproved})
	repo.Insert(ctx, Danmaku{VodID: 1, SID: 1, NID: 1, PlayTime: 10, Type: 0, Color: "#FFFFFF", Text: "second (same time)", Status: StatusApproved})
	repo.Insert(ctx, Danmaku{VodID: 1, SID: 1, NID: 1, PlayTime: 5, Type: 0, Color: "#FFFFFF", Text: "pending", Status: StatusHidden})

	got, err := svc.List(ctx, 1, 1, 1, 0)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("List() len = %d, want 3 (pending hidden)", len(got))
	}
	// Ordered by play_time asc; the two at 10 are ordered by id asc.
	want := []string{"first", "second (same time)", "third"}
	for i, d := range got {
		if d.Text != want[i] {
			t.Fatalf("List()[%d].Text = %q, want %q (order %v)", i, d.Text, want[i], got)
		}
	}
}

// TestListDisabled covers the danmaku_disabled gate on List/DPlayer.
func TestListDisabled(t *testing.T) {
	repo := newMemRepo()
	cfg := defaultConfig()
	cfg.Enabled = false
	svc := newService(repo, &recordingBroadcaster{}, newMemLimiter(), cfg)

	if _, err := svc.List(context.Background(), 1, 1, 1, 0); Code(err) != CodeDanmakuDisabled {
		t.Fatalf("List() code = %q, want %q", Code(err), CodeDanmakuDisabled)
	}
	if _, err := svc.DPlayer(context.Background(), 1, 1, 1, 0); Code(err) != CodeDanmakuDisabled {
		t.Fatalf("DPlayer() code = %q, want %q", Code(err), CodeDanmakuDisabled)
	}
}

// TestDPlayerFieldOrder covers V33185 and the positive example "DPlayer 字段
// 顺序正确": the fixed-length tuple is exactly
// [play_time, type, color(decimal), author(user_id|"0"), text].
func TestDPlayerFieldOrder(t *testing.T) {
	repo := newMemRepo()
	svc := newService(repo, &recordingBroadcaster{}, newMemLimiter(), defaultConfig())
	ctx := context.Background()

	if _, err := repo.Insert(ctx, Danmaku{VodID: 7, SID: 0, NID: 2, UserID: 99, UserName: "nick", PlayTime: 12.5, Type: 1, Color: "#FFFFFF", Text: "会员弹幕", Status: StatusApproved}); err != nil {
		t.Fatalf("seed member error = %v", err)
	}
	if _, err := repo.Insert(ctx, Danmaku{VodID: 7, SID: 0, NID: 2, UserID: 0, UserName: "游客", PlayTime: 20, Type: 2, Color: "#0000FF", Text: "游客弹幕", Status: StatusApproved}); err != nil {
		t.Fatalf("seed guest error = %v", err)
	}

	rows, err := svc.DPlayer(ctx, 7, 0, 2, 0)
	if err != nil {
		t.Fatalf("DPlayer() error = %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("DPlayer() len = %d, want 2", len(rows))
	}

	memberRow := rows[0]
	if memberRow[0] != 12.5 {
		t.Fatalf("row[0] play_time = %#v, want 12.5", memberRow[0])
	}
	if memberRow[1] != 1 {
		t.Fatalf("row[1] type = %#v, want 1", memberRow[1])
	}
	if memberRow[2] != 16777215 {
		t.Fatalf("row[2] color = %#v, want 16777215", memberRow[2])
	}
	if memberRow[3] != "99" {
		t.Fatalf("row[3] author = %#v, want \"99\" (member user_id)", memberRow[3])
	}
	if memberRow[4] != "会员弹幕" {
		t.Fatalf("row[4] text = %#v, want 会员弹幕", memberRow[4])
	}

	guestRow := rows[1]
	if guestRow[3] != "0" {
		t.Fatalf("guest row[3] author = %#v, want \"0\"", guestRow[3])
	}
	if guestRow[2] != 255 {
		t.Fatalf("guest row[2] color = %#v, want 255 (#0000FF)", guestRow[2])
	}
	if guestRow[1] != 2 {
		t.Fatalf("guest row[1] type = %#v, want 2", guestRow[1])
	}

	// The member id must not leak into the author field — it is the user_id.
	if memberRow[3] != "99" {
		t.Fatalf("member author = %#v, want the numeric user_id string", memberRow[3])
	}
}

// TestCreateAuditTrueNoPublish covers the negative example "audit 下不发布":
// audit=true stores status=0 and never calls the broadcaster.
func TestCreateAuditTrueNoPublish(t *testing.T) {
	repo := newMemRepo()
	bc := &recordingBroadcaster{}
	cfg := defaultConfig()
	cfg.Audit = true
	svc := newService(repo, bc, newMemLimiter(), cfg)
	ctx := context.Background()

	member := &Viewer{ID: 1, Name: "alice", NickName: "Alice"}
	got, err := svc.Create(ctx, member, "203.0.113.1", CreateRequest{VodID: 1, SID: 1, NID: 1, PlayTime: 5, Type: 0, Color: "#FF0000", Text: "待审弹幕"})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if repo.statusOf(got.ID) != StatusHidden {
		t.Fatalf("Create(audit=true) stored status = %v, want hidden", repo.statusOf(got.ID))
	}
	if len(bc.snapshot()) != 0 {
		t.Fatalf("broadcast calls = %d, want 0 (audit pending must not publish)", len(bc.snapshot()))
	}

	// The pending row must not appear in the public list.
	list, err := svc.List(ctx, 1, 1, 1, 0)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("pending row leaked into list: %+v", list)
	}
}

// TestCreateApprovedPublishes covers the positive example "audit 通过后发布":
// audit=false stores status=1 and publishes danmaku.created to
// room:dm:<vod>:<sid>:<nid> through the injected broadcaster.
func TestCreateApprovedPublishes(t *testing.T) {
	repo := newMemRepo()
	bc := &recordingBroadcaster{}
	svc := newService(repo, bc, newMemLimiter(), defaultConfig())
	ctx := context.Background()

	member := &Viewer{ID: 7, Name: "bob", NickName: "Bob"}
	got, err := svc.Create(ctx, member, "203.0.113.2", CreateRequest{VodID: 3, SID: 2, NID: 5, PlayTime: 9.25, Type: 1, Color: "#FFFFFF", Text: "立刻可见"})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if repo.statusOf(got.ID) != StatusApproved {
		t.Fatalf("Create(audit=false) stored status = %v, want approved", repo.statusOf(got.ID))
	}

	calls := bc.snapshot()
	if len(calls) != 1 {
		t.Fatalf("broadcast calls = %d, want 1", len(calls))
	}
	c := calls[0]
	if c.vodID != 3 || c.sid != 2 || c.nid != 5 {
		t.Fatalf("broadcast channel dims = (%d,%d,%d), want (3,2,5)", c.vodID, c.sid, c.nid)
	}
	if got := EpisodeChannel(c.vodID, c.sid, c.nid); got != "room:dm:3:2:5" {
		t.Fatalf("EpisodeChannel() = %q, want %q", got, "room:dm:3:2:5")
	}
	if c.ev.DanmakuID != got.ID {
		t.Fatalf("event danmaku_id = %d, want %d", c.ev.DanmakuID, got.ID)
	}
	if c.ev.Time != 9.25 || c.ev.Type != 1 || c.ev.Color != "#FFFFFF" || c.ev.Author != "Bob" || c.ev.Text != "立刻可见" {
		t.Fatalf("event = %+v, want the stored row's publish fields", c.ev)
	}
}

// TestCreateGuestLoginGate covers the negative example "未登录 401": a guest
// send under config.danmaku.login=true is unauthenticated and writes nothing.
func TestCreateGuestLoginGate(t *testing.T) {
	repo := newMemRepo()
	bc := &recordingBroadcaster{}
	svc := newService(repo, bc, newMemLimiter(), defaultConfig()) // login=true

	_, err := svc.Create(context.Background(), nil, "203.0.113.3", CreateRequest{VodID: 1, SID: 0, NID: 0, PlayTime: 1, Type: 0, Text: "游客"})
	if Code(err) != CodeUnauthenticated {
		t.Fatalf("Create(guest, login=true) code = %q, want %q", Code(err), CodeUnauthenticated)
	}
	if len(repo.snapshot()) != 0 || len(bc.snapshot()) != 0 {
		t.Fatalf("rejected guest write must be side-effect free: rows=%d broadcasts=%d", len(repo.snapshot()), len(bc.snapshot()))
	}
}

// TestCreateGuestAllowed covers login=false: a guest may send with a nickname,
// stored with user_id=0 and the guest name.
func TestCreateGuestAllowed(t *testing.T) {
	repo := newMemRepo()
	bc := &recordingBroadcaster{}
	cfg := defaultConfig()
	cfg.Login = false
	svc := newService(repo, bc, newMemLimiter(), cfg)

	got, err := svc.Create(context.Background(), nil, "203.0.113.4", CreateRequest{VodID: 1, SID: 0, NID: 0, PlayTime: 1, Type: 0, Color: "#ABCDEF", Text: "游客弹幕", Name: "路人"})
	if err != nil {
		t.Fatalf("Create(guest, login=false) error = %v", err)
	}
	if got.UserID != 0 || got.UserName != "路人" {
		t.Fatalf("guest row = %+v, want user_id=0 user_name=路人", got)
	}
}

// TestCreateGuestNameValidation covers the guest nickname rules.
func TestCreateGuestNameValidation(t *testing.T) {
	repo := newMemRepo()
	cfg := defaultConfig()
	cfg.Login = false
	svc := newService(repo, &recordingBroadcaster{}, newMemLimiter(), cfg)

	for _, name := range []string{"", "   ", "1234567890123456789012345678901", "bad\x00name"} {
		_, err := svc.Create(context.Background(), nil, "203.0.113.5", CreateRequest{VodID: 1, SID: 0, NID: 0, PlayTime: 1, Type: 0, Text: "x", Name: name})
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Create(guest name=%q) code = %q, want %q", name, Code(err), CodeValidationFailed)
		}
	}
}

// TestCreateValidation covers the episode/type/play_time shape checks.
func TestCreateValidation(t *testing.T) {
	repo := newMemRepo()
	svc := newService(repo, &recordingBroadcaster{}, newMemLimiter(), defaultConfig())
	member := &Viewer{ID: 1, Name: "a", NickName: "A"}

	cases := []struct {
		name string
		req  CreateRequest
	}{
		{"vod_id zero", CreateRequest{VodID: 0, SID: 0, NID: 0, PlayTime: 1, Type: 0, Text: "x"}},
		{"negative sid", CreateRequest{VodID: 1, SID: -1, NID: 0, PlayTime: 1, Type: 0, Text: "x"}},
		{"negative nid", CreateRequest{VodID: 1, SID: 0, NID: -1, PlayTime: 1, Type: 0, Text: "x"}},
		{"type out of range", CreateRequest{VodID: 1, SID: 0, NID: 0, PlayTime: 1, Type: 3, Text: "x"}},
		{"negative play_time", CreateRequest{VodID: 1, SID: 0, NID: 0, PlayTime: -1, Type: 0, Text: "x"}},
		{"empty text", CreateRequest{VodID: 1, SID: 0, NID: 0, PlayTime: 1, Type: 0, Text: ""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Create(context.Background(), member, "203.0.113.6", tc.req)
			if Code(err) != CodeValidationFailed {
				t.Fatalf("Create() code = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
			}
		})
	}
}

// TestCreatePublishFailureSwallowed covers issue #757: a broadcaster failure is
// logged and the already-written row is still returned as a success.
func TestCreatePublishFailureSwallowed(t *testing.T) {
	repo := newMemRepo()
	bc := &recordingBroadcaster{fail: errors.New("sse down")}
	var logged string
	svc := New(repo, bc, newMemLimiter(), nil, nil, LoggerFunc(func(msg string) { logged = msg }), func() Config { return defaultConfig() })

	got, err := svc.Create(context.Background(), &Viewer{ID: 1, Name: "a", NickName: "A"}, "203.0.113.7", CreateRequest{VodID: 1, SID: 0, NID: 0, PlayTime: 1, Type: 0, Text: "x"})
	if err != nil {
		t.Fatalf("Create() error = %v, want nil (publish failure swallowed)", err)
	}
	if repo.statusOf(got.ID) != StatusApproved {
		t.Fatalf("Create() stored status = %v, want approved (row kept)", repo.statusOf(got.ID))
	}
	if logged == "" {
		t.Fatal("publish failure was not logged")
	}
}

// TestReportFlow covers V33240: login, existence, closed and 24h dedup.
func TestReportFlow(t *testing.T) {
	repo := newMemRepo()
	limiter := newMemLimiter()
	svc := newService(repo, &recordingBroadcaster{}, limiter, defaultConfig())
	ctx := context.Background()
	member := &Viewer{ID: 5, Name: "a", NickName: "A"}

	approved, _ := repo.Insert(ctx, Danmaku{VodID: 1, SID: 0, NID: 0, UserID: 1, PlayTime: 1, Type: 0, Color: "#FFFFFF", Text: "a", Status: StatusApproved})
	pending, _ := repo.Insert(ctx, Danmaku{VodID: 1, SID: 0, NID: 0, UserID: 1, PlayTime: 2, Type: 0, Color: "#FFFFFF", Text: "b", Status: StatusHidden})

	t.Run("unauthenticated", func(t *testing.T) {
		if _, err := svc.Report(ctx, approved.ID, nil); Code(err) != CodeUnauthenticated {
			t.Fatalf("Report(guest) code = %q, want %q", Code(err), CodeUnauthenticated)
		}
	})

	t.Run("not found", func(t *testing.T) {
		if _, err := svc.Report(ctx, 9999, member); Code(err) != CodeNotFound {
			t.Fatalf("Report(missing) code = %q, want %q", Code(err), CodeNotFound)
		}
	})

	t.Run("closed status", func(t *testing.T) {
		out, err := svc.Report(ctx, pending.ID, member)
		if err != nil {
			t.Fatalf("Report(pending) error = %v", err)
		}
		if out != ReportClosed {
			t.Fatalf("Report(pending) = %v, want ReportClosed", out)
		}
		if repo.reportCount(pending.ID) != 0 {
			t.Fatalf("closed target must not be counted")
		}
	})

	t.Run("first report counted", func(t *testing.T) {
		out, err := svc.Report(ctx, approved.ID, member)
		if err != nil {
			t.Fatalf("Report() error = %v", err)
		}
		if out != ReportCounted {
			t.Fatalf("Report() = %v, want ReportCounted", out)
		}
		if repo.reportCount(approved.ID) != 1 {
			t.Fatalf("report count = %d, want 1", repo.reportCount(approved.ID))
		}
	})

	t.Run("24h duplicate dedup", func(t *testing.T) {
		out, err := svc.Report(ctx, approved.ID, member)
		if err != nil {
			t.Fatalf("Report(dup) error = %v", err)
		}
		if out != ReportDuplicate {
			t.Fatalf("Report(dup) = %v, want ReportDuplicate", out)
		}
		if repo.reportCount(approved.ID) != 1 {
			t.Fatalf("duplicate report re-counted: count = %d, want still 1", repo.reportCount(approved.ID))
		}
	})

	t.Run("different user is independent", func(t *testing.T) {
		other := &Viewer{ID: 6, Name: "b", NickName: "B"}
		out, err := svc.Report(ctx, approved.ID, other)
		if err != nil {
			t.Fatalf("Report(other) error = %v", err)
		}
		if out != ReportCounted {
			t.Fatalf("Report(other) = %v, want ReportCounted", out)
		}
		if repo.reportCount(approved.ID) != 2 {
			t.Fatalf("report count = %d, want 2", repo.reportCount(approved.ID))
		}
	})
}

// TestReportLimiterFailClosed covers the fail-closed path: a Valkey outage on
// the dedup authority is mapped to too_many_requests, not a 500 or a silent
// count.
func TestReportLimiterFailClosed(t *testing.T) {
	repo := newMemRepo()
	approved, _ := repo.Insert(context.Background(), Danmaku{VodID: 1, SID: 0, NID: 0, UserID: 1, PlayTime: 1, Type: 0, Color: "#FFFFFF", Text: "a", Status: StatusApproved})

	limiter := newMemLimiter()
	limiter.down = true
	svc := newService(repo, &recordingBroadcaster{}, limiter, defaultConfig())

	_, err := svc.Report(context.Background(), approved.ID, &Viewer{ID: 5})
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("Report(down) code = %q, want %q", Code(err), CodeTooManyRequests)
	}
	if repo.reportCount(approved.ID) != 0 {
		t.Fatalf("fail-closed must not count: %d", repo.reportCount(approved.ID))
	}
}

// LoggerFunc adapts a func to the Logger interface.
type LoggerFunc func(string)

func (f LoggerFunc) Error(msg string) { f(msg) }
