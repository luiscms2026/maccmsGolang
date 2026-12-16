// Package roles implements the D03 catalog role association-input slice: the
// validation of a role's links to its film (`vod_id`) and actor (`actor_id`).
// It mirrors v11 RoleService::resolveVodId / resolveActorId
// (app/common/service/RoleService.php:221,249).
//
// The rules reproduced here:
//
//   - vod_id is required on create (absent or null -> validation_failed) and,
//     when provided, must be a strictly positive id that hits the `vod` table
//     (otherwise role_vod_invalid). On update an absent vod_id keeps the
//     current value; a null or non-positive one is still rejected.
//   - actor_id is optional: absent keeps the current value on update and
//     defaults to 0 on create ("name-only" actor), an explicit null resets it
//     to 0, and a provided value must be strictly positive and hit the `actor`
//     table (otherwise role_actor_invalid). actor_id and the free-text
//     actor_name are independent and never derive from each other.
//
// The slice is self-contained and side-effect free. Row existence is expressed
// through the injected VodExists/ActorExists hooks so a later GORM adapter can
// plug the `vod`/`actor` tables without touching this package; a nil hook skips
// that lookup (the DB-backed check belongs to the integration layer). Tests run
// against synthetic hooks only; no database, network or real data is involved.
//
// Out of scope here and left to the integrator: the strict JSON integer form
// (rejecting 1.5 / "1e3" / "01" is the decode/validate layer's job, mirroring
// v11 ConcernsStrictIntegers), the name/en/letter/content field validation,
// the i18n write, and the cache/Meili/page-cache invalidation that wraps the
// full save path.
package roles

import (
	"context"
	"errors"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 422 responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeRoleVodInvalid   = "role_vod_invalid"
	CodeRoleActorInvalid = "role_actor_invalid"
	// CodeNotFound is the v11 not_found 404 code used by the CRUD slice for a
	// missing (or, on update, a recycled) role id.
	CodeNotFound = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("roles: validation_failed")
	ErrVodInvalid       = errors.New("roles: role_vod_invalid")
	ErrActorInvalid     = errors.New("roles: role_actor_invalid")
	ErrNotFound         = errors.New("roles: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrVodInvalid):
		return CodeRoleVodInvalid
	case errors.Is(err, ErrActorInvalid):
		return CodeRoleActorInvalid
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// State is the presence of one association-id key (vod_id / actor_id) in the
// request body. It preserves the three wire states v11 distinguishes via
// array_key_exists plus an explicit null.
type State uint8

const (
	// StateAbsent means the key was not present in the request body.
	StateAbsent State = iota
	// StateNull means the key was present with JSON null.
	StateNull
	// StateSet means the key was present with an integer value.
	StateSet
)

// ID is one association-id input. Value is meaningful only when State ==
// StateSet. The vod_id/actor_id columns are unsigned 32-bit integers
// (`signed => false`), so Value is uint32 and non-integer, negative or
// out-of-range JSON inputs are rejected at the decode/validate layer before
// reaching this boundary (mirroring the relations package's dst_id).
type ID struct {
	State State
	Value uint32
}

// Links is a resolved role -> film/actor association. ActorID == 0 means the
// role carries only a free-text actor_name ("name-only" actor).
type Links struct {
	VodID   uint32
	ActorID uint32
}

// Input is the association part of a role create/update request.
type Input struct {
	VodID   ID
	ActorID ID
}

// VodExists reports whether the `vod` table has a row with the given id. A nil
// hook skips the row-existence check; callers that own the storage step (or
// contract tests) pass nil, while the DB-backed integration layer supplies the
// real lookup.
type VodExists func(ctx context.Context, id uint32) (bool, error)

// ActorExists reports whether the `actor` table has a row with the given id.
// A nil hook skips the check (see VodExists).
type ActorExists func(ctx context.Context, id uint32) (bool, error)

// Service implements the D03 role association-input slice.
type Service struct {
	vodExists   VodExists
	actorExists ActorExists
}

// New returns a Service backed by the given existence hooks. Either hook may be
// nil to skip its lookup until the DB adapter is wired.
func New(vodExists VodExists, actorExists ActorExists) *Service {
	return &Service{vodExists: vodExists, actorExists: actorExists}
}

// Resolve validates and resolves both links in v11 order: vod_id first, then
// actor_id (RoleService::persist resolves vod_id before actor_id). existing is
// nil for create and the current row for update; an update whose field keeps
// the current value needs it. On failure it returns the offending error and no
// resolved values.
func (s *Service) Resolve(ctx context.Context, in Input, existing *Links) (Links, error) {
	vodID, err := s.ResolveVodID(ctx, in.VodID, existing)
	if err != nil {
		return Links{}, err
	}
	actorID, err := s.ResolveActorID(ctx, in.ActorID, existing)
	if err != nil {
		return Links{}, err
	}
	return Links{VodID: vodID, ActorID: actorID}, nil
}

// ResolveVodID implements RoleService::resolveVodId. It returns
// ErrValidationFailed for an absent key on create, for an explicit null, or for
// a non-positive value; an existing non-positive-looking id is only reachable
// through the decode layer and is rejected here as ErrValidationFailed too. An
// id that does not hit the vod table returns ErrVodInvalid.
func (s *Service) ResolveVodID(ctx context.Context, in ID, existing *Links) (uint32, error) {
	switch in.State {
	case StateAbsent:
		if existing == nil {
			return 0, ErrValidationFailed
		}
		return existing.VodID, nil
	case StateNull:
		return 0, ErrValidationFailed
	case StateSet:
		if in.Value == 0 {
			return 0, ErrValidationFailed
		}
		if err := checkExists(ctx, s.vodExists, in.Value, ErrVodInvalid); err != nil {
			return 0, err
		}
		return in.Value, nil
	default:
		return 0, ErrValidationFailed
	}
}

// ResolveActorID implements RoleService::resolveActorId. An absent key keeps
// the current value on update and defaults to 0 on create; an explicit null
// resets to 0; a provided value must be strictly positive and hit the actor
// table, otherwise ErrValidationFailed / ErrActorInvalid respectively.
func (s *Service) ResolveActorID(ctx context.Context, in ID, existing *Links) (uint32, error) {
	switch in.State {
	case StateAbsent:
		if existing == nil {
			return 0, nil
		}
		return existing.ActorID, nil
	case StateNull:
		return 0, nil
	case StateSet:
		if in.Value == 0 {
			return 0, ErrValidationFailed
		}
		if err := checkExists(ctx, s.actorExists, in.Value, ErrActorInvalid); err != nil {
			return 0, err
		}
		return in.Value, nil
	default:
		return 0, nil
	}
}

// checkExists runs the injected existence hook when one is wired. A nil hook
// skips the lookup (contract/pure-test mode); a false result maps to the given
// missing error, matching the v11 "row not found" branches.
func checkExists(ctx context.Context, exists func(context.Context, uint32) (bool, error), id uint32, missing error) error {
	if exists == nil {
		return nil
	}
	found, err := exists(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return missing
	}
	return nil
}
