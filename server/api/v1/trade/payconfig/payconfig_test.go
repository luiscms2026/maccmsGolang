package payconfig

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	payconfigsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/payconfig"
	"github.com/gin-gonic/gin"
)

// paySecretKeys is the authoritative 8-sensitive-key list (same as the service
// test) used to prove the frontend whitelist can never carry them.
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

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// fixedResolver resolves a fixed member user id (nil = guest).
type fixedResolver struct{ id *uint }

func (r fixedResolver) ResolveUser(*gin.Context) *uint { return r.id }

// spyService records PublicConfig invocations so tests can prove the adapter
// calls exactly the read path and never any write path.
type spyService struct {
	calls int
	err   error
}

func (s *spyService) PublicConfig(context.Context, *uint) (*payconfigsvc.PublicPayConfig, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return &payconfigsvc.PublicPayConfig{Enabled: true}, nil
}

// paymentDriverConstructor is the A02 boundary (same shape as the service
// test): a type satisfying it can build a payment driver. The adapter must
// never satisfy it.
type paymentDriverConstructor interface {
	MakeDriver(driver string) (any, error)
}

// seededService builds a real payconfig.Service over an in-memory store with
// one fully-configured epay channel (app id + gateway + secret) and a
// deterministic points provider (uid*7). The epay credential material is
// present in the store so the readiness filtering and the no-leak assertion are
// both observable: epay becomes the single ready channel, yet its credentials
// must never reach the response.
func seededService(t *testing.T) *payconfigsvc.Service {
	t.Helper()
	svc := payconfigsvc.New(settings.NewMemoryStore(), func(_ context.Context, uid uint64) (int64, error) {
		return int64(uid * 7), nil
	})
	if _, err := svc.Update(context.Background(), map[string]any{
		"enabled":          true,
		"min":              float64(10),
		"scale":            int64(100),
		"epay_app_id":      "synthetic-app-id",
		"epay_gateway_url": "https://pay.example.test/",
		"epay_secret":      "synthetic-secret",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return svc
}

func newRouter(api *PayConfigApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitPayConfigRouter(r.Group("/api"), api)
	return r
}

// envelope is the frontend v11-native body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

// do drives the real handler through a gin engine and decodes the envelope.
func do(t *testing.T, r *gin.Engine, method, path string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// TestD09 is the D09 domain entry owned by this package: the frontend pay-config
// endpoint (GET /api/trade/pay-config). It runs the acceptance V36709 from
// reference/raw/trace.tsv, including the A02 no-leak red line at the HTTP
// boundary.
func TestD09(t *testing.T) {
	t.Run("V36709", testD09V36709PayConfigEndpoint)
}

func testD09V36709PayConfigEndpoint(t *testing.T) {
	t.Run("guest_whitelist", testPayConfigGuestWhitelist)
	t.Run("logged_in_points", testPayConfigLoggedInPoints)
	t.Run("rejects_query_params", testPayConfigRejectsQueryParams)
	t.Run("service_error_maps_internal_error", testPayConfigServiceErrorMapsInternalError)
	t.Run("trace_id_reuse_and_generate", testPayConfigTraceID)
	t.Run("a02_no_leak_and_read_only", testPayConfigA02NoLeakReadOnly)
}

func testPayConfigGuestWhitelist(t *testing.T) {
	api := NewPayConfigApi(seededService(t), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, PayConfigPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
	if w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("X-Trace-Id header = %q, want %q", w.Header().Get("X-Trace-Id"), env.TraceID)
	}

	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	want := map[string]bool{
		"enabled": true, "is_login": true, "user_points": true,
		"min": true, "scale": true, "pay_types": true, "card": true,
	}
	if len(data) != len(want) {
		t.Fatalf("data has %d keys, want exactly %d: %#v", len(data), len(want), data)
	}
	for k := range data {
		if !want[k] {
			t.Fatalf("public config must only contain whitelisted keys, got extra %q", k)
		}
	}
	for k := range want {
		if _, ok := data[k]; !ok {
			t.Fatalf("public config missing whitelisted key %q", k)
		}
	}

	if data["is_login"] != false {
		t.Fatalf("guest is_login = %#v, want false", data["is_login"])
	}
	if data["user_points"] != float64(0) {
		t.Fatalf("guest user_points = %#v, want 0", data["user_points"])
	}

	// The one ready channel (epay) is listed, but only its display row.
	payTypes, ok := data["pay_types"].([]any)
	if !ok || len(payTypes) != 1 {
		t.Fatalf("expected exactly one ready channel, got %#v", data["pay_types"])
	}
}

func testPayConfigLoggedInPoints(t *testing.T) {
	uid := uint(42)
	api := NewPayConfigApi(seededService(t), fixedResolver{id: &uid})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, PayConfigPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data["is_login"] != true {
		t.Fatalf("logged-in is_login = %#v, want true", data["is_login"])
	}
	if data["user_points"] != float64(42*7) {
		t.Fatalf("user_points = %#v, want %d (from provider)", data["user_points"], 42*7)
	}
}

func testPayConfigRejectsQueryParams(t *testing.T) {
	api := NewPayConfigApi(&spyService{}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, PayConfigPath+"?foo=bar", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for query param", w.Code)
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if env.TraceID == "" || !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
}

func testPayConfigServiceErrorMapsInternalError(t *testing.T) {
	spy := &spyService{err: context.DeadlineExceeded}
	api := NewPayConfigApi(spy, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, PayConfigPath, nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if spy.calls != 1 {
		t.Fatalf("service called %d times, want 1", spy.calls)
	}
	// The underlying error text must never be echoed into the response.
	if strings.Contains(w.Body.String(), "DeadlineExceeded") || strings.Contains(w.Body.String(), "context deadline") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

func testPayConfigTraceID(t *testing.T) {
	api := NewPayConfigApi(&spyService{}, nil)
	r := newRouter(api)

	// Valid request trace id is reused.
	valid := strings.Repeat("a", 32)
	w, env := do(t, r, http.MethodGet, PayConfigPath, map[string]string{"X-Trace-Id": valid})
	if env.TraceID != valid {
		t.Fatalf("trace_id = %q, want reused %q", env.TraceID, valid)
	}
	if w.Header().Get("X-Trace-Id") != valid {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), valid)
	}

	// Invalid request trace id (uppercase) is replaced with a fresh lowercase one.
	w2, env2 := do(t, r, http.MethodGet, PayConfigPath, map[string]string{"X-Trace-Id": strings.Repeat("A", 32)})
	if env2.TraceID == strings.Repeat("A", 32) {
		t.Fatalf("uppercase trace id must not be reused: %q", env2.TraceID)
	}
	if !hexTraceID.MatchString(env2.TraceID) {
		t.Fatalf("generated trace_id = %q, want 32 lowercase hex", env2.TraceID)
	}
	if w2.Header().Get("X-Trace-Id") != env2.TraceID {
		t.Fatalf("X-Trace-Id = %q, want %q", w2.Header().Get("X-Trace-Id"), env2.TraceID)
	}
}

// testPayConfigA02NoLeakReadOnly is the A02 red line at the HTTP boundary: a
// store seeded with a real app id, gateway URL and secret still yields a
// response body with none of them; the GET path never writes (so it can never
// overwrite a stored value via mask/empty writeback and never touches
// payment_order.status), and the adapter type never satisfies a payment-driver
// constructor.
func testPayConfigA02NoLeakReadOnly(t *testing.T) {
	svc := seededService(t)
	api := NewPayConfigApi(svc, nil)
	r := newRouter(api)

	before, err := svc.Get(context.Background())
	if err != nil {
		t.Fatalf("Get before: %v", err)
	}
	if before["epay_secret"] != "synthetic-secret" {
		t.Fatalf("seed secret missing: %#v", before["epay_secret"])
	}

	w, _ := do(t, r, http.MethodGet, PayConfigPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	// The credential/merchant/appid/gateway material must never appear in the
	// response body, and neither must the literal synthetic secret value.
	lower := strings.ToLower(w.Body.String())
	for _, frag := range forbiddenSubstrings {
		if strings.Contains(lower, frag) {
			t.Fatalf("public config must not contain %q, got: %s", frag, w.Body.String())
		}
	}
	for _, key := range paySecretKeys {
		if strings.Contains(lower, key) {
			t.Fatalf("public config must not contain sensitive key %q", key)
		}
	}
	if strings.Contains(lower, "synthetic-secret") || strings.Contains(lower, "synthetic-app-id") || strings.Contains(lower, "pay.example.test") {
		t.Fatalf("public config leaked synthetic credential material: %s", w.Body.String())
	}

	// GET is read-only: the stored values are byte-for-byte unchanged, so no
	// mask/empty writeback could have overwritten anything and no order state
	// (payment_order.status) was reachable from this path.
	after, err := svc.Get(context.Background())
	if err != nil {
		t.Fatalf("Get after: %v", err)
	}
	for _, key := range []string{"epay_app_id", "epay_gateway_url", "epay_secret"} {
		if before[key] != after[key] {
			t.Fatalf("GET must not mutate %s: before %#v after %#v", key, before[key], after[key])
		}
	}

	// The adapter type must never satisfy a payment-driver constructor.
	if _, ok := any(api).(paymentDriverConstructor); ok {
		t.Fatalf("PayConfigApi must not satisfy a payment-driver constructor")
	}
}

// TestPayConfigCallsOnlyPublicConfig proves the adapter's only reachable
// service surface is the read path: after one request the spy records exactly
// one PublicConfig call and the adapter (whose Service interface exposes only
// PublicConfig) has no write method to invoke.
func TestPayConfigCallsOnlyPublicConfig(t *testing.T) {
	spy := &spyService{}
	api := NewPayConfigApi(spy, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, PayConfigPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if spy.calls != 1 {
		t.Fatalf("PublicConfig called %d times, want exactly 1", spy.calls)
	}
}
