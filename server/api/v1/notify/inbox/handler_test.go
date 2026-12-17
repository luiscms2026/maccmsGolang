package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	inboxsvc "github.com/flipped-aurora/gin-vue-admin/server/service/notify/inbox"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// at returns a deterministic v11 datetime string offset from a fixed base.
func at(sec int) string {
	return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC).Add(time.Duration(sec) * time.Second).Format(readstate.TimeLayout)
}

func broadcast(id int64, sec int) inboxsvc.SeedRow {
	return inboxsvc.SeedRow{ID: id, UserID: 0, Type: "announce", Title: "b", IsRead: false, CreatedAt: at(sec)}
}

// wholeSiteRead is a broadcast the admin set as whole-site read (notify.is_read=1).
func wholeSiteRead(id int64, sec int) inboxsvc.SeedRow {
	return inboxsvc.SeedRow{ID: id, UserID: 0, Type: "announce", Title: "b", IsRead: true, CreatedAt: at(sec)}
}

func targeted(id, userID int64, sec int) inboxsvc.SeedRow {
	return inboxsvc.SeedRow{ID: id, UserID: userID, Type: "system", Title: "t", IsRead: false, CreatedAt: at(sec)}
}

// markBroadcastRead records a notify_read row directly on the store.
func markBroadcastRead(t *testing.T, store *inboxsvc.MemoryStore, userID, id int64) {
	t.Helper()
	if err := store.UpsertRead(context.Background(), userID, id, at(0)); err != nil {
		t.Fatalf("UpsertRead: %v", err)
	}
}

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// stubConfig is a ConfigSource double returning a fixed config (or an error).
type stubConfig struct {
	cfg Config
	err error
}

func (s stubConfig) Notify(context.Context) (Config, error) { return s.cfg, s.err }

// limiterCall records one Assert invocation's arguments.
type limiterCall struct {
	domain   string
	identity string
	max      int
	window   int
}

// recordingLimiter records every Assert call and returns a fixed error when
// configured (nil = always allow).
type recordingLimiter struct {
	calls []limiterCall
	err   error
}

func (l *recordingLimiter) Assert(_ context.Context, domain, identity string, max, window int) error {
	l.calls = append(l.calls, limiterCall{domain: domain, identity: identity, max: max, window: window})
	return l.err
}

// defaultConfig is the v11-default config.notify used by most tests.
var defaultConfig = Config{Enabled: true, PageSize: 20, MarkReadRateMax: 30, MarkReadRateWindow: 60}

