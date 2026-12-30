package pagebuilder

import (
	"io"

	apptopchrome "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-app_top_chrome-template-twig"
)

// This file is the pagebuilder runtime entry for the app_top_chrome component
// (PB07). app_top_chrome is a page-tree block in the "site_header" region
// (the np2 preset's header chrome), and its template renders the full
// <header> markup directly. This entry bridges the JSON-shaped block
// ({"component":"app_top_chrome","props":{tab,embed_search,logo}}) to the
// typed apptopchrome component, reusing it verbatim. The many mac_* / user
// values the template reads are resolved by the SSR/theme-design bridge and
// carried here as already-resolved runtime values.

// AppTopChromeRuntime is the resolved runtime context an app_top_chrome block
// needs beyond its own props. Every field mirrors a v11 mac_* / maccms / user
// read performed by the SSR/theme-design bridge (out of scope of this slice);
// apptopchrome.Data is the single source of truth for the field semantics.
type AppTopChromeRuntime struct {
	// ThemeLogo is mac_theme_design().logo (the logo fallback after props.logo).
	ThemeLogo string
	// SiteName is maccms.site_name (brand text).
	SiteName string
	// Path is maccms.path (home/logo href).
	Path string
	// TemplateAssetPath is maccms.path_tpl (asset base, logo.webp/search.webp/gift.webp).
	TemplateAssetPath string
	// ImgURL is the mac_url_img equivalent. nil returns a non-prefixed logo
	// value unchanged.
	ImgURL func(string) string

	// Np2Tab is the twig-set np2_tab (active tab override).
	Np2Tab string
	// Np2EmbedSearch is the twig-set np2_embed_search (search-form override).
	Np2EmbedSearch *bool
	// Np2ChipHome is the twig-set np2_chip_home (recommend chip href override).
	Np2ChipHome string
	// ChipOnRank is the twig-set np2_chip_on == "rank".
	ChipOnRank bool
	// ChipOnType is the numeric chip-on type id (obj.type_id / param.id).
	ChipOnType int

	// Nav URLs resolved by the SSR bridge (mac_url equivalents).
	ShortURL  string // label/short
	ArtURL    string // art/index
	MangaURL  string // manga/index
	RankURL   string // label/rank
	SearchURL string // vod/search
	BuyURL    string // user/buy

	// ArtLabel / MangaLabel are the resolved mac_module_label(2)/mac_module_label(12).
	ArtLabel   apptopchrome.ModuleLabel
	MangaLabel apptopchrome.ModuleLabel

	// Chips is the resolved channel chip strip (mac_top_types / mac_type).
	Chips []apptopchrome.Chip

	// SearchWD is param.wd (current search keyword).
	SearchWD string

	// User is the logged-in member; nil renders the guest login link.
	User *apptopchrome.User
}

// AppTopChromeProps extracts the app_top_chrome designer props (tab /
// embed_search / logo) from a JSON-shaped block (as produced by the Scaffolder
// / Sanitizer). It is the page-tree -> typed-props bridge; values are coerced
// with the sanitizer's PHP-cast semantics. Unknown tab values are not rejected
// (the v11 template renders no highlighted channel), so no error is produced.
func AppTopChromeProps(block map[string]any) apptopchrome.Props {
	props, _ := block["props"].(map[string]any)
	return appTopChromePropsFromMap(props)
}

func appTopChromePropsFromMap(props map[string]any) apptopchrome.Props {
	var p apptopchrome.Props
	if props == nil {
		return p
	}
	if v, ok := props["tab"]; ok {
		p.Tab = stringOf(v)
	}
	if v, ok := props["embed_search"]; ok {
		p.EmbedSearch = phpBool(v)
	}
	if v, ok := props["logo"]; ok {
		p.Logo = stringOf(v)
	}
	return p
}

// ResolveAppTopChrome resolves a app_top_chrome block into the render model,
// mirroring template.twig's `{% set %}` chains (logo, brand, active tab,
// embed_search and chip home); the rest of the model is copied from the
// already-resolved runtime.
func ResolveAppTopChrome(block map[string]any, rt AppTopChromeRuntime) apptopchrome.Data {
	p := AppTopChromeProps(block)
	tab := apptopchrome.DefaultTab(p.Tab, rt.Np2Tab)
	embedSearch := p.EmbedSearch
	if !embedSearch && rt.Np2EmbedSearch != nil {
		embedSearch = *rt.Np2EmbedSearch
	}
	return apptopchrome.Data{
		Logo:              apptopchrome.ResolveLogo(p.Logo, rt.ThemeLogo, rt.TemplateAssetPath, rt.ImgURL),
		Brand:             apptopchrome.BrandOf(rt.SiteName),
		Tab:               tab,
		Path:              rt.Path,
		TemplateAssetPath: rt.TemplateAssetPath,
		ShortURL:          rt.ShortURL,
		ArtURL:            rt.ArtURL,
		MangaURL:          rt.MangaURL,
		RankURL:           rt.RankURL,
		SearchURL:         rt.SearchURL,
		BuyURL:            rt.BuyURL,
		ArtLabel:          rt.ArtLabel,
		MangaLabel:        rt.MangaLabel,
		Chips:             rt.Chips,
		ChipHome:          apptopchrome.ChipHomeFor(tab, rt.Path, rt.ArtURL, rt.MangaURL, rt.Np2ChipHome),
		ChipOnRank:        rt.ChipOnRank,
		ChipOnType:        rt.ChipOnType,
		EmbedSearch:       embedSearch,
		SearchWD:          rt.SearchWD,
		User:              rt.User,
	}
}

// RenderAppTopChrome renders one app_top_chrome block (JSON-shaped) into w
// using the apptopchrome component. Props are read from block["props"]; rt
// supplies the resolved runtime context. It performs no I/O beyond writing to
// w.
func RenderAppTopChrome(w io.Writer, block map[string]any, rt AppTopChromeRuntime) error {
	return apptopchrome.Render(w, ResolveAppTopChrome(block, rt))
}

// FindAppTopChromeBlock returns the first app_top_chrome block in a page
// tree's "site_header" region (the np2 preset's header chrome). It returns nil
// when the page carries no app_top_chrome block.
func FindAppTopChromeBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, v := range regionBlocks(regions, "site_header") {
		if b, ok := asBlock(v); ok && blockComponent(b) == "app_top_chrome" {
			return b
		}
	}
	return nil
}

// RenderAppTopChromePage renders the app_top_chrome block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// app_top_chrome block; false means nothing was written (and err is nil), which
// is a valid outcome for pages whose header uses a different chrome, not an
// error.
func RenderAppTopChromePage(w io.Writer, page map[string]any, rt AppTopChromeRuntime) (bool, error) {
	block := FindAppTopChromeBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderAppTopChrome(w, block, rt)
}
