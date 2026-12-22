package websitepage

import "context"

// Identity is the trusted request identity the website detail path needs. It
// is resolved by the internal-page listener (W07 wiring); never fabricated
// here. A zero UserID means a guest.
type Identity struct {
	UserID        int64
	GroupIDs      []int32
	Authenticated bool
}

// Guest is the anonymous identity used when a request carries no member token.
var Guest = Identity{}

// AccessPolicy is the member-group detail permission boundary (v11
// UserAccessService::isAllowed(userId, typeId, 'detail')). A nil AccessPolicy
// means "permission is not wired": Detail refuses with ErrDependencyUnavailable
// — never a default allow.
type AccessPolicy interface {
	AllowDetail(ctx context.Context, identity Identity, typeID int32) (bool, error)
}

// ShowGate is the content-list verification wall (v11
// ContentListGateService::assertAccessible + VerifyWall 'show'), consulted only
// for a filtered ("show") list request. A nil ShowGate means the wall is not
// wired: filtered list requests refuse with ErrDependencyUnavailable.
type ShowGate interface {
	CheckShow(ctx context.Context, verifyToken string) error
}
