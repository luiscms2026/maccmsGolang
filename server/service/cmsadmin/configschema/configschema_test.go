package configschema

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
)

// allScopes assembles the seven scopes this package owns into a Definition so
// the settings.Service whitelist/masking behaviour can be exercised exactly as
// the integrator will wire it. Assembling the Definition here is test-only
// wiring; the package itself never builds one.
func allScopes() *settings.Definition {
	return settings.NewDefinition(
		SiteScope(), LangScope(), TemplateScope(), MailScope(), SmsScope(), AiScope(), SecurityScope(),
	)
}

func newSvc(t *testing.T) *settings.Service {
	t.Helper()
	return settings.New(allScopes(), settings.NewMemoryStore())
}

// TestD01 is the D01 domain entry owned by this package: the seven remaining
// config scope whitelists plus the Validate cross-field checks. It covers
// V09088/V09221 (config scope read/update whitelist) and G05 (mail secret
// masking) through the settings.Service, and G06 (template/lang scope schema)
// plus the new Validate rules (lang/site publish consistency, mail/sms/ai
// driver registration, host SSRF) directly.
func TestD01(t *testing.T) {
	t.Run("V09088_V09221", func(t *testing.T) {
		t.Run("unknown_key_rejected_no_persist", testUnknownKeyRejected)
		t.Run("known_scalar_keys_accepted", testKnownScalarKeysAccepted)
		t.Run("scope_field_counts", testScopeFieldCounts)
	})
	t.Run("G05", func(t *testing.T) {
		t.Run("secret_fields_masked_on_read", testSecretFieldsMasked)
		t.Run("mask_empty_write_preserves_secret", testMaskEmptyWritePreservesSecret)
	})
	t.Run("G06", func(t *testing.T) {
		t.Run("template_lang_scope_schema", testTemplateLangScopeSchema)
		t.Run("lang_v11_effective_defaults", testLangV11EffectiveDefaults)
	})
	t.Run("N_validate", func(t *testing.T) {
		t.Run("lang_consistency", testValidateLangConsistency)
		t.Run("site_publish_consistency", testValidateSitePublish)
		t.Run("driver_registration", testValidateDriverRegistration)
		t.Run("host_ssrf", testValidateHostSSRF)
	})
}

// testUnknownKeyRejected proves the whitelist rejects an unregistered key in
// every scope with ErrUnknownKey (which the HTTP adapter maps to 422
// validation_failed) and writes nothing.
func testUnknownKeyRejected(t *testing.T) {
	scopes := []string{"site", "lang", "template", "mail", "sms", "ai", "security"}
	for _, scope := range scopes {
		svc := newSvc(t)
		before, err := svc.Get(context.Background(), scope)
		if err != nil {
			t.Fatalf("scope %s: Get: %v", scope, err)
		}
		if _, err := svc.Update(context.Background(), scope, map[string]any{"__not_a_key__": "x"}); !errors.Is(err, settings.ErrUnknownKey) {
			t.Fatalf("scope %s: expected ErrUnknownKey, got %v", scope, err)
		}
		after, err := svc.Get(context.Background(), scope)
		if err != nil {
			t.Fatalf("scope %s: Get after reject: %v", scope, err)
		}
		for k, v := range before {
			if av, ok := after[k]; !ok || !valueEqual(v, av) {
				t.Fatalf("scope %s: key %q changed after rejected update (before=%#v after=%#v)", scope, k, v, av)
			}
		}
	}
}

// testKnownScalarKeysAccepted proves each scope's whitelist admits its real
// keys (one representative scalar per scope).
func testKnownScalarKeysAccepted(t *testing.T) {
	cases := []struct {
		scope string
		key   string
		value any
	}{
		{"site", "name", "synthetic-site"},
		{"lang", "default", "zh-Hans"},
		{"template", "active", "default"},
		{"mail", "host", "smtp.example.test"},
		{"sms", "sign_name", "合成签名"},
		{"ai", "model", "gpt-4o-mini"},
		{"security", "csp_mode", "off"},
	}
	for _, c := range cases {
		svc := newSvc(t)
		if _, err := svc.Update(context.Background(), c.scope, map[string]any{c.key: c.value}); err != nil {
			t.Fatalf("scope %s key %s: expected accept, got %v", c.scope, c.key, err)
		}
	}
}

