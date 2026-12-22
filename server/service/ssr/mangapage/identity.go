package mangapage

import "context"

type Identity struct {
	UserID        int64
	GroupIDs      []int32
	Authenticated bool
}

var Guest = Identity{}

// AccessPolicy mirrors v11 UserAccessService::isAllowed/isPointsExempt +
// PopedomFilterService::hiddenTypeIds.
type AccessPolicy interface {
	AllowList(ctx context.Context, identity Identity, typeID int32) (bool, error)
	AllowRead(ctx context.Context, identity Identity, typeID int32) (bool, error)
	IsPointsExempt(ctx context.Context, identity Identity) (bool, error)
	HiddenTypeIDs(ctx context.Context, identity Identity) ([]int32, error)
}

// PasswordUnlock reports whether identity unlocked the manga's password.
type PasswordUnlock interface {
	IsUnlocked(ctx context.Context, mangaID int32, identity Identity) (bool, error)
}

// PurchaseCheck reports the points-unlock state of one chapter.
type PurchaseCheck interface {
	IsPurchased(ctx context.Context, identity Identity, mangaID int32, sid, nid int) (bool, error)
}
