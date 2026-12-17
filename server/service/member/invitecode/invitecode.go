// Package invitecode implements the D08 「邀请码生成/赋值与下线聚合」 slice
// (v11 UserInviteService::generateCode / assignCode / listInvitees / summary,
// app/common/service/UserInviteService.php:75, :116, :235, :427).
//
// It owns three things and nothing else:
//
//   - GenerateCode / AssignCode: idempotent invite-code generation/assignment.
//     A member that already has a code returns it unchanged; otherwise the code
//     is written with a `WHERE id=? AND invite_code = ""` conditional update whose
//     `affected_rows===1` is the concurrency gate — there is no unique index on
//     `invite_code` (v11 取舍第 5 条), so two concurrent callers converge on the
//     same code by application-layer retry, not by a database constraint.
//
//   - ListInvitees: the level-filtered downline list (level 1/2/3 → pid/pid_2/
//     pid_3), returning only the public id/nick_name/created_at fields — never
//     name/email/phone.
//
//   - Summary: the read-only invite aggregation (invite_code, per-level downline
//     counts, milestone status/next-tier, and the four invite points totals).
//
// Out of scope here and owned by other slices: resolveInviter /
// resolveInviterById / buildPidChain / codeMatches live in the sibling
// member/invite package (the invite-relationship rules, including the
// "inviter status!==1 is silently ignored" gate); creditInviteCount belongs to
// the registration transaction; generateMissingCodes (the bulk one-click
// generation) and the v10 legacy listInviteesLegacy / pageInvitees /
// invitePageList are not implemented here. The milestone tier decoding is
// reused from service/points/invite.DecodeTiers and the points biz-type keys
// from service/points/ledger — this slice aggregates, it does not re-own those
// registries.
package invitecode

