package websites

import (
	"context"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"

	"gorm.io/gorm"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/website"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/websiterepeat"
)

// writeInvalidator is the structural join of website.WriteInvalidator and
// content.WriteInvalidator (the two carry the same method set).
type writeInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// NewProductionWebsitesApi wires the /admin/websites slice against the real
// MySQL tables — never the in-memory stores:
//
//   - website CRUD (List/Detail/Create/Update) → website.NewGormStore(db) with
//     the real tag/class name↔id resolvers (website.NewTagResolver /
//     NewClassResolver) and the tag/class name readers (NewTagNames /
//     NewClassNames);
//   - recycle/restore/delete → content.New(content.NewGormStore(db)), the real
//     six-table recycle-bin GORM adapter.
//
// resolver is the JWT+Casbin-backed ActorResolver the integrator supplies
// (passed through unchanged). invalidator is the write-after cache/index sink
// (Valkey bumpDomain + page-cache invalidator + Meili mid=11 sync); nil is a
// no-op (待联调).
//
// The en pinyin fallback uses the default ASCII-only transliteration and the
// HTML sanitizer hook is left unwired (content stored as submitted) until the
// integrator wires website.WithPinyin / website.WithPurify.
//
// This package does NOT mount the router or register the website.* Casbin
// points — that global wiring stays with W07 (InitWebsitesRouter + the
// permission catalog).
func NewProductionWebsitesApi(db *gorm.DB, resolver ActorResolver, invalidator writeInvalidator) *WebsitesApi {
	manager := website.NewManagerWith(
		website.NewGormStore(db),
		nil,
		website.WithTagResolver(website.NewTagResolver(db)),
		website.WithClassResolver(website.NewClassResolver(db)),
		website.WithTagNames(website.NewTagNames(db)),
		website.WithClassNames(website.NewClassNames(db)),
		website.WithPinyin(taxonomy.DefaultPinyin),
		website.WithPurify(imageurl.Purify),
		website.WithInvalidator(invalidator),
	)
	recycle := content.New(content.NewGormStore(db), content.WithInvalidator(invalidator))
	repeat := websiterepeat.New(websiterepeat.NewGormStore(db))
	return NewWebsitesApi(manager, recycle, repeat, resolver)
}
