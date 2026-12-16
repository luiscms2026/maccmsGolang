package invite

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
)

// MilestoneTier is one decoded milestone tier (v11 InviteMilestoneService::
// decodeTiers). Count is the invite_count threshold; GroupID 0 means no VIP
// grant; Duration is the tier mapped to days by upgrade.DurationDays (the
// single repo-wide mapping); Points is the one-time points award.
type MilestoneTier struct {
	Count    int64
	GroupID  int64
	Duration string
	Points   int64
}

// GrantedTier reports one actually-awarded tier (v11 applyIfEligible's granted
// element). Points / GroupID are zero unless that part was really granted this
// call — an idempotent replay of the points row is not counted again, exactly
// like v11's `if (!$pointsRecord['idempotent_replay'])`.
type GrantedTier struct {
	Count     int64
	GroupID   int64
	Duration  string
	GroupName string
	Points    int64
}

// InviteState is the inviter's invite_count and invite_reward_level read under
// a FOR UPDATE row lock (v11 applyIfEligible's `->lock(true)->find()`).
type InviteState struct {
	InviteCount int64
	RewardLevel int64
}

// MilestoneStore is the persistence boundary for the milestone slice. A GORM
// adapter implements it (the FOR UPDATE read and the trailing UPDATE over the
// user table); MemoryMilestoneStore backs tests. The caller (registration)
// owns the surrounding transaction — this slice never opens one, matching
// v11's "不自己开事务" contract.
type MilestoneStore interface {
	// InviteState returns the inviter's invite_count and invite_reward_level,
	// or found=false when the inviter does not exist.
	InviteState(ctx context.Context, inviterID int64) (InviteState, bool, error)
	// SetRewardLevel persists the highest reached tier as invite_reward_level
	// (v11 applyIfEligible's trailing UPDATE, which also stamps
	// invite_reward_at).
	SetRewardLevel(ctx context.Context, inviterID int64, level int64) error
}

// GroupGranter is the boundary to the free membership grant (v11
// GroupUpgradeService::grantFree). The integrator wires the member/trade grant
// here; a nil granter skips the VIP part of every group tier (the points part
// is still awarded). GrantFree extends vip_end_at by
// upgrade.DurationDays(duration) for groupID and ensures the user_group_map
// row, returning the group's display name for the note remark. A disabled or
// unknown group returns upgrade.ErrGroupUpgradeInvalid, which the milestone
// slice swallows (v11 only swallows group_upgrade_invalid; any other error
// propagates and rolls the caller's registration transaction back).
type GroupGranter interface {
	GrantFree(ctx context.Context, uid, groupID int64, duration string) (groupName string, err error)
}

// InviteMilestoneService implements the D18 invite-count milestone award (v11
// InviteMilestoneService::applyIfEligible). It processes every configured tier
// whose count is above the inviter's invite_reward_level and reached by
// invite_count, awarding the points (idempotency key `tier:<count>`) and, for
// group tiers, the free membership grant plus a zero-delta note row
// (`tier:<count>:vip`).
type InviteMilestoneService struct {
	store   MilestoneStore
	ledger  Ledger
	granter GroupGranter // nil → skip the VIP grant part
}

// NewMilestoneService returns an InviteMilestoneService. granter may be nil
// (points-only awards).
func NewMilestoneService(store MilestoneStore, ledger Ledger, granter GroupGranter) *InviteMilestoneService {
	return &InviteMilestoneService{store: store, ledger: ledger, granter: granter}
}

// DecodeTiers mirrors v11 InviteMilestoneService::decodeTiers: it decodes the
// milestone_tiers JSON and returns only well-shaped tiers (count/group_id
// integers, duration string, points integer), preserving order. Invalid JSON,
// a non-array top level, or an ill-shaped tier is dropped (an ill-shaped tier
// is skipped individually; invalid JSON yields an empty slice). The positive /
// ascending invariants are the config validator's job (v11
// assertInviteMilestoneTiersValid), not this decoder's.
func DecodeTiers(jsonStr string) []MilestoneTier {
	var raw []json.RawMessage
	if err := json.Unmarshal([]byte(jsonStr), &raw); err != nil {
		return nil
	}

	tiers := make([]MilestoneTier, 0, len(raw))
	for _, r := range raw {
		var t struct {
			Count    *int64  `json:"count"`
			GroupID  *int64  `json:"group_id"`
			Duration *string `json:"duration"`
			Points   *int64  `json:"points"`
		}
		if err := json.Unmarshal(r, &t); err != nil {
			continue
		}
		if t.Count == nil || t.GroupID == nil || t.Duration == nil || t.Points == nil {
			continue
		}
		tiers = append(tiers, MilestoneTier{
			Count:    *t.Count,
			GroupID:  *t.GroupID,
			Duration: *t.Duration,
			Points:   *t.Points,
		})
	}
	return tiers
}

