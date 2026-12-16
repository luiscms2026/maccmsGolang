// Package cash implements the D09 trade withdrawal slice: submit a withdrawal
// request (apply) and the audit/cancel state machine (approve/reject/cancel)
// whose three post-submit transitions are mutually exclusive through a
// conditional update `WHERE status=0`. It mirrors v11 CashService
// (app/common/service/trade/CashService.php).
//
// cash.status: 0=待审核 1=已打款 2=已驳回 3=已撤销. apply() freezes the
// requested points and inserts a status=0 row in one transaction.
// approve()/reject()/cancel() each lead with `UPDATE ... WHERE status=0`
// (cancel additionally filters user_id), so at most one of the three can win
// and the losers get cash_not_pending — the same withdrawal can never be
// settled and refunded at the same time. approve then settles the frozen
// points with a negative ledger entry (cash_withdraw); reject/cancel unfreeze
// the points back without a ledger entry (the points were never really spent).
//
// The package never mutates user.points/points_froze directly — every point
// change goes through the injected Ledger (the 18-domain
// PointsLedgerService). Persistence and transaction ownership live behind the
// Store interface: each write (apply's freeze+insert, approve/reject/cancel's
// conditional update + ledger call) is a single atomic Store method, so a
// ledger failure rolls the cash-row change back exactly like v11's
// Db::transaction.
//
// Out of scope here and left to the integrator: the HTTP adapter (shape
// validation, auth, admin/member permission, error-code → HTTP mapping), the
// config.cash reader (cash_status/cash_ratio/cash_min), the real Ledger
// adapter over user/points_log, and the batch approve / admin list / member
// list / show / delete flows.
package cash

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Status is the cash.status state machine value. Only a StatusPending row can
// be approved, rejected or cancelled; the three transitions all gate on
// `WHERE status=0`, which is what makes them mutually exclusive.
type Status int8

const (
	// StatusPending is 0: 待审核 (awaiting audit — the only actionable state).
	StatusPending Status = 0
	// StatusPaid is 1: 已打款 (approved; the frozen points were settled).
	StatusPaid Status = 1
	// StatusRejected is 2: 已驳回 (rejected; the frozen points were returned).
	StatusRejected Status = 2
	// StatusCanceled is 3: 已撤销 (cancelled by the owner; points returned).
	StatusCanceled Status = 3
)

// String returns a stable name for the status, used only in error/test output.
func (s Status) String() string {
	switch s {
	case StatusPending:
		return "pending"
	case StatusPaid:
		return "paid"
	case StatusRejected:
		return "rejected"
	case StatusCanceled:
		return "canceled"
	default:
		return "invalid"
	}
}

// Cash is the minimal view of a cash row needed by the state machine
// (database/migrations/20260910000009_create_points_trade_tables.php).
type Cash struct {
	ID         int64
	UserID     int64
	Status     Status
	Points     int64
	MoneyCents int64 // money as an integer cent count (decimal(12,2) → 分).
	BankName   string
	BankNo     string
	PayeeName  string
	AuditedAt  *time.Time // nil until the row leaves StatusPending.
	AuditedBy  int64      // audit admin id; only surfaced on admin responses.
	CreatedAt  time.Time
}

// CashView is the formatted output for one withdrawal, mirroring v11
// CashService::format. Money is the database decimal(12,2) string (v11
// `(string) $row['money']`, e.g. "30.00"/"42.50"/"42.85"). AuditedBy is nil on member-facing results
// (apply/cancel) and non-nil on admin-facing results (approve/reject), matching
// v11's "audited_by only on the admin side" rule.
type CashView struct {
	ID        int64
	UserID    int64
	Status    Status
	Points    int64
	Money     string
	BankName  string
	BankNo    string
	PayeeName string
	AuditedAt *time.Time
	CreatedAt time.Time
	AuditedBy *int64
}

// view converts a row to its formatted view. forAdmin controls whether the
// audit admin id (audited_by) is exposed.
func (c *Cash) view(forAdmin bool) *CashView {
	v := &CashView{
		ID:        c.ID,
		UserID:    c.UserID,
		Status:    c.Status,
		Points:    c.Points,
		Money:     FormatMoney(c.MoneyCents),
		BankName:  c.BankName,
		BankNo:    c.BankNo,
		PayeeName: c.PayeeName,
		AuditedAt: c.AuditedAt,
		CreatedAt: c.CreatedAt,
	}
	if forAdmin {
		ab := c.AuditedBy
		v.AuditedBy = &ab
	}
	return v
}

// ListFilter is the admin withdrawal list query, mirroring v11
// CashService::adminList $filters: status / user_id / keyword (bank_no
// substring, issue #822). All fields are optional; a zero filter selects every
// row. Shape validation (422 for an out-of-range status or page/per_page) stays
// with the HTTP adapter.
type ListFilter struct {
	// Status filters by cash.status; nil selects every status.
	Status *Status
	// UserID filters by owner; nil selects every member.
	UserID *int64
	// Keyword filters by bank_no substring; empty selects every row.
	Keyword string
}

// BatchResult is the approveMany outcome (v11 `{approved, skipped}`): every id
// is processed once (input duplicates collapse); ids whose row already left
// status=0 — or does not exist — land in Skipped, the rest in Approved.
type BatchResult struct {
	Approved []int64
	Skipped  []int64
}

