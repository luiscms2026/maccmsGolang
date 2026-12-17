package gbook

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	svcgbook "github.com/flipped-aurora/gin-vue-admin/server/service/social/gbook"
	"github.com/gin-gonic/gin"
)

// --- synthetic dependencies (implement the exported service interfaces) ---

// passFilter lets everything through unchanged (the nil-fallback is unexported,
// so the handler test supplies its own).
type passFilter struct{}

func (passFilter) Filter(text string) svcgbook.FilterResult {
	return svcgbook.FilterResult{Allowed: true, Text: text}
}
func (passFilter) FilterGuestName(name string, _ bool) svcgbook.FilterResult {
	return svcgbook.FilterResult{Allowed: true, Text: name}
}

// rejectFilter rejects the content word-filter pass.
type rejectFilter struct{}

func (rejectFilter) Filter(text string) svcgbook.FilterResult {
	return svcgbook.FilterResult{Allowed: false, Text: text}
}
func (rejectFilter) FilterGuestName(name string, _ bool) svcgbook.FilterResult {
	return svcgbook.FilterResult{Allowed: true, Text: name}
}

// fakeLimiter records acquires/releases and can block a specific identity
// (that identity stays "cooling down").
type fakeLimiter struct {
	mu       sync.Mutex
	blocked  map[string]bool
	acquired []string
	released []string
}

func newFakeLimiter() *fakeLimiter { return &fakeLimiter{blocked: map[string]bool{}} }

func (f *fakeLimiter) block(identity string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blocked[identity] = true
}

func (f *fakeLimiter) AcquireWindow(domain, identity string, _ int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acquired = append(f.acquired, domain+":"+identity)
	if f.blocked[identity] {
		return errors.New("cooldown")
	}
	return nil
}

func (f *fakeLimiter) ReleaseWindow(domain, identity string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, domain+":"+identity)
}

func (f *fakeLimiter) acquiredCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.acquired)
}

func (f *fakeLimiter) releasedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.released)
}

// failingStore fails every Create, to prove the cooldown slot is released when
// the write fails (v11 失败归还占位).
type failingStore struct{ *svcgbook.MemoryStore }

func (failingStore) Create(context.Context, *svcgbook.Row) (*svcgbook.Row, error) {
	return nil, errors.New("db down")
}

// fixedUser resolves a fixed member identity (nil = guest).
type fixedUser struct{ viewer *svcgbook.Viewer }

func (f fixedUser) ResolveUser(*gin.Context) *svcgbook.Viewer { return f.viewer }

// fixedRetryAfter returns a fixed Retry-After value.
type fixedRetryAfter struct{ secs int }

func (f fixedRetryAfter) Seconds(context.Context, *svcgbook.Viewer, string) int { return f.secs }

// fakeCaptcha is a stub captcha verifier.
type fakeCaptcha struct {
	ok  bool
	err error
}

func (f fakeCaptcha) Verify(string, string) (bool, error) { return f.ok, f.err }

// fixedNames resolves display names from a fixed map.
type fixedNames struct{ m map[int64]string }

func (f fixedNames) ResolveNames(_ context.Context, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	for _, id := range ids {
		if n, ok := f.m[id]; ok {
			out[id] = n
		}
	}
	return out, nil
}

// stubSvc lets a test force a specific service return value/error without a
// real *svcgbook.Service.
type stubSvc struct {
	listFn  func() (*svcgbook.ListPage, error)
	storeFn func() (*svcgbook.DTO, error)
}

func (s stubSvc) List(context.Context, *svcgbook.Viewer, int64, int, int) (*svcgbook.ListPage, error) {
	if s.listFn == nil {
		return &svcgbook.ListPage{}, nil
	}
	return s.listFn()
}

func (s stubSvc) Store(context.Context, *svcgbook.Viewer, string, svcgbook.Request, *int) (*svcgbook.DTO, error) {
	if s.storeFn == nil {
		return &svcgbook.DTO{}, nil
	}
	return s.storeFn()
}

// --- setup helpers ---

