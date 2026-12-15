// Package internalpage registers the frontend internal page endpoints on the
// dedicated internal route group. These endpoints are only reachable through
// the internal group, which the integrator (server/initialize) creates and
// protects with internal service authentication (fail-closed); this package
// never registers anything on the public or admin route groups, so the
// internal surface cannot leak to the public through this package.
package internalpage

// RouterGroup is aggregated by server/router/enter.go (RouterGroupApp) and
// wired by the integrator onto the internal route group. Each sub-router below
// registers exactly one internal endpoint and takes only the internal group,
// never a public or admin group.
type RouterGroup struct {
	Resolve ResolveRouter
}
