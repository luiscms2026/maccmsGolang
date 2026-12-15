// Package ledger implements the D18 「积分扣减冻结守恒与重放规则」 slice of
// PointsLedgerService (v11 app/common/service/points/PointsLedgerService.php):
// the single entry point for any points mutation. It owns the signed
// Record/RecordNote writes, the freeze/unfreeze/settleFrozen conservation
// between user.points and user.points_froze, the idempotency-key replay rules,
// balance reads and the admin manual-adjust wrapper.
//
// Every points change goes through this package — the v11 hard constraint
// "任何积分增减都必须经 PointsLedgerService，禁止别处裸改 user.points".
// Deductions use a conditional update
//
//	UPDATE user SET points = points - ? WHERE id = ? AND points >= ?
//
// — never read-then-write — so a race cannot push points negative. Idempotency
// is keyed on `{bizType}:{uid}:{callerKey}`; a replay returns the
// already-committed row unchanged with IdempotentReplay=true and ignores the
// repeated delta. Freeze/unfreeze move value between the two columns without
// writing a ledger row (no economic event happened — the reconciliation
// identity is temporarily broken for the frozen window); only settleFrozen
// writes the negative ledger row once the points are truly spent.
//
// The slice is pure logic plus a Store persistence boundary. Service owns
// validation (biz_type whitelist, non-zero delta, positive amount), key
// building and result formatting; Store owns each atomic database transaction.
// A GORM adapter implements Store in the integration layer; MemoryStore backs
// tests and local dev. No MySQL/Valkey/network is touched here.
package ledger

import (
	"errors"
	"strconv"
)

// Business-type registry constants, mirroring v11 PointsBizTypeRegistry. Any
// biz_type not listed here is rejected with ErrBizTypeInvalid before any write
// (v11 阶段 10/16 驱动注册表裁定：未登记一律拒绝，不做动态拼接)。
const (
	// BizAdminAdjust is the backend manual adjustment (biz_id = operator admin id).
	BizAdminAdjust = "admin_adjust"
	// BizSignIn is the daily sign-in reward.
	BizSignIn = "sign_in"
	// BizSignMilestone is a sign-in streak milestone claim.
	BizSignMilestone = "sign_milestone"
	// BizTaskReward is a task reward claim.
	BizTaskReward = "task_reward"
	// BizRecharge is a recharge order settlement (biz_id = order code).
	BizRecharge = "recharge"
	// BizCardRedeem is a recharge card redemption (biz_id = card no).
	BizCardRedeem = "card_redeem"
	// BizContentUnlock is a single-content unlock deduction.
	BizContentUnlock = "content_unlock"
	// BizGroupUpgrade is a member-group upgrade deduction (biz_id = target group id).
	BizGroupUpgrade = "group_upgrade"
	// BizSeckillPurchase is a seckill purchase deduction.
	BizSeckillPurchase = "seckill_purchase"
	// BizSeckillReward is a seckill benefit note (0-point note row).
	BizSeckillReward = "seckill_reward"
	// BizMallRedeem is a points-mall redemption deduction.
	BizMallRedeem = "mall_redeem"
	// BizCashWithdraw is a withdrawal settle (settleFrozen, negative ledger row).
	BizCashWithdraw = "cash_withdraw"
	// BizMptRuleUnlock is an mpt rule-dimension unlock deduction.
	BizMptRuleUnlock = "mpt_rule_unlock"
	// BizUserRegister is the registration welcome points.
	BizUserRegister = "user_register"
	// BizInviteRegister is the inviter reward for an invited registration.
	BizInviteRegister = "invite_register"
	// BizInviteMilestone is the invite-count milestone points.
	BizInviteMilestone = "invite_milestone"
	// BizInviteVisit is the inviter daily-visit reward.
	BizInviteVisit = "invite_visit"
	// BizInviteCommission is the three-level consumption commission.
	BizInviteCommission = "invite_commission"
	// BizInviteCommissionReversal is the commission reversal skeleton (no callers yet).
	BizInviteCommissionReversal = "invite_commission_reversal"
)