func newSvc(cfg svcgbook.Config, store svcgbook.Store, words svcgbook.WordFilter, limiter svcgbook.RateLimiter, captcha svcgbook.Captcha) *svcgbook.Service {
	return svcgbook.New(store, func() svcgbook.Config { return cfg }, words, limiter, captcha)
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// do performs an HTTP request against the router and returns the recorder.
func do(t *testing.T, r *gin.Engine, method, path, body string, remoteAddr string) *httptest.ResponseRecorder {
	t.Helper()
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var e envelope
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode envelope: %v (body=%q)", err, w.Body.String())
	}
	return e
}

type rowData struct {
	ID        int64   `json:"id"`
	RID       uint32  `json:"rid"`
	UserID    int64   `json:"user_id"`
	UserName  string  `json:"user_name"`
	Content   string  `json:"content"`
	Status    int8    `json:"status"`
	Reply     string  `json:"reply"`
	RepliedAt *string `json:"replied_at"`
	CreatedAt string  `json:"created_at"`
}

type listData struct {
	Items      []rowData `json:"items"`
	Pagination struct {
		Page       int `json:"page"`
		PerPage    int `json:"per_page"`
		Total      int `json:"total"`
		TotalPages int `json:"total_pages"`
	} `json:"pagination"`
}

func decodeStoreData(t *testing.T, e envelope) rowData {
	t.Helper()
	var d rowData
	if err := json.Unmarshal(e.Data, &d); err != nil {
		t.Fatalf("decode store data: %v", err)
	}
	return d
}

func decodeListData(t *testing.T, e envelope) listData {
	t.Helper()
	var d listData
	if err := json.Unmarshal(e.Data, &d); err != nil {
		t.Fatalf("decode list data: %v", err)
	}
	return d
}

func enabledCfg() svcgbook.Config { return svcgbook.Config{Enabled: true} }

// --- V32169 / GET /api/gbook ---

// TestD11 hosts the D11 domain acceptance; V32169 (GET) and V32235 (POST) are
// the gbook public endpoints from reference/raw/trace.tsv.
func TestD11(t *testing.T) {
	t.Run("V32169", func(t *testing.T) {
		t.Run("member_sees_own_pending_others_cannot", testV32169OwnPendingVisible)
		t.Run("guest_sees_only_public", testV32169GuestOnlyPublic)
		t.Run("rid_partition", testV32169RidPartition)
		t.Run("pagination_envelope", testV32169Pagination)
		t.Run("disabled_403", testV32169Disabled)
		t.Run("unknown_query_key_422", testV32169UnknownKey)
		t.Run("invalid_page_422", testV32169InvalidPage)
		t.Run("invalid_per_page_422", testV32169InvalidPerPage)
		t.Run("negative_rid_422", testV32169NegativeRid)
		t.Run("member_name_re_resolved", testV32169MemberNameReResolved)
		t.Run("member_name_snapshot_without_resolver", testV32169MemberNameSnapshot)
	})
	t.Run("V32235", func(t *testing.T) {
		t.Run("audit_on_stores_pending", testV32235AuditOnPending)
		t.Run("audit_off_stores_visible", testV32235AuditOffVisible)
		t.Run("rid_out_of_range_normalized_to_zero", testV32235RidNormalized)
		t.Run("rid_negative_422", testV32235RidNegative)
		t.Run("rid_null_defaults_zero", testV32235RidNull)
		t.Run("rid_numeric_shapes", testV32235RidNumericShapes)
		t.Run("cooldown_failure_no_write", testV32235CooldownNoWrite)
		t.Run("cooldown_retry_after_header", testV32235CooldownRetryAfter)
		t.Run("cooldown_retry_after_omitted_without_provider", testV32235CooldownNoRetryAfter)
		t.Run("store_failure_releases_window", testV32235StoreFailureReleases)
		t.Run("disabled_403", testV32235Disabled)
		t.Run("login_required_guest_401", testV32235LoginRequired)
		t.Run("unknown_body_key_422", testV32235UnknownKey)
		t.Run("missing_content_422", testV32235MissingContent)
		t.Run("content_over_max_422", testV32235ContentOverMax)
		t.Run("word_filter_rejected_422", testV32235WordFilterRejected)
		t.Run("captcha_invalid_422", testV32235CaptchaInvalid)
		t.Run("captcha_missing_422", testV32235CaptchaMissing)
		t.Run("captcha_service_unavailable_503", testV32235CaptchaServiceUnavailable)
		t.Run("captcha_rune_length", testV32235CaptchaRuneLength)
		t.Run("captcha_over_rune_length_422", testV32235CaptchaOverRuneLength)
		t.Run("not_found_404", testV32235NotFoundMapping)
		t.Run("internal_error_500", testV32235InternalErrorMapping)
		t.Run("guest_name_default", testV32235GuestNameDefault)
		t.Run("member_name_signature", testV32235MemberSignature)
	})
}

