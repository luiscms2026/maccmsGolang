package pagebuilder

import (
	"io"

	novelhomedock "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_home_dock-template-twig"
)

// This file is the pagebuilder runtime entry for the novel_home_dock component
// (PB55). novel_home_dock is a list block (no designer props) that renders the
// novel home quick-entry dock. This entry bridges the JSON-shaped block
// ({"component":"novel_home_dock"}) to the typed novelhomedock component and
// passes the resolved 分类 href resolver as a runtime value.

// NovelHomeDockRuntime carries the resolved 分类 href resolver.
type NovelHomeDockRuntime struct {
	// CatURL is the resolved 分类 href (mac_top_types → mac_url_type / mac_url).
	CatURL func() string
}

// NovelHomeDockProps returns the (empty) novel_home_dock props. novel_home_dock
// has no designer props, so the block props map is ignored.
func NovelHomeDockProps(block map[string]any) novelhomedock.Props {
	return novelhomedock.DefaultProps()
}

// RenderNovelHomeDock renders one novel_home_dock block (JSON-shaped) into w
// using the novelhomedock component. rt supplies the resolved 分类 href.
func RenderNovelHomeDock(w io.Writer, block map[string]any, rt NovelHomeDockRuntime) error {
	return novelhomedock.Render(w, novelhomedock.Config{
		Props:     NovelHomeDockProps(block),
		Resolvers: &novelhomedock.Resolvers{CatURL: rt.CatURL},
	})
}

// FindNovelHomeDockBlock returns the first novel_home_dock block in a page tree
// across all six regions.
func FindNovelHomeDockBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "novel_home_dock" {
				return b
			}
		}
	}
	return nil
}

// RenderNovelHomeDockPage renders the novel_home_dock block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderNovelHomeDockPage(w io.Writer, page map[string]any, rt NovelHomeDockRuntime) (bool, error) {
	block := FindNovelHomeDockBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderNovelHomeDock(w, block, rt)
}
