package ledgeradmin

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// allChunk mirrors v11 BatchDeleteTarget::ALL_CHUNK (5000): the delete-all path
// removes rows in bounded batches so one statement never locks the whole
// table. The GORM adapter implements the chunking; the value is declared here
// so both the doc and the adapter share one source of truth.
const allChunk = 5000

// v10PlogBizIDPrefix is v11 PointsBizTypeRegistry::V10_PLOG_BIZ_ID_PREFIX:
// migrated v10 commission rows keep their `biz_id` with this prefix and their
// original plog_type in the `type` column (4/5/6 = level 1/2/3).
const v10PlogBizIDPrefix = "v10:plog:"

// remarkLevelPrefix returns the v11 InviteCommissionService::remarkLevelPrefix
// text ("N级分销佣金：", full-width colon) that marks a native v11 commission
// row's level in points_log.remarks.
func remarkLevelPrefix(level int) string {
	return strconv.Itoa(level) + "级分销佣金："
}

// commissionLevelOf derives one points_log row's commission level (1/2/3), or
// nil when the row is not an invite_commission row (or its level is
// unrecognizable). It mirrors v11 InviteCommissionService::commissionLevelOf:
// migrated v10 rows (biz_id prefixed v10:plog:) read level from `type - 3`;
// native v11 rows read level from the remarks prefix.
func commissionLevelOf(bizType, bizID, remark string, typeCol int) *int {
	if bizType != ledger.BizInviteCommission {
		return nil
	}
	if strings.HasPrefix(bizID, v10PlogBizIDPrefix) {
		level := typeCol - 3
		if level >= 1 && level <= 3 {
			return &level
		}
		return nil
	}
	for level := 1; level <= 3; level++ {
		if strings.HasPrefix(remark, remarkLevelPrefix(level)) {
			return &level
		}
	}
	return nil
}

// Service implements the D18 ledger admin slice (global list + batch delete)
// on top of a Store and an Authorizer. It owns the permission boundary, the
// cross-field validation, and the commission-level derivation; the store owns
// persistence (SQL filtering, ordering, pagination, deletion).
type Service struct {
	store Store
	auth  Authorizer
}

// New returns a Service backed by store. A nil authorizer fails closed (every
// call returns ErrForbidden); production wires the real Casbin Authorizer.
func New(store Store, auth Authorizer) *Service {
	return &Service{store: store, auth: auth}
}

// assertPermission consults the Authorizer and returns ErrForbidden on any
// denial, including a nil or erroring authorizer (fail closed, never open).
func (s *Service) assertPermission(ctx context.Context, perm Permission) error {
	if s.auth == nil {
		return ErrForbidden
	}
	if err := s.auth.Assert(ctx, perm); err != nil {
		return ErrForbidden
	}
	return nil
}

// AdminLedger returns the global points_log list filtered by the optional
// user_id / biz_type / commission_level / start_date / end_date keys, ordered
// id desc and paginated, mirroring v11 adminLedger. It is strictly read-only
// and checks points.read before any store access. An invalid filter (page < 1,
// per_page outside 1..100, an unpaired / unparseable / inverted date range, a
// commission_level outside 1..3) returns ErrValidationFailed (422).
func (s *Service) AdminLedger(ctx context.Context, f Filter) (*AdminLedgerPage, error) {
	if err := s.assertPermission(ctx, PermPointsRead); err != nil {
		return nil, err
	}
	if err := validateFilter(f); err != nil {
		return nil, err
	}

	items, total, err := s.store.ListLedger(ctx, f)
	if err != nil {
		return nil, err
	}
	return &AdminLedgerPage{Items: items, Total: total, Page: f.Page, PerPage: f.PerPage}, nil
}

// AdminDeleteLedger physically deletes points_log rows, mirroring v11
// adminDeleteLedger + BatchDeleteTarget::delete: when target.All is true it
// deletes every row (ids ignored); otherwise it deletes the given ids
// (de-duplicated and filtered to positive values by DecodeDeleteTarget),
// skipping missing ids and returning the actual number of deleted rows. It
// checks points.delete before any store access, deletes ledger rows ONLY and
// never touches user.points / points_froze.
func (s *Service) AdminDeleteLedger(ctx context.Context, target DeleteTarget) (int64, error) {
	if err := s.assertPermission(ctx, PermPointsDelete); err != nil {
		return 0, err
	}
	if target.All {
		return s.store.DeleteLedger(ctx, nil)
	}
	if len(target.IDs) == 0 {
		return 0, nil
	}
	return s.store.DeleteLedger(ctx, target.IDs)
}

// validateFilter enforces the cross-field rules that have real meaning beyond
// request shape (v11 PointsLedgerService::assertDateRange plus the pagination
// bounds): page >= 1, 1 <= per_page <= 100, user_id > 0, commission_level in
// 1..3, biz_type within 50 bytes, and start_date/end_date both present or both
// absent, parse as Y-m-d dates, and end must not precede start. The HTTP
// adapter owns the remaining shape rules (unknown keys, field length), which
// DecodeAdminLedgerQuery enforces. The query_range_max_days span cap stays out
// of scope (it reads the points config scope, mirroring the ledger slice).
func validateFilter(f Filter) error {
	if f.Page < 1 {
		return ErrValidationFailed
	}
	if f.PerPage < 1 || f.PerPage > maxPerPage {
		return ErrValidationFailed
	}
	if f.UserID != nil && *f.UserID < 1 {
		return ErrValidationFailed
	}
	if f.CommissionLevel != nil && (*f.CommissionLevel < 1 || *f.CommissionLevel > 3) {
		return ErrValidationFailed
	}
	if len(f.BizType) > maxBizTypeLen {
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
