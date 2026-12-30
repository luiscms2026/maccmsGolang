package pagebuilder

import (
	"io"

	contentfeed "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-content_feed-template-twig"
)

// This file is the pagebuilder runtime entry for the content_feed component
// (PB24). content_feed is a list dispatcher block (kind content) that delegates
// the actual list markup to a bind-specific list component (vod_list/manga_list/
// art_list/…) and optionally wraps it in the "换一换" refresh container. This
// entry bridges the JSON-shaped block ({"component":"content_feed","props":
// {bind,title,render,num,type,by,order,paging,pageurl,relation,refresh,card,
// ratio}}) to the typed contentfeed component and passes the resolved current
// category id + the delegated list renderer + the cover resolver as runtime
// values.

// ContentFeedRuntime carries the resolved runtime context (current category id)
// and the shared SSR resolvers the content_feed template delegates to.
type ContentFeedRuntime struct {
	// CurTypeID is the current category id (obj.type_id / type.id), the
	// "current" fallback for the type-id resolution.
	CurTypeID int
	// Child renders the bind-specific list body; nil renders an empty body.
	Child contentfeed.ChildRenderer
	// TypeCover resolves mac_type_cover(type_id); nil means no data-type-cover.
	TypeCover func(typeID int) *contentfeed.Cover
}

// ContentFeedProps extracts the content_feed designer props from a JSON-shaped
// block. It is the page-tree -> typed-props bridge; strings/booleans/numbers
// are coerced with the sanitizer's PHP-cast semantics and the type prop is kept
// raw (an int category id or the string "current"). The enum/num fields are left
// verbatim: the component's render applies Normalize (empty/unknown values fall
// back to defaults).
func ContentFeedProps(block map[string]any) contentfeed.Props {
	props, _ := block["props"].(map[string]any)
	return contentFeedPropsFromMap(props)
}

func contentFeedPropsFromMap(props map[string]any) contentfeed.Props {
	var p contentfeed.Props
	if props == nil {
		return p
	}
	if v, ok := props["bind"]; ok {
		p.Bind = stringOf(v)
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["render"]; ok {
		p.Render = stringOf(v)
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["type"]; ok {
		p.Type = v // raw: int / float64 / "current"
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	if v, ok := props["order"]; ok {
		p.Order = stringOf(v)
	}
	if v, ok := props["paging"]; ok {
		p.Paging = phpBool(v)
	}
	if v, ok := props["pageurl"]; ok {
		p.PageURL = stringOf(v)
	}
	if v, ok := props["relation"]; ok {
		p.Relation = phpBool(v)
	}
	if v, ok := props["refresh"]; ok {
		p.Refresh = phpBool(v)
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	return p
}

// RenderContentFeed renders one content_feed block (JSON-shaped) into w using
// the contentfeed component. Props are read from block["props"]; rt supplies
// the resolved context and resolvers. It performs no I/O beyond writing to w.
func RenderContentFeed(w io.Writer, block map[string]any, rt ContentFeedRuntime) error {
	return contentfeed.Render(w, contentfeed.Config{
		Props:   ContentFeedProps(block),
		Context: contentfeed.Context{CurTypeID: rt.CurTypeID},
		Resolvers: &contentfeed.Resolvers{
			Child:     rt.Child,
			TypeCover: rt.TypeCover,
		},
	})
}

// FindContentFeedBlock returns the first content_feed block in a page tree
// across all six regions (the scaffold places it in content as the fallback
// list). It returns nil when the page carries no content_feed block.
func FindContentFeedBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "content_feed" {
				return b
			}
		}
	}
	return nil
}

// RenderContentFeedPage renders the content_feed block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// content_feed block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a content feed, not an error.
func RenderContentFeedPage(w io.Writer, page map[string]any, rt ContentFeedRuntime) (bool, error) {
	block := FindContentFeedBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderContentFeed(w, block, rt)
}
