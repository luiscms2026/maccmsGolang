package mall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	mallsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/mall"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/malladmin"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// fixedNow is the deterministic clock handed to the redeem→admin sync so the
// redeem response's created_at/completed_at are assertable.
var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// noopLedger is a Ledger double that accepts every deduction (no 18-domain
// side effect), enough to let the real mall.Service redeem run end to end.
type noopLedger struct{}

func (noopLedger) Record(_ context.Context, _ int64, _, _ string, _ int64, _, _ string) error {
	return nil
}

// fakeMallStore is an in-memory mall.Store double for the redeem path. It holds
// goods/points, runs a single-shot conditional stock decrement plus the ledger
// deduction inside Exchange, and records failure orders. Delivery mirrors the
// production adapter's defaults: entity stays pending, vip/download_quota
// auto-deliver, card auto-delivers a synthetic card unless cardEmpty is set
// (then it reports ErrCardStockEmpty, modelling the empty card pool).
type fakeMallStore struct {
	mu        sync.Mutex
	goods     map[int64]mallsvc.Goods
	points    map[int64]int64
	nextID    int64
	failed    []mallsvc.ExchangeRequest
	cardEmpty bool
}

func newFakeMallStore() *fakeMallStore {
	return &fakeMallStore{goods: map[int64]mallsvc.Goods{}, points: map[int64]int64{}}
}

func (s *fakeMallStore) SeedGoods(g mallsvc.Goods) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.goods[g.ID] = g
}

func (s *fakeMallStore) SeedPoints(userID, points int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.points[userID] = points
}

func (s *fakeMallStore) Goods(_ context.Context, id int64) (mallsvc.Goods, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.goods[id]
	if !ok {
		return mallsvc.Goods{}, mallsvc.ErrGoodsUnavailable
	}
	return g, nil
}

func (s *fakeMallStore) UserPoints(_ context.Context, userID int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.points[userID], nil
}

func (s *fakeMallStore) Exchange(_ context.Context, req mallsvc.ExchangeRequest, ledger mallsvc.Ledger) (mallsvc.Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.goods[req.Goods.ID]
	if !ok {
		return mallsvc.Order{}, &mallsvc.ExchangeError{Err: mallsvc.ErrGoodsUnavailable}
	}
	if g.Stock < int64(req.Quantity) {
		return mallsvc.Order{}, &mallsvc.ExchangeError{Err: mallsvc.ErrStockInsufficient}
	}

	var delivery map[string]any
	switch g.Type {
	case mallsvc.TypeCard:
		if s.cardEmpty {
			return mallsvc.Order{}, &mallsvc.ExchangeError{Err: mallsvc.ErrCardStockEmpty, OrderWritten: true}
		}
		delivery = map[string]any{"type": "card", "card_no": "NO1", "card_pwd": "encrypted"}
	case mallsvc.TypeEntity:
		delivery = nil
	default: // vip / download_quota
		delivery = map[string]any{"type": g.Type}
	}

	g.Stock -= int64(req.Quantity)
	s.goods[g.ID] = g
	s.nextID++
	order := mallsvc.Order{
		ID:        s.nextID,
		UserID:    req.UserID,
		GoodsID:   req.Goods.ID,
		GoodsName: req.Goods.Name,
		GoodsType: req.Goods.Type,
		Points:    req.Points,
		Quantity:  req.Quantity,
		Status:    mallsvc.DeliveryStatus(delivery),
		Snapshot:  mallsvc.BuildSnapshot(req.Goods),
		Delivery:  delivery,
	}
	if req.Points > 0 {
		bizType, bizID, delta, idemKey, remark := mallsvc.LedgerArgs(order.ID, req.Points, req.Goods.Name)
		if err := ledger.Record(context.Background(), req.UserID, bizType, bizID, delta, idemKey, remark); err != nil {
			return mallsvc.Order{}, &mallsvc.ExchangeError{Err: err, OrderWritten: true}
		}
		s.points[req.UserID] -= req.Points
	}
	return order, nil
}

func (s *fakeMallStore) RecordFailure(_ context.Context, req mallsvc.ExchangeRequest, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = append(s.failed, req)
	return nil
}

