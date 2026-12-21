package actorpage

import "context"

// Identity is the trusted request identity the actor detail path needs. It is
// resolved by the internal-page listener (W07 wiring) from the request's user
// context — never fabricated here. A zero UserID means a guest; GroupIDs are
// the effective member-group ids the D08 member domain reports for the
// identity.
//
// The resolve.Request DTO does not yet carry a user/preview context, so the
// adapter is responsible for resolving the Identity and passing it to Detail.
// When the adapter cannot positively establish an identity (no token, no
// trusted service identity) it must not call Detail with a guessed identity —
// it must refuse the request (the same fail-closed rule this package applies to
// a missing permission gate).
type Identity struct {
	// UserID is the member user id (0 = guest).
	UserID int64
	// GroupIDs is the effective member-group id set for this identity. An
	// empty set means "no group resolved"; the permission gate decides what
	// that means (v11 resolves the guest/default group).
	GroupIDs []int32
	// Authenticated reports whether the identity came from a verified member
	// token (true) or is an anonymous guest (false).
	Authenticated bool
}

// Guest is the anonymous identity used when a request carries no member token.
var Guest = Identity{}

// AccessPolicy is the permission boundary the actor detail path consults
// before reading and projecting content. It is the D08 member domain's
// responsibility (v11 UserAccessService::isAllowed + PopedomFilterService);
// this package only declares the two decisions it needs. A nil AccessPolicy
// means "permission is not wired" and Detail refuses with
// ErrDependencyUnavailable — never a default allow.
type AccessPolicy interface {
	// AllowDetail reports whether identity may view the detail page of a
	// type_id (v11 assertPopedom(identity, type_id, 'detail') via
	// UserAccessService::isAllowed(userId, typeId, 'detail')). A denial is
	// returned as (false, nil); a real lookup failure is (false, err).
	AllowDetail(ctx context.Context, identity Identity, typeID int32) (bool, error)
	// HiddenTypeIDs returns the type ids hidden from identity by the
	// content_list popedom_filter (v11 PopedomFilterService::hiddenTypeIds).
	// It is used to filter the related-vod list and the roles' vod_name the
	// same way v11 does. A disabled filter returns an empty (or nil) slice.
	HiddenTypeIDs(ctx context.Context, identity Identity) ([]int32, error)
}

// ShowGate is the v11 content-list verification wall
// (ContentListGateService::assertAccessible + VerifyWall 'show'). It is
// consulted only for a "show" request — a list request carrying at least one
// non-paging filter parameter (v11 Actor::index() isShowRequest). The gate
// decides between allowed (nil), content_list_disabled (ErrContentListDisabled)
// and verification-required (ErrVerificationRequired). A nil ShowGate means
// the wall is not wired: filtered list requests are then refused with
// ErrDependencyUnavailable (fail closed), while a plain list request never
// reaches the gate and proceeds.
type ShowGate interface {
	// CheckShow returns nil when the filtered list request may proceed, or the
	// v11 machine error when it is refused. verifyToken is the request's
	// `verify_token` value (v11 VerifyWall::token, '' when absent).
	CheckShow(ctx context.Context, verifyToken string) error
}
