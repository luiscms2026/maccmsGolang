// Package cmssettings holds the D01 CMS configuration integration slice. It
// wires the real HTTP adapter (api/v1/cmsadmin.ConfigApi), the real settings
// service and the real point authorizer over an in-memory store, then drives
// the stack through the gin router exactly as an integrator would mount it.
//
// It covers the config read/write + secret masking acceptance (G05) and the
// idempotent-replay / cross-scope-isolation acceptance (G07) from
// docs/reference/domains/01-admin.md. Values are synthetic only: no database,
// no network and no real credentials are involved.
package cmssettings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	"github.com/gin-gonic/gin"
)

// mailScope mirrors the synthetic mail scope used by the settings and cmsadmin
// unit tests: two plain strings plus one secret string. It is test scaffolding
// only — the real `mail` scope is not modelled yet and stays a pending wiring
// item (see the brief). The production `pay` scope is exercised directly.
func mailScope() *settings.Scope {
	return settings.NewScope("mail",
		settings.Field{Name: "host", Type: settings.TypeString, MaxLen: 255, Default: ""},
		settings.Field{Name: "from", Type: settings.TypeString, MaxLen: 255, Default: ""},
		settings.Field{Name: "password", Type: settings.TypeString, Secret: true, Default: ""},
	)
}

// newStack wires the full production path over a shared Definition that holds
// both the real `pay` scope and the synthetic `mail` scope, so the same router
// can demonstrate cross-scope isolation. It returns the router and the real
// service (for asserting the non-masked, persisted values).
func newStack(t *testing.T, points ...string) (*gin.Engine, *settings.Service) {
	t.Helper()
	def := settings.NewDefinition(settings.PayScope(), mailScope())
	svc := settings.New(def, settings.NewMemoryStore())
	api := cmsadmin.NewConfigApi(svc, cmsadmin.NewPointAuthorizer(points...))

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/config/:scope", api.GetConfig)
	r.PUT("/admin/config/:scope", api.UpdateConfig)
	return r, svc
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

// TestD01 is the D01 domain entry. It runs the two acceptance slices this
// integration package owns: G05 (config read/write + secret masking) and G07
// (idempotent replay + scope isolation).
func TestD01(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("read_write_masking", testD01G05ReadWriteMasking)
		t.Run("mask_write_back_preserves_secret", testD01G05MaskWriteBack)
		t.Run("partial_update_preserves_other_keys", testD01G05PartialUpdate)
	})
	t.Run("G07", func(t *testing.T) {
		t.Run("idempotent_replay", testD01G07IdempotentReplay)
		t.Run("scope_isolation", testD01G07ScopeIsolation)
	})
}

