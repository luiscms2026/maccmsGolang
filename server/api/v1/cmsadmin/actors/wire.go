package actors

import (
	"context"

	"gorm.io/gorm"

	actorsvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/actor"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
)

// writeInvalidator is the structural join of actorsvc.WriteInvalidator and
// content.WriteInvalidator: the two package-local interfaces carry the same
// method set, so a single concrete adapter (the integrator's Valkey bumper +
// page-cache invalidator + Meili sync sink) satisfies both without an adapter
// shim. Keeping it local here lets the factory accept one injectable sink and
// hand it to both the actor manager (create/update) and the shared recycle-bin
// service (recycle/restore/delete).
type writeInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// NewProductionActorsApi wires the /admin/actors slice against the real MySQL
// tables — never the in-memory stores:
//
//   - actor CRUD (List/Detail/Create/Update) → actorsvc.NewGormStore(db) with
//     the real `type` table lookup (actorsvc.NewTypeLookup(db));
//   - recycle/restore/delete → content.New(content.NewGormStore(db)), the real
//     six-table recycle-bin GORM adapter (all-or-nothing PurgeRecycled with the
//     per-entity related-row cleanup).
//
// resolver is the JWT+Casbin-backed ActorResolver the integrator supplies; it is
// passed through unchanged, so the coarse actor.read/create/update/delete
// permission gate (401/403) is identical to the tested path. invalidator is the
// write-after cache/index invalidation sink (Valkey bumpDomain + page-cache
// invalidator + Meili mid=8 sync); nil is a no-op (待联调) and never downgrades
// the write path.
//
// The en pinyin fallback and content sanitizer hooks are intentionally left
// unwired here (no Go pinyin table / HtmlSanitizer yet): en stays empty for a
// non-ASCII name and content is stored as submitted until the integrator wires
// actorsvc.WithPinyin / actorsvc.WithPurify.
//
// This package does NOT mount the router or register the actor.* Casbin points —
// that global wiring stays with W07 (InitActorsRouter + the permission catalog).
func NewProductionActorsApi(db *gorm.DB, resolver ActorResolver, invalidator writeInvalidator) *ActorsApi {
	manager := actorsvc.NewManager(
		actorsvc.NewGormStore(db),
		actorsvc.WithTypes(actorsvc.NewTypeLookup(db)),
		actorsvc.WithInvalidator(invalidator),
	)
	recycle := content.New(content.NewGormStore(db), content.WithInvalidator(invalidator))
	return NewActorsApi(manager, recycle, resolver)
}
