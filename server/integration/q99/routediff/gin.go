package routediff

import "github.com/gin-gonic/gin"

// FromGin converts gin's route table (engine.Routes(), a gin.RoutesInfo) into
// the []Registered slice the checker compares against. It is the seam between
// the real Go route registration and the routes.tsv-derived expected set, so a
// whole-site run can do Check(DefaultEntries(), FromGin(engine.Routes()),
// negatives) without any bespoke transformation of the registration.
func FromGin(routes gin.RoutesInfo) []Registered {
	out := make([]Registered, 0, len(routes))
	for _, r := range routes {
		out = append(out, Registered{Method: r.Method, Path: r.Path})
	}
	return out
}