// testV32169OwnPendingVisible is the core positive example: a logged-in member
// reads their own pending/blocked (status=0) rows, while those rows stay
// invisible to guests and to other members. Only status=1 rows are public.
func testV32169OwnPendingVisible(t *testing.T) {
	seed := []svcgbook.Row{
		{ID: 1, RID: 0, UserID: 0, Status: 1, Name: "游客甲", Content: "public1", CreatedAt: "2026-01-01 00:00:01"},
		{ID: 2, RID: 0, UserID: 7, Status: 0, Name: "爱丽丝", Content: "my pending", CreatedAt: "2026-01-01 00:00:02"},
		{ID: 3, RID: 0, UserID: 7, Status: 1, Name: "爱丽丝", Content: "my approved", CreatedAt: "2026-01-01 00:00:03"},
		{ID: 4, RID: 0, UserID: 8, Status: 0, Name: "鲍勃", Content: "other pending", CreatedAt: "2026-01-01 00:00:04"},
	}
	store := svcgbook.NewMemoryStore(seed...)
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, fixedUser{viewer: &svcgbook.Viewer{ID: 7, Name: "alice", NickName: "爱丽丝"}}, nil, nil))

	w := do(t, r, http.MethodGet, "/api/gbook", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	if e.Status != "ok" {
		t.Fatalf("envelope status = %q, want ok", e.Status)
	}
	d := decodeListData(t, e)
	if d.Pagination.Total != 3 || len(d.Items) != 3 {
		t.Fatalf("viewer 7 total/items = %d/%d, want 3/3", d.Pagination.Total, len(d.Items))
	}
	seen := map[int64]bool{}
	for _, it := range d.Items {
		seen[it.ID] = true
		if it.ID == 4 {
			t.Fatal("viewer 7 must not see another member's pending row (id=4)")
		}
	}
	for _, id := range []int64{1, 2, 3} {
		if !seen[id] {
			t.Fatalf("viewer 7 did not see expected row id=%d", id)
		}
	}

	// A different member must not see user 7's pending row.
	r8 := newRouter(NewApi(svc, fixedUser{viewer: &svcgbook.Viewer{ID: 8, Name: "bob"}}, nil, nil))
	w8 := do(t, r8, http.MethodGet, "/api/gbook", "", "")
	d8 := decodeListData(t, decodeEnvelope(t, w8))
	for _, it := range d8.Items {
		if it.ID == 2 {
			t.Fatal("viewer 8 must not see user 7's pending row (id=2)")
		}
	}
}

func testV32169GuestOnlyPublic(t *testing.T) {
	seed := []svcgbook.Row{
		{ID: 1, RID: 0, UserID: 0, Status: 1, Name: "a", Content: "public", CreatedAt: "2026-01-01 00:00:01"},
		{ID: 2, RID: 0, UserID: 7, Status: 0, Name: "b", Content: "pending", CreatedAt: "2026-01-01 00:00:02"},
	}
	store := svcgbook.NewMemoryStore(seed...)
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil)) // nil resolver = guest

	w := do(t, r, http.MethodGet, "/api/gbook", "", "")
	e := decodeEnvelope(t, w)
	d := decodeListData(t, e)
	if d.Pagination.Total != 1 || len(d.Items) != 1 || d.Items[0].ID != 1 {
		t.Fatalf("guest list = %+v, want only the public row (id=1)", d)
	}
	if d.Items[0].Status != 1 {
		t.Fatalf("guest saw non-approved row status=%d", d.Items[0].Status)
	}
}

