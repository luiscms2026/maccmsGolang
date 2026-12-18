package orderadmin

import (
	"context"
	"time"
)

// Store is the persistence boundary for the orderadmin slice. A GORM adapter
// implements it in production; MemoryStore backs tests and local development.
// It owns the raw payment_order reads and hard deletes. The list method must
// return rows ordered `id desc` (v11 adminListOrders), and the delete-all path
// must chunk (v11 BatchDeleteTarget::ALL_CHUNK = 5000) so one statement never
// locks the whole table.
type Store interface {
	// ListAdmin lists all orders ordered `id desc`, filtered by the optional
	// status/pay_type/user_id/code/start_date/end_date keys, paginated.
	ListAdmin(ctx context.Context, f Filter, page, perPage int) ([]Order, int64, error)
	// FindAdmin loads an order by id (admin view, all columns incl. paid_at
	// and remarks). A missing id reports found=false.
	FindAdmin(ctx context.Context, id int64) (*Order, bool, error)
	// DeleteMany hard-deletes the given ids and returns the actual number of
	// deleted rows (missing ids are ignored, no 404).
	DeleteMany(ctx context.Context, ids []int64) (int64, error)
	// DeleteAll hard-deletes every row (in bounded batches) and returns the
	// number of deleted rows.
	DeleteAll(ctx context.Context) (int64, error)
}

// Service implements the D09 recharge-order admin slice (list / detail /
// batch hard delete). It carries no permission boundary: order.read and
// order.delete are enforced by the HTTP adapter before these methods are
// called (per the task contract), so a caller that reaches List/Detail/
// BatchDelete is already authorized.
type Service struct {
	store Store
}

// New returns a Service backed by store.
func New(store Store) *Service {
	return &Service{store: store}
}

// List returns the admin order list, mirroring v11
// PaymentAdminService::adminListOrders: rows ordered `id desc`, filtered by the
// optional status/pay_type/user_id/code/start_date/end_date keys, with the
// total count. page must be >= 1 and 1 <= perPage <= 100 (else
// ErrValidationFailed 422); the status filter must be 0/1/2 and the date range
// must be both-or-neither with end >= start.
func (s *Service) List(ctx context.Context, f Filter, page, perPage int) (*Page, error) {
	if err := validatePage(page, perPage); err != nil {
		return nil, err
	}
	if err := validateFilter(f); err != nil {
		return nil, err
	}
	items, total, err := s.store.ListAdmin(ctx, f, page, perPage)
	if err != nil {
		return nil, err
	}
	return &Page{Items: items, Total: total}, nil
}

// Detail returns one admin order by id, mirroring v11
// PaymentAdminService::adminShowOrder. A missing id returns ErrNotFound (404).
// The returned Order carries every column, including paid_at and remarks.
func (s *Service) Detail(ctx context.Context, id int64) (*Order, error) {
	o, found, err := s.store.FindAdmin(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return o, nil
}

// BatchDelete physically deletes orders in bulk, mirroring v11
// adminDeleteOrders + BatchDeleteTarget::delete: when all is true it deletes
// every row (ids is ignored); otherwise it deletes the given ids (de-duplicated
// and filtered to positive values), skipping missing ids and returning the
// actual number of deleted rows. Rows outside the target are never touched.
func (s *Service) BatchDelete(ctx context.Context, ids []int64, all bool) (int64, error) {
	if all {
		return s.store.DeleteAll(ctx)
	}
	cleaned := dedupePositive(ids)
	if len(cleaned) == 0 {
		return 0, nil
	}
	return s.store.DeleteMany(ctx, cleaned)
}

// validatePage mirrors the v11 AdminOrdersListValidate bounds: page >= 1 and
// 1 <= perPage <= 100, else validation_failed (422).
func validatePage(page, perPage int) error {
	if page < 1 || perPage < 1 || perPage > MaxPerPage {
		return ErrValidationFailed
	}
	return nil
}

// validateFilter mirrors the v11 semantic filter rules that have real meaning
// beyond request shape: status must be 0/1/2, and start_date/end_date must be
// both present or both absent, parse as Y-m-d dates, and end must not precede
// start (PaymentAdminService::assertDateRange). The HTTP adapter owns the
// remaining shape rules (unknown keys, pay_type/code length, user_id > 0).
func validateFilter(f Filter) error {
	if f.Status != nil && (*f.Status < StatusPending || *f.Status > StatusCanceled) {
		return ErrValidationFailed
	}
	hasStart := f.StartDate != ""
	hasEnd := f.EndDate != ""
	if hasStart != hasEnd {
		return ErrValidationFailed
	}
	if hasStart {
		start, err := time.Parse("2006-01-02", f.StartDate)
		if err != nil {
			return ErrValidationFailed
		}
		end, err := time.Parse("2006-01-02", f.EndDate)
		if err != nil {
			return ErrValidationFailed
		}
		if end.Before(start) {
			return ErrValidationFailed
		}
	}
	return nil
}

// dedupePositive de-duplicates ids and drops non-positive values, mirroring
// BatchDeleteTarget::parse's `array_unique` + positive-int filter. The empty
// result means "nothing to delete" (0 rows), not an error.
func dedupePositive(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
