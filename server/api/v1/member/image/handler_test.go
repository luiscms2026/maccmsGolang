package image

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	memberimage "github.com/flipped-aurora/gin-vue-admin/server/service/ai/memberimage"
	"github.com/gin-gonic/gin"
)

// fixedNow is a deterministic clock (matches the memberimage slice's own
// fixedNow in memberimage_test.go): 2026-12-16 10:30:00 UTC → 18:30:00 Asia/Shanghai.
var fixedNow = func() time.Time {
	return time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC)
}

// fixedCreatedAt is fixedNow rendered through the service's created_at pipeline
// (Y-m-d H:i:s in Asia/Shanghai → RFC 3339).
const fixedCreatedAt = "2026-12-16T18:30:00+08:00"

// --- synthetic test doubles (no DB / cache / network) ---

// fakeService is the injectable Service for the adapter.
type fakeService struct {
	createTask  memberimage.Task
	createErr   error
	showTask    memberimage.Task
	showErr     error
	statusesOut []memberimage.Task
	statusesErr error

	gotCreateUser   int64
	gotCreatePrompt string
	gotCreateThread *string
	gotShowUser     int64
	gotShowID       int64
	gotStatusesUser int64
	gotStatusesIDs  []int64
}

func (f *fakeService) Create(_ context.Context, userID int64, prompt string, threadID *string) (memberimage.Task, error) {
	f.gotCreateUser = userID
	f.gotCreatePrompt = prompt
	f.gotCreateThread = threadID
	return f.createTask, f.createErr
}

func (f *fakeService) Show(_ context.Context, userID, id int64) (memberimage.Task, error) {
	f.gotShowUser = userID
	f.gotShowID = id
	return f.showTask, f.showErr
}

func (f *fakeService) Statuses(_ context.Context, userID int64, ids []int64) ([]memberimage.Task, error) {
	f.gotStatusesUser = userID
	f.gotStatusesIDs = append([]int64(nil), ids...)
	return f.statusesOut, f.statusesErr
}

// fakeUserResolver is the injectable bearer-auth resolver.
type fakeUserResolver struct {
	uid uint32
	ok  bool
}

func (f *fakeUserResolver) ResolveUser(*gin.Context) (uint32, bool) { return f.uid, f.ok }

// newTestRouter builds a gin engine with the adapter mounted on /api.
func newTestRouter(svc Service, users UserResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc, users))
	return r
}

// newRealService builds the REAL memberimage.Service over a MemoryStore with
// the given config and a deterministic clock.
func newRealService(cfg memberimage.Config) (*memberimage.Service, *memberimage.MemoryStore) {
	store := memberimage.NewMemoryStore()
	svc := memberimage.New(store, func() memberimage.Config { return cfg })
	svc.SetNow(fixedNow)
	return svc, store
}

func doJSON(t *testing.T, r http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func doJSONBody(t *testing.T, r http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody=%q", err, w.Body.String())
	}
	return out
}

func decodeData(t *testing.T, env map[string]any) map[string]any {
	t.Helper()
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("data = %T %v, want object", env["data"], env["data"])
	}
	return data
}

// taskWith returns a canned memberimage.Task for fake-service responses.
func taskWith(id int64, status memberimage.Status) memberimage.Task {
	return memberimage.Task{ID: id, Status: status, CreatedAt: fixedCreatedAt}
}

// TestD14 is the D14 domain acceptance entry for the member image HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD14$'). It
// aggregates trace.tsv V30337 (POST /api/ai/images), V30421 (GET
// /api/ai/images/statuses) and V30464 (GET /api/ai/images/{id}) — the
// 202/401/403/404/422/429 contract plus the acceptance assertions from
// 14-ai.md §A.4 — each as a subtest that performs a real HTTP request through
// the gin router (against the real service + in-memory store for the end-to-end
// cases), so an empty or skipped run cannot masquerade as a pass.
func TestD14(t *testing.T) {
	t.Run("V30337/unauthenticated_401", testV30337Unauthenticated)
	t.Run("V30337/success_202_queued", testV30337Success)
	t.Run("V30337/disabled_403", testV30337Disabled)
	t.Run("V30337/validation_422", testV30337Validation)
	t.Run("V30337/busy_429", testV30337Busy)
	t.Run("V30337/quota_429", testV30337Quota)
	t.Run("V30337/end_to_end_real_service", testV30337EndToEnd)
	t.Run("V30421/unauthenticated_401", testV30421Unauthenticated)
	t.Run("V30421/validation_422", testV30421Validation)
	t.Run("V30421/ok_ordered_deduped", testV30421OK)
	t.Run("V30421/end_to_end_real_service", testV30421EndToEnd)
	t.Run("V30464/unauthenticated_401", testV30464Unauthenticated)
	t.Run("V30464/validation_422", testV30464Validation)
	t.Run("V30464/not_found_404", testV30464NotFound)
	t.Run("V30464/end_to_end_real_service", testV30464EndToEnd)
}

