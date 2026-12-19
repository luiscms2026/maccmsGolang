package profile

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profileedit"
)

// TestD08 is the D08 domain acceptance entry for the profile-edit HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates trace.tsv V07373 (PUT /api/user/profile, bearerAuth) — the
// 200/401/422/503 contract and the acceptance assertions from 08-member.md
// §A.4 (partial update writes only the submitted fields; an empty string
// clears a field; an unknown key is 422 with no side effect) plus the store
// failure negative — each as a subtest that performs a real HTTP request
// through the gin router and asserts the v11 status/machine-code contract, so
// an empty or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V07373/unauthenticated_401", testD08Unauthenticated)
	t.Run("V07373/unknown_key_422_no_side_effect", testD08UnknownKey)
	t.Run("V07373/field_format_422", testD08FieldFormat)
	t.Run("V07373/bare_question_422", testD08BareQuestion)
	t.Run("V07373/partial_update_only_submitted_fields", testD08PartialUpdate)
	t.Run("V07373/empty_string_clears_fields", testD08ClearFields)
	t.Run("V07373/empty_operation_does_not_write_store", testD08EmptyOperation)
	t.Run("V07373/store_failure_503", testD08StoreFailure)
}

func testD08Unauthenticated(t *testing.T) {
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

func testD08UnknownKey(t *testing.T) {
	svc, store := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old", QQ: "11111"})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})
	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"admin":true}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeValidationFailed {
		t.Fatalf("error = %v, want validation_failed", decodeEnvelope(t, w)["error"])
	}
	row := store.Snapshot()[7]
	if row.NickName != "old" || row.QQ != "11111" {
		t.Fatalf("row changed on unknown key: %+v", row)
	}
}

func testD08FieldFormat(t *testing.T) {
	for name, body := range map[string]string{
		"nick_over_30": `{"nick_name":"` + strings.Repeat("x", 31) + `"}`,
		"qq_non_digit": `{"qq":"12a45"}`,
		"email_bad":    `{"email":"not-an-email"}`,
		"phone_short":  `{"phone":"1234"}`,
	} {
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
				t.Fatalf("row changed on invalid field: %q", got)
			}
		})
	}
}

func testD08BareQuestion(t *testing.T) {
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

func testD08PartialUpdate(t *testing.T) {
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
	if row.QQ != "11111" || row.Email != "old@b.com" || row.Phone != "12345" || row.Question != "q" || row.Answer != "a" {
		t.Fatalf("unsubmitted fields changed: %+v", row)
	}
}

func testD08ClearFields(t *testing.T) {
	svc, store := newStoreService(profileedit.SeedUser{ID: 7, Email: "old@b.com", Phone: "12345"})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})
	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"email":"","phone":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	row := store.Snapshot()[7]
	if row.Email != "" || row.Phone != "" {
		t.Fatalf("email/phone not cleared: %q/%q", row.Email, row.Phone)
	}
}

func testD08EmptyOperation(t *testing.T) {
	// A bare question with a blank answer validates to zero attributes (the v10
	// user_info_panel always submits question + blank answer): a successful
	// no-op that must not touch the store.
	svc, store := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old"})
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})
	for _, body := range []string{`{}`, `{"question":"","answer":""}`, `null`} {
		w := doJSON(t, r, http.MethodPut, "/api/user/profile", body)
		if w.Code != http.StatusOK {
			t.Fatalf("body %q status = %d, want 200", body, w.Code)
		}
	}
	if got := store.Snapshot()[7].NickName; got != "old" {
		t.Fatalf("store written on empty operation: %q", got)
	}
}

func testD08StoreFailure(t *testing.T) {
	svc, store := newStoreService(profileedit.SeedUser{ID: 7, NickName: "old"})
	store.FailUpdate(errors.New("db down"))
	r := newTestRouter(svc, &fakeResolver{user: profileedit.User{ID: 7}, ok: true})
	w := doJSON(t, r, http.MethodPut, "/api/user/profile", `{"nick_name":"new"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeDependencyUnavailable {
		t.Fatalf("error = %v, want dependency_unavailable", decodeEnvelope(t, w)["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "3" {
		t.Fatalf("Retry-After = %q, want 3", ra)
	}
	if strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("store error text leaked: %s", w.Body.String())
	}
	if got := store.Snapshot()[7].NickName; got != "old" {
		t.Fatalf("row changed on store failure: %q", got)
	}
}
