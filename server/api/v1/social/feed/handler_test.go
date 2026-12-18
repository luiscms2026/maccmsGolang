package feed

import (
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

	svcfeed "github.com/flipped-aurora/gin-vue-admin/server/service/social/feed"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// --- synthetic in-memory repository ---------------------------------------

// memRepo is an in-memory svcfeed.Repository double: it models the `dynamic`
// table plus the five source tables with plain maps, so the HTTP layer can
// exercise the real service (FeedService/DynamicService) without a database.
type memRepo struct {
	mu     sync.Mutex
	nextID int64
	rows   []svcfeed.Row

	favs     map[[3]int64]bool // key (user_id, mid, rid)
	comments map[int64]int8    // id → status (1 = visible)
	follows  map[[2]int64]bool // key (user_id, follow_uid), true = status 1
	danmaku  map[int64]int8
	chats    map[int64]int8
}

func newMemRepo() *memRepo {
	return &memRepo{
		favs:     map[[3]int64]bool{},
		comments: map[int64]int8{},
		follows:  map[[2]int64]bool{},
		danmaku:  map[int64]int8{},
		chats:    map[int64]int8{},
	}
}

func (m *memRepo) InsertDynamic(_ context.Context, r svcfeed.Row) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	r.ID = m.nextID
	m.rows = append(m.rows, r)
	return r.ID, nil
}

func (m *memRepo) ListTimeline(_ context.Context, userIDs []int64, cursor *int64, limit int) ([]svcfeed.Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	want := make(map[int64]bool, len(userIDs))
	for _, id := range userIDs {
		want[id] = true
	}

	var out []svcfeed.Row
	for _, r := range m.rows {
		if !want[r.UserID] {
			continue
		}
		if cursor != nil && r.ID >= *cursor {
			continue
		}
		out = append(out, r)
	}

	// id descending, matching the real store's ORDER BY id DESC.
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memRepo) FollowingIDs(_ context.Context, userID int64) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []int64
	for k, active := range m.follows {
		if k[0] == userID && active {
			ids = append(ids, k[1])
		}
	}
	return ids, nil
}

func (m *memRepo) FavActive(_ context.Context, userID, mid, rid int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.favs[[3]int64{userID, mid, rid}], nil
}

func (m *memRepo) CommentVisible(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.comments[id] == 1, nil
}

func (m *memRepo) FollowActive(_ context.Context, userID, followUID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.follows[[2]int64{userID, followUID}], nil
}

func (m *memRepo) DanmakuVisible(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.danmaku[id] == 1, nil
}

func (m *memRepo) ChatVisible(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.chats[id] == 1, nil
}

// setComment sets a comment's status (1 visible, 0 blocked) — used by the
// visibility re-check tests.
func (m *memRepo) setComment(id int64, status int8) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.comments[id] = status
}

// --- resolver doubles ------------------------------------------------------

// stubResolver returns a fixed member identity (or a guest).
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// mapResolver resolves the member id from the Bearer token, so one router can
// serve several distinct identities.
type mapResolver struct {
	ids map[string]int64
}

func (r mapResolver) ResolveUser(c *gin.Context) (int64, bool) {
	h := c.GetHeader("Authorization")
	tok, ok := strings.CutPrefix(h, "Bearer ")
	if !ok {
		return 0, false
	}
	id, found := r.ids[tok]
	return id, found
}

// --- harness ---------------------------------------------------------------

// envelope is the frontend v11-native body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

// pageData is the decoded `data` block of a feed page response.
type pageData struct {
	Items      []feedItemView `json:"items"`
	NextCursor *int64         `json:"next_cursor"`
}

// harness wires the real FeedService/DynamicService over a fresh memRepo plus
// the Api/engine with the given resolver.
type harness struct {
	repo   *memRepo
	svc    *svcfeed.FeedService
	dyn    *svcfeed.DynamicService
	api    *Api
	engine *gin.Engine
}

func newHarness(resolver UserResolver) *harness {
	repo := newMemRepo()
	dyn := svcfeed.NewDynamic(repo)
	svc := svcfeed.NewFeed(repo, dyn)
	api := NewApi(svc, resolver)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitFeedRouter(r.Group("/api"), api)
	return &harness{repo: repo, svc: svc, dyn: dyn, api: api, engine: r}
}

