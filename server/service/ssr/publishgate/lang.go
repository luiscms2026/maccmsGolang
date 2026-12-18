package publishgate

// contentLangs is the nine content languages v11 recognizes in a /:lang prefix
// (config/lang.php allow_lang_list). Order is the v11 list order, with the
// factory default zh-Hans first; order only matters for the returned slice, so
// the default is a natural head.
var contentLangs = [...]string{"zh-Hans", "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt"}

// DefaultLang is the factory single-language default (v11 lang.default 出厂
// "zh-Hans", HomePageLanguageService::resolve's empty-lang active default).
const DefaultLang = "zh-Hans"

// ContentLangs returns a copy of the nine recognized content-language tags so
// callers can inspect them without mutating the package's slice.
func ContentLangs() []string {
	out := make([]string, len(contentLangs))
	copy(out, contentLangs[:])
	return out
}

// isContentLang reports whether lang is one of the nine recognized content
// languages (v11 lang.allow_lang_list). A content id that happens to look like
// a language but is not in this list is never treated as a language prefix.
func isContentLang(lang string) bool {
	for _, l := range contentLangs {
		if l == lang {
			return true
		}
	}
	return false
}

// LanguageConfig is the lang scope needed for home/language routing and
// switchLang: the default language tag and the enabled language tags (a
// subset of ContentLangs chosen by the operator).
type LanguageConfig struct {
	Default string
	Enabled []string
}

// Alternate is one home alternate link in the v11 {lang, href} shape.
type Alternate struct {
	Lang string
	Href string
}

// Language is the resolved home language state (HomePageLanguageService::
// resolve). Canonical is "/" for the default language and "/{lang}" otherwise;
// Alternates carries exactly one entry per enabled language (the default
// language hrefs to "/"), so a disabled language never appears.
type Language struct {
	ActiveLang   string
	DefaultLang  string
	EnabledLangs []string
	Canonical    string
	Alternates   []Alternate
}

// ResolveLanguage mirrors v11 HomePageLanguageService::resolve. lang is the
// leading path language prefix ("" for the bare home route GET /). A non-empty
// lang that is not both a recognized content language and enabled is
// ErrNotFound (404) — never a silent fallback to the default language
// (05-ssr.md A6 / G01: GET /en is only recognizable when en is enabled).
//
// The empty lang resolves the default language with canonical "/", and the
// alternates list is built solely from cfg.Enabled, so a disabled language
// (e.g. en) never contributes an English alternate.
func ResolveLanguage(lang string, cfg LanguageConfig) (Language, error) {
	def := cfg.Default
	if def == "" {
		def = DefaultLang
	}

	if lang != "" && (!isContentLang(lang) || !contains(cfg.Enabled, lang)) {
		return Language{}, ErrNotFound
	}

	active := lang
	if active == "" {
		active = def
	}

	canonical := "/"
	if active != def {
		canonical = "/" + active
	}

	alternates := make([]Alternate, 0, len(cfg.Enabled))
	for _, l := range cfg.Enabled {
		href := "/" + l
		if l == def {
			href = "/"
		}
		alternates = append(alternates, Alternate{Lang: l, Href: href})
	}

	return Language{
		ActiveLang:   active,
		DefaultLang:  def,
		EnabledLangs: cfg.Enabled,
		Canonical:    canonical,
		Alternates:   alternates,
	}, nil
}
