package follow

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	svcfollow "github.com/flipped-aurora/gin-vue-admin/server/service/social/follow"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// --- synthetic in-memory repository ---------------------------------------

// pair is the composite (user_id, follow_uid) key of a user_follow row.
type pair struct{ a, b int64 }

// userProfile is the synthetic `user` projection for the read slice's join.
type userProfile struct{ name, nickName, portrait string }

// memRepo is an in-memory svcfollow.Repository + svcfollow.Querier. A single
// mutex serializes every TransactPair (stronger than v11's per-pair ordering,
// but the correct serial model for the HTTP-layer tests).
type memRepo struct {
	mu    sync.Mutex
	rows  map[pair]svcfollow.Row
	users map[int64]userProfile
}

func newMemRepo(users ...int64) *memRepo {
	m := &memRepo{rows: map[pair]svcfollow.Row{}, users: map[int64]userProfile{}}
	for _, u := range users {
		m.users[u] = userProfile{}
	}
	return m
}

func (m *memRepo) seedProfile(id int64, name, nickName, portrait string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.users[id] = userProfile{name: name, nickName: nickName, portrait: portrait}
}

func (m *memRepo) UserExists(_ context.Context, userID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.users[userID]
	return ok, nil
}

func (m *memRepo) ListFollowing(_ context.Context, targetID int64, offset, limit int) ([]svcfollow.FollowListItem, int, error) {
	return m.listFollows(true, targetID, offset, limit)
}

func (m *memRepo) ListFollowers(_ context.Context, targetID int64, offset, limit int) ([]svcfollow.FollowListItem, int, error) {
	return m.listFollows(false, targetID, offset, limit)
}

func (m *memRepo) listFollows(following bool, targetID int64, offset, limit int) ([]svcfollow.FollowListItem, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	type entry struct {
		peerID    int64
		mutual    bool
		createdAt string
	}
	entries := make([]entry, 0, len(m.rows))
	for key, r := range m.rows {
		if r.Status != svcfollow.StatusActive {
			continue
		}
		var peer int64
		if following {
			if key.a != targetID {
				continue
			}
			peer = key.b
		} else {
			if key.b != targetID {
				continue
			}
			peer = key.a
		}
		entries = append(entries, entry{peerID: peer, mutual: r.Mutual, createdAt: r.CreatedAt})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].createdAt != entries[j].createdAt {
			return entries[i].createdAt > entries[j].createdAt
		}
		return entries[i].peerID < entries[j].peerID
	})

	total := len(entries)
	start, end := offset, offset+limit
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}

	items := make([]svcfollow.FollowListItem, 0, end-start)
	for _, e := range entries[start:end] {
		p := m.users[e.peerID]
		items = append(items, svcfollow.FollowListItem{
			UserID:    e.peerID,
			Name:      p.name,
			NickName:  p.nickName,
			Portrait:  p.portrait,
			Mutual:    e.mutual,
			CreatedAt: e.createdAt,
		})
	}
	return items, total, nil
}

func (m *memRepo) IsFollowing(_ context.Context, userID, targetID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[pair{userID, targetID}]
	return ok && r.Status == svcfollow.StatusActive, nil
}

func (m *memRepo) IsMutual(_ context.Context, userID, targetID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[pair{userID, targetID}]
	return ok && r.Status == svcfollow.StatusActive && r.Mutual, nil
}

func (m *memRepo) FollowingCount(_ context.Context, userID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for key, r := range m.rows {
		if key.a == userID && r.Status == svcfollow.StatusActive {
			n++
		}
	}
	return n, nil
}

func (m *memRepo) FansCount(_ context.Context, userID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for key, r := range m.rows {
		if key.b == userID && r.Status == svcfollow.StatusActive {
			n++
		}
	}
	return n, nil
}

func (m *memRepo) TransactPair(_ context.Context, a, b int64, mutate func(svcfollow.PairView) (svcfollow.Mutation, svcfollow.State)) (svcfollow.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var view svcfollow.PairView
	if r, ok := m.rows[pair{a, b}]; ok {
		cp := r
		view.Forward = &cp
	}
	if r, ok := m.rows[pair{b, a}]; ok {
		cp := r
		view.Reverse = &cp
	}

	mutation, state := mutate(view)
	if mutation.Forward != nil {
		m.rows[pair{mutation.Forward.UserID, mutation.Forward.FollowUID}] = *mutation.Forward
	}
	if mutation.Reverse != nil {
		m.rows[pair{mutation.Reverse.UserID, mutation.Reverse.FollowUID}] = *mutation.Reverse
	}
	return state, nil
}

