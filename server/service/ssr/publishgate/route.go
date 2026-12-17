package publishgate

import "strings"

// Gate route kinds recognized by this slice.
const (
	// RouteEnter is GET /site-publish/enter (Index::enter).
	RouteEnter = "enter"
	// RouteSwitch is GET /lang/switch (Index::switchLang).
	RouteSwitch = "switch"
	// RouteGroup is GET /site-publish/group/:id (Index::publishGroup).
	RouteGroup = "group"
)

// Gate paths (complete matches, no :lang variant — 05-ssr.md A6).
const (
	enterPath  = "/site-publish/enter"
	switchPath = "/lang/switch"
	groupPath  = "/site-publish/group/"
)

// MatchRoute parses a publish-gate path into its route kind and, for
// RouteGroup, the raw id segment. The three gate routes are complete matches
// with no trailing slash and no :lang variant (05-ssr.md A6). ok=false means
// the path is not one of the gate routes, or the group id is malformed — both
// map to a 404 by the caller, and a malformed id never reaches FindGroup.
func MatchRoute(path string) (kind, id string, ok bool) {
	switch {
	case path == enterPath:
		return RouteEnter, "", true
	case path == switchPath:
		return RouteSwitch, "", true
	case strings.HasPrefix(path, groupPath):
		raw := path[len(groupPath):]
		// The id segment is everything after the prefix, with no further "/".
		if raw == "" || strings.Contains(raw, "/") || !ValidGroupID(raw) {
			return "", "", false
		}
		return RouteGroup, raw, true
	default:
		return "", "", false
	}
}
