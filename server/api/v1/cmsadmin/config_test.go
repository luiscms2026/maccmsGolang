package cmsadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	"github.com/gin-gonic/gin"
)

// testScope is a synthetic scope exercising every field shape: plain strings,
// int, bool, enum and two secret string fields. Values are synthetic only.
func testScope() *settings.Scope {
	return settings.NewScope("mail",
		settings.Field{Name: "host", Type: settings.TypeString, MaxLen: 255, Default: ""},
		settings.Field{Name: "from", Type: settings.TypeString, MaxLen: 255, Default: ""},
		settings.Field{Name: "port", Type: settings.TypeInt, Default: int64(587)},
		settings.Field{Name: "tls", Type: settings.TypeBool, Default: true},
		settings.Field{Name: "driver", Type: settings.TypeEnum, Enum: []string{"smtp", "sendmail"}, Default: "smtp"},
		settings.Field{Name: "password", Type: settings.TypeString, Secret: true, Default: ""},
		settings.Field{Name: "secret", Type: settings.TypeString, Secret: true, Default: ""},
	)
}

func newTestSvc() *settings.Service {
	return settings.New(settings.NewDefinition(testScope()), settings.NewMemoryStore())
}

func newRouter(api *ConfigApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/config/:scope", api.GetConfig)
	r.PUT("/admin/config/:scope", api.UpdateConfig)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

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

func seedSecret(t *testing.T, svc *settings.Service) {
	t.Helper()
	if _, err := svc.Update(context.Background(), "mail", map[string]any{
		"host":     "smtp.example.test",
		"from":     "noreply@example.test",
		"port":     int64(465),
		"password": "real-password",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func TestGetConfigDefaultDenyWithoutAuthorizer(t *testing.T) {
	api := NewConfigApi(newTestSvc(), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/config/mail", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without authorizer, got %d", w.Code)
	}
	if env.Code != 7 || env.Data["error"] != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestUpdateConfigDefaultDenyWithoutAuthorizer(t *testing.T) {
	api := NewConfigApi(newTestSvc(), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/config/mail", `{"host":"x"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without authorizer, got %d", w.Code)
	}
	if env.Code != 7 || env.Data["error"] != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestGetConfigWildcardReturnsMaskedView(t *testing.T) {
	svc := newTestSvc()
	seedSecret(t, svc)
	api := NewConfigApi(svc, NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/config/mail", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if env.Data["password"] != settings.SecretMask {
		t.Fatalf("expected password masked to %q, got %#v", settings.SecretMask, env.Data["password"])
	}
	if env.Data["host"] != "smtp.example.test" {
		t.Fatalf("non-secret host must be visible, got %#v", env.Data["host"])
	}
}

func TestGetConfigScopePointAllowsRead(t *testing.T) {
	svc := newTestSvc()
	api := NewConfigApi(svc, NewPointAuthorizer("config_scope.mail"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/config/mail", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for config_scope.mail read, got %d", w.Code)
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
}

func TestGetConfigDeniedWithoutReadPoint(t *testing.T) {
	// config.update alone does not authorize a read.
	api := NewConfigApi(newTestSvc(), NewPointAuthorizer("config.update"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/config/mail", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for read without config.read, got %d", w.Code)
	}
	if env.Data["error"] != "forbidden" {
		t.Fatalf("expected forbidden code, got %#v", env.Data)
	}
}

func TestUpdateConfigDeniedWithoutUpdatePoint(t *testing.T) {
	// config.read alone does not authorize a write.
	api := NewConfigApi(newTestSvc(), NewPointAuthorizer("config.read"))
	r := newRouter(api)

	w, _ := do(t, r, http.MethodPut, "/admin/config/mail", `{"host":"x"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for update without config.update, got %d", w.Code)
	}
}

func TestUpdateConfigPartialUpdatePreservesAndMasks(t *testing.T) {
	svc := newTestSvc()
	seedSecret(t, svc)
	api := NewConfigApi(svc, NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/config/mail", `{"host":"smtp2.example.test","password":"********"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["host"] != "smtp2.example.test" {
		t.Fatalf("expected host updated, got %#v", env.Data["host"])
	}
	if env.Data["password"] != settings.SecretMask {
		t.Fatalf("expected password masked in response, got %#v", env.Data["password"])
	}

	// Real value must still be the original: the mask write must not overwrite.
	real, err := svc.Get(context.Background(), "mail")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if real["password"] != "real-password" {
		t.Fatalf("mask write must not overwrite secret, got %#v", real["password"])
	}
	if real["from"] != "noreply@example.test" {
		t.Fatalf("partial update must preserve from, got %#v", real["from"])
	}
}

func TestUpdateConfigUnknownKeyReturns422(t *testing.T) {
	api := NewConfigApi(newTestSvc(), NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/config/mail", `{"not_a_key":"value"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if env.Data["error"] != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", env.Data)
	}
}

func TestUpdateConfigTypeMismatchReturns422(t *testing.T) {
	api := NewConfigApi(newTestSvc(), NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/config/mail", `{"port":"465"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if env.Data["error"] != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", env.Data)
	}
}

func TestConfigUnknownScopeReturns404(t *testing.T) {
	api := NewConfigApi(newTestSvc(), NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/config/nope", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown scope, got %d", w.Code)
	}
	if env.Data["error"] != "not_found" {
		t.Fatalf("expected not_found, got %#v", env.Data)
	}

	w2, _ := do(t, r, http.MethodPut, "/admin/config/nope", `{"host":"x"}`)
	if w2.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown scope on update, got %d", w2.Code)
	}
}

func TestUpdateConfigInvalidJSONReturns422(t *testing.T) {
	api := NewConfigApi(newTestSvc(), NewPointAuthorizer("*"))
	r := newRouter(api)

	for _, body := range []string{`[1,2,3]`, `{"host":`} {
		w, env := do(t, r, http.MethodPut, "/admin/config/mail", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for malformed/non-object body %q, got %d", body, w.Code)
		}
		if env.Data["error"] != "validation_failed" {
			t.Fatalf("expected validation_failed for %q, got %#v", body, env.Data)
		}
	}
}

func newPayTestSvc() *settings.Service {
	return settings.New(settings.NewDefinition(settings.PayScope()), settings.NewMemoryStore())
}

func TestUpdateConfigBoundsAndURLValidationReturn422(t *testing.T) {
	svc := newPayTestSvc()
	seedPay := map[string]any{
		"scale":    int64(2),
		"card_url": "https://card.example.test/buy",
	}
	if _, err := svc.Update(context.Background(), "pay", seedPay); err != nil {
		t.Fatalf("seed pay: %v", err)
	}
	api := NewConfigApi(svc, NewPointAuthorizer("*"))
	r := newRouter(api)

	cases := []struct {
		name string
		body string
		key  string
		want any
	}{
		{name: "out_of_range", body: `{"scale":0}`, key: "scale", want: int64(2)},
		{name: "invalid_url", body: `{"card_url":"javascript:alert(1)"}`, key: "card_url", want: "https://card.example.test/buy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, env := do(t, r, http.MethodPut, "/admin/config/pay", tc.body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
			}
			if env.Data["error"] != "validation_failed" {
				t.Fatalf("expected validation_failed, got %#v", env.Data)
			}
			real, err := svc.Get(context.Background(), "pay")
			if err != nil {
				t.Fatalf("Get pay: %v", err)
			}
			if real[tc.key] != tc.want {
				t.Fatalf("failed update must not alter %s: got %#v want %#v", tc.key, real[tc.key], tc.want)
			}
		})
	}
}

func TestPointAuthorizerCoarseAndScopePoints(t *testing.T) {
	cases := []struct {
		name   string
		points []string
		method string
		body   string
		want   int
		path   string
	}{
		{name: "empty_points_deny", points: nil, method: http.MethodGet, want: http.StatusForbidden, path: "/admin/config/mail"},
		{name: "scope_read_mismatch_deny", points: []string{"config_scope.other"}, method: http.MethodGet, want: http.StatusForbidden, path: "/admin/config/mail"},
		{name: "coarse_read_allows_get", points: []string{"config.read"}, method: http.MethodGet, want: http.StatusOK, path: "/admin/config/mail"},
		{name: "coarse_update_allows_put", points: []string{"config.update"}, method: http.MethodPut, body: `{"host":"h.example.test"}`, want: http.StatusOK, path: "/admin/config/mail"},
		{name: "scope_update_allows_put", points: []string{"config_scope.mail"}, method: http.MethodPut, body: `{"host":"h.example.test"}`, want: http.StatusOK, path: "/admin/config/mail"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := NewConfigApi(newTestSvc(), NewPointAuthorizer(tc.points...))
			r := newRouter(api)
			w, _ := do(t, r, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("expected %d, got %d (body %s)", tc.want, w.Code, w.Body.String())
			}
		})
	}
}
