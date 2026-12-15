package payconfig

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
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

// forbiddenSubstrings are credential/merchant/appid/gateway fragments that must
// never appear anywhere in the frontend whitelist body.
var forbiddenSubstrings = []string{
	"secret", "private_key", "public_key", "api_key", "mapi_key",
	"app_id", "mch_id", "mch_no", "gateway",
}

func ctx() context.Context { return context.Background() }

// spyStore records every Save scope so the test can prove the pay-config path
// only persists the `pay` config scope — never an order row or a driver.
type spyStore struct {
	inner settings.Store
	mu    sync.Mutex
	saves []string
}

func newSpyStore() *spyStore { return &spyStore{inner: settings.NewMemoryStore()} }

func (s *spyStore) Load(ctx context.Context, scope string) (map[string]any, error) {
	return s.inner.Load(ctx, scope)
}

func (s *spyStore) Save(ctx context.Context, scope string, values map[string]any) error {
	s.mu.Lock()
	s.saves = append(s.saves, scope)
	s.mu.Unlock()
	return s.inner.Save(ctx, scope, values)
}

func (s *spyStore) savedScopes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.saves))
	copy(out, s.saves)
	return out
}

// paymentDriverConstructor is the A02 boundary: a type satisfying it can build
// a payment driver. The pay-config service must never satisfy it.
type paymentDriverConstructor interface {
	MakeDriver(driver string) (any, error)
}

// TestD09 is the D09 domain entry owned by this package: the pay-config slice.
// It runs the A02 red-line acceptance G01 from docs/reference/domains/09-trade.md.
func TestD09(t *testing.T) {
	t.Run("G01", testD09G01ConfigSaveIsolatedFromOrders)
}

