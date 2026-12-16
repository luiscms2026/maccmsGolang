package recommendflow

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommend"
)

func validRepo(cands map[int][]recommend.Candidate) *memRepo {
	return &memRepo{prefer: map[int64][]int16{}, cands: cands}
}

func TestDomainForMid(t *testing.T) {
	cases := map[int]string{
		recommend.MIDVod:   "vod",
		recommend.MIDArt:   "art",
		recommend.MIDManga: "manga",
	}
	for mid, want := range cases {
		if got := DomainForMid(mid); got != want {
			t.Errorf("DomainForMid(%d) = %q, want %q", mid, got, want)
		}
	}
}

func TestMD5TypeIDsOrderInsensitive(t *testing.T) {
	a := md5TypeIDs([]int16{3, 1, 2})
	b := md5TypeIDs([]int16{1, 2, 3})
	if a != b {
		t.Fatalf("md5TypeIDs order must not matter: %q vs %q", a, b)
	}
	if a == md5TypeIDs([]int16{1, 2, 4}) {
		t.Fatalf("different type-id sets must hash differently")
	}
	// v11 md5('1,2,3') sanity check (32 lowercase hex chars).
	if len(a) != 32 {
		t.Fatalf("md5TypeIDs length = %d, want 32", len(a))
	}
}

func TestScopeBuilders(t *testing.T) {
	if got := popularScope(recommend.MIDVod, 12); got != "recommend:popular:12" {
		t.Fatalf("popularScope(vod) = %q", got)
	}
	if got := popularScope(recommend.MIDArt, 5); got != "recommend:2:popular:5" {
		t.Fatalf("popularScope(art) = %q", got)
	}
	if got := typesScope(recommend.MIDManga, []int16{9, 1}, 12); got != "recommend:12:types:"+md5TypeIDs([]int16{1, 9})+":12" {
		t.Fatalf("typesScope(manga) = %q", got)
	}
}

func TestCacheKey(t *testing.T) {
	if got := cacheKey("vod", 3, "recommend:popular:12"); got != "vod:v3:_:recommend:popular:12" {
		t.Fatalf("cacheKey = %q", got)
	}
}

func TestListInvalidMidNoRateAccounting(t *testing.T) {
	limiter := &recordingLimiter{}
	o := New(validRepo(nil), newMemCache(), limiter, newMemVersion())

	_, err := o.List(context.Background(), "203.0.113.1", nil, 12, 99)
	if recommend.Code(err) != recommend.CodeValidationFailed {
		t.Fatalf("List(mid=99) err = %v, want validation_failed", err)
	}
	if limiter.calls != 0 {
		t.Fatalf("rate limiter called %d times on an invalid mid, want 0 (422 不计限频窗口)", limiter.calls)
	}
}

func TestListGuestPopularRanked(t *testing.T) {
	repo := validRepo(map[int][]recommend.Candidate{
		recommend.MIDVod: {
			{ID: 1, TypeID: 1, Status: 1, TotalScore: 50, Name: "low"},
			{ID: 2, TypeID: 2, Status: 1, TotalScore: 80, Name: "tie-b"},
			{ID: 3, TypeID: 2, Status: 1, TotalScore: 80, Name: "tie-a"},
			{ID: 4, TypeID: 1, Status: 1, TotalScore: 99, Name: "top"},
			{ID: 5, TypeID: 1, Status: 0, TotalScore: 999, Name: "draft"}, // invisible
		},
	})
	o := New(repo, newMemCache(), &recordingLimiter{}, newMemVersion())

	got, err := o.List(context.Background(), "203.0.113.5", nil, 12, recommend.MIDVod)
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
		t.Fatalf("List() = %#v, want %#v", got, want)
	}
}

func TestListMemberPreferredTopN(t *testing.T) {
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
	got, err := o.List(context.Background(), "203.0.113.6", &uid, 12, recommend.MIDVod)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	ids := make([]int32, len(got))
	for i, it := range got {
		ids[i] = it.ID
	}
	if want := []int32{2, 1}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("List() ids = %v, want %v (only prefer_types, ranked)", ids, want)
	}
}

func TestListMemberEmptyPreferredFallsBackToPopular(t *testing.T) {
	repo := validRepo(map[int][]recommend.Candidate{
		recommend.MIDVod: {
			{ID: 1, TypeID: 101, Status: 1, TotalScore: 99, Name: "pref"},
			{ID: 2, TypeID: 202, Status: 1, TotalScore: 50, Name: "popular"},
		},
	})
	// Preferred type exists but has no candidate row in this module.
	repo.prefer[7] = []int16{999}
	o := New(repo, newMemCache(), &recordingLimiter{}, newMemVersion())

	uid := int64(7)
	got, err := o.List(context.Background(), "203.0.113.7", &uid, 12, recommend.MIDVod)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 2 {
		t.Fatalf("List() = %#v, want the popular fallback [1 2]", got)
	}
}