import (
	"context"
	"errors"
	"time"

	pointsinvite "github.com/flipped-aurora/gin-vue-admin/server/service/points/invite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// CodeValidationFailed is the 422 machine code for the listInvitees validation
// failures owned by this slice (a missing/out-of-range level), matching v11
// ErrorCode::ValidationFailed.
const CodeValidationFailed = "validation_failed"

// ErrValidationFailed reports a malformed listInvitees query (a level outside
// 1..3). v11 listInvitees throws ApiException(ValidationFailed) on a missing
// level or an unknown key; the unknown-key whitelist lives in the HTTP adapter,
// the level gate is this slice's business rule.
var ErrValidationFailed = errors.New("invitecode: validation_failed")

// ErrRetriesExhausted reports that AssignCode could not obtain a free code
// within maxAttempts (v11's RuntimeException — a theoretical impossibility at
// the 31^8 candidate space, kept as the loop's hard stop).
var ErrRetriesExhausted = errors.New("invitecode: invite code generation exhausted retries")

// maxAttempts mirrors v11 UserInviteService::MAX_ATTEMPTS: the application-layer
// retry bound for the candidate generation loop.
const maxAttempts = 20

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known sentinels. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// User is the minimal member view this slice reads for code generation and the
// summary: identity, the current invite_code (for the idempotent short-circuit)
// and the two milestone columns (invite_count / invite_reward_level). The
// downline pid columns are owned by the Store, not by this view.
type User struct {
	ID                uint32
	InviteCode        string
	InviteCount       int64
	InviteRewardLevel int64
}

// Invitee is one downline row of ListInvitees, restricted to the three public
// fields v11 exposes (id / nick_name / created_at). There is deliberately no
// name / email / phone field here — the slice cannot leak a login name or a
// contact even if the Store were over-eager.
type Invitee struct {
	ID        uint32    `json:"id"`
	NickName  string    `json:"nick_name"`
	CreatedAt time.Time `json:"created_at"`
}

// InviteePage is the paginated downline result (v11 listInvitees envelope:
// items / total / page / per_page).
type InviteePage struct {
	Items   []Invitee `json:"items"`
	Total   int64     `json:"total"`
	Page    int       `json:"page"`
	PerPage int       `json:"per_page"`
}

// ListQuery is the validated downline-list query. Level is required and must be
// 1/2/3 (pid/pid_2/pid_3); Page and PerPage default to 1 and 20 (v11
// array_key_exists defaults). The unknown-key whitelist check of v11
// assertNoUnknownKeys is the HTTP adapter's job, since the adapter owns the raw
// query map.
type ListQuery struct {
	Level   int
	Page    int
	PerPage int
}

// InviteeCounts is the per-level downline count inside Summary (v11 invitees).
type InviteeCounts struct {
	Level1 int64 `json:"level_1"`
	Level2 int64 `json:"level_2"`
	Level3 int64 `json:"level_3"`
}

// NextTier is the next milestone tier not yet reached (v11 milestone.next_tier).
type NextTier struct {
	Count     int64 `json:"count"`
	Remaining int64 `json:"remaining"`
}

// MilestoneSummary is the milestone block of Summary (v11 milestone).
type MilestoneSummary struct {
	Status      bool      `json:"status"`
	InviteCount int64     `json:"invite_count"`
	RewardLevel int64     `json:"reward_level"`
	NextTier    *NextTier `json:"next_tier"`
}

// InviteSummary is the read-only aggregation returned by Summary (v11
// GET /api/user/invite/summary).
type InviteSummary struct {
	InviteCode   string           `json:"invite_code"`
	Invitees     InviteeCounts    `json:"invitees"`
	Milestone    MilestoneSummary `json:"milestone"`
	PointsTotals map[string]int64 `json:"points_totals"`
}

// MilestoneConfig is the invite milestone configuration read from the `invite`
// config scope (v11 configService->get('invite')['milestone_status'] /
// ['milestone_tiers']).
type MilestoneConfig struct {
	Status bool
	Tiers  string // JSON array of milestone tiers (v11 milestone_tiers)
}

// MilestoneConfigSource resolves the milestone config. A nil source yields the
// zero config (milestone disabled), matching the fail-closed default for an
// unwired cross-domain dependency.
type MilestoneConfigSource func() MilestoneConfig

// PointsSum returns the historical points sum for the member's given biz type
// (v11 points_log grouped SUM per biz_type, `where user_id / biz_type`). The
// integrator wires the D18 ledger store here.
type PointsSum func(ctx context.Context, userID uint32, bizType string) (int64, error)

// summaryBizTypes is the four invite-related points biz types aggregated by
// Summary, in v11 SUMMARY_POINTS_BIZ_TYPES order (the reversal skeleton is
// deliberately excluded, exactly like the PHP constant list).
var summaryBizTypes = []string{
	ledger.BizInviteRegister,
	ledger.BizInviteVisit,
	ledger.BizInviteMilestone,
	ledger.BizInviteCommission,
}

// Service implements the D08 invite-code generation/assignment and downline
// aggregation slice.
type Service struct {
	store   Store
	codegen CodeGenerator
	config  MilestoneConfigSource
	points  PointsSum
}

// Deps bundles the injectable dependencies. A nil store fails every operation;
// a nil code generator falls back to DefaultCodeGenerator; a nil milestone
// config source yields the disabled config; a nil points sum yields zero for
// every biz type.
type Deps struct {
	Codegen CodeGenerator
	Config  MilestoneConfigSource
	Points  PointsSum
}

// New returns a Service backed by the given store and dependencies.
func New(store Store, deps Deps) *Service {
	if store == nil {
		store = nilStore{}
	}
	if deps.Codegen == nil {
		deps.Codegen = DefaultCodeGenerator()
	}
	if deps.Config == nil {
		deps.Config = func() MilestoneConfig { return MilestoneConfig{} }
	}
	if deps.Points == nil {
		deps.Points = zeroPoints
	}
	return &Service{store: store, codegen: deps.Codegen, config: deps.Config, points: deps.Points}
}

// GenerateCode mirrors v11 generateCode: idempotent — a member that already has
// a code returns it unchanged (without touching the store); otherwise a new one
// is assigned and returned. The idempotency is also enforced at the store level
// by AssignCode's conditional update, so a stale empty-code view still converges
// to the stored code under concurrency.
func (s *Service) GenerateCode(ctx context.Context, u User) (string, error) {
	if u.InviteCode != "" {
		return u.InviteCode, nil
	}
	return s.AssignCode(ctx, u.ID)
}

// AssignCode mirrors v11 assignCode: it writes an invite code to a member whose
// code is still empty, using a conditional update gated on affected_rows===1.
// The loop (up to maxAttempts):
//
//  1. draw a candidate from the generator;
//  2. skip it if any member already stores it (v11 `where invite_code=candidate`
//     count > 0);
//  3. otherwise conditionally write `WHERE id=? AND invite_code = ""`; affected===1
//     means this request won the race and returns the candidate;
//  4. affected===0 means either the member's code was written by a concurrent
//     request (read it back and return it — idempotent) or the candidate was
//     taken by another member in the tiny check-write gap (retry with a new
//     candidate).
//
// A member row that does not exist never matches the conditional update, so the
// loop exhausts and returns ErrRetriesExhausted, mirroring v11's RuntimeException.
func (s *Service) AssignCode(ctx context.Context, userID uint32) (string, error) {
	for attempt := 0; attempt < maxAttempts; attempt++ {
		candidate := s.codegen()

		taken, err := s.store.CodeTaken(ctx, candidate)
		if err != nil {
			return "", err
		}
		if taken {
			continue
		}

		affected, err := s.store.AssignIfEmpty(ctx, userID, candidate)
		if err != nil {
			return "", err
		}
		if affected == 1 {
			return candidate, nil
		}

		current, exists, err := s.store.CurrentCode(ctx, userID)
		if err != nil {
			return "", err
		}
		if exists && current != "" {
			return current, nil
		}
	}

	return "", ErrRetriesExhausted
}

// ListInvitees mirrors v11 listInvitees: it returns the page of the member's
// downline at the given level (1/2/3 → pid/pid_2/pid_3), restricted to the
// public id/nick_name/created_at fields. A level outside 1..3 returns
// ErrValidationFailed; page/per_page default to 1 and 20.
func (s *Service) ListInvitees(ctx context.Context, userID uint32, q ListQuery) (InviteePage, error) {
	if q.Level < 1 || q.Level > 3 {
		return InviteePage{}, ErrValidationFailed
	}

	page := q.Page
	if page <= 0 {
		page = 1
	}
	perPage := q.PerPage
	if perPage <= 0 {
		perPage = 20
	}

	total, err := s.store.CountDownline(ctx, userID, q.Level)
	if err != nil {
		return InviteePage{}, err
	}

	offset := (page - 1) * perPage
	items, err := s.store.ListDownline(ctx, userID, q.Level, offset, perPage)
	if err != nil {
		return InviteePage{}, err
	}

	return InviteePage{
		Items:   items,
		Total:   total,
		Page:    page,
		PerPage: perPage,
	}, nil
}

// Summary mirrors v11 summary: a read-only aggregation of the member's invite
// code, the per-level downline counts, the milestone status and next tier, and
// the four invite points totals. It writes nothing and awards nothing.
func (s *Service) Summary(ctx context.Context, u User) (InviteSummary, error) {
	level1, err := s.store.CountDownline(ctx, u.ID, 1)
	if err != nil {
		return InviteSummary{}, err
	}
	level2, err := s.store.CountDownline(ctx, u.ID, 2)
	if err != nil {
		return InviteSummary{}, err
	}
	level3, err := s.store.CountDownline(ctx, u.ID, 3)
	if err != nil {
		return InviteSummary{}, err
	}

	cfg := s.config()

	pointsTotals := make(map[string]int64, len(summaryBizTypes))
	for _, biz := range summaryBizTypes {
		sum, err := s.points(ctx, u.ID, biz)
		if err != nil {
			return InviteSummary{}, err
		}
		pointsTotals[biz] = sum
	}

	return InviteSummary{
		InviteCode: u.InviteCode,
		Invitees: InviteeCounts{
			Level1: level1,
			Level2: level2,
			Level3: level3,
		},
		Milestone: MilestoneSummary{
			Status:      cfg.Status,
			InviteCount: u.InviteCount,
			RewardLevel: u.InviteRewardLevel,
			NextTier:    nextMilestoneTier(cfg.Tiers, u.InviteRewardLevel, u.InviteCount),
		},
		PointsTotals: pointsTotals,
	}, nil
}

// nextMilestoneTier mirrors the v11 summary next-tier loop: the first decoded
// tier whose count is strictly above the member's reward_level becomes the next
// tier, with remaining = max(0, count - invite_count). A disabled or exhausted
// tier list yields nil. Decoding is reused from points/invite.DecodeTiers (the
// same v11 InviteMilestoneService::decodeTiers implementation).
func nextMilestoneTier(tiersJSON string, rewardLevel, inviteCount int64) *NextTier {
	for _, tier := range pointsinvite.DecodeTiers(tiersJSON) {
		if tier.Count > rewardLevel {
			remaining := tier.Count - inviteCount
			if remaining < 0 {
				remaining = 0
			}
			return &NextTier{Count: tier.Count, Remaining: remaining}
		}
	}
	return nil
}

// zeroPoints is the nil PointsSum fallback: no points totals are wired, so every
// biz type sums to zero without error.
func zeroPoints(context.Context, uint32, string) (int64, error) { return 0, nil }