func newAPI(t *testing.T, userID int64, seed ...inboxsvc.SeedRow) (*Api, *inboxsvc.MemoryStore, *recordingLimiter) {
	t.Helper()
	store := inboxsvc.NewMemoryStore(seed...)
	lim := &recordingLimiter{}
	api := NewApi(stubConfig{cfg: defaultConfig}, lim, store, stubResolver{userID: userID, ok: true})
	return api, store, lim
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// envelope is the frontend v11-native body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

// doJSON drives the real handler through a gin engine.
func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	rd := strings.NewReader(body)
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

// TestD12 is the D12 domain acceptance entry owned by this package: the
// frontend member notification HTTP endpoints. It runs the acceptance V34000,
// V34077, V34116 and V34172 from reference/raw/trace.tsv.
func TestD12(t *testing.T) {
	t.Run("V34000", testV34000List)
	t.Run("V34077", testV34077UnreadCount)
	t.Run("V34116", testV34116MarkRead)
	t.Run("V34172", testV34172ReadAll)
	t.Run("auth", testAuth)
	t.Run("fault_injection", testFaultInjection)
}

// --- V34000 GET /api/notifications ---

func testV34000List(t *testing.T) {
	t.Run("merged_timeline_paginated", testListMergedPaginated)
	t.Run("default_pagination", testListDefaultPagination)
	t.Run("unknown_key_422", testListUnknownKey)
	t.Run("invalid_page_422", testListInvalidPage)
	t.Run("invalid_per_page_422", testListInvalidPerPage)
	t.Run("invalid_unread_422", testListInvalidUnread)
	t.Run("unread_1_pushdown", testListUnreadPushdown)
	t.Run("type_filter", testListTypeFilter)
	t.Run("disabled_403", testListDisabled)
}

func testListMergedPaginated(t *testing.T) {
	api, _, _ := newAPI(t, 7,
		targeted(1, 7, 10),
		broadcast(2, 30),
		targeted(3, 7, 20),
		broadcast(4, 5),
	)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications?page=1&per_page=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
	if w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), env.TraceID)
	}

	var data struct {
		Items      []itemView `json:"items"`
		Pagination struct {
			Page       int   `json:"page"`
			PerPage    int   `json:"per_page"`
			Total      int64 `json:"total"`
			TotalPages int64 `json:"total_pages"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Pagination.Total != 4 || data.Pagination.TotalPages != 2 {
		t.Fatalf("pagination = %+v, want total=4 total_pages=2", data.Pagination)
	}
	if len(data.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(data.Items))
	}
	// created_at DESC, id DESC: [2 (30), 3 (20), 1 (10), 4 (5)] → page 1 = [2, 3].
	if data.Items[0].ID != 2 || data.Items[1].ID != 3 {
		t.Fatalf("page ids = %d,%d, want 2,3", data.Items[0].ID, data.Items[1].ID)
	}
	if !data.Items[0].IsBroadcast || data.Items[1].IsBroadcast {
		t.Fatalf("is_broadcast = %v,%v, want true,false", data.Items[0].IsBroadcast, data.Items[1].IsBroadcast)
	}
}

func testListDefaultPagination(t *testing.T) {
	api, _, _ := newAPI(t, 7, broadcast(1, 1), broadcast(2, 2), broadcast(3, 3))
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Pagination struct {
			Page    int   `json:"page"`
			PerPage int   `json:"per_page"`
			Total   int64 `json:"total"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Page != 1 || data.Pagination.PerPage != 20 || data.Pagination.Total != 3 {
		t.Fatalf("pagination = %+v, want page=1 per_page=20 total=3", data.Pagination)
	}
}

func testListUnknownKey(t *testing.T) {
	api, _, _ := newAPI(t, 7, broadcast(1, 1))
	r := newRouter(api)

	for _, q := range []string{"?foo=1", "?page=1&foo=1", "?keyword=x"} {
		w, env := doJSON(t, r, http.MethodGet, "/api/notifications"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("%q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

func testListInvalidPage(t *testing.T) {
	api, _, _ := newAPI(t, 7, broadcast(1, 1))
	r := newRouter(api)

	for _, q := range []string{"?page=0", "?page=-1", "?page=abc", "?page=1.5"} {
		w, env := doJSON(t, r, http.MethodGet, "/api/notifications"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("%q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

func testListInvalidPerPage(t *testing.T) {
	api, _, _ := newAPI(t, 7, broadcast(1, 1))
	r := newRouter(api)

	for _, q := range []string{"?per_page=0", "?per_page=101", "?per_page=abc", "?per_page=-5"} {
		w, env := doJSON(t, r, http.MethodGet, "/api/notifications"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("%q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

func testListInvalidUnread(t *testing.T) {
	api, _, _ := newAPI(t, 7, broadcast(1, 1))
	r := newRouter(api)

	for _, q := range []string{"?unread=2", "?unread=abc", "?unread=-1"} {
		w, env := doJSON(t, r, http.MethodGet, "/api/notifications"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("%q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

// testListUnreadPushdown reproduces the v11 独立审核 10A 返工 P1-1 regression
// at the HTTP boundary: 15 broadcasts, the recent 10 read and the earliest 5
// unread. ?unread=1&per_page=10 must return the 5 unread broadcasts, not an
// empty page.
func testListUnreadPushdown(t *testing.T) {
	rows := make([]inboxsvc.SeedRow, 0, 15)
	for i := int64(1); i <= 15; i++ {
		rows = append(rows, broadcast(i, int(i)))
	}
	api, store, _ := newAPI(t, 7, rows...)
	for i := int64(6); i <= 15; i++ {
		markBroadcastRead(t, store, 7, i)
	}
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications?unread=1&per_page=10", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items      []itemView `json:"items"`
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Total != 5 {
		t.Fatalf("total = %d, want 5", data.Pagination.Total)
	}
	if len(data.Items) != 5 {
		t.Fatalf("items = %d, want 5 (earliest unread broadcasts, not empty)", len(data.Items))
	}
	want := []int64{5, 4, 3, 2, 1}
	for i, it := range data.Items {
		if it.ID != want[i] {
			t.Fatalf("items[%d].id = %d, want %d", i, it.ID, want[i])
		}
	}
}

func testListTypeFilter(t *testing.T) {
	api, _, _ := newAPI(t, 7,
		inboxsvc.SeedRow{ID: 1, UserID: 7, Type: "system", IsRead: false, CreatedAt: at(1)},
		inboxsvc.SeedRow{ID: 2, UserID: 7, Type: "comment.reply", IsRead: false, CreatedAt: at(2)},
		broadcast(3, 3),
	)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications?type=system", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items      []itemView `json:"items"`
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].ID != 1 {
		t.Fatalf("type=system -> total %d items %+v, want 1/[id=1]", data.Pagination.Total, data.Items)
	}
}

func testListDisabled(t *testing.T) {
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	api := NewApi(stubConfig{cfg: Config{Enabled: false}}, &recordingLimiter{}, store, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "notify_disabled" {
		t.Fatalf("envelope = %#v, want error/notify_disabled", env)
	}
}

// --- V34077 GET /api/notifications/unread-count ---

func testV34077UnreadCount(t *testing.T) {
	t.Run("success", testUnreadCountSuccess)
	t.Run("disabled_403", testUnreadCountDisabled)
}

func testUnreadCountSuccess(t *testing.T) {
	api, store, _ := newAPI(t, 7,
		targeted(1, 7, 1), // unread targeted
		targeted(2, 7, 2), // will be read
		broadcast(3, 3),   // unread broadcast
		broadcast(4, 4),   // will be read by member 7
		wholeSiteRead(5, 5),
	)
	if err := store.MarkTargetedRead(context.Background(), 7, 2); err != nil {
		t.Fatalf("MarkTargetedRead: %v", err)
	}
	markBroadcastRead(t, store, 7, 4)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications/unread-count", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Unread int `json:"unread"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	// unread = targeted id=1 (1) + broadcast id=3 (1) = 2.
	if data.Unread != 2 {
		t.Fatalf("unread = %d, want 2", data.Unread)
	}
}

func testUnreadCountDisabled(t *testing.T) {
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	api := NewApi(stubConfig{cfg: Config{Enabled: false}}, &recordingLimiter{}, store, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications/unread-count", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "notify_disabled" {
		t.Fatalf("envelope = %#v, want error/notify_disabled", env)
	}
}

// --- V34116 POST /api/notifications/{id}/read ---

func testV34116MarkRead(t *testing.T) {
	t.Run("mark_targeted_204", testMarkReadTargeted)
	t.Run("mark_broadcast_idempotent_replay", testMarkReadBroadcastIdempotent)
	t.Run("nonexistent_404", testMarkReadNonexistent)
	t.Run("other_users_targeted_404", testMarkReadOtherUser)
	t.Run("disabled_403", testMarkReadDisabled)
	t.Run("rate_limit_429", testMarkReadRateLimited)
}

func testMarkReadTargeted(t *testing.T) {
	api, store, _ := newAPI(t, 7, targeted(1, 7, 1))
	r := newRouter(api)

	w, _ := doJSON(t, r, http.MethodPost, "/api/notifications/1/read", "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Fatalf("204 body should be empty, got %q", w.Body.String())
	}
	ns, _ := store.Snapshot()
	if len(ns) != 1 || !ns[0].IsRead {
		t.Fatalf("targeted row after mark = %+v, want is_read=true", ns)
	}
}

func testMarkReadBroadcastIdempotent(t *testing.T) {
	api, store, _ := newAPI(t, 7, broadcast(100, 1))
	r := newRouter(api)

	for i := 0; i < 2; i++ {
		w, _ := doJSON(t, r, http.MethodPost, "/api/notifications/100/read", "")
		if w.Code != http.StatusNoContent {
			t.Fatalf("mark #%d status = %d, want 204 (body %s)", i+1, w.Code, w.Body.String())
		}
	}
	_, reads := store.Snapshot()
	if len(reads) != 1 {
		t.Fatalf("notify_read rows after replay = %d, want 1 (idempotent)", len(reads))
	}
	if reads[0].UserID != 7 || reads[0].NotifyID != 100 {
		t.Fatalf("notify_read = %+v, want (7,100)", reads[0])
	}
}

func testMarkReadNonexistent(t *testing.T) {
	api, _, _ := newAPI(t, 7, broadcast(1, 1))
	r := newRouter(api)

	for _, id := range []string{"999", "0", "-1", "abc"} {
		w, env := doJSON(t, r, http.MethodPost, "/api/notifications/"+id+"/read", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("id=%s status = %d, want 404 (body %s)", id, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "not_found" {
			t.Fatalf("id=%s envelope = %#v, want error/not_found", id, env)
		}
	}
}

func testMarkReadOtherUser(t *testing.T) {
	// A targeted notification owned by member 9 is neither member 7's own row
	// nor a broadcast → 404 not_found.
	api, store, _ := newAPI(t, 7, targeted(1, 9, 1))
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/notifications/1/read", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "not_found" {
		t.Fatalf("envelope = %#v, want error/not_found", env)
	}
	ns, _ := store.Snapshot()
	if len(ns) != 1 || ns[0].IsRead {
		t.Fatalf("other user's row must stay unread, got %+v", ns)
	}
}

func testMarkReadDisabled(t *testing.T) {
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	lim := &recordingLimiter{}
	api := NewApi(stubConfig{cfg: Config{Enabled: false}}, lim, store, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/notifications/1/read", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "notify_disabled" {
		t.Fatalf("envelope = %#v, want error/notify_disabled", env)
	}
	if len(lim.calls) != 0 {
		t.Fatalf("rate limiter must not run after the disabled gate, calls = %d", len(lim.calls))
	}
}

func testMarkReadRateLimited(t *testing.T) {
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	lim := &recordingLimiter{err: errors.New("over limit")}
	api := NewApi(stubConfig{cfg: defaultConfig}, lim, store, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/notifications/1/read", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "too_many_requests" {
		t.Fatalf("envelope = %#v, want error/too_many_requests", env)
	}
	if len(lim.calls) != 1 {
		t.Fatalf("limiter calls = %d, want 1", len(lim.calls))
	}
	c := lim.calls[0]
	if c.domain != "notify_mark_read" || c.identity != "user:7" || c.max != 30 || c.window != 60 {
		t.Fatalf("limiter call = %+v, want domain=notify_mark_read identity=user:7 max=30 window=60", c)
	}
	// The rate limit runs before the write: the broadcast must stay unread.
	_, reads := store.Snapshot()
	if len(reads) != 0 {
		t.Fatalf("rate-limited request must not write notify_read, got %d rows", len(reads))
	}
}

// --- V34172 POST /api/notifications/read-all ---

func testV34172ReadAll(t *testing.T) {
	t.Run("success_204", testReadAllSuccess)
	t.Run("disabled_403", testReadAllDisabled)
	t.Run("rate_limit_429", testReadAllRateLimited)
}

func testReadAllSuccess(t *testing.T) {
	api, store, _ := newAPI(t, 7,
		targeted(1, 7, 1),
		targeted(2, 7, 2),
		broadcast(3, 3),
		broadcast(4, 4),
	)
	markBroadcastRead(t, store, 7, 4) // already-read broadcast keeps its first read_at
	r := newRouter(api)

	w, _ := doJSON(t, r, http.MethodPost, "/api/notifications/read-all", "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body.String())
	}
	ns, reads := store.Snapshot()
	for _, n := range ns {
		if n.UserID == 7 && !n.IsRead {
			t.Fatalf("targeted row %d still unread after read-all", n.ID)
		}
	}
	// Broadcast 3 gains a notify_read row; broadcast 4 keeps its single row.
	if len(reads) != 2 {
		t.Fatalf("notify_read rows = %d, want 2 (broadcast 3 added, broadcast 4 kept)", len(reads))
	}
}

func testReadAllDisabled(t *testing.T) {
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	lim := &recordingLimiter{}
	api := NewApi(stubConfig{cfg: Config{Enabled: false}}, lim, store, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/notifications/read-all", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "notify_disabled" {
		t.Fatalf("envelope = %#v, want error/notify_disabled", env)
	}
	if len(lim.calls) != 0 {
		t.Fatalf("rate limiter must not run after the disabled gate, calls = %d", len(lim.calls))
	}
}

func testReadAllRateLimited(t *testing.T) {
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	lim := &recordingLimiter{err: errors.New("over limit")}
	api := NewApi(stubConfig{cfg: defaultConfig}, lim, store, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/notifications/read-all", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "too_many_requests" {
		t.Fatalf("envelope = %#v, want error/too_many_requests", env)
	}
	if len(lim.calls) != 1 || lim.calls[0].domain != "notify_read_all" {
		t.Fatalf("limiter call = %+v, want domain=notify_read_all", lim.calls)
	}
	_, reads := store.Snapshot()
	if len(reads) != 0 {
		t.Fatalf("rate-limited request must not write notify_read, got %d rows", len(reads))
	}
}

// --- auth ---

func testAuth(t *testing.T) {
	t.Run("guest_401", testGuestUnauthorized)
	t.Run("resolver_false_401", testResolverFalseUnauthorized)
}

func testGuestUnauthorized(t *testing.T) {
	api := NewApi(stubConfig{cfg: defaultConfig}, &recordingLimiter{}, inboxsvc.NewMemoryStore(), nil)
	r := newRouter(api)

	paths := []struct{ method, path string }{
		{http.MethodGet, "/api/notifications"},
		{http.MethodGet, "/api/notifications/unread-count"},
		{http.MethodPost, "/api/notifications/1/read"},
		{http.MethodPost, "/api/notifications/read-all"},
	}
	for _, p := range paths {
		w, env := doJSON(t, r, p.method, p.path, "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s status = %d, want 401 (body %s)", p.method, p.path, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "unauthenticated" {
			t.Fatalf("%s %s envelope = %#v, want error/unauthenticated", p.method, p.path, env)
		}
	}
}

func testResolverFalseUnauthorized(t *testing.T) {
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	api := NewApi(stubConfig{cfg: defaultConfig}, &recordingLimiter{}, store, stubResolver{userID: 7, ok: false})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
}

// --- fault injection ---

// failingListStore fails the timeline count.
type failingListStore struct {
	*inboxsvc.MemoryStore
	err error
}

func (f *failingListStore) TargetedCount(context.Context, int64, bool, []string) (int, error) {
	return 0, f.err
}

// failingMarkStore fails the ownership lookup.
type failingMarkStore struct {
	*inboxsvc.MemoryStore
	err error
}

func (f *failingMarkStore) FindAccessible(context.Context, int64, int64) (*readstate.Notify, bool, error) {
	return nil, false, f.err
}

// failingUnreadStore fails the unread count.
type failingUnreadStore struct {
	*inboxsvc.MemoryStore
	err error
}

func (f *failingUnreadStore) CountTargetedUnread(context.Context, int64) (int, error) {
	return 0, f.err
}

func testFaultInjection(t *testing.T) {
	t.Run("list_store_failure_500", testListStoreFailure)
	t.Run("mark_store_failure_500", testMarkStoreFailure)
	t.Run("unread_store_failure_500", testUnreadStoreFailure)
	t.Run("config_failure_500", testConfigFailure)
}

func testListStoreFailure(t *testing.T) {
	boom := errors.New("db down: secret detail")
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	api := NewApi(stubConfig{cfg: defaultConfig}, &recordingLimiter{}, &failingListStore{MemoryStore: store, err: boom}, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if strings.Contains(w.Body.String(), "secret detail") || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

func testMarkStoreFailure(t *testing.T) {
	boom := errors.New("db down: secret detail")
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	api := NewApi(stubConfig{cfg: defaultConfig}, &recordingLimiter{}, &failingMarkStore{MemoryStore: store, err: boom}, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/notifications/1/read", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if strings.Contains(w.Body.String(), "secret detail") || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

func testUnreadStoreFailure(t *testing.T) {
	boom := errors.New("db down: secret detail")
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	api := NewApi(stubConfig{cfg: defaultConfig}, &recordingLimiter{}, &failingUnreadStore{MemoryStore: store, err: boom}, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications/unread-count", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if strings.Contains(w.Body.String(), "secret detail") || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

func testConfigFailure(t *testing.T) {
	boom := errors.New("config read failed: secret detail")
	store := inboxsvc.NewMemoryStore(broadcast(1, 1))
	api := NewApi(stubConfig{cfg: Config{}, err: boom}, &recordingLimiter{}, store, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/notifications", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("config error detail leaked into response: %s", w.Body.String())
	}
}
