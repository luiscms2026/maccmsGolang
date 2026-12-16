package orders

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/coupon"
	ordersvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/order"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// testConfig is the synthetic config.pay slice the real order.Service reads:
// scale 100 (points per yuan), min 1 yuan (100 cents), default driver alipay.
func testConfig() ordersvc.PayConfig {
	return ordersvc.PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}
}

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// spyService records CreateOrder/ShowOrder invocations and returns fixed
// results, for the adapter wiring and error-mapping assertions.
type spyService struct {
	createResult *ordersvc.Order
	createErr    error
	showResult   *ordersvc.Order
	showErr      error
	createCalls  int
	showCalls    int
}

func (s *spyService) CreateOrder(_ context.Context, uid uint, amountCents int64, couponID *uint, payType, payment string) (*ordersvc.Order, error) {
	s.createCalls++
	if s.createErr != nil {
		return nil, s.createErr
	}
	return s.createResult, nil
}

func (s *spyService) ShowOrder(_ context.Context, uid uint, code string) (*ordersvc.Order, error) {
	s.showCalls++
	if s.showErr != nil {
		return nil, s.showErr
	}
	return s.showResult, nil
}

// seeded builds a handler over a real order.Service (MemoryStore + static
// config + alipay-only catalog), with the given member identity.
func seeded(t *testing.T, uid int64, ok bool) (*OrdersApi, *ordersvc.MemoryStore) {
	t.Helper()
	store := ordersvc.NewMemoryStore()
	svc := ordersvc.New(store,
		ordersvc.ConfigFunc(func(context.Context) (ordersvc.PayConfig, error) { return testConfig(), nil }),
		ordersvc.ChannelCatalogFunc(func(ch string) bool { return ch == "alipay" }),
		nil,
	)
	return NewOrdersApi(svc, stubResolver{userID: uid, ok: ok}), store
}

