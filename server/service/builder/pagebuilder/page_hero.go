package pagebuilder

import (
	"io"

	pagehero "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-page_hero-template-twig"
)

// This file is the pagebuilder runtime entry for the page_hero component
// (PB21). page_hero is a structural heading block (palette: false) that renders
// a page head (kicker / title / desc / CTA actions). This entry bridges the
// JSON-shaped block ({"component":"page_hero","props":{kicker,kicker_lang,
// title,title_lang,title_id,desc,actions}}) to the typed pagehero component and
// passes the resolved i18n key helper as a runtime value.

// PageHeroRuntime carries the resolved i18n helper the page_hero template
// delegates to (mac_i18n_key). nil I18nKey means "i18n unavailable": data-lang
// is never attached to the kicker/title.
type PageHeroRuntime struct {
	// I18nKey mirrors mac_i18n_key(text, key): non-empty when text still equals
	// the default translation for that key.
	I18nKey func(text, key string) string
}

// PageHeroProps extracts the page_hero designer props (kicker / kicker_lang /
// title / title_lang / title_id / desc / actions) from a JSON-shaped block. It
// is the page-tree -> typed-props bridge; strings are coerced with the
// sanitizer's PHP-cast semantics and actions are coerced row-by-row.
func PageHeroProps(block map[string]any) pagehero.Props {
	props, _ := block["props"].(map[string]any)
	return pageHeroPropsFromMap(props)
}

func pageHeroPropsFromMap(props map[string]any) pagehero.Props {
	var p pagehero.Props
	if props == nil {
		return p
	}
	if v, ok := props["kicker"]; ok {
		p.Kicker = stringOf(v)
	}
	if v, ok := props["kicker_lang"]; ok {
		p.KickerLang = stringOf(v)
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["title_lang"]; ok {
		p.TitleLang = stringOf(v)
	}
	if v, ok := props["title_id"]; ok {
		p.TitleID = stringOf(v)
	}
	if v, ok := props["desc"]; ok {
		p.Desc = stringOf(v)
	}
	if v, ok := props["actions"]; ok {
		p.Actions = pageHeroActions(v)
	}
	return p
}

// pageHeroActions coerces a JSON/Go-shaped actions array into []pagehero.Action.
func pageHeroActions(v any) []pagehero.Action {
	rows, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]pagehero.Action, 0, len(rows))
	for _, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, pagehero.Action{
			Variant: stringOf(row["variant"]),
			Href:    stringOf(row["href"]),
			Lang:    stringOf(row["lang"]),
			Rel:     stringOf(row["rel"]),
			Label:   stringOf(row["label"]),
		})
	}
	return out
}

// RenderPageHero renders one page_hero block (JSON-shaped) into w using the
// pagehero component. Props are read from block["props"]; rt supplies the
// resolved i18n helper. It performs no I/O beyond writing to w.
func RenderPageHero(w io.Writer, block map[string]any, rt PageHeroRuntime) error {
	return pagehero.Render(w, PageHeroProps(block), &pagehero.Resolvers{I18nKey: rt.I18nKey})
}

// FindPageHeroBlock returns the first page_hero block in a page tree across all
// six regions. It returns nil when the page carries no page_hero block.
func FindPageHeroBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "page_hero" {
				return b
			}
		}
	}
	return nil
}

// RenderPageHeroPage renders the page_hero block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// page_hero block; false means nothing was written (and err is nil), which is a
// valid outcome for pages without a page head, not an error.
func RenderPageHeroPage(w io.Writer, page map[string]any, rt PageHeroRuntime) (bool, error) {
	block := FindPageHeroBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderPageHero(w, block, rt)
}
