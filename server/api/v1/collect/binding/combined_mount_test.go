package binding

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	collects "github.com/flipped-aurora/gin-vue-admin/server/api/v1/collect/collects"
	runs "github.com/flipped-aurora/gin-vue-admin/server/api/v1/collect/runs"
	source "github.com/flipped-aurora/gin-vue-admin/server/api/v1/collect/source"
	"github.com/gin-gonic/gin"
)

// TestCombinedMountNoConflict registers all four collect adapters on the same
// /admin group and verifies the shared :id wildcard name does not panic gin at
// registration, and that every binding route stays reachable (nil actor =>
// default deny 403, never a routing 404).
func TestCombinedMountNoConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/admin")
	collects.InitCollectRouter(g, &collects.CollectApi{})
	source.InitSourceRouter(g, &source.SourceApi{})
	runs.InitRunsRouter(g, &runs.RunsApi{})
	InitBindingRouter(g, &BindingApi{}) // nil actor => default deny

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/admin/collects/1/categories/sync", `{"names":["a"]}`},
		{http.MethodPost, "/admin/collects/1/binding/auto", ""},
		{http.MethodPut, "/admin/collects/1/binding", `{"bindings":{"3":10}}`},
		{http.MethodDelete, "/admin/collects/1/binding", `{"remote_ids":["3"]}`},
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