// --- V30337 · POST /api/ai/images ---

func testV30337Unauthenticated(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeUserResolver{ok: false})

	w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"x"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401, body=%s", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}
	if svc.gotCreateUser != 0 {
		t.Fatalf("Create was still called for a guest (userID=%d)", svc.gotCreateUser)
	}
}

func testV30337Success(t *testing.T) {
	svc := &fakeService{createTask: taskWith(7, memberimage.StatusQueued)}
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"一只猫","thread_id":"thr-1_2"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	data := decodeData(t, env)
	if data["id"] != float64(7) || data["status"] != "queued" {
		t.Fatalf("data = %v, want id=7 status=queued", data)
	}
	// The resolved member, prompt and thread id must be passed through verbatim.
	if svc.gotCreateUser != 42 {
		t.Fatalf("Create userID = %d, want 42", svc.gotCreateUser)
	}
	if svc.gotCreatePrompt != "一只猫" {
		t.Fatalf("Create prompt = %q, want 一只猫", svc.gotCreatePrompt)
	}
	if svc.gotCreateThread == nil || *svc.gotCreateThread != "thr-1_2" {
		t.Fatalf("Create threadID = %v, want thr-1_2", svc.gotCreateThread)
	}
	if !traceIDRe.MatchString(w.Header().Get("X-Trace-Id")) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", w.Header().Get("X-Trace-Id"))
	}
}

func testV30337Disabled(t *testing.T) {
	svc, store := newRealService(memberimage.Config{Enabled: false, PromptMax: 1000, Concurrency: 2})
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"x"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["error"] != memberimage.CodeDisabled {
		t.Fatalf("error = %v, want ai_member_image_disabled", env["error"])
	}
	// The switch is checked before anything is written: no task row, no charge.
	if store.RowCount() != 0 {
		t.Fatalf("RowCount = %d, want 0 (switch-off must not write)", store.RowCount())
	}
}

func testV30337Validation(t *testing.T) {
	svc := &fakeService{createTask: taskWith(1, memberimage.StatusQueued)}
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	bad := []string{
		``,                                  // empty body
		`{}`,                                // missing prompt
		`{"prompt":null}`,                   // prompt null
		`{"prompt":123}`,                    // prompt not a string
		`{"prompt":true}`,                   // prompt bool
		`{"prompt":["a"]}`,                  // prompt array
		`{"prompt":"ok","extra":1}`,         // unknown key
		`{"prompt":"ok","thread_id":123}`,   // thread_id not a string
		`{"prompt":"ok","thread_id":true}`,  // thread_id bool
		`{"prompt":"ok","thread_id":""}`,    // empty thread_id fails the pattern
		`{"prompt":"ok","thread_id":"a b"}`, // space fails the pattern
		`{"prompt":"ok","thread_id":"a.b"}`, // dot fails the pattern
		`not-json`,                          // malformed JSON
	}
	for i, body := range bad {
		w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body[%d] %q status = %d, want 422, resp=%s", i, body, w.Code, w.Body.String())
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("body[%d] %q error = %v, want validation_failed", i, body, decodeEnvelope(t, w)["error"])
		}
	}
	// None of the rejected bodies may reach the service.
	if svc.gotCreateUser != 0 {
		t.Fatalf("a rejected body still called Create (userID=%d)", svc.gotCreateUser)
	}

	// thread_id null is allowed (treated as absent) and passes nil through.
	w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"ok","thread_id":null}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("null thread_id status = %d, want 202, resp=%s", w.Code, w.Body.String())
	}
	if svc.gotCreateThread != nil {
		t.Fatalf("null thread_id mapped to %v, want nil", *svc.gotCreateThread)
	}
}

