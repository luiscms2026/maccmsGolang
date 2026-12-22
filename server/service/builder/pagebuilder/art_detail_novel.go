package pagebuilder

import (
	"io"

	artdetailnoveltemplate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-art_detail_novel-template-twig"
)

// This file is the pagebuilder runtime entry for the art_detail_novel
// component (PB29). art_detail_novel is a detail block (palette: false) — the
// cinema-hero novel variant of art_detail — that reads the current article
// object (obj.*) and the chapter list, and delegates the URL/cover resolution
// to the SSR bridge. This entry bridges the JSON-shaped block
// ({"component":"art_detail_novel","props":{show_toc,show_intro}}) to the typed
// artdetailnoveltemplate component (Resolve + Render) and passes the resolved
// runtime context as runtime values.

// ArtDetailNovelRuntime carries the resolved runtime context and SSR bridges
// the art_detail_novel template delegates to.
type ArtDetailNovelRuntime struct {
	// Art is the current article detail object (obj.*); ArtID 0 renders nothing.
	Art artdetailnoveltemplate.Art
	// Ads carries the four already-rendered theme_ads slots (icon1/all/art_w/
	// banner1).
	Ads artdetailnoveltemplate.Ads
	// ReadURL resolves mac_url('art/read', {id,page}); nil uses the default
	// "/art/{id}/{page}".
	ReadURL func(id, page int) string
	// CoverURL resolves mac_url_img(art_pic); nil returns the trimmed path.
	CoverURL func(pic string) string
}

// ArtDetailNovelProps extracts the art_detail_novel designer props (show_toc /
// show_intro) from a JSON-shaped block. It is the page-tree -> typed-props
// bridge; values are coerced with the sanitizer's PHP-cast semantics.
func ArtDetailNovelProps(block map[string]any) artdetailnoveltemplate.Props {
	props, _ := block["props"].(map[string]any)
	return artDetailNovelPropsFromMap(props)
}

func artDetailNovelPropsFromMap(props map[string]any) artdetailnoveltemplate.Props {
	var p artdetailnoveltemplate.Props
	if props == nil {
		return p
	}
	if v, ok := props["show_toc"]; ok {
		p.ShowToc = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_intro"]; ok {
		p.ShowIntro = boolPtrValue(phpBool(v))
	}
	return p
}

// RenderArtDetailNovel renders one art_detail_novel block (JSON-shaped) into w
// using the artdetailnoveltemplate component (Resolve + Render). Props are read
// from block["props"]; rt supplies the resolved context. It performs no I/O
// beyond writing to w.
func RenderArtDetailNovel(w io.Writer, block map[string]any, rt ArtDetailNovelRuntime) error {
	cfg := artdetailnoveltemplate.Config{
		Props: ArtDetailNovelProps(block),
		Art:   rt.Art,
		Ads:   rt.Ads,
		Resolvers: artdetailnoveltemplate.Resolvers{
			ReadURL:  rt.ReadURL,
			CoverURL: rt.CoverURL,
		},
	}
	return artdetailnoveltemplate.Render(w, artdetailnoveltemplate.Resolve(cfg))
}

// FindArtDetailNovelBlock returns the first art_detail_novel block in a page
// tree across all six regions. It returns nil when the page carries no
// art_detail_novel block.
func FindArtDetailNovelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "art_detail_novel" {
				return b
			}
		}
	}
	return nil
}

// RenderArtDetailNovelPage renders the art_detail_novel block of a page tree
// (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried an art_detail_novel block; false means nothing was written (and err
// is nil), which is a valid outcome for pages without a novel detail, not an
// error.
func RenderArtDetailNovelPage(w io.Writer, page map[string]any, rt ArtDetailNovelRuntime) (bool, error) {
	block := FindArtDetailNovelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderArtDetailNovel(w, block, rt)
}
