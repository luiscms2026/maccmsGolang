package sitenav

import "strings"

// NavbarDesign is the mac_theme_design().navbar slice the template reads for
// the type_ids fallback (template.twig
// `mac_theme_design().navbar.type_ids|default([])`).
type NavbarDesign struct {
	// TypeIDs is the theme-design navbar category selection.
	TypeIDs []int `json:"type_ids,omitempty"`
}

// ThemeDesign is the mac_theme_design() slice the template reads: the
// theme-design logo (logo fallback) and the navbar type_ids.
type ThemeDesign struct {
	// Logo is mac_theme_design().logo.
	Logo string `json:"logo,omitempty"`
	// Navbar is the navbar design slice.
	Navbar NavbarDesign `json:"navbar,omitempty"`
}

// SiteContext is the maccms slice the template reads: maccms.site_logo (the
// final logo fallback).
type SiteContext struct {
	// SiteLogo is maccms.site_logo.
	SiteLogo string `json:"site_logo,omitempty"`
}

// Config is the full resolve input for site_nav: designer props plus the
// theme-design slice and the site context.
type Config struct {
	Props Props       `json:"props"`
	Theme ThemeDesign `json:"theme"`
	Site  SiteContext `json:"site"`
}

// DefaultConfig returns the kit defaults: the three default props (max 8,
// show_search true, no logo) with an empty theme-design and site context
// (mirroring the v11 fixture fixtures/default.json which carries only
// max/show_search and an empty theme/site logo).
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Resolved is the typed site_header_bar "with" clause — the only render output
// of site_nav's template.twig (its `{% include … with {…} %}`).
type Resolved struct {
	// TypeIDs is the resolved category selection (props.type_ids, falling back
	// to theme-design navbar.type_ids).
	TypeIDs []int
	// Max is the desktop nav link count (default 8).
	Max int
	// ShowSearch toggles the search box (default true).
	ShowSearch bool
	// Logo is the resolved logo (props.logo ?: theme-design logo ?:
	// maccms.site_logo).
	Logo string
}

// ResolveLogo mirrors template.twig's logo chain:
//
//	_logo = (props.logo|trim) ?: (theme.logo|trim) ?: (site_logo|trim)
//
// Each candidate is trimmed and the first non-empty value wins; the result is
// "" when all three are blank.
func ResolveLogo(propsLogo, themeLogo, siteLogo string) string {
	for _, v := range []string{propsLogo, themeLogo, siteLogo} {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// ResolveTypeIDs mirrors template.twig's type_ids fallback: a non-empty
// props.type_ids is used verbatim, otherwise the theme-design
// navbar.type_ids is used. A fresh slice is always returned (non-nil, even
// when empty, matching the Twig `type_ids|default([])` empty array) so the
// caller cannot mutate either input.
func ResolveTypeIDs(propsTypeIDs, themeNavbarTypeIDs []int) []int {
	src := propsTypeIDs
	if len(src) == 0 {
		src = themeNavbarTypeIDs
	}
	out := make([]int, len(src))
	copy(out, src)
	return out
}

// Resolve turns props + theme + site into the resolved site_header_bar "with"
// clause, mirroring template.twig's `{% set %}` chain exactly. It never
// mutates the input Config.
func Resolve(cfg Config) Resolved {
	p := NormalizeProps(cfg.Props)
	return Resolved{
		TypeIDs:    ResolveTypeIDs(p.TypeIDs, cfg.Theme.Navbar.TypeIDs),
		Max:        p.Max,
		ShowSearch: *p.ShowSearch,
		Logo:       ResolveLogo(p.Logo, cfg.Theme.Logo, cfg.Site.SiteLogo),
	}
}
