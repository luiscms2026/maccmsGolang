package topics

import (
	"context"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"

	"gorm.io/gorm"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/topic"
)

// writeInvalidator is the structural join of topic.WriteInvalidator and
// content.WriteInvalidator (the two carry the same method set).
type writeInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// NewProductionTopicsApi wires the /admin/topics slice against the real MySQL
// tables — never the in-memory stores:
//
//   - topic CRUD (List/Detail/Create/Update) → topic.NewGormStore(db) with the
//     real vod/art relation-existence hook (topic.NewRelationExists), the tag
//     name↔id resolver (topic.NewTagResolver) and the tag-name reader
//     (topic.NewTagNames);
//   - recycle/restore/delete → content.New(content.NewGormStore(db)), the real
//     six-table recycle-bin GORM adapter.
//
// resolver is the JWT+Casbin-backed ActorResolver the integrator supplies
// (passed through unchanged). invalidator is the write-after cache/index sink
// (Valkey bumpDomain + page-cache invalidator + Meili mid=3 sync); nil is a
// no-op (待联调).
//
// The en pinyin fallback uses the default ASCII-only transliteration and the
// HTML sanitizer hook is left unwired (content stored as submitted) until the
// integrator wires topic.WithPinyin / topic.WithPurify.
//
// This package does NOT mount the router or register the topic.* Casbin points —
// that global wiring stays with W07 (InitTopicsRouter + the permission catalog).
func NewProductionTopicsApi(db *gorm.DB, resolver ActorResolver, invalidator writeInvalidator) *TopicsApi {
	manager := topic.NewManagerWith(
		topic.NewGormStore(db),
		nil,
		topic.WithRelationExists(topic.NewRelationExists(db)),
		topic.WithTagResolver(topic.NewTagResolver(db)),
		topic.WithTagNames(topic.NewTagNames(db)),
		topic.WithPinyin(taxonomy.DefaultPinyin),
		topic.WithPurify(imageurl.Purify),
		topic.WithInvalidator(invalidator),
	)
	recycle := content.New(content.NewGormStore(db), content.WithInvalidator(invalidator))
	return NewTopicsApi(manager, recycle, resolver)
}
