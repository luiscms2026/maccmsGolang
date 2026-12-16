package playerconfig

import "strings"

// DefaultAllowLangs is the v11 nine-language list (config/lang.php
// allow_lang_list). It is the allow-list for options.i18n language keys.
var DefaultAllowLangs = []string{"zh-Hans", "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt"}

// LangPolicy is the language configuration boundary for options.i18n
// normalization: which languages are allowed and which one is the site default
// (entries for the default language are silently dropped from i18n, mirroring
// v11's "store only non-default-language translations" semantics). It is
// injected so the integrator can wire the real config (config
// lang.allow_lang_list + lang.default); the zero value falls back to the nine
// v11 languages with zh-Hans default.
type LangPolicy struct {
	// AllowLangs is the enabled language list. Empty means DefaultAllowLangs.
	AllowLangs []string
	// Default is the site default language (dropped from i18n). Empty means
	// "zh-Hans".
	Default string
}

// allows reports whether lang is in the enabled language list.
func (p LangPolicy) allows(lang string) bool {
	langs := p.AllowLangs
	if len(langs) == 0 {
		langs = DefaultAllowLangs
	}
	for _, l := range langs {
		if l == lang {
			return true
		}
	}
	return false
}

// defaultLang returns the effective default language.
func (p LangPolicy) defaultLang() string {
	if p.Default == "" {
		return "zh-Hans"
	}
	return p.Default
}

// trimIfString mirrors v11's tip normalization (ConcernsCodeDictionary::
// normalizeOptions `is_string($raw['tip']) ? trim($raw['tip']) : $raw['tip']`):
// PHP trim() when the value is a string, otherwise the value is returned
// untouched (the Validate layer later rejects the wrong shape).
func trimIfString(v any) any {
	if s, ok := v.(string); ok {
		return strings.Trim(s, phpTrimChars)
	}
	return v
}
