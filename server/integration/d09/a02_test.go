package d09

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	admincards "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/cards"
	admincash "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/cash"
	adminmall "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/mall"
	cardsapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/cards"
	cashapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/cash"
	mallapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/mall"
	ordersapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/orders"
	payconfigapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/payconfig"
	unlockapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/unlock"
	upgradeapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/upgrade"

	cardsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cards"
	cashsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cash"
	mallsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/mall"
	malladmin "github.com/flipped-aurora/gin-vue-admin/server/service/trade/malladmin"
	ordersvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/order"
	payconfigsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/payconfig"
	unlocksvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
	upgradesvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
)

// ——— 前端 stub 服务（排除项 404 之前不会触发任何处理器，仅用于满足构造器的非空约束）———

type stubOrderResolver struct{ uid int64 }

func (r stubOrderResolver) ResolveUser(*gin.Context) (int64, bool) { return r.uid, true }

type stubPayConfigService struct{}

func (stubPayConfigService) PublicConfig(context.Context, *uint) (*payconfigsvc.PublicPayConfig, error) {
	return &payconfigsvc.PublicPayConfig{}, nil
}

type stubCardsService struct{}

func (stubCardsService) Redeem(context.Context, uint64, string, string) (*cardsvc.RedeemResult, error) {
	return &cardsvc.RedeemResult{}, nil
}

type stubCashService struct{}

func (stubCashService) Apply(context.Context, int64, int64, string, string, string) (*cashsvc.CashView, error) {
	return &cashsvc.CashView{}, nil
}
func (stubCashService) ListOwn(context.Context, int64, int, int) ([]*cashsvc.CashView, int64, error) {
	return nil, 0, nil
}
func (stubCashService) ShowOwn(context.Context, int64, int64) (*cashsvc.CashView, error) {
	return &cashsvc.CashView{}, nil
}
func (stubCashService) Cancel(context.Context, int64, int64) (*cashsvc.CashView, error) {
	return &cashsvc.CashView{}, nil
}

type stubGoodsLister struct{}

func (stubGoodsLister) ListForUser(context.Context, int, int, string) (*malladmin.GoodsPage, error) {
	return &malladmin.GoodsPage{}, nil
}

type stubRedeemer struct{}

func (stubRedeemer) Redeem(context.Context, int64, int64, int) (*mallsvc.Order, error) {
	return &mallsvc.Order{}, nil
}

type stubOrderLister struct{}

func (stubOrderLister) ListOwn(context.Context, int64, int, int) (*malladmin.OrderPage, error) {
	return &malladmin.OrderPage{}, nil
}
func (stubOrderLister) ShowOwn(context.Context, int64, int64) (*malladmin.Order, error) {
	return &malladmin.Order{}, nil
}

type stubUnlockService struct{}

func (stubUnlockService) Unlock(context.Context, int64, string, string, uint32, int, int) (*unlocksvc.UnlockResult, error) {
	return &unlocksvc.UnlockResult{}, nil
}

type stubUpgradeService struct{}

func (stubUpgradeService) Upgrade(context.Context, int64, int, string, string, time.Time) (upgradesvc.UpgradeResult, error) {
	return upgradesvc.UpgradeResult{}, nil
}

// a02Harness mounts every trade package's Init*Router onto a gin test engine —
// the frontend /api surface (orders, pay-config, cards, cash, mall, unlock,
// upgrade) and the admin /admin surface (cards, cash, mall) — wired against a
// real order.Service over an in-memory payment_order store. The A02-excluded
// payment-callback routes are NOT mounted by any of them; the returned store is
// the same store the real order service writes, so callers can assert
// payment_order.status stays untouched after hitting the excluded paths.
type a02Harness struct {
	engine *gin.Engine
	orders *ordersvc.Service
	store  *ordersvc.MemoryStore
}

