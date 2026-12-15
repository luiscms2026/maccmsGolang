package permissions

import (
	"errors"
	"fmt"
	"sort"
)

// Sentinel errors for catalog resolution.
var (
	ErrUnknownPoint   = errors.New("permissions: unknown point")
	ErrDuplicatePoint = errors.New("permissions: duplicate point")
)

// Point is the menu/action mapping for one v11-style permission point. It binds
// a stable point name to the front-end menu it controls and to the GVA Casbin
// `(path, method)` actions it grants. It is the bridge between v11's flat
// `auth` array and GVA's menu + Casbin representation: the same source maps a
// role's menus (visibility) and its API actions (authorization).
type Point struct {
	// Name is the v11 permission-point identifier, e.g. "admin.read".
	Name string
	// Group is the catalog group used by GET /admin/permissions, e.g. "admin".
	Group string
	// Menu is the GVA menu path made visible by this point. Empty means the
	// point grants actions without controlling a menu.
	Menu string
	// Actions are the Casbin (path, method) policies granted by this point.
	Actions []Action
}

// Catalog is an immutable registry of permission points and their menu/action
// mappings. It is the single place that expands point names into Casbin
// actions and back.
type Catalog struct {
	points []Point
	byName map[string]Point
}

// NewCatalog builds a Catalog from the given points. Duplicate point names are
// rejected.
func NewCatalog(points ...Point) (*Catalog, error) {
	c := &Catalog{
		points: make([]Point, 0, len(points)),
		byName: make(map[string]Point, len(points)),
	}
	for _, p := range points {
		if _, dup := c.byName[p.Name]; dup {
			return nil, fmt.Errorf("%w: %q", ErrDuplicatePoint, p.Name)
		}
		c.byName[p.Name] = p
		c.points = append(c.points, p)
	}
	return c, nil
}

// Point returns the point with the given name.
func (c *Catalog) Point(name string) (Point, bool) {
	p, ok := c.byName[name]
	return p, ok
}

// Names returns all point names in sorted order.
func (c *Catalog) Names() []string {
	names := make([]string, 0, len(c.byName))
	for n := range c.byName {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Groups returns the distinct group names in sorted order.
func (c *Catalog) Groups() []string {
	seen := make(map[string]struct{})
	for _, p := range c.points {
		seen[p.Group] = struct{}{}
	}
	groups := make([]string, 0, len(seen))
	for g := range seen {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	return groups
}

// Resolve expands point names into the union of their actions. Unknown points
// are rejected before anything is computed so a grant request cannot silently
// drop a typo.
func (c *Catalog) Resolve(names []string) (*Set, error) {
	out := NewSet()
	for _, n := range names {
		p, ok := c.byName[n]
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrUnknownPoint, n)
		}
		for _, a := range p.Actions {
			out.Add(a)
		}
	}
	return out, nil
}

// PointsFor returns the point names whose actions are all authorized by the
// given set. It is the reverse mapping: from a role's Casbin policies back to
// the v11-style point list shown in the admin UI.
func (c *Catalog) PointsFor(actions *Set) []string {
	var names []string
	for _, p := range c.points {
		granted := NewSet(p.Actions...)
		if granted.SubsetOf(actions) {
			names = append(names, p.Name)
		}
	}
	sort.Strings(names)
	return names
}

// MenusFor returns the distinct menu paths made visible by the given action
// set (sorted). Points with an empty Menu are ignored.
func (c *Catalog) MenusFor(actions *Set) []string {
	seen := make(map[string]struct{})
	for _, p := range c.points {
		if p.Menu == "" {
			continue
		}
		granted := NewSet(p.Actions...)
		if granted.SubsetOf(actions) {
			seen[p.Menu] = struct{}{}
		}
	}
	menus := make([]string, 0, len(seen))
	for m := range seen {
		menus = append(menus, m)
	}
	sort.Strings(menus)
	return menus
}

// DefaultCatalog returns the D01 baseline permission-point mapping (admin
// account CRUD, config read/update and theme-display). It is the canonical
// seed the wiring phase registers once the D01 routes are mounted; the exact
// path/method pairs are finalized against the mounted router by the
// integrator. Dynamic `config_scope.<scope>` points are produced with
// ConfigScopePoint rather than enumerated here.
func DefaultCatalog() (*Catalog, error) {
	return NewCatalog(
		Point{
			Name:  "admin.read",
			Group: "admin",
			Menu:  "admin",
			Actions: []Action{
				{Path: "/admin/admins", Method: "GET"},
				{Path: "/admin/admins/:id", Method: "GET"},
			},
		},
		Point{
			Name:  "admin.update",
			Group: "admin",
			Menu:  "admin",
			Actions: []Action{
				{Path: "/admin/admins/:id", Method: "PUT"},
			},
		},
		Point{
			Name:  "admin.delete",
			Group: "admin",
			Menu:  "admin",
			Actions: []Action{
				{Path: "/admin/admins/:id", Method: "DELETE"},
			},
		},
		Point{
			Name:  "config.read",
			Group: "config",
			Menu:  "config",
			Actions: []Action{
				{Path: "/admin/config/:scope", Method: "GET"},
			},
		},
		Point{
			Name:  "config.update",
			Group: "config",
			Menu:  "config",
			Actions: []Action{
				{Path: "/admin/config/:scope", Method: "PUT"},
			},
		},
		Point{
			Name:  "theme_display.read",
			Group: "theme_display",
			Menu:  "configDisplay",
			Actions: []Action{
				{Path: "/admin/config-display/theme", Method: "GET"},
			},
		},
		Point{
			Name:  "theme_display.update",
			Group: "theme_display",
			Menu:  "configDisplay",
			Actions: []Action{
				{Path: "/admin/config-display/theme", Method: "PUT"},
			},
		},
	)
}

// ConfigScopePoint builds a scope-specific config permission point, mirroring
// v11's `config_scope.<scope>` expansion performed by
// ConfigService::coreScopes(). Its actions target the concrete scope path, so
// granting a scope point authorizes only that scope, not the generic
// config.read/update wildcard.
func ConfigScopePoint(scope string) Point {
	return Point{
		Name:  "config_scope." + scope,
		Group: "system",
		Actions: []Action{
			{Path: "/admin/config/" + scope, Method: "GET"},
			{Path: "/admin/config/" + scope, Method: "PUT"},
		},
	}
}
