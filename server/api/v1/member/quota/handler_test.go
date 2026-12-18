package quota

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	svcquota "github.com/flipped-aurora/gin-vue-admin/server/service/ai/quota"
	"github.com/gin-gonic/gin"
)

// --- synthetic test doubles (no DB / cache / network) ---

// fakeService is the injectable Summary service for the adapter.
type fakeService struct {
	view svcquota.QuotaView
	err  error
	got  int64 // the userID passed to Summary (assertion hook)
}

func (f *fakeService) Summary(_ context.Context, userID int64) (svcquota.QuotaView, error) {
	f.got = userID
	return f.view, f.err
}

// fakeUserResolver is the injectable optional-login resolver for the adapter.
type fakeUserResolver struct {
	uid uint32
	ok  bool
}

func (f *fakeUserResolver) ResolveUser(*gin.Context) (uint32, bool) { return f.uid, f.ok }

func intp(n int) *int { return &n }

// newTestRouter builds a gin engine with the adapter mounted on /api and the
// given service + resolver.
func newTestRouter(svc Service, users UserResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc, users))
	return r
}

func doJSON(t *testing.T, r http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// decodeEnvelope decodes a v11 envelope response body.
func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody=%q", err, w.Body.String())
	}
	return out
}

// memberView is a canned enabled-member summary (total 5, used 2, left 3).
func memberView() svcquota.QuotaView {
	return svcquota.QuotaView{
		Enabled:   true,
		LoggedIn:  true,
		Total:     intp(5),
		Left:      intp(3),
		UsedToday: intp(2),
		ResetsAt:  "2026-12-16T00:00:00+08:00",
	}
}

// guestView is a canned guest summary (nil totals, login_required/ai_login_required).
func guestView() svcquota.QuotaView {
	return svcquota.QuotaView{
		Enabled:         true,
		LoggedIn:        false,
		LoginRequired:   true,
		AiLoginRequired: true,
		ResetsAt:        "2026-12-16T00:00:00+08:00",
	}
}

// TestD14 is the D14 domain acceptance entry for the member quota HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD14$'). It
// aggregates the trace.tsv V30769 contract (GET /api/users/me/quota, 200/422):
// the logged-in member quota view, the guest口径 (userId<=0) empty view, the
// unknown-query-key 422 rejection, and the real-service end-to-end mapping.
func TestD14(t *testing.T) {
	t.Run("V30769/member_quota_view", testV30769MemberQuotaView)
	t.Run("V30769/guest_quota_view", testV30769GuestQuotaView)
	t.Run("V30769/unknown_query_key_422", testV30769UnknownQueryKey)
	t.Run("V30769/end_to_end_real_service", testV30769EndToEnd)
}

func testV30769MemberQuotaView(t *testing.T) {
	svc := &fakeService{view: memberView()}
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	w := doJSON(t, r, http.MethodGet, QuotaPath)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	data := env["data"].(map[string]any)
	if data["logged_in"] != true || data["enabled"] != true {
		t.Fatalf("data = %v, want logged_in/enabled true", data)
	}
	// total/left/used_today are non-nil numbers for an enabled member.
	if data["total"] != float64(5) || data["used_today"] != float64(2) || data["left"] != float64(3) {
		t.Fatalf("totals = %v/%v/%v, want 5/2/3", data["total"], data["used_today"], data["left"])
	}
	if data["resets_at"] != "2026-12-16T00:00:00+08:00" {
		t.Fatalf("resets_at = %v, want next site midnight", data["resets_at"])
	}
	// The resolved member id must be passed through as userID (not a guest 0).
	if svc.got != 42 {
		t.Fatalf("Summary userID = %d, want 42", svc.got)
	}
	// The trace id is stamped on the response header and body.
	if !traceIDRe.MatchString(w.Header().Get("X-Trace-Id")) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", w.Header().Get("X-Trace-Id"))
	}
}

