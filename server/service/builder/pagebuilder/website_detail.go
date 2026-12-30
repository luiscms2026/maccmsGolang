package pagebuilder

import (
	"io"

	websitedetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-website_detail-template-twig"
)

// This file is the pagebuilder runtime entry for the website_detail component
// (PB39). website_detail is a detail block (palette: false) placed by the
// scaffold for website detail pages; it reads the current website object
// (obj.*) and delegates the logo/type/visit URL resolution to the SSR bridge.
// This entry bridges the JSON-shaped block ({"component":"website_detail",
// "props":{show_intro}}) to the typed websitedetail component and passes the
// resolved runtime context as runtime values.

// WebsiteDetailRuntime carries the resolved runtime context and SSR resolvers
// the website_detail template delegates to.
type WebsiteDetailRuntime struct {
	// Website is the current website detail object (obj.*); ID 0 renders
	// nothing.
	Website websitedetail.Website
	// HomePath is maccms.path; empty -> "/".
	HomePath string
	// WebsiteIndexURL is mac_url('website/index'); empty -> "/website".
	WebsiteIndexURL string
	// PathTpl is maccms.path_tpl (theme asset base for the map icon).
	PathTpl string
	// ImgURL resolves mac_url_img; nil returns the path unchanged.
	ImgURL func(string) string
	// TypeURL resolves mac_url_type(obj.type); nil -> empty href.
	TypeURL func(*websitedetail.WebsiteType) string
	// VisitURL resolves mac_url_website_index(obj); nil -> the bare index base.
	VisitURL func(*websitedetail.Website) string
}

// WebsiteDetailProps extracts the website_detail designer prop (show_intro)
// from a JSON-shaped block. It is the page-tree -> typed-props bridge.
func WebsiteDetailProps(block map[string]any) websitedetail.Props {
	props, _ := block["props"].(map[string]any)
	return websiteDetailPropsFromMap(props)
}

func websiteDetailPropsFromMap(props map[string]any) websitedetail.Props {
	var p websitedetail.Props
	if props == nil {
		return p
	}
	if v, ok := props["show_intro"]; ok {
		p.ShowIntro = boolPtrValue(phpBool(v))
	}
	return p
}

// RenderWebsiteDetail renders one website_detail block (JSON-shaped) into w
// using the websitedetail component. Props are read from block["props"]; rt
// supplies the resolved context and resolvers. It performs no I/O beyond
// writing to w.
func RenderWebsiteDetail(w io.Writer, block map[string]any, rt WebsiteDetailRuntime) error {
	return websitedetail.Render(w, websitedetail.Config{
		Props:           WebsiteDetailProps(block),
		Website:         rt.Website,
		HomePath:        rt.HomePath,
		WebsiteIndexURL: rt.WebsiteIndexURL,
		PathTpl:         rt.PathTpl,
		Resolvers: &websitedetail.Resolvers{
			ImgURL:   rt.ImgURL,
			TypeURL:  rt.TypeURL,
			VisitURL: rt.VisitURL,
		},
	})
}

// FindWebsiteDetailBlock returns the first website_detail block in a page tree
// across all six regions (the scaffold places it in the website detail
// content). It returns nil when the page carries no website_detail block.
func FindWebsiteDetailBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "website_detail" {
				return b
			}
		}
	}
	return nil
}

// RenderWebsiteDetailPage renders the website_detail block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// website_detail block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a website detail, not an error.
func RenderWebsiteDetailPage(w io.Writer, page map[string]any, rt WebsiteDetailRuntime) (bool, error) {
	block := FindWebsiteDetailBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderWebsiteDetail(w, block, rt)
}