func testV32169RidPartition(t *testing.T) {
	seed := []svcgbook.Row{
		{ID: 1, RID: 0, UserID: 0, Status: 1, Name: "a", Content: "p0", CreatedAt: "2026-01-01 00:00:01"},
		{ID: 2, RID: 1001, UserID: 0, Status: 1, Name: "b", Content: "p1001", CreatedAt: "2026-01-01 00:00:02"},
	}
	store := svcgbook.NewMemoryStore(seed...)
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodGet, "/api/gbook?rid=1001", "", "")
	d := decodeListData(t, decodeEnvelope(t, w))
	if d.Pagination.Total != 1 || len(d.Items) != 1 || d.Items[0].ID != 2 {
		t.Fatalf("rid=1001 list = %+v, want only row 2", d)
	}
}

func testV32169Pagination(t *testing.T) {
	seed := []svcgbook.Row{
		{ID: 1, RID: 0, UserID: 0, Status: 1, Name: "a", Content: "c1", CreatedAt: "2026-01-01 00:00:01"},
		{ID: 2, RID: 0, UserID: 0, Status: 1, Name: "b", Content: "c2", CreatedAt: "2026-01-01 00:00:02"},
		{ID: 3, RID: 0, UserID: 0, Status: 1, Name: "c", Content: "c3", CreatedAt: "2026-01-01 00:00:03"},
	}
	store := svcgbook.NewMemoryStore(seed...)
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodGet, "/api/gbook?page=2&per_page=2", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	e := decodeEnvelope(t, w)
	d := decodeListData(t, e)
	if d.Pagination.Page != 2 || d.Pagination.PerPage != 2 || d.Pagination.Total != 3 || d.Pagination.TotalPages != 2 {
		t.Fatalf("pagination = %+v", d.Pagination)
	}
	if len(d.Items) != 1 || d.Items[0].ID != 1 {
		t.Fatalf("page 2 items = %+v, want [row 1]", d.Items)
	}
}

