package invite

import (
	"context"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// RegisterRewardService credits the inviter for an invited registration (v11
// UserAuthService::register's invite_reg_points branch: ledger invite_register,
// idempotency key `invitee:<inviteeID>`, biz_id = the invitee's id, remark
// 邀请注册奖励). The idempotency key embeds the invitee's own id — the uk_name
// unique index plus the registration transaction guarantee one invitee row can
// commit only once, so the reward is never double-consumed for the same
// registration, and two different invitees credit independently.
type RegisterRewardService struct {
	ledger Ledger
	config ConfigProvider
}

// NewRegisterRewardService returns a RegisterRewardService. A nil config
// yields the zero Config (reward disabled).
func NewRegisterRewardService(ledger Ledger, config ConfigProvider) *RegisterRewardService {
	if config == nil {
		config = defaultConfig
	}
	return &RegisterRewardService{ledger: ledger, config: config}
}

// RegisterReward credits inviterID with the configured invite_reg_points for
// the registration of inviteeID. It is a no-op when invite_reg_points <= 0
// (v11 skips record() for a 0 delta — "不送积分" produces no ledger row). The
// ledger write is idempotent on `invitee:<inviteeID>`: replaying the same
// invitee returns the committed row with Entry.IdempotentReplay=true and no
// second credit.
func (s *RegisterRewardService) RegisterReward(ctx context.Context, inviterID, inviteeID int64) (*ledger.Entry, error) {
	points := s.config().InviteRegPoints
	if points <= 0 {
		return nil, nil
	}

	return s.ledger.Record(ctx, inviterID, ledger.BizInviteRegister,
		"invitee:"+strconv.FormatInt(inviteeID, 10), points,
		strconv.FormatInt(inviteeID, 10), "邀请注册奖励")
}
