// TestD04 is the D04 domain acceptance entry for the /api/recommend endpoint
// orchestration slice (docs/AGENTS.md requires a TestDxx entry per slice; run
// with `go test ./service/search/... -run '^TestD04$' -count=1 -v`). It
// aggregates the 04-search.md A5 + G06 + V22983 clauses owned by this slice:
//
//   - G06: /api/recommend 游客（无画像）返回质量分热门榜、mid=99 → 422（先
//     校验不计限频窗口）、limit=0 返回默认 12 条、limit=50 钳到 30；
//   - G06: 超 60s/30 限频返回 429（too_many_requests + Retry-After）；
//   - V22983: 成功结构（质量分排序）/ 查询边界（非法 mid 422）/ 非法输入
//     （限频 429），以及 300s 缓存挂在 vod/art/manga 内容域随 bumpDomain
//     失效、Valkey 限频故障 fail-closed。
package recommendflow

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommend"
)

func TestD04(t *testing.T) {
	t.Run("G06/guest_popular_quality_ranking", func(t *testing.T) {
		repo := validRepo(map[int][]recommend.Candidate{
			recommend.MIDVod: {
				{ID: 1, TypeID: 1, Status: 1, TotalScore: 50, Name: "low"},
				{ID: 2, TypeID: 2, Status: 1, TotalScore: 80, Name: "tie-b"},
				{ID: 3, TypeID: 2, Status: 1, TotalScore: 80, Name: "tie-a"},
				{ID: 4, TypeID: 1, Status: 1, TotalScore: 99, Name: "top"},
				{ID: 5, TypeID: 1, Status: 0, TotalScore: 999, Name: "draft"},
			},
		})
		o := New(repo, newMemCache(), &recordingLimiter{}, newMemVersion())

		got, err := o.List(context.Background(), "203.0.113.40", nil, 12, recommend.MIDVod)
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		want := []recommend.Item{
			{ID: 4, TypeID: 1, Name: "top"},
			{ID: 3, TypeID: 2, Name: "tie-a"},
			{ID: 2, TypeID: 2, Name: "tie-b"},
			{ID: 1, TypeID: 1, Name: "low"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("List() = %#v, want %#v (质量分榜，不可见内容不返回)", got, want)
		}
	})

	t.Run("G06/mid_invalid_422_without_rate_accounting", func(t *testing.T) {
		limiter := &recordingLimiter{}
		o := New(validRepo(nil), newMemCache(), limiter, newMemVersion())

		_, err := o.List(context.Background(), "203.0.113.41", nil, 12, 99)
		if recommend.Code(err) != recommend.CodeValidationFailed {
			t.Fatalf("List(mid=99) err = %v, want validation_failed (422)", err)
		}
		if limiter.calls != 0 {
			t.Fatalf("rate limiter called %d times, want 0 (非法 mid 先校验、不计限频窗口)", limiter.calls)
		}
	})

	t.Run("G06/limit_boundary_default_and_clamp", func(t *testing.T) {
		cands := make([]recommend.Candidate, 31)
		for i := range cands {
			cands[i] = recommend.Candidate{ID: int32(i + 1), TypeID: 1, Status: 1, TotalScore: float64(i + 1), Name: "c"}
		}
		o := New(validRepo(map[int][]recommend.Candidate{recommend.MIDVod: cands}), newMemCache(), &recordingLimiter{}, newMemVersion())

		for _, c := range []struct {
			limit int
			want  int
		}{
			{0, 12},  // < 1 回退默认 12
			{50, 30}, // > 30 钳到 30
		} {
			got, err := o.List(context.Background(), "203.0.113.42", nil, c.limit, recommend.MIDVod)
			if err != nil {
				t.Fatalf("List(limit=%d) error = %v", c.limit, err)
			}
			if len(got) != c.want {
				t.Fatalf("List(limit=%d) len = %d, want %d", c.limit, len(got), c.want)
			}
		}
	})

	t.Run("G06/rate_limit_429", func(t *testing.T) {
		clock := newFakeClock(time.Unix(1_700_000_000, 0))
		o := New(validRepo(nil), newMemCache(), NewRateLimiter(newMemRateStore(clock.now), ""), newMemVersion())

		for i := 0; i < RateLimitMax; i++ {
			if _, err := o.List(context.Background(), "203.0.113.43", nil, 12, recommend.MIDVod); err != nil {
				t.Fatalf("List #%d = %v, want nil (within 30/60s)", i+1, err)
			}
		}
		_, err := o.List(context.Background(), "203.0.113.43", nil, 12, recommend.MIDVod)
		if Code(err) != CodeTooManyRequests {
			t.Fatalf("List #31 err = %v, want too_many_requests (429)", err)
		}
		if ra := RetryAfterSeconds(err); ra < 1 || ra > 60 {
			t.Fatalf("RetryAfterSeconds = %d, want [1,60]", ra)
		}
	})

	t.Run("V22983/rate_limit_fail_closed", func(t *testing.T) {
		store := newMemRateStore(nil)
		store.fail = context.DeadlineExceeded
		o := New(validRepo(nil), newMemCache(), NewRateLimiter(store, ""), newMemVersion())

		_, err := o.List(context.Background(), "203.0.113.44", nil, 12, recommend.MIDVod)
		if Code(err) != CodeTooManyRequests {
			t.Fatalf("List err = %v, want too_many_requests (限频组件故障 fail-closed 429，不静默放行)", err)
		}
		if ra := RetryAfter(err); ra != RateLimitWindow {
			t.Fatalf("RetryAfter = %v, want %v", ra, RateLimitWindow)
		}
	})

	t.Run("V22983/cache_300s_on_content_domain_with_bump_invalidation", func(t *testing.T) {
		repo := validRepo(map[int][]recommend.Candidate{
			recommend.MIDManga: {{ID: 1, TypeID: 1, Status: 1, TotalScore: 10, Name: "m"}},
		})
		version := newMemVersion()
		o := New(repo, newMemCache(), &recordingLimiter{}, version)

		// First request computes and caches; the second is a cache hit.
		_, _ = o.List(context.Background(), "203.0.113.45", nil, 12, recommend.MIDManga)
		_, _ = o.List(context.Background(), "203.0.113.45", nil, 12, recommend.MIDManga)
		if repo.candidateCallCount(recommend.MIDManga) != 1 {
			t.Fatalf("Candidates calls = %d, want 1 (300s 缓存命中)", repo.candidateCallCount(recommend.MIDManga))
		}

		// bumpDomain('manga') invalidates: the next request recomputes.
		version.bump("manga")
		_, _ = o.List(context.Background(), "203.0.113.45", nil, 12, recommend.MIDManga)
		if repo.candidateCallCount(recommend.MIDManga) != 2 {
			t.Fatalf("Candidates calls after bumpDomain = %d, want 2 (内容域失效)", repo.candidateCallCount(recommend.MIDManga))
		}
	})

	t.Run("V22983/member_prefer_types_top_n", func(t *testing.T) {
		repo := validRepo(map[int][]recommend.Candidate{
			recommend.MIDVod: {
				{ID: 1, TypeID: 101, Status: 1, TotalScore: 40, Name: "pref-low"},
				{ID: 2, TypeID: 101, Status: 1, TotalScore: 70, Name: "pref-high"},
				{ID: 3, TypeID: 202, Status: 1, TotalScore: 99, Name: "non-pref"},
			},
		})
		repo.prefer[7] = []int16{101}
		o := New(repo, newMemCache(), &recordingLimiter{}, newMemVersion())

		uid := int64(7)
		got, err := o.List(context.Background(), "203.0.113.46", &uid, 12, recommend.MIDVod)
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		ids := make([]int32, len(got))
		for i, it := range got {
			ids[i] = it.ID
		}
		if want := []int32{2, 1}; !reflect.DeepEqual(ids, want) {
			t.Fatalf("List() ids = %v, want %v (登录画像 prefer_types Top-N)", ids, want)
		}
	})
}
