// Package t02 is the wave-6 cross-package verification of the wave-5 read-only
// module server/integration/cmsconfig (topic 01: config read and partial
// update across roles). It deliberately lives in a different package and re-
// wires the real production modules — api/v1/cmsadmin.ConfigApi, the
// service/cmsadmin/settings service and cmsadmin.PointAuthorizer — using only
// their exported API, exactly as an integrator mounting the stack would.
//
// It never imports or edits server/integration/cmsconfig; it re-verifies the
// same D01 contract (两管理员执行同一动作，按角色允许/拒绝且拒绝无副作用) from
// outside the module boundary. All values are synthetic: no database, no
// network and no real credentials. The authorization semantics under test are
// the real ones in cmsadmin.PointAuthorizer and settings.Service.
package t02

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

// Compile-time contract assertions: the concrete service and the real
// point authorizer satisfy the adapter's exported boundaries, so an external
// integrator can wire them together without any unexported symbol.
var (
	_ cmsadmin.SettingsService = (*settings.Service)(nil)
	_ cmsadmin.Authorizer      = (*cmsadmin.PointAuthorizer)(nil)
)

// mailScope is a minimal synthetic second scope used only to exercise the
// scope-specific point config_scope.mail. It is built from the exported
// settings API; the real production `pay` scope is the scope under test.
func mailScope() *settings.Scope {
	return settings.NewScope("mail",
		settings.Field{Name: "host", Type: settings.TypeString, MaxLen: 255, Default: ""},
		settings.Field{Name: "from", Type: settings.TypeString, MaxLen: 255, Default: ""},
		settings.Field{Name: "password", Type: settings.TypeString, Secret: true, Default: ""},
	)
}

// roles are the fixed v11 `auth` JSON point lists each synthetic role carries:
// wildcard, coarse read, coarse update, the two scope-specific points and an
// empty set. They model the D01 "two admins" plus the point shapes
// AdminPermission accepts.
var roles = map[string][]string{
	"super":        {"*"},
	"configReader": {"config.read"},
	"configWriter": {"config.update"},
	"payAdmin":     {"config_scope.pay"},
	"mailAdmin":    {"config_scope.mail"},
	"none":         {},
}

// newStack wires the full production path over a shared Definition holding the
// real `pay` scope and the synthetic `mail` scope, returning the gin router and
// the real service (for asserting the non-masked persisted values).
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

// envelope decodes the GVA code/data/msg body.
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

// seedPay writes a deterministic pay baseline through the real service so later
// assertions can prove denials are side-effect free and partial updates only
// touch the submitted keys.
func seedPay(t *testing.T, svc *settings.Service) {
	t.Helper()
	if _, err := svc.Update(context.Background(), "pay", map[string]any{
		"epay_app_id":        "seed-app",
		"alipay_private_key": "real-secret",
	}); err != nil {
		t.Fatalf("seed pay: %v", err)
	}
}

// TestCrossPackageConfigAuthorization is the entry for this wave-6 slice. It
// re-verifies the config read / partial-update cross-role negatives from an
// external package through the real HTTP adapter, real service and real point
// authorizer.
func TestCrossPackageConfigAuthorization(t *testing.T) {
	t.Run("read_cross_role_matrix", testReadCrossRoleMatrix)
	t.Run("update_cross_role_matrix", testUpdateCrossRoleMatrix)
	t.Run("forbidden_envelope_contract", testForbiddenEnvelopeContract)
	t.Run("default_deny_without_authorizer", testDefaultDenyWithoutAuthorizer)
	t.Run("partial_update_preserves_other_keys", testPartialUpdatePreservesOtherKeys)
	t.Run("secret_mask_and_write_back", testSecretMaskAndWriteBack)
	t.Run("denial_has_no_side_effect", testDenialHasNoSideEffect)
}

// testReadCrossRoleMatrix asserts the full role × scope read matrix: the same
// GET on the real `pay` scope and the synthetic `mail` scope is allowed or
// denied purely by the caller's permission points.
func testReadCrossRoleMatrix(t *testing.T) {
	// want maps scope -> role -> expected status.
	want := map[string]map[string]int{
		"pay": {
			"super":        http.StatusOK,
			"configReader": http.StatusOK,
			"configWriter": http.StatusForbidden,
			"payAdmin":     http.StatusOK,
			"mailAdmin":    http.StatusForbidden,
			"none":         http.StatusForbidden,
		},
		"mail": {
			"super":        http.StatusOK,
			"configReader": http.StatusOK,
			"configWriter": http.StatusForbidden,
			"payAdmin":     http.StatusForbidden,
			"mailAdmin":    http.StatusOK,
			"none":         http.StatusForbidden,
		},
	}
	for scope, perRole := range want {
		for role, wantStatus := range perRole {
			t.Run(scope+"_"+role, func(t *testing.T) {
				r, _ := newStack(t, roles[role]...)
				w, env := do(t, r, http.MethodGet, "/admin/config/"+scope, "")
				if w.Code != wantStatus {
					t.Fatalf("GET %s as %s: expected %d, got %d (body %s)",
						scope, role, wantStatus, w.Code, w.Body.String())
				}
				if wantStatus == http.StatusForbidden {
					assertForbidden(t, env)
				}
			})
		}
	}
}