// testScopeFieldCounts locks the whitelist sizes so an accidental key removal
// or addition fails loudly.
func testScopeFieldCounts(t *testing.T) {
	want := map[string]int{
		"site": 27, "lang": 2, "template": 10, "mail": 28, "sms": 16, "ai": 28, "security": 41,
	}
	for name, n := range want {
		sc, _ := allScopes().Scope(name)
		if len(sc.Fields) != n {
			t.Fatalf("scope %s: expected %d fields, got %d", name, n, len(sc.Fields))
		}
	}
}

// secretKeys is the authoritative secret-field list per scope (v11 SCOPES
// `secret => true`).
var secretKeys = map[string][]string{
	"mail":     {"password", "unsubscribe_secret"},
	"sms":      {"access_key_secret", "tencent_v5_appkey"},
	"ai":       {"secret", "asr_secret"},
	"template": {"design_preview_secret"},
	"security": {"admin_audit_crypto_secret", "ad_click_token_secret"},
}

func testSecretFieldsMasked(t *testing.T) {
	for scope, keys := range secretKeys {
		svc := newSvc(t)
		seed := map[string]any{}
		for _, k := range keys {
			seed[k] = "real-" + k
		}
		if _, err := svc.Update(context.Background(), scope, seed); err != nil {
			t.Fatalf("scope %s: seed: %v", scope, err)
		}
		got, err := svc.GetForAdmin(context.Background(), scope)
		if err != nil {
			t.Fatalf("scope %s: GetForAdmin: %v", scope, err)
		}
		for _, k := range keys {
			if got[k] != settings.SecretMask {
				t.Fatalf("scope %s key %s: expected mask %q, got %#v", scope, k, settings.SecretMask, got[k])
			}
		}
	}
}

func testMaskEmptyWritePreservesSecret(t *testing.T) {
	for scope, keys := range secretKeys {
		for _, k := range keys {
			svc := newSvc(t)
			if _, err := svc.Update(context.Background(), scope, map[string]any{k: "real-" + k}); err != nil {
				t.Fatalf("scope %s key %s: seed: %v", scope, k, err)
			}
			// Mask write must not overwrite.
			if _, err := svc.Update(context.Background(), scope, map[string]any{k: settings.SecretMask}); err != nil {
				t.Fatalf("scope %s key %s: mask write: %v", scope, k, err)
			}
			real, _ := svc.Get(context.Background(), scope)
			if real[k] != "real-"+k {
				t.Fatalf("scope %s key %s: mask write overwrote (got %#v)", scope, k, real[k])
			}
			// Empty write must not overwrite.
			if _, err := svc.Update(context.Background(), scope, map[string]any{k: ""}); err != nil {
				t.Fatalf("scope %s key %s: empty write: %v", scope, k, err)
			}
			real, _ = svc.Get(context.Background(), scope)
			if real[k] != "real-"+k {
				t.Fatalf("scope %s key %s: empty write overwrote (got %#v)", scope, k, real[k])
			}
		}
	}
}

func testTemplateLangScopeSchema(t *testing.T) {
	// template.active default 'default'; design_preview_secret must be secret.
	tpl, _ := allScopes().Scope("template")
	if len(tpl.Fields) != 10 {
		t.Fatalf("template scope must have 10 fields, got %d", len(tpl.Fields))
	}
	if tpl.Fields[0].Name != "active" || tpl.Fields[0].Default != "default" {
		t.Fatalf("template.active default wrong: %#v", tpl.Fields[0])
	}
	var previewSecret bool
	for _, f := range tpl.Fields {
		if f.Name == "design_preview_secret" {
			previewSecret = f.Secret
		}
	}
	if !previewSecret {
		t.Fatalf("template.design_preview_secret must be secret")
	}

	// lang scope: enabled (string_list) then default (string).
	langSc, _ := allScopes().Scope("lang")
	if len(langSc.Fields) != 2 || langSc.Fields[0].Name != "enabled" || langSc.Fields[1].Name != "default" {
		t.Fatalf("lang scope fields wrong: %#v", langSc.Fields)
	}
}

