package customschedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// timeLayout is the v11 datetime format used for custom_schedule_task
// next_run_at / last_run_at / created_at / updated_at (PHP date('Y-m-d H:i:s')).
const timeLayout = "2006-01-02 15:04:05"

// Schedule types (v11 CustomScheduleTaskService::SCHEDULE_TYPES).
const (
	ScheduleTypeInterval     = "interval"
	ScheduleTypeWeeklyHourly = "weekly_hourly"
)

// maxScanHours covers a full week (7 days × 24 hours), guaranteeing that any
// legal weeks/hours combination matches within the window (v11 MAX_SCAN_HOURS).
const maxScanHours = 168

// NextRunAt is the pure next_run_at calculator (v11
// CustomScheduleNextRunCalculator::next). It performs no I/O so tests inject a
// fixed instant. The caller supplies the weekdays/hours as normalized CSV
// strings (already validated by the service).
//
//   - interval: now + intervalSec, then rolled forward to the next matching
//     weekday's 00:00:00 when weeks filters the result out (issue #767).
//   - weekly_hourly: the next full hour (exclusive of the current hour) whose
//     weekday ∈ weeks and hour ∈ hours, scanning at most 168 hours forward.
//
// The clock is location-agnostic: the result is computed in the same location
// as `now` (v11 uses PHP date('w')/mktime in the server timezone). This slice
// canonicalizes to UTC (NewService injects time.Now().UTC()) so the wall-clock
// arithmetic and the stored datetime strings agree regardless of the host TZ.
func NextRunAt(scheduleType string, intervalSec int64, weeks, hours string, now time.Time) (time.Time, error) {
	switch scheduleType {
	case ScheduleTypeInterval:
		return FirstDueFrom(weeks, now.Add(time.Duration(intervalSec)*time.Second)), nil
	case ScheduleTypeWeeklyHourly:
		return nextWeeklyHourly(weeks, hours, now)
	default:
		return time.Time{}, fmt.Errorf("customschedule: unknown schedule_type %q", scheduleType)
	}
}

// FirstDueFrom implements the interval weekday filter (issue #767): when ts's
// weekday is in weeks (or weeks is empty), ts is returned unchanged; otherwise
// it rolls forward to midnight of the next matching weekday. Used both at save
// time (ts = now → "today if matched, else next matching weekday midnight") and
// at claim time (ts = now + interval_sec).
func FirstDueFrom(weeks string, ts time.Time) time.Time {
	set := parseWeekdaySet(weeks)
	if len(set) == 0 || set[int(ts.Weekday())] {
		return ts
	}
	midnight := startOfDay(ts)
	for day := 1; day <= 7; day++ {
		candidate := midnight.AddDate(0, 0, day)
		if set[int(candidate.Weekday())] {
			return candidate
		}
	}
	// weeks is guaranteed non-empty and 0-6 by assertWeeksCsv, so a match
	// within 7 days is certain; this line is unreachable for validated input.
	return ts
}

// nextWeeklyHourly scans forward from the next full hour (exclusive of the
// current hour, mirroring v11) for the first instant whose weekday ∈ weeks and
// hour ∈ hours. The candidate base is `now`'s hour start plus one hour; each
// step adds a wall-clock hour. The 168-step window covers every weekday×hour
// combination exactly once in non-DST locations (this slice canonicalizes to
// UTC, which has no DST).
func nextWeeklyHourly(weeks, hours string, now time.Time) (time.Time, error) {
	weekSet := parseWeekdaySet(weeks)
	hourSet := parseHourSet(hours)
	if len(weekSet) == 0 || len(hourSet) == 0 {
		return time.Time{}, fmt.Errorf("customschedule: nextWeeklyHourly: empty weeks=%q hours=%q", weeks, hours)
	}

	hourStart := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location())
	candidateBase := hourStart.Add(time.Hour)
	for i := 0; i < maxScanHours; i++ {
		ts := candidateBase.Add(time.Duration(i) * time.Hour)
		if weekSet[int(ts.Weekday())] && hourSet[ts.Hour()] {
			return ts, nil
		}
	}
	return time.Time{}, fmt.Errorf("customschedule: no matching weekday+hour within %d hours for weeks=%q hours=%q", maxScanHours, weeks, hours)
}

// startOfDay returns midnight (00:00:00) of ts's calendar day in ts's location.
func startOfDay(ts time.Time) time.Time {
	return time.Date(ts.Year(), ts.Month(), ts.Day(), 0, 0, 0, 0, ts.Location())
}

// parseWeekdaySet parses a CSV of weekday digits (0-6, 0=Sunday) into a set,
// ignoring empty/out-of-range parts (the service validates strictly; the
// calculator stays lenient like v11's array_map('intval', explode(...))).
func parseWeekdaySet(weeks string) map[int]bool {
	set := map[int]bool{}
	for _, p := range strings.Split(weeks, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 6 {
			continue
		}
		set[n] = true
	}
	return set
}

// parseHourSet parses a CSV of hour digits (0-23) into a set, ignoring
// empty/out-of-range parts.
func parseHourSet(hours string) map[int]bool {
	set := map[int]bool{}
	for _, p := range strings.Split(hours, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 23 {
			continue
		}
		set[n] = true
	}
	return set
}

// formatTime renders t as the v11 'Y-m-d H:i:s' literal in UTC (the canonical
// location for this slice).
func formatTime(t time.Time) string {
	return t.UTC().Format(timeLayout)
}

// parseTime parses one datetime value read from the store. It accepts the v11
// 'Y-m-d H:i:s' literal (SQLite regression schema) and the RFC3339/RFC3339Nano
// text database/sql produces when a parseTime=true MySQL dialector scans a
// DATETIME into a string column, always interpreted as UTC. An empty or
// unparseable value returns the zero time.
func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{timeLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
