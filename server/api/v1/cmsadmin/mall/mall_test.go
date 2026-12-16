package mall

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/malladmin"
	"github.com/gin-gonic/gin"
)

// staticActor is a synthetic ActorResolver returning a fixed permission set and
// optional error, mirroring the test stand-ins of the sibling cmsadmin
// adapters.
type staticActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, s.err
}

var errResolve = errors.New("mall: resolve failed")

func wildcard() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func setOf(actions ...permissions.Action) *permissions.Set {
	return permissions.NewSet(actions...)
}

// newTestApi builds the adapter over a fresh in-memory store with the given
// actor. It returns the api, the store (for seeding) and a ready router.
func newTestApi(actor ActorResolver) (*MallApi, *malladmin.MemoryStore, *gin.Engine) {
	store := malladmin.NewMemoryStore()
	api := NewMallApi(malladmin.NewGoodsService(store), malladmin.NewOrderService(store), actor)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMallRouter(r.Group("/admin"), api)
	return api, store, r
}

type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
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
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errorCode(t *testing.T, env envelope) string {
	t.Helper()
	var d struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode error envelope %q: %v", env.Data, err)
	}
	return d.Error
}

func assertForbidden(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != "forbidden" {
		t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
	}
}

func assertUnauthorized(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != "unauthorized" {
		t.Fatalf("envelope = %+v, want code 7 / error unauthorized", env)
	}
}

func assertValidationFailed(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != "validation_failed" {
		t.Fatalf("envelope = %+v, want code 7 / error validation_failed", env)
	}
}

func assertNotFound(t *testing.T, w *httptest.ResponseRecorder, env envelope, code string) {
	t.Helper()
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != code {
		t.Fatalf("envelope = %+v, want code 7 / error %s", env, code)
	}
}

func fixedTime() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

func seedGoods(store *malladmin.MemoryStore, g malladmin.Goods) {
	store.SeedGoods(g)
}

// TestD09 is the D09 domain entry for the 后台商城 HTTP slice. It aggregates
// the seven acceptance slices the task pins (V38366/V38428/V38469/V38519/
// V38560/V38590/V38641), each with its positive case and its identity /
// permission / validation / not-found counter-examples.
func TestD09(t *testing.T) {
	t.Run("V38366", testV38366GoodsList)
	t.Run("V38428", testV38428CreateGoods)
	t.Run("V38469", testV38469BatchDeleteGoods)
	t.Run("V38519", testV38519UpdateGoods)
	t.Run("V38560", testV38560DeleteGoods)
	t.Run("V38590", testV38590OrdersList)
	t.Run("V38641", testV38641CompleteOrder)
}

