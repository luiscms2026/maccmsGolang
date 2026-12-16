package malladmin

import (
	"context"
	"errors"
	"testing"
)

func TestGoodsCreateValidTypes(t *testing.T) {
	cases := []struct {
		name    string
		in      GoodsInput
		wantExt map[string]any
	}{
		{
			name: "entity_passthrough_ext",
			in: GoodsInput{
				Name: "实物商品", Type: TypeEntity, Points: 100, Stock: 5, Status: StatusOnShelf,
				Ext: map[string]any{"spec": "red", "weight": 1},
			},
			wantExt: map[string]any{"spec": "red", "weight": 1},
		},
		{
			name: "download_quota_normalized",
			in: GoodsInput{
				Name: "下载额度", Type: TypeDownloadQuota, Points: 200, Stock: 3, Status: StatusOnShelf,
				Ext: map[string]any{"quota": 10},
			},
			wantExt: map[string]any{"quota": int64(10)},
		},
		{
			name: "card_generate_normalized",
			in: GoodsInput{
				Name: "充值卡", Type: TypeCard, Points: 300, Stock: 9, Status: StatusOnShelf,
				Ext: map[string]any{"card_money": 50.5, "card_points": 500, "role_no": "letter", "role_pwd": "num"},
			},
			wantExt: map[string]any{"card_mode": "generate", "card_money": "50.50", "card_points": int64(500), "role_no": "letter", "role_pwd": "num"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewGoodsService(NewMemoryStore())
			g, err := svc.Create(context.Background(), tc.in)
			if err != nil {
				t.Fatalf("Create err = %v, want nil", err)
			}
			if g.ID == 0 {
				t.Fatalf("ID = 0, want assigned")
			}
			for k, v := range tc.wantExt {
				if got, ok := g.Ext[k]; !ok || got != v {
					t.Fatalf("ext[%q] = %v, want %v", k, got, v)
				}
			}
		})
	}
}

func TestGoodsCreateVipRequiresEnabledPaidGroup(t *testing.T) {
	ctx := context.Background()

	t.Run("valid_group", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedGroup(3, true)
		svc := NewGoodsService(store)
		g, err := svc.Create(ctx, GoodsInput{Name: "VIP月卡", Type: TypeVip, Points: 1000, Stock: 1, Status: StatusOnShelf,
			Ext: map[string]any{"group_id": 3, "days": 30}})
		if err != nil {
			t.Fatalf("Create err = %v, want nil", err)
		}
		if g.Ext["group_id"] != int64(3) || g.Ext["days"] != int64(30) {
			t.Fatalf("ext = %v, want group_id=3 days=30", g.Ext)
		}
	})

	t.Run("disabled_group_422", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedGroup(3, false)
		svc := NewGoodsService(store)
		_, err := svc.Create(ctx, GoodsInput{Name: "VIP月卡", Type: TypeVip, Points: 1000, Stock: 1, Status: StatusOnShelf,
			Ext: map[string]any{"group_id": 3, "days": 30}})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("group_id_below_min_422", func(t *testing.T) {
		svc := NewGoodsService(NewMemoryStore())
		_, err := svc.Create(ctx, GoodsInput{Name: "VIP", Type: TypeVip, Points: 1000, Stock: 1, Status: StatusOnShelf,
			Ext: map[string]any{"group_id": 2, "days": 30}})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("missing_days_and_duration_422", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedGroup(3, true)
		svc := NewGoodsService(store)
		_, err := svc.Create(ctx, GoodsInput{Name: "VIP", Type: TypeVip, Points: 1000, Stock: 1, Status: StatusOnShelf,
			Ext: map[string]any{"group_id": 3}})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}
	})
}

