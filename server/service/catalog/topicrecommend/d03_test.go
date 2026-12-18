package topicrecommend

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestD03 is the topic recommendation acceptance umbrella for the V22902
// entry (reference/raw/trace.tsv: GET /api/topics/recommend, "专题推荐位
// （公开）"). It must actually RUN and PASS; a missing entry would let the
// domain acceptance gate (`go test -run '^TestD03$'`) pass with zero tests
// (空跑). The subtests cover the positive and negative contract from
// tests/Feature/ApiTopicRecommendHttpTest.php:
//
//   - ids 精确排布/占位补全/显式 0·查无·未发布 落占位（V22902 ids 分支）;
//   - num 默认 5 且钳制 1-20（不是 422）;
//   - by=hits 热门榜 / by 非法值静默降级 time（不是 422）;
//   - 未知查询键与超长 ids → 422 validation_failed;
//   - 重复请求走缓存一致（缓存注入）;
//   - 只回 status=1 且未回收专题。
func TestD03(t *testing.T) {
	t.Run("V22902", func(t *testing.T) {
		t.Run("ids_exact_order_and_length", testD03IDsExactOrder)
		t.Run("ids_placeholder_padding", testD03IDsPlaceholder)
		t.Run("ids_invisible_missing_zero_placeholder", testD03IDsInvisiblePlaceholder)
		t.Run("num_default_and_clamp", testD03NumClamp)
		t.Run("popular_by_hits", testD03PopularByHits)
		t.Run("by_invalid_falls_back_time", testD03ByFallback)
		t.Run("unknown_key_422", testD03UnknownKey)
		t.Run("ids_overlong_422", testD03IDsOverlong)
		t.Run("cache_consistent", testD03CacheConsistent)
		t.Run("only_status1_not_recycled", testD03Visibility)
	})
}

func testD03IDsExactOrder(t *testing.T) {
	svc := New(seedTopics())
	got, err := svc.Recommend(ctx(), Query{Num: 2, IDs: "2,1", By: ByTime}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("Recommend err = %v", err)
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("total/items = %d/%d, want 2/2", got.Total, len(got.Items))
	}
	if got.Items[0].ID != 2 || got.Items[0].Empty || got.Items[1].ID != 1 || got.Items[1].Empty {
		t.Fatalf("items = %+v, want [2 1] with empty=false", got.Items)
	}
}

func testD03IDsPlaceholder(t *testing.T) {
	svc := New(seedTopics())
	got, err := svc.Recommend(ctx(), Query{Num: 3, IDs: "1", By: ByTime}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("Recommend err = %v", err)
	}
	if got.Total != 3 || len(got.Items) != 3 {
		t.Fatalf("total/items = %d/%d, want 3/3", got.Total, len(got.Items))
	}
	if got.Items[0].Empty || got.Items[0].ID != 1 {
		t.Fatalf("items[0] = %+v, want real id 1", got.Items[0])
	}
	if !got.Items[1].Empty || got.Items[1].ID != 0 || got.Items[1].Name != "" || got.Items[1].UpdatedAt != nil {
		t.Fatalf("items[1] = %+v, want empty placeholder", got.Items[1])
	}
	if !got.Items[2].Empty {
		t.Fatalf("items[2] = %+v, want empty placeholder", got.Items[2])
	}
}

func testD03IDsInvisiblePlaceholder(t *testing.T) {
	svc := New(seedTopics())
	// 1 (real), 0 (explicit), 9999999 (missing), 3 (status=0), 4 (recycled).
	got, err := svc.Recommend(ctx(), Query{Num: 5, IDs: "1,0,9999999,3,4", By: ByTime}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("Recommend err = %v", err)
	}
	want := []bool{false, true, true, true, true}
	for i, e := range want {
		if got.Items[i].Empty != e {
			t.Fatalf("items[%d].Empty = %v, want %v", i, got.Items[i].Empty, e)
		}
	}
}

