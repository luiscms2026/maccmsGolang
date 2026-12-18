package topicrecommend

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

const zhHans = "zh-Hans"

func t0() time.Time { return time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC) }

func tm(h int) time.Time { return t0().Add(time.Duration(h) * time.Hour) }

func timePtr(t time.Time) *time.Time { return &t }

func ctx() context.Context { return context.Background() }

// seedTopics returns the standard synthetic topic set: two visible rows
// (id 1/2), one pending (status=0), one recycled.
func seedTopics() *MemoryStore {
	return NewMemoryStore(
		Topic{ID: 1, Name: "专题甲", Sub: "副标题甲", Blurb: "简介甲", En: "a", Status: 1, Hits: 1, UpdatedAt: tm(0)},
		Topic{ID: 2, Name: "专题乙", Sub: "副标题乙", Blurb: "简介乙", En: "b", Status: 1, Hits: 9, UpdatedAt: tm(5)},
		Topic{ID: 3, Name: "未发布", Status: 0, Hits: 99, UpdatedAt: tm(9)},
		Topic{ID: 4, Name: "已回收", Status: 1, Hits: 7, UpdatedAt: tm(3), RecycledAt: timePtr(tm(0))},
	)
}

// countingStore wraps a Store and counts persistence calls, proving cache hits
// do not touch the store.
type countingStore struct {
	Store
	byIDs        int
	popular      int
	translations int
}

func (c *countingStore) VisibleByIDs(ctx context.Context, ids []int32) ([]Topic, error) {
	c.byIDs++
	return c.Store.VisibleByIDs(ctx, ids)
}

func (c *countingStore) Popular(ctx context.Context, by string, start, num int) ([]Topic, error) {
	c.popular++
	return c.Store.Popular(ctx, by, start, num)
}

func (c *countingStore) Translations(ctx context.Context, ids []int32, lang string) (map[int32]Translation, error) {
	c.translations++
	return c.Store.Translations(ctx, ids, lang)
}

func TestParseQuery(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		q, err := ParseQuery(nil)
		if err != nil {
			t.Fatalf("ParseQuery(nil) err = %v", err)
		}
		if q.Num != DefaultNum || q.IDs != "" || q.Start != 0 || q.By != ByTime {
			t.Fatalf("ParseQuery(nil) = %+v, want defaults (num 5, empty ids, start 0, by time)", q)
		}
	})

	t.Run("num_clamp", func(t *testing.T) {
		for in, want := range map[string]int{"0": 1, "1": 1, "5": 5, "20": 20, "999": 20, "-3": 1} {
			q, err := ParseQuery(map[string]string{"num": in})
			if err != nil {
				t.Fatalf("ParseQuery(num=%s) err = %v", in, err)
			}
			if q.Num != want {
				t.Fatalf("ParseQuery(num=%s).Num = %d, want %d", in, q.Num, want)
			}
		}
	})

	t.Run("num_non_integer_422", func(t *testing.T) {
		for _, in := range []string{"abc", "1.5", "1e3", "", " 5", "05", "5 "} {
			if _, err := ParseQuery(map[string]string{"num": in}); !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("ParseQuery(num=%q) err = %v, want ErrValidationFailed", in, err)
			}
		}
	})

	t.Run("ids_trim_and_length", func(t *testing.T) {
		q, err := ParseQuery(map[string]string{"ids": " 1,2 "})
		if err != nil || q.IDs != "1,2" {
			t.Fatalf("ParseQuery(ids) = %+v err=%v, want IDs=1,2", q, err)
		}
		// str_repeat('1,', 1001) = 2002 chars, over the 2000 cap.
		if _, err := ParseQuery(map[string]string{"ids": strings.Repeat("1,", 1001)}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("ParseQuery(overlong ids) err = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("start_validation", func(t *testing.T) {
		q, err := ParseQuery(map[string]string{"start": "7"})
		if err != nil || q.Start != 7 {
			t.Fatalf("ParseQuery(start=7) = %+v err=%v", q, err)
		}
		for _, in := range []string{"-1", "abc", "1.5"} {
			if _, err := ParseQuery(map[string]string{"start": in}); !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("ParseQuery(start=%q) err = %v, want ErrValidationFailed", in, err)
			}
		}
	})

	t.Run("by_whitelist_default_time", func(t *testing.T) {
		for in, want := range map[string]string{"hits": ByHits, "time": ByTime, "not_a_column": ByTime, "": ByTime, "HITS": ByTime} {
			q, err := ParseQuery(map[string]string{"by": in})
			if err != nil {
				t.Fatalf("ParseQuery(by=%q) err = %v", in, err)
			}
			if q.By != want {
				t.Fatalf("ParseQuery(by=%q).By = %q, want %q", in, q.By, want)
			}
		}
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		if _, err := ParseQuery(map[string]string{"unexpected": "1"}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("ParseQuery(unexpected) err = %v, want ErrValidationFailed", err)
		}
	})
}