func TestListLimitBoundary(t *testing.T) {
	// 31 visible candidates.
	cands := make([]recommend.Candidate, 31)
	for i := range cands {
		cands[i] = recommend.Candidate{ID: int32(i + 1), TypeID: 1, Status: 1, TotalScore: float64(i + 1), Name: "c"}
	}
	repo := validRepo(map[int][]recommend.Candidate{recommend.MIDVod: cands})
	o := New(repo, newMemCache(), &recordingLimiter{}, newMemVersion())

	cases := []struct {
		limit int
		want  int
	}{
		{0, 12},   // < 1 falls back to the default 12
		{-5, 12},  // negative also falls back to 12
		{1, 1},    // in-range passes through
		{30, 30},  // upper bound
		{50, 30},  // > 30 clamps to 30
		{999, 30}, // clamp, not error
	}
	for _, c := range cases {
		got, err := o.List(context.Background(), "203.0.113.8", nil, c.limit, recommend.MIDVod)
		if err != nil {
			t.Fatalf("List(limit=%d) error = %v", c.limit, err)
		}
		if len(got) != c.want {
			t.Fatalf("List(limit=%d) len = %d, want %d", c.limit, len(got), c.want)
		}
	}
}

func TestListCacheHitSkipsCompute(t *testing.T) {
	repo := validRepo(map[int][]recommend.Candidate{
		recommend.MIDVod: {{ID: 1, TypeID: 1, Status: 1, TotalScore: 10, Name: "only"}},
	})
	o := New(repo, newMemCache(), &recordingLimiter{}, newMemVersion())

	for i := 0; i < 2; i++ {
		if _, err := o.List(context.Background(), "203.0.113.9", nil, 12, recommend.MIDVod); err != nil {
			t.Fatalf("List() #%d error = %v", i, err)
		}
	}
	if got := repo.candidateCallCount(recommend.MIDVod); got != 1 {
		t.Fatalf("Candidates calls = %d, want 1 (second request served from cache)", got)
	}
}

func TestListCacheDomainInvalidation(t *testing.T) {
	repo := validRepo(map[int][]recommend.Candidate{
		recommend.MIDVod: {{ID: 1, TypeID: 1, Status: 1, TotalScore: 10, Name: "a"}},
	})
	version := newMemVersion()
	o := New(repo, newMemCache(), &recordingLimiter{}, version)

	_, _ = o.List(context.Background(), "203.0.113.10", nil, 12, recommend.MIDVod)
	if repo.candidateCallCount(recommend.MIDVod) != 1 {
		t.Fatalf("Candidates calls = %d, want 1 after first request", repo.candidateCallCount(recommend.MIDVod))
	}

	version.bump("vod") // bumpDomain('vod') must invalidate the recommend cache
	_, _ = o.List(context.Background(), "203.0.113.10", nil, 12, recommend.MIDVod)
	if repo.candidateCallCount(recommend.MIDVod) != 2 {
		t.Fatalf("Candidates calls after bumpDomain = %d, want 2 (cache invalidated)", repo.candidateCallCount(recommend.MIDVod))
	}
}

func TestListCacheMissDegradeComputes(t *testing.T) {
	repo := validRepo(map[int][]recommend.Candidate{
		recommend.MIDVod: {{ID: 1, TypeID: 1, Status: 1, TotalScore: 10, Name: "only"}},
	})
	cache := newMemCache()
	cache.fail = context.DeadlineExceeded // simulate a Valkey outage
	o := New(repo, cache, &recordingLimiter{}, newMemVersion())

	got, err := o.List(context.Background(), "203.0.113.11", nil, 12, recommend.MIDVod)
	if err != nil {
		t.Fatalf("List() with failing cache must degrade to compute, got error %v", err)
	}
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("List() = %#v, want [1] (degraded compute)", got)
	}
}

func TestListRateLimitErrorPropagated(t *testing.T) {
	o := New(validRepo(nil), newMemCache(), &recordingLimiter{err: &RateError{Code: CodeTooManyRequests, RetryAfter: 42 * time.Second}}, newMemVersion())

	_, err := o.List(context.Background(), "203.0.113.12", nil, 12, recommend.MIDVod)
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("List() err = %v, want too_many_requests", err)
	}
	if RetryAfterSeconds(err) != 42 {
		t.Fatalf("RetryAfterSeconds = %d, want 42", RetryAfterSeconds(err))
	}
}

func TestListRepositoryErrorPropagated(t *testing.T) {
	repo := validRepo(nil)
	repo.candsErr = context.DeadlineExceeded
	o := New(repo, newMemCache(), &recordingLimiter{}, newMemVersion())

	_, err := o.List(context.Background(), "203.0.113.13", nil, 12, recommend.MIDVod)
	if err == nil {
		t.Fatal("List() = nil, want repository error propagated")
	}
}

func TestListPreferTypeErrorPropagated(t *testing.T) {
	repo := validRepo(nil)
	repo.preferErr = context.DeadlineExceeded
	o := New(repo, newMemCache(), &recordingLimiter{}, newMemVersion())

	uid := int64(7)
	_, err := o.List(context.Background(), "203.0.113.14", &uid, 12, recommend.MIDVod)
	if err == nil {
		t.Fatal("List() = nil, want PreferTypeIDs error propagated")
	}
}

func TestListNilCacheAndLimiterPassThrough(t *testing.T) {
	repo := validRepo(map[int][]recommend.Candidate{
		recommend.MIDArt: {{ID: 1, TypeID: 1, Status: 1, TotalScore: 10, Name: "art"}},
	})
	o := New(repo, nil, nil, nil) // no cache, no limiter, no version

	got, err := o.List(context.Background(), "203.0.113.15", nil, 12, recommend.MIDArt)
	if err != nil {
		t.Fatalf("List() = %v", err)
	}
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("List() = %#v, want [1]", got)
	}
}