// do drives the real handler through the gin engine.
func (h *harness) do(t *testing.T, method, path string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.engine.ServeHTTP(w, req)
	var env envelope
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

func auth(uid int64) map[string]string {
	return map[string]string{"Authorization": "Bearer tok-" + jsonInt(uid)}
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func (h *harness) decodePage(t *testing.T, env envelope) pageData {
	t.Helper()
	var d pageData
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode page data %q: %v", env.Data, err)
	}
	return d
}

// assertError checks the response is the v11 failure envelope with the given
// status and machine code, and that the trace id is well-formed.
func assertError(t *testing.T, w *httptest.ResponseRecorder, env envelope, wantStatus int, wantCode string) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body %q)", w.Code, wantStatus, w.Body.String())
	}
	if env.Status != "error" || env.Error != wantCode {
		t.Fatalf("envelope = {status:%q error:%q}, want error %q (body %q)", env.Status, env.Error, wantCode, w.Body.String())
	}
	if !hexTraceID.MatchString(env.TraceID) || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id = %q / header %q, want 32 lowercase hex and match", env.TraceID, w.Header().Get("X-Trace-Id"))
	}
}

// collectFeed walks a timeline from the first page to the end using
// next_cursor, returning the concatenated item ids.
func (h *harness) collectFeed(t *testing.T, path string, limit int, header map[string]string) []int64 {
	t.Helper()
	var ids []int64
	var cursor *int64
	guards := 0
	for {
		guards++
		if guards > 1000 {
			t.Fatalf("pagination did not terminate")
		}
		p := path + "?limit=" + jsonInt(int64(limit))
		if cursor != nil {
			p += "&cursor=" + jsonInt(*cursor)
		}
		w, env := h.do(t, http.MethodGet, p, header)
		if w.Code != http.StatusOK {
			t.Fatalf("page %q status = %d (body %q)", p, w.Code, w.Body.String())
		}
		d := h.decodePage(t, env)
		for _, it := range d.Items {
			ids = append(ids, it.ID)
		}
		if d.NextCursor == nil {
			return ids
		}
		cursor = d.NextCursor
	}
}

// --- domain entry ----------------------------------------------------------

// TestD11 is the D11 domain acceptance entry owned by this package: the
// frontend dynamic-feed HTTP endpoints. It runs V32003 (GET /api/feed/me) and
// V32034 (GET /api/feed/following) from reference/raw/trace.tsv lines 507–508.
func TestD11(t *testing.T) {
	t.Run("V32003", func(t *testing.T) {
		t.Run("me_success_structure", testV32003MeSuccess)
		t.Run("cursor_pagination_no_dup_no_gap", testV32003CursorPagination)
		t.Run("blocked_source_hidden_on_old_cursor", testV32003BlockedSourceHidden)
		t.Run("guest_401", testV32003Guest)
		t.Run("nil_resolver_denies_401", testV32003NilResolver)
		t.Run("invalid_limit_422", testV32003InvalidLimit)
		t.Run("invalid_cursor_422", testV32003InvalidCursor)
		t.Run("unknown_query_key_422", testV32003UnknownKey)
	})
	t.Run("V32034", func(t *testing.T) {
		t.Run("following_success_structure", testV32034FollowingSuccess)
		t.Run("empty_follow_set", testV32034EmptyFollowSet)
		t.Run("unfollow_removes_history", testV32034UnfollowRemovesHistory)
		t.Run("guest_401", testV32034Guest)
		t.Run("invalid_limit_422", testV32034InvalidLimit)
	})
}

// --- V32003 GET /api/feed/me ----------------------------------------------

func testV32003MeSuccess(t *testing.T) {
	h := newHarness(stubResolver{1, true})

	// Two shares for user 1 (always visible).
	if _, err := h.dyn.Record(context.Background(), 1, svcfeed.TypeShare, 1, 10, 0, "first", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.dyn.Record(context.Background(), 1, svcfeed.TypeShare, 1, 11, 0, "second", nil); err != nil {
		t.Fatal(err)
	}

	w, env := h.do(t, http.MethodGet, "/api/feed/me", auth(1))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	if env.Status != "ok" || env.Error != "" {
		t.Fatalf("envelope = {status:%q error:%q}, want ok", env.Status, env.Error)
	}
	if !hexTraceID.MatchString(env.TraceID) || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id = %q / header %q", env.TraceID, w.Header().Get("X-Trace-Id"))
	}
	d := h.decodePage(t, env)
	if len(d.Items) != 2 {
		t.Fatalf("items = %+v, want 2", d.Items)
	}
	// Newest first: id 2 (second) then id 1 (first).
	if d.Items[0].ID != 2 || d.Items[0].Type != "share" || d.Items[0].Text != "second" {
		t.Fatalf("items[0] = %+v, want id=2 type=share text=second", d.Items[0])
	}
	if d.Items[1].ID != 1 || d.Items[1].Type != "share" {
		t.Fatalf("items[1] = %+v, want id=1 type=share", d.Items[1])
	}
	// Full 8-field shape (extra is never exposed).
	if d.Items[0].UserID != 1 || d.Items[0].RID != 11 || d.Items[0].MID != 1 {
		t.Fatalf("items[0] = %+v, want user_id=1 mid=1 rid=11", d.Items[0])
	}
	if d.NextCursor != nil {
		t.Fatalf("next_cursor = %v, want nil (only 2 rows, no next page)", *d.NextCursor)
	}
}

