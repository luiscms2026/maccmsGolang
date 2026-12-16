package contentquality

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/quality"
)

func midp(m int) *int           { return &m }
func scorep(f float64) *float64 { return &f }

func seed(t *testing.T, m *MemoryRepository, s Score, name string) {
	t.Helper()
	m.Seed(s, name)
}

func TestMarkRecommendConfirmsWithoutWrite(t *testing.T) {
	repo := NewMemoryRepository()
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 42, TotalScore: 71.16}, "示例影片")

	svc := New(repo)
	got, err := svc.MarkRecommend(context.Background(), quality.MIDVod, 42)
	if err != nil {
		t.Fatalf("MarkRecommend = %v, want nil", err)
	}
	if got != (quality.Confirm{Mid: quality.MIDVod, RID: 42}) {
		t.Fatalf("MarkRecommend = %+v, want {1 42}", got)
	}

	// The confirmation must not mutate the repository (issue #738: no write).
	rows, _ := repo.List(context.Background(), nil)
	if len(rows) != 1 {
		t.Fatalf("repository mutated by MarkRecommend: %d rows", len(rows))
	}
	if rows[0].Rid != 42 || rows[0].TotalScore != 71.16 {
		t.Fatalf("repository row changed by MarkRecommend: %+v", rows[0])
	}
}

func TestMarkRecommendUnknownMid(t *testing.T) {
	svc := New(NewMemoryRepository())
	_, err := svc.MarkRecommend(context.Background(), 3, 42)
	if got := quality.ErrorCode(err); got != quality.CodeValidationFailed {
		t.Fatalf("MarkRecommend(unknown mid) code = %q, want %q", got, quality.CodeValidationFailed)
	}
}

func TestMarkRecommendNotFound(t *testing.T) {
	repo := NewMemoryRepository()
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 1}, "x")
	svc := New(repo)

	_, err := svc.MarkRecommend(context.Background(), quality.MIDVod, 999)
	if got := quality.ErrorCode(err); got != quality.CodeNotFound {
		t.Fatalf("MarkRecommend(missing row) code = %q, want %q", got, quality.CodeNotFound)
	}
}

func TestMarkRecommendPropagatesRepoError(t *testing.T) {
	repo := NewMemoryRepository()
	want := errors.New("db down")
	repo.SetError(want)
	_, err := New(repo).MarkRecommend(context.Background(), quality.MIDVod, 42)
	if !errors.Is(err, want) {
		t.Fatalf("MarkRecommend error = %v, want %v", err, want)
	}
}

func TestDetailReturnsSubScores(t *testing.T) {
	repo := NewMemoryRepository()
	seed(t, repo, Score{
		Mid:               quality.MIDVod,
		Rid:               12,
		ScoreCompleteness: 80,
		ScoreBlurb:        50,
		ScoreCover:        100,
		ScoreResource:     34,
		ScoreDuplicate:    100,
		ScoreAudit:        100,
		TotalScore:        71.16,
		ScoreBehavior:     62,
		ScoreInteract:     67.89,
		ScoreComplete:     100,
		ScoreFresh:        60.65,
		IsColdStart:       0,
	}, "示例影片")

	got, err := New(repo).Detail(context.Background(), quality.MIDVod, 12)
	if err != nil {
		t.Fatalf("Detail = %v, want nil", err)
	}
	if got.Name != "示例影片" {
		t.Fatalf("Detail name = %q, want %q", got.Name, "示例影片")
	}
	if got.ScoreCompleteness != 80 || got.ScoreBlurb != 50 || got.ScoreCover != 100 ||
		got.ScoreResource != 34 || got.ScoreDuplicate != 100 || got.ScoreAudit != 100 {
		t.Fatalf("Detail sub-scores = %+v, want the seeded six dims", got)
	}
	if got.TotalScore != 71.16 {
		t.Fatalf("Detail total_score = %v, want 71.16", got.TotalScore)
	}
	if got.IsColdStart != 0 || got.ScoreBehavior != 62 || got.ScoreInteract != 67.89 ||
		got.ScoreComplete != 100 || got.ScoreFresh != 60.65 {
		t.Fatalf("Detail v10 fields = %+v", got)
	}
}

func TestDetailUnknownMid(t *testing.T) {
	_, err := New(NewMemoryRepository()).Detail(context.Background(), 3, 12)
	if got := quality.ErrorCode(err); got != quality.CodeValidationFailed {
		t.Fatalf("Detail(unknown mid) code = %q, want %q", got, quality.CodeValidationFailed)
	}
}

func TestDetailNotFound(t *testing.T) {
	repo := NewMemoryRepository()
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 1}, "x")
	_, err := New(repo).Detail(context.Background(), quality.MIDVod, 999)
	if got := quality.ErrorCode(err); got != quality.CodeNotFound {
		t.Fatalf("Detail(missing row) code = %q, want %q", got, quality.CodeNotFound)
	}
}

func TestListRankingSortDesc(t *testing.T) {
	repo := NewMemoryRepository()
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 1, TotalScore: 50}, "a")
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 2, TotalScore: 80}, "b")
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 3, TotalScore: 80}, "c") // tie: lower rid first (rid ASC)
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 4, TotalScore: 99}, "d")

	res, err := New(repo).ListRanking(context.Background(), ListFilter{Sort: "desc"})
	if err != nil {
		t.Fatalf("ListRanking = %v", err)
	}
	got := make([]uint32, len(res.Items))
	for i, it := range res.Items {
		got[i] = it.Rid
	}
	if want := []uint32{4, 2, 3, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListRanking order = %v, want %v", got, want)
	}
}

