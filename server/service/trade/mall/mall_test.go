package mall

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateRedeem(t *testing.T) {
	onShelf := Goods{ID: 1, Name: "会员卡", Type: TypeCard, Points: 100, Stock: 5, Status: StatusOnShelf}
	entity := Goods{ID: 2, Name: "实物", Type: TypeEntity, Points: 50, Stock: 3, Status: StatusOnShelf}
	offShelf := Goods{ID: 3, Name: "下架", Type: TypeEntity, Points: 50, Stock: 3, Status: StatusOffShelf}
	zeroPoints := Goods{ID: 4, Name: "免费", Type: TypeEntity, Points: 0, Stock: 3, Status: StatusOnShelf}

	cases := []struct {
		name     string
		goods    Goods
		quantity int
		wantErr  error
		wantCode string
	}{
		{"quantity zero", onShelf, 0, ErrInvalidQuantity, "validation_failed"},
		{"quantity negative", onShelf, -1, ErrInvalidQuantity, "validation_failed"},
		{"off shelf", offShelf, 1, ErrGoodsUnavailable, "mall_goods_unavailable"},
		{"card quantity not one", onShelf, 2, ErrInvalidQuantity, "validation_failed"},
		{"zero points goods", zeroPoints, 1, ErrInvalidPoints, "validation_failed"},
		{"valid card single", onShelf, 1, nil, ""},
		{"valid entity multi", entity, 3, nil, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRedeem(tc.goods, tc.quantity)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateRedeem() error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantCode != "" && Code(err) != tc.wantCode {
				t.Fatalf("Code() = %q, want %q", Code(err), tc.wantCode)
			}
		})
	}
}

func TestTotalPoints(t *testing.T) {
	cases := []struct {
		points   int64
		quantity int
		want     int64
	}{
		{100, 1, 100},
		{100, 3, 300},
		{1, 1, 1},
		{0, 5, 0},
	}
	for _, tc := range cases {
		if got := TotalPoints(tc.points, tc.quantity); got != tc.want {
			t.Errorf("TotalPoints(%d, %d) = %d, want %d", tc.points, tc.quantity, got, tc.want)
		}
	}
}

func TestBuildSnapshot(t *testing.T) {
	g := Goods{
		ID:     7,
		Name:   "月卡",
		Type:   TypeVip,
		Points: 200,
		Stock:  10,
		Status: StatusOnShelf,
		Ext:    map[string]any{"days": 30, "group_id": 3},
	}
	snap := BuildSnapshot(g)
	if snap.GoodsID != 7 || snap.Name != "月卡" || snap.Type != TypeVip || snap.Points != 200 {
		t.Fatalf("BuildSnapshot fields mismatch: %+v", snap)
	}
	if snap.Ext["days"] != 30 || snap.Ext["group_id"] != 3 {
		t.Fatalf("BuildSnapshot ext mismatch: %+v", snap.Ext)
	}

	// nil ext → empty non-nil map (decodeJsonMap returns [] for empty ext).
	empty := BuildSnapshot(Goods{ID: 1, Name: "x", Type: TypeEntity, Points: 1, Stock: 1, Status: StatusOnShelf})
	if empty.Ext == nil || len(empty.Ext) != 0 {
		t.Fatalf("BuildSnapshot(nil ext).Ext = %v, want empty non-nil map", empty.Ext)
	}
}

// TestBuildSnapshotExtIsImmutable is the regression for the snapshot boundary:
// v11 json_encodes the snapshot at order time, so mutating the live goods ext
// (top-level keys or nested map/slice values) must not change the historical
// order snapshot, and mutating the snapshot must not leak back into the goods.
func TestBuildSnapshotExtIsImmutable(t *testing.T) {
	g := Goods{
		ID: 9, Name: "卡", Type: TypeCard, Points: 100, Stock: 1, Status: StatusOnShelf,
		Ext: map[string]any{
			"days":   30,
			"nested": map[string]any{"a": 1},
			"list":   []any{1, 2},
		},
	}
	snap := BuildSnapshot(g)

	// Mutate the source map and nested containers after the snapshot is taken.
	g.Ext["days"] = 99
	g.Ext["nested"].(map[string]any)["a"] = 999
	g.Ext["list"].([]any)[0] = 42

	if snap.Ext["days"] != 30 {
		t.Fatalf("snapshot days = %v, want 30 (immutable)", snap.Ext["days"])
	}
	if got := snap.Ext["nested"].(map[string]any)["a"]; got != 1 {
		t.Fatalf("snapshot nested.a = %v, want 1 (immutable)", got)
	}
	if got := snap.Ext["list"].([]any)[0]; got != 1 {
		t.Fatalf("snapshot list[0] = %v, want 1 (immutable)", got)
	}

	// Mutating the snapshot must not affect the source goods.
	snap.Ext["days"] = 7
	if g.Ext["days"] != 99 {
		t.Fatalf("goods days = %v, want 99 (snapshot mutation isolated)", g.Ext["days"])
	}
}

