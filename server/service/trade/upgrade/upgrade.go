// Package upgrade implements the D09 「会员组购买积分报价与期限规则」 slice
// for POST /api/trade/groups/upgrade: the points quotation for buying a paid
// membership group (id >= 3) for a duration tier, the duration rules that
// map a tier to days and extend user.vip_end_at, and the transactional
// upgrade() that deducts points and grants the membership. Semantics mirror
// v11 GroupUpgradeService (app/common/service/trade/GroupUpgradeService.php).
//
// The package is split into two halves. The quotation half is pure: given a
// user_group row, the duration tier and the current time, it returns the
// payable points via resolvePrice (free group → 0; an in-window activity price
// overrides the base tier price). The duration half maps day/week/month/year to
// 1/7/30/365 days (durationDays, the single authority for the whole repo) and
// computes the "顺延" (extend, never reset) vip_end_at as
// max(now, current vip_end_at) + days (ExtendVipEndAt).
//
// The transaction half (Service.Upgrade over the Store boundary) runs the
// points deduction through the 18-domain PointsLedgerService (idempotent on
// the client-supplied idempotency_key: a replay deducts nothing and extends
// nothing) followed by applyGrant — extend user.vip_end_at (顺延, never reset)
// and ensure the user_group_map row — with the nullable invite-commission hook
// fired once after a fresh deduction.
//
// Still the integrator's job (待联调): the GORM adapters for GroupLoader (the
// user_group row + activity_* JSON decode) and Store (the single DB
// transaction over user / user_group_map), the real 18-domain ledger wiring,
// the HTTP adapter, the scene=vip coupon consumption (upgrade's coupon_id
// parameter is out of scope here) and the real invite-commission distribution.
// This package expresses the persistence boundaries through the GroupLoader /
// Store / Ledger interfaces and stops at them.
package upgrade

import "errors"

// MinPaidGroupID is the lower bound of purchasable groups (id <= 2 are guest /
// default member, not purchasable; v11 GroupUpgradeService::MIN_PAID_GROUP_ID,
// UserAccessService).
const MinPaidGroupID = 3

// Group status values (user_group.status).
const (
	StatusDisabled = 0
	StatusEnabled  = 1
)

// PointsFree values (user_group.points_free).
const (
	PointsFreeNo  = 0
	PointsFreeYes = 1
)

// Duration tiers (user_group.points_* / activity_* JSON keys). These are the
// only four strings durationDays understands; anything else maps to 0 days.
const (
	DurationDay   = "day"
	DurationWeek  = "week"
	DurationMonth = "month"
	DurationYear  = "year"
)

// DateTimeLayout is the v11 SQL datetime string layout ("2006-01-02 15:04:05"),
// the exact format of user_group.activity_start_at/end_at and user.vip_end_at.
// The activity-window comparison and the vip_end_at extension compare these
// strings lexicographically exactly as v11 does (the fixed-width, zero-padded
// format makes that equivalent to chronological order), so no parsing is
// needed and timezone questions are the adapter's responsibility (it must
// supply now in the same location as the stored strings).
const DateTimeLayout = "2006-01-02 15:04:05"

// CodeGroupUpgradeInvalid is the v11 machine code for a group upgrade that is
// not quotable (unknown duration, non-purchasable group, or a resolved price
// below 1). HTTP 422 (ErrorCode::GroupUpgradeInvalid).
const CodeGroupUpgradeInvalid = "group_upgrade_invalid"

// CodeValidationFailed is the v11 machine code for a missing required field
// (empty idempotency_key). HTTP 422 (ErrorCode::ValidationFailed).
const CodeValidationFailed = "validation_failed"

// CodeNotFound is the v11 machine code for a grant whose user row no longer
// exists (applyGrant's `UPDATE ... WHERE id` affected 0 rows). HTTP 404.
const CodeNotFound = "not_found"

// ErrGroupUpgradeInvalid is returned by the quotation slice when the duration
// is unknown, the group is not purchasable, or the resolved price is below 1.
// It maps to the v11 machine code group_upgrade_invalid (422).
var ErrGroupUpgradeInvalid = errors.New("upgrade: group upgrade invalid")

// ErrIdempotencyKeyRequired is returned by Upgrade when idempotency_key is
// empty (v11 TradeUpgradeGroupValidate `require`). It maps to the v11 machine
// code validation_failed (422).
var ErrIdempotencyKeyRequired = errors.New("upgrade: idempotency_key is required")

// ErrNotFound is returned by the grant step when the user row does not exist
// (v11 applyGrant's `UPDATE ... WHERE id` affected 0 rows → not_found 404).
var ErrNotFound = errors.New("upgrade: user not found")

// ErrNotWired is a programming-error guard: Upgrade was called on a
// quotation-only Service (built with New instead of NewUpgrade), so the
// transaction dependencies (store/ledger) are absent. It has no v11 machine
// code — it never reaches a client.
var ErrNotWired = errors.New("upgrade: transaction dependencies not wired (use NewUpgrade)")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's sentinels. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrGroupUpgradeInvalid):
		return CodeGroupUpgradeInvalid
	case errors.Is(err, ErrIdempotencyKeyRequired):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (422 for the quotation and
// validation failures, 404 for a missing user), or 0 when err is not one of
// this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrGroupUpgradeInvalid),
		errors.Is(err, ErrIdempotencyKeyRequired):
		return 422
	case errors.Is(err, ErrNotFound):
		return 404
	default:
		return 0
	}
}

// durations is the private tier→days map, mirroring GroupUpgradeService::
// DURATIONS. It stays private so durationDays is the single entry point; the
// map lookup returns 0 for any unknown tier, which is the "invalid duration"
// sentinel (the smallest real tier is 1 day).
var durations = map[string]int{
	DurationDay:   1,
	DurationWeek:  7,
	DurationMonth: 30,
	DurationYear:  365,
}

// DurationDays maps a duration tier to its day count, mirroring v11
// GroupUpgradeService::durationDays — the only tier→days mapping in the whole
// repo (InviteMilestoneService reuses it). Unknown tiers return 0; the lookup
// is case-sensitive exactly like the PHP array key.
func DurationDays(duration string) int {
	return durations[duration]
}

// DurationDisplayLabel renders a duration tier for the ledger remark, mirroring
// durationDisplayLabel: day→日卡 week→周卡 month→月卡 year→年卡, anything else
// is returned unchanged.
func DurationDisplayLabel(duration string) string {
	switch duration {
	case DurationDay:
		return "日卡"
	case DurationWeek:
		return "周卡"
	case DurationMonth:
		return "月卡"
	case DurationYear:
		return "年卡"
	default:
		return duration
	}
}

// LedgerRemark builds the points-log remark for a group-upgrade deduction,
// mirroring GroupUpgradeService::ledgerRemark. afterPaidOrder selects the
// "现金订单支付后" prefix used by applyPaidUpgrade instead of the plain
// "会员组升级" prefix used by upgrade.
func LedgerRemark(duration string, afterPaidOrder bool) string {
	prefix := "会员组升级："
	if afterPaidOrder {
		prefix = "会员组升级（现金订单支付后）："
	}
	return prefix + DurationDisplayLabel(duration)
}