// sharedRedeemer wraps the real mall.Service so a successful redeem is also
// visible to the malladmin read path. In production both stores wrap the same
// DB (the redeem's GormStore and malladmin's GormStore share the mall_order
// table), so the row the redeem commits is immediately readable by ShowOwn;
// this adapter reproduces that single-source-of-truth for the handler tests.
type sharedRedeemer struct {
	inner *mallsvc.Service
	admin *malladmin.MemoryStore
	now   func() time.Time
}

func (r sharedRedeemer) Redeem(ctx context.Context, uid, gid int64, qty int) (*mallsvc.Order, error) {
	o, err := r.inner.Redeem(ctx, uid, gid, qty)
	if err != nil {
		return nil, err
	}
	now := r.now()
	admin := malladmin.Order{
		ID:        o.ID,
		UserID:    o.UserID,
		GoodsID:   o.GoodsID,
		GoodsName: o.GoodsName,
		GoodsType: o.GoodsType,
		Points:    o.Points,
		Quantity:  o.Quantity,
		Status:    o.Status,
		Snapshot: map[string]any{
			"goods_id": o.Snapshot.GoodsID,
			"name":     o.Snapshot.Name,
			"type":     o.Snapshot.Type,
			"points":   o.Snapshot.Points,
			"ext":      o.Snapshot.Ext,
		},
		Delivery:  o.Delivery,
		Remarks:   o.Remarks,
		CreatedAt: now,
	}
	if o.Status == mallsvc.OrderCompleted {
		admin.CompletedAt = &now
	}
	r.admin.SeedOrder(admin)
	return o, nil
}

// seededMall carries the adapter plus both stores for side-effect assertions.
type seededMall struct {
	api        *MallApi
	adminStore *malladmin.MemoryStore
	mallStore  *fakeMallStore
}

// newAPI builds the adapter over the given stores with the given member.
func newAPI(adminStore *malladmin.MemoryStore, mallStore *fakeMallStore, uid int64, ok bool) *MallApi {
	goodsSvc := malladmin.NewGoodsService(adminStore)
	orderSvc := malladmin.NewOrderService(adminStore)
	redeemSvc := mallsvc.New(mallStore, noopLedger{})
	shared := sharedRedeemer{inner: redeemSvc, admin: adminStore, now: func() time.Time { return fixedNow }}
	return NewMallApi(goodsSvc, shared, orderSvc, stubResolver{userID: uid, ok: ok})
}

func newSeeded(t *testing.T, uid int64, ok bool) *seededMall {
	t.Helper()
	adminStore := malladmin.NewMemoryStore()
	mallStore := newFakeMallStore()
	return &seededMall{api: newAPI(adminStore, mallStore, uid, ok), adminStore: adminStore, mallStore: mallStore}
}

