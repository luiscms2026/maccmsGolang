package profile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profileedit"
	"github.com/gin-gonic/gin"
)

// --- synthetic test doubles (no DB / cache / network) ---

// fakeResolver is the injectable bearer-auth resolver for the adapter.
type fakeResolver struct {
	user profileedit.User
	ok   bool
	err  error
}

func (f *fakeResolver) ResolveUser(*gin.Context) (profileedit.User, bool, error) {
	return f.user, f.ok, f.err
}

// newTestRouter builds a gin engine with the adapter mounted on /api.
func newTestRouter(svc Service, users UserResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc, users))
	return r
}

func doJSON(t *testing.T, r http.Handler, method, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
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

// newStoreService returns a real profileedit.Service over a memory store seeded
// with the given rows, plus the store for state assertions. The access/names
// sources are nil because UpdateProfile never touches them.
func newStoreService(seed ...profileedit.SeedUser) (*profileedit.Service, *profileedit.MemoryStore) {
	store := profileedit.NewMemoryStore(seed...)
	return profileedit.New(store, nil, nil), store
}

// --- authentication ---

func TestUpdateProfileUnauthenticated401(t *testing.T) {
	svc, _ := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old"})
	r := newTestRouter(svc, &fakeResolver{ok: false})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"nick_name":"new"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}
}

func TestUpdateProfileNilResolverDenies401(t *testing.T) {
	svc, _ := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old"})
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"nick_name":"new"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (nil resolver default deny)", w.Code)
	}
}

func TestUpdateProfileResolverError503(t *testing.T) {
	svc, _ := newStoreService()
	r := newTestRouter(svc, &fakeResolver{err: errors.New("token store down")})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"nick_name":"new"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeDependencyUnavailable {
		t.Fatalf("error = %v, want dependency_unavailable", env["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "3" {
		t.Fatalf("Retry-After = %q, want 3", ra)
	}
}

// --- request shape validation ---

func TestUpdateProfileBadBody422(t *testing.T) {
	svc, _ := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old"})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})

	cases := []string{
		`[1,2]`,       // array top-level
		`"nick"`,      // string top-level
		`123`,         // number top-level
		`true`,        // boolean top-level
		`not-json`,    // malformed
		`{} trailing`, // trailing data
		`{"nick_name":"x"} trailing`,
	}
	for _, body := range cases {
		w := doJSON(t, r, http.MethodPut, "/api/user/profile", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422", body, w.Code)
		}
		env := decodeEnvelope(t, w)
		if env["error"] != codeValidationFailed {
			t.Fatalf("body %q error = %v, want validation_failed", body, env["error"])
		}
	}
}

func TestUpdateProfileNullAndEmptyBodyNoOp200(t *testing.T) {
	svc, store := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old"})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})

	for _, body := range []string{`{}`, `null`, ``} {
		w := doJSON(t, r, http.MethodPut, "/api/user/profile", body)
		if w.Code != http.StatusOK {
			t.Fatalf("body %q status = %d, want 200 (empty operation)", body, w.Code)
		}
	}
	if got := store.Snapshot()[7].NickName; got != "old" {
		t.Fatalf("nick_name = %q after empty operation, want unchanged %q", got, "old")
	}
}

// --- service validation mapping ---

func TestUpdateProfileUnknownKey422NoSideEffect(t *testing.T) {
	svc, store := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old", QQ: "11111"})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"admin":true}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeValidationFailed {
		t.Fatalf("error = %v, want validation_failed", decodeEnvelope(t, w)["error"])
	}
	// no side effect: the row is unchanged.
	row := store.Snapshot()[7]
	if row.NickName != "old" || row.QQ != "11111" {
		t.Fatalf("row changed on unknown key: %+v", row)
	}
}

func TestUpdateProfileFieldFormat422(t *testing.T) {
	cases := map[string]string{
		"nick_name":  `{"nick_name":"` + strings.Repeat("x", 31) + `"}`, // over 30 runes
		"nick_ctrl":  `{"nick_name":"a\u0001b"}`,                        // control char
		"qq":         `{"qq":"12a45"}`,                                  // non-digit
		"qq_short":   `{"qq":"123"}`,                                    // < 5 digits
		"phone":      `{"phone":"1234"}`,                                // < 5 digits
		"phone_long": `{"phone":"` + strings.Repeat("9", 21) + `"}`,     // > 20 digits
		"email":      `{"email":"not-an-email"}`,
		"qq_num":     `{"qq":12345}`, // non-string
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			svc, store := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old"})
			r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})
			w := doJSON(t, r, http.MethodPut, "/api/user/profile", body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("body %q status = %d, want 422", body, w.Code)
			}
			if decodeEnvelope(t, w)["error"] != codeValidationFailed {
				t.Fatalf("body %q error = %v, want validation_failed", body, decodeEnvelope(t, w)["error"])
			}
			if got := store.Snapshot()[7].NickName; got != "old" {
				t.Fatalf("row changed on invalid field: nick_name = %q", got)
			}
		})
	}
}

