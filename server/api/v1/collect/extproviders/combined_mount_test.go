package extproviders

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/collect/binding"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/collect/cjnodes"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/collect/collects"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/collect/runs"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/collect/source"
	"github.com/gin-gonic/gin"
)

// TestCombinedMountNoConflict registers the ext-providers adapter alongside the
// other five collect adapters on the same /admin group and verifies gin does
// not panic at registration, and that every ext-providers route stays reachable
// (nil actor => default deny 403, never a routing 404).
func TestCombinedMountNoConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/admin")
	collects.InitCollectRouter(g, &collects.CollectApi{})
	source.InitSourceRouter(g, &source.SourceApi{})
	runs.InitRunsRouter(g, &runs.RunsApi{})
	binding.InitBindingRouter(g, &binding.BindingApi{})
	cjnodes.InitCjNodesRouter(g, &cjnodes.CjNodesApi{})
	InitExtProvidersRouter(g, &ExtProvidersApi{}) // nil actor => default deny

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/admin/ext-providers", ""},
		{http.MethodPost, "/admin/ext-providers", `{}`},
		{http.MethodGet, "/admin/ext-providers/1", ""},
		{http.MethodPut, "/admin/ext-providers/1", `{"name":"x"}`},
		{http.MethodDelete, "/admin/ext-providers/1", ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s => %d, want 403 (nil actor default deny)", tc.method, tc.path, w.Code)
		}
	}
}