func testV30337Busy(t *testing.T) {
	svc, store := newRealService(memberimage.Config{Enabled: true, PromptMax: 1000, Concurrency: 1})
	// One queued task already in flight for this member.
	store.SeedImage(memberimage.Row{UserID: 42, TaskStatus: 0})
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"x"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429, body=%s", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != memberimage.CodeBusy {
		t.Fatalf("error = %v, want ai_member_image_busy", decodeEnvelope(t, w)["error"])
	}
}

func testV30337Quota(t *testing.T) {
	svc, store := newRealService(memberimage.Config{Enabled: true, PromptMax: 1000, Concurrency: 5})
	store.SetQuotaEnabled(true)
	store.SetQuotaLimit(1)
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	if w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"first"}`); w.Code != http.StatusAccepted {
		t.Fatalf("first create status = %d, want 202, body=%s", w.Code, w.Body.String())
	}
	w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"second"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("second create status = %d, want 429, body=%s", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != memberimage.CodeQuotaExceeded {
		t.Fatalf("error = %v, want ai_member_quota_exceeded", decodeEnvelope(t, w)["error"])
	}
	// Only one ledger was charged; the second create rolled back with no orphan row.
	if store.LedgerCount() != 1 {
		t.Fatalf("LedgerCount = %d, want 1", store.LedgerCount())
	}
	if store.RowCount() != 1 {
		t.Fatalf("RowCount = %d, want 1 (rejected create must not leave a row)", store.RowCount())
	}
}

func testV30337EndToEnd(t *testing.T) {
	svc, store := newRealService(memberimage.Config{Enabled: true, PromptMax: 1000, Concurrency: 2})
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"一只猫","thread_id":"thr-1"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202, body=%s", w.Code, w.Body.String())
	}
	data := decodeData(t, decodeEnvelope(t, w))
	id := int64(data["id"].(float64))
	if data["status"] != "queued" {
		t.Fatalf("status = %v, want queued", data["status"])
	}
	if data["thread_id"] != "thr-1" {
		t.Fatalf("thread_id = %v, want thr-1", data["thread_id"])
	}
	if data["created_at"] != fixedCreatedAt {
		t.Fatalf("created_at = %v, want %s", data["created_at"], fixedCreatedAt)
	}
	if data["url"] != nil || data["error"] != nil {
		t.Fatalf("url/error = %v/%v, want null for a queued task", data["url"], data["error"])
	}
	// The store holds exactly one row owned by the member with a queued status.
	if store.RowCount() != 1 {
		t.Fatalf("RowCount = %d, want 1", store.RowCount())
	}
	row := store.Snapshot(id)
	if row == nil || row.UserID != 42 || row.TaskStatus != 0 {
		t.Fatalf("stored row = %+v, want user 42, status queued(0)", row)
	}
	if row.ThreadID == nil || *row.ThreadID != "thr-1" {
		t.Fatalf("stored thread_id = %v, want thr-1", row.ThreadID)
	}
}

// --- V30421 · GET /api/ai/images/statuses ---

func testV30421Unauthenticated(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeUserResolver{ok: false})

	w := doJSON(t, r, http.MethodGet, "/api/ai/images/statuses?ids=1")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401, body=%s", w.Code, w.Body.String())
	}
	if svc.gotStatusesUser != 0 {
		t.Fatalf("Statuses was still called for a guest (userID=%d)", svc.gotStatusesUser)
	}
}

func testV30421Validation(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	bad := []string{
		"/api/ai/images/statuses",                   // missing ids
		"/api/ai/images/statuses?foo=1",             // unknown query key
		"/api/ai/images/statuses?ids=",              // empty ids
		"/api/ai/images/statuses?ids=0",             // leading zero / zero id
		"/api/ai/images/statuses?ids=1,abc",         // non-numeric id
		"/api/ai/images/statuses?ids=1,,2",          // empty element
		"/api/ai/images/statuses?ids=1&ids=2,3&x=1", // duplicate key + unknown key
	}
	for i, p := range bad {
		w := doJSON(t, r, http.MethodGet, p)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("path[%d] %q status = %d, want 422, resp=%s", i, p, w.Code, w.Body.String())
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("path[%d] %q error = %v, want validation_failed", i, p, decodeEnvelope(t, w)["error"])
		}
	}
	if svc.gotStatusesUser != 0 {
		t.Fatalf("a rejected query still called Statuses (userID=%d)", svc.gotStatusesUser)
	}
}

func testV30421OK(t *testing.T) {
	svc := &fakeService{statusesOut: []memberimage.Task{
		taskWith(3, memberimage.StatusSucceeded),
		taskWith(1, memberimage.StatusRunning),
	}}
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	// The adapter passes the raw (duplicated) ids in request order; the service
	// de-duplicates and orders (verified end-to-end below).
	w := doJSON(t, r, http.MethodGet, "/api/ai/images/statuses?ids=3,1,3,2")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if svc.gotStatusesUser != 42 {
		t.Fatalf("Statuses userID = %d, want 42", svc.gotStatusesUser)
	}
	if got := svc.gotStatusesIDs; len(got) != 4 || got[0] != 3 || got[1] != 1 || got[2] != 3 || got[3] != 2 {
		t.Fatalf("Statuses ids = %v, want [3 1 3 2] (raw pass-through, no adapter dedup)", got)
	}
	data := decodeData(t, decodeEnvelope(t, w))
	items, ok := data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %v, want 2 items", data["items"])
	}
}

func testV30421EndToEnd(t *testing.T) {
	svc, _ := newRealService(memberimage.Config{Enabled: true, PromptMax: 1000, Concurrency: 5})
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	w1 := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"a"}`)
	w2 := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"b"}`)
	id1 := int64(decodeData(t, decodeEnvelope(t, w1))["id"].(float64))
	id2 := int64(decodeData(t, decodeEnvelope(t, w2))["id"].(float64))

	// Query id2,id1,id2 (duplicate) → items ordered [id2, id1], de-duplicated.
	w := doJSON(t, r, http.MethodGet, "/api/ai/images/statuses?ids="+
		itoa(id2)+","+itoa(id1)+","+itoa(id2))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	items := decodeData(t, decodeEnvelope(t, w))["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items length = %d, want 2", len(items))
	}
	if items[0].(map[string]any)["id"] != float64(id2) || items[1].(map[string]any)["id"] != float64(id1) {
		t.Fatalf("items order = %v, want [%d %d] (request order after dedup)", items, id2, id1)
	}

	// 51 ids exceed StatusesMax → 422 via the service.
	w = doJSON(t, r, http.MethodGet, "/api/ai/images/statuses?ids="+seq(1, 51))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("51 ids status = %d, want 422, resp=%s", w.Code, w.Body.String())
	}
}

// --- V30464 · GET /api/ai/images/{id} ---

func testV30464Unauthenticated(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeUserResolver{ok: false})

	w := doJSON(t, r, http.MethodGet, "/api/ai/images/1")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401, body=%s", w.Code, w.Body.String())
	}
	if svc.gotShowUser != 0 {
		t.Fatalf("Show was still called for a guest (userID=%d)", svc.gotShowUser)
	}
}

func testV30464Validation(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	w := doJSON(t, r, http.MethodGet, "/api/ai/images/1?foo=1")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("query key status = %d, want 422, body=%s", w.Code, w.Body.String())
	}
	if svc.gotShowUser != 0 {
		t.Fatalf("a query-key rejection still called Show (userID=%d)", svc.gotShowUser)
	}
}

func testV30464NotFound(t *testing.T) {
	svc := &fakeService{showErr: memberimage.ErrNotFound}
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	// A non-numeric or non-positive id does not address any row → 404 without
	// reaching the service (v11 (int)$id → 0 → not_found).
	for _, p := range []string{"/api/ai/images/abc", "/api/ai/images/0", "/api/ai/images/-1", "/api/ai/images/1.5"} {
		w := doJSON(t, r, http.MethodGet, p)
		if w.Code != http.StatusNotFound {
			t.Fatalf("path %q status = %d, want 404, resp=%s", p, w.Code, w.Body.String())
		}
		if decodeEnvelope(t, w)["error"] != codeNotFound {
			t.Fatalf("path %q error = %v, want not_found", p, decodeEnvelope(t, w)["error"])
		}
	}
	if svc.gotShowUser != 0 {
		t.Fatalf("a non-numeric id still called Show (userID=%d)", svc.gotShowUser)
	}

	// A numeric id owned by nobody maps the service's not_found sentinel to 404.
	w := doJSON(t, r, http.MethodGet, "/api/ai/images/999")
	if w.Code != http.StatusNotFound {
		t.Fatalf("foreign id status = %d, want 404, resp=%s", w.Code, w.Body.String())
	}
	if svc.gotShowUser != 42 || svc.gotShowID != 999 {
		t.Fatalf("Show called with (%d,%d), want (42,999)", svc.gotShowUser, svc.gotShowID)
	}
}

func testV30464EndToEnd(t *testing.T) {
	svc, _ := newRealService(memberimage.Config{Enabled: true, PromptMax: 1000, Concurrency: 2})
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	wCreate := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"一只猫","thread_id":"thr-9"}`)
	id := int64(decodeData(t, decodeEnvelope(t, wCreate))["id"].(float64))

	w := doJSON(t, r, http.MethodGet, "/api/ai/images/"+itoa(id))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	data := decodeData(t, decodeEnvelope(t, w))
	if data["id"] != float64(id) || data["status"] != "queued" || data["thread_id"] != "thr-9" {
		t.Fatalf("data = %v, want id=%d status=queued thread_id=thr-9", data, id)
	}
	if data["created_at"] != fixedCreatedAt {
		t.Fatalf("created_at = %v, want %s", data["created_at"], fixedCreatedAt)
	}

	// Another member must not see this task (ownership scoping).
	r2 := newTestRouter(svc, &fakeUserResolver{uid: 43, ok: true})
	w = doJSON(t, r2, http.MethodGet, "/api/ai/images/"+itoa(id))
	if w.Code != http.StatusNotFound {
		t.Fatalf("foreign member status = %d, want 404, resp=%s", w.Code, w.Body.String())
	}
}

