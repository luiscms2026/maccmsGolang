package unread

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/adminunread"
	"github.com/gin-gonic/gin"
)

// stubAuthorizer is a deterministic adminunread.Authorizer that grants explicit
// permission points per admin id and denies everything else (including a broken
// lookup, which it never models — the fail-closed authorizer-error path is
// covered by the service package).
type stubAuthorizer struct {
	grants map[int64]map[adminunread.Permission]bool
}

func newStubAuthorizer() *stubAuthorizer {
	return &stubAuthorizer{grants: map[int64]map[adminunread.Permission]bool{}}
}

func (a *stubAuthorizer) grant(adminID int64, perms ...adminunread.Permission) {
	if a.grants[adminID] == nil {
		a.grants[adminID] = map[adminunread.Permission]bool{}
	}
	for _, p := range perms {
		a.grants[adminID][p] = true
	}
}

func (a *stubAuthorizer) Assert(_ context.Context, adminID int64, perm adminunread.Permission) error {
	if a.grants[adminID][perm] {
		return nil
	}
	return adminunread.ErrForbidden
}

// errorAuthorizer always fails, modelling a broken permission lookup. The
// service folds any non-nil Assert result into ErrForbidden, so the HTTP
// adapter must surface it as fail-closed (Counts empty, MarkRead 403) — never
// 500 and never an open grant.
type errorAuthorizer struct{}

func (errorAuthorizer) Assert(context.Context, int64, adminunread.Permission) error {
	return errors.New("boom")
}

// failingStore fails every read path with err, modelling a broken persistence
// dependency. It satisfies adminunread.Store so the adapter's 500 mapping for
// store failures is exercised end-to-end.
type failingStore struct{ err error }

func (f failingStore) ReadCursors(context.Context, int64, []string) (map[string]adminunread.Cursor, error) {
	return nil, f.err
}
func (f failingStore) InsertCursor(context.Context, adminunread.Cursor) error { return nil }
func (f failingStore) CountSincePrimaryID(context.Context, string, int64) (int, error) {
	return 0, f.err
}
func (f failingStore) CountSincePlayFailAt(context.Context, string) (int, error) {
	return 0, f.err
}
func (f failingStore) InitialPrimaryID(context.Context, string, string) (int64, error) {
	return 0, f.err
}
func (f failingStore) MaxPrimaryID(context.Context, string) (int64, error) { return 0, f.err }
func (f failingStore) MarkPrimaryRead(context.Context, int64, string, int64) error {
	return nil
}
func (f failingStore) MarkPlayFailRead(context.Context, int64, string, string) error {
	return nil
}

// adminIDFunc adapts a plain function to the AdminIDResolver interface.
type adminIDFunc func(*gin.Context) int64

func (f adminIDFunc) AdminID(c *gin.Context) int64 { return f(c) }

// seedStore seeds the MemoryStore with deterministic synthetic rows: two
// comments, one gbook (rid=0) + one report (rid=5), and one playfail row, all
// stamped "recent" (now-1h) so the first-touch 7-day seed leaves them unread.
// With all four permissions the counts are comment=2, gbook=1, report=1,
// playfail=1, total=5.
func seedStore() *adminunread.MemoryStore {
	s := adminunread.NewMemoryStore()
	recent := time.Now().Add(-time.Hour).Format(adminunread.TimeLayout)
	s.AddComment(1, recent)
	s.AddComment(2, recent)
	s.AddGbook(1, 0, recent) // gbook (普通留言)
	s.AddGbook(2, 5, recent) // report (视频报错)
	s.AddPlayFail(recent)
	return s
}

// newAPI builds an adapter over a MemoryStore with the given authorizer and a
// fixed admin identity. id <= 0 models "no identity" (default deny → 401).
func newAPI(auth adminunread.Authorizer, id int64) *Api {
	return NewApi(adminunread.NewMemoryStore(), auth, adminIDFunc(func(*gin.Context) int64 { return id }))
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUnreadRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body. Data is kept raw so both the
// {counts, total} success payload and the {"error": ...} failure payload decode.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

// do issues a request. body=="" sends no body; otherwise the body is sent as
// application/json.
func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// errorCode decodes the machine code from an error envelope's data.error.
func errorCode(t *testing.T, env envelope) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode error data %q: %v", string(env.Data), err)
	}
	code, _ := m["error"].(string)
	return code
}

// countsPayload decodes the {counts, total} success payload.
func countsPayload(t *testing.T, env envelope) (map[string]int, int) {
	t.Helper()
	var v struct {
		Counts map[string]int `json:"counts"`
		Total  int            `json:"total"`
	}
	if err := json.Unmarshal(env.Data, &v); err != nil {
		t.Fatalf("decode counts data %q: %v", string(env.Data), err)
	}
	return v.Counts, v.Total
}

