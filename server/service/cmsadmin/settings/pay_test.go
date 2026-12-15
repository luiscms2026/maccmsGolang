package settings

import (
	"context"
	"errors"
	"testing"
)

// paySecretKeys is the authoritative 8-sensitive-key list per
// docs/reference/raw/payment-fields.tsv.
var paySecretKeys = []string{
	"alipay_private_key",
	"alipay_public_key",
	"alipay_mapi_key",
	"weixin_api_key",
	"codepay_secret",
	"epay_secret",
	"jeepay_secret",
	"zhapay_secret",
}

func newPaySvc(t *testing.T) *Service {
	t.Helper()
	return New(NewDefinition(PayScope()), NewMemoryStore())
}

// seedPay writes synthetic values (including a secret and a couple of other
// keys) so later assertions can observe partial-update preservation.
func seedPay(t *testing.T, svc *Service) {
	t.Helper()
	_, err := svc.Update(context.Background(), "pay", map[string]any{
		"enabled":            true,
		"driver":             "epay",
		"min":                float64(20),
		"epay_app_id":        "synthetic-app-id",
		"epay_gateway_url":   "https://pay.example.test/",
		"epay_secret":        "synthetic-secret-value",
		"notify_rate_window": int64(120),
	})
	if err != nil {
		t.Fatalf("seedPay: %v", err)
	}
}

func TestPayScopeSchema(t *testing.T) {
	sc := PayScope()
	if len(sc.Fields) != 40 {
		t.Fatalf("expected 40 pay keys, got %d", len(sc.Fields))
	}

	secretSet := map[string]bool{}
	for _, k := range paySecretKeys {
		secretSet[k] = true
	}

	secretCount := 0
	secretNames := make(map[string]bool, 8)
	for _, f := range sc.Fields {
		if f.Secret {
			secretCount++
			secretNames[f.Name] = true
			if !secretSet[f.Name] {
				t.Fatalf("unexpected secret field %q", f.Name)
			}
		}
	}
	if secretCount != 8 {
		t.Fatalf("expected 8 sensitive keys, got %d", secretCount)
	}
	for _, k := range paySecretKeys {
		if !secretNames[k] {
			t.Fatalf("missing sensitive key %q", k)
		}
	}

	// Enum sets from the evidence.
	driver, _ := sc.field("driver")
	if len(driver.Enum) != 6 {
		t.Fatalf("driver must have 6 enum values, got %v", driver.Enum)
	}
	mode, _ := sc.field("alipay_mode")
	if len(mode.Enum) != 2 || mode.Enum[0] != "openapi" || mode.Enum[1] != "mapi" {
		t.Fatalf("alipay_mode enum wrong: %v", mode.Enum)
	}

	// Spot-check defaults.
	enabled, _ := sc.field("enabled")
	if enabled.Default != true {
		t.Fatalf("enabled default = %#v, want true", enabled.Default)
	}
	minf, _ := sc.field("min")
	if minf.Default != float64(10) || minf.Min == nil || *minf.Min != 0 {
		t.Fatalf("min defaults/bounds wrong: %#v", minf)
	}
	scale, _ := sc.field("scale")
	if scale.Default != int64(1) || scale.Min == nil || *scale.Min != 1 {
		t.Fatalf("scale defaults/bounds wrong: %#v", scale)
	}
	window, _ := sc.field("notify_rate_window")
	if window.Default != int64(60) || window.Min == nil || *window.Min != 1 {
		t.Fatalf("notify_rate_window defaults/bounds wrong: %#v", window)
	}
	pem, _ := sc.field("alipay_private_key")
	if !pem.Secret || pem.MaxLen != 4096 {
		t.Fatalf("alipay_private_key must be secret with max 4096: %#v", pem)
	}
}

func TestPayPartialUpdatePreservesOtherKeys(t *testing.T) {
	svc := newPaySvc(t)
	seedPay(t, svc)

	got, err := svc.Update(context.Background(), "pay", map[string]any{"epay_app_id": "updated-app-id"})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got["epay_app_id"] != "updated-app-id" {
		t.Fatalf("expected epay_app_id updated, got %#v", got["epay_app_id"])
	}

	real, err := svc.Get(context.Background(), "pay")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if real["driver"] != "epay" {
		t.Fatalf("partial update must preserve driver, got %#v", real["driver"])
	}
	if real["min"] != float64(20) {
		t.Fatalf("partial update must preserve min, got %#v", real["min"])
	}
	if real["epay_secret"] != "synthetic-secret-value" {
		t.Fatalf("partial update must preserve secret, got %#v", real["epay_secret"])
	}
	if real["notify_rate_window"] != int64(120) {
		t.Fatalf("partial update must preserve notify_rate_window, got %#v", real["notify_rate_window"])
	}
}

