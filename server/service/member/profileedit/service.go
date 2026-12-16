package profileedit

import (
	"context"
	"errors"
	"time"
)

// User is the minimal member view the slice reads. ID is the target row for
// updateProfile; the remaining fields are the summary source columns (v11
// summary reads vip_end_at / points / invite_code / portrait / portrait_thumb
// off the already-loaded user model).
type User struct {
	ID            uint32
	VipEndAt      *time.Time // nil = not set (column NULL)
	Points        uint32
	InviteCode    string
	Portrait      string
	PortraitThumb string
}

// Group is one member-group label in the summary (v11 ['id' => ..., 'name' => ...]).
type Group struct {
	ID   uint16 `json:"id"`
	Name string `json:"name"`
}

// SummaryOut is the GET /api/auth/me extension envelope (v11
// UserProfileService::summary).
type SummaryOut struct {
	PrimaryGroup  Group   `json:"primary_group"`
	Groups        []Group `json:"groups"`
	VipEndAt      *string `json:"vip_end_at"` // "Y-m-d H:i:s" or null
	Points        uint32  `json:"points"`
	InviteCode    string  `json:"invite_code"`
	Portrait      string  `json:"portrait"`
	PortraitThumb string  `json:"portrait_thumb"`
}

// DateTimeLayout is v11's second-precision SQL datetime layout for vip_end_at.
const DateTimeLayout = "2006-01-02 15:04:05"

// Access resolves a member's effective group ids and primary group id
// (v11 UserAccessService::effectiveGroupIds / ::primaryGroupId). The
// member/groups and member/vip packages provide the computation; this slice
// only consumes it.
type Access interface {
	EffectiveGroupIDs(ctx context.Context, userID uint32) ([]uint16, error)
	PrimaryGroupID(ctx context.Context, userID uint32) (uint16, error)
}

// GroupNames resolves the user_group names for the given ids (v11
// Db::name('user_group')->whereIn('id', $groupIds)->field(['id','name'])).
type GroupNames interface {
	Names(ctx context.Context, ids []uint16) (map[uint16]string, error)
}

// Service implements the D08 profile-edit slice: UpdateProfile (write) and
// Summary (read).
type Service struct {
	store  Store
	access Access
	groups GroupNames
}

// New returns a Service backed by the given store / access / names sources. A
// nil store fails every write; a nil access fails every summary; a nil name
// source yields empty names (groups still listed by id). The zero configuration
// is safe to construct but never grants a write or a summary.
func New(store Store, access Access, groups GroupNames) *Service {
	if store == nil {
		store = nilStore{}
	}
	if access == nil {
		access = rejectAccess{}
	}
	if groups == nil {
		groups = noGroupNames{}
	}
	return &Service{store: store, access: access, groups: groups}
}

// UpdateProfile performs a partial update of the member's profile fields. Only
// the submitted keys are written; unknown keys and format violations return
// ErrValidationFailed (validation_failed → 422). When the validated attribute
// set is empty (e.g. only a question with a blank answer) it returns nil
// without touching the store. Login `name` is never modified.
func (s *Service) UpdateProfile(ctx context.Context, u User, data map[string]any) error {
	attrs, err := buildAttributes(data)
	if err != nil {
		return err
	}
	if len(attrs) == 0 {
		return nil
	}
	return s.store.Update(ctx, u.ID, attrs)
}

// Summary aggregates the member's current info for GET /api/auth/me: primary
// group and effective groups (id/name), vip_end_at, points, invite_code and
// the read-only portrait columns. Group names are resolved for the effective
// group ids in the order Access returns them.
func (s *Service) Summary(ctx context.Context, u User) (SummaryOut, error) {
	ids, err := s.access.EffectiveGroupIDs(ctx, u.ID)
	if err != nil {
		return SummaryOut{}, err
	}
	primaryID, err := s.access.PrimaryGroupID(ctx, u.ID)
	if err != nil {
		return SummaryOut{}, err
	}
	names, err := s.groups.Names(ctx, ids)
	if err != nil {
		return SummaryOut{}, err
	}

	groups := make([]Group, 0, len(ids))
	for _, id := range ids {
		groups = append(groups, Group{ID: id, Name: names[id]})
	}

	var vipEndAt *string
	if u.VipEndAt != nil {
		formatted := u.VipEndAt.Format(DateTimeLayout)
		vipEndAt = &formatted
	}

	return SummaryOut{
		PrimaryGroup:  Group{ID: primaryID, Name: names[primaryID]},
		Groups:        groups,
		VipEndAt:      vipEndAt,
		Points:        u.Points,
		InviteCode:    u.InviteCode,
		Portrait:      u.Portrait,
		PortraitThumb: u.PortraitThumb,
	}, nil
}