func newRouter(api *MallApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMallRouter(r.Group("/api"), api)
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

// paginationData is the v11 ApiResponse::paginated pagination block.
type paginationData struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"total_pages"`
}

// listData is the data shape of a paginated list response.
type listData struct {
	Items      json.RawMessage `json:"items"`
	Pagination paginationData  `json:"pagination"`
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
// points-mall endpoints GET /api/mall/goods (V38040), POST /api/mall/orders
// (V38082), GET /api/mall/orders (V38127) and GET /api/mall/orders/{id}
// (V38168) from reference/raw/trace.tsv.
func TestD09(t *testing.T) {
	t.Run("V38040", func(t *testing.T) {
		t.Run("public_on_shelf_list", testGoodsPublicList)
		t.Run("off_shelf_hidden", testGoodsOffShelfHidden)
		t.Run("default_and_explicit_pagination", testGoodsPagination)
		t.Run("extra_query_key_422", testGoodsExtraQueryKey)
		t.Run("bad_page_bounds_422", testGoodsBadPageBounds)
		t.Run("empty_page_value_422", testGoodsEmptyPageValue)
	})
	t.Run("V38082", func(t *testing.T) {
		t.Run("redeem_success_201", testRedeemSuccess)
		t.Run("redeem_snapshot_ext_filtered", testRedeemSnapshotExtFiltered)
		t.Run("redeem_entity_pending", testRedeemEntityPending)
		t.Run("redeem_off_shelf_404", testRedeemOffShelf404)
		t.Run("redeem_stock_insufficient_422", testRedeemStockInsufficient422)
		t.Run("redeem_points_insufficient_422", testRedeemPointsInsufficient422)
		t.Run("redeem_card_stock_empty_422", testRedeemCardStockEmpty422)
		t.Run("redeem_extra_key_422", testRedeemExtraKey422)
		t.Run("redeem_quantity_below_1_422", testRedeemQuantityBelow1)
		t.Run("redeem_missing_goods_id_422", testRedeemMissingGoodsID)
		t.Run("redeem_bad_goods_id_422", testRedeemBadGoodsID)
		t.Run("redeem_no_token_401", testRedeemNoToken401)
		t.Run("redeem_non_object_body_422", testRedeemNonObjectBody)
	})
	t.Run("V38127", func(t *testing.T) {
		t.Run("own_order_list", testOrdersOwnList)
		t.Run("orders_no_token_401", testOrdersNoToken401)
	})
	t.Run("V38168", func(t *testing.T) {
		t.Run("show_own_order", testShowOwnOrder)
		t.Run("show_other_user_404", testShowOtherUser404)
		t.Run("show_missing_404", testShowMissing404)
		t.Run("show_invalid_id_404", testShowInvalidID404)
		t.Run("show_no_token_401", testShowNoToken401)
	})
	t.Run("trace_id", testTraceID)
}

// ——— V38040: GET /api/mall/goods ———

// testGoodsPublicList is the V38040 positive example: only on-shelf rows are
// returned, ordered sort asc/id desc, with the frontend envelope and the
// paginated data shape.
func testGoodsPublicList(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.adminStore.SeedGoods(malladmin.Goods{ID: 1, Name: "会员卡", Type: malladmin.TypeCard, Points: 100, Stock: 5, Sort: 1, Status: malladmin.StatusOnShelf, Ext: map[string]any{"card_money": "10.00", "card_points": 100}})
	s.adminStore.SeedGoods(malladmin.Goods{ID: 2, Name: "实物", Type: malladmin.TypeEntity, Points: 50, Stock: 3, Sort: 0, Status: malladmin.StatusOnShelf})
	s.adminStore.SeedGoods(malladmin.Goods{ID: 3, Name: "下架", Type: malladmin.TypeEntity, Points: 50, Stock: 3, Sort: 0, Status: malladmin.StatusOffShelf})
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodGet, GoodsPath, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" || !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("envelope = %#v, want ok + 32-hex trace_id", env)
	}
	if w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), env.TraceID)
	}

	var ld listData
	if err := json.Unmarshal(env.Data, &ld); err != nil {
		t.Fatalf("decode list data %q: %v", env.Data, err)
	}
	if ld.Pagination.Total != 2 || ld.Pagination.Page != 1 || ld.Pagination.PerPage != 20 || ld.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v, want total=2 page=1 per_page=20 total_pages=1", ld.Pagination)
	}
	var items []goodsResponse
	if err := json.Unmarshal(ld.Items, &items); err != nil {
		t.Fatalf("decode items %q: %v", ld.Items, err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	// sort asc, id desc → sort=0 (id 2) first, then sort=1 (id 1).
	if items[0].ID != 2 || items[0].Name != "实物" {
		t.Fatalf("items[0] = %+v, want id=2 实物", items[0])
	}
	if items[1].ID != 1 || items[1].Name != "会员卡" {
		t.Fatalf("items[1] = %+v, want id=1 会员卡", items[1])
	}
	// ext delivery-rule whitelist: card keeps card_money/card_points only.
	if _, ok := items[1].Ext["card_money"]; !ok {
		t.Fatalf("card ext = %v, want card_money whitelist key", items[1].Ext)
	}
	if _, ok := items[1].Ext["card_mode"]; ok {
		t.Fatalf("card ext = %v, must not leak card_mode", items[1].Ext)
	}
	if items[0].CreatedAt == "" || items[0].UpdatedAt == "" {
		t.Fatalf("created_at/updated_at empty: %+v", items[0])
	}
}

// testGoodsOffShelfHidden locks the on-shelf filter: an off-shelf row is never
// returned by the public list.
func testGoodsOffShelfHidden(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.adminStore.SeedGoods(malladmin.Goods{ID: 1, Name: "下架", Type: malladmin.TypeEntity, Points: 50, Stock: 3, Sort: 0, Status: malladmin.StatusOffShelf})
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodGet, GoodsPath, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var ld listData
	if err := json.Unmarshal(env.Data, &ld); err != nil {
		t.Fatalf("decode list data: %v", err)
	}
	if ld.Pagination.Total != 0 {
		t.Fatalf("total = %d, want 0 (off-shelf hidden)", ld.Pagination.Total)
	}
	var items []goodsResponse
	if err := json.Unmarshal(ld.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("items = %d, want 0", len(items))
	}
}

// testGoodsPagination locks the page/per_page defaults and bounds.
func testGoodsPagination(t *testing.T) {
	s := newSeeded(t, 7, true)
	for i := int64(1); i <= 25; i++ {
		s.adminStore.SeedGoods(malladmin.Goods{ID: i, Name: "商品", Type: malladmin.TypeEntity, Points: 1, Stock: 1, Sort: 0, Status: malladmin.StatusOnShelf})
	}
	r := newRouter(s.api)

	// default page=1 per_page=20 → 20 items, total 25, total_pages 2.
	_, env := do(t, r, http.MethodGet, GoodsPath, "", nil)
	var ld listData
	if err := json.Unmarshal(env.Data, &ld); err != nil {
		t.Fatalf("decode list data: %v", err)
	}
	if ld.Pagination.Total != 25 || ld.Pagination.PerPage != 20 || ld.Pagination.TotalPages != 2 {
		t.Fatalf("pagination = %+v, want total=25 per_page=20 total_pages=2", ld.Pagination)
	}

	// explicit page=2 per_page=20 → 5 items.
	_, env2 := do(t, r, http.MethodGet, GoodsPath+"?page=2&per_page=20", "", nil)
	var ld2 listData
	if err := json.Unmarshal(env2.Data, &ld2); err != nil {
		t.Fatalf("decode list data: %v", err)
	}
	if ld2.Pagination.Page != 2 || ld2.Pagination.Total != 25 {
		t.Fatalf("pagination = %+v, want page=2 total=25", ld2.Pagination)
	}
	var items []goodsResponse
	if err := json.Unmarshal(ld2.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(items) != 5 {
		t.Fatalf("items = %d, want 5", len(items))
	}
}

// testGoodsExtraQueryKey locks the query key whitelist: any key beyond
// page/per_page is 422 validation_failed (v11 array_diff_key).
func testGoodsExtraQueryKey(t *testing.T) {
	s := newSeeded(t, 7, true)
	r := newRouter(s.api)

	for _, q := range []string{"?type=vip", "?wd=x", "?status=1"} {
		w, env := do(t, r, http.MethodGet, GoodsPath+q, "", nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("query %q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

// testGoodsBadPageBounds locks the Pagination bounds: page in [1,1e9],
// per_page in [1,100]; anything else is 422 validation_failed.
func testGoodsBadPageBounds(t *testing.T) {
	s := newSeeded(t, 7, true)
	r := newRouter(s.api)

	for _, q := range []string{"?page=0", "?page=-1", "?page=abc", "?page=1000000001", "?per_page=0", "?per_page=101", "?per_page=abc"} {
		w, env := do(t, r, http.MethodGet, GoodsPath+q, "", nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("query %q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

// testGoodsEmptyPageValue locks the array_key_exists + integer semantics: a
// present-but-empty page/per_page value is 422, not a silent default (v11
// casts the empty string to 0, which fails the Pagination egt:1 rule).
func testGoodsEmptyPageValue(t *testing.T) {
	s := newSeeded(t, 7, true)
	r := newRouter(s.api)

	for _, q := range []string{"?page=", "?per_page=", "?page=&per_page="} {
		w, env := do(t, r, http.MethodGet, GoodsPath+q, "", nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("query %q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

// ——— V38082: POST /api/mall/orders ———

func newTestGoods() mallsvc.Goods {
	return mallsvc.Goods{ID: 10, Name: "月卡", Type: mallsvc.TypeVip, Points: 100, Stock: 5, Status: mallsvc.StatusOnShelf, Ext: map[string]any{"days": 30}}
}

func newCardGoods() mallsvc.Goods {
	return mallsvc.Goods{ID: 20, Name: "卡密", Type: mallsvc.TypeCard, Points: 100, Stock: 5, Status: mallsvc.StatusOnShelf, Ext: map[string]any{
		"card_mode": "assign", "role_no": "letter", "role_pwd": "num", "card_money": "10.00", "card_points": 100,
	}}
}

// testRedeemSuccess is the V38082 positive example: a valid redeem returns 201
// with the created order (re-read through the member-view path, so it carries
// the real created_at/completed_at), and decrements the stock (the ledger
// deduction goes through the real mall.Service into the fake ledger).
func testRedeemSuccess(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(newTestGoods())
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":10}`, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	var data orderResponse
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode order data %q: %v", env.Data, err)
	}
	if data.ID == 0 || data.UserID != 7 || data.GoodsID != 10 || data.GoodsName != "月卡" ||
		data.Points != 100 || data.Quantity != 1 || data.Status != mallsvc.OrderCompleted {
		t.Fatalf("data = %+v, want id>0 user=7 goods=10 points=100 quantity=1 status=1", data)
	}
	// Real timestamps (v11 redeem() → formatForUser returns created_at and a
	// completed_at only when actually delivered).
	if data.CreatedAt != "2026-12-15 12:00:00" {
		t.Fatalf("created_at = %q, want %q", data.CreatedAt, "2026-12-15 12:00:00")
	}
	if data.CompletedAt == nil || *data.CompletedAt != "2026-12-15 12:00:00" {
		t.Fatalf("completed_at = %v, want %q", data.CompletedAt, "2026-12-15 12:00:00")
	}
	if snapGoodsID, ok := data.Snapshot["goods_id"]; !ok || snapGoodsID != float64(10) {
		t.Fatalf("snapshot = %v, want goods_id=10", data.Snapshot)
	}
	// Side effect: stock decremented 5 → 4.
	if s.mallStore.goods[10].Stock != 4 {
		t.Fatalf("stock = %d, want 4", s.mallStore.goods[10].Stock)
	}
	// No failure order recorded.
	if len(s.mallStore.failed) != 0 {
		t.Fatalf("failure orders = %d, want 0", len(s.mallStore.failed))
	}
}