// testD01G05ReadWriteMasking verifies G05: a PUT writes host/from and returns
// the admin-masked view; a GET returns the non-empty secret as the fixed
// placeholder (not plaintext, not empty) while non-secret values stay visible.
func testD01G05ReadWriteMasking(t *testing.T) {
	r, svc := newStack(t, "*")

	w, env := do(t, r, http.MethodPut, "/admin/config/mail",
		`{"host":"smtp.example.test","from":"noreply@example.test","password":"real-password"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("PUT: expected code 0, got %#v", env)
	}
	if env.Data["host"] != "smtp.example.test" {
		t.Fatalf("PUT: non-secret host must be visible, got %#v", env.Data["host"])
	}
	if env.Data["password"] != settings.SecretMask {
		t.Fatalf("PUT: secret must be masked in the write response, got %#v", env.Data["password"])
	}

	w, env = do(t, r, http.MethodGet, "/admin/config/mail", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET: expected 200, got %d", w.Code)
	}
	if env.Data["password"] != settings.SecretMask {
		t.Fatalf("GET: secret must be the fixed placeholder %q, got %#v", settings.SecretMask, env.Data["password"])
	}
	if env.Data["password"] == "" {
		t.Fatalf("GET: configured secret must not be empty")
	}
	if env.Data["password"] == "real-password" {
		t.Fatalf("GET: secret must never leak plaintext")
	}
	if env.Data["host"] != "smtp.example.test" {
		t.Fatalf("GET: non-secret host must be visible, got %#v", env.Data["host"])
	}

	// The persisted value remains the real secret internally.
	real, err := svc.Get(context.Background(), "mail")
	if err != nil {
		t.Fatalf("svc.Get: %v", err)
	}
	if real["password"] != "real-password" {
		t.Fatalf("internal value must keep the real secret, got %#v", real["password"])
	}
}

// testD01G05MaskWriteBack verifies G05: submitting the fixed placeholder (or
// the empty string) for a secret field keeps the stored value unchanged.
func testD01G05MaskWriteBack(t *testing.T) {
	r, svc := newStack(t, "*")

	if w, _ := do(t, r, http.MethodPut, "/admin/config/mail", `{"password":"real-password"}`); w.Code != http.StatusOK {
		t.Fatalf("seed PUT: expected 200, got %d", w.Code)
	}

	for _, body := range []string{`{"password":"********"}`, `{"password":""}`} {
		w, env := do(t, r, http.MethodPut, "/admin/config/mail", body)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT %s: expected 200, got %d (body %s)", body, w.Code, w.Body.String())
		}
		if env.Data["password"] != settings.SecretMask {
			t.Fatalf("PUT %s: response secret must stay masked, got %#v", body, env.Data["password"])
		}
		real, err := svc.Get(context.Background(), "mail")
		if err != nil {
			t.Fatalf("svc.Get: %v", err)
		}
		if real["password"] != "real-password" {
			t.Fatalf("PUT %s: placeholder/empty write must not overwrite the secret, got %#v", body, real["password"])
		}
	}
}

// testD01G05PartialUpdate verifies a partial PUT only changes the submitted
// keys and leaves every other key at its stored value.
func testD01G05PartialUpdate(t *testing.T) {
	r, svc := newStack(t, "*")

	if w, _ := do(t, r, http.MethodPut, "/admin/config/mail",
		`{"host":"smtp.example.test","from":"noreply@example.test","password":"real-password"}`); w.Code != http.StatusOK {
		t.Fatalf("seed PUT: expected 200, got %d", w.Code)
	}

	w, env := do(t, r, http.MethodPut, "/admin/config/mail", `{"host":"smtp2.example.test"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("partial PUT: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["host"] != "smtp2.example.test" {
		t.Fatalf("partial PUT: host must be updated, got %#v", env.Data["host"])
	}

	real, err := svc.Get(context.Background(), "mail")
	if err != nil {
		t.Fatalf("svc.Get: %v", err)
	}
	if real["from"] != "noreply@example.test" {
		t.Fatalf("partial PUT: from must be preserved, got %#v", real["from"])
	}
	if real["password"] != "real-password" {
		t.Fatalf("partial PUT: secret must be preserved, got %#v", real["password"])
	}
}

// testD01G07IdempotentReplay verifies G07: replaying the same PUT yields the
// same persisted value (upsert idempotence) on the real `pay` scope.
func testD01G07IdempotentReplay(t *testing.T) {
	r, svc := newStack(t, "*")

	body := `{"epay_app_id":"app-1","epay_gateway_url":"https://pay.example.test/"}`
	w1, _ := do(t, r, http.MethodPut, "/admin/config/pay", body)
	w2, _ := do(t, r, http.MethodPut, "/admin/config/pay", body)
	if w1.Code != http.StatusOK || w2.Code != http.StatusOK {
		t.Fatalf("replay PUT: expected 200 both times, got %d then %d", w1.Code, w2.Code)
	}

	real, err := svc.Get(context.Background(), "pay")
	if err != nil {
		t.Fatalf("svc.Get pay: %v", err)
	}
	if real["epay_app_id"] != "app-1" {
		t.Fatalf("replay: epay_app_id must be app-1, got %#v", real["epay_app_id"])
	}
	if real["epay_gateway_url"] != "https://pay.example.test/" {
		t.Fatalf("replay: epay_gateway_url must be stable, got %#v", real["epay_gateway_url"])
	}
}

// testD01G07ScopeIsolation verifies G07: a write to one scope does not leak
// keys into another scope in the same Definition.
func testD01G07ScopeIsolation(t *testing.T) {
	r, svc := newStack(t, "*")

	if w, _ := do(t, r, http.MethodPut, "/admin/config/mail", `{"host":"mail.example.test"}`); w.Code != http.StatusOK {
		t.Fatalf("mail PUT: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodPut, "/admin/config/pay", `{"epay_app_id":"app-1"}`); w.Code != http.StatusOK {
		t.Fatalf("pay PUT: expected 200, got %d", w.Code)
	}

	mailReal, err := svc.Get(context.Background(), "mail")
	if err != nil {
		t.Fatalf("svc.Get mail: %v", err)
	}
	if _, ok := mailReal["epay_app_id"]; ok {
		t.Fatalf("mail scope must not expose pay keys, got %#v", mailReal["epay_app_id"])
	}

	payReal, err := svc.Get(context.Background(), "pay")
	if err != nil {
		t.Fatalf("svc.Get pay: %v", err)
	}
	if _, ok := payReal["host"]; ok {
		t.Fatalf("pay scope must not expose mail keys, got %#v", payReal["host"])
	}
}
