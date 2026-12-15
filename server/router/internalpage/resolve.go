package internalpage

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/gin-gonic/gin"
)

// ResolveRouter registers the frontend internal page resolve endpoint
// (POST /internal/v1/pages/resolve) on the internal route group.
type ResolveRouter struct{}

// InitResolveRouter mounts the resolve endpoint on internal.
//
// The internal group MUST already carry the internal service authentication
// middleware (fail-closed) so that only the SSR service identity can call it;
// this function only registers the route and never mounts anything on the
// public or admin route groups, so the endpoint cannot become publicly
// reachable through this package. The integrator owns the group creation and
// the authentication middleware; this router consumes that protected group.
//
// svc may be nil, which serves the F00 synthetic-home link (empty database):
// the SSR renders a readable first screen with no business storage. The
// integrator supplies the production SiteResolver/ContentResolver service when
// those adapters exist.
func (s *ResolveRouter) InitResolveRouter(internal *gin.RouterGroup, svc *resolve.Service) {
	internal.POST(resolve.InternalResolvePath, gin.WrapH(resolve.NewHTTPHandler(svc)))
}
