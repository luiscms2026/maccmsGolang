// Package userprofilecalc implements the `user:profile-calc` command handler
// (v11 app/common/command/UserProfileCalc.php → UserProfileCalcService::run,
// app/common/service/UserProfileCalcService.php). It is the real scheduled-job
// processor for the domain-08 「用户画像」 offline batch: recompute every
// member's `user_profile` row from their window `user_record` play history and
// their paid `payment_order` rows, keyed by user_id.
//
// The command is idempotent and offline-only: it writes only `user_profile`
// (upsert by user_id — `created_at` is written on first insert only, every run
// refreshes `updated_at`), never reads or writes points, and never touches the
// front-facing profile read path. A second run over the same data produces the
// same values (only `updated_at` differs), mirroring v11
// UserProfileCalcService::run.
//
// The pure normalization half of the algorithm (prefer_types / prefer_tags /
// avg_completion_rate / activity_level over already-resolved records) already
// lives in service/member/profile; this package owns the heavy lifting the
// profile package deliberately left to the integrator — reading the window
// `user_record` rows, resolving each record's content type_id for mid 1 (vod)
// and 2 (art) only, fetching each distinct vod's ordered tag names, summing
// paid payment_order prices, and upserting user_profile. It reuses
// member/profile rather than reimplementing it.
//
// Fail-closed: a nil database, a missing config read, or any storage error is
// returned as an error — never reported as a successful (even zero-user) pass.
// A returned error means the caller must record the run as failed, never
// success.
//
// Registration into the schedule runner (initialize/schedule_worker.go's
// scheduleCommandRunner dispatch, key `user_profile_calc` → command
// `user:profile-calc`) is the integrator's serial wiring, out of scope for
// this package — the ScheduleRegistry entry already exists in
// service/jobs/schedule.DefaultRegistry. This package only provides the real
// handler the integrator dispatches to.
package userprofilecalc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profile"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/quote"
	"gorm.io/gorm"
)

// v11 UserProfileCalcService constants (app/common/service/UserProfileCalcService.php).
const (
	// defaultWindowDays mirrors v11 DEFAULT_WINDOW_DAYS: the
	// `analytics.profile_window_days` window length in days; `<1` folds to 30.
	defaultWindowDays = 30
	// chunkSize mirrors v11 CHUNK_SIZE: the keyset batch size for iterating the
	// `user` table.
	chunkSize = 200
	// typePlay mirrors v11 TYPE_PLAY: user_record.type = 4 (播放历史/续播).
	typePlay = 4
	// midVod / midArt mirror v11 MID_CONTENT_TABLE keys: only vod (1) and art
	// (2) resolve a content type_id; every other mid stays unresolved.
	midVod = 1
	midArt = 2
)

// v11 config location for the window length (issue #737).
const (
	scopeAnalytics        = "analytics"
	nameProfileWindowDays = "profile_window_days"
)

// dateTimeLayout / dateLayout mirror v11 date('Y-m-d H:i:s') / date('Y-m-d').
const (
	dateTimeLayout = "2006-01-02 15:04:05"
	dateLayout     = "2006-01-02"
)

// errDBNotWired is the fail-closed precondition for a handler built without a
// database. Run must never panic on a nil *gorm.DB nor report a false success.
var errDBNotWired = errors.New("user-profile-calc: database not wired (missing dependency)")

// Service is the `user:profile-calc` command handler. It recomputes every
// member's `user_profile` row over a real GORM store.
type Service struct {
	db  *gorm.DB
	now func() time.Time
}

// New returns a Service backed by db. db is the production database connection
// (or a synthetic SQLite handle in tests); nil is allowed at construction and
// fails closed at Run, so callers may wire the handler before the database is
// ready without risking a panic later.
func New(db *gorm.DB) *Service {
	return &Service{db: db, now: time.Now}
}

// Result is one profile-recalc pass outcome.
type Result struct {
	// Processed is the number of members whose user_profile row was written or
	// updated this pass (v11 UserProfileCalcService::run return value). Every
	// user row counts — including members with no records, whose profile is
	// written with nil preferences and zero counters. 0 is a legitimate
	// success (an empty `user` table) and is distinct from an error.
	Processed int64
}