// ApplyIfEligible mirrors v11 applyIfEligible. milestoneTiersJSON is the
// decoded-on-demand tier list; the caller (registration) has already checked
// milestone_status and supplies the configured milestone_tiers value. The
// milestone_status gate lives in the caller exactly like v11
// UserAuthService::register. It returns the tiers actually granted this call;
// a tier whose points write replayed and whose group part did not run is not
// reported (v11's granted[] only keeps tiers with a real points or group
// grant).
//
// The points award is idempotent on `tier:<count>` (the ledger's unique
// idempotency-key index is the final guard even if invite_reward_level was
// reset). The group part is swallowed only on upgrade.ErrGroupUpgradeInvalid
// (a disabled/unknown group); any other error propagates.
func (s *InviteMilestoneService) ApplyIfEligible(ctx context.Context, inviterID int64, milestoneTiersJSON string) ([]GrantedTier, error) {
	tiers := DecodeTiers(milestoneTiersJSON)
	if len(tiers) == 0 {
		return nil, nil
	}

	state, found, err := s.store.InviteState(ctx, inviterID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}

	inviteCount := state.InviteCount
	rewardLevel := state.RewardLevel
	reached := int64(-1)
	granted := make([]GrantedTier, 0)

	for _, tier := range tiers {
		if tier.Count <= rewardLevel || inviteCount < tier.Count {
			continue
		}

		gt := GrantedTier{Count: tier.Count}

		if tier.Points > 0 {
			entry, err := s.ledger.Record(ctx, inviterID, ledger.BizInviteMilestone,
				"tier:"+strconv.FormatInt(tier.Count, 10), tier.Points,
				"", "邀请满"+strconv.FormatInt(tier.Count, 10)+"人奖励")
			if err != nil {
				return nil, err
			}
			if !entry.IdempotentReplay {
				gt.Points = tier.Points
			}
		}

		if tier.GroupID > 0 && s.granter != nil {
			if err := s.grantGroupTier(ctx, inviterID, tier, &gt); err != nil {
				return nil, err
			}
		}

		if gt.Points > 0 || gt.GroupID > 0 {
			granted = append(granted, gt)
		}
		reached = tier.Count
	}

	if reached >= 0 {
		if err := s.store.SetRewardLevel(ctx, inviterID, reached); err != nil {
			return nil, err
		}
	}

	return granted, nil
}

// grantGroupTier runs the VIP part of one tier: the free grant plus the
// zero-delta note row. A disabled/unknown group (upgrade.ErrGroupUpgradeInvalid)
// is swallowed — the points part above stays granted and the caller's
// registration transaction still commits (v11's "只吞 group_upgrade_invalid").
func (s *InviteMilestoneService) grantGroupTier(ctx context.Context, inviterID int64, tier MilestoneTier, gt *GrantedTier) error {
	groupName, err := s.granter.GrantFree(ctx, inviterID, tier.GroupID, tier.Duration)
	if err != nil {
		if errors.Is(err, upgrade.ErrGroupUpgradeInvalid) {
			return nil
		}
		return err
	}
	if groupName == "" {
		groupName = "VIP"
	}
	days := upgrade.DurationDays(tier.Duration)

	if _, err := s.ledger.RecordNote(ctx, inviterID, ledger.BizInviteMilestone,
		"tier:"+strconv.FormatInt(tier.Count, 10)+":vip",
		"邀请满"+strconv.FormatInt(tier.Count, 10)+"人赠送会员："+groupName+" "+strconv.Itoa(days)+"天",
		""); err != nil {
		return err
	}

	gt.GroupID = tier.GroupID
	gt.Duration = tier.Duration
	gt.GroupName = groupName
	return nil
}
