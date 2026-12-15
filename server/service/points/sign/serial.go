// Package sign implements the D18 「连续签到日期计算」 slice of the daily
// sign-in feature (v11 SignInService, app/common/service/sign/SignInService.php).
//
// It owns exactly the serial-day (连签) date arithmetic named in the task and
// nothing else: SignInService::previousDate, SignInService::computeNextSerialDays
// and SignInService::currentSerialDays. It is a pure, self-contained slice with
// no database, cache or network: the actual sign_log reads are injected as a
// RowLookup, so the checkin/info service owner wires this slice to its storage
// without the slice depending on any ORM or schema.
//
// v11 never recomputes a streak from the full history. It trusts the
// serial_days already stored on each sign_log row:
//
//   - a new checkin on `today` stores `yesterday.serial_days + 1` when
//     yesterday's row exists, otherwise `1` (断签归 1, older history is not
//     read) — NextSerialDays;
//   - the "current" streak shown by info() is today's row if signed today,
//     otherwise yesterday's row (today not signed yet but the streak is not
//     broken), otherwise 0 — CurrentSerialDays.
//
// Dates are canonical Y-m-d strings, the only shape v11 produces with
// date('Y-m-d'). PreviousDate rejects anything else so the failure branch that
// v11 excludes by type (DateTimeImmutable on a constant-format input) stays
// unreachable in normal operation.
package sign

import (
	"errors"
	"time"
)

// dateLayout is the canonical Y-m-d layout (PHP date('Y-m-d')) used throughout
// this slice. v11 only ever feeds this format into previousDate.
const dateLayout = "2006-01-02"

// ErrInvalidDate is returned by PreviousDate (and the serial-day computations
// that rely on it) when the given date is not a real calendar date in canonical
// Y-m-d form. v11 always passes date('Y-m-d'), so this branch is defensive and
// unreachable in normal operation.
var ErrInvalidDate = errors.New("sign: date is not a valid Y-m-d calendar date")

// RowLookup returns the stored serial_days of the user's sign_log row on the
// given Y-m-d date, and whether such a row exists. The service owner implements
// it as the `SELECT serial_days FROM sign_log WHERE user_id=? AND sign_date=?`
// read; tests use a map. A nil lookup behaves as "no rows at all".
type RowLookup func(date string) (serialDays int, ok bool)

// PreviousDate returns the Y-m-d date one day before date, mirroring v11
// SignInService::previousDate. v11 uses DateTimeImmutable (not strtotime) so
// the failure branch is excluded by type for the canonical inputs it always
// receives; here the equivalent guarantee is a strict parse: the input must be
// a real calendar date in canonical Y-m-d form, otherwise ErrInvalidDate.
//
// The day is subtracted on the calendar (time.AddDate), not as a fixed 24h
// duration, matching PHP modify('-1 day').
func PreviousDate(date string) (string, error) {
	t, err := time.Parse(dateLayout, date)
	if err != nil {
		return "", ErrInvalidDate
	}
	return t.AddDate(0, 0, -1).Format(dateLayout), nil
}

// NextSerialDays computes the serial_days to store for a new checkin row on
// today, mirroring v11 computeNextSerialDays: it looks up only yesterday's row
// and returns yesterday.serial_days + 1 when present, otherwise 1 (the streak
// was broken). It never reads older history.
func NextSerialDays(today string, lookup RowLookup) (int, error) {
	yesterday, err := PreviousDate(today)
	if err != nil {
		return 0, err
	}
	if lookup != nil {
		if sd, ok := lookup(yesterday); ok {
			return sd + 1, nil
		}
	}
	return 1, nil
}

// CurrentSerialDays computes the effective streak shown by info(), mirroring
// v11 currentSerialDays: today's row if signed today, else yesterday's row
// (today not yet signed but the streak is not broken), else 0.
func CurrentSerialDays(today string, lookup RowLookup) (int, error) {
	yesterday, err := PreviousDate(today)
	if err != nil {
		return 0, err
	}
	if lookup != nil {
		if sd, ok := lookup(today); ok {
			return sd, nil
		}
		if sd, ok := lookup(yesterday); ok {
			return sd, nil
		}
	}
	return 0, nil
}