func TestGoodsCreateInvalidFields422(t *testing.T) {
	cases := []struct {
		name string
		in   GoodsInput
	}{
		{"empty_name", GoodsInput{Name: "", Type: TypeEntity, Points: 1, Stock: 1, Status: StatusOnShelf}},
		{"unknown_type", GoodsInput{Name: "x", Type: "foo", Points: 1, Stock: 1, Status: StatusOnShelf}},
		{"negative_points", GoodsInput{Name: "x", Type: TypeEntity, Points: -1, Stock: 1, Status: StatusOnShelf}},
		{"negative_stock", GoodsInput{Name: "x", Type: TypeEntity, Points: 1, Stock: -1, Status: StatusOnShelf}},
		{"bad_status", GoodsInput{Name: "x", Type: TypeEntity, Points: 1, Stock: 1, Status: 2}},
		{"download_quota_zero", GoodsInput{Name: "x", Type: TypeDownloadQuota, Points: 1, Stock: 1, Status: StatusOnShelf, Ext: map[string]any{"quota": 0}}},
		{"card_generate_zero_points", GoodsInput{Name: "x", Type: TypeCard, Points: 1, Stock: 1, Status: StatusOnShelf, Ext: map[string]any{"card_money": 0, "card_points": 0}}},
		{"card_bad_mode", GoodsInput{Name: "x", Type: TypeCard, Points: 1, Stock: 1, Status: StatusOnShelf, Ext: map[string]any{"card_mode": "foo", "card_money": 0, "card_points": 1}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewGoodsService(NewMemoryStore())
			_, err := svc.Create(context.Background(), tc.in)
			if !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("err = %v, want ErrValidationFailed", err)
			}
		})
	}
}

func TestGoodsUpdateFullReplaceAndNotFound(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewGoodsService(store)

	created, err := svc.Create(ctx, GoodsInput{Name: "原商品", Type: TypeEntity, Points: 100, Stock: 5, Status: StatusOnShelf, Ext: map[string]any{"a": 1}})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}

	// Full replace: every field changes, ext replaced (not merged).
	updated, err := svc.Update(ctx, created.ID, GoodsInput{Name: "新商品", Type: TypeDownloadQuota, Points: 200, Stock: 3, Status: StatusOffShelf, Ext: map[string]any{"quota": 7}})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if updated.Name != "新商品" || updated.Type != TypeDownloadQuota || updated.Points != 200 || updated.Stock != 3 || updated.Status != StatusOffShelf {
		t.Fatalf("updated = %+v, want full replace", updated)
	}
	if _, ok := updated.Ext["a"]; ok {
		t.Fatalf("ext still has old key 'a': %v", updated.Ext)
	}
	if updated.Ext["quota"] != int64(7) {
		t.Fatalf("ext quota = %v, want 7", updated.Ext["quota"])
	}

	// Update non-existent → 404.
	_, err = svc.Update(ctx, 9999, GoodsInput{Name: "x", Type: TypeEntity, Points: 1, Stock: 1, Status: StatusOnShelf})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update missing err = %v, want ErrNotFound", err)
	}
	if Code(err) != "not_found" || HTTPStatus(err) != 404 {
		t.Fatalf("code/status = %q/%d, want not_found/404", Code(err), HTTPStatus(err))
	}
}

func TestGoodsDeleteNotFoundAndBatch(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewGoodsService(store)

	for i := int64(1); i <= 3; i++ {
		if _, err := svc.Create(ctx, GoodsInput{Name: "g", Type: TypeEntity, Points: 10, Stock: 1, Status: StatusOnShelf}); err != nil {
			t.Fatalf("Create %d err = %v", i, err)
		}
	}

	// Single delete.
	if err := svc.Delete(ctx, 1); err != nil {
		t.Fatalf("Delete err = %v", err)
	}
	// Delete non-existent → 404.
	err := svc.Delete(ctx, 1)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete missing err = %v, want ErrNotFound", err)
	}
	// Non-positive id → 404 too.
	err = svc.Delete(ctx, 0)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete 0 err = %v, want ErrNotFound", err)
	}

	// Batch delete: [2, 2, 999, 0, 3] → de-duped/filtered → 2 and 3 → deleted=2.
	n, err := svc.DeleteMany(ctx, []int64{2, 2, 999, 0, 3})
	if err != nil {
		t.Fatalf("DeleteMany err = %v", err)
	}
	if n != 2 {
		t.Fatalf("deleted = %d, want 2", n)
	}
	// Empty batch → 0, no error.
	n, err = svc.DeleteMany(ctx, nil)
	if err != nil || n != 0 {
		t.Fatalf("empty DeleteMany = %d/%v, want 0/nil", n, err)
	}
}