// Summary renders the command output as v11 UserProfileCalc::execute prints it
// (without the console `<info>` tags): "已重算 N 个会员的画像". The schedule.run
// worker records this text into run.output.
func (r Result) Summary() string {
	return fmt.Sprintf("已重算 %d 个会员的画像", r.Processed)
}

// Run executes one idempotent full pass and returns the number of members
// processed. It fails closed: a nil database is a precondition error, a missing
// config read or any storage error (real SQL failure, dropped table, etc.) is
// returned as an error — never converted into a successful zero-user result.
func (s *Service) Run(ctx context.Context) (Result, error) {
	if s.db == nil {
		return Result{}, errDBNotWired
	}

	now := s.nowUTC()
	days, err := s.resolveWindowDays(ctx)
	if err != nil {
		return Result{}, err
	}
	windowStart := now.Add(-time.Duration(days) * 24 * time.Hour).Format(dateTimeLayout)
	today := now.Format(dateLayout)
	nowStr := now.Format(dateTimeLayout)

	var processed int64
	var lastID uint32
	for {
		ids, err := s.userIDPage(ctx, lastID, chunkSize)
		if err != nil {
			return Result{}, err
		}
		if len(ids) == 0 {
			break
		}
		lastID = ids[len(ids)-1]

		lastActive, err := s.lastActiveByUser(ctx, ids)
		if err != nil {
			return Result{}, err
		}
		stats, err := s.windowStatsByUser(ctx, ids, windowStart)
		if err != nil {
			return Result{}, err
		}
		pay, err := s.payByUser(ctx, ids, windowStart)
		if err != nil {
			return Result{}, err
		}

		for _, uid := range ids {
			var la *string
			if v, ok := lastActive[uid]; ok {
				la = &v
			}
			pv, err := buildProfile(stats[uid], pay[uid], la, today, nowStr)
			if err != nil {
				return Result{}, err
			}
			if err := s.upsertProfile(ctx, uid, pv); err != nil {
				return Result{}, err
			}
			processed++
		}
	}
	return Result{Processed: processed}, nil
}

// nowUTC returns the handler's clock in UTC. The v11 command renders every
// datetime with date('Y-m-d H:i:s') in the server timezone; UTC is pinned here
// for determinism, matching the member/groups adapter's UTC normalization.
func (s *Service) nowUTC() time.Time {
	now := s.now
	if now == nil {
		now = time.Now
	}
	return now().UTC()
}

// resolveWindowDays reads `analytics.profile_window_days` from the `config`
// table and folds it through the v11 windowDays rule (`<1` → 30). A config read
// failure is returned as an error (fail-closed); an absent/null/malformed/
// non-positive value folds to the default 30, exactly like v11's
// `(int)($config['profile_window_days'] ?? 30)` then `$days < 1 ? 30 : $days`.
func (s *Service) resolveWindowDays(ctx context.Context) (int, error) {
	var rows []struct {
		Value *string `gorm:"column:value"`
	}
	if err := s.db.WithContext(ctx).
		Raw(`SELECT value FROM config WHERE scope = ? AND name = ?`, scopeAnalytics, nameProfileWindowDays).
		Scan(&rows).Error; err != nil {
		return 0, err
	}
	if len(rows) == 0 || rows[0].Value == nil || *rows[0].Value == "" || *rows[0].Value == "null" {
		return defaultWindowDays, nil
	}

	days := coerceProfileWindowDays(*rows[0].Value)
	if days < 1 {
		return defaultWindowDays, nil
	}
	return days, nil
}

// coerceProfileWindowDays converts the JSON-encoded `profile_window_days`
// value to an int, mirroring PHP's permissive `(int)` cast: a JSON number
// truncates toward zero, a JSON string is parsed when possible, anything else
// (or any parse failure) is 0 so the caller's `<1` check folds it to the
// default.
func coerceProfileWindowDays(raw string) int {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	default:
		return 0
	}
}

