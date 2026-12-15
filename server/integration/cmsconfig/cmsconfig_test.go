// Package cmsconfig holds the D01 integration slice for config read and
// partial update authorization across roles (跨角色负例). It wires the real
// HTTP adapter (api/v1/cmsadmin.ConfigApi), the real settings service and the
// real point authorizer over an in-memory store, then drives the stack through
// the gin router exactly as an integrator would mount it.
//
// It covers the D01 exit condition "两管理员执行同一动作，按角色允许/拒绝且
// 拒绝无副作用" for the GET/PUT /admin/config/:scope routes: the same read or
// write on the real `pay` scope is allowed or denied purely by the caller's
// permission points (v11 `auth` JSON array), and every denial leaves the store
// untouched. The real production `pay` scope (settings.PayScope) is the scope
// under test so the slice also closes the R01 note that the 40-key/8-secret
// pay scope had no HTTP-level integration; a minimal synthetic `mail` scope is
// added only to exercise scope-specific points (`config_scope.<scope>`).
//
// Values are synthetic only: no database, no network and no real credentials
// are involved. The authorization semantics themselves are not re-modeled here
// — they live in cmsadmin.PointAuthorizer and settings.Service.
package cmsconfig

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

// mailScope is a minimal synthetic second scope (two plain strings plus one
// secret string) used only to exercise the scope-specific point
// `config_scope.mail`. The real `mail` scope is not modelled yet and stays a
// pending wiring item; the production `pay` scope is the scope under test.
func mailScope() *settings.Scope {
	return settings.NewScope("mail",
		settings.Field{Name: "host", Type: settings.TypeString, MaxLen: 255, Default: ""},
		settings.Field{Name: "from", Type: settings.TypeString, MaxLen: 255, Default: ""},
		settings.Field{Name: "password", Type: settings.TypeString, Secret: true, Default: ""},
	)
}

// roles are the fixed v11 auth point lists (the `auth` JSON array) each
// synthetic role carries. They model the "two admins" from the D01 exit
// condition plus the coarse/scope-specific/empty point shapes the v11
// AdminPermission middleware accepts.
var roles = map[string][]string{
	"super":        {"*"},
	"configReader": {"config.read"},
	"configWriter": {"config.update"},
	"mailAdmin":    {"config_scope.mail"},
	"payAdmin":     {"config_scope.pay"},
	"none":         {},
}

// newStack wires the full production path over a shared Definition holding the
// real `pay` scope and the synthetic `mail` scope. It returns the router and
// the real service (for asserting the non-masked, persisted values).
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

// seedPay writes a known pay state through the real service (the success path
// and masking are owned by cmssettings/unit tests; this slice only needs a
// deterministic baseline to prove denials are side-effect free).
func seedPay(t *testing.T, svc *settings.Service) {
	t.Helper()
	if _, err := svc.Update(context.Background(), "pay", map[string]any{
		"epay_app_id":        "seed-app",
		"alipay_private_key": "real-secret",
	}); err != nil {
		t.Fatalf("seed pay: %v", err)
	}
}

// TestD01 is the D01 domain entry for this integration slice. It runs the
// cross-role read/update negatives, the real pay-scope masking check and the
// no-side-effect guarantee.
func TestD01(t *testing.T) {
	t.Run("read_cross_role", testReadCrossRole)
	t.Run("read_masks_pay_secrets", testReadMasksPaySecrets)
	t.Run("update_cross_role", testUpdateCrossRole)
	t.Run("partial_update_preserves_other_keys", testPartialUpdatePreservesOtherKeys)
	t.Run("pay_secret_mask_and_write_back", testPaySecretMaskAndWriteBack)
	t.Run("invalid_partial_update_has_no_side_effect", testInvalidPartialUpdateNoSideEffect)
	t.Run("scope_point_isolation", testScopePointIsolation)
	t.Run("denial_has_no_side_effect", testDenialHasNoSideEffect)
	t.Run("forbidden_envelope_contract", testForbiddenEnvelopeContract)
	t.Run("default_deny_without_authorizer", testDefaultDenyWithoutAuthorizer)
}