func TestListRankingSortAscAndMidTiebreak(t *testing.T) {
	repo := NewMemoryRepository()
	seed(t, repo, Score{Mid: quality.MIDArt, Rid: 9, TotalScore: 50}, "art")
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 9, TotalScore: 50}, "vod")

	res, err := New(repo).ListRanking(context.Background(), ListFilter{Sort: "asc"})
	if err != nil {
		t.Fatalf("ListRanking = %v", err)
	}
	// Equal total_score: mid asc -> vod(1) before art(2).
	if res.Items[0].Mid != quality.MIDVod || res.Items[1].Mid != quality.MIDArt {
		t.Fatalf("ListRanking mid tiebreak = %+v, want vod then art", res.Items)
	}
}

func TestListRankingFiltersAndPagination(t *testing.T) {
	repo := NewMemoryRepository()
	for i := uint32(1); i <= 5; i++ {
		seed(t, repo, Score{Mid: quality.MIDVod, Rid: i, TotalScore: float64(i) * 10, IsColdStart: 0}, "n")
	}
	// A cold-start row and an art row must be filtered out by mid filter.
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 6, TotalScore: 60, IsColdStart: 1}, "cold")
	seed(t, repo, Score{Mid: quality.MIDArt, Rid: 7, TotalScore: 60, IsColdStart: 0}, "art")

	svc := New(repo)
	mid := quality.MIDVod
	res, err := svc.ListRanking(context.Background(), ListFilter{
		Mid: &mid, Sort: "desc", Page: 2, PerPage: 2, ExcludeColdStart: true,
	})
	if err != nil {
		t.Fatalf("ListRanking = %v", err)
	}
	if res.Total != 5 {
		t.Fatalf("ListRanking total = %d, want 5 (6 vod rows minus 1 cold)", res.Total)
	}
	if res.TotalPages != 3 {
		t.Fatalf("ListRanking total_pages = %d, want 3", res.TotalPages)
	}
	if len(res.Items) != 2 {
		t.Fatalf("ListRanking page items = %d, want 2", len(res.Items))
	}
	// desc by total_score: page 2 of [50,40,30,20,10] -> [30,20].
	got := []uint32{res.Items[0].Rid, res.Items[1].Rid}
	if want := []uint32{3, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListRanking page 2 = %v, want %v", got, want)
	}
}

func TestListRankingScoreInterval(t *testing.T) {
	repo := NewMemoryRepository()
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 1, TotalScore: 19.99}, "a")
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 2, TotalScore: 20}, "b")
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 3, TotalScore: 60}, "c")
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 4, TotalScore: 80}, "d")

	res, err := New(repo).ListRanking(context.Background(), ListFilter{
		MinScore: scorep(20), MaxScore: scorep(60),
	})
	if err != nil {
		t.Fatalf("ListRanking = %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("ListRanking total = %d, want 2 ([20,60] closed)", res.Total)
	}
	got := make([]uint32, len(res.Items))
	for i, it := range res.Items {
		got[i] = it.Rid
	}
	if want := []uint32{3, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListRanking interval = %v, want %v", got, want)
	}
}

func TestDistributionBuckets(t *testing.T) {
	repo := NewMemoryRepository()
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 1, TotalScore: 0}, "a")      // 0-19
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 2, TotalScore: 19.99}, "b")  // 0-19
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 3, TotalScore: 20}, "c")     // 20-39
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 4, TotalScore: 39.99}, "d")  // 20-39
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 5, TotalScore: 40}, "e")     // 40-59
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 6, TotalScore: 60}, "f")     // 60-79
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 7, TotalScore: 79.99}, "g")  // 60-79
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 8, TotalScore: 80}, "h")     // 80-100
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 9, TotalScore: 100}, "i")    // 80-100
	seed(t, repo, Score{Mid: quality.MIDArt, Rid: 10, TotalScore: 100}, "art") // other mid

	got, err := New(repo).Distribution(context.Background(), midp(quality.MIDVod))
	if err != nil {
		t.Fatalf("Distribution = %v", err)
	}
	want := Distribution{B0019: 2, B2039: 2, B4059: 1, B6079: 2, B80100: 2}
	if got != want {
		t.Fatalf("Distribution = %+v, want %+v", got, want)
	}
}

func TestDistributionUnaffectedByFilters(t *testing.T) {
	repo := NewMemoryRepository()
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 1, TotalScore: 30, IsColdStart: 1}, "cold")
	seed(t, repo, Score{Mid: quality.MIDVod, Rid: 2, TotalScore: 70, IsColdStart: 0}, "hot")

	// Distribution only filters by mid, not by cold-start or score interval.
	got, err := New(repo).Distribution(context.Background(), midp(quality.MIDVod))
	if err != nil {
		t.Fatalf("Distribution = %v", err)
	}
	if want := (Distribution{B2039: 1, B6079: 1}); got != want {
		t.Fatalf("Distribution = %+v, want %+v", got, want)
	}
}

func TestRepositoryErrorPropagates(t *testing.T) {
	repo := NewMemoryRepository()
	want := errors.New("db down")
	repo.SetError(want)
	svc := New(repo)

	if _, err := svc.ListRanking(context.Background(), ListFilter{}); !errors.Is(err, want) {
		t.Fatalf("ListRanking error = %v, want %v", err, want)
	}
	if _, err := svc.Distribution(context.Background(), nil); !errors.Is(err, want) {
		t.Fatalf("Distribution error = %v, want %v", err, want)
	}
	if _, err := svc.Detail(context.Background(), quality.MIDVod, 1); !errors.Is(err, want) {
		t.Fatalf("Detail error = %v, want %v", err, want)
	}
}