func testV32169Disabled(t *testing.T) {
	svc := newSvc(svcgbook.Config{}, svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	w := do(t, r, http.MethodGet, "/api/gbook", "", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	e := decodeEnvelope(t, w)
	if e.Error != "gbook_disabled" {
		t.Fatalf("error = %q, want gbook_disabled", e.Error)
	}
}

func testV32169UnknownKey(t *testing.T) {
	svc := newSvc(enabledCfg(), svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	w := do(t, r, http.MethodGet, "/api/gbook?foo=1", "", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", e.Error)
	}
}

func testV32169InvalidPage(t *testing.T) {
	svc := newSvc(enabledCfg(), svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	for _, q := range []string{"page=0", "page=-1", "page=abc", "page=1000000001"} {
		w := do(t, r, http.MethodGet, "/api/gbook?"+q, "", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %s: status = %d, want 422", q, w.Code)
		}
	}
}

func testV32169InvalidPerPage(t *testing.T) {
	svc := newSvc(enabledCfg(), svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	for _, q := range []string{"per_page=0", "per_page=101", "per_page=xyz"} {
		w := do(t, r, http.MethodGet, "/api/gbook?"+q, "", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %s: status = %d, want 422", q, w.Code)
		}
	}
}

func testV32169NegativeRid(t *testing.T) {
	svc := newSvc(enabledCfg(), svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	w := do(t, r, http.MethodGet, "/api/gbook?rid=-1", "", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", e.Error)
	}
}

// testV32169MemberNameReResolved proves the injected UserNameResolver overrides
// the stored snapshot with the current display name (v11 resolveUserNames).
func testV32169MemberNameReResolved(t *testing.T) {
	seed := []svcgbook.Row{
		{ID: 1, RID: 0, UserID: 7, Status: 1, Name: "旧昵称", Content: "hi", CreatedAt: "2026-01-01 00:00:01"},
	}
	store := svcgbook.NewMemoryStore(seed...)
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, fixedNames{m: map[int64]string{7: "新昵称"}}))

	w := do(t, r, http.MethodGet, "/api/gbook", "", "")
	d := decodeListData(t, decodeEnvelope(t, w))
	if len(d.Items) != 1 || d.Items[0].UserName != "新昵称" {
		t.Fatalf("items = %+v, want user_name 新昵称", d.Items)
	}
}

// testV32169MemberNameSnapshot proves the snapshot stays when no resolver is
// wired (the component-level default).
func testV32169MemberNameSnapshot(t *testing.T) {
	seed := []svcgbook.Row{
		{ID: 1, RID: 0, UserID: 7, Status: 1, Name: "旧昵称", Content: "hi", CreatedAt: "2026-01-01 00:00:01"},
	}
	store := svcgbook.NewMemoryStore(seed...)
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodGet, "/api/gbook", "", "")
	d := decodeListData(t, decodeEnvelope(t, w))
	if len(d.Items) != 1 || d.Items[0].UserName != "旧昵称" {
		t.Fatalf("items = %+v, want snapshot 旧昵称", d.Items)
	}
}

// --- V32235 / POST /api/gbook ---

func testV32235AuditOnPending(t *testing.T) {
	cfg := enabledCfg()
	cfg.Audit = true
	store := svcgbook.NewMemoryStore()
	svc := newSvc(cfg, store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, fixedUser{viewer: &svcgbook.Viewer{ID: 7, Name: "alice"}}, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"你好"}`, "1.2.3.4:5678")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	d := decodeStoreData(t, decodeEnvelope(t, w))
	if d.Status != 0 {
		t.Fatalf("response status = %d, want 0 (pending)", d.Status)
	}
	if rows := store.Snapshot(); len(rows) != 1 || rows[0].Status != 0 {
		t.Fatalf("stored rows = %+v, want one pending row", rows)
	}
}

func testV32235AuditOffVisible(t *testing.T) {
	cfg := enabledCfg() // Audit=false
	store := svcgbook.NewMemoryStore()
	svc := newSvc(cfg, store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"hi"}`, "1.2.3.4:5678")
	d := decodeStoreData(t, decodeEnvelope(t, w))
	if d.Status != 1 {
		t.Fatalf("status = %d, want 1 (visible)", d.Status)
	}
	if rows := store.Snapshot(); len(rows) != 1 || rows[0].Status != 1 {
		t.Fatalf("stored rows = %+v, want one visible row", rows)
	}
}

// testV32235RidNormalized is the negative example: an out-of-range rid (beyond
// RidMax) is normalized to 0 on submit, never a 500 / out-of-range write.
func testV32235RidNormalized(t *testing.T) {
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	// 4294967296 = RidMax + 1, still a valid non-negative integer that passes
	// the shape check but must be normalized to 0 by the service.
	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x","rid":4294967296}`, "1.2.3.4:5678")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	d := decodeStoreData(t, decodeEnvelope(t, w))
	if d.RID != 0 {
		t.Fatalf("response rid = %d, want 0", d.RID)
	}
	if rows := store.Snapshot(); len(rows) != 1 || rows[0].RID != 0 {
		t.Fatalf("stored rows = %+v, want rid normalized to 0", rows)
	}
}

func testV32235RidNegative(t *testing.T) {
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x","rid":-1}`, "1.2.3.4:5678")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", e.Error)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("rejected submit must not write")
	}
}