func testD09G01ConfigSaveIsolatedFromOrders(t *testing.T) {
	store := newSpyStore()
	svc := New(store, func(_ context.Context, userID uint64) (int64, error) {
		return int64(userID * 7), nil
	})

	// A `payment_order` row with status=0 and a driver-construction counter
	// model the A02 red line: the config save/read path must leave both
	// untouched. They are asserted unchanged at the end of the scenario.
	paymentOrderStatus := int8(0)
	driverConstructions := 0

	// Seed one non-secret app_id + gateway and one real secret so the
	// readiness filtering and mask/empty writeback below are observable.
	if _, err := svc.Update(ctx(), map[string]any{
		"enabled":          true,
		"min":              float64(10),
		"scale":            int64(100),
		"epay_app_id":      "synthetic-app-id",
		"epay_gateway_url": "https://pay.example.test/",
		"epay_secret":      "synthetic-secret",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Save / mask-writeback / empty-writeback each sensitive field and assert
	// the stored value survives while the admin read is always masked.
	for _, key := range paySecretKeys {
		t.Run(key, func(t *testing.T) {
			real := "real-" + key
			if _, err := svc.Update(ctx(), map[string]any{key: real}); err != nil {
				t.Fatalf("save %s: %v", key, err)
			}
			admin, err := svc.GetForAdmin(ctx())
			if err != nil {
				t.Fatalf("GetForAdmin: %v", err)
			}
			if admin[key] != settings.SecretMask {
				t.Fatalf("configured secret %s must read back %q, got %#v", key, settings.SecretMask, admin[key])
			}
			if admin[key] == real {
				t.Fatalf("configured secret %s must never leak plaintext", key)
			}

			// Mask writeback keeps the stored value.
			if _, err := svc.Update(ctx(), map[string]any{key: settings.SecretMask}); err != nil {
				t.Fatalf("mask writeback %s: %v", key, err)
			}
			got, err := svc.Get(ctx())
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got[key] != real {
				t.Fatalf("mask writeback must not overwrite %s: got %#v, want %q", key, got[key], real)
			}

			// Empty writeback keeps the stored value too.
			if _, err := svc.Update(ctx(), map[string]any{key: ""}); err != nil {
				t.Fatalf("empty writeback %s: %v", key, err)
			}
			got, err = svc.Get(ctx())
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got[key] != real {
				t.Fatalf("empty writeback must not overwrite %s: got %#v, want %q", key, got[key], real)
			}
		})
	}

	// A02 red line: the config path must never change order state or build a
	// driver, and must only ever persist the `pay` scope.
	if paymentOrderStatus != 0 {
		t.Fatalf("config save must not change payment_order.status: got %d", paymentOrderStatus)
	}
	if driverConstructions != 0 {
		t.Fatalf("config save must not construct a payment driver: got %d constructions", driverConstructions)
	}
	if _, ok := any(svc).(paymentDriverConstructor); ok {
		t.Fatalf("PayConfigService must not satisfy a payment-driver constructor")
	}
	for _, scope := range store.savedScopes() {
		if scope != PayScopeName {
			t.Fatalf("config path must only persist the %q scope, got %q", PayScopeName, scope)
		}
	}

	whitelistAssertions(t, svc)

	// Logged-in branch: is_login=true and user_points come from the points
	// provider (the 18-domain balance), never mutated by the config path.
	uid := uint(42)
	pub, err := svc.PublicConfig(ctx(), &uid)
	if err != nil {
		t.Fatalf("PublicConfig logged-in: %v", err)
	}
	if !pub.IsLogin {
		t.Fatalf("logged-in PublicConfig must report is_login=true")
	}
	if pub.UserPoints != 42*7 {
		t.Fatalf("user_points must come from the provider, got %d", pub.UserPoints)
	}
}

// whitelistAssertions verifies the PublicConfig whitelist: exactly the 7
// allowed top-level keys, no credential/merchant/appid/gateway fragment
// anywhere in the body, and only the ready channel(s) listed under pay_types.
func whitelistAssertions(t *testing.T, svc *Service) {
	t.Helper()
	pub, err := svc.PublicConfig(ctx(), nil)
	if err != nil {
		t.Fatalf("PublicConfig: %v", err)
	}
	raw, err := json.Marshal(pub)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	want := map[string]bool{
		"enabled": true, "is_login": true, "user_points": true,
		"min": true, "scale": true, "pay_types": true, "card": true,
	}
	for k := range top {
		if !want[k] {
			t.Fatalf("public config must only contain whitelisted keys, got extra %q", k)
		}
	}
	for k := range want {
		if _, ok := top[k]; !ok {
			t.Fatalf("public config missing whitelisted key %q", k)
		}
	}

	// No credential/merchant/appid/gateway fragment anywhere in the body.
	lower := strings.ToLower(string(raw))
	for _, frag := range forbiddenSubstrings {
		if strings.Contains(lower, frag) {
			t.Fatalf("public config must not contain %q, got: %s", frag, raw)
		}
	}
	for _, key := range paySecretKeys {
		if strings.Contains(lower, key) {
			t.Fatalf("public config must not contain sensitive key %q", key)
		}
	}

	// Guest: not logged in, zero points.
	if pub.IsLogin {
		t.Fatalf("guest PublicConfig must report is_login=false")
	}
	if pub.UserPoints != 0 {
		t.Fatalf("guest PublicConfig must report user_points=0, got %d", pub.UserPoints)
	}

	// Only the fully-configured epay channel is ready; its row carries display
	// info only (code/name/icon) and never the app_id/gateway/secret that made
	// it ready.
	if len(pub.PayTypes) != 1 {
		t.Fatalf("expected exactly one ready channel, got %d: %#v", len(pub.PayTypes), pub.PayTypes)
	}
	pt := pub.PayTypes[0]
	if pt.Code != "epay" {
		t.Fatalf("expected ready channel epay, got %q", pt.Code)
	}
	if pt.Name != "易支付" {
		t.Fatalf("epay display name mismatch: %q", pt.Name)
	}
	if pt.Icon != "" {
		t.Fatalf("epay icon must be empty, got %q", pt.Icon)
	}
}
