// Package invite implements the D18 「邀请奖励与多级分佣」 slice for the
// points domain. It wires the five invite business types that the ledger
// package already registers but nothing yet calls (v11
// PointsBizTypeRegistry::INVITE_REGISTER / INVITE_MILESTONE / INVITE_VISIT /
// INVITE_COMMISSION / INVITE_COMMISSION_REVERSAL — the ledger package's
// BizInvite* constants): the three-level consumption commission
// (InviteCommissionService.DistributeIfEnabled, the implementation of
// trade/upgrade's CommissionHook), its reversal, the inviter's register
// reward, the invite-count milestone and the daily visit reward.
//
// Every points change flows through the injected Ledger boundary — the
// ledger.Service's Record / RecordNote — never a direct user.points write,
// preserving the 18-domain "积分变动的唯一入口" constraint. The slice is pure
// logic plus persistence boundaries: a GORM adapter plugs the user / points_log
// reads, a bridge over member/invite plugs the inviter resolution and the real
// SocialRateLimiter plugs the visit daily cap. MemoryStore / in-memory doubles
// back tests and local dev; no MySQL/Valkey/network is touched here.
package invite

import (
	"context"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// Ledger is the boundary to the points ledger (v11 PointsLedgerService::record
// / recordNote — the single entry point for any points mutation). The
// integrator wires ledger.Service here directly: its Record / RecordNote have
// the same parameter lists and return *ledger.Entry, which this package passes
// through. Tests use ledger.New(ledger.NewMemoryStore(), nil, nil).
type Ledger interface {
	// Record writes one signed points ledger entry. delta is signed (negative
	// deducts); idempotencyKey is the caller-scoped key (the ledger prefixes
	// `{bizType}:{uid}:` itself). On a replay it returns the already-committed
	// row with Entry.IdempotentReplay=true.
	Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (*ledger.Entry, error)
	// RecordNote writes a zero-delta note row (user.points untouched).
	RecordNote(ctx context.Context, uid int64, bizType, idempotencyKey, remark, bizID string) (*ledger.Entry, error)
}

// Config is the resolved `invite` config scope read per call (v11
// ConfigService::get('invite')). Only the fields the reward/commission slices
// consume are modeled; the integrator resolves the remaining invite keys.
type Config struct {
	// RewardStatus enables the three-level consumption commission
	// (v11 invite.reward_status).
	RewardStatus bool
	// RewardRatio / RewardRatio2 / RewardRatio3 are the level 1/2/3 commission
	// ratios in percent (v11 reward_ratio / reward_ratio_2 / reward_ratio_3).
	RewardRatio  int
	RewardRatio2 int
	RewardRatio3 int
	// InviteRegPoints is the inviter reward per invited registration
	// (v11 invite_reg_points); <= 0 disables the reward.
	InviteRegPoints int64
	// MilestoneStatus / MilestoneTiers gate the milestone award. Tiers is the
	// JSON-encoded tier list (v11 milestone_tiers), decoded by the milestone
	// slice. The milestone_status check lives in the caller (registration),
	// exactly like v11 UserAuthService::register.
	MilestoneStatus bool
	MilestoneTiers  string
	// InviteVisitPoints is the inviter reward per within-limit visit
	// (v11 invite_visit_points); <= 0 writes no ledger row (the visit is still
	// counted).
	InviteVisitPoints int64
	// InviteVisitDailyLimit is the per-(user, ip, day) visit cap
	// (v11 invite_visit_daily_limit); empty/<=0 falls back to 1 (v10).
	InviteVisitDailyLimit int
}

// ConfigProvider returns the resolved invite config, read fresh per call. A
// nil provider yields the zero Config (every reward disabled) — a fail-closed
// default; production wires the real config read.
type ConfigProvider func() Config

// defaultConfig is the fail-closed zero config used when the caller wires no
// provider.
func defaultConfig() Config { return Config{} }

// normalizeInviteCode mirrors PHP strtoupper(trim($code)) byte-for-byte, the
// same normalization member/invite applies to a submitted invite code: trim
// the PHP default whitespace set, then uppercase ASCII a-z only (invite codes
// come from an ASCII alphabet; other bytes stay unchanged).
func normalizeInviteCode(code string) string {
	return asciiUpper(strings.Trim(code, phpTrimChars))
}

// phpTrimChars is PHP trim()'s default character list (space, \t, \n, \r,
// NUL, \v), used to normalize a submitted invite code exactly as v11 does.
const phpTrimChars = " \t\n\r\x00\x0B"

// asciiUpper mirrors PHP strtoupper: uppercase only ASCII a-z and leave every
// other byte unchanged (unlike strings.ToUpper, which does full Unicode case
// folding).
func asciiUpper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - ('a' - 'A')
		}
	}
	return string(b)
}

// dateLayout is the v11 date('Y-m-d') layout used for the visit daily cap's
// per-day identity and idempotency key.
const dateLayout = "2006-01-02"

// visitWindowSeconds is the v11 VisitRecordService fixed-window length (25
// hours, covering the cross-midnight boundary); the identity already embeds
// the date so the window resets daily.
const visitWindowSeconds = 90000

// visitScope is the counter domain for the daily visit cap (v11
// VisitRecordService::record('invite_visit', …)).
const visitScope = "invite_visit"