// profileValues is the fully-computed user_profile row payload for one member.
// preferTypes/preferTags/lastActive are *string so nil binds as SQL NULL
// (database/sql dereferences non-nil pointers and maps nil pointers to NULL);
// lastActive is nil for "no activity ever".
type profileValues struct {
	preferTypes   *string
	preferTags    *string
	avgCompletion string // "0.8026" (decimal(5,4))
	watchCnt      int
	payAmount     string // "30.50" (decimal(10,2))
	activity      int
	lastActive    *string // NULL when no user_record row exists
	calcDate      string  // "Y-m-d"
	now           string  // "Y-m-d H:i:s"
}

// buildProfile composes the persisted profile fields from one member's window
// stats, paid-amount total, last-activity timestamp and the pass timestamps.
// A zero windowStats (no window type=4 records) produces nil preferences and
// zero counters, exactly like v11's `$statsByUser[$userId] ?? [...]` fallback.
func buildProfile(st windowStats, payAmount string, lastActive *string, today, nowStr string) (profileValues, error) {
	if payAmount == "" {
		payAmount = "0.00"
	}

	pt, err := marshalPreferTypes(profile.PreferTypes(st.records))
	if err != nil {
		return profileValues{}, err
	}
	tags, err := marshalPreferTags(profile.PreferTags(st.vodTags))
	if err != nil {
		return profileValues{}, err
	}

	return profileValues{
		preferTypes:   pt,
		preferTags:    tags,
		avgCompletion: strconv.FormatFloat(profile.AvgCompletionRate(st.records), 'f', 4, 64),
		watchCnt:      st.watchCnt,
		payAmount:     payAmount,
		activity:      profile.ActivityLevel(st.watchCnt),
		lastActive:    lastActive,
		calcDate:      today,
		now:           nowStr,
	}, nil
}

// typePrefJSON is the JSON wire shape of one prefer_types entry, matching v11
// calcPreferTypes' `['type_id' => …, 'w' => …]` object.
type typePrefJSON struct {
	TypeID int     `json:"type_id"`
	W      float64 `json:"w"`
}

// marshalPreferTypes renders the prefer_types list as JSON, or nil for an
// empty list (v11 stores NULL). Values are numbers only, so the exact JSON
// encoding is deterministic.
func marshalPreferTypes(prefs []profile.TypePref) (*string, error) {
	if len(prefs) == 0 {
		return nil, nil
	}
	arr := make([]typePrefJSON, len(prefs))
	for i, p := range prefs {
		arr[i] = typePrefJSON{TypeID: p.TypeID, W: p.W}
	}
	return marshalJSONString(arr)
}

// marshalPreferTags renders the prefer_tags list as JSON, or nil for an empty
// list (v11 stores NULL with JSON_UNESCAPED_UNICODE).
func marshalPreferTags(tags []string) (*string, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	return marshalJSONString(tags)
}

// marshalJSONString encodes v without HTML escaping and without a trailing
// newline (see marshalJSON) and returns it as a string pointer; the empty-list
// callers reserve nil for SQL NULL.
func marshalJSONString(v any) (*string, error) {
	b, err := marshalJSON(v)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

// marshalJSON encodes v without HTML escaping and without a trailing newline,
// reproducing PHP's json_encode with JSON_UNESCAPED_UNICODE (raw UTF-8, no
// HTML/slash escaping) for the tag names.
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// sumPrices sums a list of decimal price strings exactly (integer cents), via
// the trade/quote exact-decimal helpers — no float ever participates in the
// amount (A04/B rule). It returns the fixed two-decimal string.
func sumPrices(prices []string) (string, error) {
	var total int64
	for _, p := range prices {
		c, err := quote.ToCents(p)
		if err != nil {
			return "", fmt.Errorf("user-profile-calc: invalid payment_order.price %q: %w", p, err)
		}
		if c > math.MaxInt64-total {
			return "", errors.New("user-profile-calc: payment amount overflow")
		}
		total += c
	}
	return quote.FormatCents(total), nil
}
