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
// account CRUD, config read/update, the options dictionary, theme-display and
// D17 open-app credential management). It is the canonical seed the wiring
// phase registers once the D01/D17 routes are mounted; the exact path/method
// pairs are finalized
// against the mounted router by the integrator. Dynamic `config_scope.<scope>`
// points are produced with ConfigScopePoint rather than enumerated here.
//
// Registering a point here only declares the name→(menu, actions) mapping — it
// is a catalog, not a grant. No ordinary role is authorized by virtue of a
// point existing: grants are made explicitly through the cmsgrant/subset rules
// and a role holding no matching actions authorizes none of these requests.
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
		// D17 open-app credential management (17-open.md §A1; v11
		// app/admin/route/route.php:1424–1441). v11 folds every write action
		// (create/update/reset-secret/update-status) into the single
		// open_app.update point and delete into open_app.delete; read covers
		// list/detail/usage. Menu is left empty: the GVA menu that gates the
		// open-apps admin page is not seeded yet, so these points grant API
		// actions without controlling a menu until wiring lands.
		Point{
			Name:  "open_app.read",
			Group: "open_app",
			Actions: []Action{
				{Path: "/admin/open-apps", Method: "GET"},
				{Path: "/admin/open-apps/:id", Method: "GET"},
				{Path: "/admin/open-apps/:id/usage", Method: "GET"},
			},
		},
		Point{
			Name:  "open_app.update",
			Group: "open_app",
			Actions: []Action{
				{Path: "/admin/open-apps", Method: "POST"},
				{Path: "/admin/open-apps/:id", Method: "PUT"},
				{Path: "/admin/open-apps/:id/reset-secret", Method: "POST"},
				{Path: "/admin/open-apps/:id/status", Method: "PUT"},
			},
		},
		Point{
			Name:  "open_app.delete",
			Group: "open_app",
			Actions: []Action{
				{Path: "/admin/open-apps/:id", Method: "DELETE"},
			},
		},
		// D01 options dictionary (01-admin.md A8; v11
		// app/admin/route/route.php:143,145). GET reads the stored string
		// array (or factory defaults); PUT replaces the whole value. Menu is
		// left empty: v11 has no dedicated options menu page — the dictionary
		// is consumed by the vod/art/manga/website admin forms, so these
		// points grant API actions without controlling a menu (matching the
		// open_app treatment until wiring lands).
		Point{
			Name:  "options.read",
			Group: "options",
			Actions: []Action{
				{Path: "/admin/options/:key", Method: "GET"},
			},
		},
		Point{
			Name:  "options.update",
			Group: "options",
			Actions: []Action{
				{Path: "/admin/options/:key", Method: "PUT"},
			},
		},
		// MOD01 演员管理（v11 app/admin/route/route.php:369-383）：read 覆盖列表/详情，
		// create 覆盖新建，update 覆盖编辑+回收+还原，delete 覆盖删除。Menu 指向
		// cmsadmin/actors 菜单（source/system/menu.go 播种的演员管理页）。
		Point{
			Name:  "actor.read",
			Group: "actor",
			Menu:  "cmsadmin",
			Actions: []Action{
				{Path: "/admin/actors", Method: "GET"},
				{Path: "/admin/actors/:id", Method: "GET"},
			},
		},
		Point{
			Name:  "actor.create",
			Group: "actor",
			Menu:  "cmsadmin",
			Actions: []Action{
				{Path: "/admin/actors", Method: "POST"},
			},
		},
		Point{
			Name:  "actor.update",
			Group: "actor",
			Menu:  "cmsadmin",
			Actions: []Action{
				{Path: "/admin/actors/:id", Method: "PUT"},
				{Path: "/admin/actors/recycle", Method: "POST"},
				{Path: "/admin/actors/restore", Method: "POST"},
			},
		},
		Point{
			Name:  "actor.delete",
			Group: "actor",
			Menu:  "cmsadmin",
			Actions: []Action{
				{Path: "/admin/actors", Method: "DELETE"},
			},
		},
		// ART01 文章管理（v11 app/admin/route/route.php:295-307）：read 覆盖列表/详情，
		// create 覆盖新建，update 覆盖编辑+回收+还原，delete 覆盖删除。Menu 指向
		// cmsadmin/arts 菜单（source/system/menu.go 播种的文章管理页）。
		Point{
			Name:  "art.read",
			Group: "art",
			Menu:  "cmsadmin",
			Actions: []Action{
				{Path: "/admin/arts", Method: "GET"},
				{Path: "/admin/arts/:id", Method: "GET"},
			},
		},
		Point{
			Name:  "art.create",
			Group: "art",
			Menu:  "cmsadmin",
			Actions: []Action{
				{Path: "/admin/arts", Method: "POST"},
			},
		},
		Point{
			Name:  "art.update",
			Group: "art",
			Menu:  "cmsadmin",
			Actions: []Action{
				{Path: "/admin/arts/:id", Method: "PUT"},
				{Path: "/admin/arts/recycle", Method: "POST"},
				{Path: "/admin/arts/restore", Method: "POST"},
			},
		},
		Point{
			Name:  "art.delete",
			Group: "art",
			Menu:  "cmsadmin",
			Actions: []Action{
				{Path: "/admin/arts", Method: "DELETE"},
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
