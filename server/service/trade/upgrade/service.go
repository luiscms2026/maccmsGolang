package upgrade

import (
	"context"
	"time"
)

// GroupLoader is the persistence boundary for the quotation slice. The
// integrator implements FindPurchasable against user_group; tests use an
// in-memory double. It is the only storage dependency of the quote path —
// nothing here writes.
type GroupLoader interface {
	// FindPurchasable loads a user_group row by id restricted to status=1
	// (mirroring v11 `where('id', id)->where('status', 1)`). A missing or
	// disabled row returns (nil, nil).
	FindPurchasable(ctx context.Context, groupID int) (*Group, error)
}

// Service implements the D09 group-upgrade quotation (v11
// GroupUpgradeService::quotePrice): validate group id and duration, load the
// purchasable group, resolve the payable points and reject a price below 1. It
// performs no writes and never touches the ledger.
type Service struct {
	loader GroupLoader
}

// New returns a Service backed by loader.
func New(loader GroupLoader) *Service {
	return &Service{loader: loader}
}

// QuotePrice mirrors v11 quotePrice(groupId, duration): an unknown duration or
// a group id below MinPaidGroupID fails with ErrGroupUpgradeInvalid before any
// lookup; a missing/disabled group fails the same way; a resolved price below
// 1 fails too. On success it returns the group and the payable points.
func (s *Service) QuotePrice(ctx context.Context, groupID int, duration string, now time.Time) (QuoteResult, error) {
	if DurationDays(duration) == 0 || groupID < MinPaidGroupID {
		return QuoteResult{}, ErrGroupUpgradeInvalid
	}

	g, err := s.loader.FindPurchasable(ctx, groupID)
	if err != nil {
		return QuoteResult{}, err
	}
	if g == nil {
		return QuoteResult{}, ErrGroupUpgradeInvalid
	}

	return Quote(*g, duration, now)
}