// testRedeemSnapshotExtFiltered locks the P1 fix: the redeem response must
// strip the snapshot.ext delivery-rule keys (card_mode/role_no/role_pwd) the
// member must not see, exactly like GET /api/mall/orders/{id} does.
func testRedeemSnapshotExtFiltered(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(newCardGoods())
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":20}`, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	var data orderResponse
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode order data %q: %v", env.Data, err)
	}
	ext, ok := data.Snapshot["ext"].(map[string]any)
	if !ok {
		t.Fatalf("snapshot.ext = %#v, want map", data.Snapshot["ext"])
	}
	for _, hidden := range []string{"card_mode", "role_no", "role_pwd"} {
		if _, present := ext[hidden]; present {
			t.Fatalf("snapshot.ext leaked %q: %v", hidden, ext)
		}
	}
	if _, present := ext["card_money"]; !present {
		t.Fatalf("snapshot.ext = %v, want card_money kept", ext)
	}
	if _, present := ext["card_points"]; !present {
		t.Fatalf("snapshot.ext = %v, want card_points kept", ext)
	}
}

// testRedeemEntityPending locks the pending-vs-completed timestamp split: an
// entity redeem leaves the order status=0 with completed_at null (but a real
// created_at).
func testRedeemEntityPending(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(mallsvc.Goods{ID: 30, Name: "实物", Type: mallsvc.TypeEntity, Points: 50, Stock: 5, Status: mallsvc.StatusOnShelf})
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":30}`, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	var data orderResponse
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode order data %q: %v", env.Data, err)
	}
	if data.Status != mallsvc.OrderPending {
		t.Fatalf("status = %d, want %d (entity pending)", data.Status, mallsvc.OrderPending)
	}
	if data.CreatedAt != "2026-12-15 12:00:00" {
		t.Fatalf("created_at = %q, want real value", data.CreatedAt)
	}
	if data.CompletedAt != nil {
		t.Fatalf("completed_at = %v, want nil (entity not auto-delivered)", data.CompletedAt)
	}
}