// testReadCrossRole verifies that a GET on the real `pay` scope and the
// synthetic `mail` scope is allowed by the wildcard and the coarse read point,
// and denied (403) by the coarse update point and by an empty point set — the
// same read, different roles, across every configured scope. Scope-specific
// points are covered separately by scope_point_isolation.
func testReadCrossRole(t *testing.T) {
	for _, tc := range []struct {
		name   string
		points []string
		scope  string
		want   int
	}{
		{name: "super_reads_pay", points: roles["super"], scope: "pay", want: http.StatusOK},
		{name: "super_reads_mail", points: roles["super"], scope: "mail", want: http.StatusOK},
		{name: "config_reader_reads_pay", points: roles["configReader"], scope: "pay", want: http.StatusOK},
		{name: "config_reader_reads_mail", points: roles["configReader"], scope: "mail", want: http.StatusOK},
		{name: "config_writer_denied_read_pay", points: roles["configWriter"], scope: "pay", want: http.StatusForbidden},
		{name: "config_writer_denied_read_mail", points: roles["configWriter"], scope: "mail", want: http.StatusForbidden},
		{name: "no_points_denied_read_pay", points: roles["none"], scope: "pay", want: http.StatusForbidden},
		{name: "no_points_denied_read_mail", points: roles["none"], scope: "mail", want: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newStack(t, tc.points...)
			w, env := do(t, r, http.MethodGet, "/admin/config/"+tc.scope, "")
			if w.Code != tc.want {
				t.Fatalf("GET %s: expected %d, got %d (body %s)", tc.scope, tc.want, w.Code, w.Body.String())
			}
			if tc.want == http.StatusForbidden && (env.Code != 7 || env.Data["error"] != "forbidden") {
				t.Fatalf("expected forbidden envelope, got %#v", env)
			}
		})
	}
}

// testReadMasksPaySecrets verifies the real `pay` scope's secret fields are
// masked through the HTTP read path, closing the R01 note that pay masking had
// only unit coverage.
func testReadMasksPaySecrets(t *testing.T) {
	r, svc := newStack(t, roles["super"]...)
	seedPay(t, svc)

	w, env := do(t, r, http.MethodGet, "/admin/config/pay", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET pay: expected 200, got %d", w.Code)
	}
	if env.Data["alipay_private_key"] != settings.SecretMask {
		t.Fatalf("pay secret must be masked, got %#v", env.Data["alipay_private_key"])
	}
	if env.Data["epay_app_id"] != "seed-app" {
		t.Fatalf("pay non-secret must stay visible, got %#v", env.Data["epay_app_id"])
	}
	real, err := svc.Get(context.Background(), "pay")
	if err != nil {
		t.Fatalf("svc.Get pay: %v", err)
	}
	if real["alipay_private_key"] != "real-secret" {
		t.Fatalf("internal secret must stay real, got %#v", real["alipay_private_key"])
	}
}

