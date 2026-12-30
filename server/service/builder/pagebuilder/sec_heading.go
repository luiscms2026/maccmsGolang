package pagebuilder

import (
	"io"

	secheading "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-sec_heading-template-twig"
)

// This file is the pagebuilder runtime entry for the sec_heading component
// (PB22). sec_heading is a structural heading block (palette: false) placed by
// the scaffolder into the content region. This entry bridges the JSON-shaped
// block ({"component":"sec_heading","props":{title,unit,title_lang,unit_lang,
// total}}) to the typed secheading component and passes the resolved i18n key
// helper as a runtime value.

// SecHeadingRuntime carries the resolved i18n helper the sec_heading template
// delegates to (mac_i18n_key). nil I18nKey means "i18n unavailable": data-lang
// is never attached to the title/unit.
type SecHeadingRuntime struct {
	// I18nKey mirrors mac_i18n_key(text, key): non-empty when text still equals
	// the default translation for that key.
	I18nKey func(text, key string) string
}

// SecHeadingProps extracts the sec_heading props (title / unit / title_lang,
// plus the runtime-injected unit_lang / total) from a JSON-shaped block. It is
// the page-tree -> typed-props bridge; strings are coerced with the sanitizer's
// PHP-cast semantics.
func SecHeadingProps(block map[string]any) secheading.Props {
	props, _ := block["props"].(map[string]any)
	return secHeadingPropsFromMap(props)
}

func secHeadingPropsFromMap(props map[string]any) secheading.Props {
	var p secheading.Props
	if props == nil {
		return p
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["unit"]; ok {
		p.Unit = stringOf(v)
	}
	if v, ok := props["title_lang"]; ok {
		p.TitleLang = stringOf(v)
	}
	if v, ok := props["unit_lang"]; ok {
		p.UnitLang = stringOf(v)
	}
	if v, ok := props["total"]; ok {
		p.Total = stringOf(v)
	}
	return p
}

// RenderSecHeading renders one sec_heading block (JSON-shaped) into w using the
// secheading component. Props are read from block["props"]; rt supplies the
// resolved i18n helper. It performs no I/O beyond writing to w.
func RenderSecHeading(w io.Writer, block map[string]any, rt SecHeadingRuntime) error {
	return secheading.Render(w, SecHeadingProps(block), &secheading.Resolvers{I18nKey: rt.I18nKey})
}

// FindSecHeadingBlock returns the first sec_heading block in a page tree across
// all six regions (the scaffold places it in content). It returns nil when the
// page carries no sec_heading block.
func FindSecHeadingBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "sec_heading" {
				return b
			}
		}
	}
	return nil
}

// RenderSecHeadingPage renders the sec_heading block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// sec_heading block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without a section heading, not an error.
func RenderSecHeadingPage(w io.Writer, page map[string]any, rt SecHeadingRuntime) (bool, error) {
	block := FindSecHeadingBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderSecHeading(w, block, rt)
}