func TestGoodsListForUserOnlyOnShelfSortedAndWhitelisted(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewGoodsService(store)

	// Seeded rows with mixed status/type/sort.
	store.SeedGoods(Goods{ID: 1, Name: "vip", Type: TypeVip, Points: 10, Stock: 1, Sort: 2, Status: StatusOnShelf,
		Ext: map[string]any{"group_id": int64(3), "days": int64(30), "duration": "month"}})
	store.SeedGoods(Goods{ID: 2, Name: "card", Type: TypeCard, Points: 20, Stock: 1, Sort: 1, Status: StatusOnShelf,
		Ext: map[string]any{"card_mode": "generate", "card_points": int64(5), "role_no": "letter"}})
	store.SeedGoods(Goods{ID: 3, Name: "off", Type: TypeEntity, Points: 30, Stock: 1, Sort: 0, Status: StatusOffShelf})
	store.SeedGoods(Goods{ID: 4, Name: "quota", Type: TypeDownloadQuota, Points: 40, Stock: 1, Sort: 1, Status: StatusOnShelf,
		Ext: map[string]any{"quota": int64(9)}})

	page, err := svc.ListForUser(ctx, 1, 20, "")
	if err != nil {
		t.Fatalf("ListForUser err = %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("total = %d, want 3 (off-shelf excluded)", page.Total)
	}
	// Order: sort asc, id desc → sort=1 rows (id 4 then 2), then sort=2 (id 1).
	wantOrder := []int64{4, 2, 1}
	if len(page.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(page.Items))
	}
	for i, want := range wantOrder {
		if page.Items[i].ID != want {
			t.Fatalf("item[%d].ID = %d, want %d", i, page.Items[i].ID, want)
		}
	}
	// Ext whitelist: vip keeps days only (group_id hidden), card keeps card_points (card_mode/role_no hidden).
	vip := page.Items[2]
	if _, ok := vip.Ext["group_id"]; ok {
		t.Fatalf("vip ext leaked group_id: %v", vip.Ext)
	}
	if vip.Ext["days"] != int64(30) {
		t.Fatalf("vip ext days = %v, want 30", vip.Ext["days"])
	}
	card := page.Items[1]
	if _, ok := card.Ext["card_mode"]; ok {
		t.Fatalf("card ext leaked card_mode: %v", card.Ext)
	}
	if card.Ext["card_points"] != int64(5) {
		t.Fatalf("card ext card_points = %v, want 5", card.Ext["card_points"])
	}

	// Type filter: only card.
	page, err = svc.ListForUser(ctx, 1, 20, TypeCard)
	if err != nil {
		t.Fatalf("ListForUser(card) err = %v", err)
	}
	if page.Total != 1 || page.Items[0].ID != 2 {
		t.Fatalf("card filter total/items = %d/%v, want 1/[2]", page.Total, page.Items)
	}
	// Unknown type filter is ignored (v11 in_array), returns all on-shelf.
	page, err = svc.ListForUser(ctx, 1, 20, "bogus")
	if err != nil || page.Total != 3 {
		t.Fatalf("bogus filter total = %d/%v, want 3", page.Total, err)
	}
}