// TestD12 is the D12 domain acceptance entry for the admin-unread HTTP slice.
// It groups the V14966 (GET /admin/unread) and V15009 (POST /admin/unread/read)
// acceptance cases under stable sub-test names so `go test -run '^TestD12$'`
// selects every case.
func TestD12(t *testing.T) {
	t.Run("V14966", func(t *testing.T) {
		t.Run("counts_filtered_by_permission", testV14966CountsFiltered)
		t.Run("counts_object_not_array_when_empty", testV14966EmptyCountsObject)
		t.Run("query_param_rejected_422", testV14966QueryParamRejected)
		t.Run("missing_identity_401", testV14966MissingIdentity)
	})
	t.Run("V15009", func(t *testing.T) {
		t.Run("mark_read_returns_fresh_counts", testV15009MarkRead)
		t.Run("kind_not_in_kinds_422", testV15009KindNotInKinds)
		t.Run("kind_not_string_422", testV15009KindNotString)
		t.Run("extra_key_422", testV15009ExtraKey)
		t.Run("empty_body_422", testV15009EmptyBody)
		t.Run("no_permission_403", testV15009NoPermission)
		t.Run("missing_identity_401", testV15009MissingIdentity)
		t.Run("nil_authorizer_fails_closed", testV15009NilAuthorizer)
		t.Run("broken_authorizer_fails_closed", testV15009BrokenAuthorizer)
		t.Run("store_failure_500", testV15009StoreFailure)
	})
	t.Run("fault", func(t *testing.T) {
		t.Run("counts_store_failure_500", testCountsStoreFailure)
	})
}

// ——— V14966 · GET /admin/unread ———

// testV14966CountsFiltered verifies the success structure and that counts are
// filtered by permission: the admin holds comment.read/gbook.read/playfail.read
// so all four categories are returned with the seeded counts and total 5.
func testV14966CountsFiltered(t *testing.T) {
	auth := newStubAuthorizer()
	auth.grant(1,
		adminunread.PermCommentRead,
		adminunread.PermGbookRead,
		adminunread.PermPlayFailRead,
	)
	api := newAPIWithStore(seedStore(), auth, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/unread", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%+v)", env.Code, env)
	}
	counts, total := countsPayload(t, env)
	if total != 5 {
		t.Fatalf("total = %d, want 5 (counts %v)", total, counts)
	}
	want := map[string]int{"comment": 2, "gbook": 1, "report": 1, "playfail": 1}
	for k, v := range want {
		if counts[k] != v {
			t.Fatalf("counts[%q] = %d, want %d (counts %v)", k, counts[k], v, counts)
		}
	}
}

// testV14966EmptyCountsObject verifies an admin with no visible category gets
// counts={} (a JSON object, not []/null) and total 0.
func testV14966EmptyCountsObject(t *testing.T) {
	auth := newStubAuthorizer() // grants nothing
	api := newAPIWithStore(seedStore(), auth, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/unread", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	counts, total := countsPayload(t, env)
	if total != 0 {
		t.Fatalf("total = %d, want 0 (counts %v)", total, counts)
	}
	if len(counts) != 0 {
		t.Fatalf("counts = %v, want empty object", counts)
	}
	// The raw data must carry an object, not an array: {"counts":{}}.
	var raw struct {
		Counts json.RawMessage `json:"counts"`
	}
	if err := json.Unmarshal(env.Data, &raw); err != nil {
		t.Fatalf("decode raw data: %v", err)
	}
	if len(raw.Counts) == 0 || raw.Counts[0] != '{' {
		t.Fatalf("counts raw = %q, want a JSON object", string(raw.Counts))
	}
}

// testV14966QueryParamRejected verifies any query key (even with no value)
// returns 422 validation_failed, before the identity gate.
func testV14966QueryParamRejected(t *testing.T) {
	auth := newStubAuthorizer()
	api := newAPI(auth, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/unread?foo=1", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", got)
	}
}

// testV14966MissingIdentity verifies a request with no admin identity returns
// 401 unauthorized.
func testV14966MissingIdentity(t *testing.T) {
	auth := newStubAuthorizer()
	api := newAPI(auth, 0) // id 0 = no identity
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/unread", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "unauthorized" {
		t.Fatalf("error = %q, want unauthorized", got)
	}
}

// ——— V15009 · POST /admin/unread/read ———

// testV15009MarkRead verifies marking the comment category read advances the
// cursor and returns the fresh counts (comment drops 2→0, total 5→3).
func testV15009MarkRead(t *testing.T) {
	auth := newStubAuthorizer()
	auth.grant(1,
		adminunread.PermCommentRead,
		adminunread.PermGbookRead,
		adminunread.PermPlayFailRead,
	)
	api := newAPIWithStore(seedStore(), auth, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/unread/read", `{"kind":"comment"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	counts, total := countsPayload(t, env)
	if total != 3 {
		t.Fatalf("total = %d, want 3 (counts %v)", total, counts)
	}
	if counts["comment"] != 0 {
		t.Fatalf("comment = %d, want 0 after mark-read (counts %v)", counts["comment"], counts)
	}
	if counts["gbook"] != 1 || counts["report"] != 1 || counts["playfail"] != 1 {
		t.Fatalf("other counts changed: %v", counts)
	}
}

// testV15009KindNotInKinds verifies a kind outside KINDS returns 422
// validation_failed (authoritative contract; the service and openapi both keep
// the enum check as 422, not 403).
func testV15009KindNotInKinds(t *testing.T) {
	auth := newStubAuthorizer()
	auth.grant(1, adminunread.PermCommentRead)
	api := newAPI(auth, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/unread/read", `{"kind":"bogus"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", got)
	}
}

