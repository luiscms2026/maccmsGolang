package chatroom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	svcchatroom "github.com/flipped-aurora/gin-vue-admin/server/service/social/chatroom"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// --- synthetic dependencies -----------------------------------------------

// memRepo is an in-memory chatroom.Repository: messages keyed by id, plus a
// user set for the (unused-by-send/pull) existence check.
type memRepo struct {
	mu        sync.Mutex
	messages  map[int64]svcchatroom.Message
	nextMsgID int64
	users     map[int64]bool
}

func newMemRepo(users ...int64) *memRepo {
	m := &memRepo{messages: map[int64]svcchatroom.Message{}, nextMsgID: 1, users: map[int64]bool{}}
	for _, u := range users {
		m.users[u] = true
	}
	return m
}

func (m *memRepo) InsertMessage(_ context.Context, msg svcchatroom.Message) (*svcchatroom.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg.ID = m.nextMsgID
	m.nextMsgID++
	m.messages[msg.ID] = msg
	cp := msg
	return &cp, nil
}

func (m *memRepo) ListAfter(_ context.Context, vodID, afterID int64, limit int) ([]svcchatroom.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.filterLocked(vodID, func(id int64) bool { return id > afterID })
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return firstN(rows, limit), nil
}

func (m *memRepo) ListLatest(_ context.Context, vodID int64, limit int) ([]svcchatroom.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.filterLocked(vodID, func(id int64) bool { return true })
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	return firstN(rows, limit), nil
}

