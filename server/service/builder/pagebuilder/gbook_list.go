package pagebuilder

import (
	"html/template"
	"io"

	gbooklist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-gbook_list-template-twig"
)

// This file is the pagebuilder runtime entry for the gbook_list component
// (PB48). gbook_list is a list block (palette: false, palette_inject: true)
// that renders the guestbook message list. This entry bridges the JSON-shaped
// block ({"component":"gbook_list","props":{"num":20,"paging":true,"pageurl":
// "gbook/index"}}) to the typed gbooklist component and passes the resolved
// messages + total + resolvers as runtime values.

// GbookListRuntime carries the resolved runtime context and SSR resolvers the
// gbook_list template delegates to.
type GbookListRuntime struct {
	// Context is the runtime context (gbook.pagesize).
	Context gbooklist.Context
	// Items is the already-fetched message list (mac_gbook).
	Items []gbooklist.GbookItem
	// Total is res.total (0 falls back to len(Items)).
	Total int
	// ImgURL resolves mac_url_img(portrait).
	ImgURL func(portrait string) string
	// DayFmt mirrors mac_day(datetime) → safe HTML.
	DayFmt func(datetime string) template.HTML
	// Paging renders the shared paging partial.
	Paging func(w io.Writer) error
}

// GbookListProps extracts the gbook_list designer props (title / num / paging /
// pageurl) and the runtime hide_title from a JSON-shaped block. It is the
// page-tree -> typed-props bridge.
func GbookListProps(block map[string]any) gbooklist.Props {
	props, _ := block["props"].(map[string]any)
	return gbookListPropsFromMap(props)
}

func gbookListPropsFromMap(props map[string]any) gbooklist.Props {
	p := gbooklist.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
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
	if v, ok := props["hide_title"]; ok {
		p.HideTitle = phpBool(v)
	}
	return p
}

// RenderGbookList renders one gbook_list block (JSON-shaped) into w using the
// gbooklist component. Props are read from block["props"]; rt supplies the
// resolved messages, total and resolvers. It performs no I/O beyond writing to
// w.
func RenderGbookList(w io.Writer, block map[string]any, rt GbookListRuntime) error {
	return gbooklist.Render(w, gbooklist.Config{
		Props:   GbookListProps(block),
		Context: rt.Context,
		Items:   rt.Items,
		Total:   rt.Total,
		Resolvers: &gbooklist.Resolvers{
			ImgURL: rt.ImgURL,
			DayFmt: rt.DayFmt,
			Paging: rt.Paging,
		},
	})
}

// FindGbookListBlock returns the first gbook_list block in a page tree across
// all six regions. It returns nil when the page carries no gbook_list block.
func FindGbookListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "gbook_list" {
				return b
			}
		}
	}
	return nil
}

// RenderGbookListPage renders the gbook_list block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// gbook_list block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without the message list, not an error.
func RenderGbookListPage(w io.Writer, page map[string]any, rt GbookListRuntime) (bool, error) {
	block := FindGbookListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderGbookList(w, block, rt)
}
