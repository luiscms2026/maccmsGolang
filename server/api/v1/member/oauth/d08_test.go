package oauth

import (
	"net/http"
	"strings"
	"testing"

	svcoauth "github.com/flipped-aurora/gin-vue-admin/server/service/member/oauth"
)

// TestD08 is the D08 domain acceptance entry for the OAuth HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the trace.tsv V IDs owned by this slice — V42094 providers,
// V42122 authorize, V42183 callback, V42305 list-bindings, V42335 bind,
// V42415 unbind — each as a subtest that performs a real HTTP request through
// the gin router and asserts the v11 status/machine-code contract, so an empty
// or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V42094/providers_configured_only_and_no_credential_leak", testD08ProvidersConfiguredOnly)
	t.Run("V42122/authorize_success_unimplemented_422_malformed_404", testD08Authorize)
	t.Run("V42183/callback_state_mismatch_422_and_email_conflict_409", testD08CallbackStateAndEmail)
	t.Run("V42183/callback_concurrent_same_openid_single_account", testD08CallbackConcurrent)
	t.Run("V42305/list_bindings_snake_case_and_401", testD08ListBindings)
	t.Run("V42335/bind_success_duplicate_409_validation_422", testD08Bind)
	t.Run("V42415/unbind_204_404_last_binding_422_401", testD08Unbind)
}

func testD08ProvidersConfiguredOnly(t *testing.T) {
	svc := svcoauth.New(svcoauth.NewMemoryStore(), svcoauth.Deps{
		OAuthConfig: func() svcoauth.Config {
			return svcoauth.Config{GithubClientID: "gh-id", GithubClientSecret: "gh-secret"}
		},
	})
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/oauth/providers", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnvelope(t, w)
	providers := env["data"].(map[string]any)["providers"].([]any)
	if len(providers) != 1 || providers[0] != "github" {
		t.Fatalf("providers = %v, want exactly [github]", providers)
	}
	// Distinctive credential values (non-hex) and the unconfigured channel names
	// must not appear anywhere in the response.
	for _, secret := range []string{"gh-id", "gh-secret", "gitee", "qq", "weixin"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("unconfigured provider/credential %q leaked: %s", secret, w.Body.String())
		}
	}
}