// buildAttributes validates and trims the submitted fields into the attribute
// set to write, mirroring v11 UserProfileService::updateProfile in the same
// order: the unknown-key scan first, then nick_name / qq / email / phone, then
// the question/answer pair.
func buildAttributes(data map[string]any) (map[string]string, error) {
	for key := range data {
		if !allowedKey(key) {
			return nil, ErrValidationFailed
		}
	}

	attrs := make(map[string]string)

	if v, ok := data[KeyNickName]; ok {
		s, err := assertNickName(v)
		if err != nil {
			return nil, err
		}
		attrs[KeyNickName] = s
	}
	if v, ok := data[KeyQQ]; ok {
		s, err := assertDigits(v, QQMinDigits, QQMaxDigits)
		if err != nil {
			return nil, err
		}
		attrs[KeyQQ] = s
	}
	if v, ok := data[KeyEmail]; ok {
		s, err := assertEmail(v)
		if err != nil {
			return nil, err
		}
		attrs[KeyEmail] = s
	}
	if v, ok := data[KeyPhone]; ok {
		s, err := assertDigits(v, PhoneMinDigits, PhoneMaxDigits)
		if err != nil {
			return nil, err
		}
		attrs[KeyPhone] = s
	}
	if err := buildSecurityQA(data, attrs); err != nil {
		return nil, err
	}
	return attrs, nil
}

// buildSecurityQA mirrors the v11 question/answer branch of updateProfile
// (issue #820): the answer, when submitted non-empty, is required together
// with a non-empty question; a blank answer means "do not change the security
// QA" (the v10 user_info_panel always submits question + blank answer); a bare
// non-empty question with no answer field is a half submission → 422.
func buildSecurityQA(data map[string]any, attrs map[string]string) error {
	_, hasQuestion := data[KeyQuestion]
	answer, hasAnswer := data[KeyAnswer]
	if !hasQuestion && !hasAnswer {
		return nil
	}

	// v11 `$answer = $data['answer'] ?? null`: absent or JSON null → null.
	var answerTrim string
	if v, ok := answer.(string); ok {
		answerTrim = trimPHP(v)
	} else if answer != nil {
		// present, non-null, but not a string (number/array/bool) → 422.
		return ErrValidationFailed
	}

	if answerTrim != "" {
		q, err := assertSecurityText(data[KeyQuestion])
		if err != nil {
			return err
		}
		a, err := assertSecurityText(answerTrim)
		if err != nil {
			return err
		}
		attrs[KeyQuestion] = q
		attrs[KeyAnswer] = a
		return nil
	}

	// blank answer: only reject a bare non-empty question without an answer key.
	if hasQuestion && !hasAnswer {
		questionTrim := ""
		if s, ok := data[KeyQuestion].(string); ok {
			questionTrim = trimPHP(s)
		}
		if questionTrim != "" {
			return ErrValidationFailed
		}
	}
	return nil
}

func allowedKey(k string) bool {
	switch k {
	case KeyNickName, KeyQQ, KeyEmail, KeyPhone, KeyQuestion, KeyAnswer:
		return true
	}
	return false
}

var errAccessNotConfigured = errors.New("profileedit: access source not configured")

// rejectAccess is the nil-access fallback: every read fails.
type rejectAccess struct{}

func (rejectAccess) EffectiveGroupIDs(context.Context, uint32) ([]uint16, error) {
	return nil, errAccessNotConfigured
}
func (rejectAccess) PrimaryGroupID(context.Context, uint32) (uint16, error) {
	return 0, errAccessNotConfigured
}

// noGroupNames is the nil-names fallback: every group resolves to an empty name.
type noGroupNames struct{}

func (noGroupNames) Names(_ context.Context, _ []uint16) (map[uint16]string, error) {
	return map[uint16]string{}, nil
}