// snapshot returns the stored rows sorted by (UserID, FollowUID).
func (m *memRepo) snapshot() []svcfollow.Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]svcfollow.Row, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UserID != out[j].UserID {
			return out[i].UserID < out[j].UserID
		}
		return out[i].FollowUID < out[j].FollowUID
	})
	return out
}

// counterCall is a recorded IncrFollow invocation.
type counterCall struct {
	userID, targetID int64
	delta            int
}

// recordingCounters records every IncrFollow call (v11 CounterBuffer).
type recordingCounters struct {
	mu    sync.Mutex
	calls []counterCall
}

func (r *recordingCounters) IncrFollow(_ context.Context, userID, targetID int64, delta int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, counterCall{userID: userID, targetID: targetID, delta: delta})
}

func (r *recordingCounters) snapshot() []counterCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]counterCall, len(r.calls))
	copy(out, r.calls)
	return out
}

// --- resolver doubles ------------------------------------------------------

// stubResolver returns a fixed member identity (or a guest).
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// mapResolver resolves the member id from the Bearer token, so one router can
// serve several distinct identities (used by the concurrency tests).
type mapResolver struct {
	ids map[string]int64
}

// resolverFor builds a mapResolver whose Bearer tokens are the ones auth()
// produces (tok-<id>), one entry per supplied id.
func resolverFor(ids ...int64) mapResolver {
	r := mapResolver{ids: map[string]int64{}}
	for _, id := range ids {
		r.ids["tok-"+jsonInt(id)] = id
	}
	return r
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

// paginationData is the decoded `pagination` block of a paginated response.
type paginationData struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// listData is the decoded `data` block of a paginated follow list.
type listData struct {
	Items      []followItemView `json:"items"`
	Pagination paginationData   `json:"pagination"`
}

// newHarness builds a Service over a fresh memRepo plus a recording counter,
// and an Api/engine wired with the given resolver.
type harness struct {
	repo     *memRepo
	counters *recordingCounters
	svc      *svcfollow.Service
	api      *Api
	engine   *gin.Engine
}

func newHarness(resolver UserResolver, users ...int64) *harness {
	repo := newMemRepo(users...)
	counters := &recordingCounters{}
	svc := svcfollow.New(repo, counters)
	api := NewApi(svc, resolver)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return &harness{repo: repo, counters: counters, svc: svc, api: api, engine: r}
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

func (h *harness) decodeList(t *testing.T, env envelope) listData {
	t.Helper()
	var d listData
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode list data %q: %v", env.Data, err)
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

// --- domain entry ----------------------------------------------------------

// TestD11 is the D11 domain acceptance entry owned by this package: the
// frontend follow HTTP endpoints. It runs V30835/V30863/V30928/V30954/V30982/
// V31042/V31085/V31135 from reference/raw/trace.tsv plus the G02 mutual
// concurrency scenario from reference/raw/cases.tsv.
func TestD11(t *testing.T) {
	t.Run("V30982", testV30982Follow)
	t.Run("V31042", testV31042Unfollow)
	t.Run("V31085", testV31085Following)
	t.Run("V31135", testV31135Followers)
	t.Run("V30928", testV30928Mutual)
	t.Run("V30954", testV30954Status)
	t.Run("V30835", testV30835UserFollowing)
	t.Run("V30863", testV30863UserFollowers)
	t.Run("G02", testG02MutualConcurrency)
}

// --- V30982 POST /api/follow/:id -------------------------------------------

func testV30982Follow(t *testing.T) {
	t.Run("follow_success_200", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1, 2)
		w, env := h.do(t, http.MethodPost, "/api/follow/2", auth(1))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		var data struct {
			Mutual bool `json:"mutual"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode data %q: %v", env.Data, err)
		}
		if data.Mutual {
			t.Fatalf("mutual = true, want false (one-way follow)")
		}
		rows := h.repo.snapshot()
		if len(rows) != 1 || rows[0].Status != svcfollow.StatusActive || rows[0].Mutual {
			t.Fatalf("rows = %+v, want single active non-mutual row", rows)
		}
		if calls := h.counters.snapshot(); len(calls) != 1 || calls[0].delta != 1 {
			t.Fatalf("counter calls = %+v, want single +1", calls)
		}
	})

	t.Run("self_follow_422", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodPost, "/api/follow/1", auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
		if len(h.repo.snapshot()) != 0 {
			t.Fatalf("self-follow must not write rows: %+v", h.repo.snapshot())
		}
	})

	t.Run("target_missing_404", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodPost, "/api/follow/999", auth(1))
		assertError(t, w, env, http.StatusNotFound, "not_found")
	})

	t.Run("guest_401", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1, 2)
		w, env := h.do(t, http.MethodPost, "/api/follow/2", nil)
		assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	})

	t.Run("nil_resolver_denies_401", func(t *testing.T) {
		h := newHarness(nil, 1, 2)
		w, env := h.do(t, http.MethodPost, "/api/follow/2", auth(1))
		assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	})

	t.Run("non_digit_id_404", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1, 2)
		w, env := h.do(t, http.MethodPost, "/api/follow/abc", auth(1))
		assertError(t, w, env, http.StatusNotFound, "not_found")
	})

	t.Run("duplicate_follow_idempotent", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1, 2)
		// First follow.
		if w, _ := h.do(t, http.MethodPost, "/api/follow/2", auth(1)); w.Code != http.StatusOK {
			t.Fatalf("first follow status = %d, want 200", w.Code)
		}
		// Duplicate follow (repeat click) must succeed idempotently and not
		// double-count.
		w, env := h.do(t, http.MethodPost, "/api/follow/2", auth(1))
		if w.Code != http.StatusOK {
			t.Fatalf("duplicate follow status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		var data struct {
			Mutual bool `json:"mutual"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode data %q: %v", env.Data, err)
		}
		if data.Mutual {
			t.Fatalf("duplicate follow mutual = true, want false")
		}
		if rows := h.repo.snapshot(); len(rows) != 1 {
			t.Fatalf("rows = %+v, want still exactly 1", rows)
		}
		if calls := h.counters.snapshot(); len(calls) != 1 {
			t.Fatalf("counter calls = %+v, want only the first +1 (no double count)", calls)
		}
	})
}

// --- V31042 DELETE /api/follow/:id -----------------------------------------

func testV31042Unfollow(t *testing.T) {
	t.Run("unfollow_success_204", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1, 2)
		if w, _ := h.do(t, http.MethodPost, "/api/follow/2", auth(1)); w.Code != http.StatusOK {
			t.Fatalf("setup follow status = %d", w.Code)
		}
		w, env := h.do(t, http.MethodDelete, "/api/follow/2", auth(1))
		if w.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body %q)", w.Code, w.Body.String())
		}
		if w.Body.Len() != 0 {
			t.Fatalf("204 must have an empty body, got %q", w.Body.String())
		}
		if !hexTraceID.MatchString(w.Header().Get("X-Trace-Id")) {
			t.Fatalf("X-Trace-Id = %q, want 32 lowercase hex", w.Header().Get("X-Trace-Id"))
		}
		_ = env
		rows := h.repo.snapshot()
		if len(rows) != 1 || rows[0].Status != svcfollow.StatusCancelled || rows[0].Mutual {
			t.Fatalf("rows = %+v, want single cancelled non-mutual row", rows)
		}
		if calls := h.counters.snapshot(); len(calls) != 2 || calls[1].delta != -1 {
			t.Fatalf("counter calls = %+v, want +1 then -1", calls)
		}
	})

	t.Run("self_unfollow_422", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodDelete, "/api/follow/1", auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("target_missing_404", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodDelete, "/api/follow/999", auth(1))
		assertError(t, w, env, http.StatusNotFound, "not_found")
	})

	t.Run("guest_401", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1, 2)
		w, env := h.do(t, http.MethodDelete, "/api/follow/2", nil)
		assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	})

	t.Run("unfollow_not_following_idempotent_204", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1, 2)
		w, _ := h.do(t, http.MethodDelete, "/api/follow/2", auth(1))
		if w.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (never-followed unfollow is idempotent)", w.Code)
		}
		if len(h.repo.snapshot()) != 0 {
			t.Fatalf("never-followed unfollow must not create rows: %+v", h.repo.snapshot())
		}
		if calls := h.counters.snapshot(); len(calls) != 0 {
			t.Fatalf("counter calls = %+v, want none", calls)
		}
	})
}

