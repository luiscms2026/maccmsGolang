package pagebuilder

import (
	"html/template"
	"io"

	commentfeed "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-comment_feed-template-twig"
)

// This file is the pagebuilder runtime entry for the comment_feed component
// (PB43). comment_feed is a list block (palette: false) that renders a comment
// list (avatar + name/time + body + nested replies), paging, or an empty-state.
// This entry bridges the JSON-shaped block ({"component":"comment_feed",
// "props":{num,paging,pageurl}}) to the typed commentfeed component and passes
// the resolved context + items + resolvers as runtime values.

// CommentFeedRuntime carries the resolved runtime context and SSR resolvers the
// comment_feed template delegates to.
type CommentFeedRuntime struct {
	// Context is the runtime context (comment.pagesize + maccms.path).
	Context commentfeed.Context
	// Items is the already-fetched comment list (mac_comment).
	Items []commentfeed.Comment
	// Portrait resolves mac_get_user_portrait(user_id, name) → avatar src.
	Portrait func(userID int, name string) string
	// DateFmt mirrors date('Y-m-d H:i'); nil uses UTC.
	DateFmt func(unix int64) string
	// EmReplace mirrors mac_em_replace(content) → safe HTML.
	EmReplace func(content string) template.HTML
	// Empty renders the shared empty_state partial.
	Empty func(w io.Writer) error
	// Paging renders the shared paging partial.
	Paging func(w io.Writer) error
}

// CommentFeedProps extracts the comment_feed designer props (num / paging /
// pageurl) from a JSON-shaped block. It is the page-tree -> typed-props bridge.
func CommentFeedProps(block map[string]any) commentfeed.Props {
	props, _ := block["props"].(map[string]any)
	return commentFeedPropsFromMap(props)
}

func commentFeedPropsFromMap(props map[string]any) commentfeed.Props {
	p := commentfeed.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["paging"]; ok {
		p.Paging = phpBool(v)
	}
	if v, ok := props["pageurl"]; ok {
		p.PageURL = stringOf(v)
	}
	return p
}

// RenderCommentFeed renders one comment_feed block (JSON-shaped) into w using
// the commentfeed component. Props are read from block["props"]; rt supplies
// the resolved context, items and resolvers. It performs no I/O beyond writing
// to w.
func RenderCommentFeed(w io.Writer, block map[string]any, rt CommentFeedRuntime) error {
	return commentfeed.Render(w, commentfeed.Config{
		Props:   CommentFeedProps(block),
		Context: rt.Context,
		Items:   rt.Items,
		Resolvers: &commentfeed.Resolvers{
			Portrait:  rt.Portrait,
			DateFmt:   rt.DateFmt,
			EmReplace: rt.EmReplace,
			Empty:     rt.Empty,
			Paging:    rt.Paging,
		},
	})
}

// FindCommentFeedBlock returns the first comment_feed block in a page tree
// across all six regions. It returns nil when the page carries no comment_feed
// block.
func FindCommentFeedBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "comment_feed" {
				return b
			}
		}
	}
	return nil
}

// RenderCommentFeedPage renders the comment_feed block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// comment_feed block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a comment list, not an error.
func RenderCommentFeedPage(w io.Writer, page map[string]any, rt CommentFeedRuntime) (bool, error) {
	block := FindCommentFeedBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderCommentFeed(w, block, rt)
}
