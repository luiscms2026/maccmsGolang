package aisearchsync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/gin-gonic/gin"
)

// fakeRunner records every RunDueJobs call and returns a canned result/error.
type fakeRunner struct {
	calls  []string
	result Result
	err    error
}

func (f *fakeRunner) RunDueJobs(_ context.Context, provider string) (Result, error) {
	f.calls = append(f.calls, provider)
	return f.result, f.err
}

// fakeConfig returns a canned ext_enabled value/error and records reads.
type fakeConfig struct {
	enabled bool
	err     error
	reads   int
}

func (f *fakeConfig) ExtEnabled(_ context.Context) (bool, error) {
	f.reads++
	return f.enabled, f.err
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/admin/ai-search/sync", api.Sync)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(http.MethodPost, "/admin/ai-search/sync", nil)
	} else {
		req = httptest.NewRequest(http.MethodPost, "/admin/ai-search/sync", strings.NewReader(body))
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

func errCode(env envelope) string {
	s, _ := env.Data["error"].(string)
	return s
}

// TestSyncExtEnabledDisabledReturns422 is the V29082 negative assertion: when
// ai_search.ext_enabled is off the sync is rejected with 422
// ai_search_ext_sync_disabled and the runner is never called.
func TestSyncExtEnabledDisabledReturns422(t *testing.T) {
	runner := &fakeRunner{result: Result{Total: 1, Success: 1, Msg: "ok"}}
	api := NewApi(runner, &fakeConfig{enabled: false}, cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, `{"provider":"tmdb"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if errCode(env) != "ai_search_ext_sync_disabled" {
		t.Fatalf("expected ai_search_ext_sync_disabled, got %#v", env.Data)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner must not be called when ext_enabled=false, got %v", runner.calls)
	}
}

// TestSyncProviderTooLongReturns422 covers the over-long provider branch, using
// a multibyte string to prove the bound is character count (mb_strlen), not
// byte count.
func TestSyncProviderTooLongReturns422(t *testing.T) {
	runner := &fakeRunner{}
	api := NewApi(runner, &fakeConfig{enabled: true}, cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	// 33 Han characters: 33 runes (99 bytes) — rejected.
	over := `{"provider":"` + strings.Repeat("汉", 33) + `"}`
	w, env := do(t, r, over)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for 33-rune provider, got %d (body %s)", w.Code, w.Body.String())
	}
	if errCode(env) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", env.Data)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner must not be called on validation failure, got %v", runner.calls)
	}

	// Exactly 32 Han characters: accepted (boundary).
	ok := `{"provider":"` + strings.Repeat("汉", 32) + `"}`
	w2, _ := do(t, r, ok)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 for exactly 32-rune provider, got %d (body %s)", w2.Code, w2.Body.String())
	}
}

// TestSyncProviderNonStringReturns422 covers the non-string provider branch:
// number, bool, array, object and explicit null are all rejected 422 before the
// runner runs (v11 is_string() is false for each).
func TestSyncProviderNonStringReturns422(t *testing.T) {
	for _, body := range []string{
		`{"provider":123}`,
		`{"provider":true}`,
		`{"provider":["tmdb"]}`,
		`{"provider":{"code":"tmdb"}}`,
		`{"provider":null}`,
	} {
		t.Run(body, func(t *testing.T) {
			runner := &fakeRunner{}
			api := NewApi(runner, &fakeConfig{enabled: true}, cmsadmin.NewPointAuthorizer("*"))
			r := newRouter(api)

			w, env := do(t, r, body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("expected 422 for %s, got %d (body %s)", body, w.Code, w.Body.String())
			}
			if errCode(env) != "validation_failed" {
				t.Fatalf("expected validation_failed for %s, got %#v", body, env.Data)
			}
			if len(runner.calls) != 0 {
				t.Fatalf("runner must not be called on validation failure for %s, got %v", body, runner.calls)
			}
		})
	}
}

// TestSyncMalformedBodyReturns422 covers a non-object JSON body.
func TestSyncMalformedBodyReturns422(t *testing.T) {
	runner := &fakeRunner{}
	api := NewApi(runner, &fakeConfig{enabled: true}, cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, `[1,2,3]`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for array body, got %d (body %s)", w.Code, w.Body.String())
	}
	if errCode(env) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", env.Data)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner must not be called on malformed body, got %v", runner.calls)
	}
}

// TestSyncSuccessReturnsResultAndCallsRunnerOnce is the positive assertion: a
// valid provider returns {total, success, msg} and the runner is called exactly
// once with the trimmed provider.
func TestSyncSuccessReturnsResultAndCallsRunnerOnce(t *testing.T) {
	runner := &fakeRunner{result: Result{Total: 3, Success: 2, Msg: "ok"}}
	cfg := &fakeConfig{enabled: true}
	api := NewApi(runner, cfg, cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, `{"provider":"tmdb"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if env.Data["total"] != float64(3) || env.Data["success"] != float64(2) || env.Data["msg"] != "ok" {
		t.Fatalf("expected {total:3, success:2, msg:ok}, got %#v", env.Data)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("runner must be called exactly once, got %d calls", len(runner.calls))
	}
	if runner.calls[0] != "tmdb" {
		t.Fatalf("runner must receive the provider, got %q", runner.calls[0])
	}
}

// TestSyncProviderTrimmedBeforeRunner verifies v11 runDueJobs(trim($provider)):
// the runner receives the trimmed provider while validation happens on the
// untrimmed value.
func TestSyncProviderTrimmedBeforeRunner(t *testing.T) {
	runner := &fakeRunner{result: Result{Msg: "ok"}}
	api := NewApi(runner, &fakeConfig{enabled: true}, cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	_, env := do(t, r, `{"provider":"  tmdb  "}`)
	if env.Code != 0 {
		t.Fatalf("expected success, got %#v", env)
	}
	if len(runner.calls) != 1 || runner.calls[0] != "tmdb" {
		t.Fatalf("runner must receive trimmed provider, got %v", runner.calls)
	}
}

// TestSyncAbsentProviderRunsAll verifies an absent/empty body defaults to "" so
// the runner runs every due provider (v11 post('provider') default empty).
func TestSyncAbsentProviderRunsAll(t *testing.T) {
	for _, body := range []string{"", `{}`} {
		t.Run("body="+body, func(t *testing.T) {
			runner := &fakeRunner{result: Result{Msg: "no due jobs"}}
			api := NewApi(runner, &fakeConfig{enabled: true}, cmsadmin.NewPointAuthorizer("*"))
			r := newRouter(api)

			w, env := do(t, r, body)
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
			}
			if env.Code != 0 {
				t.Fatalf("expected code 0, got %#v", env)
			}
			if len(runner.calls) != 1 || runner.calls[0] != "" {
				t.Fatalf("runner must be called once with empty provider, got %v", runner.calls)
			}
		})
	}
}

// TestSyncDefaultDenyWithoutAuthorizer verifies default deny when no authorizer
// is wired.
func TestSyncDefaultDenyWithoutAuthorizer(t *testing.T) {
	runner := &fakeRunner{}
	api := NewApi(runner, &fakeConfig{enabled: true}, nil)
	r := newRouter(api)

	w, env := do(t, r, `{"provider":"tmdb"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without authorizer, got %d", w.Code)
	}
	if errCode(env) != "forbidden" {
		t.Fatalf("expected forbidden, got %#v", env.Data)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner must not be called on 403, got %v", runner.calls)
	}
}

// TestSyncPermissionPoints covers the config.update|config_scope.ai_search route
// spec: wildcard, config.update and config_scope.ai_search authorize; other
// points deny.
func TestSyncPermissionPoints(t *testing.T) {
	cases := []struct {
		name   string
		points []string
		want   int
	}{
		{name: "wildcard_allows", points: []string{"*"}, want: http.StatusOK},
		{name: "coarse_update_allows", points: []string{"config.update"}, want: http.StatusOK},
		{name: "scope_ai_search_allows", points: []string{"config_scope.ai_search"}, want: http.StatusOK},
		{name: "empty_deny", points: nil, want: http.StatusForbidden},
		{name: "read_denies", points: []string{"config.read"}, want: http.StatusForbidden},
		{name: "other_scope_denies", points: []string{"config_scope.ai_content"}, want: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{result: Result{Msg: "ok"}}
			api := NewApi(runner, &fakeConfig{enabled: true}, cmsadmin.NewPointAuthorizer(tc.points...))
			r := newRouter(api)

			w, _ := do(t, r, `{"provider":"tmdb"}`)
			if w.Code != tc.want {
				t.Fatalf("expected %d, got %d (body %s)", tc.want, w.Code, w.Body.String())
			}
		})
	}
}

// TestSyncRunnerErrorReturns500 maps a runner failure to 500 internal_error
// (persistence/wiring failure; v11 per-job failures are counted, not surfaced).
func TestSyncRunnerErrorReturns500(t *testing.T) {
	runner := &fakeRunner{err: errors.New("boom")}
	api := NewApi(runner, &fakeConfig{enabled: true}, cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, `{"provider":"tmdb"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d (body %s)", w.Code, w.Body.String())
	}
	if errCode(env) != "internal_error" {
		t.Fatalf("expected internal_error, got %#v", env.Data)
	}
}

// TestSyncConfigErrorReturns500 maps a config read failure to 500
// internal_error (fail closed, never proceed to the runner).
func TestSyncConfigErrorReturns500(t *testing.T) {
	runner := &fakeRunner{}
	api := NewApi(runner, &fakeConfig{err: errors.New("boom")}, cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, `{"provider":"tmdb"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d (body %s)", w.Code, w.Body.String())
	}
	if errCode(env) != "internal_error" {
		t.Fatalf("expected internal_error, got %#v", env.Data)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner must not be called when config read fails, got %v", runner.calls)
	}
}

// TestSyncNilRunnerFailsClosed verifies a nil runner surfaces as 500 rather than
// a panic or a fabricated success.
func TestSyncNilRunnerFailsClosed(t *testing.T) {
	api := NewApi(nil, &fakeConfig{enabled: true}, cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, `{"provider":"tmdb"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 with nil runner, got %d", w.Code)
	}
	if errCode(env) != "internal_error" {
		t.Fatalf("expected internal_error, got %#v", env.Data)
	}
}
