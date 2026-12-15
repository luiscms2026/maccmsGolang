// Package milestone implements the D18 「连签里程碑领取资格与重复请求」 slice
// of the daily sign-in feature (v11 SignInService::claimMilestone,
// app/common/service/sign/SignInService.php:206–255).
//
// It owns exactly the eligibility + idempotency decisions named in the task and
// nothing else:
//
//   - a milestone must exist and be enabled (sign_milestone.status=1), else
//     sign_milestone_not_found (404);
//   - the user's current consecutive sign-in streak must reach the milestone's
//     days, else sign_milestone_not_eligible (422);
//   - the streak check runs before the "already claimed" check, so a member who
//     claimed and then broke their streak gets not_eligible, not already_claimed
//     (v10 SignMilestone::claimMilestone decision order preserved by v11);
//   - an existing sign_milestone_log row makes the claim idempotent: it returns
//     already_claimed=true with the originally granted points and never grants
//     again (primary key (user_id, milestone_id) is the only guard);
//   - a concurrent duplicate surfaces as the sentinel ErrAlreadyClaimed from the
//     store, which is resolved by re-reading the winner's row.
//
// It is a pure, self-contained slice with no database, cache or network. The
// sign_milestone / sign_milestone_log reads and the atomic
// (insert claim log + record ledger) write are injected through Store, so the
// checkin/info service owner wires this slice to its storage without the slice
// depending on any ORM or schema. The current streak is passed in by the caller
// (computed by the sign package's CurrentSerialDays) — this package does not
// re-model the date arithmetic.
//
// The machine codes match v11 ErrorCode::SignMilestoneNotFound /
// SignMilestoneNotEligible (app/common/enum/ErrorCode.php:344,346), mapped to
// HTTP 404 / 422 by ErrorCode.php:1299–1300. The ledger entry the store must
// write matches v11 PointsLedgerService::record(SIGN_MILESTONE,
// "milestone:{id}", points, biz_id=milestoneId, remark=milestone.name).
package milestone

import (
	"context"
	"errors"
	"strconv"
)

// StatusEnabled and StatusDisabled are the sign_milestone.status values
// (0=禁用, 1=启用). Only StatusEnabled milestones are claimable; a disabled
// milestone is indistinguishable from a missing one (both 404), exactly like
// v11's `WHERE id=? AND status=1` lookup.
const (
	StatusDisabled = 0
	StatusEnabled  = 1
)

// BizTypeSignMilestone is the points ledger biz_type used for milestone grants
// (v11 PointsBizTypeRegistry::SIGN_MILESTONE = 'sign_milestone').
const BizTypeSignMilestone = "sign_milestone"

// Machine codes of the two claim failures, matching v11 ErrorCode.
const (
	// CodeNotFound is sign_milestone_not_found (HTTP 404).
	CodeNotFound = "sign_milestone_not_found"
	// CodeNotEligible is sign_milestone_not_eligible (HTTP 422).
	CodeNotEligible = "sign_milestone_not_eligible"
)

// Milestone is a sign_milestone definition row, reduced to the columns the
// claim decision and the ledger entry need. Days is the required consecutive
// sign-in streak, Points the granted amount.
type Milestone struct {
	ID     int64
	Name   string
	Days   int
	Points int64
	Status int
}

// ClaimRecord is an existing sign_milestone_log row for (user_id, milestone_id),
// reduced to the persisted fields the idempotent response needs.
type ClaimRecord struct {
	Days   int
	Points int64
}

// Store is the persistence boundary the checkin/info owner implements. Reads
// (Milestone, Claimed) happen outside any transaction; RecordClaim is the single
// write path and therefore the single transaction owner — it must atomically
// insert the sign_milestone_log row (primary key user_id+milestone_id) and call
// the points ledger in one unit of work, exactly as v11 does.
type Store interface {
	// Milestone returns the milestone row by id. found is false when the row does
	// not exist; the returned Status still governs eligibility, mirroring v11's
	// `WHERE id=? AND status=1` filter at the service layer.
	Milestone(ctx context.Context, id int64) (m *Milestone, found bool, err error)
	// Claimed returns the user's existing claim row for the milestone, or found
	// false when none exists.
	Claimed(ctx context.Context, userID, milestoneID int64) (r *ClaimRecord, found bool, err error)
	// RecordClaim atomically writes the claim log row and the ledger grant. It
	// returns the post-grant balance. On a (user_id, milestone_id) primary-key
	// conflict it must return ErrAlreadyClaimed without recording any ledger
	// entry (the whole transaction rolls back), mirroring v11's DuplicateException.
	RecordClaim(ctx context.Context, userID int64, m *Milestone) (balanceAfter int64, err error)
}

