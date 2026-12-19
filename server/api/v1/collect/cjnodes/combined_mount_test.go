package cjnodes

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

// TestCombinedMountNoConflict registers the cj-nodes adapter alongside the
// other four collect adapters on the same /admin group and verifies gin does
// not panic at registration (the v11 `:nodeId` wildcard is normalized to `:id`
// here, so the shared cj-nodes segment carries a single wildcard name), and
// that every cj-nodes/cj-contents route stays reachable (nil actor => default
// deny 403, never a routing 404).
func TestCombinedMountNoConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/admin")
	collects.InitCollectRouter(g, &collects.CollectApi{})
	source.InitSourceRouter(g, &source.SourceApi{})
	runs.InitRunsRouter(g, &runs.RunsApi{})
	InitCjNodesRouter(g, &CjNodesApi{}) // nil actor => default deny

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/admin/cj-nodes", ""},
		{http.MethodPost, "/admin/cj-nodes", `{}`},
		{http.MethodGet, "/admin/cj-nodes/1", ""},
		{http.MethodPut, "/admin/cj-nodes/1", `{"name":"x"}`},
		{http.MethodDelete, "/admin/cj-nodes/1", ""},
		{http.MethodPost, "/admin/cj-nodes/preview-url-list", `{"source_type":1,"url_page":"http://a/(*)"}`},
		{http.MethodPost, "/admin/cj-nodes/1/fetch-urls", ""},
		{http.MethodPost, "/admin/cj-nodes/1/fetch-content", ""},
		{http.MethodPost, "/admin/cj-nodes/1/publish", `{"ids":[1]}`},
		{http.MethodGet, "/admin/cj-nodes/1/contents", ""},
		{http.MethodGet, "/admin/cj-contents/1", ""},
		{http.MethodDelete, "/admin/cj-contents", `{"node_id":1,"all":true}`},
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
