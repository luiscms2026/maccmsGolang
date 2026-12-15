// This file holds the D18 「每日签到落库与状态」 slice of the daily sign-in
// feature: SignService::checkin and SignService::info
// (v11 app/common/service/sign/SignInService.php:56-134). It is the owner the
// serial.go docblock refers to — it wires the pure serial-day arithmetic
// (NextSerialDays / CurrentSerialDays) to sign_log persistence without
// re-modeling any date arithmetic.
//
// Scope is exactly 落库与状态 (persistence + status), nothing else:
//
//   - Checkin inserts one sign_log row for today with
//     serial_days = NextSerialDays(today) (yesterday.serial_days + 1 when
//     yesterday exists, else 1 — 断签归 1). It does not read-then-write: the
//     insert itself is the duplicate guard, and a (user_id, sign_date) primary
//     key conflict surfaces as sign_already_signed (HTTP 422) — v11
//     SignInService::checkin's DuplicateException branch.
//   - Info returns today's signed state, the current streak
//     (CurrentSerialDays(today): today's row if signed today, else yesterday's,
//     else 0), the current month's signed dates ascending, and the milestone
//     claim statuses (achieved / claimed / claimable) computed from that
//     streak.
//
// The sign-in points reward (ledger sign_in record + daily_sign task progress)
// is a separate slice and deliberately out of scope here: this package only
// persists the sign_log row and reads the status shape info() exposes. The
// points / created_at columns of sign_log therefore do not appear in this
// slice; the reward slice owns them.
//
// Persistence is expressed through the Store interface below; a GORM adapter
// plugs the v11 sign_log / sign_milestone / sign_milestone_log tables without
// this package depending on any ORM or schema. Tests run against the in-memory
// MemoryStore (store.go) with synthetic values only.
package sign

import (
	"context"
	"errors"
	"time"
)

// CodeAlreadySigned is the v11 machine code sign_already_signed
// (app/common/enum/ErrorCode.php:342), mapped to HTTP 422 by ErrorCode.php:1298.
const CodeAlreadySigned = "sign_already_signed"

// Error is a structured sign-in failure. Code is the v11 ErrorCode machine
// string so the HTTP adapter maps it 1:1. The only error this slice produces
// is ErrAlreadySigned; any other error returned by a method comes from the
// Store and is propagated untouched.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a sign Error
// (possibly wrapped). It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// ErrAlreadySigned is returned by Store.Checkin when the insert collides with
// the sign_log primary key (user_id, sign_date) — the user already signed
// today. The service propagates it unchanged; the HTTP adapter maps it to 422.
var ErrAlreadySigned = &Error{Code: CodeAlreadySigned}

// Milestone is a minimal view of an enabled sign_milestone row (status=1) that
// info() needs for the claim-status list: the required streak, the granted
// points and the display name. The Store returns them in display order
// (v11 sort asc, then days asc).
type Milestone struct {
	ID     int64
	Name   string
	Days   int
	Points int64
}

// MilestoneStatus is the per-milestone claim status info() exposes, mirroring
// v11 SignInService::milestoneStatuses: achieved (streak reached), claimed
// (a sign_milestone_log row exists) and claimable (achieved && !claimed).
type MilestoneStatus struct {
	ID        int64
	Name      string
	Days      int
	Points    int64
	Achieved  bool
	Claimed   bool
	Claimable bool
}

// CheckinResult is the successful checkin outcome, mirroring the persistence
// side of v11 checkin's return {signed_today, serial_days}. The points /
// balance_after fields are the reward slice's and are not present here.
type CheckinResult struct {
	SignedToday bool
	SignDate    string
	SerialDays  int
}

// InfoResult is the sign-in status shape info() returns, mirroring v11 info()
// minus the config-only checkin_points field (which is out of this slice).
type InfoResult struct {
	SignedToday bool
	SerialDays  int
	// SignedDates are the current month's signed dates ascending (Y-m-d),
	// mirroring v11 info()'s whereBetween(Y-m-01, Y-m-t) query.
	SignedDates []string
	// Milestones are the enabled milestones in display order with their claim
	// statuses computed from SerialDays.
	Milestones []MilestoneStatus
}

// Store is the persistence boundary for the checkin/info slice. Each method is
// a single read or write against sign_log / sign_milestone /
// sign_milestone_log; the service owns the decision flow and only the Checkin
// write is a transaction owner (it is a single INSERT — the primary key is the
// whole unit of work).
type Store interface {
	// Checkin inserts one sign_log row for (userID, signDate) with serialDays.
	// It must not read-then-write: on a (user_id, sign_date) primary-key
	// conflict it returns ErrAlreadySigned (v11 DuplicateException →
	// sign_already_signed), with no other side effect.
	Checkin(ctx context.Context, userID int64, signDate string, serialDays int) error

	// SerialDays returns the stored serial_days of the user's sign_log row on
	// signDate and whether the row exists. It backs the NextSerialDays /
	// CurrentSerialDays lookups (the RowLookup wiring this slice performs).
	SerialDays(ctx context.Context, userID int64, signDate string) (serialDays int, ok bool, err error)

	// SignedDates returns the signed sign_date values for userID in [from, to]
	// ascending (v11 info()'s current-month query). It returns an empty slice
	// (not nil) when nothing is signed in the window.
	SignedDates(ctx context.Context, userID int64, from, to string) ([]string, error)

	// Milestones returns the enabled milestones (status=1) in display order
	// (v11 sort asc, then days asc). It returns an empty slice (not nil) when
	// none exist.
	Milestones(ctx context.Context) ([]Milestone, error)

	// ClaimedMilestoneIDs returns the milestone ids the user has already claimed
	// (the sign_milestone_log rows). It returns an empty slice (not nil) when
	// none exist.
	ClaimedMilestoneIDs(ctx context.Context, userID int64) ([]int64, error)
}