func testV30769GuestQuotaView(t *testing.T) {
	svc := &fakeService{view: guestView()}
	r := newTestRouter(svc, &fakeUserResolver{ok: false})

	w := doJSON(t, r, http.MethodGet, QuotaPath)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	data := env["data"].(map[string]any)
	if data["logged_in"] != false || data["login_required"] != true || data["ai_login_required"] != true {
		t.Fatalf("data = %v, want guest口径 (logged_in=false, login_required/ai_login_required)", data)
	}
	// Guest totals are JSON null.
	for _, k := range []string{"total", "left", "used_today"} {
		if v, present := data[k]; !present || v != nil {
			t.Fatalf("%s = %v, want null (guest empty quota)", k, data[k])
		}
	}
	if svc.got != 0 {
		t.Fatalf("Summary userID = %d, want 0 (guest → userId<=0 口径)", svc.got)
	}
}

func testV30769UnknownQueryKey(t *testing.T) {
	svc := &fakeService{view: memberView()}
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	for _, q := range []string{"?foo=1", "?mid=1", "?x", "?a=b&c=d"} {
		w := doJSON(t, r, http.MethodGet, QuotaPath+q)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q status = %d, want 422", q, w.Code)
		}
		env := decodeEnvelope(t, w)
		if env["error"] != codeValidationFailed {
			t.Fatalf("query %q error = %v, want validation_failed", q, env["error"])
		}
		if svc.got != 0 {
			t.Fatalf("query %q still called Summary (userID=%d), want no call", q, svc.got)
		}
	}
}

// testV30769EndToEnd wires the REAL server/service/ai/quota.Service through the
// HTTP adapter to prove the mapping is not synthetic: a member with a charged
// day reports total/left/used_today from the actual MemoryStore state.
func testV30769EndToEnd(t *testing.T) {
	store := svcquota.NewMemoryStore()
	svc := svcquota.New(store,
		func() svcquota.Config {
			return svcquota.Config{MemberQuotaEnabled: true, MemberQuotaDaily: 5}
		},
		func(int64) []int64 { return []int64{7} },
		nil,
	)
	// Charge the member 2 against the daily limit of 5.
	if _, err := svc.Charge(context.Background(), 42, "ai_image", 2, nil, nil); err != nil {
		t.Fatalf("Charge error = %v", err)
	}

	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})
	w := doJSON(t, r, http.MethodGet, QuotaPath)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	data := env["data"].(map[string]any)
	if data["enabled"] != true || data["logged_in"] != true {
		t.Fatalf("data = %v, want enabled/logged_in true", data)
	}
	if data["total"] != float64(5) || data["used_today"] != float64(2) || data["left"] != float64(3) {
		t.Fatalf("totals = %v/%v/%v, want 5/2/3 (real store state)", data["total"], data["used_today"], data["left"])
	}
	if data["resets_at"] == "" {
		t.Fatal("resets_at is empty")
	}
}

// --- non-D14 focused tests ---

func TestGuestWithNilResolver(t *testing.T) {
	svc := &fakeService{view: guestView()}
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, QuotaPath)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if svc.got != 0 {
		t.Fatalf("Summary userID = %d, want 0 (nil resolver → guest)", svc.got)
	}
}

func TestServiceError500(t *testing.T) {
	svc := &fakeService{err: errors.New("store down")}
	r := newTestRouter(svc, &fakeUserResolver{uid: 42, ok: true})

	w := doJSON(t, r, http.MethodGet, QuotaPath)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeInternalError {
		t.Fatalf("error = %v, want internal_error", env["error"])
	}
	// The underlying error text must never be echoed.
	if strings.Contains(w.Body.String(), "store down") {
		t.Fatalf("error text leaked into response: %s", w.Body.String())
	}
}

func TestNewApiNilServicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewApi(nil, …) did not panic")
		}
	}()
	NewApi(nil, nil)
}

func TestResolvedGuestUidZeroIsGuest(t *testing.T) {
	// A resolver that reports ok=true but uid=0 must still map to guest 0.
	svc := &fakeService{view: guestView()}
	r := newTestRouter(svc, &fakeUserResolver{uid: 0, ok: true})

	w := doJSON(t, r, http.MethodGet, QuotaPath)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if svc.got != 0 {
		t.Fatalf("Summary userID = %d, want 0 (uid 0 → guest)", svc.got)
	}
}
