package admin

import "github.com/gin-gonic/gin"

// Permission points used by the admin plugin lifecycle routes (v11
// AdminPermission, app/admin/route/route.php:1703-1711). A request is allowed
// when the admin holds the wildcard "*", the coarse point plugin.update, or the
// action-specific point — matching v11's route specs:
//
//	GET  /admin/plugins                    → plugin.read
//	POST /admin/plugins/:slug/install      → plugin.update | plugin.install
//	POST /admin/plugins/:slug/uninstall    → plugin.update | plugin.uninstall
//	POST /admin/plugins/:slug/enable       → plugin.update | plugin.state
//	POST /admin/plugins/:slug/disable      → plugin.update | plugin.state
const (
	PointRead      = "plugin.read"
	PointUpdate    = "plugin.update"
	PointInstall   = "plugin.install"
	PointUninstall = "plugin.uninstall"
	PointState     = "plugin.state"
	// PointConfig is plugin.config (PUT /admin/plugins/:slug/config). It is out
	// of scope for this slice (config read/update is A2) but kept here so the
	// point vocabulary is complete for the wiring phase.
	PointConfig = "plugin.config"

	wildcardPoint = "*"
)

// PointAuthorizer implements the v11 AdminPermission semantics over a fixed set
// of permission points. It is the faithful, dependency-free authorizer used by
// tests and by wiring that has already resolved the current admin's point list;
// production wiring may replace it with a claims + Casbin-backed implementation
// that reads the same points.
//
// The plugin routes differ from the config routes in that plugin.update is an
// OR-alternative for every mutation (install/uninstall/state), exactly as the
// v11 route specs declare.
type PointAuthorizer struct {
	points map[string]struct{}
}

// NewPointAuthorizer builds a PointAuthorizer from the given points. Empty
// strings are ignored; the "*" wildcard authorizes every action.
func NewPointAuthorizer(points ...string) *PointAuthorizer {
	p := &PointAuthorizer{points: make(map[string]struct{}, len(points))}
	for _, pt := range points {
		if pt == "" {
			continue
		}
		p.points[pt] = struct{}{}
	}
	return p
}

func (p *PointAuthorizer) has(point string) bool {
	if p == nil {
		return false
	}
	_, ok := p.points[point]
	return ok
}

// Authorize implements Authorizer.
func (p *PointAuthorizer) Authorize(_ *gin.Context, action string) bool {
	if p == nil {
		return false
	}
	if p.has(wildcardPoint) {
		return true
	}
	switch action {
	case ActionRead:
		return p.has(PointRead)
	case ActionInstall:
		return p.has(PointUpdate) || p.has(PointInstall)
	case ActionUninstall:
		return p.has(PointUpdate) || p.has(PointUninstall)
	case ActionState:
		return p.has(PointUpdate) || p.has(PointState)
	default:
		return false
	}
}