func newRouter(api *OrdersApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitOrdersRouter(r.Group("/api"), api)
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

// createData is the create success payload {id,code,price,points,pay_type,status}.
type createData struct {
	ID      int64  `json:"id"`
	Code    string `json:"code"`
	Price   string `json:"price"`
	Points  int64  `json:"points"`
	PayType string `json:"pay_type"`
	Status  int8   `json:"status"`
}

// showData is the show success payload {code,price,points,pay_type,status,paid_at}.
type showData struct {
	Code    string  `json:"code"`
	Price   string  `json:"price"`
	Points  int64   `json:"points"`
	PayType string  `json:"pay_type"`
	Status  int8    `json:"status"`
	PaidAt  *string `json:"paid_at"`
}

// do drives the real handler through a gin engine.
func do(t *testing.T, r *gin.Engine, method, path, body string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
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

// TestD09 is the D09 domain entry owned by this package: the frontend
// recharge-order endpoints POST /api/trade/orders (V36755) and
// GET /api/trade/orders/{code} (V36803) from reference/raw/trace.tsv.
func TestD09(t *testing.T) {
	t.Run("V36755", func(t *testing.T) {
		t.Run("create_success_side_effects", testCreateSuccessSideEffects)
		t.Run("create_extra_key_422", testCreateExtraKey422)
		t.Run("create_missing_amount_422", testCreateMissingAmount422)
		t.Run("create_below_min_422", testCreateBelowMin422)
		t.Run("create_bad_coupon_422", testCreateBadCoupon422)
		t.Run("create_fractional_price_normalized", testCreateFractionalPriceNormalized)
		t.Run("create_duplicate_submission_two_orders", testCreateDuplicateSubmission)
		t.Run("create_unauthenticated_401", testCreateUnauthenticated)
		t.Run("create_pay_driver_not_supported_422", testCreatePayDriverNotSupported)
		t.Run("create_coupon_not_applicable_422", testCreateCouponNotApplicable)
		t.Run("create_coupon_not_found_404", testCreateCouponNotFound)
		t.Run("create_overlength_fields_422", testCreateOverlengthFields)
		t.Run("create_non_object_body_422", testCreateNonObjectBody)
		t.Run("create_service_error_internal", testCreateServiceErrorInternal)
		t.Run("trace_id_reuse_and_generate", testTraceID)
	})
	t.Run("V36803", func(t *testing.T) {
		t.Run("show_own_order", testShowOwnOrder)
		t.Run("show_other_user_404", testShowOtherUser404)
		t.Run("show_missing_404", testShowMissing404)
		t.Run("show_invalid_code_shape_404", testShowInvalidCodeShape404)
		t.Run("show_unauthenticated_401", testShowUnauthenticated)
		t.Run("show_service_error_internal", testShowServiceErrorInternal)
	})
}

// testCreateSuccessSideEffects is the V36755 positive example: amount 10.00 元
// × scale 100 → points 1000, price normalized to "10", status=0, pay_type
// alipay (default driver), code unique, and the payment_order row is persisted.
// A02: the response has no pay_url field and no payment driver was constructed.
func testCreateSuccessSideEffects(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10}`, nil)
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
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), env.TraceID)
	}

	var data createData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.ID == 0 || data.Code == "" {
		t.Fatalf("data = %+v, want non-zero id and non-empty code", data)
	}
	if data.Price != "10" || data.Points != 1000 || data.PayType != "alipay" || data.Status != 0 {
		t.Fatalf("data = %+v, want price=10 points=1000 pay_type=alipay status=0", data)
	}

	// A02 red line: no pay_url key anywhere in the success data.
	var raw map[string]any
	if err := json.Unmarshal(env.Data, &raw); err != nil {
		t.Fatalf("decode raw data: %v", err)
	}
	if _, ok := raw["pay_url"]; ok {
		t.Fatalf("pay_url present in response: %s (A02 forbids it)", env.Data)
	}

	// Side effect: exactly one status=0 row persisted, matching the response.
	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("store has %d rows, want 1", len(rows))
	}
	row := rows[0]
	if row.Code != data.Code || row.Points != 1000 || row.Price != "10.00" || row.Status != ordersvc.StatusPending || row.UserID != 7 {
		t.Fatalf("persisted row = %+v, want code=%q points=1000 price=10.00 status=0 user=7",
			row, data.Code)
	}
}

// testCreateExtraKey422 locks the four-key whitelist: any key beyond
// amount/coupon_id/pay_type/payment is 422 validation_failed with no write.
func testCreateExtraKey422(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10,"extra":1}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows after extra key, want 0", store.Count())
	}
}

// testCreateMissingAmount422 locks the required amount: a body without amount
// is 422 validation_failed with no write.
func testCreateMissingAmount422(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows after missing amount, want 0", store.Count())
	}
}

// testCreateBelowMin422 locks the minimum-recharge negative case: amount below
// config.pay.min is 422 validation_failed with no write.
func testCreateBelowMin422(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":0.5}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows after below-min amount, want 0", store.Count())
	}
}

// testCreateBadCoupon422 locks the coupon_id egt:1 rule: a present coupon_id
// below 1 is 422 validation_failed with no write.
func testCreateBadCoupon422(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	for _, body := range []string{
		`{"amount":10,"coupon_id":0}`,
		`{"amount":10,"coupon_id":-1}`,
		`{"amount":10,"coupon_id":"9"}`,
	} {
		w, env := do(t, r, http.MethodPost, OrdersPath, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("coupon_id invalid status = %d, want 422 (body %s)", w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("coupon_id invalid envelope = %#v, want error/validation_failed", env)
		}
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows after invalid coupon_id, want 0", store.Count())
	}
}

// testCreateFractionalPriceNormalized locks the v11 price normalization: a
// fractional amount persists as the fixed two-decimal string but is returned as
// the normalized yuan string ("10.50" → "10.5").
func testCreateFractionalPriceNormalized(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":"10.50"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data createData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Price != "10.5" || data.Points != 1050 {
		t.Fatalf("data = %+v, want price=10.5 points=1050", data)
	}
	// The persisted price is the fixed two-decimal string, not the normalized form.
	rows := store.Snapshot()
	if len(rows) != 1 || rows[0].Price != "10.50" {
		t.Fatalf("persisted rows = %+v, want one row price=10.50", rows)
	}
}

// testCreateDuplicateSubmission verifies the no-dedup property: two identical
// submissions create two distinct orders (each with its own unique code), never
// one order being overwritten or collapsed.
func testCreateDuplicateSubmission(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	body := `{"amount":10}`
	w1, env1 := do(t, r, http.MethodPost, OrdersPath, body, nil)
	if w1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %s)", w1.Code, w1.Body.String())
	}
	var d1 createData
	if err := json.Unmarshal(env1.Data, &d1); err != nil {
		t.Fatalf("decode first data: %v", err)
	}

	w2, env2 := do(t, r, http.MethodPost, OrdersPath, body, nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("second status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	var d2 createData
	if err := json.Unmarshal(env2.Data, &d2); err != nil {
		t.Fatalf("decode second data: %v", err)
	}

	if d1.Code == d2.Code {
		t.Fatalf("two submissions produced the same code %q, want distinct codes", d1.Code)
	}
	if d1.ID == d2.ID {
		t.Fatalf("two submissions produced the same id %d, want distinct ids", d1.ID)
	}
	if store.Count() != 2 {
		t.Fatalf("store has %d rows after two submissions, want 2", store.Count())
	}
}

// testCreateUnauthenticated is the identity negative example: a nil resolver
// (default deny) yields 401 unauthenticated with no write.
func testCreateUnauthenticated(t *testing.T) {
	api, store := seeded(t, 0, false)
	api.users = nil // default deny
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10}`, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows after unauthenticated, want 0", store.Count())
	}
}