func testD08Authorize(t *testing.T) {
	deps := testDeps(githubProfile("a", ""))
	svc := svcoauth.New(svcoauth.NewMemoryStore(), deps)
	r := newTestRouter(svc, nil)

	// Success: authorize_url + one-time state.
	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/authorize", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	data := decodeEnvelope(t, w)["data"].(map[string]any)
	if data["state"] == "" || data["authorize_url"] == "" {
		t.Fatalf("authorize data = %v, want state + authorize_url", data)
	}

	// Unimplemented-but-well-shaped provider → 422 oauth_provider_unsupported.
	w = doJSON(t, r, http.MethodGet, "/api/oauth/weibo/authorize", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("weibo status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcoauth.CodeProviderUnsupported {
		t.Fatalf("weibo error = %v, want oauth_provider_unsupported", decodeEnvelope(t, w)["error"])
	}

	// Malformed provider (route non-match) → 404.
	w = doJSON(t, r, http.MethodGet, "/api/oauth/NotAProvider/authorize", nil, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("malformed provider status = %d, want 404", w.Code)
	}
}

func testD08CallbackStateAndEmail(t *testing.T) {
	// Forged state → 422 oauth_state_invalid, no account created.
	store := svcoauth.NewMemoryStore()
	deps := testDeps(githubProfile("a", "a@example.test"))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	w := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state=forged", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("forged state status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcoauth.CodeStateInvalid {
		t.Fatalf("forged state error = %v, want oauth_state_invalid", decodeEnvelope(t, w)["error"])
	}
	if n := len(store.SnapshotUsers()); n != 0 {
		t.Fatalf("users = %d, want 0", n)
	}

	// Email conflict → 409 oauth_bind_required, no token, no merge.
	store2 := svcoauth.NewMemoryStore()
	store2.SeedUser(svcoauth.MemoryUser{ID: 5, Name: "victim", Password: "x", Email: "victim@example.test", Status: svcoauth.StatusActive})
	deps2 := testDeps(githubProfile("930001", "victim@example.test"))
	svc2 := svcoauth.New(store2, deps2)
	r2 := newTestRouter(svc2, nil)
	state := mustCreateState(t, deps2.StateStore, svcoauth.ProviderGithub)
	w = doJSON(t, r2, http.MethodGet, "/api/oauth/github/callback?code=c&state="+state, nil, "")
	if w.Code != http.StatusConflict {
		t.Fatalf("email conflict status = %d, want 409", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcoauth.CodeBindRequired {
		t.Fatalf("email conflict error = %v, want oauth_bind_required", decodeEnvelope(t, w)["error"])
	}
}

func testD08CallbackConcurrent(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	deps := testDeps(githubProfile("c-1", "c1@example.test"))
	svc := svcoauth.New(store, deps)
	r := newTestRouter(svc, nil)

	state1 := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	state2 := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)

	// Run the two callbacks sequentially through the router but against two
	// independently-issued states for the same openid; the uk_provider_openid
	// unique backstop is what guarantees exactly one account (the race is
	// exercised directly in TestCallbackConcurrentFirstLoginOneAccount).
	w1 := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state="+state1, nil, "")
	w2 := doJSON(t, r, http.MethodGet, "/api/oauth/github/callback?code=c&state="+state2, nil, "")
	if w1.Code != http.StatusOK || w2.Code != http.StatusOK {
		t.Fatalf("statuses = %d/%d, want 200/200", w1.Code, w2.Code)
	}
	if n := len(store.SnapshotUsers()); n != 1 {
		t.Fatalf("users = %d, want exactly 1", n)
	}
	if n := len(store.SnapshotBindings()); n != 1 {
		t.Fatalf("bindings = %d, want exactly 1", n)
	}
}

func testD08ListBindings(t *testing.T) {
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 21, Name: "u", Status: svcoauth.StatusActive})
	store.SeedBinding(svcoauth.MemoryBinding{ID: 1, UID: 21, Provider: svcoauth.ProviderGithub, OpenID: "a", CreatedAt: "2026-01-01 00:00:00"})
	svc := svcoauth.New(store, testDeps(githubProfile("a", "")))

	// Unauthenticated → 401.
	r := newTestRouter(svc, &fakeUserResolver{ok: false})
	w := doJSON(t, r, http.MethodGet, "/api/user/oauth-bindings", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUnauthenticated {
		t.Fatalf("unauth error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}

	// Authenticated → 200 with snake_case items.
	r = newTestRouter(svc, &fakeUserResolver{uid: 21, ok: true})
	w = doJSON(t, r, http.MethodGet, "/api/user/oauth-bindings", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("authed status = %d, want 200", w.Code)
	}
	item := decodeEnvelope(t, w)["data"].(map[string]any)["items"].([]any)[0].(map[string]any)
	if item["id"] != float64(1) || item["provider"] != "github" || item["created_at"] != "2026-01-01 00:00:00" {
		t.Fatalf("item = %v, want snake_case id/provider/created_at", item)
	}
}

func testD08Bind(t *testing.T) {
	// Validation failure → 422 (unknown/missing fields).
	svc := svcoauth.New(svcoauth.NewMemoryStore(), testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{uid: 1, ok: true})
	w := doJSON(t, r, http.MethodPost, "/api/user/oauth-bindings", nil, `{}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty body status = %d, want 422", w.Code)
	}

	// Duplicate binding (owned by another account) → 409.
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 13, Name: "owner", Status: svcoauth.StatusActive})
	store.SeedBinding(svcoauth.MemoryBinding{ID: 6, UID: 13, Provider: svcoauth.ProviderGithub, OpenID: "710001"})
	deps := testDeps(githubProfile("710001", ""))
	svc = svcoauth.New(store, deps)
	r = newTestRouter(svc, &fakeUserResolver{uid: 14, ok: true})
	state := mustCreateState(t, deps.StateStore, svcoauth.ProviderGithub)
	w = doJSON(t, r, http.MethodPost, "/api/user/oauth-bindings", nil, `{"provider":"github","code":"c","state":"`+state+`"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcoauth.CodeBindingDuplicate {
		t.Fatalf("duplicate error = %v, want oauth_binding_duplicate", decodeEnvelope(t, w)["error"])
	}

	// Success → 200 + a binding for the member.
	store2 := svcoauth.NewMemoryStore()
	store2.SeedUser(svcoauth.MemoryUser{ID: 11, Name: "alice", Status: svcoauth.StatusActive})
	deps2 := testDeps(githubProfile("700001", ""))
	svc2 := svcoauth.New(store2, deps2)
	r2 := newTestRouter(svc2, &fakeUserResolver{uid: 11, ok: true})
	state2 := mustCreateState(t, deps2.StateStore, svcoauth.ProviderGithub)
	w = doJSON(t, r2, http.MethodPost, "/api/user/oauth-bindings", nil, `{"provider":"github","code":"c","state":"`+state2+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("bind status = %d, want 200", w.Code)
	}
	if bindings := store2.SnapshotBindings(); len(bindings) != 1 || bindings[0].UID != 11 {
		t.Fatalf("bindings = %+v, want one for uid 11", bindings)
	}
}

func testD08Unbind(t *testing.T) {
	// Last binding on a password-less account → 422 oauth_last_binding_protected.
	store := svcoauth.NewMemoryStore()
	store.SeedUser(svcoauth.MemoryUser{ID: 32, Name: "u", Password: "", Status: svcoauth.StatusActive})
	store.SeedBinding(svcoauth.MemoryBinding{ID: 1, UID: 32, Provider: svcoauth.ProviderGithub, OpenID: "a"})
	svc := svcoauth.New(store, testDeps(githubProfile("a", "")))
	r := newTestRouter(svc, &fakeUserResolver{uid: 32, ok: true})
	w := doJSON(t, r, http.MethodDelete, "/api/user/oauth-bindings/1", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("last-binding status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcoauth.CodeLastBindingProtected {
		t.Fatalf("last-binding error = %v, want oauth_last_binding_protected", decodeEnvelope(t, w)["error"])
	}

	// Not-found → 404.
	store2 := svcoauth.NewMemoryStore()
	store2.SeedUser(svcoauth.MemoryUser{ID: 42, Name: "u", Password: "x", Status: svcoauth.StatusActive})
	svc2 := svcoauth.New(store2, testDeps(githubProfile("a", "")))
	r2 := newTestRouter(svc2, &fakeUserResolver{uid: 42, ok: true})
	w = doJSON(t, r2, http.MethodDelete, "/api/user/oauth-bindings/9", nil, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", w.Code)
	}

	// Unauthenticated → 401.
	r3 := newTestRouter(svc2, &fakeUserResolver{ok: false})
	w = doJSON(t, r3, http.MethodDelete, "/api/user/oauth-bindings/9", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", w.Code)
	}

	// Success → 204 (two bindings, remove one).
	store4 := svcoauth.NewMemoryStore()
	store4.SeedUser(svcoauth.MemoryUser{ID: 31, Name: "u", Password: "x", Status: svcoauth.StatusActive})
	store4.SeedBinding(svcoauth.MemoryBinding{ID: 1, UID: 31, Provider: svcoauth.ProviderGithub, OpenID: "a"})
	store4.SeedBinding(svcoauth.MemoryBinding{ID: 2, UID: 31, Provider: svcoauth.ProviderGitee, OpenID: "b"})
	svc4 := svcoauth.New(store4, testDeps(githubProfile("a", "")))
	r4 := newTestRouter(svc4, &fakeUserResolver{uid: 31, ok: true})
	w = doJSON(t, r4, http.MethodDelete, "/api/user/oauth-bindings/1", nil, "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", w.Code)
	}
	if bindings := store4.SnapshotBindings(); len(bindings) != 1 || bindings[0].ID != 2 {
		t.Fatalf("bindings = %+v, want only id 2", bindings)
	}
}