// testUpdateCrossRole verifies that a partial PUT on the real `pay` scope and
// the synthetic `mail` scope is allowed by the wildcard and the coarse update
// point, and denied (403) by the coarse read point and an empty point set —
// the same write, different roles, across every configured scope.
func testUpdateCrossRole(t *testing.T) {
	bodyByScope := map[string]string{
		"pay":  `{"epay_app_id":"app-1"}`,
		"mail": `{"host":"smtp.example.test"}`,
	}
	for _, tc := range []struct {
		name   string
		points []string
		scope  string
		want   int
	}{
		{name: "super_updates_pay", points: roles["super"], scope: "pay", want: http.StatusOK},
		{name: "super_updates_mail", points: roles["super"], scope: "mail", want: http.StatusOK},
		{name: "config_writer_updates_pay", points: roles["configWriter"], scope: "pay", want: http.StatusOK},
		{name: "config_writer_updates_mail", points: roles["configWriter"], scope: "mail", want: http.StatusOK},
		{name: "config_reader_denied_update_pay", points: roles["configReader"], scope: "pay", want: http.StatusForbidden},
		{name: "config_reader_denied_update_mail", points: roles["configReader"], scope: "mail", want: http.StatusForbidden},
		{name: "no_points_denied_update_pay", points: roles["none"], scope: "pay", want: http.StatusForbidden},
		{name: "no_points_denied_update_mail", points: roles["none"], scope: "mail", want: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newStack(t, tc.points...)
			w, env := do(t, r, http.MethodPut, "/admin/config/"+tc.scope, bodyByScope[tc.scope])
			if w.Code != tc.want {
				t.Fatalf("PUT %s: expected %d, got %d (body %s)", tc.scope, tc.want, w.Code, w.Body.String())
			}
			if tc.want == http.StatusForbidden && (env.Code != 7 || env.Data["error"] != "forbidden") {
				t.Fatalf("expected forbidden envelope, got %#v", env)
			}
		})
	}
}

// testPartialUpdatePreservesOtherKeys verifies the allowed path is a true
// partial update: a coarse update point changing one pay key leaves every
// other key (including a secret and the driver default) at its stored value.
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

// testScopePointIsolation verifies the scope-specific point grants read and
// update for its own scope only: `config_scope.mail` cannot touch `pay`, and
// `config_scope.pay` cannot touch `mail`.
func testScopePointIsolation(t *testing.T) {
	cases := []struct {
		name   string
		points []string
		method string
		path   string
		body   string
		want   int
	}{
		{name: "mail_admin_reads_mail", points: roles["mailAdmin"], method: http.MethodGet, path: "/admin/config/mail", want: http.StatusOK},
		{name: "mail_admin_reads_pay_denied", points: roles["mailAdmin"], method: http.MethodGet, path: "/admin/config/pay", want: http.StatusForbidden},
		{name: "mail_admin_updates_pay_denied", points: roles["mailAdmin"], method: http.MethodPut, path: "/admin/config/pay", body: `{"epay_app_id":"x"}`, want: http.StatusForbidden},
		{name: "pay_admin_reads_pay", points: roles["payAdmin"], method: http.MethodGet, path: "/admin/config/pay", want: http.StatusOK},
		{name: "pay_admin_reads_mail_denied", points: roles["payAdmin"], method: http.MethodGet, path: "/admin/config/mail", want: http.StatusForbidden},
		{name: "pay_admin_updates_mail_denied", points: roles["payAdmin"], method: http.MethodPut, path: "/admin/config/mail", body: `{"host":"x"}`, want: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newStack(t, tc.points...)
			w, env := do(t, r, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s: expected %d, got %d (body %s)", tc.method, tc.path, tc.want, w.Code, w.Body.String())
			}
			if tc.want == http.StatusForbidden && (env.Code != 7 || env.Data["error"] != "forbidden") {
				t.Fatalf("expected forbidden envelope, got %#v", env)
			}
		})
	}
}