func testV38366GoodsList(t *testing.T) {
	_, store, r := newTestApi(staticActor{id: 1, set: wildcard()})

	seedGoods(store, malladmin.Goods{ID: 2, Name: "alice", Type: malladmin.TypeEntity, Points: 100, Stock: 5, Sort: 1, Status: malladmin.StatusOnShelf, Ext: map[string]any{"spec": "red"}, CreatedAt: fixedTime(), UpdatedAt: fixedTime()})
	seedGoods(store, malladmin.Goods{ID: 1, Name: "bob", Type: malladmin.TypeCard, Points: 200, Stock: 1, Sort: 2, Status: malladmin.StatusOffShelf, CreatedAt: fixedTime(), UpdatedAt: fixedTime()})

	t.Run("success_structure", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/goods", "")
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var data struct {
			Items []goodsView    `json:"items"`
			Page  paginationView `json:"pagination"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode %q: %v", env.Data, err)
		}
		if len(data.Items) != 2 {
			t.Fatalf("items = %d, want 2", len(data.Items))
		}
		// Order: sort asc, id desc → sort=1 id=2 (alice), then sort=2 id=1 (bob).
		if data.Items[0].ID != 2 || data.Items[1].ID != 1 {
			t.Fatalf("order = [%d,%d], want [2,1]", data.Items[0].ID, data.Items[1].ID)
		}
		if data.Items[0].Name != "alice" || data.Items[0].Points != 100 || data.Items[0].Stock != 5 || data.Items[0].Sort != 1 || data.Items[0].Status != 1 {
			t.Fatalf("item[0] = %+v", data.Items[0])
		}
		if data.Items[0].Ext["spec"] != "red" {
			t.Fatalf("item[0].ext = %v, want spec=red", data.Items[0].Ext)
		}
		if data.Items[0].CreatedAt != "2026-01-02 03:04:05" || data.Items[0].UpdatedAt != "2026-01-02 03:04:05" {
			t.Fatalf("item[0] times = %q/%q", data.Items[0].CreatedAt, data.Items[0].UpdatedAt)
		}
		if data.Page.Page != 1 || data.Page.PerPage != 20 || data.Page.Total != 2 || data.Page.TotalPages != 1 {
			t.Fatalf("pagination = %+v", data.Page)
		}
	})

	t.Run("filters", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/goods?status=0&type=card", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var data struct {
			Items []goodsView    `json:"items"`
			Page  paginationView `json:"pagination"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if data.Page.Total != 1 || data.Items[0].ID != 1 || data.Items[0].Type != "card" {
			t.Fatalf("status=0&type=card = %+v, want [1]", data)
		}

		w, _ = do(t, r, http.MethodGet, "/admin/mall/goods?wd=ali", "")
		if w.Code != http.StatusOK {
			t.Fatalf("wd filter status = %d, want 200", w.Code)
		}
	})

	t.Run("unknown_query_key_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/goods?foo=1", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_status_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/goods?status=2", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_type_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/goods?type=bogus", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_page_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/goods?page=0", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_per_page_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/goods?per_page=101", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("unauthorized_401", func(t *testing.T) {
		_, _, r2 := newTestApi(staticActor{id: 1, err: errResolve})
		w, env := do(t, r2, http.MethodGet, "/admin/mall/goods", "")
		assertUnauthorized(t, w, env)
	})

	t.Run("forbidden_without_mall_read_403", func(t *testing.T) {
		_, _, r2 := newTestApi(staticActor{id: 1, set: setOf(mallActionGoodsCreate)})
		w, env := do(t, r2, http.MethodGet, "/admin/mall/goods", "")
		assertForbidden(t, w, env)
	})

	t.Run("default_deny_without_actor", func(t *testing.T) {
		_, _, r2 := newTestApi(nil)
		w, env := do(t, r2, http.MethodGet, "/admin/mall/goods", "")
		assertForbidden(t, w, env)
	})
}

func testV38428CreateGoods(t *testing.T) {
	t.Run("success_201", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/mall/goods", `{"name":"实物","type":"entity","points":100,"stock":5}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
		if env.Code != 0 {
			t.Fatalf("code = %d, want 0", env.Code)
		}
		var g goodsView
		if err := json.Unmarshal(env.Data, &g); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if g.ID != 1 || g.Name != "实物" || g.Type != "entity" || g.Points != 100 || g.Stock != 5 || g.Status != 1 {
			t.Fatalf("created = %+v", g)
		}
		if g.Ext == nil {
			t.Fatalf("ext must be non-nil object, got nil")
		}
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/mall/goods", `{"name":"x","type":"entity","points":1,"stock":1,"foo":2}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("missing_field_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/mall/goods", `{"name":"x","type":"entity","stock":1}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_type_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/mall/goods", `{"name":"x","type":"bogus","points":1,"stock":1}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("array_body_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/mall/goods", `[1,2,3]`)
		assertValidationFailed(t, w, env)
	})

	t.Run("forbidden_without_mall_create_403", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: setOf(mallActionGoodsList)})
		w, env := do(t, r, http.MethodPost, "/admin/mall/goods", `{"name":"x","type":"entity","points":1,"stock":1}`)
		assertForbidden(t, w, env)
	})
}

func testV38469BatchDeleteGoods(t *testing.T) {
	t.Run("success_deleted_count", func(t *testing.T) {
		_, store, r := newTestApi(staticActor{id: 1, set: wildcard()})
		seedGoods(store, malladmin.Goods{ID: 1, Name: "a", Type: malladmin.TypeEntity, Points: 1, Stock: 1, Status: malladmin.StatusOnShelf})
		seedGoods(store, malladmin.Goods{ID: 2, Name: "b", Type: malladmin.TypeEntity, Points: 1, Stock: 1, Status: malladmin.StatusOnShelf})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods", `{"ids":[1,2,999]}`)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var data struct {
			Deleted int64 `json:"deleted"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if data.Deleted != 2 {
			t.Fatalf("deleted = %d, want 2", data.Deleted)
		}
		if _, found, _ := store.GoodsFind(t.Context(), 1); found {
			t.Fatalf("goods 1 still present")
		}
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods", `{"ids":[1],"x":1}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("empty_ids_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods", `{"ids":[]}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("non_list_ids_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods", `{"ids":"1"}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("non_integer_element_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods", `{"ids":[1,"2"]}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("zero_element_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods", `{"ids":[0]}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("forbidden_without_mall_delete_403", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: setOf(mallActionGoodsList)})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods", `{"ids":[1]}`)
		assertForbidden(t, w, env)
	})
}