func testV32003CursorPagination(t *testing.T) {
	h := newHarness(stubResolver{1, true})

	// 10 shares (ids 1..10).
	for i := 0; i < 10; i++ {
		if _, err := h.dyn.Record(context.Background(), 1, svcfeed.TypeShare, 1, int64(i), 0, "s", nil); err != nil {
			t.Fatal(err)
		}
	}

	ids := h.collectFeed(t, "/api/feed/me", 4, auth(1))
	if len(ids) != 10 {
		t.Fatalf("collected %d ids, want 10", len(ids))
	}
	seen := map[int64]bool{}
	for i, id := range ids {
		if seen[id] {
			t.Fatalf("duplicate id %d across pages", id)
		}
		seen[id] = true
		if i > 0 && id >= ids[i-1] {
			t.Fatalf("ids[%d]=%d >= ids[%d]=%d (cursor must be strictly decreasing)", i, id, i-1, ids[i-1])
		}
	}
	if ids[0] != 10 || ids[len(ids)-1] != 1 {
		t.Fatalf("first=%d last=%d, want 10 and 1", ids[0], ids[len(ids)-1])
	}
}

func testV32003BlockedSourceHidden(t *testing.T) {
	h := newHarness(stubResolver{1, true})

	// A visible comment dynamic (id 1), then a share (id 2).
	commentID, err := h.dyn.Record(context.Background(), 1, svcfeed.TypeComment, 1, 100, 0, "c", map[string]any{"source_id": int64(9)})
	if err != nil {
		t.Fatal(err)
	}
	h.repo.setComment(9, 1)
	if _, err := h.dyn.Record(context.Background(), 1, svcfeed.TypeShare, 1, 0, 0, "s", nil); err != nil {
		t.Fatal(err)
	}

	// First page (cursor absent) must contain the comment.
	w, env := h.do(t, http.MethodGet, "/api/feed/me?limit=2", auth(1))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	d := h.decodePage(t, env)
	if len(d.Items) != 2 || d.Items[1].ID != commentID {
		t.Fatalf("first page items = %+v, want the comment (%d) as the older row", d.Items, commentID)
	}

	// Block the comment (status=0). The SAME cursor page (cursor absent) must
	// no longer return it — the read-time re-check applies to old cursor
	// positions, not just fresh reads.
	h.repo.setComment(9, 0)
	w, env = h.do(t, http.MethodGet, "/api/feed/me?limit=2", auth(1))
	if w.Code != http.StatusOK {
		t.Fatalf("refetch status = %d", w.Code)
	}
	d = h.decodePage(t, env)
	for _, it := range d.Items {
		if it.ID == commentID {
			t.Fatalf("blocked comment %d still returned on the old cursor page", commentID)
		}
	}

	// Un-block: the row reappears with no write.
	h.repo.setComment(9, 1)
	w, env = h.do(t, http.MethodGet, "/api/feed/me?limit=2", auth(1))
	if w.Code != http.StatusOK {
		t.Fatalf("refetch status = %d", w.Code)
	}
	d = h.decodePage(t, env)
	found := false
	for _, it := range d.Items {
		if it.ID == commentID {
			found = true
		}
	}
	if !found {
		t.Fatalf("un-blocked comment %d did not reappear", commentID)
	}
}

func testV32003Guest(t *testing.T) {
	h := newHarness(stubResolver{0, false})
	w, env := h.do(t, http.MethodGet, "/api/feed/me", nil)
	assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
}

func testV32003NilResolver(t *testing.T) {
	h := newHarness(nil)
	w, env := h.do(t, http.MethodGet, "/api/feed/me", auth(1))
	assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
}