// testV32235RidNull proves `rid:null` skips the rule and is cast to 0 (v11
// (int)null), rather than being rejected as a shape failure.
func testV32235RidNull(t *testing.T) {
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x","rid":null}`, "1.2.3.4:5678")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	d := decodeStoreData(t, decodeEnvelope(t, w))
	if d.RID != 0 {
		t.Fatalf("response rid = %d, want 0", d.RID)
	}
	if rows := store.Snapshot(); len(rows) != 1 || rows[0].RID != 0 {
		t.Fatalf("stored rows = %+v, want rid 0", rows)
	}
}

// testV32235RidNumericShapes proves the `integer` rule accepts PHP-numeric
// shapes (leading zero, exponent, fraction) and truncates like PHP (int).
func testV32235RidNumericShapes(t *testing.T) {
	cases := []struct {
		body string
		want uint32
	}{
		{`{"content":"x","rid":"01"}`, 1},
		{`{"content":"x","rid":"1e3"}`, 1000},
		{`{"content":"x","rid":1.0}`, 1},
		{`{"content":"x","rid":"1.5"}`, 1},
	}
	for _, c := range cases {
		store := svcgbook.NewMemoryStore()
		svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
		r := newRouter(NewApi(svc, nil, nil, nil))

		w := do(t, r, http.MethodPost, "/api/gbook", c.body, "1.2.3.4:5678")
		if w.Code != http.StatusOK {
			t.Fatalf("body %s: status = %d, want 200 (body=%s)", c.body, w.Code, w.Body.String())
		}
		d := decodeStoreData(t, decodeEnvelope(t, w))
		if d.RID != c.want {
			t.Fatalf("body %s: rid = %d, want %d", c.body, d.RID, c.want)
		}
	}
}

// testV32235CooldownNoWrite is the negative example: a cooldown-blocked submit
// returns 429 and performs no write (冷却失败不落库).
func testV32235CooldownNoWrite(t *testing.T) {
	limiter := newFakeLimiter()
	limiter.block("ip:1.2.3.4")
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, limiter, nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "too_many_requests" {
		t.Fatalf("error = %q, want too_many_requests", e.Error)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("cooldown-blocked submit must not persist (冷却失败不落库)")
	}
	if limiter.acquiredCount() != 1 {
		t.Fatalf("acquire count = %d, want 1", limiter.acquiredCount())
	}
}

// testV32235CooldownRetryAfter proves the 429 carries the injected Retry-After
// header (the v11 contract `(int) Retry-After > 0`).
func testV32235CooldownRetryAfter(t *testing.T) {
	limiter := newFakeLimiter()
	limiter.block("ip:1.2.3.4")
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, limiter, nil)
	r := newRouter(NewApi(svc, nil, fixedRetryAfter{secs: 42}, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "42" {
		t.Fatalf("Retry-After = %q, want 42", got)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("cooldown-blocked submit must not persist")
	}
}

// testV32235CooldownNoRetryAfter proves the header is omitted (not fabricated)
// when no RetryAfter provider is wired.
func testV32235CooldownNoRetryAfter(t *testing.T) {
	limiter := newFakeLimiter()
	limiter.block("ip:1.2.3.4")
	svc := newSvc(enabledCfg(), svcgbook.NewMemoryStore(), passFilter{}, limiter, nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "" {
		t.Fatalf("Retry-After = %q, want empty (not fabricated)", got)
	}
}

// testV32235StoreFailureReleases proves the cooldown slot is returned when the
// write fails (失败归还占位).
func testV32235StoreFailureReleases(t *testing.T) {
	limiter := newFakeLimiter()
	store := &failingStore{MemoryStore: svcgbook.NewMemoryStore()}
	svc := newSvc(enabledCfg(), store, passFilter{}, limiter, nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (store failure)", w.Code)
	}
	if limiter.acquiredCount() != 1 || limiter.releasedCount() != 1 {
		t.Fatalf("acquire/release = %d/%d, want 1/1", limiter.acquiredCount(), limiter.releasedCount())
	}
	if got := w.Header().Get("Retry-After"); got != "" {
		t.Fatalf("Retry-After = %q, want empty on non-429", got)
	}
}

func testV32235Disabled(t *testing.T) {
	svc := newSvc(svcgbook.Config{}, svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "gbook_disabled" {
		t.Fatalf("error = %q, want gbook_disabled", e.Error)
	}
}

func testV32235LoginRequired(t *testing.T) {
	cfg := enabledCfg()
	cfg.Login = true
	svc := newSvc(cfg, svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil)) // guest

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "unauthenticated" {
		t.Fatalf("error = %q, want unauthenticated", e.Error)
	}
}

func testV32235UnknownKey(t *testing.T) {
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x","extra":1}`, "1.2.3.4:5678")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("rejected submit must not write")
	}
}

func testV32235MissingContent(t *testing.T) {
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	for _, body := range []string{`{}`, `{"name":"n"}`, `{"content":null}`} {
		w := do(t, r, http.MethodPost, "/api/gbook", body, "1.2.3.4:5678")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s: status = %d, want 422", body, w.Code)
		}
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("rejected submit must not write")
	}
}