// testRedeemOffShelf404 is the task's off-shelf positive case: an off-shelf
// goods maps to 404 mall_goods_unavailable with no write.
func testRedeemOffShelf404(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(mallsvc.Goods{ID: 10, Name: "下架", Type: mallsvc.TypeEntity, Points: 50, Stock: 5, Status: mallsvc.StatusOffShelf})
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":10}`, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "mall_goods_unavailable" {
		t.Fatalf("envelope = %#v, want error/mall_goods_unavailable", env)
	}
	if env.Message != "商品不存在或已下架" {
		t.Fatalf("message = %q, want %q", env.Message, "商品不存在或已下架")
	}
	if len(s.mallStore.failed) != 0 {
		t.Fatalf("failure orders = %d, want 0 (off-shelf is pre-transaction)", len(s.mallStore.failed))
	}
}

// testRedeemStockInsufficient422 is the task's stock-insufficiency positive
// case: a quantity beyond the stock maps to 422 mall_stock_insufficient and
// leaves no order (the pre-insert conditional update affects 0 rows).
func testRedeemStockInsufficient422(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(mallsvc.Goods{ID: 10, Name: "实物", Type: mallsvc.TypeEntity, Points: 50, Stock: 1, Status: mallsvc.StatusOnShelf})
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":10,"quantity":2}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "mall_stock_insufficient" {
		t.Fatalf("envelope = %#v, want error/mall_stock_insufficient", env)
	}
	if env.Message != "库存不足" {
		t.Fatalf("message = %q, want %q", env.Message, "库存不足")
	}
	if len(s.mallStore.failed) != 0 {
		t.Fatalf("failure orders = %d, want 0 (stock insufficiency is pre-insert)", len(s.mallStore.failed))
	}
}