// testUpdateCrossRoleMatrix asserts the full role × scope write matrix: the
// same partial PUT is allowed or denied purely by the caller's permission
// points.
func testUpdateCrossRoleMatrix(t *testing.T) {
	bodyByScope := map[string]string{
		"pay":  `{"epay_app_id":"app-1"}`,
		"mail": `{"host":"smtp.example.test"}`,
	}
	want := map[string]map[string]int{
		"pay": {
			"super":        http.StatusOK,
			"configReader": http.StatusForbidden,
			"configWriter": http.StatusOK,
			"payAdmin":     http.StatusOK,
			"mailAdmin":    http.StatusForbidden,
			"none":         http.StatusForbidden,
		},
		"mail": {
			"super":        http.StatusOK,
			"configReader": http.StatusForbidden,
			"configWriter": http.StatusOK,
			"payAdmin":     http.StatusForbidden,
			"mailAdmin":    http.StatusOK,
			"none":         http.StatusForbidden,
		},
	}
	for scope, perRole := range want {
		for role, wantStatus := range perRole {
			t.Run(scope+"_"+role, func(t *testing.T) {
				r, _ := newStack(t, roles[role]...)
				w, env := do(t, r, http.MethodPut, "/admin/config/"+scope, bodyByScope[scope])
				if w.Code != wantStatus {
					t.Fatalf("PUT %s as %s: expected %d, got %d (body %s)",
						scope, role, wantStatus, w.Code, w.Body.String())
				}
				if wantStatus == http.StatusForbidden {
					assertForbidden(t, env)
				}
			})
		}
	}
}

// testForbiddenEnvelopeContract verifies the denial body keeps the v11 machine
// code (data.error) separate from the human-readable message: code=7,
// data.error=forbidden, non-empty msg — so a machine consumer and a human
// reader both get what they need.
func testForbiddenEnvelopeContract(t *testing.T) {
	r, _ := newStack(t, roles["none"]...)
	w, env := do(t, r, http.MethodGet, "/admin/config/pay", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w.Code)
	}
	if env.Code != 7 {
		t.Fatalf("expected envelope code 7, got %d", env.Code)
	}
	if env.Data["error"] != "forbidden" {
		t.Fatalf("expected data.error forbidden, got %#v", env.Data)
	}
	if env.Msg == "" {
		t.Fatalf("expected human-readable msg, got empty")
	}
}

// testDefaultDenyWithoutAuthorizer verifies the adapter's default-deny wiring
// boundary from outside: a nil authorizer must reject both read and write.
func testDefaultDenyWithoutAuthorizer(t *testing.T) {
	def := settings.NewDefinition(settings.PayScope(), mailScope())
	svc := settings.New(def, settings.NewMemoryStore())
	api := cmsadmin.NewConfigApi(svc, nil)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/config/:scope", api.GetConfig)
	r.PUT("/admin/config/:scope", api.UpdateConfig)

	w, env := do(t, r, http.MethodGet, "/admin/config/pay", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for GET without authorizer, got %d", w.Code)
	}
	assertForbidden(t, env)

	w2, env2 := do(t, r, http.MethodPut, "/admin/config/pay", `{"epay_app_id":"x"}`)
	if w2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for PUT without authorizer, got %d", w2.Code)
	}
	assertForbidden(t, env2)
}

