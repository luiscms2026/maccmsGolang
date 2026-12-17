package danmaku

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	svcdanmaku "github.com/flipped-aurora/gin-vue-admin/server/service/social/danmaku"
	"github.com/gin-gonic/gin"
)

// ---------------------------------------------------------------------------
// Test doubles for the svcdanmaku service-slice boundaries
// ---------------------------------------------------------------------------

// memRepo is an in-memory svcdanmaku.Repository. It models only the rows the
// slice needs: status=1 visibility, episode ordering, id assignment, status
// lookup and report counting.
type memRepo struct {
	mu      sync.Mutex
	nextID  int64
	rows    map[int64]svcdanmaku.Danmaku
	reports map[int64]int32
}

func newMemRepo() *memRepo {
	return &memRepo{nextID: 1, rows: map[int64]svcdanmaku.Danmaku{}, reports: map[int64]int32{}}
}

func (m *memRepo) List(_ context.Context, vodID int64, sid, nid int32, limit int) ([]svcdanmaku.Danmaku, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]svcdanmaku.Danmaku, 0)
	for _, d := range m.rows {
		if d.VodID == vodID && d.SID == sid && d.NID == nid && d.Status == svcdanmaku.StatusApproved {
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

func (m *memRepo) Insert(_ context.Context, d svcdanmaku.Danmaku) (*svcdanmaku.Danmaku, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d.ID = m.nextID
	m.nextID++
	m.rows[d.ID] = d
	cp := d
	return &cp, nil
}

func (m *memRepo) FindStatus(_ context.Context, id int64) (svcdanmaku.Status, bool, error) {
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

func (m *memRepo) statusOf(id int64) svcdanmaku.Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rows[id].Status
}

func (m *memRepo) reportCount(id int64) int32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reports[id]
}

func (m *memRepo) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

func (m *memRepo) row(id int64) (svcdanmaku.Danmaku, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.rows[id]
	return d, ok
}

func (m *memRepo) seed(d svcdanmaku.Danmaku) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	d.ID = m.nextID
	m.nextID++
	m.rows[d.ID] = d
	return d.ID
}

// failingRepo fails every read with a raw (non-machine-code) error to exercise
// the dependency_unavailable mapping.
type failingRepo struct{}

func (failingRepo) List(context.Context, int64, int32, int32, int) ([]svcdanmaku.Danmaku, error) {
	return nil, errors.New("db down")
}
func (failingRepo) Insert(context.Context, svcdanmaku.Danmaku) (*svcdanmaku.Danmaku, error) {
	return nil, errors.New("db down")
}
func (failingRepo) FindStatus(context.Context, int64) (svcdanmaku.Status, bool, error) {
	return 0, false, errors.New("db down")
}
func (failingRepo) IncrReport(context.Context, int64) error { return errors.New("db down") }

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
	ev    svcdanmaku.CreatedEvent
}