// --- non-D14 focused tests ---

func TestNewApiNilServicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewApi(nil, …) did not panic")
		}
	}()
	NewApi(nil, nil)
}

// TestWriteServiceErrorMapping pins each memberimage sentinel to its HTTP
// status/machine code and the generic fallback to 500 without leaking text.
func TestWriteServiceErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code int
		mc   string
	}{
		{"validation", memberimage.ErrValidation, http.StatusUnprocessableEntity, "validation_failed"},
		{"not_found", memberimage.ErrNotFound, http.StatusNotFound, "not_found"},
		{"disabled", memberimage.ErrDisabled, http.StatusForbidden, "ai_member_image_disabled"},
		{"busy", memberimage.ErrBusy, http.StatusTooManyRequests, "ai_member_image_busy"},
		{"quota", memberimage.ErrQuotaExceeded, http.StatusTooManyRequests, "ai_member_quota_exceeded"},
		{"internal", errors.New("store secret down"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeService{createErr: tc.err}
			r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

			w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"x"}`)
			if w.Code != tc.code {
				t.Fatalf("status = %d, want %d, body=%s", w.Code, tc.code, w.Body.String())
			}
			if decodeEnvelope(t, w)["error"] != tc.mc {
				t.Fatalf("error = %v, want %s", decodeEnvelope(t, w)["error"], tc.mc)
			}
			if tc.mc == "internal_error" && strings.Contains(w.Body.String(), "store secret down") {
				t.Fatalf("underlying error text leaked: %s", w.Body.String())
			}
		})
	}
}

// TestPromptOverLimit422 verifies the over-long prompt contract through the
// real service: a prompt longer than member_image_prompt_max is rejected 422
// before any write.
func TestPromptOverLimit422(t *testing.T) {
	svc, store := newRealService(memberimage.Config{Enabled: true, PromptMax: 4, Concurrency: 2})
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	// "hello" is 5 runes > 4.
	w := doJSONBody(t, r, http.MethodPost, "/api/ai/images", `{"prompt":"hello"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body=%s", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != codeValidationFailed {
		t.Fatalf("error = %v, want validation_failed", decodeEnvelope(t, w)["error"])
	}
	if store.RowCount() != 0 {
		t.Fatalf("RowCount = %d, want 0 (over-limit prompt must not write)", store.RowCount())
	}
}

func TestNilResolverDenies(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, nil)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/ai/images", `{"prompt":"x"}`},
		{http.MethodGet, "/api/ai/images/statuses?ids=1", ""},
		{http.MethodGet, "/api/ai/images/1", ""},
	} {
		var w *httptest.ResponseRecorder
		if tc.body != "" {
			w = doJSONBody(t, r, tc.method, tc.path, tc.body)
		} else {
			w = doJSON(t, r, tc.method, tc.path)
		}
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s status = %d, want 401", tc.method, tc.path, w.Code)
		}
	}
}

// helpers

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// seq renders "a,a+1,…,b" comma-separated (for the >50-ids case).
func seq(a, b int) string {
	var sb strings.Builder
	for i := a; i <= b; i++ {
		if i > a {
			sb.WriteByte(',')
		}
		sb.WriteString(strconv.Itoa(i))
	}
	return sb.String()
}
