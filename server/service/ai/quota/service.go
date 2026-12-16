package quota

import (
	"context"
	"time"
)

// Service implements MemberQuotaService over a Store, a ConfigProvider and a
// GroupResolver. It is pure orchestration: it resolves the enabled flag, the
// daily limit (max across effective groups) and the day boundary, then drives
// the store's atomic conditional updates. The store is the single persistence
// boundary; the config and group membership are injected so the package imports
// neither a config store nor a user-access service.
type Service struct {
	store  Store
	config ConfigProvider
	groups GroupResolver
	clock  Clock
	loc    *time.Location
}

// New returns a Service backed by store. A nil config yields the zero Config
// (quota disabled, never charged); a nil resolver yields no groups (limit falls
// back to the default); a nil clock defaults to SystemClock. The day boundary
// and resets_at are computed in the site timezone (Asia/Shanghai).
func New(store Store, config ConfigProvider, groups GroupResolver, clock Clock) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if groups == nil {
		groups = func(int64) []int64 { return nil }
	}
	if clock == nil {
		clock = SystemClock{}
	}
	return &Service{store: store, config: config, groups: groups, clock: clock, loc: siteLocation}
}

var _ MemberQuotaService = (*Service)(nil)

// Enabled reports whether member quota accounting is on (config.ai
// member_quota_enabled). While off, every other method behaves as v10:
// AssertCanSpend passes, Charge writes nothing and returns 0.
func (s *Service) Enabled(context.Context) bool {
	return s.config().MemberQuotaEnabled
}

// AssertCanSpend is the read-only pre-flight before an AI call: it fails with
// ErrQuotaExceeded (429) when the day's remaining balance is below amount. The
// real deduction still happens in Charge — between the pre-flight and the
// charge, concurrent requests may consume the balance, and Charge's conditional
// update is the authoritative guard (v11 comment verbatim).
//
// A guest (userID <= 0) or a disabled quota always passes. amount below 1 is
// treated as 1 (v11 max(1, amount)).
func (s *Service) AssertCanSpend(ctx context.Context, userID int64, amount int) error {
	if userID <= 0 || !s.Enabled(ctx) {
		return nil
	}
	n := int64(amount)
	if n < 1 {
		n = 1
	}
	used, err := s.store.UsedOn(ctx, userID, s.today())
	if err != nil {
		return err
	}
	if used+n > int64(s.dailyLimit(userID)) {
		return ErrQuotaExceeded
	}
	return nil
}

// Charge deducts amount from the member's daily balance and writes one ledger
// row, returning the new ledger id. A guest (userID <= 0) or a disabled quota
// returns (0, nil) and writes nothing. Insufficient balance returns
// ErrQuotaExceeded (429) and writes no ledger (the transaction rolls back).
//
// The deduction is a single conditional UPDATE — `SET used = used + n WHERE
// user_id = ? AND day = ? AND used + n <= limit` — inside the same transaction
// as the ledger insert; exactly one matched row is the concurrency mutex (see
// package comment). The day row is ensured BEFORE the transaction (v11 does
// this outside the transaction because concurrent INSERT IGNORE of the same
// fresh primary key inside a transaction deadlocks under InnoDB).
//
// purpose/refType/refID are truncated to their column caps (32/32/64 runes);
// nil refType/refID stay SQL NULL.
func (s *Service) Charge(ctx context.Context, userID int64, purpose string, amount int, refType, refID *string) (int64, error) {
	if userID <= 0 || !s.Enabled(ctx) {
		return 0, nil
	}
	n := int64(amount)
	if n < 1 {
		n = 1
	}
	limit := int64(s.dailyLimit(userID))
	day := s.today()
	now := s.nowString()

	if err := s.store.EnsureUsageRow(ctx, userID, day, now); err != nil {
		return 0, err
	}

	var ledgerID int64
	err := s.store.Transact(ctx, func(tx Tx) error {
		ok, err := tx.ChargeUsage(userID, day, n, limit, now)
		if err != nil {
			return err
		}
		if !ok {
			return ErrQuotaExceeded
		}
		id, err := tx.InsertLedger(LedgerInput{
			UserID:    userID,
			Day:       day,
			Purpose:   truncateRunes(purpose, PurposeTruncateLen),
			Amount:    n,
			RefType:   truncatePtr(refType, RefTypeTruncateLen),
			RefID:     truncatePtr(refID, RefIDTruncateLen),
			CreatedAt: now,
		})
		if err != nil {
			return err
		}
		ledgerID = id
		return nil
	})
	if err != nil {
		return 0, err
	}
	return ledgerID, nil
}