// knownBizTypes is the whitelist in registry order (v11 PointsBizTypeRegistry::KNOWN).
var knownBizTypes = []string{
	BizAdminAdjust,
	BizSignIn,
	BizSignMilestone,
	BizTaskReward,
	BizRecharge,
	BizCardRedeem,
	BizContentUnlock,
	BizGroupUpgrade,
	BizSeckillPurchase,
	BizSeckillReward,
	BizMallRedeem,
	BizCashWithdraw,
	BizMptRuleUnlock,
	BizUserRegister,
	BizInviteRegister,
	BizInviteMilestone,
	BizInviteVisit,
	BizInviteCommission,
	BizInviteCommissionReversal,
}

// IsKnown reports whether bizType is a registered points business type.
func IsKnown(bizType string) bool {
	for _, k := range knownBizTypes {
		if k == bizType {
			return true
		}
	}
	return false
}

// Known returns a defensive copy of the registered business types.
func Known() []string {
	out := make([]string, len(knownBizTypes))
	copy(out, knownBizTypes)
	return out
}

// BuildIdempotencyKey composes the stored idempotency key
// `{bizType}:{uid}:{callerKey}` (v11 PointsLedgerService::buildIdempotencyKey).
// The caller supplies only its own scope-unique key (e.g. "sign:2026-12-17");
// this package prefixes the biz type and uid so distinct business events never
// collide even with a sloppy caller key.
func BuildIdempotencyKey(bizType string, uid int64, idempotencyKey string) string {
	return bizType + ":" + strconv.FormatInt(uid, 10) + ":" + idempotencyKey
}

// Entry is a persisted points_log row as returned by the service, mirroring the
// v11 format() shape {id, user_id, delta, balance_after, biz_type, biz_id,
// remark, created_at, idempotent_replay}. Delta is signed (negative is a
// deduction). The type column and peer_uid are internal columns and are not
// exposed here.
type Entry struct {
	ID               int64
	UserID           int64
	Delta            int64 // signed: negative is a deduction
	BalanceAfter     int64 // user.points snapshot after the change
	BizType          string
	BizID            string
	Remark           string
	CreatedAt        string // Y-m-d H:i:s (PHP date('Y-m-d H:i:s'))
	IdempotentReplay bool
}

// Error is a structured ledger failure. Code is the v11 ErrorCode machine
// string so the HTTP adapter maps it 1:1 (e.g. points_insufficient_balance
// 422). Sentinel values are returned directly (never minted ad hoc), so
// errors.Is works with the exported sentinels below.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a ledger Error
// (possibly wrapped). It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures, each carrying the v11 ErrorCode machine string
// (app/common/enum/ErrorCode.php).
var (
	// ErrBizTypeInvalid mirrors `points_biz_type_invalid` (422): the biz_type is
	// not in the registry; nothing is written.
	ErrBizTypeInvalid = &Error{Code: "points_biz_type_invalid"}
	// ErrValidation mirrors `validation_failed` (422): zero delta, or a
	// non-positive freeze/settle amount, or an admin adjust outside the bound.
	ErrValidation = &Error{Code: "validation_failed"}
	// ErrNotFound mirrors `not_found` (404): the user account does not exist.
	ErrNotFound = &Error{Code: "not_found"}
	// ErrInsufficientBalance mirrors `points_insufficient_balance` (422): a
	// deduction conditional update matched 0 rows while the account exists.
	ErrInsufficientBalance = &Error{Code: "points_insufficient_balance"}
	// ErrInternal mirrors `internal_error` (500): unfreeze/settleFrozen hit a
	// frozen balance smaller than the amount — a data inconsistency the caller's
	// own status guard should have prevented.
	ErrInternal = &Error{Code: "internal_error"}
	// ErrTooManyRequests mirrors `too_many_requests` (429): the admin-adjust
	// rate limiter blocked the operator.
	ErrTooManyRequests = &Error{Code: "too_many_requests"}
)
