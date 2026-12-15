package access

import (
	"context"
	"time"
)

// Definitions is the group-definition source. It returns the definitions for
// the given group ids; ids with no definition are simply absent from the
// result (v11 groupDefinitions() is keyed by id, and effectiveGroups() skips
// missing ids). A GORM adapter implements it over `user_group` — possibly
// behind the Valkey `user_group` definition cache — while MemoryDefinitions
// backs tests and local dev.
type Definitions interface {
	Get(ctx context.Context, ids []uint16) (map[uint16]Group, error)
}

// EffectiveGroupProvider resolves a user's effective group ids at now.
// member/groups.Service.EffectiveGroupIDs satisfies this interface (guest → 1,
// no mapping → 2, paid groups only while vip_end_at is strictly future).
type EffectiveGroupProvider interface {
	EffectiveGroupIDs(ctx context.Context, userID uint32, now time.Time) ([]uint16, error)
}

// EffectiveGroupProviderFunc adapts a function to EffectiveGroupProvider.
type EffectiveGroupProviderFunc func(ctx context.Context, userID uint32, now time.Time) ([]uint16, error)

// EffectiveGroupIDs implements EffectiveGroupProvider.
func (f EffectiveGroupProviderFunc) EffectiveGroupIDs(ctx context.Context, userID uint32, now time.Time) ([]uint16, error) {
	return f(ctx, userID, now)
}

// Service is the content-access gate (v11 UserAccessService). It wires the pure
// Allows decision to the two injected sources: the user's effective group ids
// and the group definitions.
type Service struct {
	defs   Definitions
	groups EffectiveGroupProvider
}

// New returns a Service over the given sources.
func New(defs Definitions, groups EffectiveGroupProvider) *Service {
	return &Service{defs: defs, groups: groups}
}

// IsAllowed reports whether userID may perform action on typeID. It mirrors
// v11 UserAccessService::groupAllows — the group-definition decision. The
// member-system on/off switch (`user.status`) that v11's isAllowed() checks
// first is intentionally not part of this slice: it is a single config lookup
// (`configService.get('user')['status'] ?? true`) the HTTP/config owner wraps
// around this call, short-circuiting the whole gate to true when disabled.
//
// now is the instant at which paid-group VIP expiry is evaluated; it is passed
// through to the EffectiveGroupProvider (see member/vip.IsActive for the
// second-precision, strictly-future boundary). Callers may omit it to evaluate
// at the current wall clock, matching the four-argument contract signature in
// domains/08-member.md §F while still allowing deterministic tests. The action
// is validated first, before either source is touched, mirroring v11 throwing
// InvalidArgumentException before any read.
func (s *Service) IsAllowed(ctx context.Context, userID uint32, typeID int, action string, at ...time.Time) (bool, error) {
	if _, ok := actionColumn(action); !ok {
		return false, ErrUnknownAction
	}

	now := time.Now()
	if len(at) > 0 {
		now = at[0]
	}

	ids, err := s.groups.EffectiveGroupIDs(ctx, userID, now)
	if err != nil {
		return false, err
	}

	defs, err := s.defs.Get(ctx, ids)
	if err != nil {
		return false, err
	}

	return Allows(ids, defs, typeID, action)
}