func testD03NumClamp(t *testing.T) {
	svc := New(seedTopics())
	// Default num = 5: two visible topics only.
	got, err := svc.Recommend(ctx(), Query{Num: 5, By: ByTime}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("Recommend err = %v", err)
	}
	if got.Total != 2 {
		t.Fatalf("default popular total = %d, want 2 (two visible topics)", got.Total)
	}

	// num=0 clamps to 1; with ids=1 the result is exactly 1 real item.
	got, err = svc.Recommend(ctx(), Query{Num: 0, IDs: "1", By: ByTime}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("Recommend err = %v", err)
	}
	if got.Total != 1 || got.Items[0].ID != 1 {
		t.Fatalf("num=0 ids=1 = %+v, want total 1 id 1", got)
	}

	// num=999 clamps to 20; with ids=1 the result is 1 real + 19 placeholders.
	got, err = svc.Recommend(ctx(), Query{Num: 999, IDs: "1", By: ByTime}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("Recommend err = %v", err)
	}
	if got.Total != 20 || len(got.Items) != 20 || got.Items[0].Empty {
		t.Fatalf("num=999 ids=1 = total %d len %d, want 20/20 with real first", got.Total, len(got.Items))
	}
	for i := 1; i < 20; i++ {
		if !got.Items[i].Empty {
			t.Fatalf("items[%d] = %+v, want placeholder", i, got.Items[i])
		}
	}
}

func testD03PopularByHits(t *testing.T) {
	svc := New(seedTopics())
	got, err := svc.Recommend(ctx(), Query{Num: 2, By: ByHits}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("Recommend err = %v", err)
	}
	if got.Items[0].ID != 2 || got.Items[1].ID != 1 {
		t.Fatalf("by=hits ids = [%d %d], want [2 1]", got.Items[0].ID, got.Items[1].ID)
	}
}

func testD03ByFallback(t *testing.T) {
	svc := New(seedTopics())
	got, err := svc.Recommend(ctx(), Query{Num: 1, By: "not_a_column"}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("Recommend(by=not_a_column) err = %v, want success (silent degrade to time)", err)
	}
	if got.Items[0].ID != 2 {
		t.Fatalf("by fallback items[0].ID = %d, want 2 (time order)", got.Items[0].ID)
	}
}

func testD03UnknownKey(t *testing.T) {
	if _, err := ParseQuery(map[string]string{"unexpected": "1"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("ParseQuery(unexpected) err = %v, want ErrValidationFailed", err)
	}
	if Code(errors.New("unexpected")) == CodeValidationFailed {
		t.Fatalf("Code(unexpected) must not be validation_failed")
	}
}

func testD03IDsOverlong(t *testing.T) {
	if _, err := ParseQuery(map[string]string{"ids": strings.Repeat("1,", 1001)}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("ParseQuery(overlong ids) err = %v, want ErrValidationFailed", err)
	}
}

func testD03CacheConsistent(t *testing.T) {
	store := &countingStore{Store: seedTopics()}
	svc := New(store, WithCache(NewMemoryCache(), time.Hour))

	first, err := svc.Recommend(ctx(), Query{Num: 2, IDs: "2,1", By: ByTime}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("first Recommend err = %v", err)
	}
	second, err := svc.Recommend(ctx(), Query{Num: 2, IDs: "2,1", By: ByTime}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("second Recommend err = %v", err)
	}
	if store.byIDs != 1 {
		t.Fatalf("store.byIDs = %d, want 1 (second request served from cache)", store.byIDs)
	}
	if first.Total != second.Total || len(first.Items) != len(second.Items) {
		t.Fatalf("cached result shape differs: first %+v second %+v", first, second)
	}
	for i := range first.Items {
		if first.Items[i].ID != second.Items[i].ID || first.Items[i].Name != second.Items[i].Name {
			t.Fatalf("cached item[%d] differs: %+v vs %+v", i, first.Items[i], second.Items[i])
		}
	}
}

func testD03Visibility(t *testing.T) {
	svc := New(seedTopics())
	got, err := svc.Recommend(ctx(), Query{Num: 20, By: ByTime}, zhHans, zhHans)
	if err != nil {
		t.Fatalf("Recommend err = %v", err)
	}
	// Only id 1 and 2 are status=1 and not recycled.
	if got.Total != 2 {
		t.Fatalf("visible total = %d, want 2", got.Total)
	}
	seen := map[int32]bool{}
	for _, it := range got.Items {
		seen[it.ID] = true
	}
	if seen[3] || seen[4] {
		t.Fatalf("result contains invisible ids: %+v", seen)
	}
}
