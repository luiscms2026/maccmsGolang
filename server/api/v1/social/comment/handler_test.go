package comment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	svccomment "github.com/flipped-aurora/gin-vue-admin/server/service/social/comment"
	"github.com/gin-gonic/gin"
)

// --- synthetic repository ---------------------------------------------------

// memTestRepo implements svccomment.Repository in memory, mirroring the
// visibility and parent-gate semantics of the production comment table.
type memTestRepo struct {
	mu       sync.Mutex
	nextID   int64
	now      time.Time
	comments map[int64]svccomment.Comment
}

func newMemTestRepo(now time.Time) *memTestRepo {
	return &memTestRepo{nextID: 1, now: now, comments: map[int64]svccomment.Comment{}}
}

func (m *memTestRepo) TopLevel(_ context.Context, mid int8, rid int32, offset, limit int) ([]svccomment.Comment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := make([]svccomment.Comment, 0)
	for _, c := range m.comments {
		if c.Mid == mid && c.Rid == rid && c.PID == 0 && c.Status == svccomment.StatusApproved {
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

func (m *memTestRepo) CountTopLevel(_ context.Context, mid int8, rid int32) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, c := range m.comments {
		if c.Mid == mid && c.Rid == rid && c.PID == 0 && c.Status == svccomment.StatusApproved {
			n++
		}
	}
	return n, nil
}

func (m *memTestRepo) Replies(_ context.Context, parentIDs []int64) ([]svccomment.Comment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := make(map[int64]struct{}, len(parentIDs))
	for _, id := range parentIDs {
		want[id] = struct{}{}
	}
	rows := make([]svccomment.Comment, 0)
	for _, c := range m.comments {
		if _, ok := want[c.PID]; ok && c.Status == svccomment.StatusApproved {
			rows = append(rows, c)
		}
	}
	return rows, nil
}

func (m *memTestRepo) FindParent(_ context.Context, pid int64, mid int8, rid int32) (*svccomment.Comment, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.comments {
		if c.ID == pid && c.Mid == mid && c.Rid == rid && c.PID == 0 && c.Status == svccomment.StatusApproved {
			cc := c
			return &cc, true, nil
		}
	}
	return nil, false, nil
}

func (m *memTestRepo) Insert(_ context.Context, c svccomment.Comment) (*svccomment.Comment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.ID = m.nextID
	m.nextID++
	c.CreatedAt = m.now
	m.comments[c.ID] = c
	cc := c
	return &cc, nil
}

func (m *memTestRepo) SetStatus(_ context.Context, ids []int64, status svccomment.Status) (int, error) {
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

// --- synthetic dependencies ------------------------------------------------

type fixedConfig struct{ cfg Config }

func (f fixedConfig) Config(context.Context) (Config, error) { return f.cfg, nil }

type errConfig struct{ err error }

func (e errConfig) Config(context.Context) (Config, error) { return Config{}, e.err }

type fixedUser struct{ u *User }

func (f fixedUser) Resolve(context.Context, string) (*User, error) { return f.u, nil }

type errUser struct{ err error }

func (e errUser) Resolve(context.Context, string) (*User, error) { return nil, e.err }

// passFilter allows everything and echoes the input back unchanged.
type passFilter struct{}

func (passFilter) Filter(_ context.Context, text string) (bool, string, error) {
	return true, text, nil
}

func (passFilter) FilterGuestName(_ context.Context, name string) (bool, string, error) {
	return true, name, nil
}

// denyFilter rejects content containing a banned substring.
type denyFilter struct{ banned string }

func (d denyFilter) Filter(_ context.Context, text string) (bool, string, error) {
	return !strings.Contains(text, d.banned), text, nil
}

func (d denyFilter) FilterGuestName(_ context.Context, name string) (bool, string, error) {
	return !strings.Contains(name, d.banned), name, nil
}

type errFilter struct{ err error }

func (e errFilter) Filter(context.Context, string) (bool, string, error) { return false, "", e.err }
func (e errFilter) FilterGuestName(context.Context, string) (bool, string, error) {
	return false, "", e.err
}

// neverLimiter always allows (timespan<=0 semantics).
type neverLimiter struct{}

func (neverLimiter) Assert(string, string, int, int) error { return nil }

// onceLimiter allows the first call and rejects the rest with a Retry-After.
type onceLimiter struct {
	mu    sync.Mutex
	calls int
}

func (o *onceLimiter) Assert(_, _ string, _, _ int) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls++
	if o.calls > 1 {
		return &limitError{retryAfter: 30}
	}
	return nil
}

type limitError struct{ retryAfter int }

func (e *limitError) Error() string          { return "too_many_requests" }
func (e *limitError) RetryAfterSeconds() int { return e.retryAfter }

// recordingLimiter records the identities passed to Assert and always allows.
// It locks in the P1 fix that the comment-post cooldown bucket is keyed by the
// connection-level RemoteIP, never a caller-supplied forwarded header.
type recordingLimiter struct {
	mu         sync.Mutex
	identities []string
}

func (r *recordingLimiter) Assert(_, identity string, _, _ int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.identities = append(r.identities, identity)
	return nil
}

// envelope is the v11 front-end body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// newApi builds an adapter over a fresh in-memory repo with the given
// dependencies.
func newApi(cfg Config, users UserResolver, words WordFilter, limiter RateLimiter) (*Api, *memTestRepo) {
	repo := newMemTestRepo(time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC))
	return NewApi(svccomment.New(repo), fixedConfig{cfg}, users, words, limiter), repo
}

func do(t *testing.T, r *gin.Engine, method, path string, header map[string]string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != nil {
		req = httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func doEnvelope(t *testing.T, r *gin.Engine, method, path string, header map[string]string, body []byte) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	w := do(t, r, method, path, header, body)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// listData decodes the paginated list body.
type listData struct {
	Items      []listItem `json:"items"`
	Pagination struct {
		Page       int `json:"page"`
		PerPage    int `json:"per_page"`
		Total      int `json:"total"`
		TotalPages int `json:"total_pages"`
	} `json:"pagination"`
}

type listItem struct {
	ID         int64      `json:"id"`
	PID        int64      `json:"pid"`
	UserName   string     `json:"user_name"`
	Content    string     `json:"content"`
	ReplyCount int32      `json:"reply_count"`
	Replies    []listItem `json:"replies"`
}

// createData decodes the create response body.
type createData struct {
	ID         int64  `json:"id"`
	PID        int64  `json:"pid"`
	UserID     int64  `json:"user_id"`
	UserName   string `json:"user_name"`
	Content    string `json:"content"`
	Status     int8   `json:"status"`
	ReplyCount int32  `json:"reply_count"`
}

// TestD11 is the D11 domain entry for the public comment HTTP slice. It runs
// the V29743 (list) and V29812 (create) acceptance from reference/raw/trace.tsv
// lines 460–461.
func TestD11(t *testing.T) {
	t.Run("V29743", func(t *testing.T) {
		t.Run("list_paginated_thread", testV29743ListThread)
		t.Run("empty_replies_fields_present", testV29743EmptyRepliesFields)
		t.Run("unknown_mid_422", testV29743UnknownMid)
		t.Run("missing_rid_422", testV29743MissingRid)
		t.Run("extra_query_key_422", testV29743ExtraQueryKey)
		t.Run("comment_disabled_403", testV29743Disabled)
		t.Run("pagination_math", testV29743Pagination)
	})
	t.Run("V29812", func(t *testing.T) {
		t.Run("create_audit_false_status_1", testV29812CreateApproved)
		t.Run("create_audit_true_status_0", testV29812CreatePending)
		t.Run("guest_name_default", testV29812GuestNameDefault)
		t.Run("empty_submitted_name_preserved", testV29812EmptySubmittedNamePreserved)
		t.Run("login_gate_unauthenticated_401", testV29812LoginGate)
		t.Run("login_gate_member_ok", testV29812MemberOk)
		t.Run("parent_pending_422", testV29812ParentPending)
		t.Run("unknown_mid_422", testV29812UnknownMid)
		t.Run("empty_content_422", testV29812EmptyContent)
		t.Run("name_too_long_422", testV29812NameTooLong)
		t.Run("extra_key_422", testV29812ExtraKey)
		t.Run("word_filter_rejected_422", testV29812WordFilter)
		t.Run("word_filter_dependency_error_503", testV29812WordFilterError)
		t.Run("too_many_requests_429", testV29812RateLimit)
		t.Run("rate_limit_uses_remote_ip", testV29812RateLimitUsesRemoteIP)
		t.Run("rate_limit_fail_closed_429", testV29812RateLimitFailClosed)
		t.Run("comment_disabled_403", testV29812Disabled)
	})
}

// --- V29743 GET /api/comments ---------------------------------------------

func testV29743ListThread(t *testing.T) {
	cfg := Config{Enabled: true, PageSize: 10}
	api, repo := newApi(cfg, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	// Seed an approved top-level comment and an approved reply.
	top, err := api.svc.Create(context.Background(), svccomment.CreateRequest{Mid: 1, Rid: 1001, UserID: 1, Name: "A", Content: "hello", Audit: false})
	if err != nil {
		t.Fatalf("seed top: %v", err)
	}
	if _, err := api.svc.Create(context.Background(), svccomment.CreateRequest{Mid: 1, Rid: 1001, UserID: 2, Name: "B", PID: top.ID, Content: "hi", Audit: false}); err != nil {
		t.Fatalf("seed reply: %v", err)
	}
	_ = repo

	w, env := doEnvelope(t, r, http.MethodGet, "/api/comments?mid=1&rid=1001", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	var data listData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Pagination.Total != 1 || data.Pagination.Page != 1 || data.Pagination.PerPage != 10 || data.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v, want total=1 page=1 per_page=10 total_pages=1", data.Pagination)
	}
	if len(data.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(data.Items))
	}
	topItem := data.Items[0]
	if topItem.ID != top.ID || topItem.Content != "hello" || topItem.UserName != "A" {
		t.Fatalf("top item = %+v, want id=%d content=hello user_name=A", topItem, top.ID)
	}
	if len(topItem.Replies) != 1 || topItem.Replies[0].ID == 0 || topItem.Replies[0].PID != top.ID || topItem.Replies[0].UserName != "B" {
		t.Fatalf("replies = %+v, want one reply pid=%d user_name=B", topItem.Replies, top.ID)
	}
	// The reply item must not carry a nested replies field.
	if topItem.Replies[0].Replies != nil {
		t.Fatalf("reply leaked nested replies: %+v", topItem.Replies[0].Replies)
	}
}

// testV29743EmptyRepliesFields locks in the P1 fix: a top-level comment with no
// replies must still emit both `replies` (as []) and `reply_count` (0), matching
// v11 formatTopLevel which always outputs the two fields.
func testV29743EmptyRepliesFields(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	top, err := api.svc.Create(context.Background(), svccomment.CreateRequest{Mid: 1, Rid: 1001, UserID: 1, Name: "A", Content: "solo", Audit: false})
	if err != nil {
		t.Fatalf("seed top: %v", err)
	}

	w, env := doEnvelope(t, r, http.MethodGet, "/api/comments?mid=1&rid=1001", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(env.Data, &raw); err != nil {
		t.Fatalf("decode data map %q: %v", env.Data, err)
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw["items"], &items); err != nil {
		t.Fatalf("decode items %q: %v", raw["items"], err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}

	if _, ok := items[0]["replies"]; !ok {
		t.Fatalf("top-level item missing replies field: %s", items[0])
	}
	var replies []json.RawMessage
	if err := json.Unmarshal(items[0]["replies"], &replies); err != nil {
		t.Fatalf("replies not a JSON array: %s", items[0]["replies"])
	}
	if len(replies) != 0 {
		t.Fatalf("replies = %d elements, want 0", len(replies))
	}

	if _, ok := items[0]["reply_count"]; !ok {
		t.Fatalf("top-level item missing reply_count field: %s", items[0])
	}
	var rc int32
	if err := json.Unmarshal(items[0]["reply_count"], &rc); err != nil || rc != 0 {
		t.Fatalf("reply_count = %s (err=%v), want 0", items[0]["reply_count"], err)
	}

	var data listData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode listData: %v", err)
	}
	if data.Items[0].ID != top.ID {
		t.Fatalf("item id = %d, want %d", data.Items[0].ID, top.ID)
	}
}

func testV29743UnknownMid(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/comments?mid=4&rid=1001", nil, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV29743MissingRid(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/comments?mid=1", nil, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV29743ExtraQueryKey(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/comments?mid=1&rid=1001&foo=bar", nil, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV29743Disabled(t *testing.T) {
	api, _ := newApi(Config{Enabled: false, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/comments?mid=1&rid=1001", nil, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "comment_disabled" {
		t.Fatalf("error = %q, want comment_disabled", env.Error)
	}
}

func testV29743Pagination(t *testing.T) {
	cfg := Config{Enabled: true, PageSize: 2}
	api, _ := newApi(cfg, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	// Seed three approved top-level comments.
	for _, content := range []string{"a", "b", "c"} {
		if _, err := api.svc.Create(context.Background(), svccomment.CreateRequest{Mid: 1, Rid: 1, Content: content, Audit: false}); err != nil {
			t.Fatalf("seed %s: %v", content, err)
		}
	}

	w, env := doEnvelope(t, r, http.MethodGet, "/api/comments?mid=1&rid=1&page=1&per_page=2", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var data listData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Pagination.Total != 3 || data.Pagination.TotalPages != 2 || len(data.Items) != 2 {
		t.Fatalf("pagination = %+v items=%d, want total=3 total_pages=2 items=2", data.Pagination, len(data.Items))
	}

	// Page 2 holds the last item; page 3 is empty.
	w2, env2 := doEnvelope(t, r, http.MethodGet, "/api/comments?mid=1&rid=1&page=3&per_page=2", nil, nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("page3 status = %d, want 200", w2.Code)
	}
	var data2 listData
	if err := json.Unmarshal(env2.Data, &data2); err != nil {
		t.Fatalf("decode data %q: %v", env2.Data, err)
	}
	if len(data2.Items) != 0 || data2.Pagination.Total != 3 {
		t.Fatalf("page3 = items=%d total=%d, want items=0 total=3", len(data2.Items), data2.Pagination.Total)
	}
}

// --- V29812 POST /api/comments --------------------------------------------

func postBody(mid int8, rid int32, content string, extra map[string]any) []byte {
	m := map[string]any{"mid": mid, "rid": rid, "content": content}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return b
}

func testV29812CreateApproved(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10}, fixedUser{&User{ID: 7, Name: "member7"}}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", map[string]string{"Authorization": "Bearer tok"}, postBody(1, 1001, "hello", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var data createData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Status != 1 {
		t.Fatalf("status = %d, want 1 (audit=false)", data.Status)
	}
	if data.UserID != 7 || data.UserName != "member7" || data.Content != "hello" {
		t.Fatalf("create data = %+v, want user_id=7 user_name=member7 content=hello", data)
	}
	if data.ID == 0 {
		t.Fatal("create returned id=0")
	}
}

func testV29812CreatePending(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: true, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var data createData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Status != 0 {
		t.Fatalf("status = %d, want 0 (audit=true)", data.Status)
	}
}

func testV29812GuestNameDefault(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	// No name submitted -> default 游客.
	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var data createData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.UserName != GuestDefaultName {
		t.Fatalf("user_name = %q, want %q", data.UserName, GuestDefaultName)
	}

	// Submitted name is used verbatim (trimmed).
	w2, env2 := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hi", map[string]any{"name": "  路人甲  "}))
	if w2.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w2.Code, w2.Body.String())
	}
	var data2 createData
	if err := json.Unmarshal(env2.Data, &data2); err != nil {
		t.Fatalf("decode data %q: %v", env2.Data, err)
	}
	if data2.UserName != "路人甲" {
		t.Fatalf("user_name = %q, want 路人甲", data2.UserName)
	}
}

// testV29812EmptySubmittedNamePreserved locks in the P1 fix: a submitted empty
// or whitespace-only guest name is trimmed and stored verbatim (""), never
// rewritten to the 游客 default. PHP only defaults when the `name` key is absent
// (array_key_exists('name', $data)); an explicitly submitted empty string keeps
// its trimmed value.
func testV29812EmptySubmittedNamePreserved(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	for _, name := range []string{"", "   ", "\t\n\r"} {
		w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", map[string]any{"name": name}))
		if w.Code != http.StatusOK {
			t.Fatalf("name=%q: status = %d, want 200 (body %q)", name, w.Code, w.Body.String())
		}
		var data createData
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("name=%q: decode %q: %v", name, env.Data, err)
		}
		if data.UserName != "" {
			t.Fatalf("name=%q: user_name = %q, want empty (submitted empty name must not be rewritten to 游客)", name, data.UserName)
		}
	}
}

func testV29812LoginGate(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Login: true, Audit: false, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "unauthenticated" {
		t.Fatalf("error = %q, want unauthenticated", env.Error)
	}
}

func testV29812MemberOk(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Login: true, Audit: false, PageSize: 10}, fixedUser{&User{ID: 3, Name: "m3"}}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", map[string]string{"Authorization": "Bearer tok"}, postBody(1, 1001, "hello", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var data createData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.UserID != 3 {
		t.Fatalf("user_id = %d, want 3", data.UserID)
	}
}

func testV29812ParentPending(t *testing.T) {
	cfg := Config{Enabled: true, Audit: true, PageSize: 10}
	api, _ := newApi(cfg, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	// A submits a top-level comment under audit=true -> status=0 (pending).
	wA, envA := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", nil))
	if wA.Code != http.StatusOK {
		t.Fatalf("A status = %d, want 200 (body %q)", wA.Code, wA.Body.String())
	}
	var a createData
	if err := json.Unmarshal(envA.Data, &a); err != nil {
		t.Fatalf("decode A %q: %v", envA.Data, err)
	}
	if a.Status != 0 {
		t.Fatalf("A status = %d, want 0 (pending)", a.Status)
	}

	// B replies to A's still-pending comment -> parent invalid.
	wB, envB := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hi", map[string]any{"pid": a.ID}))
	if wB.Code != http.StatusUnprocessableEntity {
		t.Fatalf("B status = %d, want 422 (body %q)", wB.Code, wB.Body.String())
	}
	if envB.Error != "comment_parent_invalid" {
		t.Fatalf("B error = %q, want comment_parent_invalid", envB.Error)
	}
}

func testV29812UnknownMid(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(4, 1001, "hello", nil))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV29812EmptyContent(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	// Body without a content key.
	b, _ := json.Marshal(map[string]any{"mid": 1, "rid": 1001})
	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, b)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing content: status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("missing content: error = %q, want validation_failed", env.Error)
	}

	// Explicit null content is also rejected (content require).
	b2, _ := json.Marshal(map[string]any{"mid": 1, "rid": 1001, "content": nil})
	w2, env2 := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, b2)
	if w2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("null content: status = %d, want 422 (body %q)", w2.Code, w2.Body.String())
	}
	if env2.Error != "validation_failed" {
		t.Fatalf("null content: error = %q, want validation_failed", env2.Error)
	}
}

