package rolepage

import "context"

// ShowGate is the v11 content-list verification wall
// (ContentListGateService::assertAccessible + VerifyWall 'show'), consulted
// only for a "show" request — a list request carrying at least one non-paging
// filter parameter (v11 Role::index isShowRequest). A nil ShowGate means the
// wall is not wired: filtered list requests refuse with
// ErrDependencyUnavailable (fail closed), while a plain list proceeds.
type ShowGate interface {
	CheckShow(ctx context.Context, verifyToken string) error
}

// GuestHiddenTypeIDs returns the type ids hidden from an anonymous guest by the
// content_list popedom_filter (v11 PopedomFilterService::guestHiddenTypeIds).
// It is used to hide the role's owning film when that film's type is hidden
// from guests (v11 VodPublicService::cardForRole). A nil boundary means the
// popedom filter is off (no hiding).
type GuestHiddenTypeIDs func(ctx context.Context) ([]int32, error)
