package artpage

import "context"

// Identity is the trusted request identity the article read path needs. It is
// resolved by the internal-page listener (W07 wiring) from the request's user
// context — never fabricated here. A zero UserID means a guest; ClientIP is the
// forwarded remote address used to key guest password/purchase unlock evidence.
type Identity struct {
	UserID        int64
	GroupIDs      []int32
	Authenticated bool
	ClientIP      string
}

// Guest is the anonymous identity used when a request carries no member token.
var Guest = Identity{}

// AccessPolicy is the member-group boundary the article list/read paths
// consult before reading and projecting content. It is the D08 member domain's
// responsibility (v11 UserAccessService::isAllowed / isPointsExempt /
// PopedomFilterService). A nil AccessPolicy means "permission is not wired" and
// the affected reads refuse with ErrDependencyUnavailable — never a default
// allow.
type AccessPolicy interface {
	// AllowList reports whether identity may view the list of a type_id
	// (v11 isAllowed(userId, typeId, 'list')), enforced only for an explicit
	// type_id filter.
	AllowList(ctx context.Context, identity Identity, typeID int32) (bool, error)
	// AllowRead reports whether identity may read the article body of a
	// type_id (v11 isAllowed(userId, typeId, 'play') — popedom column 3 is
	// "read" for articles).
	AllowRead(ctx context.Context, identity Identity, typeID int32) (bool, error)
	// IsPointsExempt reports whether identity's effective group is points
	// exempt (v11 UserAccessService::isPointsExempt).
	IsPointsExempt(ctx context.Context, identity Identity) (bool, error)
	// HiddenTypeIDs returns the type ids hidden from identity by the
	// content_list popedom_filter (v11 PopedomFilterService::hiddenTypeIds).
	HiddenTypeIDs(ctx context.Context, identity Identity) ([]int32, error)
}

// PasswordUnlock reports whether identity has unlocked the article's password
// (v11 PasswordUnlockService::isUnlocked for mid=art, dimension=view). A nil
// boundary is fail-closed: an article with a password is treated as locked.
type PasswordUnlock interface {
	IsUnlocked(ctx context.Context, artID int32, identity Identity) (bool, error)
}

// PurchaseCheck reports the points-unlock state of one article page for
// identity (v11 ContentUnlockService::isUnlocked). A nil boundary is
// fail-closed: a chargeable article is treated as not purchased.
type PurchaseCheck interface {
	// IsPurchased reports whether identity has purchased page of the article
	// (page >= 1; whole-content pricing ignores page).
	IsPurchased(ctx context.Context, identity Identity, artID int32, page int) (bool, error)
}
