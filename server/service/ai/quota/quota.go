// Package quota implements the D14 member AI daily-quota slice of
// AiMemberQuotaService (v11 app/common/service/ai/AiMemberQuotaService.php,
// issue #1177): the per-member daily cap shared by the member-side AI abilities
// (smart find-film, text-to-image, playlist generation, …). It stacks with the
// site-level AiBudgetGuard — either ceiling rejects the call; this package
// never touches the site-level counters.
//
// The core invariants, mirroring v11:
//
//   - enabled is config.ai.member_quota_enabled (factory default false). While
//     disabled, AssertCanSpend always passes and Charge writes nothing and
//     returns ledger id 0 — identical to v10 (unlimited, never charged).
//   - a guest (userId <= 0) is never counted against the member quota:
//     AssertCanSpend passes and Charge returns 0; the guest's frequency is
//     governed by the anonymous window of AiChatLimiter instead.
//   - a member's daily limit is the maximum limit across their effective member
//     groups (v11 UserAccessService::effectiveGroupIds), each resolved from
//     config.ai.member_quota_groups ("<group id>:<limit>") falling back to
//     config.ai.member_quota_daily. A member with no effective groups has limit
//     0.
//   - Charge decrements with a single conditional UPDATE on
//     ai_member_quota_usage — `SET used = used + n WHERE user_id = ? AND
//     day = ? AND used + n <= limit` — inside the same transaction as the
//     ledger insert. Exactly one matched row is the concurrency mutex: InnoDB's
//     row lock serializes racing charges so the cap can never overshoot; zero
//     matched rows means the remaining balance is insufficient, so Charge
//     returns 429 ai_member_quota_exceeded and the ledger is NOT written.
//   - Refund is a conditional UPDATE on ai_member_quota_ledger
//     (`SET status = 2, refunded_at = ? WHERE id = ? AND status = 1`) followed
//     by adding the amount back to the day's used (never below 0), both inside
//     one transaction. A second refund of the same ledger matches zero rows and
//     returns false, so a replayed refund can never add the balance back twice.
//   - the day boundary is the site-timezone (Asia/Shanghai) natural day; the
//     Clock is injectable so tests control cross-day behaviour without
//     sleeping. resets_at is the next midnight in the same zone.
//
// The slice is pure orchestration plus a Store persistence boundary. Store owns
// each atomic database transaction (the guarded conditional UPDATE + the ledger
// write); a GORM adapter is provided and a MemoryStore backs tests and local
// dev. No model/network call is made here, and no group membership or config
// store is imported — the integrator injects ConfigProvider and GroupResolver.
package quota

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Status of an ai_member_quota_ledger row (v11
// AiMemberQuotaService::STATUS_CHARGED / STATUS_REFUNDED).
const (
	// StatusCharged is 1: the amount was deducted.
	StatusCharged int8 = 1
	// StatusRefunded is 2: the amount was added back (terminal).
	StatusRefunded int8 = 2
)

// PurposeTruncateLen is the max characters of the ledger purpose column
// (ai_member_quota_ledger.purpose, varchar(32)).
const PurposeTruncateLen = 32

// RefTypeTruncateLen is the max characters of the ledger ref_type column
// (varchar(32)).
const RefTypeTruncateLen = 32

// RefIDTruncateLen is the max characters of the ledger ref_id column
// (varchar(64)).
const RefIDTruncateLen = 64

// Error is a structured quota failure. Code is the v11 ErrorCode machine string
// so the HTTP adapter maps it 1:1 (e.g. ai_member_quota_exceeded → 429).
// Sentinel values are returned directly, so errors.Is works with the exported
// sentinel below.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a quota Error
// (possibly wrapped). It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// CodeQuotaExceeded mirrors v11 ErrorCode::AiMemberQuotaExceeded (429): the
// member's daily balance is insufficient.
const CodeQuotaExceeded = "ai_member_quota_exceeded"

// ErrQuotaExceeded mirrors ai_member_quota_exceeded (429).
var ErrQuotaExceeded = &Error{Code: CodeQuotaExceeded}

// Config is the resolved quota config, read fresh per call via ConfigProvider.
// The provider merges the two v11 scopes this service reads: config.ai
// (member_quota_enabled / member_quota_daily / member_quota_groups) and
// config.ai_search (require_login, used only for the guest summary's
// ai_login_required field).
type Config struct {
	// MemberQuotaEnabled is config.ai.member_quota_enabled (default false).
	MemberQuotaEnabled bool
	// MemberQuotaDaily is config.ai.member_quota_daily, the per-group default
	// limit. Negative values are clamped to 0 (v11 max(0, …)).
	MemberQuotaDaily int
	// MemberQuotaGroups is the per-group override map (group id → limit),
	// resolved from config.ai.member_quota_groups (see ParseGroupOverrides).
	MemberQuotaGroups map[int64]int
	// RequireLogin is config.ai_search.require_login (issue #1555): a guest's
	// summary reports ai_login_required=true when set.
	RequireLogin bool
}

// ConfigProvider returns the resolved quota config, read fresh per call so
// config changes take effect without a restart. A nil provider yields the zero
// Config (quota disabled — identical to v10, never charged).
type ConfigProvider func() Config

// GroupResolver returns the effective member-group ids for a member (v11
// UserAccessService::effectiveGroupIds, including the VIP-expiry judgement). A
// nil resolver yields no groups, so the member's limit falls back to the
// default; production wires the real access service. The daily limit is the
// maximum limit across all returned ids.
type GroupResolver func(userID int64) []int64

// Clock supplies the current instant. Production uses SystemClock (time.Now);
// tests inject a controllable clock to drive the day boundary and resets_at
// without sleeping.
type Clock interface {
	Now() time.Time
}

// SystemClock is the default Clock (time.Now).
type SystemClock struct{}

// Now returns the current wall-clock time.
func (SystemClock) Now() time.Time { return time.Now() }

// siteLocation is the site-timezone day boundary (Asia/Shanghai, UTC+8 fixed —
// China has no DST). The natural-day key (day = Ymd) and resets_at are computed
// in this zone, mirroring v11 date('Ymd') / date(DATE_ATOM, strtotime('tomorrow'))
// under PHP's Asia/Shanghai default timezone.
var siteLocation = time.FixedZone("Asia/Shanghai", 8*3600)

// QuotaView is the GET /api/users/me/quota payload (v11 summary() return
// shape). Total/Left/UsedToday are nil when the quota is disabled or the caller
// is a guest (the frontend shows "unlimited" or "login required" instead).
type QuotaView struct {
	Enabled         bool   `json:"enabled"`
	LoggedIn        bool   `json:"logged_in"`
	LoginRequired   bool   `json:"login_required"`
	AiLoginRequired bool   `json:"ai_login_required"`
	Total           *int   `json:"total"`
	Left            *int   `json:"left"`
	UsedToday       *int   `json:"used_today"`
	ResetsAt        string `json:"resets_at"`
}

// MemberQuotaService is the D14 member-quota contract (14-ai.md §F). The
// concrete Service implements it; a compile-time assertion guards the shape.
type MemberQuotaService interface {
	Enabled(ctx context.Context) bool
	AssertCanSpend(ctx context.Context, userID int64, amount int) error
	Charge(ctx context.Context, userID int64, purpose string, amount int, refType, refID *string) (ledgerID int64, err error)
	Refund(ctx context.Context, ledgerID int64) (bool, error)
	Summary(ctx context.Context, userID int64) (QuotaView, error)
}

// ParseGroupOverrides parses the config.ai.member_quota_groups entries
// ("<group id>:<limit>") into a map, mirroring v11's preg_match
// `^([0-9]{1,10}):([0-9]{1,7})$`. Malformed entries are skipped silently, as in
// v11. It is exported so the integrator's ConfigProvider can resolve the raw
// config list with the same rules the PHP service applies.
func ParseGroupOverrides(items []string) map[int64]int {
	out := make(map[int64]int)
	for _, item := range items {
		if gid, limit, ok := parseGroupOverride(item); ok {
			out[gid] = limit
		}
	}
	return out
}

// parseGroupOverride matches "<1-10 digits>:<1-7 digits>", mirroring v11.
func parseGroupOverride(item string) (int64, int, bool) {
	i := strings.IndexByte(item, ':')
	if i <= 0 || i == len(item)-1 {
		return 0, 0, false
	}
	gidPart, limPart := item[:i], item[i+1:]
	if len(gidPart) < 1 || len(gidPart) > 10 || len(limPart) < 1 || len(limPart) > 7 {
		return 0, 0, false
	}
	if !allDigits(gidPart) || !allDigits(limPart) {
		return 0, 0, false
	}
	gid, err := strconv.ParseInt(gidPart, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	limit, err := strconv.Atoi(limPart)
	if err != nil {
		return 0, 0, false
	}
	return gid, limit, true
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// truncateRunes truncates s to at most n UTF-8 runes (mb_substr(s, 0, n)).
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// truncatePtr mirrors v11's null-preserving truncation: a nil pointer stays nil
// (SQL NULL), a non-nil value is truncated to n runes.
func truncatePtr(s *string, n int) *string {
	if s == nil {
		return nil
	}
	v := truncateRunes(*s, n)
	return &v
}