func testV32235ContentOverMax(t *testing.T) {
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	body := `{"content":"` + strings.Repeat("a", 1001) + `"}`
	w := do(t, r, http.MethodPost, "/api/gbook", body, "1.2.3.4:5678")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("rejected submit must not write")
	}
}

func testV32235WordFilterRejected(t *testing.T) {
	limiter := newFakeLimiter()
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, rejectFilter{}, limiter, nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"广告"}`, "1.2.3.4:5678")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "word_filter_rejected" {
		t.Fatalf("error = %q, want word_filter_rejected", e.Error)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("filter-rejected submit must not persist")
	}
	if limiter.releasedCount() != 1 {
		t.Fatalf("release count = %d, want 1 (filter reject returns the slot)", limiter.releasedCount())
	}
}

func testV32235CaptchaInvalid(t *testing.T) {
	cfg := enabledCfg()
	cfg.Verify = true
	store := svcgbook.NewMemoryStore()
	svc := newSvc(cfg, store, passFilter{}, newFakeLimiter(), fakeCaptcha{ok: false})
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x","captcha_id":"id","captcha_code":"code"}`, "1.2.3.4:5678")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "captcha_invalid" {
		t.Fatalf("error = %q, want captcha_invalid", e.Error)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("captcha-invalid submit must not write")
	}
}

func testV32235CaptchaMissing(t *testing.T) {
	cfg := enabledCfg()
	cfg.Verify = true
	svc := newSvc(cfg, svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), fakeCaptcha{ok: true})
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "captcha_invalid" {
		t.Fatalf("error = %q, want captcha_invalid", e.Error)
	}
}

func testV32235CaptchaServiceUnavailable(t *testing.T) {
	cfg := enabledCfg()
	cfg.Verify = true
	store := svcgbook.NewMemoryStore()
	svc := newSvc(cfg, store, passFilter{}, newFakeLimiter(), fakeCaptcha{ok: false, err: errors.New("down")})
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x","captcha_id":"id","captcha_code":"code"}`, "1.2.3.4:5678")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "captcha_service_unavailable" {
		t.Fatalf("error = %q, want captcha_service_unavailable", e.Error)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("captcha-unavailable submit must not write")
	}
}

// testV32235CaptchaRuneLength proves the captcha_id shape cap counts runes
// (mb_strlen), not bytes: 33 CJK runes = 99 bytes, within the 64-rune cap.
func testV32235CaptchaRuneLength(t *testing.T) {
	svc := newSvc(enabledCfg(), svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	body := `{"content":"x","captcha_id":"` + strings.Repeat("字", 33) + `"}`
	w := do(t, r, http.MethodPost, "/api/gbook", body, "1.2.3.4:5678")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (rune-counted captcha_id shape)", w.Code)
	}
}

// testV32235CaptchaOverRuneLength proves >64 runes is rejected.
func testV32235CaptchaOverRuneLength(t *testing.T) {
	svc := newSvc(enabledCfg(), svcgbook.NewMemoryStore(), passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))
	body := `{"content":"x","captcha_id":"` + strings.Repeat("字", 65) + `"}`
	w := do(t, r, http.MethodPost, "/api/gbook", body, "1.2.3.4:5678")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