func newA02Harness(t *testing.T) *a02Harness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()

	orderStore := ordersvc.NewMemoryStore()
	orderSvc := ordersvc.New(orderStore,
		ordersvc.ConfigFunc(func(context.Context) (ordersvc.PayConfig, error) {
			return ordersvc.PayConfig{Scale: 100, MinCents: 100, Driver: "alipay"}, nil
		}),
		ordersvc.ChannelCatalogFunc(func(string) bool { return true }),
		nil,
	)

	api := r.Group("/api")
	ordersapi.InitOrdersRouter(api, ordersapi.NewOrdersApi(orderSvc, stubOrderResolver{uid: 1}))
	payconfigapi.InitPayConfigRouter(api, payconfigapi.NewPayConfigApi(stubPayConfigService{}, nil))
	cardsapi.InitRedeemRouter(api, cardsapi.NewRedeemApi(stubCardsService{}, nil))
	cashapi.InitCashRouter(api, cashapi.NewCashApi(stubCashService{}, nil))
	mallapi.InitMallRouter(api, mallapi.NewMallApi(stubGoodsLister{}, stubRedeemer{}, stubOrderLister{}, nil))
	unlockapi.InitUnlockRouter(api, unlockapi.NewUnlockApi(stubUnlockService{}, nil))
	upgradeapi.InitUpgradeRouter(api, upgradeapi.NewUpgradeApi(stubUpgradeService{}, nil))

	// Admin /admin trade surface (the admin constructors tolerate nil deps —
	// the excluded routes 404 before any handler runs).
	admin := r.Group("/admin")
	admincards.InitCardsRouter(admin, admincards.NewCardsApi(nil, nil))
	admincash.InitCashRouter(admin, admincash.NewCashApi(nil, nil, nil))
	adminmall.InitMallRouter(admin, adminmall.NewMallApi(nil, nil, nil))

	return &a02Harness{engine: r, orders: orderSvc, store: orderStore}
}

// do issues a request against the engine and returns the status code.
func (h *a02Harness) do(t *testing.T, method, path string) int {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	h.engine.ServeHTTP(w, req)
	return w.Code
}

// assertAbsent asserts an A02-excluded route is not registered (404) and that a
// previously created payment_order's status is untouched.
func (h *a02Harness) assertAbsent(t *testing.T, method, path string) {
	t.Helper()
	if code := h.do(t, method, path); code != http.StatusNotFound {
		t.Fatalf("%s %s = %d, want 404 (A02-excluded, not registered)", method, path, code)
	}
	for _, o := range h.store.Snapshot() {
		if o.Status != ordersvc.StatusPending {
			t.Fatalf("payment_order %q status = %d after %s %s, want %d (unchanged)",
				o.Code, o.Status, method, path, ordersvc.StatusPending)
		}
	}
}

// testA02PayNotifyAbsent covers V36838 (POST) and V36906 (GET)
// /api/trade/pay/notify/:driver — the v11 payment-gateway callback (入账侧),
// A02-excluded and not registered.
func testA02PayNotifyAbsent(t *testing.T) {
	h := newA02Harness(t)

	// A real status=0 payment_order exists (created through the real order
	// service); the excluded notify routes must not change it.
	order, err := h.orders.CreateOrder(context.Background(), 1, 1000, nil, "", "")
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if order.Status != ordersvc.StatusPending {
		t.Fatalf("new order status = %d, want %d", order.Status, ordersvc.StatusPending)
	}

	h.assertAbsent(t, http.MethodPost, "/api/trade/pay/notify/alipay")
	h.assertAbsent(t, http.MethodGet, "/api/trade/pay/notify/alipay")
}

// testA02PaymentCallbacksAbsent covers V39075 (GET /admin/payment-callbacks),
// V39139 (GET /admin/payment-callbacks/:id) and V39174 (POST
// /admin/payment-callbacks/:id/replay) — the v11 admin payment-callback ledger
// list/replay (入账侧), A02-excluded and not registered.
func testA02PaymentCallbacksAbsent(t *testing.T) {
	h := newA02Harness(t)

	if _, err := h.orders.CreateOrder(context.Background(), 1, 1000, nil, "", ""); err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}

	h.assertAbsent(t, http.MethodGet, "/admin/payment-callbacks")
	h.assertAbsent(t, http.MethodGet, "/admin/payment-callbacks/1")
	h.assertAbsent(t, http.MethodPost, "/admin/payment-callbacks/1/replay")
}
