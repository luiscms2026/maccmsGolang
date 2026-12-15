package core_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/pagecache"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/initialize"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"go.uber.org/zap"
)

func TestPublicRouterExcludesPageAPI(t *testing.T) {
	oldLog, oldPath, oldRoutes := global.GVA_LOG, global.GVA_CONFIG.Local.StorePath, global.GVA_ROUTERS
	t.Cleanup(func() {
		global.GVA_LOG, global.GVA_CONFIG.Local.StorePath, global.GVA_ROUTERS = oldLog, oldPath, oldRoutes
	})
	global.GVA_LOG = zap.NewNop()
	global.GVA_CONFIG.Local.StorePath = "/assets"
	public := initialize.Routers()
	for _, tc := range []struct {
		method, path string
		status       int
	}{{http.MethodGet, "/health", 200}, {http.MethodPost, resolve.InternalResolvePath, 404}, {http.MethodPost, pagecache.InternalCachePath, 404}} {
		w := httptest.NewRecorder()
		public.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.status {
			t.Fatalf("%s: got %d, want %d", tc.path, w.Code, tc.status)
		}
	}
}