func testV38519UpdateGoods(t *testing.T) {
	t.Run("success_full_replace", func(t *testing.T) {
		_, store, r := newTestApi(staticActor{id: 1, set: wildcard()})
		seedGoods(store, malladmin.Goods{ID: 1, Name: "原", Type: malladmin.TypeEntity, Points: 100, Stock: 5, Status: malladmin.StatusOnShelf, Ext: map[string]any{"old": 1}})
		w, env := do(t, r, http.MethodPut, "/admin/mall/goods/1", `{"name":"新","type":"entity","points":200,"stock":3,"status":0}`)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var g goodsView
		if err := json.Unmarshal(env.Data, &g); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if g.ID != 1 || g.Name != "新" || g.Points != 200 || g.Stock != 3 || g.Status != 0 {
			t.Fatalf("updated = %+v", g)
		}
		if _, ok := g.Ext["old"]; ok {
			t.Fatalf("stale ext survived full replace: %v", g.Ext)
		}
	})

	t.Run("not_found_404", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPut, "/admin/mall/goods/999", `{"name":"x","type":"entity","points":1,"stock":1}`)
		assertNotFound(t, w, env, "not_found")
	})

	t.Run("non_numeric_id_404", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPut, "/admin/mall/goods/abc", `{"name":"x","type":"entity","points":1,"stock":1}`)
		assertNotFound(t, w, env, "not_found")
	})

	t.Run("bad_body_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPut, "/admin/mall/goods/1", `{"name":"x"}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("forbidden_without_mall_update_403", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: setOf(mallActionGoodsList)})
		w, env := do(t, r, http.MethodPut, "/admin/mall/goods/1", `{"name":"x","type":"entity","points":1,"stock":1}`)
		assertForbidden(t, w, env)
	})
}

func testV38560DeleteGoods(t *testing.T) {
	t.Run("success_200", func(t *testing.T) {
		_, store, r := newTestApi(staticActor{id: 1, set: wildcard()})
		seedGoods(store, malladmin.Goods{ID: 1, Name: "a", Type: malladmin.TypeEntity, Points: 1, Stock: 1, Status: malladmin.StatusOnShelf})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods/1", "")
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		if _, found, _ := store.GoodsFind(t.Context(), 1); found {
			t.Fatalf("goods 1 still present after delete")
		}
	})

	t.Run("not_found_404", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods/999", "")
		assertNotFound(t, w, env, "not_found")
	})

	t.Run("referenced_404", func(t *testing.T) {
		_, store, r := newTestApi(staticActor{id: 1, set: wildcard()})
		seedGoods(store, malladmin.Goods{ID: 1, Name: "实物", Type: malladmin.TypeEntity, Points: 100, Stock: 1, Status: malladmin.StatusOnShelf})
		store.SeedOrder(malladmin.Order{ID: 1, UserID: 7, GoodsID: 1, GoodsName: "实物", GoodsType: "entity", Points: 100, Quantity: 1, Status: malladmin.OrderPending})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods/1", "")
		assertNotFound(t, w, env, "mall_goods_in_use")
		if _, found, _ := store.GoodsFind(t.Context(), 1); !found {
			t.Fatalf("referenced goods 1 was deleted, want kept")
		}
	})

	t.Run("non_numeric_id_404", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods/abc", "")
		assertNotFound(t, w, env, "not_found")
	})

	t.Run("forbidden_without_mall_delete_403", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: setOf(mallActionGoodsList)})
		w, env := do(t, r, http.MethodDelete, "/admin/mall/goods/1", "")
		assertForbidden(t, w, env)
	})
}