// testLangV11EffectiveDefaults locks the P1 fix that lang.enabled/default carry
// the v11 langCeilingDefault values (9-language set + zh-Hans), so an empty
// store read and a default-only patch are both valid, matching v11's read path.
func testLangV11EffectiveDefaults(t *testing.T) {
	svc := newSvc(t)
	got, err := svc.Get(context.Background(), "lang")
	if err != nil {
		t.Fatalf("Get lang: %v", err)
	}
	enabled, ok := got["enabled"].([]string)
	if !ok || len(enabled) != 9 {
		t.Fatalf("lang.enabled default must be the 9-language set, got %#v", got["enabled"])
	}
	if got["default"] != "zh-Hans" {
		t.Fatalf("lang.default default must be zh-Hans, got %#v", got["default"])
	}

	// Validate on an empty patch (defaults only) must pass.
	if err := Validate("lang", map[string]any{}); err != nil {
		t.Fatalf("Validate(lang, {}) with v11 defaults must pass, got %v", err)
	}
	// A default-only partial patch must pass (enabled falls back to the ceiling).
	if err := Validate("lang", map[string]any{"default": "zh-Hans"}); err != nil {
		t.Fatalf("Validate(lang, {default:zh-Hans}) must pass, got %v", err)
	}
	// The read-modify-validate flow through settings.Service must stay valid.
	if _, err := svc.Update(context.Background(), "lang", map[string]any{"default": "zh-Hans"}); err != nil {
		t.Fatalf("Update(lang, {default:zh-Hans}): %v", err)
	}
	merged, err := svc.Get(context.Background(), "lang")
	if err != nil {
		t.Fatalf("Get lang after update: %v", err)
	}
	if err := Validate("lang", merged); err != nil {
		t.Fatalf("Validate on merged lang state must pass, got %v", err)
	}
}

func testValidateLangConsistency(t *testing.T) {
	cases := []struct {
		name    string
		patch   map[string]any
		wantErr error
	}{
		{"valid", map[string]any{"enabled": []any{"zh-Hans", "en"}, "default": "zh-Hans"}, nil},
		{"defaults_only", map[string]any{}, nil},
		{"empty_enabled", map[string]any{"enabled": []any{}, "default": "zh-Hans"}, ErrValidationFailed},
		{"default_not_enabled", map[string]any{"enabled": []any{"zh-Hans"}, "default": "en"}, ErrValidationFailed},
		{"lang_not_in_ceiling", map[string]any{"enabled": []any{"xx"}, "default": "xx"}, ErrValidationFailed},
		{"duplicate", map[string]any{"enabled": []any{"zh-Hans", "zh-Hans"}, "default": "zh-Hans"}, ErrValidationFailed},
		{"default_not_in_ceiling", map[string]any{"enabled": []any{"zh-Hans"}, "default": "xx"}, ErrValidationFailed},
	}
	for _, c := range cases {
		err := Validate("lang", c.patch)
		if !errors.Is(err, c.wantErr) {
			t.Fatalf("%s: expected %v, got %v", c.name, c.wantErr, err)
		}
	}
}

func testValidateSitePublish(t *testing.T) {
	validGroup := `[{"id":"g1","title":"主站","urls":["https://example.test/"]}]`
	cases := []struct {
		name    string
		patch   map[string]any
		wantErr error
	}{
		{"status_off_default_groups", map[string]any{"publish_status": false}, nil},
		{"status_on_no_groups", map[string]any{"publish_status": true}, ErrValidationFailed},
		{"status_on_empty_groups", map[string]any{"publish_status": true, "publish_groups": "[]"}, ErrValidationFailed},
		{"status_on_blank_groups", map[string]any{"publish_status": true, "publish_groups": ""}, ErrValidationFailed},
		{"status_on_invalid_json", map[string]any{"publish_status": true, "publish_groups": "not-json"}, ErrValidationFailed},
		{"status_on_valid_group", map[string]any{"publish_status": true, "publish_groups": validGroup}, nil},
		// assertPublishGroupsValid: invalid structure rejected regardless of status.
		{"status_off_invalid_json", map[string]any{"publish_status": false, "publish_groups": "not-json"}, ErrValidationFailed},
		{"status_off_non_object_rows", map[string]any{"publish_status": false, "publish_groups": `[1,2,3]`}, ErrValidationFailed},
		{"status_off_top_level_object", map[string]any{"publish_status": false, "publish_groups": `{"id":"g1"}`}, ErrValidationFailed},
		{"status_off_valid_group", map[string]any{"publish_status": false, "publish_groups": validGroup}, nil},
		// mixed rows: non-object row skipped, valid group still counted.
		{"mixed_rows_valid", map[string]any{"publish_status": true, "publish_groups": `[7, {"id":"g1","title":"t","urls":["https://e/"]}]`}, nil},
		// numeric id cast to string is accepted (v11 (string) cast).
		{"numeric_id_accepted", map[string]any{"publish_status": true, "publish_groups": `[{"id":123,"title":"t","urls":["https://e/"]}]`}, nil},
	}
	for _, c := range cases {
		err := Validate("site", c.patch)
		if !errors.Is(err, c.wantErr) {
			t.Fatalf("%s: expected %v, got %v", c.name, c.wantErr, err)
		}
	}
}