func testV29812NameTooLong(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	long := strings.Repeat("名", 61)
	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", map[string]any{"name": long}))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV29812ExtraKey(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", map[string]any{"foo": "bar"}))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV29812WordFilter(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10}, fixedUser{nil}, denyFilter{banned: "违禁"}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "这是违禁内容", nil))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "word_filter_rejected" {
		t.Fatalf("error = %q, want word_filter_rejected", env.Error)
	}
}

func testV29812RateLimit(t *testing.T) {
	lim := &onceLimiter{}
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10, Timespan: 30}, fixedUser{nil}, passFilter{}, lim)
	r := newRouter(api)

	// First request succeeds.
	w1, _ := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "first", nil))
	if w1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %q)", w1.Code, w1.Body.String())
	}

	// Second request from the same identity is rate-limited.
	w2, env2 := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "second", nil))
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429 (body %q)", w2.Code, w2.Body.String())
	}
	if env2.Error != "too_many_requests" {
		t.Fatalf("error = %q, want too_many_requests", env2.Error)
	}
	if got := w2.Header().Get("Retry-After"); got != "30" {
		t.Fatalf("Retry-After = %q, want 30", got)
	}
}

// testV29812RateLimitUsesRemoteIP locks in the P1 fix: the per-IP comment-post
// cooldown bucket must be keyed by the connection-level RemoteIP, never a
// caller-supplied X-Forwarded-For / X-Real-IP (which would let an anonymous
// caller rotate the header and bypass the cooldown).
func testV29812RateLimitUsesRemoteIP(t *testing.T) {
	lim := &recordingLimiter{}
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10, Timespan: 30}, fixedUser{nil}, passFilter{}, lim)
	r := newRouter(api)

	// httptest.NewRequest sets RemoteAddr to 192.0.2.1:1234; a forged
	// X-Forwarded-For must not be used as the cooldown identity.
	w := do(t, r, http.MethodPost, "/api/comments", map[string]string{"X-Forwarded-For": "203.0.113.10"}, postBody(1, 1001, "hello", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}

	lim.mu.Lock()
	identities := append([]string(nil), lim.identities...)
	lim.mu.Unlock()
	if len(identities) != 1 {
		t.Fatalf("Assert called %d times, want 1", len(identities))
	}
	want := "ip:192.0.2.1"
	if identities[0] != want {
		t.Fatalf("limiter identity = %q, want %q (must be connection RemoteIP, not X-Forwarded-For)", identities[0], want)
	}
}