// testRedeemPointsInsufficient422 locks the balance pre-check: a balance below
// the total cost maps to 422 points_insufficient_balance with no write.
func testRedeemPointsInsufficient422(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(newTestGoods()) // points 100
	s.mallStore.SeedPoints(7, 99)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":10}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "points_insufficient_balance" {
		t.Fatalf("envelope = %#v, want error/points_insufficient_balance", env)
	}
	if env.Message != "积分余额不足" {
		t.Fatalf("message = %q, want %q", env.Message, "积分余额不足")
	}
	if len(s.mallStore.failed) != 0 {
		t.Fatalf("failure orders = %d, want 0 (precheck leaves no order)", len(s.mallStore.failed))
	}
}

// testRedeemCardStockEmpty422 locks the mall_card_stock_empty → 422 mapping at
// the HTTP layer (a delivery failure after the insert, so a status=2 failure
// order is recorded and the original error stays the response).
func testRedeemCardStockEmpty422(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.cardEmpty = true
	s.mallStore.SeedGoods(newCardGoods())
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":20}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "mall_card_stock_empty" {
		t.Fatalf("envelope = %#v, want error/mall_card_stock_empty", env)
	}
	if env.Message != "没有符合条件的未售出卡密库存" {
		t.Fatalf("message = %q, want %q", env.Message, "没有符合条件的未售出卡密库存")
	}
	if len(s.mallStore.failed) != 1 {
		t.Fatalf("failure orders = %d, want 1 (delivery failure is post-insert)", len(s.mallStore.failed))
	}
}

// testRedeemExtraKey422 locks the two-key body whitelist: any key beyond
// goods_id/quantity is 422 validation_failed with no write.
func testRedeemExtraKey422(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(newTestGoods())
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":10,"extra":1}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if len(s.mallStore.failed) != 0 {
		t.Fatalf("failure orders = %d, want 0", len(s.mallStore.failed))
	}
}

