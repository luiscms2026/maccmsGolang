package pagebuilder

import (
	"io"

	mediaintropanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-media_intro_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the media_intro_panel
// component (PB32). media_intro_panel is a detail/play panel block
// (palette: false) that renders the subject's intro body (vod_content →
// art_content → manga_content). This entry bridges the JSON-shaped block
// ({"component":"media_intro_panel","props":{title,title_lang,id}}) to the
// typed mediaintropanel component and passes the resolved subject content + i18n
// resolver as runtime values.

// MediaIntroPanelRuntime carries the resolved subject content and the i18n
// resolver the media_intro_panel template delegates to.
type MediaIntroPanelRuntime struct {
	// Subject is the runtime content object (obj.vod_content/art_content/
	// manga_content); empty content renders nothing.
	Subject mediaintropanel.Subject
	// LangKnown reports whether the title i18n key is known (mac_i18n_key);
	// nil means no data-lang is emitted.
	LangKnown func(title, lang string) bool
}

// MediaIntroPanelProps extracts the media_intro_panel designer props (title /
// title_lang, plus the runtime-injected id) from a JSON-shaped block. It is the
// page-tree -> typed-props bridge.
func MediaIntroPanelProps(block map[string]any) mediaintropanel.Props {
	props, _ := block["props"].(map[string]any)
	return mediaIntroPanelPropsFromMap(props)
}

func mediaIntroPanelPropsFromMap(props map[string]any) mediaintropanel.Props {
	var p mediaintropanel.Props
	if props == nil {
		return p
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["title_lang"]; ok {
		p.TitleLang = stringOf(v)
	}
	if v, ok := props["id"]; ok {
		p.ID = stringOf(v)
	}
	return p
}

// RenderMediaIntroPanel renders one media_intro_panel block (JSON-shaped) into
// w using the mediaintropanel component. Props are read from block["props"]; rt
// supplies the resolved subject and i18n resolver. It performs no I/O beyond
// writing to w.
func RenderMediaIntroPanel(w io.Writer, block map[string]any, rt MediaIntroPanelRuntime) error {
	return mediaintropanel.Render(w, MediaIntroPanelProps(block), rt.Subject, &mediaintropanel.Resolvers{LangKnown: rt.LangKnown})
}

// FindMediaIntroPanelBlock returns the first media_intro_panel block in a page
// tree across all six regions. It returns nil when the page carries no
// media_intro_panel block.
func FindMediaIntroPanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "media_intro_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderMediaIntroPanelPage renders the media_intro_panel block of a page tree
// (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried a media_intro_panel block; false means nothing was written (and err
// is nil), which is a valid outcome for pages without an intro panel, not an
// error.
func RenderMediaIntroPanelPage(w io.Writer, page map[string]any, rt MediaIntroPanelRuntime) (bool, error) {
	block := FindMediaIntroPanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMediaIntroPanel(w, block, rt)
}
