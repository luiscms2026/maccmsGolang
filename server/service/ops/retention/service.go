package retention

import (
	"context"
	"time"
)

// Service implements StatRetentionService: it turns stat_session rows into
// stat_retention cells for the visitor cohort. It holds no database handle;
// the only I/O goes through the injected Store (a GORM adapter in production,
// MemoryStore in tests), so the slice stays dependency-free and the
// DELETE+INSERT transaction is owned by the store.
type Service struct {
	store Store
	now   func() time.Time
}

// New returns a Service backed by store. now defaults to time.Now and is used
// only to resolve the reference day when ComputeBatch is called without an
// explicit --at.
func New(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// ComputeBatch is the stat:retention entry point (php think stat:retention
// --days=N [--at=Y-m-d]). It computes days cells, one per interval in 1..days,
// each anchored so that cohort_date + interval == reference: the reference day
// (--at, or yesterday when empty) must be a fully-completed day, so both the
// first-visit day and the return day are complete and the rate is not
// depressed by in-progress data.
//
// at == "" means "not provided" → resolveReferenceDay defaults to yesterday
// (v11 passes null); a provided but malformed at returns ErrInvalidReference.
func (s *Service) ComputeBatch(ctx context.Context, days int, at string) ([]Cell, error) {
	if days < MinDays || days > MaxDays {
		return nil, ErrInvalidDays
	}

	reference, err := resolveReferenceDay(s.now(), at)
	if err != nil {
		return nil, err
	}

	cells := make([]Cell, 0, days)
	for interval := 1; interval <= days; interval++ {
		cell, err := s.ComputeCell(ctx, reference, interval)
		if err != nil {
			return nil, err
		}
		cells = append(cells, cell)
	}
	return cells, nil
}

// ComputeCell computes and persists one retention cell for the visitor cohort:
// the cell whose cohort_date = reference - interval days and whose return
// window is the reference day. It is the Go counterpart of v11
// StatRetentionService::computeCell.
//
// The two visitor sets are fetched from stat_session (started_at in the
// half-open [from, to) window, deduplicated by (ip_truncated, device_category))
// and intersected in-process. The result is persisted via Store.UpsertCell —
// DELETE then INSERT in one transaction — and returned with its derived rate.
func (s *Service) ComputeCell(ctx context.Context, reference string, interval int) (Cell, error) {
	if interval < 1 {
		return Cell{}, ErrInvalidInterval
	}

	ref, err := time.ParseInLocation(DateLayout, reference, time.Local)
	if err != nil {
		return Cell{}, ErrInvalidReference
	}

	cohort := ref.AddDate(0, 0, -interval)
	cohortDate := cohort.Format(DateLayout)

	cohortFrom := cohortDate + " 00:00:00"
	cohortTo := cohort.AddDate(0, 0, 1).Format(DateLayout) + " 00:00:00"
	returnFrom := reference + " 00:00:00"
	returnTo := ref.AddDate(0, 0, 1).Format(DateLayout) + " 00:00:00"

	cohortSet, err := s.store.DistinctVisitors(ctx, cohortFrom, cohortTo)
	if err != nil {
		return Cell{}, err
	}
	returnSet, err := s.store.DistinctVisitors(ctx, returnFrom, returnTo)
	if err != nil {
		return Cell{}, err
	}

	cohortSize := len(cohortSet)
	returned := intersectSize(cohortSet, returnSet)

	cell := Cell{
		CohortDate:    cohortDate,
		CohortType:    CohortTypeVisitor,
		IntervalDays:  interval,
		CohortSize:    cohortSize,
		ReturnedCount: returned,
		RetentionRate: Rate(returned, cohortSize),
	}

	if err := s.store.UpsertCell(ctx, cell); err != nil {
		return Cell{}, err
	}
	return cell, nil
}

// resolveReferenceDay returns the reference day (Y-m-d): yesterday's date when
// at is empty, otherwise at itself after validating it round-trips as Y-m-d
// (v11 StatRetentionService::resolveReferenceDay).
func resolveReferenceDay(now time.Time, at string) (string, error) {
	if at == "" {
		return now.AddDate(0, 0, -1).Format(DateLayout), nil
	}
	parsed, err := time.ParseInLocation(DateLayout, at, time.Local)
	if err != nil {
		return "", ErrInvalidReference
	}
	if parsed.Format(DateLayout) != at {
		return "", ErrInvalidReference
	}
	return at, nil
}

// intersectSize returns the number of keys present in both sets (v11
// array_intersect_key of the two distinct-visitor sets).
func intersectSize(a, b map[VisitorKey]struct{}) int {
	n := 0
	for k := range a {
		if _, ok := b[k]; ok {
			n++
		}
	}
	return n
}