// testV15009KindNotString verifies a non-string kind value returns 422.
func testV15009KindNotString(t *testing.T) {
	auth := newStubAuthorizer()
	api := newAPI(auth, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/unread/read", `{"kind":123}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", got)
	}
}

// testV15009ExtraKey verifies an unknown key alongside kind returns 422 (v11
// array_keys === ['kind']).
func testV15009ExtraKey(t *testing.T) {
	auth := newStubAuthorizer()
	api := newAPI(auth, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/unread/read", `{"kind":"comment","extra":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", got)
	}
}

// testV15009EmptyBody verifies an empty body returns 422 (kind is required).
func testV15009EmptyBody(t *testing.T) {
	auth := newStubAuthorizer()
	api := newAPI(auth, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/unread/read", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", got)
	}
}

// testV15009NoPermission verifies a valid kind for which the admin holds no
// permission returns 403 forbidden.
func testV15009NoPermission(t *testing.T) {
	auth := newStubAuthorizer()
	auth.grant(1, adminunread.PermCommentRead) // comment only, no playfail
	api := newAPI(auth, 1)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/unread/read", `{"kind":"playfail"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "forbidden" {
		t.Fatalf("error = %q, want forbidden", got)
	}
}

// testV15009MissingIdentity verifies a valid kind with no admin identity
// returns 401 unauthorized (identity gate runs before the permission check).
func testV15009MissingIdentity(t *testing.T) {
	auth := newStubAuthorizer()
	api := newAPI(auth, 0)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/unread/read", `{"kind":"comment"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "unauthorized" {
		t.Fatalf("error = %q, want unauthorized", got)
	}
}

// testV15009NilAuthorizer verifies default deny with a nil authorizer: Counts
// is an empty object and MarkRead is 403, so a mis-wired adapter never reads or
// writes the store.
func testV15009NilAuthorizer(t *testing.T) {
	api := NewApi(seedStore(), nil, adminIDFunc(func(*gin.Context) int64 { return 1 }))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/unread", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	counts, total := countsPayload(t, env)
	if total != 0 || len(counts) != 0 {
		t.Fatalf("GET counts = %v total = %d, want empty/0", counts, total)
	}

	w, env = do(t, r, http.MethodPost, "/admin/unread/read", `{"kind":"comment"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("POST status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "forbidden" {
		t.Fatalf("error = %q, want forbidden", got)
	}
}

// testV15009BrokenAuthorizer verifies a broken permission lookup fails closed
// at the HTTP boundary: MarkRead → 403 forbidden (the service folds any non-nil
// Assert result into ErrForbidden), never 500 and never a write.
func testV15009BrokenAuthorizer(t *testing.T) {
	api := NewApi(seedStore(), errorAuthorizer{}, adminIDFunc(func(*gin.Context) int64 { return 1 }))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/unread/read", `{"kind":"comment"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "forbidden" {
		t.Fatalf("error = %q, want forbidden", got)
	}
}

// testV15009StoreFailure verifies a persistence failure on the mark-read path
// maps to 500 internal_error (not a panic and not a 200).
func testV15009StoreFailure(t *testing.T) {
	auth := newStubAuthorizer()
	auth.grant(1, adminunread.PermCommentRead)
	api := NewApi(failingStore{err: errors.New("db down")}, auth, adminIDFunc(func(*gin.Context) int64 { return 1 }))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/unread/read", `{"kind":"comment"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "internal_error" {
		t.Fatalf("error = %q, want internal_error", got)
	}
}

// testCountsStoreFailure verifies a persistence failure on the counts path maps
// to 500 internal_error (not a panic and not a 200).
func testCountsStoreFailure(t *testing.T) {
	auth := newStubAuthorizer()
	auth.grant(1, adminunread.PermCommentRead)
	api := NewApi(failingStore{err: errors.New("db down")}, auth, adminIDFunc(func(*gin.Context) int64 { return 1 }))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/unread", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if got := errorCode(t, env); got != "internal_error" {
		t.Fatalf("error = %q, want internal_error", got)
	}
}

// newAPIWithStore builds an adapter over a specific store (seedStore) with the
// given authorizer and identity.
func newAPIWithStore(store adminunread.Store, auth adminunread.Authorizer, id int64) *Api {
	return NewApi(store, auth, adminIDFunc(func(*gin.Context) int64 { return id }))
}