// Service implements the sign-in checkin/info slice. It owns the decision flow
// and reuses the serial.go arithmetic; Store owns persistence. The clock is
// injectable (the now field, set in tests) and defaults to time.Now, matching
// v11's date('Y-m-d') in the server's local time.
type Service struct {
	store Store
	now   func() time.Time
}

// NewService builds a checkin/info service over store with the default clock.
func NewService(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// Checkin performs POST /api/sign/checkin: compute serial_days via
// NextSerialDays(today) and insert the sign_log row. A same-day repeat returns
// ErrAlreadySigned (sign_already_signed, 422) and writes nothing. Any Store
// read/write failure is propagated unchanged.
func (s *Service) Checkin(ctx context.Context, userID int64) (*CheckinResult, error) {
	today := s.now().Format(dateLayout)

	lookup, readErr := s.serialLookup(ctx, userID)
	serialDays, err := NextSerialDays(today, lookup)
	if err != nil {
		return nil, err
	}
	if err := readErr(); err != nil {
		return nil, err
	}

	if err := s.store.Checkin(ctx, userID, today, serialDays); err != nil {
		return nil, err
	}
	return &CheckinResult{SignedToday: true, SignDate: today, SerialDays: serialDays}, nil
}

// Info performs GET /api/sign/info: today's signed state, the current streak
// (CurrentSerialDays), the current month's signed dates and the milestone claim
// statuses. Any Store read failure is propagated unchanged.
func (s *Service) Info(ctx context.Context, userID int64) (*InfoResult, error) {
	now := s.now()
	today := now.Format(dateLayout)

	_, signedToday, err := s.store.SerialDays(ctx, userID, today)
	if err != nil {
		return nil, err
	}

	lookup, readErr := s.serialLookup(ctx, userID)
	serialDays, err := CurrentSerialDays(today, lookup)
	if err != nil {
		return nil, err
	}
	if err := readErr(); err != nil {
		return nil, err
	}

	from, to := monthRange(now)
	signedDates, err := s.store.SignedDates(ctx, userID, from, to)
	if err != nil {
		return nil, err
	}

	milestones, err := s.store.Milestones(ctx)
	if err != nil {
		return nil, err
	}
	claimedIDs, err := s.store.ClaimedMilestoneIDs(ctx, userID)
	if err != nil {
		return nil, err
	}

	return &InfoResult{
		SignedToday: signedToday,
		SerialDays:  serialDays,
		SignedDates: signedDates,
		Milestones:  milestoneStatuses(milestones, claimedIDs, serialDays),
	}, nil
}

// serialLookup adapts the store's SerialDays read to the RowLookup shape the
// serial.go arithmetic consumes. RowLookup has no error channel, so a read
// failure is captured and surfaced by the returned func after the arithmetic
// completes: the arithmetic only needs the serial_days value, but the service
// must not silently treat a DB failure as "no row" (that would fabricate a
// broken-streak reset or a 0 streak).
func (s *Service) serialLookup(ctx context.Context, userID int64) (RowLookup, func() error) {
	var readErr error
	lookup := func(date string) (int, bool) {
		sd, ok, err := s.store.SerialDays(ctx, userID, date)
		if err != nil {
			readErr = err
			return 0, false
		}
		return sd, ok
	}
	return lookup, func() error { return readErr }
}

// monthRange returns the inclusive [from, to] Y-m-d window of now's calendar
// month, mirroring v11 date('Y-m-01') / date('Y-m-t'). The last day is the
// 0th day of the next month, which time.Date normalizes (December → Dec 31).
func monthRange(now time.Time) (from, to string) {
	from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format(dateLayout)
	to = time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, now.Location()).Format(dateLayout)
	return from, to
}

// milestoneStatuses computes the per-milestone claim status from the ordered
// enabled milestones, the claimed ids and the current streak, mirroring v11
// SignInService::milestoneStatuses: achieved = serialDays >= days,
// claimed = id in claimedIDs, claimable = achieved && !claimed.
func milestoneStatuses(milestones []Milestone, claimedIDs []int64, serialDays int) []MilestoneStatus {
	claimed := make(map[int64]bool, len(claimedIDs))
	for _, id := range claimedIDs {
		claimed[id] = true
	}
	out := make([]MilestoneStatus, 0, len(milestones))
	for _, m := range milestones {
		achieved := serialDays >= m.Days
		isClaimed := claimed[m.ID]
		out = append(out, MilestoneStatus{
			ID:        m.ID,
			Name:      m.Name,
			Days:      m.Days,
			Points:    m.Points,
			Achieved:  achieved,
			Claimed:   isClaimed,
			Claimable: achieved && !isClaimed,
		})
	}
	return out
}