// testPartialUpdatePreservesOtherKeys verifies the allowed write path is a true
// partial update: changing one pay key leaves a secret field and a field still
// at its default untouched, and the response is the masked admin view.
func testPartialUpdatePreservesOtherKeys(t *testing.T) {
	r, svc := newStack(t, roles["configWriter"]...)
	seedPay(t, svc)

	w, env := do(t, r, http.MethodPut, "/admin/config/pay", `{"epay_app_id":"app-1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("partial PUT: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["epay_app_id"] != "app-1" {
		t.Fatalf("partial PUT: epay_app_id must update, got %#v", env.Data["epay_app_id"])
	}

	real, err := svc.Get(context.Background(), "pay")
	if err != nil {
		t.Fatalf("svc.Get pay: %v", err)
	}
	if real["epay_app_id"] != "app-1" {
		t.Fatalf("partial PUT: epay_app_id must persist, got %#v", real["epay_app_id"])
	}
	if real["alipay_private_key"] != "real-secret" {
		t.Fatalf("partial PUT: secret must be preserved, got %#v", real["alipay_private_key"])
	}
	if real["driver"] != "alipay" {
		t.Fatalf("partial PUT: driver default must be preserved, got %#v", real["driver"])
	}
}

// paySecretFields is the complete set of secret keys declared by the real
// production pay scope, seeded with synthetic values for the write-back check.
var paySecretFields = map[string]string{
	"alipay_private_key": "synthetic-alipay-private",
	"alipay_public_key":  "synthetic-alipay-public",
	"alipay_mapi_key":    "synthetic-alipay-mapi",
	"weixin_api_key":     "synthetic-weixin-api",
	"codepay_secret":     "synthetic-codepay",
	"epay_secret":        "synthetic-epay",
	"jeepay_secret":      "synthetic-jeepay",
	"zhapay_secret":      "synthetic-zhapay",
}

// testSecretMaskAndWriteBack verifies at the HTTP level that the 8 real pay
// secrets are masked on read, and that submitting the mask or the empty string
// never overwrites the stored value — closing the D01 "占位串不改写真实值" item.
func testSecretMaskAndWriteBack(t *testing.T) {
	r, svc := newStack(t, roles["super"]...)

	seedPatch := make(map[string]any, len(paySecretFields))
	for k, v := range paySecretFields {
		seedPatch[k] = v
	}
	if _, err := svc.Update(context.Background(), "pay", seedPatch); err != nil {
		t.Fatalf("seed pay secrets: %v", err)
	}

	w, env := do(t, r, http.MethodGet, "/admin/config/pay", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET pay: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	for k, realVal := range paySecretFields {
		if env.Data[k] != settings.SecretMask {
			t.Fatalf("GET pay: secret %s must be masked, got %#v", k, env.Data[k])
		}
		if env.Data[k] == realVal {
			t.Fatalf("GET pay: secret %s leaked plaintext", k)
		}
	}

	for _, payload := range []map[string]any{
		func() map[string]any {
			m := make(map[string]any, len(paySecretFields))
			for k := range paySecretFields {
				m[k] = settings.SecretMask
			}
			return m
		}(),
		func() map[string]any {
			m := make(map[string]any, len(paySecretFields))
			for k := range paySecretFields {
				m[k] = ""
			}
			return m
		}(),
	} {
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		w, env := do(t, r, http.MethodPut, "/admin/config/pay", string(body))
		if w.Code != http.StatusOK {
			t.Fatalf("PUT pay secrets: expected 200, got %d (body %s)", w.Code, w.Body.String())
		}
		for k := range paySecretFields {
			if env.Data[k] != settings.SecretMask {
				t.Fatalf("PUT pay: secret %s response must remain masked, got %#v", k, env.Data[k])
			}
		}
		real, err := svc.Get(context.Background(), "pay")
		if err != nil {
			t.Fatalf("svc.Get pay: %v", err)
		}
		for k, want := range paySecretFields {
			if real[k] != want {
				t.Fatalf("PUT pay: secret %s must stay unchanged, got %#v want %q", k, real[k], want)
			}
		}
	}
}

// testDenialHasNoSideEffect verifies the D01 "拒绝无副作用" guarantee across
// the cross-role negative set: every role without update permission is refused
// 403 and the stored pay values are bit-for-bit unchanged afterwards.
func testDenialHasNoSideEffect(t *testing.T) {
	for _, role := range []string{"configReader", "none", "mailAdmin"} {
		t.Run(role, func(t *testing.T) {
			r, svc := newStack(t, roles[role]...)
			seedPay(t, svc)

			w, _ := do(t, r, http.MethodPut, "/admin/config/pay", `{"epay_app_id":"evil","alipay_private_key":"evil-secret"}`)
			if w.Code != http.StatusForbidden {
				t.Fatalf("denied PUT as %s: expected 403, got %d (body %s)", role, w.Code, w.Body.String())
			}

			real, err := svc.Get(context.Background(), "pay")
			if err != nil {
				t.Fatalf("svc.Get pay: %v", err)
			}
			if real["epay_app_id"] != "seed-app" {
				t.Fatalf("denied PUT must not change epay_app_id: got %#v want %q", real["epay_app_id"], "seed-app")
			}
			if real["alipay_private_key"] != "real-secret" {
				t.Fatalf("denied PUT must not change secret: got %#v want %q", real["alipay_private_key"], "real-secret")
			}
		})
	}
}

// assertForbidden checks the v11 machine-code denial envelope.
func assertForbidden(t *testing.T, env envelope) {
	t.Helper()
	if env.Code != 7 || env.Data["error"] != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}