// testCreatePayDriverNotSupported locks the channel gate: a user-selected
// channel that is not open for payment is 422 pay_driver_not_supported with no
// write.
func testCreatePayDriverNotSupported(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10,"payment":"codepay"}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "pay_driver_not_supported" {
		t.Fatalf("envelope = %#v, want error/pay_driver_not_supported", env)
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows after driver rejection, want 0", store.Count())
	}
}

// testCreateCouponNotApplicable locks the coupon error mapping: a coupon
// pricing failure surfaced by the injected CouponPricer maps to
// coupon_not_applicable 422.
func testCreateCouponNotApplicable(t *testing.T) {
	spy := &spyService{createErr: coupon.NotApplicable(coupon.ReasonMinPrice)}
	api := NewOrdersApi(spy, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10,"coupon_id":5}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "coupon_not_applicable" {
		t.Fatalf("envelope = %#v, want error/coupon_not_applicable", env)
	}
	if spy.createCalls != 1 {
		t.Fatalf("CreateOrder called %d times, want 1", spy.createCalls)
	}
}

// testCreateCouponNotFound locks the coupon_not_found mapping: a coupon that
// does not exist (or is not the member's) maps to coupon_not_found 404.
func testCreateCouponNotFound(t *testing.T) {
	spy := &spyService{createErr: coupon.ErrCouponNotFound}
	api := NewOrdersApi(spy, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10,"coupon_id":999}`, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "coupon_not_found" {
		t.Fatalf("envelope = %#v, want error/coupon_not_found", env)
	}
	if spy.createCalls != 1 {
		t.Fatalf("CreateOrder called %d times, want 1", spy.createCalls)
	}
}

// testCreateOverlengthFields locks the v11 length caps (pay_type max 32,
// payment max 30): an over-length field is 422 validation_failed with no write.
func testCreateOverlengthFields(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	for _, body := range []string{
		`{"amount":10,"pay_type":"` + strings.Repeat("p", 33) + `"}`,
		`{"amount":10,"payment":"` + strings.Repeat("c", 31) + `"}`,
	} {
		w, env := do(t, r, http.MethodPost, OrdersPath, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("over-length field status = %d, want 422 (body %s)", w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("over-length field envelope = %#v, want error/validation_failed", env)
		}
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows after over-length field, want 0", store.Count())
	}
}

// testCreateNonObjectBody locks the body shape: a non-object JSON body (array or
// scalar) is 422 validation_failed with no write.
func testCreateNonObjectBody(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	for _, body := range []string{`[]`, `"nope"`, `123`} {
		w, env := do(t, r, http.MethodPost, OrdersPath, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("non-object body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("non-object body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if store.Count() != 0 {
		t.Fatalf("store has %d rows after non-object body, want 0", store.Count())
	}
}

// testCreateServiceErrorInternal verifies an unknown service error maps to a
// generic 500 internal_error without leaking the underlying text.
func testCreateServiceErrorInternal(t *testing.T) {
	spy := &spyService{createErr: errors.New("boom: secret detail")}
	api := NewOrdersApi(spy, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10}`, nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if strings.Contains(w.Body.String(), "boom") || strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

// testShowOwnOrder is the V36803 positive example: the owner reads back their
// own order by code with the v11 showOrder shape (code/price/points/pay_type/
// status/paid_at) and no pay_url.
func testShowOwnOrder(t *testing.T) {
	api, store := seeded(t, 7, true)
	r := newRouter(api)

	_, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10}`, nil)
	var created createData
	if err := json.Unmarshal(env.Data, &created); err != nil {
		t.Fatalf("decode create data: %v", err)
	}

	w, showEnv := do(t, r, http.MethodGet, OrdersPath+"/"+created.Code, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if showEnv.Status != "ok" {
		t.Fatalf("status = %q, want ok", showEnv.Status)
	}
	var data showData
	if err := json.Unmarshal(showEnv.Data, &data); err != nil {
		t.Fatalf("decode show data: %v", err)
	}
	if data.Code != created.Code || data.Price != "10" || data.Points != 1000 ||
		data.PayType != "alipay" || data.Status != 0 {
		t.Fatalf("data = %+v, want code=%q price=10 points=1000 pay_type=alipay status=0",
			data, created.Code)
	}
	if data.PaidAt != nil {
		t.Fatalf("paid_at = %v, want nil under A02", *data.PaidAt)
	}
	// A02: no pay_url key in the show response either.
	var raw map[string]any
	if err := json.Unmarshal(showEnv.Data, &raw); err != nil {
		t.Fatalf("decode raw show data: %v", err)
	}
	if _, ok := raw["pay_url"]; ok {
		t.Fatalf("pay_url present in show response: %s (A02 forbids it)", showEnv.Data)
	}
	if store.Count() != 1 {
		t.Fatalf("store has %d rows, want 1 (show must not write)", store.Count())
	}
}

// testShowOtherUser404 is the ownership negative example: the same code
// requested by a different member is not_found 404, merged with the missing
// case and never leaking the row.
func testShowOtherUser404(t *testing.T) {
	api, _ := seeded(t, 7, true)
	r := newRouter(api)

	_, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10}`, nil)
	var created createData
	if err := json.Unmarshal(env.Data, &created); err != nil {
		t.Fatalf("decode create data: %v", err)
	}

	// A different member (id 8) queries the same code.
	otherAPI, _ := seeded(t, 8, true)
	otherRouter := newRouter(otherAPI)
	w, showEnv := do(t, otherRouter, http.MethodGet, OrdersPath+"/"+created.Code, "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if showEnv.Status != "error" || showEnv.Error != "not_found" {
		t.Fatalf("envelope = %#v, want error/not_found", showEnv)
	}
}

