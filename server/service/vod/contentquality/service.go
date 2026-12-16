package contentquality

import (
	"context"
	"sort"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/quality"
)

// Repository is the read-only persistence boundary for content_quality_score.
// The integrator implements it against the content_quality_score table plus a
// name lookup against vod/art/manga; tests use MemoryRepository.
type Repository interface {
	// HasScoreRow reports whether a content_quality_score row exists for
	// (mid, rid). It is the same boundary the quality package's recommend
	// confirmation consumes.
	quality.Repository

	// List returns every score row, optionally restricted to one mid (nil =
	// all mids). Score-range / cold-start filtering, sorting and pagination are
	// applied by the service so the slice stays testable without storage.
	List(ctx context.Context, mid *int) ([]Score, error)

	// Find returns one score row by (mid, rid), or nil when it does not exist.
	Find(ctx context.Context, mid, rid int) (*Score, error)

	// Names resolves the content name for each rid of one mid in a single
	// batch (v11 attachNames: one IN() query per mid). A missing content is
	// simply absent from the returned map (v11 leaves the name as "").
	Names(ctx context.Context, mid int, rids []int) (map[int]string, error)
}

// ListFilter carries the GET /admin/content-quality query parameters (v11
// AdminContentQualityListValidate plus ContentQualityService::listRanking).
type ListFilter struct {
	// Mid restricts to one content module (1=vod 2=art 12=manga); nil = all.
	Mid *int
	// Sort is "asc" for ascending total_score or anything else for descending.
	Sort string
	// Page and PerPage are 1-based pagination (v11 think-orm page()).
	Page    int
	PerPage int
	// MinScore/MaxScore bound total_score with a closed interval (issue #840).
	MinScore *float64
	MaxScore *float64
	// ExcludeColdStart drops is_cold_start=1 rows (issue #738).
	ExcludeColdStart bool
}

// ListResult is the ranked page plus the pagination summary (v11 listRanking
// return shape; the distribution is a separate Distribution call, exactly as
// v11's controller splits them).
type ListResult struct {
	Items      []Item
	Total      int64
	Page       int
	PerPage    int
	TotalPages int
}

// Service implements the four content-quality read operations.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

// ListRanking mirrors v11 ContentQualityService::listRanking: a read-only pass
// over content_quality_score filtered by mid and the closed score interval,
// ordered by total_score (then mid, then rid), paginated. ExcludeColdStart
// drops cold-start rows before counting and paging. The repository is read once
// for the whole scope; every remaining filter is applied in Go so the slice is
// testable without storage. It never recomputes scores.
func (s *Service) ListRanking(ctx context.Context, f ListFilter) (ListResult, error) {
	rows, err := s.repo.List(ctx, f.Mid)
	if err != nil {
		return ListResult{}, err
	}

	filtered := filterRows(rows, f)
	sortRows(filtered, f.Sort == "asc")

	page := f.Page
	if page < 1 {
		page = 1
	}
	perPage := f.PerPage
	if perPage < 1 {
		perPage = 20
	}

	total := int64(len(filtered))
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}

	start := (page - 1) * perPage
	if start > len(filtered) {
		start = len(filtered)
	}
	end := start + perPage
	if end > len(filtered) {
		end = len(filtered)
	}

	items, err := s.withNames(ctx, filtered[start:end])
	if err != nil {
		return ListResult{}, err
	}

	return ListResult{
		Items:      items,
		Total:      total,
		Page:       page,
		PerPage:    perPage,
		TotalPages: int(totalPages),
	}, nil
}

// Distribution mirrors v11 ContentQualityService::distribution: the total_score
// histogram over the mid-filtered scope, unaffected by pagination or the score
// interval. Five 20-point buckets, always present.
func (s *Service) Distribution(ctx context.Context, mid *int) (Distribution, error) {
	rows, err := s.repo.List(ctx, mid)
	if err != nil {
		return Distribution{}, err
	}
	var d Distribution
	for _, r := range rows {
		switch bucket(r.TotalScore) {
		case 0:
			d.B0019++
		case 1:
			d.B2039++
		case 2:
			d.B4059++
		case 3:
			d.B6079++
		default:
			d.B80100++
		}
	}
	return d, nil
}

