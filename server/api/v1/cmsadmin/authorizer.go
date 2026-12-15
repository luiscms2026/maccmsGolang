package cmsadmin

import "github.com/gin-gonic/gin"

// Permission points used by the config routes (v11 AdminPermission). A request
// is allowed when the admin holds the wildcard "*", the coarse point
// (config.read for read / config.update for update), or the scope-specific
// point config_scope.<scope> — matching v11's "config.read|config_scope.{scope}"
// / "config.update|config_scope.{scope}" route specs.
const (
	PointConfigRead   = "config.read"
	PointConfigUpdate = "config.update"
	pointScopePrefix  = "config_scope."
	wildcardPoint     = "*"
)

// PointAuthorizer implements the v11 AdminPermission semantics over a fixed set
// of permission points. It is the faithful, dependency-free authorizer used by
// tests and by wiring that has already resolved the current admin's point list;
// production wiring may replace it with a claims + Casbin-backed implementation
// that reads the same points.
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

// Authorize implements Authorizer.
func (p *PointAuthorizer) Authorize(_ *gin.Context, action, scope string) bool {
	if p == nil {
		return false
	}
	if _, ok := p.points[wildcardPoint]; ok {
		return true
	}
	switch action {
	case ActionRead:
		if _, ok := p.points[PointConfigRead]; ok {
			return true
		}
	case ActionUpdate:
		if _, ok := p.points[PointConfigUpdate]; ok {
			return true
		}
	default:
		return false
	}
	_, ok := p.points[pointScopePrefix+scope]
	return ok
}
