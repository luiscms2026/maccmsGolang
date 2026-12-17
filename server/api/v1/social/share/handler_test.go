package share

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"

	sharesvc "github.com/flipped-aurora/gin-vue-admin/server/service/social/share"
	"github.com/gin-gonic/gin"
)

// --- synthetic dependencies ------------------------------------------------

// memRepo is a minimal in-memory Repository for the handler tests. It enforces
// the per-day dedup unique key (user_id, mid, rid, share_date) exactly like the
// production GORM Store's INSERT ... ON DUPLICATE KEY UPDATE, so the handler +
// real service can be driven end-to-end without a database.
type memRepo struct {
	mu   sync.Mutex
	rows []sharesvc.Row
	next int64
}

func (m *memRepo) UpsertShare(_ context.Context, row *sharesvc.Row) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		r := &m.rows[i]
		if r.UserID == row.UserID && r.MID == row.MID && r.RID == row.RID && r.ShareDate == row.ShareDate {
			row.ID = r.ID
			return false, nil
		}
	}
	m.next++
	row.ID = m.next
	m.rows = append(m.rows, *row)
	return true, nil
}

func (m *memRepo) List(context.Context, sharesvc.ListQuery) ([]sharesvc.Row, int, error) {
	return nil, 0, nil
}

func (m *memRepo) DeleteByIDs(context.Context, []int64) (int, error) { return 0, nil }

func (m *memRepo) DeleteByFilters(context.Context, sharesvc.DeleteFilters) (int, error) {
	return 0, nil
}

// snapshot returns a defensive copy of every stored row.
func (m *memRepo) snapshot() []sharesvc.Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]sharesvc.Row, len(m.rows))
	copy(out, m.rows)
	return out
}

// spyCounter records every IncrShare call so tests can assert the exact set of
// (rid) counter deltas the service issued, and optionally inject a failure.
type spyCounter struct {
	mu    sync.Mutex
	calls []int32
	err   error
}

func (c *spyCounter) IncrShare(_ context.Context, rid int32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, rid)
	return c.err
}

func (c *spyCounter) snapshot() []int32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]int32(nil), c.calls...)
}

// fixedUser resolves a fixed member identity (id, ok). ok=false means
// anonymous/banned/pending; id<=0 with ok=true is the guest-sentinel bug a
// resolver must never produce (the handler still defends against it).
type fixedUser struct {
	id int64
	ok bool
}

func (f fixedUser) ResolveUser(*gin.Context) (int64, bool) { return f.id, f.ok }

// --- test harness -----------------------------------------------------------

var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// envelope is the v11 front-end failure body for decoding.
type envelope struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Message string `json:"message"`
	TraceID string `json:"trace_id"`
}

// newAPI builds a handler over a memRepo + spyCounter with the given resolver.
func newAPI(users UserResolver, counterErr error) (*Api, *memRepo, *spyCounter) {
	repo := &memRepo{}
	spy := &spyCounter{err: counterErr}
	svc := sharesvc.New(repo, spy)
	return NewApi(svc, users), repo, spy
}