func TestRecommendIDs(t *testing.T) {
	svc := New(seedTopics())

	t.Run("order_preserved_and_exact_length", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 2, IDs: "2,1", By: ByTime}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		if got.Total != 2 || len(got.Items) != 2 {
			t.Fatalf("total/items = %d/%d, want 2/2", got.Total, len(got.Items))
		}
		if got.Items[0].ID != 2 || got.Items[0].Name != "专题乙" || got.Items[0].Empty {
			t.Fatalf("items[0] = %+v, want id 2 name 专题乙 empty=false", got.Items[0])
		}
		if got.Items[1].ID != 1 || got.Items[1].Name != "专题甲" || got.Items[1].Empty {
			t.Fatalf("items[1] = %+v, want id 1 name 专题甲 empty=false", got.Items[1])
		}
	})

	t.Run("truncate_extra_ids", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 2, IDs: "1,2,3,4,5", By: ByTime}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		if len(got.Items) != 2 || got.Items[0].ID != 1 || got.Items[1].ID != 2 {
			t.Fatalf("items = %+v, want [1 2]", got.Items)
		}
	})

	t.Run("pad_placeholder_to_num", func(t *testing.T) {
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
	})

	t.Run("zero_missing_invisible_are_placeholders", func(t *testing.T) {
		// 1 (real), 0 (explicit), 9999999 (missing), 3 (status=0), 4 (recycled).
		got, err := svc.Recommend(ctx(), Query{Num: 5, IDs: "1,0,9999999,3,4", By: ByTime}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		wantEmpty := []bool{false, true, true, true, true}
		for i, e := range wantEmpty {
			if got.Items[i].Empty != e {
				t.Fatalf("items[%d].Empty = %v, want %v (item %+v)", i, got.Items[i].Empty, e, got.Items[i])
			}
		}
		if got.Items[0].ID != 1 {
			t.Fatalf("items[0].ID = %d, want 1", got.Items[0].ID)
		}
	})

	t.Run("duplicate_ids_keep_slots", func(t *testing.T) {
		// Duplicate ids still occupy their own slots (v11 keeps the submitted
		// order; dedup only collapses the database lookup, not the grid).
		got, err := svc.Recommend(ctx(), Query{Num: 2, IDs: "1,1", By: ByTime}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		if len(got.Items) != 2 || got.Items[0].ID != 1 || got.Items[1].ID != 1 {
			t.Fatalf("items = %+v, want [1 1]", got.Items)
		}
	})

	t.Run("negative_and_garbage_ids_placeholder", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 3, IDs: "-1,abc,1", By: ByTime}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		if !got.Items[0].Empty || !got.Items[1].Empty || got.Items[2].Empty {
			t.Fatalf("items = %+v, want [empty empty real(1)]", got.Items)
		}
		if got.Items[2].ID != 1 {
			t.Fatalf("items[2].ID = %d, want 1", got.Items[2].ID)
		}
	})
}

func TestRecommendPopular(t *testing.T) {
	svc := New(seedTopics())

	t.Run("by_hits_desc_no_padding", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 2, By: ByHits}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		if got.Total != 2 || len(got.Items) != 2 {
			t.Fatalf("total/items = %d/%d, want 2/2", got.Total, len(got.Items))
		}
		// Visible hits: 2(9), 1(1); 3 is status=0, 4 is recycled.
		if got.Items[0].ID != 2 || got.Items[1].ID != 1 {
			t.Fatalf("items ids = [%d %d], want [2 1]", got.Items[0].ID, got.Items[1].ID)
		}
		for _, it := range got.Items {
			if it.Empty {
				t.Fatalf("popular branch must not pad: item %+v is empty", it)
			}
		}
	})

	t.Run("by_time_default", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 2, By: ByTime}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		// Visible updated_at: 2(5h), 1(0h).
		if got.Items[0].ID != 2 || got.Items[1].ID != 1 {
			t.Fatalf("items ids = [%d %d], want [2 1]", got.Items[0].ID, got.Items[1].ID)
		}
	})

	t.Run("start_offset", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 2, Start: 1, By: ByHits}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != 1 {
			t.Fatalf("items = %+v, want [1]", got.Items)
		}
	})

	t.Run("num_clamped_defensively", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 0, By: ByHits}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		if got.Total != 1 || got.Items[0].ID != 2 {
			t.Fatalf("num=0 result = %+v, want 1 item id 2 (clamped to MinNum)", got.Items)
		}
	})

	t.Run("by_invalid_defensively_time", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 1, By: "bogus"}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		if got.Items[0].ID != 2 {
			t.Fatalf("bogus by items[0].ID = %d, want 2 (time order)", got.Items[0].ID)
		}
	})

	t.Run("empty_store", func(t *testing.T) {
		empty := New(NewMemoryStore())
		got, err := empty.Recommend(ctx(), Query{Num: 5, By: ByTime}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		if got.Total != 0 || len(got.Items) != 0 {
			t.Fatalf("empty store = %+v, want 0 items", got)
		}
	})
}