// testShowMissing404 is the query-boundary negative example: an unknown code is
// not_found 404.
func testShowMissing404(t *testing.T) {
	api, _ := seeded(t, 7, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, OrdersPath+"/PAY20261215120000999999", "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "not_found" {
		t.Fatalf("envelope = %#v, want error/not_found", env)
	}
}

// testShowInvalidCodeShape404 locks the v11 route pattern (code =>
// [0-9A-Za-z]{1,30}): a code outside that shape never reaches the controller
// and is reproduced as not_found 404.
func testShowInvalidCodeShape404(t *testing.T) {
	api, _ := seeded(t, 7, true)
	r := newRouter(api)

	for _, code := range []string{"bad_code!", "bad-code", strings.Repeat("A", 31)} {
		path := OrdersPath + "/" + code
		w, env := do(t, r, http.MethodGet, path, "", nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("code %q status = %d, want 404 (body %s)", code, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "not_found" {
			t.Fatalf("code %q envelope = %#v, want error/not_found", code, env)
		}
	}
}

// testShowUnauthenticated is the identity negative example for the read path:
// a nil resolver yields 401 unauthenticated.
func testShowUnauthenticated(t *testing.T) {
	api, _ := seeded(t, 0, false)
	api.users = nil
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, OrdersPath+"/PAY20261215120000999999", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
}

// testShowServiceErrorInternal verifies an unknown service error on the show
// path maps to a generic 500 internal_error without leaking the text.
func testShowServiceErrorInternal(t *testing.T) {
	spy := &spyService{showErr: errors.New("boom: secret detail")}
	api := NewOrdersApi(spy, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, OrdersPath+"/PAY20261215120000999999", "", nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if strings.Contains(w.Body.String(), "boom") || strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
	if spy.showCalls != 1 {
		t.Fatalf("ShowOrder called %d times, want 1", spy.showCalls)
	}
}

// testTraceID verifies a valid request trace id is reused and an invalid one is
// replaced with a fresh lowercase one.
func testTraceID(t *testing.T) {
	api, _ := seeded(t, 7, true)
	r := newRouter(api)

	valid := strings.Repeat("a", 32)
	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10}`, map[string]string{"X-Trace-Id": valid})
	if env.TraceID != valid {
		t.Fatalf("trace_id = %q, want reused %q", env.TraceID, valid)
	}
	if w.Header().Get("X-Trace-Id") != valid {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), valid)
	}

	w2, env2 := do(t, r, http.MethodPost, OrdersPath, `{"amount":10}`, map[string]string{"X-Trace-Id": strings.Repeat("A", 32)})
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

// TestOrdersCallsOnlyCreateShow proves the adapter's only reachable service
// surface is CreateOrder and ShowOrder (the Service interface exposes nothing
// else, so the adapter can never reach pricing or persistence internals).
func TestOrdersCallsOnlyCreateShow(t *testing.T) {
	spy := &spyService{
		createResult: &ordersvc.Order{ID: 1, Code: "PAY1", Price: "10.00", Points: 1000, PayType: "alipay", Status: 0},
		showResult:   &ordersvc.Order{ID: 1, Code: "PAY1", Price: "10.00", Points: 1000, PayType: "alipay", Status: 0},
	}
	api := NewOrdersApi(spy, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"amount":10}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("create status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("create status = %q, want ok", env.Status)
	}
	if spy.createCalls != 1 {
		t.Fatalf("CreateOrder called %d times, want exactly 1", spy.createCalls)
	}

	w2, env2 := do(t, r, http.MethodGet, OrdersPath+"/PAY1", "", nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("show status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	if env2.Status != "ok" {
		t.Fatalf("show status = %q, want ok", env2.Status)
	}
	if spy.showCalls != 1 {
		t.Fatalf("ShowOrder called %d times, want exactly 1", spy.showCalls)
	}
}