// testV32235NotFoundMapping proves a not_found sentinel maps to 404 (the public
// endpoints never produce it, but the mapping is part of the adapter contract).
func testV32235NotFoundMapping(t *testing.T) {
	svc := stubSvc{storeFn: func() (*svcgbook.DTO, error) { return nil, svcgbook.ErrNotFound }}
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if e := decodeEnvelope(t, w); e.Error != "not_found" {
		t.Fatalf("error = %q, want not_found", e.Error)
	}
}

// testV32235InternalErrorMapping proves an unknown error maps to 500
// internal_error with a generic message (no internal text leaked).
func testV32235InternalErrorMapping(t *testing.T) {
	svc := stubSvc{storeFn: func() (*svcgbook.DTO, error) { return nil, errors.New("secret internal detail") }}
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	e := decodeEnvelope(t, w)
	if e.Error != "internal_error" {
		t.Fatalf("error = %q, want internal_error", e.Error)
	}
	if strings.Contains(w.Body.String(), "secret internal detail") {
		t.Fatal("response must not leak the internal error text")
	}
}

func testV32235GuestNameDefault(t *testing.T) {
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, nil, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"hi"}`, "1.2.3.4:5678")
	d := decodeStoreData(t, decodeEnvelope(t, w))
	if d.UserName != "游客" {
		t.Fatalf("user_name = %q, want 游客", d.UserName)
	}
	if rows := store.Snapshot(); len(rows) != 1 || rows[0].Name != "游客" {
		t.Fatalf("stored rows = %+v, want guest default name", rows)
	}
}

func testV32235MemberSignature(t *testing.T) {
	store := svcgbook.NewMemoryStore()
	svc := newSvc(enabledCfg(), store, passFilter{}, newFakeLimiter(), nil)
	r := newRouter(NewApi(svc, fixedUser{viewer: &svcgbook.Viewer{ID: 5, Name: "alice", NickName: "爱丽丝"}}, nil, nil))

	w := do(t, r, http.MethodPost, "/api/gbook", `{"content":"x"}`, "1.2.3.4:5678")
	d := decodeStoreData(t, decodeEnvelope(t, w))
	if d.UserID != 5 || d.UserName != "爱丽丝" {
		t.Fatalf("store dto = %+v, want user_id 5 / user_name 爱丽丝", d)
	}
	if rows := store.Snapshot(); len(rows) != 1 || rows[0].Name != "爱丽丝" || rows[0].UserID != 5 {
		t.Fatalf("stored rows = %+v, want member signature", rows)
	}
}

// TestErrorMapping locks the status/message mapping for every machine code,
// including not_found and the unknown→internal_error fallback (which the public
// endpoints never emit but the adapter must still map correctly).
func TestErrorMapping(t *testing.T) {
	cases := []struct {
		code   string
		status int
	}{
		{svcgbook.CodeGbookDisabled, http.StatusForbidden},
		{svcgbook.CodeValidationFailed, http.StatusUnprocessableEntity},
		{svcgbook.CodeUnauthenticated, http.StatusUnauthorized},
		{svcgbook.CodeWordFilterRejected, http.StatusUnprocessableEntity},
		{svcgbook.CodeTooManyRequests, http.StatusTooManyRequests},
		{svcgbook.CodeCaptchaInvalid, http.StatusUnprocessableEntity},
		{svcgbook.CodeCaptchaServiceUnavailable, http.StatusServiceUnavailable},
		{svcgbook.CodeNotFound, http.StatusNotFound},
		{"some_unknown_code", http.StatusInternalServerError},
	}
	for _, c := range cases {
		if got := statusFor(c.code); got != c.status {
			t.Errorf("statusFor(%q) = %d, want %d", c.code, got, c.status)
		}
		if got := messageFor(c.code); got == "" {
			t.Errorf("messageFor(%q) = empty", c.code)
		}
	}
}