// --- V31085 GET /api/follow/following --------------------------------------

func testV31085Following(t *testing.T) {
	t.Run("default_target_is_auth_user", func(t *testing.T) {
		// User 1 follows 2 and 3.
		h := newHarness(stubResolver{1, true}, 1, 2, 3)
		h.repo.seedProfile(2, "alice", "Alice", "/p2.jpg")
		h.repo.seedProfile(3, "bob", "", "/p3.jpg")
		if w, _ := h.do(t, http.MethodPost, "/api/follow/2", auth(1)); w.Code != http.StatusOK {
			t.Fatalf("setup follow 2 status = %d", w.Code)
		}
		if w, _ := h.do(t, http.MethodPost, "/api/follow/3", auth(1)); w.Code != http.StatusOK {
			t.Fatalf("setup follow 3 status = %d", w.Code)
		}

		w, env := h.do(t, http.MethodGet, "/api/follow/following", auth(1))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		d := h.decodeList(t, env)
		if d.Pagination.Total != 2 || d.Pagination.Page != 1 || d.Pagination.PerPage != 20 {
			t.Fatalf("pagination = %+v, want total=2 page=1 per_page=20", d.Pagination)
		}
		if len(d.Items) != 2 {
			t.Fatalf("items = %+v, want 2", d.Items)
		}
		// Ordered by created_at desc (same second) then peer id asc: 2 before 3.
		if d.Items[0].UserID != 2 || d.Items[0].Name != "alice" || d.Items[0].NickName != "Alice" || d.Items[0].Portrait != "/p2.jpg" {
			t.Fatalf("items[0] = %+v, want user 2 with profile", d.Items[0])
		}
		if d.Items[1].UserID != 3 || d.Items[1].NickName != "" || d.Items[1].Portrait != "/p3.jpg" {
			t.Fatalf("items[1] = %+v, want user 3 with empty nick", d.Items[1])
		}
	})

	t.Run("user_id_override", func(t *testing.T) {
		h := newHarness(resolverFor(1, 3), 1, 2, 3)
		h.repo.seedProfile(1, "self", "Self", "/p1.jpg")
		if w, _ := h.do(t, http.MethodPost, "/api/follow/1", auth(3)); w.Code != http.StatusOK {
			t.Fatalf("setup follow status = %d", w.Code)
		}

		w, env := h.do(t, http.MethodGet, "/api/follow/following?user_id=3", auth(1))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		d := h.decodeList(t, env)
		if d.Pagination.Total != 1 || len(d.Items) != 1 || d.Items[0].UserID != 1 {
			t.Fatalf("list = %+v, want user 1 (who 3 follows)", d)
		}
	})

	t.Run("target_missing_404", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/following?user_id=999", auth(1))
		assertError(t, w, env, http.StatusNotFound, "not_found")
	})

	t.Run("unknown_query_key_422", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/following?bogus=1", auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("invalid_page_422", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/following?page=0", auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
		w2, env2 := h.do(t, http.MethodGet, "/api/follow/following?page=1000000001", auth(1))
		assertError(t, w2, env2, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("invalid_per_page_422", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/following?per_page=101", auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
		w2, env2 := h.do(t, http.MethodGet, "/api/follow/following?per_page=0", auth(1))
		assertError(t, w2, env2, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("invalid_user_id_422", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/following?user_id=0", auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("guest_401", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/following", nil)
		assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	})
}

// --- V31135 GET /api/follow/followers --------------------------------------

func testV31135Followers(t *testing.T) {
	t.Run("followers_list_200", func(t *testing.T) {
		h := newHarness(resolverFor(1, 2, 3), 1, 2, 3)
		h.repo.seedProfile(2, "alice", "Alice", "/p2.jpg")
		if w, _ := h.do(t, http.MethodPost, "/api/follow/1", auth(2)); w.Code != http.StatusOK {
			t.Fatalf("setup follow status = %d", w.Code)
		}
		if w, _ := h.do(t, http.MethodPost, "/api/follow/1", auth(3)); w.Code != http.StatusOK {
			t.Fatalf("setup follow status = %d", w.Code)
		}

		w, env := h.do(t, http.MethodGet, "/api/follow/followers", auth(1))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		d := h.decodeList(t, env)
		if d.Pagination.Total != 2 || len(d.Items) != 2 {
			t.Fatalf("list = %+v, want 2 followers", d)
		}
	})

	t.Run("target_missing_404", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/followers?user_id=999", auth(1))
		assertError(t, w, env, http.StatusNotFound, "not_found")
	})

	t.Run("guest_401", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/followers", nil)
		assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	})
}

