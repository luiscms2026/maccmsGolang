package pagebuilder

import (
	"io"

	roledetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-role_detail-template-twig"
)

// This file is the pagebuilder runtime entry for the role_detail component
// (PB35). role_detail is a detail block (palette: false) placed by the scaffold
// for role detail pages; it reads the current role object (obj.*) and the
// related-vod list, and delegates the actor links / vod cards / i18n to the SSR
// bridge. This entry bridges the JSON-shaped block ({"component":"role_detail",
// "props":{show_intro,num,vod_title,vod_title_lang}}) to the typed roledetail
// component and passes the resolved runtime context as runtime values.

// RoleDetailRuntime carries the resolved runtime context and SSR resolvers the
// role_detail template delegates to.
type RoleDetailRuntime struct {
	// Context is the current role detail object (obj.*); RoleID 0 renders
	// nothing.
	Context roledetail.Context
	// Vods is the related-vod list (mac_vod), already fetched/limited by SSR.
	Vods []any
	// Path is maccms.path (home breadcrumb href); empty -> "/".
	Path string
	// RoleIndexURL is mac_url('role/index'); empty -> "/role".
	RoleIndexURL string
	// ImgURL resolves mac_url_img; nil returns the path unchanged.
	ImgURL func(string) string
	// ActorLinks renders the clickable actor search links (mac_url_create);
	// nil degrades to the escaped actor name text.
	ActorLinks roledetail.ActorLinks
	// LangKnown reports whether the vod_title i18n key is known (mac_i18n_key).
	LangKnown func(title, lang string) bool
	// Card renders one related-vod card via the shared vod_card partial.
	Card roledetail.Card
}

// RoleDetailProps extracts the role_detail designer props (show_intro / num /
// vod_title / vod_title_lang) from a JSON-shaped block. It is the page-tree ->
// typed-props bridge; values are coerced with the sanitizer's PHP-cast
// semantics. The num field is left verbatim: the component's render coerces
// num <= 0 to the default 12.
func RoleDetailProps(block map[string]any) roledetail.Props {
	props, _ := block["props"].(map[string]any)
	return roleDetailPropsFromMap(props)
}

func roleDetailPropsFromMap(props map[string]any) roledetail.Props {
	// Start from the component defaults (ShowIntro true, Num 12, VodTitleLang
	// string_xgtj) and override the present keys — the component's contract is
	// that callers begin from DefaultProps and override.
	p := roledetail.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["show_intro"]; ok {
		p.ShowIntro = phpBool(v)
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["vod_title"]; ok {
		p.VodTitle = stringOf(v)
	}
	if v, ok := props["vod_title_lang"]; ok {
		p.VodTitleLang = stringOf(v)
	}
	return p
}

// RenderRoleDetail renders one role_detail block (JSON-shaped) into w using the
// roledetail component. Props are read from block["props"]; rt supplies the
// resolved context and resolvers. It performs no I/O beyond writing to w.
func RenderRoleDetail(w io.Writer, block map[string]any, rt RoleDetailRuntime) error {
	return roledetail.Render(w, roledetail.Config{
		Props:        RoleDetailProps(block),
		Context:      rt.Context,
		Vods:         rt.Vods,
		Path:         rt.Path,
		RoleIndexURL: rt.RoleIndexURL,
		ImgURL:       rt.ImgURL,
		ActorLinks:   rt.ActorLinks,
		LangKnown:    rt.LangKnown,
		Card:         rt.Card,
	})
}

// FindRoleDetailBlock returns the first role_detail block in a page tree across
// all six regions (the scaffold places it in the role detail content). It
// returns nil when the page carries no role_detail block.
func FindRoleDetailBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "role_detail" {
				return b
			}
		}
	}
	return nil
}

// RenderRoleDetailPage renders the role_detail block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// role_detail block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without a role detail, not an error.
func RenderRoleDetailPage(w io.Writer, page map[string]any, rt RoleDetailRuntime) (bool, error) {
	block := FindRoleDetailBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderRoleDetail(w, block, rt)
}
