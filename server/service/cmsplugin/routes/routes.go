// Package routes implements the v11 plugin front-end route validation slice:
// shape checking (plugin_route_invalid) and conflict detection
// (plugin_route_conflict) for theme/route-declaring plugins, plus the pure
// enable/disable combination arithmetic that the lifecycle layer drives.
//
// It mirrors PluginRouteService::validate()/assertShape()/assertNoConflict()
// from the PHP reference: a plugin may declare front-end routes (method only
// GET/POST, path starting with "/" with literal or ":name" segments, handler
// bound to the plugin's own namespace) and, optionally, a bound domain. A
// global route (no domain) must not shadow core web first-segments, app names,
// single-segment content language codes, or any url_rule pseudo-static
// template; and no two enabled plugins may claim the same METHOD+path or the
// same domain.
//
// The package is self-contained and pure: the core route table and url_rule
// templates are supplied through Core (the core web router does not exist yet,
// so the wiring layer injects them), and the enable/disable functions operate
// on an explicit enabled-declaration slice rather than a database. It does not
// register routes into a framework engine or touch persistence; those remain
// integration/wiring concerns.
package routes

import (
	"errors"
	"fmt"
	"strings"
)

// Method is the HTTP method of a front-end route. Only GET and POST are
// accepted (v11 PluginRouteService::METHODS).
type Method string

const (
	MethodGet  Method = "GET"
	MethodPost Method = "POST"
)

// Handler is the [class, action] pair that serves a route, mirroring v11's
// list{0: class, 1: action}. In Go the class/action are string identifiers
// resolved by the compiled plugin registry at registration time; the shape
// check only verifies the strings are present and, when a namespace is
// declared, that the class lives inside it.
type Handler struct {
	Class  string
	Action string
}

// Route is a single front-end route declaration.
type Route struct {
	Method  Method
	Path    string
	Handler Handler
}

// Declaration is one plugin's front-end route declaration: the slug that owns
// it, the namespace its handler classes must live in, an optional bound domain
// and the route list. Domain is "" for a global route (v11 null) and non-empty
// for a domain-bound route.
type Declaration struct {
	Slug      string
	Namespace string
	Domain    string
	Routes    []Route
}

// Core is the injected view of the core web route table and url_rule config
// that a global plugin route must not shadow. It exists because the core
// router is not wired yet; the integration layer fills it from the core route
// table and the site url_rule configuration.
type Core struct {
	// ReservedSegments is the lowercase set of first path segments owned by
	// core web routes (literal leading segments such as "rss") plus
	// application names ("admin", "api", ...).
	ReservedSegments map[string]bool
	// URLRules holds the raw url_rule template strings from site config.
	// Non-string values and structurally invalid templates are ignored when
	// checking reverse-resolution (v11 coreConflicts filter).
	URLRules []string
}

// Machine codes carried by Violation. They match the v11 error codes so the
// HTTP adapter can map them 1:1 to 422 responses.
const (
	CodeInvalid  = "plugin_route_invalid"
	CodeConflict = "plugin_route_conflict"
)

// Violation is a structured route-declaration failure. Code is one of the
// Code* constants; Details lists the offending "METHOD path" entries (or a
// domain), deduplicated and stable-ordered.
type Violation struct {
	Code    string
	Details []string
}

func (v *Violation) Error() string {
	if v == nil {
		return "<nil>"
	}
	if len(v.Details) == 0 {
		return v.Code
	}
	return v.Code + ": " + strings.Join(v.Details, ", ")
}

// Is reports whether err is a *Violation carrying the given code.
func Is(err error, code string) bool {
	var v *Violation
	if errors.As(err, &v) {
		return v.Code == code
	}
	return false
}

func newViolation(code string, details ...string) *Violation {
	return &Violation{Code: code, Details: details}
}

// Service validates and combines front-end plugin route declarations. It is
// stateless apart from the injected Core, mirroring the PHP
// PluginRouteService's "no local route table" design.
type Service struct {
	core Core
}

// New returns a Service bound to the given core view.
func New(core Core) *Service {
	return &Service{core: core}
}

// Validate runs shape validation then conflict detection against the other
// enabled declarations. It is the v11 validate() used by enable(): on failure
// the caller must not change plugin status.
func (s *Service) Validate(d Declaration, enabled []Declaration) error {
	if err := s.ValidateShape(d); err != nil {
		return err
	}
	conflicts := s.Conflicts(d, enabled)
	if len(conflicts) > 0 {
		return newViolation(CodeConflict, conflicts...)
	}
	return nil
}

// Enable validates d (shape + conflict against enabled, excluding d's own slug)
// and, on success, returns the new enabled set with d appended. On failure the
// original set is returned unchanged together with the error, so the caller can
// keep plugin.status untouched exactly as v11 requires.
func (s *Service) Enable(enabled []Declaration, d Declaration) ([]Declaration, error) {
	if err := s.Validate(d, enabled); err != nil {
		return enabled, err
	}
	out := make([]Declaration, 0, len(enabled)+1)
	for _, e := range enabled {
		if e.Slug == d.Slug {
			continue // re-enable replaces the previous declaration
		}
		out = append(out, e)
	}
	return append(out, d), nil
}

// Disable removes the declaration with the given slug from the enabled set. It
// returns the new set and whether the slug was present. Disabling never fails
// on route state — v11 disable() only flips status and does not re-validate.
func (s *Service) Disable(enabled []Declaration, slug string) ([]Declaration, bool) {
	out := make([]Declaration, 0, len(enabled))
	found := false
	for _, e := range enabled {
		if e.Slug == slug {
			found = true
			continue
		}
		out = append(out, e)
	}
	return out, found
}

// String renders a route in the stable "METHOD path" form used by error
// output and deduplication.
func (r Route) String() string {
	return fmt.Sprintf("%s %s", r.Method, r.Path)
}
