package pagebuilder

import (
	"io"

	mangagenrenav "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-manga_genre_nav-template-twig"
)

// This file is the pagebuilder runtime entry for the manga_genre_nav component
// (PB50). manga_genre_nav is a list block (palette: false, palette_inject:
// true) that renders the manga genre capsule strip. This entry bridges the
// JSON-shaped block ({"component":"manga_genre_nav","props":{"num":16,
// "more_url":"manga/show"}}) to the typed mangagenrenav component and passes the
// resolved genre list + URL resolvers as runtime values.

// MangaGenreNavRuntime carries the resolved genre list and SSR resolvers the
// manga_genre_nav template delegates to.
type MangaGenreNavRuntime struct {
	// Items is the already-fetched genre list (mac_type child → parent).
	Items []mangagenrenav.TypeItem
	// TypeURL resolves mac_url_type(t) → pill href.
	TypeURL func(t mangagenrenav.TypeItem) string
	// AllURL is the resolved "全部" href (mac_top_types → mac_url_type/mac_url).
	AllURL func() string
}

// MangaGenreNavProps extracts the manga_genre_nav designer props (num /
// more_url) from a JSON-shaped block. It is the page-tree -> typed-props
// bridge.
func MangaGenreNavProps(block map[string]any) mangagenrenav.Props {
	props, _ := block["props"].(map[string]any)
	p := mangagenrenav.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["more_url"]; ok {
		p.MoreURL = stringOf(v)
	}
	return p
}

// RenderMangaGenreNav renders one manga_genre_nav block (JSON-shaped) into w
// using the mangagenrenav component. Props are read from block["props"]; rt
// supplies the resolved genre list and resolvers. It performs no I/O beyond
// writing to w.
func RenderMangaGenreNav(w io.Writer, block map[string]any, rt MangaGenreNavRuntime) error {
	return mangagenrenav.Render(w, mangagenrenav.Config{
		Props: MangaGenreNavProps(block),
		Items: rt.Items,
		Resolvers: &mangagenrenav.Resolvers{
			TypeURL: rt.TypeURL,
			AllURL:  rt.AllURL,
		},
	})
}

// FindMangaGenreNavBlock returns the first manga_genre_nav block in a page tree
// across all six regions. It returns nil when the page carries no
// manga_genre_nav block.
func FindMangaGenreNavBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "manga_genre_nav" {
				return b
			}
		}
	}
	return nil
}

// RenderMangaGenreNavPage renders the manga_genre_nav block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// manga_genre_nav block; false means nothing was written (and err is nil),
// which is a valid outcome for pages without the genre strip, not an error.
func RenderMangaGenreNavPage(w io.Writer, page map[string]any, rt MangaGenreNavRuntime) (bool, error) {
	block := FindMangaGenreNavBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMangaGenreNav(w, block, rt)
}
