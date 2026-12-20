package pagehero

// Action is one entry of the props.actions array. The v11 component.json only
// declares actions as an untyped array (`{"type": "array", "default": []}`),
// so the item shape is defined by the fields the template reads from each
// item (template.twig lines 22-24): variant, href, lang, rel and label.
type Action struct {
	// Variant is the button variant. Only "ghost" adds the
	// pb-page-hero__btn--ghost modifier; anything else (including the empty
	// default, i.e. `a.variant|default('primary')`) renders the plain primary
	// button.
	Variant string `json:"variant,omitempty"`
	// Href is the link target; empty falls back to "#" at render
	// (`a.href|default('#')`).
	Href string `json:"href,omitempty"`
	// Lang is the i18n key attached verbatim as data-lang when non-empty
	// (`a.lang|default('')` — unlike kicker/title, it is NOT passed through
	// mac_i18n_key).
	Lang string `json:"lang,omitempty"`
	// Rel is the rel attribute; emitted only when non-empty
	// (`a.rel|default('')`).
	Rel string `json:"rel,omitempty"`
	// Label is the visible button text (`a.label|default('')`).
	Label string `json:"label,omitempty"`
}

// Props is the typed v11 component.json "props" schema for page_hero. Every
// field defaults to its zero value, matching the component.json defaults
// (empty strings and an empty actions array), so there is no "unset vs
// explicit" distinction to preserve — a plain string/bool-free struct is
// sufficient.
type Props struct {
	// Kicker is the small overline text above the title.
	Kicker string `json:"kicker"`
	// KickerLang is the i18n key for the kicker (mac_i18n_key gate).
	KickerLang string `json:"kicker_lang"`
	// Title is the page heading.
	Title string `json:"title"`
	// TitleLang is the i18n key for the title (mac_i18n_key gate).
	TitleLang string `json:"title_lang"`
	// TitleID is the optional id attribute of the <h1>.
	TitleID string `json:"title_id"`
	// Desc is the description paragraph below the title.
	Desc string `json:"desc"`
	// Actions is the CTA link list. Empty (nil or zero-length) renders no
	// actions row.
	Actions []Action `json:"actions"`
}

// DefaultProps returns the component.json default props (all empty).
func DefaultProps() Props { return Props{} }

// Validate performs a strict schema check on the designer-facing props.
// page_hero has no numeric bounds or enum values (all seven props are free
// strings plus the actions array), so any Props is valid — the strict-schema
// counterpart of the shared sanitizer, which also accepts every page_hero
// value without dropping or coercing.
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
