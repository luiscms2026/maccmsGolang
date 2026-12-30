package roles

import (
	"context"

	"gorm.io/gorm"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	rolesvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/roles"
)

// writeInvalidator is the structural join of rolesvc.WriteInvalidator and
// content.WriteInvalidator (the two carry the same method set), so one concrete
// adapter satisfies both without a shim.
type writeInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// NewProductionRolesApi wires the /admin/roles slice against the real MySQL
// tables — never the in-memory stores:
//
//   - role CRUD (List/Detail/Create/Update) → rolesvc.NewGormStore(db) with the
//     real vod/actor existence hooks (rolesvc.NewVodExists / NewActorExists);
//   - recycle/restore/delete → content.New(content.NewGormStore(db)), the real
//     six-table recycle-bin GORM adapter.
//
// resolver is the JWT+Casbin-backed ActorResolver the integrator supplies
// (passed through unchanged). invalidator is the write-after cache/index sink
// (Valkey bumpDomain + page-cache invalidator + Meili mid=9 sync); nil is a
// no-op (待联调).
//
// The en pinyin fallback uses the default ASCII-only transliteration and the
// HTML sanitizer hook is left unwired (content stored as submitted) until the
// integrator wires rolesvc.WithPinyin / rolesvc.WithPurify.
//
// This package does NOT mount the router or register the role.* Casbin points —
// that global wiring stays with W07 (InitRolesRouter + the permission catalog).
func NewProductionRolesApi(db *gorm.DB, resolver ActorResolver, invalidator writeInvalidator) *RolesApi {
	manager := rolesvc.NewManager(
		rolesvc.New(rolesvc.NewVodExists(db), rolesvc.NewActorExists(db)),
		rolesvc.NewGormStore(db),
		rolesvc.WithInvalidator(invalidator),
	)
	recycle := content.New(content.NewGormStore(db), content.WithInvalidator(invalidator))
	return NewRolesApi(manager, recycle, resolver)
}
