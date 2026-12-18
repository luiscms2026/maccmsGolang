package password

import (
	"context"
	"net/http"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	svcpassword "github.com/flipped-aurora/gin-vue-admin/server/service/member/password"
)

// TestD08 is the D08 domain acceptance entry for the password-change HTTP
// slice (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$').
// It aggregates trace.tsv V07476 (PUT /api/user/password, bearerAuth) — the
// 200/401/422/429/503 contract and the three acceptance assertions from
// 08-member.md §A.4 (wrong old password leaves the password unchanged with the
// correct code; a successful change invalidates every token; a weak password
// is rejected with no side effect) — each as a subtest that performs a real
// HTTP request through the gin router and asserts the v11 status/machine-code
// contract, so an empty or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V07476/unauthenticated_401", testD08Unauthenticated)
	t.Run("V07476/validation_failed_422", testD08ValidationFailed)
	t.Run("V07476/wrong_old_password_422_unchanged", testD08WrongOldPassword)
	t.Run("V07476/weak_password_422_no_side_effect", testD08WeakPassword)
	t.Run("V07476/too_many_requests_429_retry_after", testD08TooManyRequests)
	t.Run("V07476/success_invalidates_all_tokens", testD08SuccessInvalidatesTokens)
	t.Run("V07476/resolver_failure_503", testD08ResolverFailure)
}

func testD08Unauthenticated(t *testing.T) {
	r := newTestRouter(&fakeService{}, &fakeResolver{ok: false})
	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}
}

func testD08ValidationFailed(t *testing.T) {
	r := newTestRouter(&fakeService{}, &fakeResolver{user: svcpassword.User{ID: 7, Password: "hash"}, ok: true})
	for _, body := range []string{`{}`, `{"old_password":"","new_password":"newpass1"}`, `{"old_password":1,"new_password":"x"}`} {
		w := doJSON(t, r, http.MethodPut, "/api/user/password", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422", body, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("body %q error = %v, want validation_failed", body, decodeEnvelope(t, w)["error"])
		}
	}
}

func testD08WrongOldPassword(t *testing.T) {
	hash := mustBcrypt(t, "oldpass1")
	pwdStore := svcpassword.NewMemoryStore()
	pwdStore.Seed(&svcpassword.User{ID: 7, Password: hash})
	svc := svcpassword.New(pwdStore, svcpassword.Deps{
		Verifier:    auth.LegacyPasswordVerifier{},
		Hasher:      fakeHasher{},
		Invalidator: &fakeInvalidator{},
		Limiter:     fakeLimiter{},
	})
	r := newTestRouter(svc, &fakeResolver{user: svcpassword.User{ID: 7, Password: hash}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"wrongpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcpassword.CodeOldPasswordIncorrect {
		t.Fatalf("error = %v, want old_password_incorrect", decodeEnvelope(t, w)["error"])
	}
	if got, _ := pwdStore.PasswordOf(7); got != hash {
		t.Fatalf("password changed on wrong old password: %q", got)
	}
}

func testD08WeakPassword(t *testing.T) {
	hash := mustBcrypt(t, "oldpass1")
	pwdStore := svcpassword.NewMemoryStore()
	pwdStore.Seed(&svcpassword.User{ID: 7, Password: hash})
	inv := &fakeInvalidator{}
	svc := svcpassword.New(pwdStore, svcpassword.Deps{
		Verifier:    auth.LegacyPasswordVerifier{},
		Hasher:      fakeHasher{},
		Invalidator: inv,
		Limiter:     fakeLimiter{},
	})
	r := newTestRouter(svc, &fakeResolver{user: svcpassword.User{ID: 7, Password: hash}, ok: true})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"abcdefgh"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcpassword.CodePasswordTooWeak {
		t.Fatalf("error = %v, want password_too_weak", decodeEnvelope(t, w)["error"])
	}
	if got, _ := pwdStore.PasswordOf(7); got != hash {
		t.Fatalf("password changed on weak new password: %q", got)
	}
	if len(inv.ids) != 0 {
		t.Fatalf("invalidator called on weak password: %v", inv.ids)
	}
}

func testD08TooManyRequests(t *testing.T) {
	r := newTestRouter(&fakeService{err: svcpassword.ErrTooManyRequests}, &fakeResolver{user: svcpassword.User{ID: 7, Password: "hash"}, ok: true})
	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcpassword.CodeTooManyRequests {
		t.Fatalf("error = %v, want too_many_requests", decodeEnvelope(t, w)["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra != "900" {
		t.Fatalf("Retry-After = %q, want 900", ra)
	}
}

func testD08SuccessInvalidatesTokens(t *testing.T) {
	hash := mustBcrypt(t, "oldpass1")

	authStore := auth.NewMemoryStore()
	tokenStore := auth.NewMemoryTokenStore()
	authSvc := auth.New(authStore, tokenStore, nil, auth.Deps{})
	authStore.Seed(&auth.User{ID: 7, Name: "alice01", Password: hash, Status: auth.StatusActive})

	ctx := context.Background()
	for _, tok := range []string{"tok-old-1", "tok-old-2"} {
		if err := tokenStore.Set(ctx, tok, 7); err != nil {
			t.Fatalf("Set(%s): %v", tok, err)
		}
		if err := tokenStore.AddToIndex(ctx, 7, tok); err != nil {
			t.Fatalf("AddToIndex(%s): %v", tok, err)
		}
	}

	pwdStore := svcpassword.NewMemoryStore()
	pwdStore.Seed(&svcpassword.User{ID: 7, Password: hash})
	pwdSvc := svcpassword.New(pwdStore, svcpassword.Deps{
		Verifier:    auth.LegacyPasswordVerifier{},
		Hasher:      fakeHasher{},
		Invalidator: authSvc,
		Limiter:     fakeLimiter{},
	})

	r := newTestRouter(pwdSvc, &memberResolver{authSvc: authSvc, token: "tok-old-1"})

	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	data, ok := decodeEnvelope(t, w)["data"].(map[string]any)
	if !ok || len(data) != 0 {
		t.Fatalf("data = %v, want empty object", decodeEnvelope(t, w)["data"])
	}
	for _, tok := range []string{"tok-old-1", "tok-old-2"} {
		if u, err := authSvc.ResolveUser(ctx, tok); err != nil || u != nil {
			t.Fatalf("ResolveUser(%s) after change = (%v, %v), want (nil, nil)", tok, u, err)
		}
	}
}

func testD08ResolverFailure(t *testing.T) {
	r := newTestRouter(&fakeService{}, &fakeResolver{err: context.Canceled})
	w := doJSON(t, r, http.MethodPut, "/api/user/password", `{"old_password":"oldpass1","new_password":"newpass1"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeDependencyUnavail {
		t.Fatalf("error = %v, want dependency_unavailable", decodeEnvelope(t, w)["error"])
	}
}