// testDenialHasNoSideEffect verifies the D01 "拒绝无副作用" guarantee: a role
// without update permission is refused 403 on PUT and the stored values are
// bit-for-bit unchanged afterwards.
func testDenialHasNoSideEffect(t *testing.T) {
	for _, tc := range []struct {
		name   string
		points []string
	}{
		{name: "reader_cannot_write", points: roles["configReader"]},
		{name: "no_points_cannot_write", points: roles["none"]},
		{name: "mail_admin_cannot_write_pay", points: roles["mailAdmin"]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, svc := newStack(t, tc.points...)
			seedPay(t, svc)

			w, _ := do(t, r, http.MethodPut, "/admin/config/pay", `{"epay_app_id":"evil","alipay_private_key":"evil-secret"}`)
			if w.Code != http.StatusForbidden {
				t.Fatalf("denied PUT: expected 403, got %d (body %s)", w.Code, w.Body.String())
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

// paySecretFields is the complete set of secret keys declared by the real
// production pay scope (see service/cmsadmin/settings/pay.go).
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

// testPaySecretMaskAndWriteBack closes the R01 note that real pay-scope
// masking/write-back needed HTTP-level coverage: all 8 secret fields are
// seeded through the real service, read back through GET /admin/config/pay as
// the fixed placeholder, and a subsequent HTTP PUT submitting either the
// placeholder or the empty string for every secret must not overwrite any
// stored value.
func testPaySecretMaskAndWriteBack(t *testing.T) {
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

// testInvalidPartialUpdateNoSideEffect verifies an authorized writer sending an
// unknown key gets 422 validation_failed and the whole scope stays untouched.
func testInvalidPartialUpdateNoSideEffect(t *testing.T) {
	r, svc := newStack(t, roles["configWriter"]...)
	seedPay(t, svc)

	w, env := do(t, r, http.MethodPut, "/admin/config/pay", `{"epay_app_id":"changed","not_a_pay_key":"x"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid PUT: expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || env.Data["error"] != "validation_failed" {
		t.Fatalf("expected validation_failed envelope, got %#v", env)
	}
	real, err := svc.Get(context.Background(), "pay")
	if err != nil {
		t.Fatalf("svc.Get pay: %v", err)
	}
	if real["epay_app_id"] != "seed-app" {
		t.Fatalf("invalid PUT must not change epay_app_id: got %#v", real["epay_app_id"])
	}
	if real["alipay_private_key"] != "real-secret" {
		t.Fatalf("invalid PUT must not change secret: got %#v", real["alipay_private_key"])
	}
}

// testForbiddenEnvelopeContract verifies the denial body keeps the v11 machine
// code (data.error) separate from the human-readable message: HTTP 403, code=7,
// data.error=forbidden and a non-empty msg — so a machine consumer and a human
// reader both get what they need. This boundary is only asserted at the HTTP
// level here; the coarse/scope matrices above assert the status and machine
// code but not the human text.
func testForbiddenEnvelopeContract(t *testing.T) {
	r, _ := newStack(t, roles["none"]...)
	w, env := do(t, r, http.MethodGet, "/admin/config/pay", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d (body %s)", w.Code, w.Body.String())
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
// boundary at the full-stack level: a nil authorizer (no authorizer wired) must
// reject both read and write on every scope, independent of the point set. This
// is a distinct path from an empty PointAuthorizer: it exercises the
// authorizer == nil guard in the adapter rather than point matching.
func testDefaultDenyWithoutAuthorizer(t *testing.T) {
	def := settings.NewDefinition(settings.PayScope(), mailScope())
	svc := settings.New(def, settings.NewMemoryStore())
	api := cmsadmin.NewConfigApi(svc, nil)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/config/:scope", api.GetConfig)
	r.PUT("/admin/config/:scope", api.UpdateConfig)

	for _, scope := range []string{"pay", "mail"} {
		w, env := do(t, r, http.MethodGet, "/admin/config/"+scope, "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for GET %s without authorizer, got %d (body %s)", scope, w.Code, w.Body.String())
		}
		if env.Code != 7 || env.Data["error"] != "forbidden" {
			t.Fatalf("expected forbidden envelope for GET %s, got %#v", scope, env)
		}

		w2, env2 := do(t, r, http.MethodPut, "/admin/config/"+scope, `{}`)
		if w2.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for PUT %s without authorizer, got %d (body %s)", scope, w2.Code, w2.Body.String())
		}
		if env2.Code != 7 || env2.Data["error"] != "forbidden" {
			t.Fatalf("expected forbidden envelope for PUT %s, got %#v", scope, env2)
		}
	}
}
