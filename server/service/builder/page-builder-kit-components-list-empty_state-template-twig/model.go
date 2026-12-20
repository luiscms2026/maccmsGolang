package emptystate

import "fmt"

// Props is the typed empty_state props (component.json "props" plus the
// runtime-injected hint_lang / cta_text_lang i18n keys). ShowArt is a pointer
// so that an explicit false is distinguished from "unset": the v11 template
// uses `props.show_art is defined ? props.show_art : true` (not `|default`),
// so a designer can turn the art block off while the absent key falls back to
// true. Every other prop uses `|default`, so a plain scalar suffices (empty
// means unset → default).
type Props struct {
	// Title is the title text (default 暂无内容).
	Title string `json:"title"`
	// TitleLang is the title i18n key. When empty and Title is still the
	// default, Render applies DefaultTitleLangKey.
	TitleLang string `json:"title_lang"`
	// Hint is the hint text (default ""). Empty means no hint paragraph.
	Hint string `json:"hint"`
	// HintLang is the hint i18n key (runtime-injected, not in component.json).
	HintLang string `json:"hint_lang,omitempty"`
	// Preset is the empty-state preset (""/filter/member/compact/developing/
	// maintain). A non-empty value adds the pb-empty-state--<preset> modifier.
	Preset string `json:"preset"`
	// ShowArt toggles the art block; nil means unset (default true).
	ShowArt *bool `json:"show_art,omitempty"`
	// CtaText is the CTA label (default ""). Empty means no CTA link.
	CtaText string `json:"cta_text"`
	// CtaTextLang is the CTA i18n key (runtime-injected, not in component.json).
	CtaTextLang string `json:"cta_text_lang,omitempty"`
	// CtaURL is the CTA href (default maccms.path, then "/").
	CtaURL string `json:"cta_url"`
	// Illustration selects the art kind: "svg" (inline themeable SVG) or
	// "image" (<img>). Empty falls back to pb_empty_illustration then "svg".
	Illustration string `json:"illustration"`
	// Image is the illustration image value (trimmed by Render). Empty means
	// unset; the developing/maintain/image fallbacks then apply.
	Image string `json:"image"`
}

// boolPtr returns a pointer to v, for building explicit-false props.
func boolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json props defaults (title 暂无内容,
// title_lang/hint/preset/cta_text/cta_url/image "", show_art true,
// illustration svg), mirroring fixtures/default.json. ShowArt is non-nil so
// the default is concrete.
func DefaultProps() Props {
	return Props{
		Title:        DefaultTitle,
		TitleLang:    "",
		Hint:         "",
		HintLang:     "",
		Preset:       "",
		ShowArt:      boolPtr(true),
		CtaText:      "",
		CtaTextLang:  "",
		CtaURL:       "",
		Illustration: DefaultIllustration,
		Image:        "",
	}
}

// Validate performs a strict schema check on the designer-facing props. It
// mirrors the drop conditions of the v11 props sanitizer: an unknown preset or
// illustration enum value is dropped by the sanitizer (a data-loss signal), so
// it is reported as an error rather than silently coerced. Empty values are
// valid here — the default chain applies them at render time, exactly like the
// template's `|default` chain.
func (p Props) Validate() error {
	if p.Preset != "" && !containsString(PresetValues, p.Preset) {
		return fmt.Errorf("empty_state: preset %q not in %v", p.Preset, PresetValues)
	}
	if p.Illustration != "" && !containsString(IllustrationValues, p.Illustration) {
		return fmt.Errorf("empty_state: illustration %q not in %v", p.Illustration, IllustrationValues)
	}
	return nil
}

// Context mirrors the maccms globals the template reads.
type Context struct {
	// Path is maccms.path (the site base path; the cta_url default fallback).
	Path string `json:"path"`
	// PathTpl is maccms.path_tpl (the theme asset base URL; the preset image
	// paths and the asset//page-builder-components/ image prefix).
	PathTpl string `json:"path_tpl"`
	// EmptyIllustration is pb_empty_illustration (the runtime illustration
	// default override). Empty means unset (falls back to "svg").
	EmptyIllustration string `json:"pb_empty_illustration"`
}

// Config is the full render input for empty_state: designer props plus the
// runtime maccms context and the shared-helpers the template delegates to
// (mac_i18n_key via LangKnown, mac_url_img via ImgURL).
type Config struct {
	Props   Props
	Context Context

	// LangKnown mirrors mac_i18n_key(text, key): it reports whether the i18n
	// key is known and text is still the key's default Chinese. data-lang is
	// emitted only when LangKnown returns true. nil means "no i18n dictionary"
	// (never emit data-lang), mirroring media_related_panel's degradation.
	LangKnown func(text, key string) bool
	// ImgURL mirrors mac_url_img: it resolves a non-absolute, non-asset image
	// value to its full URL. nil passes the raw value through unchanged.
	ImgURL func(string) string
}

// DefaultConfig returns the kit defaults: the component.json props, a bare
// maccms context (path "/", empty path_tpl / pb_empty_illustration) and nil
// resolvers.
func DefaultConfig() Config {
	return Config{
		Props:   DefaultProps(),
		Context: Context{Path: DefaultCTAURL},
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
