package tags

import (
	"context"

	"gorm.io/gorm"

	tagssvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tags"
)

// serviceLister adapts the tag service's List ([]Tag, int) to the adapter's
// TagPage read boundary. It is the production TagLister: the tag service's
// GORM store implements Lister, so *tagssvc.Service.List is the single source
// of the paginated dictionary read.
type serviceLister struct {
	svc *tagssvc.Service
}

func (l serviceLister) List(ctx context.Context, page, perPage int) (TagPage, error) {
	items, total, err := l.svc.List(ctx, page, perPage)
	if err != nil {
		return TagPage{}, err
	}
	return TagPage{Items: items, Total: total}, nil
}

// NewProductionTagsApi wires the /admin/tags slice against the real MySQL
// `tag` / `content_tag` tables (tagssvc.NewGormStore, which backs Store +
// SyncStore + Lister). resolver is the JWT+Casbin-backed ActorResolver the
// integrator supplies.
//
// The slug transliteration hook (v11 Pinyin::slug) is left unwired (nil) until
// the integrator supplies it; tagssvc.New falls back to a hash slug for names
// that do not transliterate.
//
// This package does NOT mount the router or register the tag.* Casbin points —
// that global wiring stays with W07 (InitTagsRouter + the permission catalog).
func NewProductionTagsApi(db *gorm.DB, resolver ActorResolver) *TagsApi {
	svc := tagssvc.New(tagssvc.NewGormStore(db), nil)
	return NewTagsApi(serviceLister{svc: svc}, svc, resolver)
}
