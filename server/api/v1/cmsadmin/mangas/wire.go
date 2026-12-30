package mangas

import (
	"context"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"

	"gorm.io/gorm"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	mangasvc "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/manga"
)

// writeInvalidator is the structural join of mangasvc.WriteInvalidator and
// content.WriteInvalidator.
type writeInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// NewProductionMangasApi wires the /admin/mangas slice against the real MySQL
// tables — never the in-memory stores:
//
//   - manga CRUD (List/Detail/Create/Update) → mangasvc.NewGormStore(db) with
//     the real type lookup (mangasvc.NewTypeLookup), tag/class resolvers and
//     readers (mangasvc.NewTagResolver/NewClassResolver/NewTagNames/
//     NewClassNames) and the relation existence hook (NewRelationExists);
//   - recycle/restore/delete → content.New(content.NewGormStore(db)), the real
//     six-table recycle-bin GORM adapter.
//
// resolver is the JWT+Casbin-backed ActorResolver the integrator supplies.
// invalidator is the write-after cache/index sink (Valkey bumpDomain +
// page-cache invalidator + Meili mid=12 sync); nil is a no-op (待联调).
//
// The en pinyin fallback uses the default ASCII-only transliteration and the
// HTML sanitizer hook is left unwired until the integrator wires
// mangasvc.WithPinyin / mangasvc.WithPurify.
//
// This package does NOT mount the router or register the manga.* Casbin points —
// that global wiring stays with W07 (InitMangasRouter + the permission catalog).
func NewProductionMangasApi(db *gorm.DB, resolver ActorResolver, invalidator writeInvalidator) *MangasApi {
	svc := mangasvc.NewMangaServiceWith(
		mangasvc.NewGormStore(db),
		mangasvc.NewTypeLookup(db),
		mangasvc.WithTagResolver(mangasvc.NewTagResolver(db)),
		mangasvc.WithClassResolver(mangasvc.NewClassResolver(db)),
		mangasvc.WithTagNames(mangasvc.NewTagNames(db)),
		mangasvc.WithClassNames(mangasvc.NewClassNames(db)),
		mangasvc.WithRelationExists(mangasvc.NewRelationExists(db)),
		mangasvc.WithPinyin(taxonomy.DefaultPinyin),
		mangasvc.WithPurify(imageurl.Purify),
		mangasvc.WithInvalidator(invalidator),
	)
	recycle := content.New(content.NewGormStore(db), content.WithInvalidator(invalidator))
	return NewMangasApi(svc, recycle, resolver)
}

func (api *MangasApi) CreateFromSheet(ctx context.Context, row content.SheetRow) error {
	_, err := api.manga.Create(ctx, mangasvc.MangaInput{Name: &row.Name, TypeID: &row.TypeID})
	return err
}
