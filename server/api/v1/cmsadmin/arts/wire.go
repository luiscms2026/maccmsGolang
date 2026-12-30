package arts

import (
	"context"
	"strings"

	"gorm.io/gorm"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/art"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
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
	svc := art.NewService(
		art.NewGormStore(db),
		art.WithTypeLookup(art.NewTypeLookup(db)),
		art.WithTagResolver(art.NewTagResolver(db)),
		art.WithClassResolver(art.NewClassResolver(db)),
		art.WithTagNames(art.NewTagNames(db)),
		art.WithClassNames(art.NewClassNames(db)),
		art.WithInvalidator(invalidator),
	)
	recycle := content.New(content.NewGormStore(db), content.WithInvalidator(invalidator))
	return NewArtsApi(svc, recycle, resolver)
}

func (api *ArtsApi) CreateFromSheet(ctx context.Context, row content.SheetRow) error {
	input := art.Input{Name: &row.Name, TypeID: &row.TypeID, GroupID: row.Number("group_id"),
		Sub:          row.Text("sub"),
		En:           row.Text("en"),
		Letter:       row.Text("letter"),
		Color:        row.Text("color"),
		SourceName:   row.Text("source_name"),
		Author:       row.Text("author"),
		Pic:          row.Text("pic"),
		PicThumb:     row.Text("pic_thumb"),
		PicSlide:     row.Text("pic_slide"),
		Blurb:        row.Text("blurb"),
		Remarks:      row.Text("remarks"),
		JumpURL:      row.Text("jump_url"),
		Tpl:          row.Text("tpl"),
		Level:        row.Small("level"),
		IsLocked:     row.Small("is_locked"),
		Points:       row.Number("points"),
		PointsDetail: row.Number("points_detail"),
		Status:       row.Small("status"),
		Pwd:          row.Text("pwd"),
		PwdURL:       row.Text("pwd_url")}
	if row.ID != 0 {
		previous, err := api.arts.Detail(ctx, row.ID)
		if err != nil {
			return err
		}
		if previous.RecycledAt != nil {
			return content.ErrSheet
		}
		input.Tags = previous.Tags
		input.Classes = previous.Classes
		for _, page := range previous.Pages {
			input.Pages = append(input.Pages, art.PageInput{Title: page.Title, Note: page.Note, Content: page.Content})
		}
	}
	groups := map[string][]string{}
	pageCount := 1
	for _, key := range []string{"title", "note", "content"} {
		if value := row.Text(key); value != nil {
			groups[key] = strings.Split(*value, "$$")
			pageCount = max(pageCount, len(groups[key]))
		}
	}
	if len(groups) < 3 {
		pageCount = max(pageCount, len(input.Pages))
	}
	if pageCount > 500 {
		return content.ErrSheet
	}
	pages := make([]art.PageInput, pageCount)
	copy(pages, input.Pages)
	for index := range pages {
		for key, segments := range groups {
			value := ""
			if index < len(segments) {
				value = segments[index]
			}
			switch key {
			case "title":
				pages[index].Title = value
			case "note":
				pages[index].Note = value
			case "content":
				pages[index].Content = value
			}
		}
	}
	input.Pages = pages
	if row.ID != 0 {
		_, err := api.arts.Update(ctx, row.ID, input)
		return err
	}
	_, err := api.arts.Create(ctx, input)
	return err
}
