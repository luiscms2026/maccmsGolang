package secheading

// Props is the typed sec_heading props. Title / Unit / TitleLang are the
// designer-facing component.json props; UnitLang and Total are runtime-injected
// props that the template reads but component.json does not declare (the same
// split as channel_strip's type_ids). Every field defaults to its zero value,
// and Render applies the template's `|default` chain, so there is no
// "unset vs explicit" distinction to preserve beyond the empty-string default.
type Props struct {
	// Title is the heading text (`props.title|default('')`).
	Title string `json:"title"`
	// Unit is the counter suffix (`props.unit|default('条')`); empty falls back
	// to DefaultUnit at render.
	Unit string `json:"unit"`
	// TitleLang is the i18n key for the title (mac_i18n_key gate).
	TitleLang string `json:"title_lang"`

	// UnitLang is the i18n key for the unit counter
	// (`props.unit_lang|default('string_gbook_t')`); runtime-injected, not in
	// component.json. Empty falls back to DefaultUnitLang at render.
	UnitLang string `json:"unit_lang,omitempty"`
	// Total is the optional count shown before the unit (`props.total is
	// defined and props.total != ''`); runtime-injected, not in component.json.
	// Empty suppresses the <small> block; the SSR/theme layer stringifies the
	// count before injecting it, and "0" is non-empty so it still renders
	// (matching Twig `0 != ''`).
	Total string `json:"total,omitempty"`
}

// DefaultProps returns the component.json default props: title ""/title_lang ""
// (component.json) plus the template defaults unit "条" and unit_lang
// "string_gbook_t", and no total.
func DefaultProps() Props {
	return Props{
		Title:     "",
		Unit:      DefaultUnit,
		TitleLang: "",
		UnitLang:  DefaultUnitLang,
		Total:     "",
	}
}

// NormalizeProps applies the template's `|default` chain without mutating the
// input, mirroring the Twig `{% set %}` expressions:
//
//	unit      = props.unit|default('条')
//	unit_lang = props.unit_lang|default('string_gbook_t')
//
// title and title_lang already default to "", so they are passed through. The
// values are not trimmed: Twig `|default` only replaces an exactly-empty value,
// so a whitespace-only unit is kept verbatim.
func NormalizeProps(p Props) Props {
	out := p
	if out.Unit == "" {
		out.Unit = DefaultUnit
	}
	if out.UnitLang == "" {
		out.UnitLang = DefaultUnitLang
	}
	return out
}

// Validate performs a strict schema check on the designer-facing props.
// sec_heading has no numeric bounds or enum values (all props are free
// strings), so any Props is valid — the strict-schema counterpart of the
// shared sanitizer, which also accepts every sec_heading value without
// dropping or coercing.
func (Props) Validate() error { return nil }

// Resolvers bundles the shared i18n resolution the template delegates to (v11
// mac_i18n_key). A nil Resolvers (or a nil I18nKey) means "i18n unavailable":
// data-lang is never attached, exactly like the v11 template renders when
// mac_i18n_key returns an empty string.
type Resolvers struct {
	// I18nKey mirrors mac_i18n_key(text, key): it returns a non-empty string
	// (the key) when text still equals the default translation for that i18n
	// key — so the element should carry data-lang for the runtime language
	// swap — and "" otherwise. The caller (SSR/theme layer) owns the
	// default-translation table; the component only decides whether to attach
	// data-lang and uses the prop's *_lang value verbatim as the attribute.
	I18nKey func(text, key string) string
}