// ApplyRequest carries everything the atomic apply transaction needs: the
// owner, the points to freeze, the pre-computed money and the payee fields.
type ApplyRequest struct {
	UserID     int64
	Points     int64
	MoneyCents int64
	BankName   string
	BankNo     string
	PayeeName  string
}

// Config is the config.cash scope the apply flow needs, mirroring v11's
// reads of cash_status / cash_ratio / cash_min.
type Config struct {
	// Enabled is cash_status: false rejects every apply with cash_disabled.
	Enabled bool
	// Ratio is cash_ratio: 1 元 = ratio 积分. Must be >= 1.
	Ratio int64
	// MinPoints is cash_min in the native points unit (v11 "积分口径").
	// 0 means no minimum.
	MinPoints int64
}

// ConfigSource reads the cash config. The integrator wires the ConfigService
// scope reader here; tests use ConfigFunc.
type ConfigSource interface {
	Cash(ctx context.Context) (Config, error)
}

// ConfigFunc adapts a function to ConfigSource, for tests and thin adapters.
type ConfigFunc func(ctx context.Context) (Config, error)

// Cash implements ConfigSource.
func (f ConfigFunc) Cash(ctx context.Context) (Config, error) { return f(ctx) }

// BizTypeCashWithdraw is the v11 PointsBizTypeRegistry key the approve
// settlement is recorded under (PointsBizTypeRegistry::CASH_WITHDRAW).
const BizTypeCashWithdraw = "cash_withdraw"

// SettleRemark is the fixed remark v11 approve() passes to settleFrozen.
const SettleRemark = "提现打款"

// SettleArgs builds the 18-domain settleFrozen arguments for an approve,
// mirroring v11 `settleFrozen($uid, CASH_WITHDRAW, 'cash:'.$id, $points,
// (string)$id, '提现打款')`. The idempotency key "cash:<id>" makes the
// settlement idempotent even though the conditional update already guarantees
// approve runs at most once per row.
func SettleArgs(id int64) (bizType, idempotencyKey, bizID, remark string) {
	sid := strconv.FormatInt(id, 10)
	return BizTypeCashWithdraw, "cash:" + sid, sid, SettleRemark
}

// Service-level sentinel errors, mapped from v11 ErrorCode machine names so
// the HTTP adapter can translate them 1:1. Errors returned by the injected
// Ledger (points_insufficient_balance, validation_failed, internal_error from
// the freeze/unfreeze/settleFrozen primitives) are propagated verbatim and are
// the 18-domain's to map, not this package's.
var (
	// ErrCashDisabled corresponds to v11 `cash_disabled` (403): the withdrawal
	// switch is off.
	ErrCashDisabled = errors.New("cash: cash_disabled")
	// ErrCashAmountBelowMin corresponds to v11 `cash_amount_below_min` (422).
	ErrCashAmountBelowMin = errors.New("cash: cash_amount_below_min")
	// ErrCashNotPending corresponds to v11 `cash_not_pending` (422): the row is
	// no longer status=0, so this transition lost the mutual-exclusion race.
	ErrCashNotPending = errors.New("cash: cash_not_pending")
	// ErrNotFound corresponds to v11 `not_found` (404): unknown id, or an id
	// that belongs to another member (cancel/showOwn merged semantics).
	ErrNotFound = errors.New("cash: not_found")
	// ErrInternalError corresponds to v11 `internal_error` (500): a config or
	// data inconsistency that should never happen (e.g. cash_ratio < 1).
	ErrInternalError = errors.New("cash: internal_error")
)

// Code returns the v11 machine code for err (e.g. "cash_not_pending"), or ""
// when err is not one of this package's sentinels. Ledger errors pass through
// with their own code, mapped by the 18-domain package.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrCashDisabled):
		return "cash_disabled"
	case errors.Is(err, ErrCashAmountBelowMin):
		return "cash_amount_below_min"
	case errors.Is(err, ErrCashNotPending):
		return "cash_not_pending"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrInternalError):
		return "internal_error"
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (403/404/422/500), or 0 when
// err is not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrCashDisabled):
		return 403
	case errors.Is(err, ErrNotFound):
		return 404
	case errors.Is(err, ErrCashAmountBelowMin),
		errors.Is(err, ErrCashNotPending):
		return 422
	case errors.Is(err, ErrInternalError):
		return 500
	default:
		return 0
	}
}

// MoneyCents computes the withdrawal amount in cents from the points and the
// cash_ratio, mirroring v11 `intdiv($points * 100, $ratio) / 100` — the exact
// integer floor, never round(). Callers guarantee ratio >= 1 (Apply returns
// ErrInternalError otherwise); the floor direction means the platform never
// overpays the member for a ratio that does not divide the points evenly.
func MoneyCents(points, ratio int64) int64 {
	return points * 100 / ratio
}

// FormatMoney renders an integer cent count as the fixed two-decimal string v11
// returns for `cash.money` (decimal(12,2), read back from the row and cast to
// string): 3000 → "30.00", 4285 → "42.85", 4250 → "42.50", 4205 → "42.05",
// 5 → "0.05". v11's API money field is a decimal string, so trailing zeros
// are significant.
func FormatMoney(cents int64) string {
	yuan := cents / 100
	frac := cents % 100
	return fmt.Sprintf("%d.%02d", yuan, frac)
}