func TestRecommendI18n(t *testing.T) {
	store := seedTopics()
	store.SetTranslation(1, "en", Translation{Name: "Topic A", Sub: "Sub A", Blurb: "Blurb A"})
	// Topic 2 has no translation.
	svc := New(store)

	t.Run("default_lang_no_fallback", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 1, IDs: "1", By: ByTime}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		it := got.Items[0]
		if it.Name != "专题甲" || it.NameFallback || it.SubFallback || it.BlurbFallback {
			t.Fatalf("default lang item = %+v, want base fields with no fallback flags", it)
		}
	})

	t.Run("non_default_with_translation", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 1, IDs: "1", By: ByTime}, "en", zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		it := got.Items[0]
		if it.Name != "Topic A" || it.Sub != "Sub A" || it.Blurb != "Blurb A" {
			t.Fatalf("en item = %+v, want translated fields", it)
		}
		if it.NameFallback || it.SubFallback || it.BlurbFallback {
			t.Fatalf("en item fallback flags = %v/%v/%v, want all false", it.NameFallback, it.SubFallback, it.BlurbFallback)
		}
	})

	t.Run("non_default_missing_translation_falls_back", func(t *testing.T) {
		got, err := svc.Recommend(ctx(), Query{Num: 1, IDs: "2", By: ByTime}, "en", zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		it := got.Items[0]
		if it.Name != "专题乙" || !it.NameFallback || !it.SubFallback || !it.BlurbFallback {
			t.Fatalf("missing-translation item = %+v, want base fields with all fallback flags true", it)
		}
	})
}

func TestRecommendCache(t *testing.T) {
	store := &countingStore{Store: seedTopics()}
	cache := NewMemoryCache()
	svc := New(store, WithCache(cache, time.Hour))

	run := func() *Result {
		got, err := svc.Recommend(ctx(), Query{Num: 2, IDs: "2,1", By: ByTime}, zhHans, zhHans)
		if err != nil {
			t.Fatalf("Recommend err = %v", err)
		}
		return got
	}

	first := run()
	if store.byIDs != 1 {
		t.Fatalf("first request store.byIDs = %d, want 1", store.byIDs)
	}

	second := run()
	if store.byIDs != 1 {
		t.Fatalf("second request store.byIDs = %d, want 1 (served from cache)", store.byIDs)
	}
	if !reflect.DeepEqual(second, first) {
		t.Fatalf("cached result = %+v, want identical to first %+v", second, first)
	}

	// A different ids combination uses a different cache key and re-reads.
	svc.Recommend(ctx(), Query{Num: 2, IDs: "1,2", By: ByTime}, zhHans, zhHans)
	if store.byIDs != 2 {
		t.Fatalf("different ids store.byIDs = %d, want 2", store.byIDs)
	}

	// A different lang is a different cache key too.
	svc.Recommend(ctx(), Query{Num: 2, IDs: "2,1", By: ByTime}, "en", zhHans)
	if store.byIDs != 3 {
		t.Fatalf("different lang store.byIDs = %d, want 3", store.byIDs)
	}
}

func TestRecommendCachePopular(t *testing.T) {
	store := &countingStore{Store: seedTopics()}
	svc := New(store, WithCache(NewMemoryCache(), time.Hour))

	svc.Recommend(ctx(), Query{Num: 2, By: ByHits}, zhHans, zhHans)
	if store.popular != 1 {
		t.Fatalf("first popular store.popular = %d, want 1", store.popular)
	}
	svc.Recommend(ctx(), Query{Num: 2, By: ByHits}, zhHans, zhHans)
	if store.popular != 1 {
		t.Fatalf("second popular store.popular = %d, want 1 (cached)", store.popular)
	}
}

func TestCode(t *testing.T) {
	if Code(ErrValidationFailed) != CodeValidationFailed {
		t.Fatalf("Code(ErrValidationFailed) = %q, want %q", Code(ErrValidationFailed), CodeValidationFailed)
	}
	if Code(fmt.Errorf("%w: unknown key", ErrValidationFailed)) != CodeValidationFailed {
		t.Fatalf("Code(wrapped) = %q, want validation_failed", Code(fmt.Errorf("%w: x", ErrValidationFailed)))
	}
	if Code(context.DeadlineExceeded) != "" {
		t.Fatalf("Code(non-validation) = %q, want empty", Code(context.DeadlineExceeded))
	}
}