func testV32003InvalidLimit(t *testing.T) {
	h := newHarness(stubResolver{1, true})
	for _, q := range []string{"limit=0", "limit=101", "limit=abc", "limit=-1", "limit=1.5"} {
		w, env := h.do(t, http.MethodGet, "/api/feed/me?"+q, auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	}
}

func testV32003InvalidCursor(t *testing.T) {
	h := newHarness(stubResolver{1, true})
	for _, q := range []string{"cursor=0", "cursor=-1", "cursor=abc", "cursor=1.5"} {
		w, env := h.do(t, http.MethodGet, "/api/feed/me?"+q, auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	}
}

func testV32003UnknownKey(t *testing.T) {
	h := newHarness(stubResolver{1, true})
	w, env := h.do(t, http.MethodGet, "/api/feed/me?foo=1", auth(1))
	assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
}

// --- V32034 GET /api/feed/following ----------------------------------------

func testV32034FollowingSuccess(t *testing.T) {
	h := newHarness(stubResolver{1, true})

	// User 1 follows 2 and 3.
	h.repo.follows[[2]int64{1, 2}] = true
	h.repo.follows[[2]int64{1, 3}] = true

	// 2, 3 and (unfollowed) 4 each post a share.
	if _, err := h.dyn.Record(context.Background(), 2, svcfeed.TypeShare, 1, 1, 0, "b", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.dyn.Record(context.Background(), 3, svcfeed.TypeShare, 1, 1, 0, "c", nil); err != nil {
		t.Fatal(err)
	}
	dID, err := h.dyn.Record(context.Background(), 4, svcfeed.TypeShare, 1, 1, 0, "d", nil)
	if err != nil {
		t.Fatal(err)
	}

	w, env := h.do(t, http.MethodGet, "/api/feed/following", auth(1))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	d := h.decodePage(t, env)
	if len(d.Items) != 2 {
		t.Fatalf("items = %+v, want 2 (followed 2 and 3 only)", d.Items)
	}
	for _, it := range d.Items {
		if it.ID == dID {
			t.Fatalf("unfollowed 4's dynamic %d leaked into the timeline", dID)
		}
	}
}

func testV32034EmptyFollowSet(t *testing.T) {
	h := newHarness(stubResolver{1, true})
	w, env := h.do(t, http.MethodGet, "/api/feed/following", auth(1))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	d := h.decodePage(t, env)
	if len(d.Items) != 0 || d.NextCursor != nil {
		t.Fatalf("page = %+v, want empty items and nil next_cursor", d)
	}
}

func testV32034UnfollowRemovesHistory(t *testing.T) {
	h := newHarness(stubResolver{1, true})

	h.repo.follows[[2]int64{1, 2}] = true
	h.repo.follows[[2]int64{1, 3}] = true

	if _, err := h.dyn.Record(context.Background(), 2, svcfeed.TypeShare, 1, 1, 0, "b", nil); err != nil {
		t.Fatal(err)
	}
	cID, err := h.dyn.Record(context.Background(), 3, svcfeed.TypeShare, 1, 1, 0, "c", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Unfollow 2: its history disappears immediately (real-time candidate set).
	h.repo.follows[[2]int64{1, 2}] = false
	w, env := h.do(t, http.MethodGet, "/api/feed/following", auth(1))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	d := h.decodePage(t, env)
	if len(d.Items) != 1 || d.Items[0].ID != cID {
		t.Fatalf("items = %+v, want only 3's dynamic (%d)", d.Items, cID)
	}
}

func testV32034Guest(t *testing.T) {
	h := newHarness(stubResolver{0, false})
	w, env := h.do(t, http.MethodGet, "/api/feed/following", nil)
	assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
}

func testV32034InvalidLimit(t *testing.T) {
	h := newHarness(stubResolver{1, true})
	w, env := h.do(t, http.MethodGet, "/api/feed/following?limit=0", auth(1))
	assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	w2, env2 := h.do(t, http.MethodGet, "/api/feed/following?cursor=0", auth(1))
	assertError(t, w2, env2, http.StatusUnprocessableEntity, "validation_failed")
}

// --- sentinel error mapping ------------------------------------------------

// TestWriteServiceErrorMapping proves the adapter maps the feed service's
// sentinel errors to v11 machine codes (validation_failed → 422) and any other
// error to internal_error (500), without echoing the underlying error text.
func TestWriteServiceErrorMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	api := &Api{}

	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"validation_failed", svcfeed.ErrValidationFailed, http.StatusUnprocessableEntity, "validation_failed"},
		{"unknown_error", errors.New("boom: secret detail"), http.StatusInternalServerError, "internal_error"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(w)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/feed/me", nil)

			api.writeServiceError(ctx, c.err)

			if w.Code != c.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", w.Code, c.wantStatus, w.Body.String())
			}
			var env envelope
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode %q: %v", w.Body.String(), err)
			}
			if env.Status != "error" || env.Error != c.wantCode {
				t.Fatalf("envelope = {status:%q error:%q}, want %q", env.Status, env.Error, c.wantCode)
			}
			// The underlying error text must never leak into the message.
			if strings.Contains(env.Message, "boom") || strings.Contains(env.Message, "secret") {
				t.Fatalf("message %q leaks the underlying error", env.Message)
			}
		})
	}
}