func testValidateDriverRegistration(t *testing.T) {
	cases := []struct {
		scope   string
		driver  string
		wantErr error
	}{
		{"mail", "", nil},
		{"mail", "smtp", nil},
		{"mail", "sendmail", ErrMailDriverInvalid},
		{"sms", "", nil},
		{"sms", "aliyun", nil},
		{"sms", "tencent", nil},
		{"sms", "tencent_v5", nil},
		{"sms", "twilio", ErrSmsDriverInvalid},
		{"ai", "openai_compatible", nil},
		{"ai", "anthropic", nil},
		{"ai", "gemini", nil},
		{"ai", "gpt-4", ErrAiDriverInvalid},
		{"ai", "", ErrAiDriverInvalid}, // ai has no empty escape hatch
	}
	for _, c := range cases {
		err := Validate(c.scope, map[string]any{"driver": c.driver})
		if !errors.Is(err, c.wantErr) {
			t.Fatalf("%s/%q: expected %v, got %v", c.scope, c.driver, c.wantErr, err)
		}
	}
}

func testValidateHostSSRF(t *testing.T) {
	// mail.host: literal loopback/private/link-local/metadata/non-canonical
	// rejected; hostname/empty allowed. Zoned IPv6 literals must be rejected
	// (netip.ParseAddr accepts the zone; Prefix.Contains strips it, so an
	// explicit zone check is required).
	mailCases := []struct {
		host    string
		wantErr error
	}{
		{"", nil},
		{"smtp.example.test", nil},
		{"127.0.0.1", ErrMailHostBlocked},
		{"10.0.0.1", ErrMailHostBlocked},
		{"192.168.1.1", ErrMailHostBlocked},
		{"169.254.169.254", ErrMailHostBlocked},
		{"::1", ErrMailHostBlocked},
		{"2130706433", ErrMailHostBlocked}, // non-canonical decimal 127.0.0.1
		{"::1%lo", ErrMailHostBlocked},     // zoned loopback
		{"fe80::1%eth0", ErrMailHostBlocked},
	}
	for _, c := range mailCases {
		err := Validate("mail", map[string]any{"host": c.host})
		if !errors.Is(err, c.wantErr) {
			t.Fatalf("mail host %q: expected %v, got %v", c.host, c.wantErr, err)
		}
	}

	// ai.endpoint / ai.asr_endpoint: protocol whitelist + literal IP blacklist.
	aiCases := []struct {
		key     string
		value   string
		wantErr error
	}{
		{"endpoint", "", nil},
		{"endpoint", "https://api.example.test/v1", nil},
		{"endpoint", "http://127.0.0.1/v1", ErrAiEndpointBlocked},
		{"endpoint", "http://169.254.169.254/", ErrAiEndpointBlocked},
		{"endpoint", "ftp://example.test/v1", ErrAiEndpointBlocked}, // non-http(s)
		{"asr_endpoint", "http://10.0.0.5/", ErrAiEndpointBlocked},
		{"asr_endpoint", "https://asr.example.test/", nil},
	}
	for _, c := range aiCases {
		err := Validate("ai", map[string]any{c.key: c.value})
		if !errors.Is(err, c.wantErr) {
			t.Fatalf("ai %s %q: expected %v, got %v", c.key, c.value, c.wantErr, err)
		}
	}
}

// valueEqual compares two settings values for the whitelist no-side-effect
// assertion (shallow equality is enough: defaults are scalars or short slices).
func valueEqual(a, b any) bool {
	as, aok := a.([]string)
	bs, bok := b.([]string)
	if aok || bok {
		if !aok || !bok || len(as) != len(bs) {
			return false
		}
		for i := range as {
			if as[i] != bs[i] {
				return false
			}
		}
		return true
	}
	return a == b
}