func TestDeliveryStatus(t *testing.T) {
	if got := DeliveryStatus(nil); got != OrderPending {
		t.Errorf("DeliveryStatus(nil) = %d, want %d (pending)", got, OrderPending)
	}
	if got := DeliveryStatus(map[string]any{}); got != OrderCompleted {
		t.Errorf("DeliveryStatus(empty map) = %d, want %d (completed)", got, OrderCompleted)
	}
	if got := DeliveryStatus(map[string]any{"type": "vip", "days": 30}); got != OrderCompleted {
		t.Errorf("DeliveryStatus(vip) = %d, want %d (completed)", got, OrderCompleted)
	}
}

func TestDecrementStock(t *testing.T) {
	cases := []struct {
		name     string
		stock    int64
		quantity int64
		wantLeft int64
		wantOK   bool
	}{
		{"enough", 5, 2, 3, true},
		{"exact", 5, 5, 0, true},
		{"insufficient", 5, 6, 5, false},
		{"zero stock", 0, 1, 0, false},
		{"last unit", 1, 1, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			left, ok := DecrementStock(tc.stock, tc.quantity)
			if left != tc.wantLeft || ok != tc.wantOK {
				t.Fatalf("DecrementStock(%d, %d) = (%d, %v), want (%d, %v)",
					tc.stock, tc.quantity, left, ok, tc.wantLeft, tc.wantOK)
			}
		})
	}
}

func TestTruncateRemarks(t *testing.T) {
	if got := TruncateRemarks(""); got != "exchange failed" {
		t.Errorf("TruncateRemarks(\"\") = %q, want %q", got, "exchange failed")
	}
	if got := TruncateRemarks("short reason"); got != "short reason" {
		t.Errorf("TruncateRemarks(short) = %q", got)
	}
	long := strings.Repeat("a", 300)
	if got := TruncateRemarks(long); len([]rune(got)) != 255 || !strings.HasPrefix(long, got) {
		t.Errorf("TruncateRemarks(300 a) length = %d, want 255", len([]rune(got)))
	}
	// multibyte runes: 300 汉字 must truncate to 255 runes, not 255 bytes.
	wide := strings.Repeat("好", 300)
	got := TruncateRemarks(wide)
	if n := len([]rune(got)); n != 255 {
		t.Errorf("TruncateRemarks(300 汉字) rune count = %d, want 255", n)
	}
}

func TestCodeAndHTTPStatus(t *testing.T) {
	cases := []struct {
		err    error
		code   string
		status int
	}{
		{ErrInvalidQuantity, "validation_failed", 422},
		{ErrInvalidPoints, "validation_failed", 422},
		{ErrGoodsUnavailable, "mall_goods_unavailable", 404},
		{ErrStockInsufficient, "mall_stock_insufficient", 422},
		{ErrPointsInsufficient, "points_insufficient_balance", 422},
		{ErrCardStockEmpty, "mall_card_stock_empty", 422},
		{errors.New("unknown"), "", 0},
	}
	for _, tc := range cases {
		if got := Code(tc.err); got != tc.code {
			t.Errorf("Code(%v) = %q, want %q", tc.err, got, tc.code)
		}
		if got := HTTPStatus(tc.err); got != tc.status {
			t.Errorf("HTTPStatus(%v) = %d, want %d", tc.err, got, tc.status)
		}
	}
}

func TestLedgerArgs(t *testing.T) {
	bizType, bizID, delta, idemKey, remark := LedgerArgs(42, 300, "月卡")
	if bizType != BizMallRedeem {
		t.Errorf("bizType = %q, want %q", bizType, BizMallRedeem)
	}
	if bizID != "mall_order:42" {
		t.Errorf("bizID = %q, want %q", bizID, "mall_order:42")
	}
	if delta != -300 {
		t.Errorf("delta = %d, want -300", delta)
	}
	if idemKey != "42" {
		t.Errorf("idemKey = %q, want %q", idemKey, "42")
	}
	if remark != "积分商城兑换：月卡" {
		t.Errorf("remark = %q, want %q", remark, "积分商城兑换：月卡")
	}
}
