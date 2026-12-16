package cash

import "context"

// Ledger is the 18-domain points-ledger entry point consumed by this slice. It
// mirrors the three PointsLedgerService primitives CashService calls
// (app/common/service/points/PointsLedgerService.php): freeze, unfreeze and
// settleFrozen. The cash package never touches user.points/points_froze
// itself; the integrator wires the real implementation, which owns the
// points_log rows and the conditional balance updates.
//
// Errors returned by Ledger methods are propagated verbatim by this package
// and are mapped by the 18-domain's own code helper (not by cash.Code). The
// in-memory store calls the ledger inside its lock so a ledger failure rolls
// the cash-row change back, exactly like v11's single Db::transaction.
type Ledger interface {
	// Freeze moves amount from points to points_froze (no points_log row):
	// v11 `freeze()`. amount<=0 is a validation failure; insufficient balance
	// is points_insufficient_balance; an unknown user is not_found.
	Freeze(ctx context.Context, uid, amount int64) error
	// Unfreeze moves amount back from points_froze to points (no points_log
	// row): v11 `unfreeze()`. A points_froze < amount mismatch is a data
	// inconsistency (internal_error).
	Unfreeze(ctx context.Context, uid, amount int64) error
	// SettleFrozen spends amount from points_froze and writes a negative
	// points_log row keyed by idempotencyKey: v11 `settleFrozen()`.
	SettleFrozen(ctx context.Context, uid int64, bizType, idempotencyKey string, amount int64, bizID, remark string) error
}

// Store is the persistence boundary for the cash table. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev. Each
// write method must run its cash-row change and the corresponding ledger call
// inside a single DB transaction, so that a ledger failure rolls the row
// change back (v11's `Db::transaction` ownership). The conditional-update
// methods return ErrCashNotPending when `WHERE status=0` affected 0 rows.
type Store interface {
	// Find returns the cash row by id (approve/reject pre-read), or found=false.
	Find(ctx context.Context, id int64) (*Cash, bool, error)
	// FindOwn returns the cash row by id AND user_id (cancel pre-read). An id
	// that exists for a different user reports found=false, mirroring v11's
	// merged "not found / not yours" 404 semantics for member-scoped reads.
	FindOwn(ctx context.Context, id, userID int64) (*Cash, bool, error)
	// Apply atomically freezes req.Points through ledger and inserts a
	// status=0 row, returning the saved row. A ledger failure rolls the insert
	// back (no row is written).
	Apply(ctx context.Context, req ApplyRequest, ledger Ledger) (*Cash, error)
	// Approve atomically advances the pending row to StatusPaid (audited by
	// adminID) and settles the frozen points through ledger. Returns
	// ErrCashNotPending when the conditional update affected 0 rows; the
	// service has already mapped a missing id to ErrNotFound via Find.
	Approve(ctx context.Context, id, adminID int64, ledger Ledger) (*Cash, error)
	// Reject atomically advances the pending row to StatusRejected (audited by
	// adminID) and unfreezes the points through ledger.
	Reject(ctx context.Context, id, adminID int64, ledger Ledger) (*Cash, error)
	// Cancel atomically advances the pending row to StatusCanceled (own row,
	// filtered by user_id) and unfreezes the points through ledger.
	Cancel(ctx context.Context, id, userID int64, ledger Ledger) (*Cash, error)
	// ListOwn returns the member's own rows newest-first, paginated (v11
	// listOwn). Only rows whose user_id equals userID are returned.
	ListOwn(ctx context.Context, userID int64, page, perPage int) ([]*Cash, int64, error)
	// List returns the admin list filtered/paginated newest-first (v11
	// adminList); the status filter drives the v11 idx_status_time path.
	List(ctx context.Context, f ListFilter, page, perPage int) ([]*Cash, int64, error)
	// ShowOwn returns one of the member's own rows by id AND user_id, or
	// found=false (v11 showOwn merged "not found / not yours" 404 semantics).
	ShowOwn(ctx context.Context, id, userID int64) (*Cash, bool, error)
	// BatchApprove approves ids per-row, reusing the single-row status=0
	// conditional update + settleFrozen (v11 approveMany). Ids whose row
	// already left status=0 — or does not exist — are skipped and never
	// re-settled; any other error fails the batch immediately.
	BatchApprove(ctx context.Context, ids []int64, adminID int64, ledger Ledger) (BatchResult, error)
	// BatchDelete physically deletes ids per-row (v11 deleteRows/adminDelete).
	// A still-pending row is deleted under the status=0 gate and its frozen
	// points unfrozen; a row that already left status=0 is deleted without
	// touching funds. Returns the number of rows actually deleted.
	BatchDelete(ctx context.Context, ids []int64, ledger Ledger) (int64, error)
}

// Service implements the D09 withdrawal slice: apply plus the mutually
// exclusive approve/reject/cancel state machine.
type Service struct {
	store  Store
	ledger Ledger
	config ConfigSource
}

// New returns a Service backed by the given store, 18-domain ledger and cash
// config source.
func New(store Store, ledger Ledger, config ConfigSource) *Service {
	return &Service{store: store, ledger: ledger, config: config}
}