func (m *memRepo) filterLocked(vodID int64, keep func(id int64) bool) []svcchatroom.Message {
	out := make([]svcchatroom.Message, 0, len(m.messages))
	for id, r := range m.messages {
		if r.VodID != vodID || r.Status != svcchatroom.StatusNormal || !keep(id) {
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

func (m *memRepo) AppendMute(_ context.Context, row svcchatroom.MuteRow) (*svcchatroom.MuteRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row.ID = 1
	cp := row
	return &cp, nil
}

func (m *memRepo) seed(rows ...svcchatroom.Message) {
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

func (m *memRepo) snapshot() []svcchatroom.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]svcchatroom.Message, 0, len(m.messages))
	for _, r := range m.messages {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func firstN(rows []svcchatroom.Message, n int) []svcchatroom.Message {
	if n <= 0 {
		return nil
	}
	if len(rows) > n {
		return rows[:n]
	}
	return rows
}

// memCache is an in-memory chatroom.Cache (mute authority).
type memCache struct {
	mu    sync.Mutex
	muted map[int64]bool
}

func newMemCache() *memCache { return &memCache{muted: map[int64]bool{}} }

func (c *memCache) IsMuted(_ context.Context, userID int64) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.muted[userID], nil
}

func (c *memCache) SetMute(_ context.Context, userID int64, _ int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.muted[userID] = true
	return nil
}

func (c *memCache) DeleteMute(_ context.Context, userID int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.muted, userID)
	return nil
}

// errCache fails every IsMuted call (the Valkey authority is down).
type errCache struct{ err error }

func (e errCache) IsMuted(context.Context, int64) (bool, error) { return false, e.err }
func (errCache) SetMute(context.Context, int64, int) error      { return errors.New("set down") }
func (errCache) DeleteMute(context.Context, int64) error        { return errors.New("del down") }

type publishCall struct {
	vodID int64
	msg   svcchatroom.MessageDTO
}

// recordingBroadcaster records publishes and can be told to fail.
type recordingBroadcaster struct {
	mu    sync.Mutex
	calls []publishCall
	err   error
}

func (b *recordingBroadcaster) Publish(_ context.Context, vodID int64, msg svcchatroom.MessageDTO) error {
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

type fixedConfig struct{ cfg svcchatroom.Config }

func (f fixedConfig) Config(context.Context) (svcchatroom.Config, error) { return f.cfg, nil }

type errConfig struct{ err error }

func (e errConfig) Config(context.Context) (svcchatroom.Config, error) {
	return svcchatroom.Config{}, e.err
}

type fixedUser struct{ v *svcchatroom.Viewer }

func (f fixedUser) Resolve(context.Context, string) (*svcchatroom.Viewer, error) { return f.v, nil }

type errUser struct{ err error }

func (e errUser) Resolve(context.Context, string) (*svcchatroom.Viewer, error) { return nil, e.err }

// capturingUser records the token it was handed, to prove the handler extracts
// and forwards the Bearer token (not just the resolved viewer).
type capturingUser struct {
	v     *svcchatroom.Viewer
	token string
}

func (c *capturingUser) Resolve(_ context.Context, token string) (*svcchatroom.Viewer, error) {
	c.token = token
	return c.v, nil
}

func viewer(id int64, name, nick string) *svcchatroom.Viewer {
	return &svcchatroom.Viewer{ID: id, Name: name, NickName: nick}
}

func defaultConfig() svcchatroom.Config {
	return svcchatroom.Config{
		Enabled:             true,
		Login:               true,
		MaxLength:           500,
		HistoryLimitDefault: 50,
		HistoryLimitMax:     100,
		MuteDefaultMinutes:  60,
	}
}

// --- wiring helpers -------------------------------------------------------

// testEnv bundles the adapter and its synthetic dependencies.
type testEnv struct {
	api       *Api
	repo      *memRepo
	broadcast *recordingBroadcaster
	logger    *recordingLogger
}

func newTestEnv(users ...int64) *testEnv {
	repo := newMemRepo(users...)
	broadcast := &recordingBroadcaster{}
	logger := &recordingLogger{}
	api := NewApi(repo, newMemCache(), broadcast, logger, fixedConfig{defaultConfig()}, fixedUser{nil})
	return &testEnv{api: api, repo: repo, broadcast: broadcast, logger: logger}
}

func seedMessages(repo *memRepo, vodID int64, contents ...string) {
	rows := make([]svcchatroom.Message, len(contents))
	for i, c := range contents {
		rows[i] = svcchatroom.Message{VodID: vodID, UserID: 1, UserName: "alice", Content: c, Status: svcchatroom.StatusNormal, CreatedAt: "2026-12-15 21:00:00"}
	}
	repo.seed(rows...)
}

// newRouter mounts the adapter on an /api group (the public prefix) like the
// integrator will.
func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// envelope is the v11 front-end body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

// do drives the real handler through a gin engine with a JSON body.
func do(t *testing.T, r *gin.Engine, method, path string, header map[string]string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd *bytes.Reader
	if body == "" {
		rd = bytes.NewReader(nil)
	} else {
		rd = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// doEnvelope drives the handler and decodes the front-end envelope.
func doEnvelope(t *testing.T, r *gin.Engine, method, path string, header map[string]string, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	w := do(t, r, method, path, header, body)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// --- TestD11 domain entry ------------------------------------------------

// TestD11 is the D11 domain entry for the public chatroom HTTP slice. It runs
// the V33494 (GET after_id pull) and V33577 (POST send) acceptance from
// reference/raw/trace.tsv lines 534–535.
func TestD11(t *testing.T) {
	t.Run("V33494", func(t *testing.T) {
		t.Run("after_id_incremental_no_dup_no_omission", testV33494Incremental)
		t.Run("first_load_latest_ascending", testV33494FirstLoad)
		t.Run("incremental_respects_limit", testV33494Limit)
		t.Run("vod_id_missing_422", testV33494VodIDMissing)
		t.Run("vod_id_non_positive_422", testV33494VodIDNonPositive)
		t.Run("after_id_negative_422", testV33494AfterIDNegative)
		t.Run("unknown_query_key_422", testV33494UnknownKey)
		t.Run("chatroom_disabled_403", testV33494Disabled)
		t.Run("config_error_503", testV33494ConfigError)
	})
	t.Run("V33577", func(t *testing.T) {
		t.Run("member_send_status_normal_and_publish", testV33577MemberSend)
		t.Run("guest_send_login_required_401", testV33577GuestLoginRequired)
		t.Run("muted_member_rejected_403", testV33577MutedMember)
		t.Run("publish_failure_swallowed_no_rollback", testV33577PublishFailureSwallowed)
		t.Run("mute_authority_down_503", testV33577MuteAuthorityDown)
		t.Run("missing_vod_id_422", testV33577MissingVodID)
		t.Run("empty_content_422", testV33577EmptyContent)
		t.Run("unknown_body_key_422", testV33577UnknownBodyKey)
		t.Run("chatroom_disabled_403", testV33577Disabled)
		t.Run("config_error_503", testV33577ConfigError)
		t.Run("user_resolve_error_503", testV33577UserResolveError)
		t.Run("bearer_token_forwarded", testV33577TokenForwarded)
	})
}

// --- V33494 (GET /api/chatroom/messages) ----------------------------------

// testV33494Incremental is the acceptance anchor "after_id 增量拉取无重复无遗漏":
// after_id=3 returns exactly ids 4..N ascending with no duplicates or gaps.
func testV33494Incremental(t *testing.T) {
	env := newTestEnv(1)
	seedMessages(env.repo, 42, "1", "2", "3", "4", "5", "6", "7", "8", "9", "10")
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodGet, "/api/chatroom/messages?vod_id=42&after_id=3&limit=100", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	if envv.Status != "ok" {
		t.Fatalf("status field = %q, want ok", envv.Status)
	}
	var items []messageView
	if err := json.Unmarshal(envv.Data, &items); err != nil {
		t.Fatalf("decode data %q: %v", envv.Data, err)
	}
	ids := make([]int64, len(items))
	for i, m := range items {
		ids[i] = m.ID
		if m.VodID != 42 || m.UserName != "alice" || m.CreatedAt != "2026-12-15 21:00:00" {
			t.Fatalf("item[%d] = %+v, want vod_id=42 alice created_at set", i, m)
		}
	}
	want := []int64{4, 5, 6, 7, 8, 9, 10}
	if len(ids) != len(want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids = %v, want %v (no duplicates, no omissions, ascending)", ids, want)
		}
	}
	if !hexTraceID.MatchString(envv.TraceID) || w.Header().Get("X-Trace-Id") != envv.TraceID {
		t.Fatalf("trace_id = %q / header %q, want 32 lowercase hex and match", envv.TraceID, w.Header().Get("X-Trace-Id"))
	}
}

func testV33494FirstLoad(t *testing.T) {
	env := newTestEnv(1)
	seedMessages(env.repo, 42, "1", "2", "3", "4", "5", "6", "7", "8", "9", "10")
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodGet, "/api/chatroom/messages?vod_id=42&limit=3", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var items []messageView
	if err := json.Unmarshal(envv.Data, &items); err != nil {
		t.Fatalf("decode data %q: %v", envv.Data, err)
	}
	if len(items) != 3 || items[0].ID != 8 || items[1].ID != 9 || items[2].ID != 10 {
		t.Fatalf("items ids = %+v, want latest 3 [8 9 10] ascending", items)
	}
}

func testV33494Limit(t *testing.T) {
	env := newTestEnv(1)
	seedMessages(env.repo, 42, "1", "2", "3", "4", "5")
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodGet, "/api/chatroom/messages?vod_id=42&after_id=2&limit=2", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var items []messageView
	if err := json.Unmarshal(envv.Data, &items); err != nil {
		t.Fatalf("decode data %q: %v", envv.Data, err)
	}
	if len(items) != 2 || items[0].ID != 3 || items[1].ID != 4 {
		t.Fatalf("items ids = %+v, want [3 4]", items)
	}
}

func testV33494VodIDMissing(t *testing.T) {
	env := newTestEnv(1)
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodGet, "/api/chatroom/messages", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", envv.Error)
	}
}

func testV33494VodIDNonPositive(t *testing.T) {
	env := newTestEnv(1)
	r := newRouter(env.api)

	for _, q := range []string{"vod_id=0", "vod_id=-1", "vod_id=abc", "vod_id=1.5"} {
		w, envv := doEnvelope(t, r, http.MethodGet, "/api/chatroom/messages?"+q, nil, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d, want 422 (body %q)", q, w.Code, w.Body.String())
		}
		if envv.Error != "validation_failed" {
			t.Fatalf("%s: error = %q, want validation_failed", q, envv.Error)
		}
	}
}

func testV33494AfterIDNegative(t *testing.T) {
	env := newTestEnv(1)
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodGet, "/api/chatroom/messages?vod_id=42&after_id=-1", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", envv.Error)
	}
}

func testV33494UnknownKey(t *testing.T) {
	env := newTestEnv(1)
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodGet, "/api/chatroom/messages?vod_id=42&foo=1", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", envv.Error)
	}
}

func testV33494Disabled(t *testing.T) {
	cfg := defaultConfig()
	cfg.Enabled = false
	api := NewApi(newMemRepo(1), newMemCache(), &recordingBroadcaster{}, &recordingLogger{}, fixedConfig{cfg}, fixedUser{nil})
	r := newRouter(api)

	w, envv := doEnvelope(t, r, http.MethodGet, "/api/chatroom/messages?vod_id=42", nil, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "chatroom_disabled" {
		t.Fatalf("error = %q, want chatroom_disabled", envv.Error)
	}
}

func testV33494ConfigError(t *testing.T) {
	api := NewApi(newMemRepo(1), newMemCache(), &recordingBroadcaster{}, &recordingLogger{}, errConfig{errors.New("config down")}, fixedUser{nil})
	r := newRouter(api)

	w, envv := doEnvelope(t, r, http.MethodGet, "/api/chatroom/messages?vod_id=42", nil, "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "dependency_unavailable" {
		t.Fatalf("error = %q, want dependency_unavailable", envv.Error)
	}
}

// --- V33577 (POST /api/chatroom/messages) ---------------------------------

// testV33577MemberSend anchors "无提交前审核发出即 status=1": a member send
// stores status=1 and publishes the chat.message_created event, returned 200
// with the public DTO (snake_case).
func testV33577MemberSend(t *testing.T) {
	env := newTestEnv(1)
	env.api.users = fixedUser{viewer(1, "alice", "爱丽丝")}
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages",
		map[string]string{"Authorization": "Bearer tok-1"},
		`{"vod_id":42,"content":"你好"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	if envv.Status != "ok" {
		t.Fatalf("status field = %q, want ok", envv.Status)
	}
	var mv messageView
	if err := json.Unmarshal(envv.Data, &mv); err != nil {
		t.Fatalf("decode data %q: %v", envv.Data, err)
	}
	if mv.ID != 1 || mv.VodID != 42 || mv.UserID != 1 || mv.UserName != "爱丽丝" || mv.Content != "你好" || mv.CreatedAt == "" {
		t.Fatalf("messageView = %+v, want id=1 vod=42 uid=1 name=爱丽丝 content=你好 created_at set", mv)
	}

	rows := env.repo.snapshot()
	if len(rows) != 1 {
		t.Fatalf("stored messages = %+v, want exactly 1", rows)
	}
	if rows[0].Status != svcchatroom.StatusNormal {
		t.Fatalf("stored status = %v, want StatusNormal (no pre-submit review)", rows[0].Status)
	}
	if rows[0].IP == "" {
		t.Fatal("stored ip must not be empty")
	}

	calls := env.broadcast.snapshot()
	if len(calls) != 1 || calls[0].vodID != 42 || calls[0].msg.ID != 1 || calls[0].msg.Content != "你好" {
		t.Fatalf("publish calls = %+v, want one chat.message_created for room 42", calls)
	}
}

func testV33577GuestLoginRequired(t *testing.T) {
	env := newTestEnv() // no users; login=true in defaultConfig
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages", nil, `{"vod_id":42,"content":"hi","name":"路人"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "unauthenticated" {
		t.Fatalf("error = %q, want unauthenticated", envv.Error)
	}
	if rows := env.repo.snapshot(); len(rows) != 0 {
		t.Fatalf("guest send wrote messages = %+v, want none", rows)
	}
}

// testV33577MutedMember is the acceptance anchor "禁言会员发送被拒": a muted
// member's send returns 403 chatroom_muted and writes/publishes nothing.
func testV33577MutedMember(t *testing.T) {
	cache := newMemCache()
	_ = cache.SetMute(context.Background(), 1, 600)
	api := NewApi(newMemRepo(1), cache, &recordingBroadcaster{}, &recordingLogger{}, fixedConfig{defaultConfig()}, fixedUser{viewer(1, "alice", "")})
	r := newRouter(api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages",
		map[string]string{"Authorization": "Bearer tok-1"},
		`{"vod_id":42,"content":"你好"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "chatroom_muted" {
		t.Fatalf("error = %q, want chatroom_muted", envv.Error)
	}
}

// testV33577PublishFailureSwallowed is the acceptance anchor "发布失败只记日志
// 不回滚已写库(不返 503)": a failing broadcaster does not roll back the stored
// message, returns 200 with the persisted DTO, and only emits a log line.
func testV33577PublishFailureSwallowed(t *testing.T) {
	env := newTestEnv(1)
	env.api.users = fixedUser{viewer(1, "alice", "")}
	env.broadcast.err = errors.New("sse down")
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages",
		map[string]string{"Authorization": "Bearer tok-1"},
		`{"vod_id":42,"content":"你好"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (publish failure must be swallowed, not a 503) (body %q)", w.Code, w.Body.String())
	}
	if envv.Status != "ok" {
		t.Fatalf("status field = %q, want ok", envv.Status)
	}
	var mv messageView
	if err := json.Unmarshal(envv.Data, &mv); err != nil {
		t.Fatalf("decode data %q: %v", envv.Data, err)
	}
	if mv.ID != 1 || mv.Content != "你好" {
		t.Fatalf("messageView = %+v, want the persisted message", mv)
	}

	rows := env.repo.snapshot()
	if len(rows) != 1 || rows[0].Content != "你好" {
		t.Fatalf("messages = %+v, want the message still persisted (no rollback)", rows)
	}

	logs := env.logger.snapshot()
	if len(logs) != 1 || !strings.Contains(logs[0], "chatroom publish failed") {
		t.Fatalf("log lines = %v, want exactly one swallow log", logs)
	}
}

// testV33577MuteAuthorityDown anchors the fail-closed Valkey mute gate: when the
// authority errors, the send fails closed with 503 dependency_unavailable (never
// guesses "not muted").
func testV33577MuteAuthorityDown(t *testing.T) {
	api := NewApi(newMemRepo(1), errCache{errors.New("valkey down")}, &recordingBroadcaster{}, &recordingLogger{}, fixedConfig{defaultConfig()}, fixedUser{viewer(1, "alice", "")})
	r := newRouter(api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages",
		map[string]string{"Authorization": "Bearer tok-1"},
		`{"vod_id":42,"content":"你好"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "dependency_unavailable" {
		t.Fatalf("error = %q, want dependency_unavailable", envv.Error)
	}
}

func testV33577MissingVodID(t *testing.T) {
	env := newTestEnv(1)
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages", nil, `{"content":"hi"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", envv.Error)
	}
}

func testV33577EmptyContent(t *testing.T) {
	env := newTestEnv(1)
	r := newRouter(env.api)

	for _, body := range []string{`{"vod_id":42}`, `{"vod_id":42,"content":""}`} {
		w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages", nil, body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d, want 422 (body %q)", body, w.Code, w.Body.String())
		}
		if envv.Error != "validation_failed" {
			t.Fatalf("%s: error = %q, want validation_failed", body, envv.Error)
		}
	}
}

func testV33577UnknownBodyKey(t *testing.T) {
	env := newTestEnv(1)
	r := newRouter(env.api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages", nil, `{"vod_id":42,"content":"hi","extra":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", envv.Error)
	}
}

func testV33577Disabled(t *testing.T) {
	cfg := defaultConfig()
	cfg.Enabled = false
	api := NewApi(newMemRepo(1), newMemCache(), &recordingBroadcaster{}, &recordingLogger{}, fixedConfig{cfg}, fixedUser{viewer(1, "alice", "")})
	r := newRouter(api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages",
		map[string]string{"Authorization": "Bearer tok-1"},
		`{"vod_id":42,"content":"你好"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "chatroom_disabled" {
		t.Fatalf("error = %q, want chatroom_disabled", envv.Error)
	}
}

func testV33577ConfigError(t *testing.T) {
	api := NewApi(newMemRepo(1), newMemCache(), &recordingBroadcaster{}, &recordingLogger{}, errConfig{errors.New("config down")}, fixedUser{viewer(1, "alice", "")})
	r := newRouter(api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages",
		map[string]string{"Authorization": "Bearer tok-1"},
		`{"vod_id":42,"content":"你好"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "dependency_unavailable" {
		t.Fatalf("error = %q, want dependency_unavailable", envv.Error)
	}
}

func testV33577UserResolveError(t *testing.T) {
	api := NewApi(newMemRepo(1), newMemCache(), &recordingBroadcaster{}, &recordingLogger{}, fixedConfig{defaultConfig()}, errUser{errors.New("token store down")})
	r := newRouter(api)

	w, envv := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages",
		map[string]string{"Authorization": "Bearer tok-1"},
		`{"vod_id":42,"content":"你好"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if envv.Error != "dependency_unavailable" {
		t.Fatalf("error = %q, want dependency_unavailable", envv.Error)
	}
}

func testV33577TokenForwarded(t *testing.T) {
	resolver := &capturingUser{v: viewer(1, "alice", "")}
	api := NewApi(newMemRepo(1), newMemCache(), &recordingBroadcaster{}, &recordingLogger{}, fixedConfig{defaultConfig()}, resolver)
	r := newRouter(api)

	w, _ := doEnvelope(t, r, http.MethodPost, "/api/chatroom/messages",
		map[string]string{"Authorization": "Bearer tok-42"},
		`{"vod_id":42,"content":"hi"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if resolver.token != "tok-42" {
		t.Fatalf("resolver token = %q, want tok-42", resolver.token)
	}
}