func testV38590OrdersList(t *testing.T) {
	_, store, r := newTestApi(staticActor{id: 1, set: wildcard()})

	seedGoods(store, malladmin.Goods{ID: 10, Name: "实物", Type: malladmin.TypeEntity, Points: 100, Stock: 1, Status: malladmin.StatusOnShelf})
	store.SeedOrder(malladmin.Order{ID: 2, UserID: 7, GoodsID: 10, GoodsName: "实物", GoodsType: "entity", Points: 100, Quantity: 1, Status: malladmin.OrderPending, Snapshot: map[string]any{"goods_id": 10}, CreatedAt: fixedTime()})
	completedAt := fixedTime()
	store.SeedOrder(malladmin.Order{ID: 1, UserID: 8, GoodsID: 10, GoodsName: "实物", GoodsType: "entity", Points: 100, Quantity: 2, Status: malladmin.OrderCompleted, Snapshot: map[string]any{"goods_id": 10}, CompletedAt: &completedAt, CreatedAt: fixedTime()})

	t.Run("success_structure", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/orders", "")
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var data struct {
			Items []orderView    `json:"items"`
			Page  paginationView `json:"pagination"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(data.Items) != 2 {
			t.Fatalf("items = %d, want 2", len(data.Items))
		}
		// Order: id desc → 2 then 1.
		if data.Items[0].ID != 2 || data.Items[1].ID != 1 {
			t.Fatalf("order = [%d,%d], want [2,1]", data.Items[0].ID, data.Items[1].ID)
		}
		if data.Items[0].UserID != 7 || data.Items[0].GoodsID != 10 || data.Items[0].Quantity != 1 || data.Items[0].Status != 0 {
			t.Fatalf("item[0] = %+v", data.Items[0])
		}
		if data.Items[0].CompletedAt != nil {
			t.Fatalf("pending order completed_at = %v, want null", *data.Items[0].CompletedAt)
		}
		if data.Items[1].CompletedAt == nil {
			t.Fatalf("completed order completed_at = null, want set")
		}
		if data.Items[0].CreatedAt != "2026-01-02 03:04:05" {
			t.Fatalf("created_at = %q", data.Items[0].CreatedAt)
		}
	})

	t.Run("filters", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/orders?status=0&user_id=7", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var data struct {
			Page paginationView `json:"pagination"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if data.Page.Total != 1 {
			t.Fatalf("status=0&user_id=7 total = %d, want 1", data.Page.Total)
		}
	})

	t.Run("unknown_query_key_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/orders?foo=1", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_status_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/orders?status=3", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_user_id_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/mall/orders?user_id=0", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("forbidden_without_mall_order_read_403", func(t *testing.T) {
		_, _, r2 := newTestApi(staticActor{id: 1, set: setOf(mallActionGoodsList)})
		w, env := do(t, r2, http.MethodGet, "/admin/mall/orders", "")
		assertForbidden(t, w, env)
	})
}

func testV38641CompleteOrder(t *testing.T) {
	t.Run("success_status_0_to_1", func(t *testing.T) {
		_, store, r := newTestApi(staticActor{id: 1, set: wildcard()})
		store.SeedOrder(malladmin.Order{ID: 1, UserID: 7, GoodsID: 10, GoodsName: "实物", GoodsType: "entity", Points: 100, Quantity: 1, Status: malladmin.OrderPending, Snapshot: map[string]any{"goods_id": 10}, CreatedAt: fixedTime()})

		w, env := do(t, r, http.MethodPost, "/admin/mall/orders/1/complete", `{"delivery":{"consignee":"张三","tracking":"SF123"}}`)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var o orderView
		if err := json.Unmarshal(env.Data, &o); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if o.ID != 1 || o.Status != 1 {
			t.Fatalf("completed = %+v, want status 1", o)
		}
		if o.Delivery["consignee"] != "张三" || o.Delivery["tracking"] != "SF123" {
			t.Fatalf("delivery = %v", o.Delivery)
		}
		if o.CompletedAt == nil {
			t.Fatalf("completed_at = null, want set")
		}
	})

	t.Run("already_completed_0_rows_422", func(t *testing.T) {
		_, store, r := newTestApi(staticActor{id: 1, set: wildcard()})
		store.SeedOrder(malladmin.Order{ID: 1, UserID: 7, GoodsID: 10, GoodsName: "实物", GoodsType: "entity", Points: 100, Quantity: 1, Status: malladmin.OrderCompleted})

		w, env := do(t, r, http.MethodPost, "/admin/mall/orders/1/complete", `{"delivery":{}}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
		}
		if env.Code != 7 || errorCode(t, env) != "mall_order_not_pending" {
			t.Fatalf("envelope = %+v, want mall_order_not_pending", env)
		}
	})

	t.Run("not_found_404", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/mall/orders/999/complete", `{"delivery":{}}`)
		assertNotFound(t, w, env, "not_found")
	})

	t.Run("non_numeric_id_404", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/mall/orders/abc/complete", `{"delivery":{}}`)
		assertNotFound(t, w, env, "not_found")
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/mall/orders/1/complete", `{"delivery":{},"x":1}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("non_map_delivery_422", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/mall/orders/1/complete", `{"delivery":"nope"}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("forbidden_without_mall_order_manage_403", func(t *testing.T) {
		_, _, r := newTestApi(staticActor{id: 1, set: setOf(mallActionOrdersList)})
		w, env := do(t, r, http.MethodPost, "/admin/mall/orders/1/complete", `{"delivery":{}}`)
		assertForbidden(t, w, env)
	})
}