// alwaysLimitError is a rate limiter that always fails (Valkey unavailable),
// locking in the fail-closed 429 mapping (never a 500).
type alwaysLimitError struct{}

func (alwaysLimitError) Assert(string, string, int, int) error {
	return &limitError{retryAfter: 30}
}

func testV29812WordFilterError(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10}, fixedUser{nil}, errFilter{errors.New("filter down")}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "dependency_unavailable" {
		t.Fatalf("error = %q, want dependency_unavailable", env.Error)
	}
}

func testV29812RateLimitFailClosed(t *testing.T) {
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10, Timespan: 30}, fixedUser{nil}, passFilter{}, alwaysLimitError{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", nil))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "too_many_requests" {
		t.Fatalf("error = %q, want too_many_requests (fail-closed, never 500)", env.Error)
	}
	if got := w.Header().Get("Retry-After"); got != "30" {
		t.Fatalf("Retry-After = %q, want 30", got)
	}
}

// headerSnapshotWriter snapshots the headers at the moment WriteHeader flushes
// them, so a header set after the body write (a real no-op on the wire) is
// caught.
type headerSnapshotWriter struct {
	http.ResponseWriter
	snapshot http.Header
}

func (w *headerSnapshotWriter) WriteHeader(status int) {
	w.snapshot = w.ResponseWriter.Header().Clone()
	w.ResponseWriter.WriteHeader(status)
}