// ErrAlreadyClaimed is returned by Store.RecordClaim when the insert collides
// with the sign_milestone_log primary key (user_id, milestone_id) — a
// concurrent duplicate claim. It is not a user-facing error: the service
// resolves it by re-reading the winner's row and returning already_claimed=true.
var ErrAlreadyClaimed = errors.New("milestone: claim log primary-key conflict")

// NotFoundError is the 404 failure: the milestone is missing or disabled. It
// carries no milestone detail beyond the id (v11 throws the bare ApiException).
type NotFoundError struct{ MilestoneID int64 }

func (e *NotFoundError) Error() string { return CodeNotFound }

// NotEligibleError is the 422 failure: the current streak has not reached the
// milestone's required days. SerialDays/Required are carried for diagnostics
// and tests; the HTTP adapter only maps the machine code.
type NotEligibleError struct {
	MilestoneID int64
	SerialDays  int
	Required    int
}

func (e *NotEligibleError) Error() string { return CodeNotEligible }

// NotFoundCode returns CodeNotFound if err is a NotFoundError, else "".
func NotFoundCode(err error) string {
	var ne *NotFoundError
	if errors.As(err, &ne) {
		return CodeNotFound
	}
	return ""
}

// NotEligibleCode returns CodeNotEligible if err is a NotEligibleError, else "".
func NotEligibleCode(err error) string {
	var ne *NotEligibleError
	if errors.As(err, &ne) {
		return CodeNotEligible
	}
	return ""
}

// IdempotencyKey is the points-ledger idempotency key for a milestone grant,
// mirroring v11 `'milestone:' . $milestoneId`. The store's RecordClaim must use
// it so a duplicate claim can never double-grant.
func IdempotencyKey(milestoneID int64) string {
	return "milestone:" + strconv.FormatInt(milestoneID, 10)
}

// Result is the claim outcome. BalanceAfter is populated only on a fresh grant
// (AlreadyClaimed false); v11 omits balance_after from the already_claimed
// response, so callers must not serialize it when AlreadyClaimed is true.
type Result struct {
	MilestoneID    int64
	Points         int64
	AlreadyClaimed bool
	BalanceAfter   int64
}

// Service decides milestone claim eligibility and idempotency. serialDays is
// the user's current streak, produced by the caller from the sign package's
// CurrentSerialDays; the caller owns the storage wiring through Store.
type Service struct {
	store Store
}

// NewService builds a milestone claim service over the given store.
func NewService(store Store) *Service {
	return &Service{store: store}
}

// Claim runs the v11 claimMilestone decision flow in order:
//
//  1. milestone must exist and be enabled, else NotFoundError;
//  2. serialDays must reach m.Days, else NotEligibleError (checked before the
//     claimed state, preserving v10's order);
//  3. an existing claim returns already_claimed=true with its stored points and
//     no side effect;
//  4. otherwise RecordClaim atomically grants; a concurrent primary-key conflict
//     is resolved by re-reading the winner's row and returning
//     already_claimed=true with the winner's points.
func (s *Service) Claim(ctx context.Context, userID, milestoneID int64, serialDays int) (Result, error) {
	m, found, err := s.store.Milestone(ctx, milestoneID)
	if err != nil {
		return Result{}, err
	}
	if !found || m.Status != StatusEnabled {
		return Result{}, &NotFoundError{MilestoneID: milestoneID}
	}

	if serialDays < m.Days {
		return Result{}, &NotEligibleError{
			MilestoneID: milestoneID,
			SerialDays:  serialDays,
			Required:    m.Days,
		}
	}

	existing, found, err := s.store.Claimed(ctx, userID, milestoneID)
	if err != nil {
		return Result{}, err
	}
	if found {
		return Result{
			MilestoneID:    milestoneID,
			Points:         existing.Points,
			AlreadyClaimed: true,
		}, nil
	}

	balanceAfter, err := s.store.RecordClaim(ctx, userID, m)
	if errors.Is(err, ErrAlreadyClaimed) {
		raced, _, rerr := s.store.Claimed(ctx, userID, milestoneID)
		if rerr != nil {
			return Result{}, rerr
		}
		points := m.Points
		if raced != nil {
			points = raced.Points
		}
		return Result{
			MilestoneID:    milestoneID,
			Points:         points,
			AlreadyClaimed: true,
		}, nil
	}
	if err != nil {
		return Result{}, err
	}

	return Result{
		MilestoneID:  milestoneID,
		Points:       m.Points,
		BalanceAfter: balanceAfter,
	}, nil
}
