package pagebuilder

import (
	"io"

	artdetailtemplate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-art_detail-template-twig"
)

// This file is the pagebuilder runtime entry for the art_detail component
// (PB28). art_detail is a detail block (palette: false) placed by the scaffold
// for article detail pages; it reads the current article object (obj.*), the
// chapter list, the ad slots and the breadcrumb/module context, and delegates
// the URL/cover/type-cover resolution to the SSR bridge. This entry bridges the
// JSON-shaped block ({"component":"art_detail","props":
// {show_toc,show_intro,card,ratio,show_cover}}) to the typed artdetailtemplate
// component (Resolve + Render) and passes the resolved runtime context as
// runtime values.

// ArtDetailRuntime carries the resolved runtime context and SSR bridges the
// art_detail template delegates to.
type ArtDetailRuntime struct {
	// Art is the current article detail object (obj.*); ArtID 0 renders nothing.
	Art artdetailtemplate.Art
	// Ads carries the four already-rendered theme_ads slots (icon1/all/art_w/
	// banner1).
	Ads artdetailtemplate.Ads
	// Crumb carries the breadcrumb/site context (home/art-index URL, module
	// label, path_tpl).
	Crumb artdetailtemplate.Crumb
	// ReadURL resolves mac_url('art/read', {id,page}); nil uses the default
	// "/art/{id}/{page}".
	ReadURL func(id, page int) string
	// CoverURL resolves mac_url_img(art_pic); nil returns the trimmed path.
	CoverURL func(pic string) string
	// TypeCover resolves mac_type_cover(type_id); nil means no cover config.
	TypeCover func(typeID int) *artdetailtemplate.TypeCover
}

// ArtDetailProps extracts the art_detail designer props (show_toc / show_intro
// / card / ratio / show_cover) from a JSON-shaped block. It is the page-tree ->
// typed-props bridge; values are coerced with the sanitizer's PHP-cast
// semantics and the card enum is validated.
func ArtDetailProps(block map[string]any) (artdetailtemplate.Props, error) {
	props, _ := block["props"].(map[string]any)
	return artDetailPropsFromMap(props)
}

func artDetailPropsFromMap(props map[string]any) (artdetailtemplate.Props, error) {
	var p artdetailtemplate.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["show_toc"]; ok {
		p.ShowToc = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_intro"]; ok {
		p.ShowIntro = boolPtrValue(phpBool(v))
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	if v, ok := props["show_cover"]; ok {
		p.ShowCover = boolPtrValue(phpBool(v))
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// RenderArtDetail renders one art_detail block (JSON-shaped) into w using the
// artdetailtemplate component (Resolve + Render). Props are read from
// block["props"]; rt supplies the resolved context. It performs no I/O beyond
// writing to w.
func RenderArtDetail(w io.Writer, block map[string]any, rt ArtDetailRuntime) error {
	props, err := ArtDetailProps(block)
	if err != nil {
		return err
	}
	cfg := artdetailtemplate.Config{
		Props: props,
		Art:   rt.Art,
		Ads:   rt.Ads,
		Crumb: rt.Crumb,
		Resolvers: artdetailtemplate.Resolvers{
			ReadURL:   rt.ReadURL,
			CoverURL:  rt.CoverURL,
			TypeCover: rt.TypeCover,
		},
	}
	return artdetailtemplate.Render(w, artdetailtemplate.Resolve(cfg))
}

// FindArtDetailBlock returns the first art_detail block in a page tree across
// all six regions (the scaffold places it in the article detail content). It
// returns nil when the page carries no art_detail block.
func FindArtDetailBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "art_detail" {
				return b
			}
		}
	}
	return nil
}

// RenderArtDetailPage renders the art_detail block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried an
// art_detail block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without an article detail, not an error.
func RenderArtDetailPage(w io.Writer, page map[string]any, rt ArtDetailRuntime) (bool, error) {
	block := FindArtDetailBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderArtDetail(w, block, rt)
}