// Apply submits a withdrawal request: it checks the switch and minimum, then
// atomically freezes points and inserts a status=0 row. It mirrors v11
// CashService::apply for the native points entry (the v10 applyByMoney/money
// entry is out of scope). The bank/payee fields are taken as given; shape
// validation (require/max length) is the HTTP adapter's job, exactly as v11
// splits CashApplyValidate from CashService.
//
// The points <= 0 case is deliberately not re-checked here: v11's apply()
// leaves it to PointsLedgerService::freeze() (which rejects amount <= 0), and
// the minimum check runs first, matching the v11 order
// cash_disabled → cash_amount_below_min → freeze.
func (s *Service) Apply(ctx context.Context, userID, points int64, bankName, bankNo, payeeName string) (*CashView, error) {
	cfg, err := s.config.Cash(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, ErrCashDisabled
	}
	if cfg.MinPoints > 0 && points < cfg.MinPoints {
		return nil, ErrCashAmountBelowMin
	}
	if cfg.Ratio < 1 {
		// v11 intdiv(..., 0) would be a fatal division-by-zero (500). A
		// cash_ratio below 1 is a config inconsistency, not a member input.
		return nil, ErrInternalError
	}

	req := ApplyRequest{
		UserID:     userID,
		Points:     points,
		MoneyCents: MoneyCents(points, cfg.Ratio),
		BankName:   bankName,
		BankNo:     bankNo,
		PayeeName:  payeeName,
	}
	row, err := s.store.Apply(ctx, req, s.ledger)
	if err != nil {
		return nil, err
	}
	return row.view(false), nil
}

// Approve audits a pending withdrawal through (status 0→1), settling the
// frozen points with a negative cash_withdraw ledger entry. It mirrors v11
// CashService::approve: a pre-read maps a missing id to ErrNotFound, then the
// conditional update `WHERE status=0` makes the transition exclusive — a
// concurrent approve/reject/cancel loser gets ErrCashNotPending.
func (s *Service) Approve(ctx context.Context, id, adminID int64) (*CashView, error) {
	if _, found, err := s.store.Find(ctx, id); err != nil {
		return nil, err
	} else if !found {
		return nil, ErrNotFound
	}

	row, err := s.store.Approve(ctx, id, adminID, s.ledger)
	if err != nil {
		return nil, err
	}
	return row.view(true), nil
}

// Reject audits a pending withdrawal down (status 0→2), returning the frozen
// points without a ledger entry. The mutual-exclusion semantics are identical
// to Approve.
func (s *Service) Reject(ctx context.Context, id, adminID int64) (*CashView, error) {
	if _, found, err := s.store.Find(ctx, id); err != nil {
		return nil, err
	} else if !found {
		return nil, ErrNotFound
	}

	row, err := s.store.Reject(ctx, id, adminID, s.ledger)
	if err != nil {
		return nil, err
	}
	return row.view(true), nil
}

// Cancel lets the owner withdraw their own still-pending request (status 0→3),
// returning the frozen points without a ledger entry. It mirrors v11
// CashService::cancel: the pre-read is scoped to id AND user_id (a different
// user's row reports ErrNotFound), and the conditional update re-asserts
// user_id AND status=0 so the transition stays exclusive with approve/reject.
func (s *Service) Cancel(ctx context.Context, userID, id int64) (*CashView, error) {
	if _, found, err := s.store.FindOwn(ctx, id, userID); err != nil {
		return nil, err
	} else if !found {
		return nil, ErrNotFound
	}

	row, err := s.store.Cancel(ctx, id, userID, s.ledger)
	if err != nil {
		return nil, err
	}
	return row.view(false), nil
}

// ListOwn returns the member's own withdrawal rows newest-first, paginated
// (v11 listOwn / GET /api/cash). The member-facing view omits audited_by.
func (s *Service) ListOwn(ctx context.Context, userID int64, page, perPage int) ([]*CashView, int64, error) {
	rows, total, err := s.store.ListOwn(ctx, userID, page, perPage)
	if err != nil {
		return nil, 0, err
	}
	return viewList(rows, false), total, nil
}

// List returns the admin withdrawal list filtered/paginated newest-first
// (v11 adminList / GET /admin/cash). The admin-facing view exposes audited_by.
func (s *Service) List(ctx context.Context, f ListFilter, page, perPage int) ([]*CashView, int64, error) {
	rows, total, err := s.store.List(ctx, f, page, perPage)
	if err != nil {
		return nil, 0, err
	}
	return viewList(rows, true), total, nil
}

// ShowOwn returns one of the member's own withdrawal rows (v11 showOwn /
// GET /api/cash/{id}); a missing id or another member's row reports ErrNotFound.
func (s *Service) ShowOwn(ctx context.Context, userID, id int64) (*CashView, error) {
	row, found, err := s.store.ShowOwn(ctx, id, userID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return row.view(false), nil
}

// BatchApprove audits a batch of ids through (v11 approveMany /
// POST /admin/cash/approve). Each id is processed once; rows that already left
// status=0 (or don't exist) are skipped without a second settlement, matching
// the v11 partial-success semantics.
func (s *Service) BatchApprove(ctx context.Context, ids []int64, adminID int64) (BatchResult, error) {
	return s.store.BatchApprove(ctx, ids, adminID, s.ledger)
}

// BatchDelete physically deletes a batch of ids (v11 adminDelete /
// DELETE /admin/cash). Still-pending rows return their frozen points; rows that
// already left status=0 are deleted without touching funds.
func (s *Service) BatchDelete(ctx context.Context, ids []int64) (int64, error) {
	return s.store.BatchDelete(ctx, ids, s.ledger)
}

// viewList maps raw rows to their formatted views.
func viewList(rows []*Cash, forAdmin bool) []*CashView {
	views := make([]*CashView, 0, len(rows))
	for _, r := range rows {
		views = append(views, r.view(forAdmin))
	}
	return views
}