// --- V30928 GET /api/follow/:id/mutual -------------------------------------

func testV30928Mutual(t *testing.T) {
	t.Run("mutual_false_one_way", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1, 2)
		if w, _ := h.do(t, http.MethodPost, "/api/follow/2", auth(1)); w.Code != http.StatusOK {
			t.Fatalf("setup follow status = %d", w.Code)
		}
		w, env := h.do(t, http.MethodGet, "/api/follow/2/mutual", auth(1))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		var data struct {
			Mutual bool `json:"mutual"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode data %q: %v", env.Data, err)
		}
		if data.Mutual {
			t.Fatalf("mutual = true, want false (one-way)")
		}
	})

	t.Run("mutual_true_both_ways", func(t *testing.T) {
		h := newHarness(resolverFor(1, 2), 1, 2)
		if w, _ := h.do(t, http.MethodPost, "/api/follow/2", auth(1)); w.Code != http.StatusOK {
			t.Fatalf("setup follow 1->2 status = %d", w.Code)
		}
		if w, _ := h.do(t, http.MethodPost, "/api/follow/1", auth(2)); w.Code != http.StatusOK {
			t.Fatalf("setup follow 2->1 status = %d", w.Code)
		}
		w, env := h.do(t, http.MethodGet, "/api/follow/2/mutual", auth(1))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		var data struct {
			Mutual bool `json:"mutual"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode data %q: %v", env.Data, err)
		}
		if !data.Mutual {
			t.Fatalf("mutual = false, want true (both ways)")
		}
	})

	t.Run("zero_id_422", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/0/mutual", auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("query_param_422", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1, 2)
		w, env := h.do(t, http.MethodGet, "/api/follow/2/mutual?x=1", auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("guest_401", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1, 2)
		w, env := h.do(t, http.MethodGet, "/api/follow/2/mutual", nil)
		assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	})
}

