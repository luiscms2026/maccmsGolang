package role

import (
	"context"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
	actorwire "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/actor"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rolepage"
)

// showGate is the production rolepage.ShowGate adapter (v11
// ContentListGateService::assertAccessible + VerifyChallengeService::check for
// the `show` domain).
type showGate struct {
	captcha *captcha.Service
	enabled bool
	verify  bool
}

// NewShowGate builds the production ShowGate from the captcha service and the
// content_list config (see actorwire.LoadConfig).
func NewShowGate(service *captcha.Service, cfg actorwire.Config) rolepage.ShowGate {
	return &showGate{captcha: service, enabled: cfg.ContentListEnabled, verify: cfg.ContentListVerify}
}

func (g *showGate) CheckShow(ctx context.Context, token string) error {
	if !g.enabled {
		return rolepage.ErrContentListDisabled
	}
	if !g.verify {
		return nil
	}
	if g.captcha != nil && g.captcha.Check(ctx, captcha.TypeShow, token) {
		return nil
	}
	return rolepage.ErrVerificationRequired
}

// NewGuestHiddenTypeIDs builds the guest popedom-filter hidden-type source
// (v11 PopedomFilterService::guestHiddenTypeIds): all type ids minus the guest
// group's type_rules union, only when popedomFilter is enabled. groupsSvc/defs
// come from actorwire.NewAccessService; allTypeIDs from actorwire.NewTypeIDSource.
func NewGuestHiddenTypeIDs(groupsSvc access.EffectiveGroupProvider, defs access.Definitions, popedomFilter bool, allTypeIDs func(ctx context.Context) ([]int32, error)) rolepage.GuestHiddenTypeIDs {
	return func(ctx context.Context) ([]int32, error) {
		if !popedomFilter {
			return nil, nil
		}
		effIDs, err := groupsSvc.EffectiveGroupIDs(ctx, 0, time.Now())
		if err != nil {
			return nil, err
		}
		d, err := defs.Get(ctx, effIDs)
		if err != nil {
			return nil, err
		}
		all, visible := visibleScope(d)
		if all {
			return nil, nil
		}
		allIDs, err := allTypeIDs(ctx)
		if err != nil {
			return nil, err
		}
		hidden := make([]int32, 0, len(allIDs))
		for _, tid := range allIDs {
			if !visible[int(tid)] {
				hidden = append(hidden, tid)
			}
		}
		sort.Slice(hidden, func(i, j int) bool { return hidden[i] < hidden[j] })
		return hidden, nil
	}
}

func visibleScope(defs map[uint16]access.Group) (all bool, visible map[int]bool) {
	visible = map[int]bool{}
	for _, g := range defs {
		if g.Status != 1 {
			continue
		}
		for _, k := range g.Rules {
			if k.Wildcard {
				return true, nil
			}
			visible[k.TypeID] = true
		}
	}
	return false, visible
}