// Detail mirrors v11 ContentQualityService::detail: an unknown mid is a
// validation_failed (422); a missing (mid, rid) score row is a not_found (404);
// otherwise the row plus its content name is returned. The six diagnostic
// sub-scores are read from the precomputed row, not recomputed.
func (s *Service) Detail(ctx context.Context, mid, rid int) (Item, error) {
	if !quality.IsKnownMid(mid) {
		return Item{}, &quality.Error{Code: quality.CodeValidationFailed}
	}
	row, err := s.repo.Find(ctx, mid, rid)
	if err != nil {
		return Item{}, err
	}
	if row == nil {
		return Item{}, &quality.Error{Code: quality.CodeNotFound}
	}
	name := ""
	names, err := s.repo.Names(ctx, mid, []int{rid})
	if err != nil {
		return Item{}, err
	}
	if n, ok := names[rid]; ok {
		name = n
	}
	return toItem(*row, name), nil
}

// MarkRecommend mirrors v11 ContentQualityService::markRecommend by delegating
// to the quality package's already-implemented confirmation: an unknown mid is
// validation_failed, a missing score row is not_found, otherwise (mid, rid) is
// confirmed without any write (issue #738 — the recommend flag is only ever set
// by a human on the content edit page).
func (s *Service) MarkRecommend(ctx context.Context, mid, rid int) (quality.Confirm, error) {
	return quality.New(s.repo).MarkRecommend(ctx, mid, rid)
}

// withNames resolves the content name for each row in one batch per mid (v11
// attachNames), returning the rows as Items.
func (s *Service) withNames(ctx context.Context, rows []Score) ([]Item, error) {
	type key struct {
		mid uint8
		rid uint32
	}
	nameMap := make(map[key]string)
	byMid := make(map[uint8][]int)
	for _, r := range rows {
		byMid[r.Mid] = append(byMid[r.Mid], int(r.Rid))
	}
	for mid, rids := range byMid {
		m, err := s.repo.Names(ctx, int(mid), rids)
		if err != nil {
			return nil, err
		}
		for rid, name := range m {
			nameMap[key{mid, uint32(rid)}] = name
		}
	}

	items := make([]Item, len(rows))
	for i, r := range rows {
		items[i] = toItem(r, nameMap[key{r.Mid, r.Rid}])
	}
	return items, nil
}

// filterRows applies the non-mid ListFilter predicates in Go (v11 listRanking's
// WHERE clauses): exclude_cold_start, min_score and max_score (closed interval).
func filterRows(rows []Score, f ListFilter) []Score {
	out := make([]Score, 0, len(rows))
	for _, r := range rows {
		if f.ExcludeColdStart && r.IsColdStart != 0 {
			continue
		}
		if f.MinScore != nil && r.TotalScore < *f.MinScore {
			continue
		}
		if f.MaxScore != nil && r.TotalScore > *f.MaxScore {
			continue
		}
		out = append(out, r)
	}
	return out
}

// sortRows orders rows by total_score (asc or desc), then mid asc, then rid
// asc (v11 `ORDER BY total_score $dir, mid ASC, rid ASC`).
func sortRows(rows []Score, asc bool) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].TotalScore != rows[j].TotalScore {
			if asc {
				return rows[i].TotalScore < rows[j].TotalScore
			}
			return rows[i].TotalScore > rows[j].TotalScore
		}
		if rows[i].Mid != rows[j].Mid {
			return rows[i].Mid < rows[j].Mid
		}
		return rows[i].Rid < rows[j].Rid
	})
}

// bucket maps a total_score to its 20-point histogram bucket index
// (v11 distribution's CASE: [0,20) [20,40) [40,60) [60,80) [80,100]).
func bucket(total float64) int {
	switch {
	case total < 20:
		return 0
	case total < 40:
		return 1
	case total < 60:
		return 2
	case total < 80:
		return 3
	default:
		return 4
	}
}

// toItem maps a score row plus its content name to the read response shape.
func toItem(s Score, name string) Item {
	return Item{
		Mid:               s.Mid,
		Rid:               s.Rid,
		Name:              name,
		TotalScore:        s.TotalScore,
		ScoreBehavior:     s.ScoreBehavior,
		ScoreInteract:     s.ScoreInteract,
		ScoreComplete:     s.ScoreComplete,
		ScoreFresh:        s.ScoreFresh,
		IsColdStart:       s.IsColdStart,
		ScoreCompleteness: s.ScoreCompleteness,
		ScoreBlurb:        s.ScoreBlurb,
		ScoreCover:        s.ScoreCover,
		ScoreResource:     s.ScoreResource,
		ScoreDuplicate:    s.ScoreDuplicate,
		ScoreAudit:        s.ScoreAudit,
		AiScore:           s.AiScore,
		AiScoreUpdatedAt:  s.AiScoreUpdatedAt,
		ComputedAt:        s.ComputedAt,
	}
}