// TestV29812RetryAfterHeaderWrittenBeforeBody locks in the fix that Retry-After
// must be set before writeError flushes the response (otherwise it is silently
// dropped on a real connection).
func TestV29812RetryAfterHeaderWrittenBeforeBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	api, _ := newApi(Config{Enabled: true, Audit: false, PageSize: 10, Timespan: 30}, fixedUser{nil}, passFilter{}, alwaysLimitError{})
	r := newRouter(api)

	req := httptest.NewRequest(http.MethodPost, "/api/comments", bytes.NewReader(postBody(1, 1001, "hello", nil)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	snap := &headerSnapshotWriter{ResponseWriter: rec}
	r.ServeHTTP(snap, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if snap.snapshot == nil {
		t.Fatal("WriteHeader never called")
	}
	if got := snap.snapshot.Get("Retry-After"); got != "30" {
		t.Fatalf("Retry-After at flush time = %q, want 30", got)
	}
}

func testV29812Disabled(t *testing.T) {
	api, _ := newApi(Config{Enabled: false, Audit: false, PageSize: 10}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodPost, "/api/comments", nil, postBody(1, 1001, "hello", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "comment_disabled" {
		t.Fatalf("error = %q, want comment_disabled", env.Error)
	}
}

// --- unit-level helpers ----------------------------------------------------

func TestValidGuestName(t *testing.T) {
	if !validGuestName("路人甲") || !validGuestName("a b") {
		t.Fatal("ordinary names must be valid")
	}
	// Empty is shape-valid here (no disallowed chars); the adapter never calls
	// validGuestName with an empty name (it defaults to 游客 first).
	if !validGuestName("") {
		t.Fatal("empty name has no disallowed chars, must be valid")
	}
	if validGuestName("bad\nname") || validGuestName("bad\x00name") {
		t.Fatal("control chars must be disallowed")
	}
	if validGuestName("bad\u2028name") {
		t.Fatal("U+2028 must be disallowed")
	}
	if validGuestName("bad\u200Bname") {
		t.Fatal("zero-width space (Cf) must be disallowed")
	}
	if !validGuestName("a\u200Cb") { // ZWNJ explicitly allowed
		t.Fatal("ZWNJ must be allowed")
	}
}

func TestRateLimitBucket(t *testing.T) {
	if rateLimitBucket("192.0.2.1") != "192.0.2.1" {
		t.Fatal("IPv4 must not be aggregated")
	}
	if rateLimitBucket("::ffff:192.0.2.1") != "192.0.2.1" {
		t.Fatalf("IPv4-mapped must unmap, got %q", rateLimitBucket("::ffff:192.0.2.1"))
	}
	if rateLimitBucket("2001:db8::1") != "20010db800000000::/64" {
		t.Fatalf("IPv6 /64 aggregation wrong, got %q", rateLimitBucket("2001:db8::1"))
	}
	if rateLimitBucket("not-an-ip") != "not-an-ip" {
		t.Fatal("invalid input must be returned as-is")
	}
}

func TestConfigProviderError503(t *testing.T) {
	repo := newMemTestRepo(time.Now())
	api := NewApi(svccomment.New(repo), errConfig{errors.New("db down")}, fixedUser{nil}, passFilter{}, neverLimiter{})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/comments?mid=1&rid=1", nil, nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "dependency_unavailable" {
		t.Fatalf("error = %q, want dependency_unavailable", env.Error)
	}
}