// --- V30954 GET /api/follow/:id/status -------------------------------------

func testV30954Status(t *testing.T) {
	t.Run("status_shape_and_counts", func(t *testing.T) {
		h := newHarness(resolverFor(1, 3), 1, 2, 3)
		if w, _ := h.do(t, http.MethodPost, "/api/follow/2", auth(1)); w.Code != http.StatusOK {
			t.Fatalf("setup follow 1->2 status = %d", w.Code)
		}
		if w, _ := h.do(t, http.MethodPost, "/api/follow/1", auth(3)); w.Code != http.StatusOK {
			t.Fatalf("setup follow 3->1 status = %d", w.Code)
		}

		w, env := h.do(t, http.MethodGet, "/api/follow/2/status", auth(1))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		var data struct {
			Following      bool `json:"following"`
			Mutual         bool `json:"mutual"`
			FollowingCount int  `json:"following_count"`
			FansCount      int  `json:"fans_count"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode data %q: %v", env.Data, err)
		}
		if !data.Following {
			t.Fatalf("following = false, want true (1 follows 2)")
		}
		if data.Mutual {
			t.Fatalf("mutual = true, want false (2 does not follow 1)")
		}
		// Viewer 1 follows 2 only → following_count=1; 3 follows 1 → fans_count=1.
		if data.FollowingCount != 1 || data.FansCount != 1 {
			t.Fatalf("counts = %+v, want following_count=1 fans_count=1", data)
		}
	})

	t.Run("zero_id_422", func(t *testing.T) {
		h := newHarness(stubResolver{1, true}, 1)
		w, env := h.do(t, http.MethodGet, "/api/follow/0/status", auth(1))
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("guest_401", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1, 2)
		w, env := h.do(t, http.MethodGet, "/api/follow/2/status", nil)
		assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	})
}

// --- V30835 GET /api/users/:id/following (public) --------------------------

func testV30835UserFollowing(t *testing.T) {
	t.Run("public_no_auth_200", func(t *testing.T) {
		h := newHarness(resolverFor(1), 1, 2, 3)
		h.repo.seedProfile(2, "alice", "Alice", "/p2.jpg")
		if w, _ := h.do(t, http.MethodPost, "/api/follow/2", auth(1)); w.Code != http.StatusOK {
			t.Fatalf("setup follow status = %d", w.Code)
		}

		// No Authorization header at all: public endpoint.
		w, env := h.do(t, http.MethodGet, "/api/users/1/following", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		d := h.decodeList(t, env)
		if d.Pagination.Total != 1 || len(d.Items) != 1 {
			t.Fatalf("list = %+v, want 1 item", d)
		}
		if d.Items[0].UserID != 2 || d.Items[0].NickName != "Alice" || d.Items[0].Portrait != "/p2.jpg" {
			t.Fatalf("items[0] = %+v, want user 2 with nickname/portrait", d.Items[0])
		}
	})

	t.Run("target_missing_404", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1)
		w, env := h.do(t, http.MethodGet, "/api/users/999/following", nil)
		assertError(t, w, env, http.StatusNotFound, "not_found")
	})

	t.Run("zero_id_422", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1)
		w, env := h.do(t, http.MethodGet, "/api/users/0/following", nil)
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("unknown_query_key_422", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1)
		w, env := h.do(t, http.MethodGet, "/api/users/1/following?user_id=2", nil)
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	})
}

// --- V30863 GET /api/users/:id/followers (public) --------------------------

func testV30863UserFollowers(t *testing.T) {
	t.Run("public_no_auth_200", func(t *testing.T) {
		h := newHarness(resolverFor(2), 1, 2)
		if w, _ := h.do(t, http.MethodPost, "/api/follow/1", auth(2)); w.Code != http.StatusOK {
			t.Fatalf("setup follow status = %d", w.Code)
		}
		w, env := h.do(t, http.MethodGet, "/api/users/1/followers", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		d := h.decodeList(t, env)
		if d.Pagination.Total != 1 || len(d.Items) != 1 || d.Items[0].UserID != 2 {
			t.Fatalf("list = %+v, want follower user 2", d)
		}
	})

	t.Run("target_missing_404", func(t *testing.T) {
		h := newHarness(stubResolver{0, false}, 1)
		w, env := h.do(t, http.MethodGet, "/api/users/999/followers", nil)
		assertError(t, w, env, http.StatusNotFound, "not_found")
	})
}

// --- G02 关注互关并发 -------------------------------------------------------

// testG02MutualConcurrency reproduces the cases.tsv TestD11/G02 anchor over the
// HTTP layer: two concurrent POSTs (A→B and B→A, each replayed twice) must
// settle on exactly two active, mutually-flagged rows — no one-sided mutual —
// with each counter bumped once (repeat clicks never double-count), and after A
// unfollows both rows' mutual flags fall back to 0.
func testG02MutualConcurrency(t *testing.T) {
	resolver := mapResolver{ids: map[string]int64{"tok-1": 1, "tok-2": 2}}
	h := newHarness(resolver, 1, 2)

	const replays = 2
	var wg sync.WaitGroup
	var mu sync.Mutex
	statuses := make([]int, 0, replays*2)
	wg.Add(replays * 2)
	doPost := func(token string, target string) {
		defer wg.Done()
		w, _ := h.do(t, http.MethodPost, target, map[string]string{"Authorization": "Bearer " + token})
		mu.Lock()
		statuses = append(statuses, w.Code)
		mu.Unlock()
	}
	for i := 0; i < replays; i++ {
		go doPost("tok-1", "/api/follow/2") // A follows B
		go doPost("tok-2", "/api/follow/1") // B follows A
	}
	wg.Wait()

	for _, s := range statuses {
		if s != http.StatusOK {
			t.Fatalf("concurrent follow statuses = %v, want all 200", statuses)
		}
	}

	rows := h.repo.snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want exactly 2", rows)
	}
	for _, r := range rows {
		if r.Status != svcfollow.StatusActive || !r.Mutual {
			t.Fatalf("row %+v must be active and mutual (no one-sided mutual)", r)
		}
	}

	calls := h.counters.snapshot()
	if len(calls) != 2 {
		t.Fatalf("counter calls = %+v, want exactly 2 (one +1 each direction, replays not double-counted)", calls)
	}

	// A unfollows → both rows' mutual flags reset to 0.
	w, _ := h.do(t, http.MethodDelete, "/api/follow/2", auth(1))
	if w.Code != http.StatusNoContent {
		t.Fatalf("unfollow status = %d, want 204", w.Code)
	}
	rows = h.repo.snapshot()
	byPair := map[pair]svcfollow.Row{}
	for _, r := range rows {
		byPair[pair{r.UserID, r.FollowUID}] = r
	}
	a2b := byPair[pair{1, 2}]
	b2a := byPair[pair{2, 1}]
	if a2b.Status != svcfollow.StatusCancelled || a2b.Mutual {
		t.Fatalf("(1,2) = %+v, want cancelled non-mutual", a2b)
	}
	if b2a.Status != svcfollow.StatusActive || b2a.Mutual {
		t.Fatalf("(2,1) = %+v, want active but mutual reset to false", b2a)
	}
}