func TestGoodsAdminListFilters(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewGoodsService(store)

	store.SeedGoods(Goods{ID: 1, Name: "alice", Type: TypeEntity, Points: 10, Stock: 1, Sort: 0, Status: StatusOnShelf})
	store.SeedGoods(Goods{ID: 2, Name: "bob", Type: TypeCard, Points: 20, Stock: 1, Sort: 0, Status: StatusOnShelf})
	store.SeedGoods(Goods{ID: 3, Name: "carol", Type: TypeEntity, Points: 30, Stock: 1, Sort: 0, Status: StatusOffShelf})

	status0 := StatusOffShelf
	page, err := svc.AdminList(ctx, GoodsFilter{Status: &status0}, 1, 20)
	if err != nil || page.Total != 1 || page.Items[0].ID != 3 {
		t.Fatalf("status=0 filter = %+v/%v, want 1/[3]", page, err)
	}

	page, err = svc.AdminList(ctx, GoodsFilter{Type: TypeCard}, 1, 20)
	if err != nil || page.Total != 1 || page.Items[0].ID != 2 {
		t.Fatalf("type=card filter = %+v/%v, want 1/[2]", page, err)
	}

	page, err = svc.AdminList(ctx, GoodsFilter{Wd: "bo"}, 1, 20)
	if err != nil || page.Total != 1 || page.Items[0].ID != 2 {
		t.Fatalf("wd=bo filter = %+v/%v, want 1/[2]", page, err)
	}

	// Invalid filter → 422.
	badStatus := int8(9)
	if _, err = svc.AdminList(ctx, GoodsFilter{Status: &badStatus}, 1, 20); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("bad status err = %v, want ErrValidationFailed", err)
	}
	if _, err = svc.AdminList(ctx, GoodsFilter{Type: "bogus"}, 1, 20); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("bad type err = %v, want ErrValidationFailed", err)
	}
}

func TestParseGoodsBody(t *testing.T) {
	t.Run("whitelist_and_defaults", func(t *testing.T) {
		in, err := ParseGoodsBody(map[string]any{"name": "x", "type": "entity", "points": 10, "stock": 2})
		if err != nil {
			t.Fatalf("ParseGoodsBody err = %v", err)
		}
		if in.Sort != 0 || in.Status != StatusOnShelf || len(in.Ext) != 0 {
			t.Fatalf("defaults = sort:%d status:%d ext:%v", in.Sort, in.Status, in.Ext)
		}
	})

	t.Run("extra_key_422", func(t *testing.T) {
		_, err := ParseGoodsBody(map[string]any{"name": "x", "type": "entity", "points": 10, "stock": 2, "foo": 1})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("missing_points_422", func(t *testing.T) {
		_, err := ParseGoodsBody(map[string]any{"name": "x", "type": "entity", "stock": 2})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("non_integer_points_422", func(t *testing.T) {
		_, err := ParseGoodsBody(map[string]any{"name": "x", "type": "entity", "points": "10", "stock": 2})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("non_map_ext_422", func(t *testing.T) {
		_, err := ParseGoodsBody(map[string]any{"name": "x", "type": "entity", "points": 10, "stock": 2, "ext": "nope"})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("json_number_points_accepted", func(t *testing.T) {
		in, err := ParseGoodsBody(map[string]any{"name": "x", "type": "entity", "points": float64(10), "stock": float64(2), "status": float64(1)})
		if err != nil {
			t.Fatalf("ParseGoodsBody err = %v", err)
		}
		if in.Points != 10 || in.Stock != 2 || in.Status != 1 {
			t.Fatalf("parsed = %+v", in)
		}
	})
}

func TestParseCompleteBody(t *testing.T) {
	t.Run("delivery_object", func(t *testing.T) {
		d, err := ParseCompleteBody(map[string]any{"delivery": map[string]any{"tracking": "SF123"}})
		if err != nil || d["tracking"] != "SF123" {
			t.Fatalf("ParseCompleteBody = %v/%v", d, err)
		}
	})
	t.Run("absent_delivery_defaults_empty", func(t *testing.T) {
		d, err := ParseCompleteBody(map[string]any{})
		if err != nil || len(d) != 0 {
			t.Fatalf("ParseCompleteBody = %v/%v, want empty", d, err)
		}
	})
	t.Run("extra_key_422", func(t *testing.T) {
		if _, err := ParseCompleteBody(map[string]any{"delivery": map[string]any{}, "x": 1}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}
	})
	t.Run("non_map_delivery_422", func(t *testing.T) {
		if _, err := ParseCompleteBody(map[string]any{"delivery": "nope"}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}
	})
}