func (b *recordingBroadcaster) Publish(_ context.Context, vodID int64, sid, nid int32, ev svcdanmaku.CreatedEvent) error {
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

// memLimiter is an in-memory svcdanmaku.RateLimiter with a 24h claim map and an
// optional "authority down" flag.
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

// rejectFilter is a ContentFilter that rejects any text containing 坏词.
type rejectFilter struct{}

func (rejectFilter) Filter(text string) (bool, string) {
	if strings.Contains(text, "坏词") {
		return false, text
	}
	return true, text
}

func (rejectFilter) HitsBlackKeyword(string) bool { return false }

// fixedUsers is a scripted UserResolver.
type fixedUsers struct {
	viewer *svcdanmaku.Viewer
	err    error
}

func (f fixedUsers) Resolve(context.Context, string) (*svcdanmaku.Viewer, error) {
	return f.viewer, f.err
}

func defaultConfig() svcdanmaku.Config {
	return svcdanmaku.Config{
		Enabled:          true,
		Audit:            false,
		Login:            true,
		MaxLength:        svcdanmaku.TextColumnMax,
		PullLimitDefault: svcdanmaku.DefaultPullLimit,
		PullLimitMax:     svcdanmaku.MaxPullLimit,
	}
}

func newService(repo svcdanmaku.Repository, bc *recordingBroadcaster, limiter *memLimiter, words svcdanmaku.ContentFilter, cfg svcdanmaku.Config) *svcdanmaku.Service {
	return svcdanmaku.New(repo, bc, limiter, words, nil, nil, func() svcdanmaku.Config { return cfg })
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// doJSON drives the real handler through a gin engine with an optional JSON body.
func doJSON(t *testing.T, r *gin.Engine, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// envelope is the v11 front-end success/error envelope.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return env
}

func member() *svcdanmaku.Viewer {
	return &svcdanmaku.Viewer{ID: 99, Name: "alice", NickName: "Alice"}
}

// ---------------------------------------------------------------------------
// Domain entry
// ---------------------------------------------------------------------------

// TestD11 is the D11 domain entry for the public danmaku HTTP slice. It runs
// the V33038 (list), V33105 (create), V33185 (dplayer) and V33240 (report)
// acceptance from reference/raw/trace.tsv lines 526–529.
func TestD11(t *testing.T) {
	t.Run("V33038", func(t *testing.T) {
		t.Run("list_approved_ordered_only", testV33038ListApprovedOrdered)
		t.Run("missing_params_422", testV33038MissingParams)
		t.Run("extra_key_422", testV33038ExtraKey)
		t.Run("disabled_403", testV33038Disabled)
		t.Run("limit_clamped", testV33038LimitClamped)
		t.Run("dependency_unavailable_503", testV33038DependencyUnavailable)
	})
	t.Run("V33105", func(t *testing.T) {
		t.Run("audit_true_no_publish", testV33105AuditTrueNoPublish)
		t.Run("approved_publishes", testV33105ApprovedPublishes)
		t.Run("guest_login_gate_401", testV33105GuestLoginGate)
		t.Run("guest_name_required_422", testV33105GuestNameRequired)
		t.Run("word_filter_rejected_422", testV33105WordFilterRejected)
		t.Run("play_time_float", testV33105PlayTimeFloat)
		t.Run("extra_key_422", testV33105ExtraKey)
		t.Run("malformed_json_422", testV33105MalformedJSON)
	})
	t.Run("V33185", func(t *testing.T) {
		t.Run("dplayer_field_order", testV33185FieldOrder)
		t.Run("dplayer_guest_author_zero", testV33185GuestAuthorZero)
	})
	t.Run("V33240", func(t *testing.T) {
		t.Run("unauthenticated_401", testV33240Unauthenticated)
		t.Run("counted_then_24h_dedup", testV33240Dedup)
		t.Run("not_found_404", testV33240NotFound)
		t.Run("closed_404", testV33240Closed)
		t.Run("non_numeric_id_404", testV33240NonNumericID)
		t.Run("limiter_fail_closed_429", testV33240LimiterFailClosed)
	})
}

// ---------------------------------------------------------------------------
// V33038 GET /api/danmaku
// ---------------------------------------------------------------------------

func testV33038ListApprovedOrdered(t *testing.T) {
	repo := newMemRepo()
	repo.seed(svcdanmaku.Danmaku{VodID: 1, SID: 1, NID: 1, PlayTime: 30, Type: 0, Color: "#FFFFFF", Text: "third", Status: svcdanmaku.StatusApproved})
	repo.seed(svcdanmaku.Danmaku{VodID: 1, SID: 1, NID: 1, PlayTime: 10, Type: 0, Color: "#FFFFFF", Text: "first", Status: svcdanmaku.StatusApproved})
	repo.seed(svcdanmaku.Danmaku{VodID: 1, SID: 1, NID: 1, PlayTime: 10, Type: 0, Color: "#FFFFFF", Text: "second", Status: svcdanmaku.StatusApproved})
	repo.seed(svcdanmaku.Danmaku{VodID: 1, SID: 1, NID: 1, PlayTime: 5, Type: 0, Color: "#FFFFFF", Text: "pending", Status: svcdanmaku.StatusHidden})

	api := NewApi(newService(repo, &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodGet, "/api/danmaku?vod_id=1&sid=1&nid=1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env.Status != "ok" {
		t.Fatalf("status field = %q, want ok", env.Status)
	}
	var rows []danmakuJSON
	if err := json.Unmarshal(env.Data, &rows); err != nil {
		t.Fatalf("decode data: %v (%s)", err, env.Data)
	}
	if len(rows) != 3 {
		t.Fatalf("len = %d, want 3 (pending hidden)", len(rows))
	}
	want := []string{"first", "second", "third"}
	for i, d := range rows {
		if d.Text != want[i] {
			t.Fatalf("rows[%d].Text = %q, want %q", i, d.Text, want[i])
		}
	}
	// Snake_case keys must be present in the public representation.
	if rows[0].VodID != 1 || rows[0].SID != 1 || rows[0].NID != 1 {
		t.Fatalf("row episode dims = (%d,%d,%d), want (1,1,1)", rows[0].VodID, rows[0].SID, rows[0].NID)
	}
}

func testV33038MissingParams(t *testing.T) {
	api := NewApi(newService(newMemRepo(), &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{})
	r := newRouter(api)

	for _, path := range []string{
		"/api/danmaku",
		"/api/danmaku?vod_id=1&sid=1",
		"/api/danmaku?vod_id=1&nid=1",
		"/api/danmaku?vod_id=1&sid=1&nid=1&limit=0",
		"/api/danmaku?vod_id=1&sid=1&nid=1&limit=-1",
	} {
		w := doJSON(t, r, http.MethodGet, path, "", nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("GET %s status = %d, want 422", path, w.Code)
		}
		if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeValidationFailed {
			t.Fatalf("GET %s error = %q, want validation_failed", path, env.Error)
		}
	}
}

func testV33038ExtraKey(t *testing.T) {
	api := NewApi(newService(newMemRepo(), &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodGet, "/api/danmaku?vod_id=1&sid=1&nid=1&extra=1", "", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeValidationFailed {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV33038Disabled(t *testing.T) {
	cfg := defaultConfig()
	cfg.Enabled = false
	api := NewApi(newService(newMemRepo(), &recordingBroadcaster{}, newMemLimiter(), nil, cfg), fixedUsers{})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodGet, "/api/danmaku?vod_id=1&sid=1&nid=1", "", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeDanmakuDisabled {
		t.Fatalf("error = %q, want danmaku_disabled", env.Error)
	}
}

func testV33038LimitClamped(t *testing.T) {
	repo := newMemRepo()
	for i := 0; i < 6; i++ {
		repo.seed(svcdanmaku.Danmaku{VodID: 1, SID: 1, NID: 1, PlayTime: float64(i), Type: 0, Color: "#FFFFFF", Text: "x", Status: svcdanmaku.StatusApproved})
	}
	cfg := defaultConfig()
	cfg.PullLimitDefault = 3
	cfg.PullLimitMax = 2000
	api := NewApi(newService(repo, &recordingBroadcaster{}, newMemLimiter(), nil, cfg), fixedUsers{})
	r := newRouter(api)

	// absent limit → default 3
	w := doJSON(t, r, http.MethodGet, "/api/danmaku?vod_id=1&sid=1&nid=1", "", nil)
	var rows []danmakuJSON
	if err := json.Unmarshal(decodeEnvelope(t, w).Data, &rows); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("default limit len = %d, want 3", len(rows))
	}

	// explicit limit=9999 clamped to max (pull_limit_max=5)
	cfg2 := defaultConfig()
	cfg2.PullLimitDefault = 5
	cfg2.PullLimitMax = 5
	api2 := NewApi(newService(repo, &recordingBroadcaster{}, newMemLimiter(), nil, cfg2), fixedUsers{})
	r2 := newRouter(api2)
	w2 := doJSON(t, r2, http.MethodGet, "/api/danmaku?vod_id=1&sid=1&nid=1&limit=9999", "", nil)
	var rows2 []danmakuJSON
	if err := json.Unmarshal(decodeEnvelope(t, w2).Data, &rows2); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(rows2) != 5 {
		t.Fatalf("clamped limit len = %d, want 5", len(rows2))
	}
}

func testV33038DependencyUnavailable(t *testing.T) {
	api := NewApi(newService(failingRepo{}, &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodGet, "/api/danmaku?vod_id=1&sid=1&nid=1", "", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != codeDependencyUnavailable {
		t.Fatalf("error = %q, want dependency_unavailable", env.Error)
	}
}

// ---------------------------------------------------------------------------
// V33105 POST /api/danmaku
// ---------------------------------------------------------------------------

func testV33105AuditTrueNoPublish(t *testing.T) {
	repo := newMemRepo()
	bc := &recordingBroadcaster{}
	cfg := defaultConfig()
	cfg.Audit = true
	cfg.Login = false
	api := NewApi(newService(repo, bc, newMemLimiter(), nil, cfg), fixedUsers{})
	api.clientIP = func(*gin.Context) string { return "203.0.113.1" }
	r := newRouter(api)

	body := `{"vod_id":1,"sid":1,"nid":1,"play_time":5,"type":0,"text":"待审弹幕","name":"游客"}`
	w := doJSON(t, r, http.MethodPost, "/api/danmaku", body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var dto danmakuJSON
	if err := json.Unmarshal(decodeEnvelope(t, w).Data, &dto); err != nil {
		t.Fatalf("decode dto: %v", err)
	}
	if repo.statusOf(dto.ID) != svcdanmaku.StatusHidden {
		t.Fatalf("stored status = %v, want hidden (audit=true)", repo.statusOf(dto.ID))
	}
	if len(bc.snapshot()) != 0 {
		t.Fatalf("broadcast calls = %d, want 0 (audit pending must not publish)", len(bc.snapshot()))
	}
	// The pending row must not appear in the public list.
	w2 := doJSON(t, r, http.MethodGet, "/api/danmaku?vod_id=1&sid=1&nid=1", "", nil)
	var rows []danmakuJSON
	if err := json.Unmarshal(decodeEnvelope(t, w2).Data, &rows); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("pending row leaked into list: %+v", rows)
	}
}

func testV33105ApprovedPublishes(t *testing.T) {
	repo := newMemRepo()
	bc := &recordingBroadcaster{}
	cfg := defaultConfig()
	cfg.Login = false
	api := NewApi(newService(repo, bc, newMemLimiter(), nil, cfg), fixedUsers{viewer: member()})
	api.clientIP = func(*gin.Context) string { return "203.0.113.2" }
	r := newRouter(api)

	body := `{"vod_id":3,"sid":2,"nid":5,"play_time":9.25,"type":1,"text":"立刻可见"}`
	w := doJSON(t, r, http.MethodPost, "/api/danmaku", body, map[string]string{"Authorization": "Bearer tok"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var dto danmakuJSON
	if err := json.Unmarshal(decodeEnvelope(t, w).Data, &dto); err != nil {
		t.Fatalf("decode dto: %v", err)
	}
	if repo.statusOf(dto.ID) != svcdanmaku.StatusApproved {
		t.Fatalf("stored status = %v, want approved", repo.statusOf(dto.ID))
	}
	if dto.UserName != "Alice" {
		t.Fatalf("user_name = %q, want Alice (member nick_name)", dto.UserName)
	}
	calls := bc.snapshot()
	if len(calls) != 1 {
		t.Fatalf("broadcast calls = %d, want 1", len(calls))
	}
	c := calls[0]
	if c.vodID != 3 || c.sid != 2 || c.nid != 5 {
		t.Fatalf("broadcast channel dims = (%d,%d,%d), want (3,2,5)", c.vodID, c.sid, c.nid)
	}
	if got := svcdanmaku.EpisodeChannel(c.vodID, c.sid, c.nid); got != "room:dm:3:2:5" {
		t.Fatalf("EpisodeChannel() = %q, want room:dm:3:2:5", got)
	}
	if c.ev.DanmakuID != dto.ID || c.ev.Time != 9.25 || c.ev.Type != 1 || c.ev.Author != "Alice" || c.ev.Text != "立刻可见" {
		t.Fatalf("event = %+v, want the stored row's publish fields", c.ev)
	}
}

func testV33105GuestLoginGate(t *testing.T) {
	repo := newMemRepo()
	bc := &recordingBroadcaster{}
	cfg := defaultConfig()
	cfg.Login = true
	api := NewApi(newService(repo, bc, newMemLimiter(), nil, cfg), fixedUsers{})
	r := newRouter(api)

	body := `{"vod_id":1,"sid":1,"nid":1,"play_time":1,"text":"不该被接受"}`
	w := doJSON(t, r, http.MethodPost, "/api/danmaku", body, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeUnauthenticated {
		t.Fatalf("error = %q, want unauthenticated", env.Error)
	}
	if repo.count() != 0 || len(bc.snapshot()) != 0 {
		t.Fatalf("rejected guest write must be side-effect free: rows=%d broadcasts=%d", repo.count(), len(bc.snapshot()))
	}
}

func testV33105GuestNameRequired(t *testing.T) {
	cfg := defaultConfig()
	cfg.Login = false
	api := NewApi(newService(newMemRepo(), &recordingBroadcaster{}, newMemLimiter(), nil, cfg), fixedUsers{})
	r := newRouter(api)

	for _, body := range []string{
		`{"vod_id":1,"sid":1,"nid":1,"play_time":1,"text":"缺昵称"}`,
		`{"vod_id":1,"sid":1,"nid":1,"play_time":1,"text":"x","name":"   "}`,
	} {
		w := doJSON(t, r, http.MethodPost, "/api/danmaku", body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s status = %d, want 422", body, w.Code)
		}
		if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeValidationFailed {
			t.Fatalf("body %s error = %q, want validation_failed", body, env.Error)
		}
	}
}

func testV33105WordFilterRejected(t *testing.T) {
	cfg := defaultConfig()
	cfg.Login = false
	api := NewApi(newService(newMemRepo(), &recordingBroadcaster{}, newMemLimiter(), rejectFilter{}, cfg), fixedUsers{})
	r := newRouter(api)

	body := `{"vod_id":1,"sid":1,"nid":1,"play_time":1,"text":"这是一句含坏词的话","name":"游客"}`
	w := doJSON(t, r, http.MethodPost, "/api/danmaku", body, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeWordFilterRejected {
		t.Fatalf("error = %q, want word_filter_rejected", env.Error)
	}
}

func testV33105PlayTimeFloat(t *testing.T) {
	repo := newMemRepo()
	cfg := defaultConfig()
	cfg.Login = false
	api := NewApi(newService(repo, &recordingBroadcaster{}, newMemLimiter(), nil, cfg), fixedUsers{})
	r := newRouter(api)

	body := `{"vod_id":1,"sid":1,"nid":1,"play_time":12.5,"type":2,"color":"#1a2B3c","text":"浮点时间","name":"游客"}`
	w := doJSON(t, r, http.MethodPost, "/api/danmaku", body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var dto danmakuJSON
	if err := json.Unmarshal(decodeEnvelope(t, w).Data, &dto); err != nil {
		t.Fatalf("decode dto: %v", err)
	}
	if dto.PlayTime != 12.5 {
		t.Fatalf("play_time = %v, want 12.5", dto.PlayTime)
	}
	if dto.Color != "#1a2B3c" {
		t.Fatalf("color = %q, want #1a2B3c (valid hex kept verbatim)", dto.Color)
	}
	if dto.Type != 2 {
		t.Fatalf("type = %d, want 2", dto.Type)
	}
	row, ok := repo.row(dto.ID)
	if !ok {
		t.Fatal("row not stored")
	}
	if row.PlayTime != 12.5 {
		t.Fatalf("stored play_time = %v, want 12.5", row.PlayTime)
	}
}

func testV33105ExtraKey(t *testing.T) {
	cfg := defaultConfig()
	cfg.Login = false
	api := NewApi(newService(newMemRepo(), &recordingBroadcaster{}, newMemLimiter(), nil, cfg), fixedUsers{})
	r := newRouter(api)

	body := `{"vod_id":1,"sid":1,"nid":1,"play_time":1,"text":"x","name":"n","bogus":true}`
	w := doJSON(t, r, http.MethodPost, "/api/danmaku", body, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeValidationFailed {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV33105MalformedJSON(t *testing.T) {
	cfg := defaultConfig()
	cfg.Login = false
	api := NewApi(newService(newMemRepo(), &recordingBroadcaster{}, newMemLimiter(), nil, cfg), fixedUsers{})
	r := newRouter(api)

	for _, body := range []string{"{not json", "", `"just a string"`} {
		w := doJSON(t, r, http.MethodPost, "/api/danmaku", body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422", body, w.Code)
		}
	}
}

// ---------------------------------------------------------------------------
// V33185 GET /api/danmaku/dplayer
// ---------------------------------------------------------------------------

func testV33185FieldOrder(t *testing.T) {
	repo := newMemRepo()
	repo.seed(svcdanmaku.Danmaku{VodID: 7, SID: 0, NID: 2, UserID: 99, UserName: "nick", PlayTime: 12.5, Type: 1, Color: "#FFFFFF", Text: "会员弹幕", Status: svcdanmaku.StatusApproved})
	repo.seed(svcdanmaku.Danmaku{VodID: 7, SID: 0, NID: 2, UserID: 0, UserName: "游客", PlayTime: 20, Type: 2, Color: "#0000FF", Text: "游客弹幕", Status: svcdanmaku.StatusApproved})

	api := NewApi(newService(repo, &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodGet, "/api/danmaku/dplayer?vod_id=7&sid=0&nid=2", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var body struct {
		Code int     `json:"code"`
		Data [][]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode dplayer body %q: %v", w.Body.String(), err)
	}
	if body.Code != 1 {
		t.Fatalf("code = %d, want 1", body.Code)
	}
	if len(body.Data) != 2 {
		t.Fatalf("data len = %d, want 2", len(body.Data))
	}

	// Fixed-length tuple [play_time, type, color(decimal), author, text] — the
	// order is part of the public contract.
	memberRow := body.Data[0]
	if len(memberRow) != 5 {
		t.Fatalf("row len = %d, want 5", len(memberRow))
	}
	if memberRow[0] != 12.5 {
		t.Fatalf("row[0] play_time = %#v, want 12.5", memberRow[0])
	}
	if memberRow[1] != float64(1) {
		t.Fatalf("row[1] type = %#v, want 1", memberRow[1])
	}
	if memberRow[2] != float64(16777215) {
		t.Fatalf("row[2] color = %#v, want 16777215", memberRow[2])
	}
	if memberRow[3] != "99" {
		t.Fatalf("row[3] author = %#v, want \"99\"", memberRow[3])
	}
	if memberRow[4] != "会员弹幕" {
		t.Fatalf("row[4] text = %#v, want 会员弹幕", memberRow[4])
	}

	guestRow := body.Data[1]
	if guestRow[3] != "0" {
		t.Fatalf("guest row[3] author = %#v, want \"0\"", guestRow[3])
	}
	if guestRow[2] != float64(255) {
		t.Fatalf("guest row[2] color = %#v, want 255 (#0000FF)", guestRow[2])
	}
}

func testV33185GuestAuthorZero(t *testing.T) {
	repo := newMemRepo()
	repo.seed(svcdanmaku.Danmaku{VodID: 1, SID: 1, NID: 1, UserID: 0, UserName: "游客", PlayTime: 1, Type: 0, Color: "#FFFFFF", Text: "x", Status: svcdanmaku.StatusApproved})

	api := NewApi(newService(repo, &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodGet, "/api/danmaku/dplayer?vod_id=1&sid=1&nid=1", "", nil)
	var body struct {
		Data [][]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data[0][3] != "0" {
		t.Fatalf("guest author = %#v, want \"0\"", body.Data[0][3])
	}
}

// ---------------------------------------------------------------------------
// V33240 POST /api/danmaku/{id}/report
// ---------------------------------------------------------------------------

func seedReportable(repo *memRepo) (approvedID, hiddenID int64) {
	approvedID = repo.seed(svcdanmaku.Danmaku{VodID: 1, SID: 1, NID: 1, UserID: 1, PlayTime: 1, Type: 0, Color: "#FFFFFF", Text: "a", Status: svcdanmaku.StatusApproved})
	hiddenID = repo.seed(svcdanmaku.Danmaku{VodID: 1, SID: 1, NID: 1, UserID: 1, PlayTime: 2, Type: 0, Color: "#FFFFFF", Text: "b", Status: svcdanmaku.StatusHidden})
	return
}

func testV33240Unauthenticated(t *testing.T) {
	repo := newMemRepo()
	approved, _ := seedReportable(repo)
	api := NewApi(newService(repo, &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodPost, "/api/danmaku/"+itoa(approved)+"/report", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeUnauthenticated {
		t.Fatalf("error = %q, want unauthenticated", env.Error)
	}
	if repo.reportCount(approved) != 0 {
		t.Fatalf("unauthenticated report must not count")
	}
}

func testV33240Dedup(t *testing.T) {
	repo := newMemRepo()
	approved, _ := seedReportable(repo)
	limiter := newMemLimiter()
	api := NewApi(newService(repo, &recordingBroadcaster{}, limiter, nil, defaultConfig()), fixedUsers{viewer: &svcdanmaku.Viewer{ID: 5}})
	r := newRouter(api)
	hdr := map[string]string{"Authorization": "Bearer tok"}

	// First report counts.
	w1 := doJSON(t, r, http.MethodPost, "/api/danmaku/"+itoa(approved)+"/report", "", hdr)
	if w1.Code != http.StatusNoContent {
		t.Fatalf("first report status = %d, want 204", w1.Code)
	}
	if repo.reportCount(approved) != 1 {
		t.Fatalf("report count = %d, want 1", repo.reportCount(approved))
	}

	// Second report within 24h is an idempotent 204 with no re-count.
	w2 := doJSON(t, r, http.MethodPost, "/api/danmaku/"+itoa(approved)+"/report", "", hdr)
	if w2.Code != http.StatusNoContent {
		t.Fatalf("duplicate report status = %d, want 204", w2.Code)
	}
	if repo.reportCount(approved) != 1 {
		t.Fatalf("duplicate report re-counted: count = %d, want still 1", repo.reportCount(approved))
	}
}

func testV33240NotFound(t *testing.T) {
	repo := newMemRepo()
	api := NewApi(newService(repo, &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{viewer: &svcdanmaku.Viewer{ID: 5}})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodPost, "/api/danmaku/999999/report", "", map[string]string{"Authorization": "Bearer tok"})
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeNotFound {
		t.Fatalf("error = %q, want not_found", env.Error)
	}
}

func testV33240Closed(t *testing.T) {
	repo := newMemRepo()
	_, hidden := seedReportable(repo)
	api := NewApi(newService(repo, &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{viewer: &svcdanmaku.Viewer{ID: 5}})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodPost, "/api/danmaku/"+itoa(hidden)+"/report", "", map[string]string{"Authorization": "Bearer tok"})
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (status!=1 same exit as missing)", w.Code)
	}
	if repo.reportCount(hidden) != 0 {
		t.Fatalf("closed target must not be counted")
	}
}

func testV33240NonNumericID(t *testing.T) {
	api := NewApi(newService(newMemRepo(), &recordingBroadcaster{}, newMemLimiter(), nil, defaultConfig()), fixedUsers{viewer: &svcdanmaku.Viewer{ID: 5}})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodPost, "/api/danmaku/abc/report", "", map[string]string{"Authorization": "Bearer tok"})
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (non-numeric id casts to 0 → not found)", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeNotFound {
		t.Fatalf("error = %q, want not_found", env.Error)
	}
}

func testV33240LimiterFailClosed(t *testing.T) {
	repo := newMemRepo()
	approved, _ := seedReportable(repo)
	limiter := newMemLimiter()
	limiter.down = true
	api := NewApi(newService(repo, &recordingBroadcaster{}, limiter, nil, defaultConfig()), fixedUsers{viewer: &svcdanmaku.Viewer{ID: 5}})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodPost, "/api/danmaku/"+itoa(approved)+"/report", "", map[string]string{"Authorization": "Bearer tok"})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if env := decodeEnvelope(t, w); env.Error != svcdanmaku.CodeTooManyRequests {
		t.Fatalf("error = %q, want too_many_requests", env.Error)
	}
	if repo.reportCount(approved) != 0 {
		t.Fatalf("fail-closed must not count: %d", repo.reportCount(approved))
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