func TestPaySecretsMaskedOnRead(t *testing.T) {
	svc := newPaySvc(t)
	seedPay(t, svc)

	got, err := svc.GetForAdmin(context.Background(), "pay")
	if err != nil {
		t.Fatalf("GetForAdmin: %v", err)
	}
	if got["epay_secret"] != SecretMask {
		t.Fatalf("configured secret must be masked, got %#v", got["epay_secret"])
	}
	// Unconfigured secrets stay empty to distinguish "not configured".
	if got["alipay_private_key"] != "" {
		t.Fatalf("unconfigured secret must stay empty, got %#v", got["alipay_private_key"])
	}
	// Non-secret values are not masked.
	if got["epay_app_id"] != "synthetic-app-id" {
		t.Fatalf("non-secret epay_app_id must not be masked, got %#v", got["epay_app_id"])
	}
}

func TestPayMaskAndEmptyWriteKeepStoredSecret(t *testing.T) {
	for _, key := range paySecretKeys {
		t.Run(key, func(t *testing.T) {
			svc := newPaySvc(t)
			seedPay(t, svc)

			// First set a real value for this secret key.
			if _, err := svc.Update(context.Background(), "pay", map[string]any{key: "real-" + key}); err != nil {
				t.Fatalf("seed secret %s: %v", key, err)
			}
			// Mask write must not overwrite.
			if _, err := svc.Update(context.Background(), "pay", map[string]any{key: SecretMask}); err != nil {
				t.Fatalf("mask write %s: %v", key, err)
			}
			real, _ := svc.Get(context.Background(), "pay")
			if real[key] != "real-"+key {
				t.Fatalf("mask write must not overwrite %s, got %#v", key, real[key])
			}
			// Empty write must not overwrite either.
			if _, err := svc.Update(context.Background(), "pay", map[string]any{key: ""}); err != nil {
				t.Fatalf("empty write %s: %v", key, err)
			}
			real, _ = svc.Get(context.Background(), "pay")
			if real[key] != "real-"+key {
				t.Fatalf("empty write must not overwrite %s, got %#v", key, real[key])
			}
		})
	}
}

func TestPayValidation(t *testing.T) {
	svc := newPaySvc(t)

	// enum
	if _, err := svc.Update(context.Background(), "pay", map[string]any{"driver": "bitcoin"}); !errors.Is(err, ErrInvalidEnum) {
		t.Fatalf("expected ErrInvalidEnum for bad driver, got %v", err)
	}
	if _, err := svc.Update(context.Background(), "pay", map[string]any{"alipay_mode": "mapi"}); err != nil {
		t.Fatalf("valid alipay_mode must be accepted: %v", err)
	}

	// decimal: v11 isDecimal requires >= 0 (negative is not a valid decimal)
	if _, err := svc.Update(context.Background(), "pay", map[string]any{"min": float64(-1)}); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("expected ErrTypeMismatch for negative min, got %v", err)
	}
	if _, err := svc.Update(context.Background(), "pay", map[string]any{"min": "10.5"}); err != nil {
		t.Fatalf("decimal string must be accepted: %v", err)
	}
	if _, err := svc.Update(context.Background(), "pay", map[string]any{"min": "10.555"}); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("expected ErrTypeMismatch for 3-decimal-place min, got %v", err)
	}

	// int: scale min 1
	if _, err := svc.Update(context.Background(), "pay", map[string]any{"scale": int64(0)}); !errors.Is(err, ErrOutOfRange) {
		t.Fatalf("expected ErrOutOfRange for scale 0, got %v", err)
	}

	// url: format + pseudo-scheme rejection
	if _, err := svc.Update(context.Background(), "pay", map[string]any{"card_url": "javascript:alert(1)"}); !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("expected ErrInvalidURL for javascript: card_url, got %v", err)
	}
	if _, err := svc.Update(context.Background(), "pay", map[string]any{"card_url": "https://card.example.test/buy"}); err != nil {
		t.Fatalf("valid card_url must be accepted: %v", err)
	}

	// string max length
	long := make([]byte, 65)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := svc.Update(context.Background(), "pay", map[string]any{"epay_app_id": string(long)}); !errors.Is(err, ErrTooLong) {
		t.Fatalf("expected ErrTooLong for 65-byte epay_app_id, got %v", err)
	}
}

func TestPayUnknownKeyRejectionNoSideEffect(t *testing.T) {
	svc := newPaySvc(t)
	seedPay(t, svc)

	before, _ := svc.Get(context.Background(), "pay")
	_, err := svc.Update(context.Background(), "pay", map[string]any{
		"epay_app_id": "changed",
		"not_a_key":   "x",
	})
	if !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("expected ErrUnknownKey, got %v", err)
	}
	after, _ := svc.Get(context.Background(), "pay")
	if after["epay_app_id"] != before["epay_app_id"] {
		t.Fatalf("failed update must not write any key")
	}
}
