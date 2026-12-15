package quality

import "context"

// Repository is the persistence boundary for the recommend confirmation. The
// integrator implements HasScoreRow against content_quality_score; tests use an
// in-memory implementation. This is the only storage dependency of the
// recommend half — nothing here writes.
type Repository interface {
	// HasScoreRow reports whether a content_quality_score row exists for
	// (mid, rid).
	HasScoreRow(ctx context.Context, mid, rid int) (bool, error)
}

// Service implements the D02 「标为推荐」 confirmation (v11
// ContentQualityService::markRecommend). It confirms that a quality-score row
// exists for the content and returns (mid, rid) — and writes nothing, matching
// v11/issue #738: the recommend flag is only ever set by a human on the
// content edit page.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

// Confirm is the markRecommend result: the confirmed (mid, rid), unchanged.
type Confirm struct {
	Mid int
	RID int
}

// MarkRecommend mirrors v11 markRecommend: an unknown mid is a
// validation_failed, a missing quality-score row is a not_found, otherwise the
// (mid, rid) is confirmed without any write.
func (s *Service) MarkRecommend(ctx context.Context, mid, rid int) (Confirm, error) {
	if !IsKnownMid(mid) {
		return Confirm{}, &Error{Code: CodeValidationFailed}
	}
	ok, err := s.repo.HasScoreRow(ctx, mid, rid)
	if err != nil {
		return Confirm{}, err
	}
	if !ok {
		return Confirm{}, &Error{Code: CodeNotFound}
	}
	return Confirm{Mid: mid, RID: rid}, nil
}
