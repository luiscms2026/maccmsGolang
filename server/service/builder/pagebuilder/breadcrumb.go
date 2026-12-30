package pagebuilder

import (
	"io"

	breadcrumb "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-breadcrumb-template-twig"
)

// This file is the pagebuilder runtime entry for the breadcrumb component
// (PB42). breadcrumb is a nav block (palette: false) placed by the scaffold; it
// renders a breadcrumb from the explicit items or, when auto is on and items is
// empty, derives them from the context (首页 + type_name/vod_name/wd). This
// entry bridges the JSON-shaped block ({"component":"breadcrumb","props":
// {auto,sep,items}}) to the typed breadcrumb component and passes the resolved
// context as runtime values.

// BreadcrumbRuntime carries the resolved context the breadcrumb auto-derivation
// reads (maccms.path, obj.type_name/vod_name, param.wd).
type BreadcrumbRuntime struct {
	Context breadcrumb.Context
}

// BreadcrumbProps extracts the breadcrumb designer props (auto / sep, plus the
// runtime-injected items) from a JSON-shaped block. It is the page-tree ->
// typed-props bridge.
func BreadcrumbProps(block map[string]any) breadcrumb.Props {
	props, _ := block["props"].(map[string]any)
	return breadcrumbPropsFromMap(props)
}

func breadcrumbPropsFromMap(props map[string]any) breadcrumb.Props {
	p := breadcrumb.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["auto"]; ok {
		p.Auto = phpBool(v)
	}
	if v, ok := props["sep"]; ok {
		p.Sep = stringOf(v)
	}
	if v, ok := props["items"]; ok {
		p.Items = breadcrumbItems(v)
	}
	return p
}

func breadcrumbItems(v any) []breadcrumb.Item {
	rows, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]breadcrumb.Item, 0, len(rows))
	for _, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, breadcrumb.Item{
			Name:           stringOf(row["name"]),
			URL:            stringOf(row["url"]),
			Lang:           stringOf(row["lang"]),
			NamePrefix:     stringOf(row["name_prefix"]),
			NamePrefixLang: stringOf(row["name_prefix_lang"]),
		})
	}
	return out
}

// RenderBreadcrumb renders one breadcrumb block (JSON-shaped) into w using the
// breadcrumb component. Props are read from block["props"]; rt supplies the
// resolved context. It performs no I/O beyond writing to w.
func RenderBreadcrumb(w io.Writer, block map[string]any, rt BreadcrumbRuntime) error {
	return breadcrumb.Render(w, breadcrumb.Config{
		Props:   BreadcrumbProps(block),
		Context: rt.Context,
	})
}

// FindBreadcrumbBlock returns the first breadcrumb block in a page tree across
// all six regions. It returns nil when the page carries no breadcrumb block.
func FindBreadcrumbBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "breadcrumb" {
				return b
			}
		}
	}
	return nil
}

// RenderBreadcrumbPage renders the breadcrumb block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// breadcrumb block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without a breadcrumb, not an error.
func RenderBreadcrumbPage(w io.Writer, page map[string]any, rt BreadcrumbRuntime) (bool, error) {
	block := FindBreadcrumbBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderBreadcrumb(w, block, rt)
}