func TestUpdateProfileBareQuestion422(t *testing.T) {
	svc, _ := newStoreService(profileedit.SeedUser{ID: 7})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"question":"who"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (bare question)", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeValidationFailed {
		t.Fatalf("error = %v, want validation_failed", decodeEnvelope(t, w)["error"])
	}
}

// --- store failure ---

func TestUpdateProfileStoreFailure503(t *testing.T) {
	svc, store := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old"})
	store.FailUpdate(errors.New("db down"))
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"nick_name":"new"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeDependencyUnavailable {
		t.Fatalf("error = %v, want dependency_unavailable", env["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "3" {
		t.Fatalf("Retry-After = %q, want 3", ra)
	}
	// The underlying error text must never be echoed.
	if strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("store error text leaked: %s", w.Body.String())
	}
	// The row is unchanged on a store failure.
	if got := store.Snapshot()[7].NickName; got != "old" {
		t.Fatalf("nick_name = %q after store failure, want %q", got, "old")
	}
}

// --- success ---

func TestUpdateProfilePartialUpdateOnlySubmittedFields(t *testing.T) {
	svc, store := newStoreService(profileedit.SeedUser{
		ID: 7, NickName: "旧昵称", QQ: "11111", Email: "old@b.com",
		Phone: "12345", Question: "q", Answer: "a",
	})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"nick_name":"新昵称"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	row := store.Snapshot()[7]
	if row.NickName != "新昵称" {
		t.Fatalf("nick_name = %q, want 新昵称", row.NickName)
	}
	// unsubmitted fields untouched.
	if row.QQ != "11111" || row.Email != "old@b.com" || row.Phone != "12345" || row.Question != "q" || row.Answer != "a" {
		t.Fatalf("unsubmitted fields changed: %+v", row)
	}
}

func TestUpdateProfileEmptyStringClearsFields(t *testing.T) {
	svc, store := newStoreService(profileedit.SeedUser{
		ID: 7, Email: "old@b.com", Phone: "12345",
	})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"email":"","phone":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	row := store.Snapshot()[7]
	if row.Email != "" || row.Phone != "" {
		t.Fatalf("email/phone not cleared: email=%q phone=%q", row.Email, row.Phone)
	}
}

func TestUpdateProfileSuccessEnvelope(t *testing.T) {
	svc, _ := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old"})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"nick_name":"新"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	// data must be an empty object {}, not null.
	data, ok := env["data"].(map[string]any)
	if !ok || len(data) != 0 {
		t.Fatalf("data = %v (%T), want empty object", env["data"], env["data"])
	}
	if tid := w.Header().Get("X-Trace-Id"); !traceIDRe.MatchString(tid) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", tid)
	}
}

func TestUpdateProfileSecurityQAPairWritten(t *testing.T) {
	svc, store := newStoreService(profileedit.SeedUser{ID: 7})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"question":"我是谁","answer":"答案"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	row := store.Snapshot()[7]
	if row.Question != "我是谁" || row.Answer != "答案" {
		t.Fatalf("question/answer = %q/%q, want 我是谁/答案", row.Question, row.Answer)
	}
}

func TestUpdateProfileServiceReceivesAuthenticatedUserID(t *testing.T) {
	// A recording service asserts the resolved member ID reaches UpdateProfile
	// (the resolver is the identity boundary; the adapter must not invent it).
	rec := &recordingService{}
	r := newTestRouter(rec, &fakeResolver{user: profileedit.User{ID: 42}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"nick_name":"x"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("UpdateProfile calls = %d, want 1", len(rec.calls))
	}
	if rec.calls[0].u.ID != 42 {
		t.Fatalf("UpdateProfile user id = %d, want 42", rec.calls[0].u.ID)
	}
	if _, ok := rec.calls[0].data["nick_name"]; !ok {
		t.Fatalf("UpdateProfile data = %v, want nick_name key", rec.calls[0].data)
	}
}

// recordingService records UpdateProfile calls and succeeds.
type recordingService struct {
	calls []struct {
		u    profileedit.User
		data map[string]any
	}
}

func (r *recordingService) UpdateProfile(_ context.Context, u profileedit.User, data map[string]any) error {
	r.calls = append(r.calls, struct {
		u    profileedit.User
		data map[string]any
	}{u: u, data: data})
	return nil
}
