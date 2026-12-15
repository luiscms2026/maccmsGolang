package routes

import (
	"regexp"
	"strings"
)

// Content language codes whose single-segment global routes are reserved
// (v11 PluginRouteService::coreConflicts hardcoded list; case-sensitive exact
// match, so "/zh-Hans" conflicts but "/zh-hans" does not).
var contentLanguages = []string{
	"zh-Hans", "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt",
}

// varSegmentRe matches a "/:name" variable path segment, replaced by "/x" when
// probing url_rule templates (a numeric template can never resolve "x", so
// variable segments stay non-conflicting against pseudo-static addresses).
var varSegmentRe = regexp.MustCompile(`/:[A-Za-z_][A-Za-z0-9_]*`)

// Conflicts returns the deduplicated conflict entries for enabling d alongside
// the other enabled declarations. A global declaration (empty domain) runs all
// four checks — core first-segment occupancy, application-name occupancy, "/",
// single-segment language codes, and url_rule reverse-resolution, plus
// same-method-same-path collisions with other enabled plugins. A bound domain
// only collides with another plugin bound to the same domain (case-insensitive),
// mirroring v11 assertNoConflict(). Entries are "METHOD path" strings (or the
// domain for a domain collision) and are deduplicated with stable order.
func (s *Service) Conflicts(d Declaration, enabled []Declaration) []string {
	var conflicts []string
	seen := make(map[string]bool)
	add := func(entry string) {
		if !seen[entry] {
			seen[entry] = true
			conflicts = append(conflicts, entry)
		}
	}

	if d.Domain == "" {
		for _, c := range s.coreConflicts(d.Routes) {
			add(c)
		}
	}

	for _, other := range enabled {
		if other.Slug == d.Slug {
			continue // v11 enabledDeclarations(exceptSlug)
		}
		if d.Domain != "" {
			if other.Domain != "" && strings.EqualFold(other.Domain, d.Domain) {
				add(d.Domain)
			}
			continue
		}
		if other.Domain != "" {
			continue // domain-bound plugins don't collide with global routes
		}
		for _, taken := range other.Routes {
			for _, r := range d.Routes {
				if taken.Method == r.Method && taken.Path == r.Path {
					add(r.String())
				}
			}
		}
	}
	return conflicts
}

// coreConflicts returns the "METHOD path" entries of the given global routes
// that shadow core addresses: root "/", a core-occupied literal first segment
// or application name, a single-segment content language code, or any path
// that a configured url_rule template can reverse-resolve.
func (s *Service) coreConflicts(routes []Route) []string {
	templates := s.validTemplates()
	var conflicts []string
	for _, r := range routes {
		if s.coreConflict(r, templates) {
			conflicts = append(conflicts, r.String())
		}
	}
	return conflicts
}

func (s *Service) coreConflict(r Route, templates []string) bool {
	path := r.Path
	trimmed := strings.Trim(path, "/")
	segs := strings.Split(trimmed, "/")
	first := strings.ToLower(segs[0])

	hit := path == "/" ||
		(first != "" && first[0] != ':' && s.core.ReservedSegments[first]) ||
		(len(segs) == 1 && isContentLanguage(segs[0]))

	if hit {
		return true
	}

	probe := varSegmentRe.ReplaceAllString(path, "/x")
	for _, t := range templates {
		if matchesTemplate(t, probe) {
			return true
		}
	}
	return false
}

// validTemplates filters Core.URLRules to structurally valid templates,
// mirroring v11's array_filter(...isValidTemplate).
func (s *Service) validTemplates() []string {
	out := make([]string, 0, len(s.core.URLRules))
	for _, t := range s.core.URLRules {
		if isValidTemplate(t) {
			out = append(out, t)
		}
	}
	return out
}

func isContentLanguage(seg string) bool {
	for _, lang := range contentLanguages {
		if seg == lang {
			return true
		}
	}
	return false
}
