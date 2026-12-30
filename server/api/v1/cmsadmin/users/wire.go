package users

import (
	"gorm.io/gorm"

	memberadmin "github.com/flipped-aurora/gin-vue-admin/server/service/member/admin"
)

// ProductionDeps bundles the side-effect dependencies the member/admin service
// needs in production (token invalidation, invite-code assignment, the clock).
// The integrator wires the real TokenInvalidator / InviteCodeAssigner from the
// member slices; nil falls back to the service's safe defaults (fail-closed
// token invalidation, no-op invite assignment).
type ProductionDeps struct {
	Tokens memberadmin.TokenInvalidator
	Invite memberadmin.InviteCodeAssigner
}

// NewProductionUsersApi wires the /admin/users slice against the real MySQL
// `user` / `user_group` / `user_group_map` tables (memberadmin.NewGormStore).
// resolver is the JWT+Casbin-backed ActorResolver the integrator supplies.
// deps are the production token-invalidator / invite assigner; pass
// ProductionDeps{} to use the service's safe defaults.
//
// This package does NOT mount the router or register the user.* Casbin points —
// that global wiring stays with W07 (InitUsersRouter + memberadmin.
// PermissionPoints()).
func NewProductionUsersApi(db *gorm.DB, resolver ActorResolver, deps ProductionDeps) *UsersApi {
	svc := memberadmin.New(memberadmin.NewGormStore(db), memberadmin.Deps{
		Tokens: deps.Tokens,
		Invite: deps.Invite,
	})
	return NewUsersApi(svc, resolver)
}