// newRouter mounts the adapter on an /api group (the public prefix) like the
// integrator will.
func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// doShare drives the real handler with a JSON body and returns the recorder.
func doShare(t *testing.T, r *gin.Engine, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, SharePath, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// doEnvelope drives the handler and decodes the front-end failure envelope.
func doEnvelope(t *testing.T, r *gin.Engine, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	w := doShare(t, r, body)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// TestD11 is the D11 domain entry for the public share HTTP slice. It runs the
// V32320 acceptance from reference/raw/trace.tsv line 513.
func TestD11(t *testing.T) {
	t.Run("V32320", func(t *testing.T) {
		t.Run("guest_rejected_401", testGuestRejected)
		t.Run("guest_sentinel_user_id_zero_401", testGuestSentinel)
		t.Run("vod_new_share_204_and_counts", testVodNewShare)
		t.Run("duplicate_share_no_recount", testDuplicateNoRecount)
		t.Run("non_vod_does_not_count", testNonVodNoCount)
		t.Run("different_users_do_not_conflict", testDifferentUsers)
		t.Run("unknown_mid_422", testUnknownMid)
		t.Run("unknown_key_422", testUnknownKey)
		t.Run("bad_rid_422", testBadRID)
		t.Run("bad_platform_422", testBadPlatform)
		t.Run("counter_failure_500", testCounterFailure)
	})
}

// testGuestRejected locks in the "requires login" requirement: an anonymous
// share is 401 unauthenticated and writes nothing, so a user_id=0 row can never
// pollute the per-day dedup unique index (the first guest of the day must not
// claim the dedup bucket for every other guest).
func testGuestRejected(t *testing.T) {
	api, repo, spy := newAPI(nil, nil)
	r := newRouter(api)

	w, env := doEnvelope(t, r, `{"mid":1,"rid":7,"platform":"weixin"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "unauthenticated" {
		t.Fatalf("error = %q, want unauthenticated", env.Error)
	}
	if !hexTraceID.MatchString(env.TraceID) || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id = %q / header %q, want 32 lowercase hex and match", env.TraceID, w.Header().Get("X-Trace-Id"))
	}
	if got := repo.snapshot(); len(got) != 0 {
		t.Fatalf("guest share wrote %d rows, want 0", len(got))
	}
	if got := spy.snapshot(); len(got) != 0 {
		t.Fatalf("guest share issued %d counter deltas, want 0", len(got))
	}
}

// testGuestSentinel locks in the defensive user_id<=0 guard: a resolver that
// (buggily) reports an authenticated member with id 0 must still be rejected,
// never inserted as a user_id=0 row.
func testGuestSentinel(t *testing.T) {
	api, repo, spy := newAPI(fixedUser{id: 0, ok: true}, nil)
	r := newRouter(api)

	w, env := doEnvelope(t, r, `{"mid":1,"rid":7,"platform":"weixin"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "unauthenticated" {
		t.Fatalf("error = %q, want unauthenticated", env.Error)
	}
	if got := repo.snapshot(); len(got) != 0 {
		t.Fatalf("user_id=0 share wrote %d rows, want 0", len(got))
	}
	if got := spy.snapshot(); len(got) != 0 {
		t.Fatalf("user_id=0 share issued %d counter deltas, want 0", len(got))
	}
}

// testVodNewShare is the positive path: a logged-in member sharing a vod
// (mid=1) content returns 204 No Content, writes one share_log row and issues
// exactly one vod_share_count delta for that rid.
func testVodNewShare(t *testing.T) {
	api, repo, spy := newAPI(fixedUser{id: 42, ok: true}, nil)
	r := newRouter(api)

	w := doShare(t, r, `{"mid":1,"rid":7,"platform":"weixin"}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %q)", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Fatalf("204 body = %q, want empty", w.Body.String())
	}
	if !hexTraceID.MatchString(w.Header().Get("X-Trace-Id")) {
		t.Fatalf("X-Trace-Id = %q, want 32 lowercase hex", w.Header().Get("X-Trace-Id"))
	}

	rows := repo.snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].UserID != 42 || rows[0].MID != 1 || rows[0].RID != 7 || rows[0].Platform != "weixin" {
		t.Fatalf("row = %+v, want user_id=42 mid=1 rid=7 platform=weixin", rows[0])
	}
	if got := spy.snapshot(); !equalInt32(got, []int32{7}) {
		t.Fatalf("counter calls = %v, want [7]", got)
	}
}

// testDuplicateNoRecount is the positive dedup case: the same
// user_id/mid/rid/share_date shared twice (even with a different platform)
// records one row and issues the vod_share_count delta only once.
func testDuplicateNoRecount(t *testing.T) {
	api, repo, spy := newAPI(fixedUser{id: 42, ok: true}, nil)
	r := newRouter(api)

	for _, body := range []string{
		`{"mid":1,"rid":7,"platform":"weixin"}`,
		`{"mid":1,"rid":7,"platform":"qq"}`,
	} {
		if w := doShare(t, r, body); w.Code != http.StatusNoContent {
			t.Fatalf("share %s: status = %d, want 204 (body %q)", body, w.Code, w.Body.String())
		}
	}

	rows := repo.snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1 (duplicate must not add a row)", len(rows))
	}
	if got := spy.snapshot(); !equalInt32(got, []int32{7}) {
		t.Fatalf("counter calls = %v, want exactly one [7] (no recount)", got)
	}
}

// testNonVodNoCount is the negative case mid!=1: a share of a non-vod module
// still records a share_log row (for the admin list) but must NOT accumulate
// vod.share_count.
func testNonVodNoCount(t *testing.T) {
	api, repo, spy := newAPI(fixedUser{id: 42, ok: true}, nil)
	r := newRouter(api)

	if w := doShare(t, r, `{"mid":2,"rid":7,"platform":"weixin"}`); w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %q)", w.Code, w.Body.String())
	}
	if rows := repo.snapshot(); len(rows) != 1 || rows[0].MID != 2 {
		t.Fatalf("rows = %+v, want one mid=2 row", rows)
	}
	if got := spy.snapshot(); len(got) != 0 {
		t.Fatalf("mid=2 counter calls = %v, want 0 (mid!=1 must not count)", got)
	}
}

// testDifferentUsers is the negative case "去重键不冲突": two distinct members
// sharing the same content on the same day each get their own row and their own
// counter delta — the unique key distinguishes members by user_id, so they must
// not collapse into one another.
func testDifferentUsers(t *testing.T) {
	api, repo, spy := newAPI(fixedUser{id: 42, ok: true}, nil)
	r := newRouter(api)

	if w := doShare(t, r, `{"mid":1,"rid":7,"platform":"weixin"}`); w.Code != http.StatusNoContent {
		t.Fatalf("user42: status = %d, want 204", w.Code)
	}

	api2, repo2, spy2 := newAPI(fixedUser{id: 43, ok: true}, nil)
	r2 := newRouter(api2)
	if w := doShare(t, r2, `{"mid":1,"rid":7,"platform":"weixin"}`); w.Code != http.StatusNoContent {
		t.Fatalf("user43: status = %d, want 204", w.Code)
	}

	if got := repo.snapshot(); len(got) != 1 {
		t.Fatalf("user42 rows = %d, want 1", len(got))
	}
	if got := repo2.snapshot(); len(got) != 1 || got[0].UserID != 43 {
		t.Fatalf("user43 rows = %+v, want one user_id=43 row", got)
	}
	if got := spy.snapshot(); !equalInt32(got, []int32{7}) {
		t.Fatalf("user42 counter = %v, want [7]", got)
	}
	if got := spy2.snapshot(); !equalInt32(got, []int32{7}) {
		t.Fatalf("user43 counter = %v, want [7]", got)
	}
}

// testUnknownMid locks in the mid whitelist: an out-of-whitelist mid is 422
// validation_failed and writes nothing (the service re-checks the same list).
func testUnknownMid(t *testing.T) {
	api, repo, spy := newAPI(fixedUser{id: 42, ok: true}, nil)
	r := newRouter(api)

	w, env := doEnvelope(t, r, `{"mid":99,"rid":7,"platform":"weixin"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
	if got := repo.snapshot(); len(got) != 0 {
		t.Fatalf("unknown mid wrote %d rows, want 0", len(got))
	}
	if got := spy.snapshot(); len(got) != 0 {
		t.Fatalf("unknown mid issued %d counter deltas, want 0", len(got))
	}
}

// testUnknownKey locks in the array_diff_key whitelist: any body key besides
// mid/rid/platform is 422 validation_failed.
func testUnknownKey(t *testing.T) {
	api, repo, _ := newAPI(fixedUser{id: 42, ok: true}, nil)
	r := newRouter(api)

	w, env := doEnvelope(t, r, `{"mid":1,"rid":7,"platform":"weixin","ip":"1.2.3.4"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
	if got := repo.snapshot(); len(got) != 0 {
		t.Fatalf("unknown key wrote %d rows, want 0", len(got))
	}
}

// testBadRID locks in the rid>0 rule and the int32 bound.
func testBadRID(t *testing.T) {
	for _, body := range []string{
		`{"mid":1,"rid":0,"platform":"weixin"}`,
		`{"mid":1,"rid":-1,"platform":"weixin"}`,
		`{"mid":1,"rid":2147483648,"platform":"weixin"}`,
		`{"mid":1,"rid":1.5,"platform":"weixin"}`,
	} {
		api, repo, _ := newAPI(fixedUser{id: 42, ok: true}, nil)
		r := newRouter(api)
		w, env := doEnvelope(t, r, body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s: status = %d, want 422", body, w.Code)
		}
		if env.Error != "validation_failed" {
			t.Fatalf("body %s: error = %q, want validation_failed", body, env.Error)
		}
		if got := repo.snapshot(); len(got) != 0 {
			t.Fatalf("body %s wrote %d rows, want 0", body, len(got))
		}
	}
}

// testBadPlatform locks in the platform enum.
func testBadPlatform(t *testing.T) {
	api, repo, _ := newAPI(fixedUser{id: 42, ok: true}, nil)
	r := newRouter(api)

	w, env := doEnvelope(t, r, `{"mid":1,"rid":7,"platform":"telegram"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
	if got := repo.snapshot(); len(got) != 0 {
		t.Fatalf("bad platform wrote %d rows, want 0", len(got))
	}
}

// testCounterFailure locks in the surfacing contract: a vod_share_count counter
// failure is surfaced as 500 internal_error (the share_log row is already
// committed), never swallowed and never mapped to a fake 204.
func testCounterFailure(t *testing.T) {
	api, repo, spy := newAPI(fixedUser{id: 42, ok: true}, errors.New("valkey down"))
	r := newRouter(api)

	w, env := doEnvelope(t, r, `{"mid":1,"rid":7,"platform":"weixin"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "internal_error" {
		t.Fatalf("error = %q, want internal_error", env.Error)
	}
	if rows := repo.snapshot(); len(rows) != 1 {
		t.Fatalf("rows = %d, want 1 (dedup row committed before counter)", len(rows))
	}
	if got := spy.snapshot(); !equalInt32(got, []int32{7}) {
		t.Fatalf("counter calls = %v, want [7] (the failing delta was still issued)", got)
	}
}

func equalInt32(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
