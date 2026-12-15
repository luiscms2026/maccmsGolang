package routes

import (
	"regexp"
	"strings"
)

// Path pattern and domain pattern mirror v11 PluginRouteService's
// PATH_PATTERN / DOMAIN_PATTERN. Go regexp (RE2) has no look-ahead, so the
// domain's {1,253} total-length guard is enforced separately in ValidateShape.
var (
	// pathPatternRe accepts "/" or "/seg/seg/..." where each segment is a
	// literal ([A-Za-z0-9_.-]+) or a variable (:name, name starts with a
	// letter/underscore).
	pathPatternRe = regexp.MustCompile(`^/(?:[A-Za-z0-9_.-]+|:[A-Za-z_][A-Za-z0-9_]*)(?:/(?:[A-Za-z0-9_.-]+|:[A-Za-z_][A-Za-z0-9_]*))*$|^/$`)
	// domainPatternRe accepts a dotted hostname: one or more labels followed
	// by a 2..63-letter TLD. The overall 1..253 length is checked separately.
	domainPatternRe = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

// ValidateShape checks only the declaration's shape: method vocabulary, path
// shape, handler presence and namespace ownership, and domain shape. It throws
// the first offending item as plugin_route_invalid, mirroring v11
// assertShape(). Handler method existence/publicness is not re-checked here:
// Go plugins are compiled and their handlers are resolved by the compiled
// registry, so the class/action strings are validated for shape only.
func (s *Service) ValidateShape(d Declaration) error {
	for _, r := range d.Routes {
		if !validMethod(r.Method) || !pathPatternRe.MatchString(r.Path) {
			return newViolation(CodeInvalid, r.String())
		}
		if r.Handler.Class == "" || r.Handler.Action == "" {
			return newViolation(CodeInvalid, r.String())
		}
		if d.Namespace != "" && !withinNamespace(r.Handler.Class, d.Namespace) {
			return newViolation(CodeInvalid, r.String())
		}
	}
	if d.Domain != "" {
		lower := strings.ToLower(d.Domain)
		if len(lower) < 1 || len(lower) > 253 || !domainPatternRe.MatchString(lower) {
			return newViolation(CodeInvalid, d.Domain)
		}
	}
	return nil
}

func validMethod(m Method) bool {
	return m == MethodGet || m == MethodPost
}

// withinNamespace reports whether class lives inside ns. The boundary check
// prevents a sibling prefix (e.g. namespace "plugin/a" accepting
// "plugin/ab/Controller") from bypassing shape validation, matching PHP's
// trailing-backslash namespaceOf() prefix semantics.
func withinNamespace(class, ns string) bool {
	ns = strings.TrimRight(ns, "/\\")
	if ns == "" {
		return true
	}
	return strings.HasPrefix(class, ns+"/") || strings.HasPrefix(class, ns+"\\")
}
