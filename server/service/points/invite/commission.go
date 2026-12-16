package invite

import (
	"context"
	"errors"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
)

// PidChain is the buyer's three-level upstream invite chain (user.pid /
// pid_2 / pid_3, 0 when the position is empty). It is written once at
// registration by member/invite's BuildPidChain; the commission slice only
// reads it.
type PidChain struct {
	PID  int64
	PID2 int64
	PID3 int64
}

// CommissionRow is the subset of the original points_log row the reversal
// needs (v11 reverse()'s SELECT user_id/points/biz_id WHERE
// biz_type = invite_commission). Points is the original positive commission
// amount.
type CommissionRow struct {
	UserID int64
	Points int64
	BizID  string
}

// CommissionStore is the persistence boundary for the commission/reversal
// slice. A GORM adapter implements it in production; MemoryCommissionStore
// backs tests and local development.
type CommissionStore interface {
	// BuyerChain returns the buyer's pid chain, or found=false when the buyer
	// row does not exist (v11 distributeIfEnabled's
	// `->field(['pid','pid_2','pid_3'])->find()` returning null → return).
	BuyerChain(ctx context.Context, buyerID int64) (PidChain, bool, error)

	// FindCommission returns the invite_commission points_log row with the
	// given id, or found=false when it does not exist or is not an
	// invite_commission row (v11 reverse()'s `WHERE id AND biz_type`). found
	// is false for a row of any other biz_type, so a reversal can never target
	// a non-commission (or a reversal) row.
	FindCommission(ctx context.Context, ledgerID int64) (CommissionRow, bool, error)
}

// InviteCommissionService implements the D18 three-level consumption
// commission (v11 InviteCommissionService::distributeIfEnabled / reverse).
//
// DistributeIfEnabled is the implementation of trade/upgrade's CommissionHook:
// the upgrade transaction fires it once per fresh (non-replay) deduction and
// swallows its error, so a commission failure never affects the upgrade (v10
// reward() default strict=false semantics). The content-unlock strict path is
// not part of this slice; the integrator wires the same service there and lets
// its error propagate for the strict semantics.
type InviteCommissionService struct {
	store  CommissionStore
	ledger Ledger
	config ConfigProvider
}

// compile-time assertion: InviteCommissionService is the implementation of
// trade/upgrade's CommissionHook (DistributeIfEnabled signature must match
// exactly so the integrator can wire it directly).
var _ upgrade.CommissionHook = (*InviteCommissionService)(nil)

// NewCommissionService returns an InviteCommissionService. A nil config yields
// the zero Config (commission disabled). A nil ledger/store is a programming
// error and will panic on use — the integrator must wire both.
func NewCommissionService(store CommissionStore, ledger Ledger, config ConfigProvider) *InviteCommissionService {
	if config == nil {
		config = defaultConfig
	}
	return &InviteCommissionService{store: store, ledger: ledger, config: config}
}

// DistributeIfEnabled distributes the three-level consumption commission for a
// freshly charged purchase (v11 distributeIfEnabled). It is a no-op when
// feePoints <= 0 or invite.reward_status is off. For each of the three levels
// (pid / pid_2 / pid_3) in order it computes
// floor(feePoints * ratio / 100); a non-positive ratio, an empty ancestor
// position or a computed 0 points skips that level. Each ancestor is credited
// via ledger.Record with biz_type invite_commission, idempotency key
// `src:<sourceLedgerID>` and biz_id = the buyer's id.
//
// "Ancestor does not exist" (the ledger's not_found on a credit to a missing
// account — a dangling pid reference) is not a failure: the level is skipped
// and the next one is still processed, matching v10's "上级不存在不算失败"
// rule. Any other error is returned verbatim (the upgrade caller swallows it;
// a strict caller would let it propagate).
func (s *InviteCommissionService) DistributeIfEnabled(ctx context.Context, userID int64, ledgerID int64, feePoints int64) error {
	if feePoints <= 0 {
		return nil
	}

	cfg := s.config()
	if !cfg.RewardStatus {
		return nil
	}

	chain, found, err := s.store.BuyerChain(ctx, userID)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	levels := [3]struct {
		ratio int
		pid   int64
		level int
	}{
		{cfg.RewardRatio, chain.PID, 1},
		{cfg.RewardRatio2, chain.PID2, 2},
		{cfg.RewardRatio3, chain.PID3, 3},
	}

	key := "src:" + strconv.FormatInt(ledgerID, 10)
	bizID := strconv.FormatInt(userID, 10)
	for _, lv := range levels {
		if lv.ratio <= 0 || lv.pid <= 0 {
			continue
		}
		points := feePoints * int64(lv.ratio) / 100
		if points <= 0 {
			continue
		}

		if _, err := s.ledger.Record(ctx, lv.pid, ledger.BizInviteCommission,
			key, points, bizID, commissionRemark(lv.level, userID, feePoints)); err != nil {
			if errors.Is(err, ledger.ErrNotFound) {
				// Dangling ancestor account (data repair left a stale pid):
				// not a transaction failure — skip this level, keep going.
				continue
			}
			return err
		}
	}
	return nil
}

// Reverse reverses one commission ledger row (v11 InviteCommissionService::
// reverse): it reads the original invite_commission row by ledger id and
// records an equal-but-negative invite_commission_reversal row for the same
// user, with biz_id carried over from the original. The original row must be
// an invite_commission row (a missing id or a different biz_type is not_found).
//
// The reversal is always a deduction — the original commission points are a
// credit, so -Points is negative and never produces a positive (credit) row.
// If the ancestor already spent the commission, ledger.Record returns
// points_insufficient_balance verbatim (no silent skip, no negative balance),
// matching v11.
func (s *InviteCommissionService) Reverse(ctx context.Context, originalLedgerID int64) error {
	original, found, err := s.store.FindCommission(ctx, originalLedgerID)
	if err != nil {
		return err
	}
	if !found {
		return ledger.ErrNotFound
	}

	_, err = s.ledger.Record(ctx, original.UserID, ledger.BizInviteCommissionReversal,
		"reverse:"+strconv.FormatInt(originalLedgerID, 10), -original.Points,
		original.BizID, "佣金冲正")
	return err
}

// commissionRemark builds the commission ledger remark (v11
// remarkLevelPrefix(level) . '来自会员#' . buyerId . '消费' . feePoints .
// '积分').
func commissionRemark(level int, buyerID, feePoints int64) string {
	return strconv.Itoa(level) + "级分销佣金：来自会员#" +
		strconv.FormatInt(buyerID, 10) + "消费" + strconv.FormatInt(feePoints, 10) + "积分"
}