// testRedeemQuantityBelow1 locks the quantity egt:1 rule (and the task's
// `数量<1 422`): quantity 0 / -1 / non-integer is 422 validation_failed.
func testRedeemQuantityBelow1(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(newTestGoods())
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	for _, body := range []string{`{"goods_id":10,"quantity":0}`, `{"goods_id":10,"quantity":-1}`, `{"goods_id":10,"quantity":"9"}`} {
		w, env := do(t, r, http.MethodPost, OrdersPath, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if len(s.mallStore.failed) != 0 {
		t.Fatalf("failure orders = %d, want 0", len(s.mallStore.failed))
	}
}

// testRedeemMissingGoodsID locks the goods_id require rule.
func testRedeemMissingGoodsID(t *testing.T) {
	s := newSeeded(t, 7, true)
	r := newRouter(s.api)

	for _, body := range []string{`{}`, `{"quantity":2}`} {
		w, env := do(t, r, http.MethodPost, OrdersPath, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
}

// testRedeemBadGoodsID locks the goods_id egt:1 rule.
func testRedeemBadGoodsID(t *testing.T) {
	s := newSeeded(t, 7, true)
	r := newRouter(s.api)

	for _, body := range []string{`{"goods_id":0}`, `{"goods_id":-1}`, `{"goods_id":"10"}`, `{"goods_id":1.5}`} {
		w, env := do(t, r, http.MethodPost, OrdersPath, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
}

// testRedeemNoToken401 is the task's identity counter-example: a nil resolver
// (default deny) and a resolver reporting a zero id both yield 401
// unauthenticated with no write.
func testRedeemNoToken401(t *testing.T) {
	s := newSeeded(t, 0, false)
	s.api.users = nil // default deny
	s.mallStore.SeedGoods(newTestGoods())
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":10}`, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
	if len(s.mallStore.failed) != 0 {
		t.Fatalf("failure orders = %d, want 0", len(s.mallStore.failed))
	}

	// A resolver that reports ok=true but a zero id is also default deny.
	zero := newSeeded(t, 0, true)
	zero.mallStore.SeedGoods(newTestGoods())
	zero.mallStore.SeedPoints(7, 1000)
	r2 := newRouter(zero.api)
	w2, env2 := do(t, r2, http.MethodPost, OrdersPath, `{"goods_id":10}`, nil)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("zero-id resolver status = %d, want 401 (body %s)", w2.Code, w2.Body.String())
	}
	if env2.Error != "unauthenticated" {
		t.Fatalf("zero-id resolver envelope = %#v, want unauthenticated", env2)
	}
}

// testRedeemNonObjectBody locks the body shape: a non-object JSON body is 422
// validation_failed with no write.
func testRedeemNonObjectBody(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(newTestGoods())
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	for _, body := range []string{`[]`, `"nope"`, `123`} {
		w, env := do(t, r, http.MethodPost, OrdersPath, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
}

// ——— V38127: GET /api/mall/orders ———

func seedOrder(id, userID int64) malladmin.Order {
	return malladmin.Order{
		ID: id, UserID: userID, GoodsID: 10, GoodsName: "月卡", GoodsType: "vip",
		Points: 100, Quantity: 1, Status: malladmin.OrderCompleted,
		Snapshot:  map[string]any{"goods_id": int64(10), "ext": map[string]any{"days": int64(30)}},
		Delivery:  map[string]any{"days": int64(30)},
		CreatedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	}
}

// testOrdersOwnList is the V38127 positive example: only the member's own
// orders are returned, id desc, in the paginated envelope.
func testOrdersOwnList(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.adminStore.SeedOrder(seedOrder(1, 7))
	s.adminStore.SeedOrder(seedOrder(2, 7))
	s.adminStore.SeedOrder(seedOrder(3, 8)) // foreign, must not appear
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodGet, OrdersPath, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	var ld listData
	if err := json.Unmarshal(env.Data, &ld); err != nil {
		t.Fatalf("decode list data: %v", err)
	}
	if ld.Pagination.Total != 2 {
		t.Fatalf("pagination total = %d, want 2 (foreign hidden)", ld.Pagination.Total)
	}
	var items []orderResponse
	if err := json.Unmarshal(ld.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	// id desc → 2 first, then 1.
	if items[0].ID != 2 || items[1].ID != 1 {
		t.Fatalf("items = [%d, %d], want [2, 1]", items[0].ID, items[1].ID)
	}
	if items[0].CreatedAt != "2026-12-15 12:00:00" {
		t.Fatalf("created_at = %q, want %q", items[0].CreatedAt, "2026-12-15 12:00:00")
	}
}

// testOrdersNoToken401 is the identity counter-example for the list path.
func testOrdersNoToken401(t *testing.T) {
	s := newSeeded(t, 0, false)
	s.api.users = nil
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodGet, OrdersPath, "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
}

// ——— V38168: GET /api/mall/orders/{id} ———

// testShowOwnOrder is the V38168 positive example: the owner reads back their
// own order with the full frontend shape.
func testShowOwnOrder(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.adminStore.SeedOrder(seedOrder(1, 7))
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodGet, OrdersPath+"/1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	var data orderResponse
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode order data %q: %v", env.Data, err)
	}
	if data.ID != 1 || data.UserID != 7 || data.GoodsName != "月卡" || data.Points != 100 {
		t.Fatalf("data = %+v, want id=1 user=7 name=月卡 points=100", data)
	}
	if data.CreatedAt != "2026-12-15 12:00:00" {
		t.Fatalf("created_at = %q", data.CreatedAt)
	}
}

// testShowOtherUser404 is the ownership counter-example: the same id requested
// by a different member against the SAME store is not_found 404, merged with
// the missing case. It seeds the order once and reads it as another user, so a
// store that ignored user_id (returned the row to anyone) would fail this test
// with a 200.
func testShowOtherUser404(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.adminStore.SeedOrder(seedOrder(1, 7))

	// Same store, different member identity.
	api := newAPI(s.adminStore, s.mallStore, 8, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, OrdersPath+"/1", "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "not_found" {
		t.Fatalf("envelope = %#v, want error/not_found", env)
	}
}

// testShowMissing404 is the query-boundary counter-example: an unknown id is
// not_found 404.
func testShowMissing404(t *testing.T) {
	s := newSeeded(t, 7, true)
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodGet, OrdersPath+"/999", "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "not_found" {
		t.Fatalf("envelope = %#v, want error/not_found", env)
	}
}

// testShowInvalidID404 locks the v11 route pattern (id => \d+): a non-digit id
// never reaches the controller and is reproduced as not_found 404.
func testShowInvalidID404(t *testing.T) {
	s := newSeeded(t, 7, true)
	r := newRouter(s.api)

	for _, id := range []string{"abc", "1.5", "-1", "0"} {
		w, env := do(t, r, http.MethodGet, OrdersPath+"/"+id, "", nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("id %q status = %d, want 404 (body %s)", id, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "not_found" {
			t.Fatalf("id %q envelope = %#v, want error/not_found", id, env)
		}
	}
}

// testShowNoToken401 is the identity counter-example for the detail path.
func testShowNoToken401(t *testing.T) {
	s := newSeeded(t, 0, false)
	s.api.users = nil
	r := newRouter(s.api)

	w, env := do(t, r, http.MethodGet, OrdersPath+"/1", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
}

// testTraceID verifies a valid request trace id is reused and an invalid one is
// replaced with a fresh lowercase one.
func testTraceID(t *testing.T) {
	s := newSeeded(t, 7, true)
	s.mallStore.SeedGoods(newTestGoods())
	s.mallStore.SeedPoints(7, 1000)
	r := newRouter(s.api)

	valid := strings.Repeat("a", 32)
	w, env := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":10}`, map[string]string{"X-Trace-Id": valid})
	if env.TraceID != valid {
		t.Fatalf("trace_id = %q, want reused %q", env.TraceID, valid)
	}
	if w.Header().Get("X-Trace-Id") != valid {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), valid)
	}

	w2, env2 := do(t, r, http.MethodPost, OrdersPath, `{"goods_id":10}`, map[string]string{"X-Trace-Id": strings.Repeat("A", 32)})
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
