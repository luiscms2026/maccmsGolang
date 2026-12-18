package recommend

import (
	"context"
	"errors"
)

// CodeValidationFailed is the 422 machine code for an invalid mid
// (v11 ErrorCode::ValidationFailed), the same code v11 uses for every shape
// rejection on this endpoint.
const CodeValidationFailed = "validation_failed"

// ErrValidationFailed is the sentinel error for an invalid mid.
var ErrValidationFailed = errors.New("recommend: validation_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}

// Repository is the persistence boundary for the recommend slice. The
// production GORM adapter (GormRepository in gorm_repository.go) implements it
// against user_profile (08) and the content tables LEFT JOINed with
// content_quality_score (15); tests use an in-memory implementation.
type Repository interface {
	// PreferTypeIDs returns the member's preferred type ids parsed from
	// user_profile.prefer_types ([{type_id,w},...]). It returns an empty slice
	// when the member has no profile row, the JSON is not an array, or no entry
	// carries a positive type_id (v11 preferTypeIds()).
	PreferTypeIDs(ctx context.Context, userID int64) ([]int16, error)
	// Candidates returns the content rows joined with their quality score for
	// mid, optionally restricted to typeIDs (nil/empty = all types, i.e. the
	// popular fallback). Rows may include invisible content; visibility,
	// ranking and the top-N limit are applied by the service so the slice stays
	// testable without storage. Repository ordering is not relied upon.
	Candidates(ctx context.Context, mid int, typeIDs []int16) ([]Candidate, error)
}

// Service implements the D04 recommend slice: validate mid, normalize limit,
// pick personalized candidates (member preferred types) or the popular
// fallback, filter to visible content, rank by quality score and return the
// top-N.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

// List returns the recommended items for mid. userID is nil for guests (always
// the popular fallback). limit is normalized in place (see ResolveLimit); an
// invalid mid returns ErrValidationFailed.
//
// Fallback mirrors v11 list(): a member with preferred types gets only content
// under those types; if that yields nothing (no preferred types, none in this
// module, or all invisible), the popular list is returned instead.
func (s *Service) List(ctx context.Context, userID *int64, limit, mid int) ([]Item, error) {
	if !ValidMid(mid) {
		return nil, ErrValidationFailed
	}
	limit = ResolveLimit(limit)

	var preferTypeIDs []int16
	if userID != nil {
		ids, err := s.repo.PreferTypeIDs(ctx, *userID)
		if err != nil {
			return nil, err
		}
		preferTypeIDs = ids
	}

	items, err := s.topN(ctx, mid, preferTypeIDs, limit)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 && len(preferTypeIDs) > 0 {
		// Preferred types produced no visible candidates: fall back to popular.
		return s.topN(ctx, mid, nil, limit)
	}
	return items, nil
}

func (s *Service) topN(ctx context.Context, mid int, typeIDs []int16, limit int) ([]Item, error) {
	cands, err := s.repo.Candidates(ctx, mid, typeIDs)
	if err != nil {
		return nil, err
	}
	return VisibleTopN(cands, limit), nil
}