// Refund adds a failed task's deduction back to the day it was charged and
// marks the ledger refunded. It returns whether this call actually performed
// the refund: a missing ledger, an already-refunded ledger (status != 1) or a
// non-positive id all return false and mutate nothing. The guarded ledger
// transition (`WHERE id = ? AND status = 1`) means a replayed refund of the
// same ledger matches zero rows and the balance is added back at most once.
func (s *Service) Refund(ctx context.Context, ledgerID int64) (bool, error) {
	if ledgerID <= 0 {
		return false, nil
	}
	now := s.nowString()

	var refunded bool
	err := s.store.Transact(ctx, func(tx Tx) error {
		row, found, err := tx.FindLedger(ledgerID)
		if err != nil {
			return err
		}
		if !found {
			return nil
		}
		ok, err := tx.MarkRefunded(ledgerID, now)
		if err != nil {
			return err
		}
		if !ok {
			return nil // already refunded: no change
		}
		if err := tx.RefundUsage(row.UserID, row.Day, row.Amount, now); err != nil {
			return err
		}
		refunded = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return refunded, nil
}

// Summary renders the GET /api/users/me/quota payload. For a guest it reports
// logged_in=false, login_required=enabled (a quota is only meaningful to
// members) and ai_login_required from config.ai_search.require_login; for a
// member with the quota disabled it reports enabled=false with nil totals; for
// a member with the quota enabled it reports total (the daily limit), used_today
// and left = max(0, total - used).
func (s *Service) Summary(ctx context.Context, userID int64) (QuotaView, error) {
	cfg := s.config()
	enabled := cfg.MemberQuotaEnabled
	resetsAt := s.resetsAt()

	if userID <= 0 {
		return QuotaView{
			Enabled:         enabled,
			LoggedIn:        false,
			LoginRequired:   enabled,
			AiLoginRequired: cfg.RequireLogin,
			ResetsAt:        resetsAt,
		}, nil
	}
	if !enabled {
		return QuotaView{
			Enabled:  false,
			LoggedIn: true,
			ResetsAt: resetsAt,
		}, nil
	}

	total := s.dailyLimit(userID)
	used, err := s.store.UsedOn(ctx, userID, s.today())
	if err != nil {
		return QuotaView{}, err
	}
	left := total - int(used)
	if left < 0 {
		left = 0
	}
	usedToday := int(used)
	return QuotaView{
		Enabled:   true,
		LoggedIn:  true,
		Total:     &total,
		Left:      &left,
		UsedToday: &usedToday,
		ResetsAt:  resetsAt,
	}, nil
}

// dailyLimit returns the member's daily limit: the maximum across their
// effective groups of (override ?? default), where default and overrides are
// clamped to >= 0. A member with no effective groups yields 0.
func (s *Service) dailyLimit(userID int64) int {
	cfg := s.config()
	limit := 0
	for _, gid := range s.groups(userID) {
		v := cfg.MemberQuotaDaily
		if ov, ok := cfg.MemberQuotaGroups[gid]; ok {
			v = ov
		}
		if v < 0 {
			v = 0
		}
		if v > limit {
			limit = v
		}
	}
	return limit
}

// today returns the site-timezone natural day as an integer Ymd (v11
// date('Ymd', clock->now())).
func (s *Service) today() int64 {
	now := s.clock.Now().In(s.loc)
	return int64(now.Year()*10000 + int(now.Month())*100 + now.Day())
}

// nowString returns the v11 `date('Y-m-d H:i:s')` wall-clock string used for
// the ledger created_at / refunded_at and usage updated_at columns.
func (s *Service) nowString() string {
	return s.clock.Now().In(s.loc).Format("2006-01-02 15:04:05")
}

// resetsAt returns the next site-timezone midnight as an RFC 3339 timestamp
// (v11 date(DATE_ATOM, strtotime('tomorrow', clock->now()))).
func (s *Service) resetsAt() string {
	now := s.clock.Now().In(s.loc)
	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, s.loc)
	return tomorrow.Format(time.RFC3339)
}
