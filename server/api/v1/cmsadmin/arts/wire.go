package arts

import (
	"context"

	"gorm.io/gorm"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/art"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
)

// writeInvalidator is the structural join of art.WriteInvalidator and
// content.WriteInvalidator (the two carry the same method set), so one concrete
// adapter satisfies both without a shim.
type writeInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// NewProductionArtsApi wires the /admin/arts slice against the real MySQL
// tables — never the in-memory stores:
//
//   - art CRUD (List/Detail/Create/Update) → art.NewGormStore(db) with the real
//     `type` lookup (art.NewTypeLookup), the tag/class name↔id resolvers
//     (art.NewTagResolver / art.NewClassResolver) and the tag/class name readers
//     (art.NewTagNames / art.NewClassNames);
//   - recycle/restore/delete → content.New(content.NewGormStore(db)), the real
//     six-table recycle-bin GORM adapter.
//
// resolver is the JWT+Casbin-backed ActorResolver the integrator supplies
// (passed through unchanged). invalidator is the write-after cache/index sink
// (Valkey bumpDomain + page-cache invalidator + Meili mid=2 sync); nil is a
// no-op (待联调).
//
// The en pinyin fallback uses the default ASCII-only transliteration (no Go
// pinyin table yet) and the HTML sanitizer hook is left unwired (content is
// stored as submitted) until the integrator wires art.WithPinyin /
// art.WithPurify.
//
// This package does NOT mount the router or register the art.* Casbin points —
// that global wiring stays with W07 (InitArtsRouter + the permission catalog).
func NewProductionArtsApi(db *gorm.DB, resolver ActorResolver, invalidator writeInvalidator) *ArtsApi {
	// v11 ArtService.php:600-601 stores content as sanitize + imgSrcToMac(…,
	// upload.protocol). Load the current protocol once at wiring time.
	protocol := loadUploadProtocol(db)
	svc := art.NewService(
		art.NewGormStore(db),
		art.WithTypeLookup(art.NewTypeLookup(db)),
		art.WithTagResolver(art.NewTagResolver(db)),
		art.WithClassResolver(art.NewClassResolver(db)),
		art.WithTagNames(art.NewTagNames(db)),
		art.WithClassNames(art.NewClassNames(db)),
		art.WithPinyin(func(name string, maxLen int) string { return taxonomy.Pinyin(name, taxonomy.PinyinTable(), maxLen) }),
		art.WithPurify(art.PurifyContent(protocol)),
		art.WithInvalidator(invalidator),
	)
	recycle := content.New(content.NewGormStore(db), content.WithInvalidator(invalidator))
	return NewArtsApi(svc, recycle, resolver)
}

// loadUploadProtocol reads the v11 `upload` scope's protocol (http/https),
// defaulting to http (v11 ImageProtocol::fromConfig).
func loadUploadProtocol(db *gorm.DB) string {
	if db == nil {
		return "http"
	}
	var v string
	if err := db.Table("config").
		Select("value").
		Where("scope = ? AND name = ?", "upload", "protocol").
		Scan(&v).Error; err != nil || v == "" {
		return "http"
	}
	if v == "https" {
		return "https"
	}
	return "http"
}
