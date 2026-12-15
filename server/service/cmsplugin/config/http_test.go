package config

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type httpEnvelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func configRouter(api *API) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/plugins/:slug/config", api.GetConfig)
	r.PUT("/admin/plugins/:slug/config", api.UpdateConfig)
	return r
}

func configRequest(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, httpEnvelope) {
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
	var env httpEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func assertConfigError(t *testing.T, w *httptest.ResponseRecorder, env httpEnvelope, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("HTTP status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	if env.Code != 7 {
		t.Fatalf("envelope code = %d, want 7", env.Code)
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode error data %q: %v", env.Data, err)
	}
	if data["error"] != code {
		t.Fatalf("machine code = %#v, want %q", data["error"], code)
	}
}

func newHTTPHarness(fields []Field) (*Service, *MemoryStore, *spyInvalidator) {
	schema := NewSchema()
	schema.Register("demo", fields...)
	store := NewMemoryStore()
	spy := &spyInvalidator{}
	svc := New(schema, store, WithCacheInvalidator(spy))
	return svc, store, spy
}

func TestHTTPDefaultDenyAndPermissions(t *testing.T) {
	fields := []Field{{Key: "title", Type: TypeString, Default: ""}}
	svc, store, spy := newHTTPHarness(fields)

	// nil authorizer: read and write both denied with no side effect.
	r := configRouter(NewAPI(svc, nil))
	w, env := configRequest(t, r, http.MethodGet, "/admin/plugins/demo/config", "")
	assertConfigError(t, w, env, http.StatusForbidden, "forbidden")
	w, env = configRequest(t, r, http.MethodPut, "/admin/plugins/demo/config", `{"title":"x"}`)
	assertConfigError(t, w, env, http.StatusForbidden, "forbidden")
	if _, ok := store.GetRaw(Scope("demo"), "title"); ok || spy.calls != 0 {
		t.Fatalf("denied requests must not write or invalidate: wrote=%v calls=%d", ok, spy.calls)
	}

	// plugin.read allows GET only.
	r = configRouter(NewAPI(svc, NewPointAuthorizer(PointRead)))
	w, _ = configRequest(t, r, http.MethodGet, "/admin/plugins/demo/config", "")
	if w.Code != http.StatusOK {
		t.Fatalf("plugin.read GET status = %d, want 200", w.Code)
	}
	w, env = configRequest(t, r, http.MethodPut, "/admin/plugins/demo/config", `{"title":"x"}`)
	assertConfigError(t, w, env, http.StatusForbidden, "forbidden")

	// plugin.config allows PUT only.
	r = configRouter(NewAPI(svc, NewPointAuthorizer(PointConfig)))
	w, env = configRequest(t, r, http.MethodGet, "/admin/plugins/demo/config", "")
	assertConfigError(t, w, env, http.StatusForbidden, "forbidden")
	w, _ = configRequest(t, r, http.MethodPut, "/admin/plugins/demo/config", `{"title":"x"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("plugin.config PUT status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if spy.calls != 1 {
		t.Fatalf("invalidate calls = %d, want 1", spy.calls)
	}

	// plugin.update is the OR alternative for PUT.
	r = configRouter(NewAPI(svc, NewPointAuthorizer(PointUpdate)))
	w, _ = configRequest(t, r, http.MethodPut, "/admin/plugins/demo/config", `{"title":"y"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("plugin.update PUT status = %d, want 200", w.Code)
	}
}

func TestHTTPConfigEndpointContract(t *testing.T) {
	fields := []Field{
		{Key: "title", Type: TypeString, Default: ""},
		{Key: "api_key", Type: TypeString, Secret: true, Default: ""},
		{Key: "enabled", Type: TypeBool, Default: false},
		{Key: "mode", Type: TypeEnum, Options: []string{"a", "b"}, OptionLabels: map[string]string{"a": "A"}, Default: "a"},
	}
	svc, store, spy := newHTTPHarness(fields)
	store.Seed(Scope("demo"), "api_key", "real-secret")
	store.Seed(Scope("demo"), "title", "old")
	r := configRouter(NewAPI(svc, NewPointAuthorizer("*")))

	// GET returns masked values plus schema.
	w, env := configRequest(t, r, http.MethodGet, "/admin/plugins/demo/config", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("GET status/code = %d/%d, body %s", w.Code, env.Code, w.Body.String())
	}
	var show struct {
		Values map[string]any `json:"values"`
		Schema []fieldView    `json:"schema"`
	}
	if err := json.Unmarshal(env.Data, &show); err != nil {
		t.Fatalf("decode show: %v", err)
	}
	if show.Values["api_key"] != SecretMask || show.Values["title"] != "old" {
		t.Fatalf("GET values = %#v", show.Values)
	}
	if len(show.Schema) != 4 || show.Schema[0].Key != "title" || show.Schema[2].Type != TypeBool {
		t.Fatalf("GET schema = %#v", show.Schema)
	}

	// Unknown key: whole patch rejected, no write, no cache invalidation.
	w, env = configRequest(t, r, http.MethodPut, "/admin/plugins/demo/config", `{"title":"changed","hack":1}`)
	assertConfigError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	if raw, _ := store.GetRaw(Scope("demo"), "title"); raw != "old" || spy.calls != 0 {
		t.Fatalf("rejected patch had side effect: title=%v calls=%d", raw, spy.calls)
	}

	// Bool must be a real JSON bool; the string "true" is rejected.
	w, env = configRequest(t, r, http.MethodPut, "/admin/plugins/demo/config", `{"enabled":"true"}`)
	assertConfigError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	if spy.calls != 0 {
		t.Fatalf("invalid bool invalidated cache: calls=%d", spy.calls)
	}

	// Secret placeholder preserves the stored secret; declared fields update.
	w, env = configRequest(t, r, http.MethodPut, "/admin/plugins/demo/config", `{"title":"new","api_key":"********","enabled":true,"mode":"b"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("PUT status/code = %d/%d body %s", w.Code, env.Code, w.Body.String())
	}
	var putValues map[string]any
	if err := json.Unmarshal(env.Data, &putValues); err != nil {
		t.Fatalf("decode put values: %v", err)
	}
	if putValues["api_key"] != SecretMask || putValues["title"] != "new" || putValues["enabled"] != true {
		t.Fatalf("PUT values = %#v", putValues)
	}
	if raw, _ := store.GetRaw(Scope("demo"), "api_key"); raw != "real-secret" {
		t.Fatalf("placeholder overwrote secret: %v", raw)
	}
	if raw, _ := store.GetRaw(Scope("demo"), "enabled"); raw != true {
		t.Fatalf("bool stored as %v (%T), want bool true", raw, raw)
	}
	if spy.calls != 1 {
		t.Fatalf("invalidate calls = %d, want 1", spy.calls)
	}

	// Unknown plugin slug → 404 not_found.
	w, env = configRequest(t, r, http.MethodGet, "/admin/plugins/nope/config", "")
	assertConfigError(t, w, env, http.StatusNotFound, CodeNotFound)
}

func TestHTTPUnknownDeclaredType422(t *testing.T) {
	fields := []Field{{Key: "bad", Type: FieldType("multiline_string")}}
	svc, store, spy := newHTTPHarness(fields)
	r := configRouter(NewAPI(svc, NewPointAuthorizer("*")))

	w, env := configRequest(t, r, http.MethodGet, "/admin/plugins/demo/config", "")
	assertConfigError(t, w, env, http.StatusUnprocessableEntity, CodeValidation)
	w, env = configRequest(t, r, http.MethodPut, "/admin/plugins/demo/config", `{"bad":"x"}`)
	assertConfigError(t, w, env, http.StatusUnprocessableEntity, CodeValidation)
	if spy.calls != 0 {
		t.Fatalf("unknown type must not invalidate: calls=%d", spy.calls)
	}
	if _, ok := store.GetRaw(Scope("demo"), "bad"); ok {
		t.Fatalf("unknown type must not save anything")
	}
}
