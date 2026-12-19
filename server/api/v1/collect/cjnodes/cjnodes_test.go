package cjnodes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cj"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cjnode"
	"github.com/gin-gonic/gin"
)

// staticActor is a synthetic ActorResolver returning a fixed permission set.
type staticActor struct {
	id  uint
	set *permissions.Set
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, nil
}

// errorActor is a synthetic ActorResolver whose Resolve fails, standing in for
// "no/invalid token" (JWT middleware rejects upstream in production).
type errorActor struct{ err error }

func (e errorActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 0, nil, e.err
}

// countingNodes wraps a NodeService and counts every call, proving whether a
// handler reached the store-backed service.
type countingNodes struct {
	inner NodeService
	mu    sync.Mutex
	calls int
}

func (c *countingNodes) bump() { c.mu.Lock(); c.calls++; c.mu.Unlock() }
func (c *countingNodes) List(ctx context.Context, page, perPage int) (*cjnode.Page, error) {
	c.bump()
	return c.inner.List(ctx, page, perPage)
}
func (c *countingNodes) Detail(ctx context.Context, id int64) (*cjnode.Node, error) {
	c.bump()
	return c.inner.Detail(ctx, id)
}
func (c *countingNodes) Create(ctx context.Context, w cjnode.NodeWrite) (*cjnode.Node, error) {
	c.bump()
	return c.inner.Create(ctx, w)
}
func (c *countingNodes) Update(ctx context.Context, id int64, w cjnode.NodeWrite) (*cjnode.Node, error) {
	c.bump()
	return c.inner.Update(ctx, id, w)
}
func (c *countingNodes) Delete(ctx context.Context, id int64) error {
	c.bump()
	return c.inner.Delete(ctx, id)
}
func (c *countingNodes) PreviewListPageUrls(cfg cj.ListPageConfig) ([]string, error) {
	c.bump()
	return c.inner.PreviewListPageUrls(cfg)
}

// countingContent wraps a ContentService and counts every call.
type countingContent struct {
	inner ContentService
	mu    sync.Mutex
	calls int
}

func (c *countingContent) bump() { c.mu.Lock(); c.calls++; c.mu.Unlock() }
func (c *countingContent) StartURLFetch(ctx context.Context, nodeID int64) (int, error) {
	c.bump()
	return c.inner.StartURLFetch(ctx, nodeID)
}
func (c *countingContent) StartContentFetch(ctx context.Context, nodeID int64, limit *int, autoPublish bool) (int, error) {
	c.bump()
	return c.inner.StartContentFetch(ctx, nodeID, limit, autoPublish)
}
func (c *countingContent) StartPublish(ctx context.Context, nodeID int64, ids []int64) (int, error) {
	c.bump()
	return c.inner.StartPublish(ctx, nodeID, ids)
}
func (c *countingContent) StartPublishAll(ctx context.Context, nodeID int64) (int, error) {
	c.bump()
	return c.inner.StartPublishAll(ctx, nodeID)
}
func (c *countingContent) ListContent(ctx context.Context, nodeID int64, status *int, page, perPage int) (*cjnode.ContentPage, error) {
	c.bump()
	return c.inner.ListContent(ctx, nodeID, status, page, perPage)
}
func (c *countingContent) ShowContent(ctx context.Context, id int64) (*cjnode.ContentRow, error) {
	c.bump()
	return c.inner.ShowContent(ctx, id)
}
func (c *countingContent) DeleteContent(ctx context.Context, nodeID int64, ids []int64, all bool) (int, error) {
	c.bump()
	return c.inner.DeleteContent(ctx, nodeID, ids, all)
}

// fixture is a real MemoryStore-backed cjnode service pair plus the store so
// tests can assert on persisted rows.
type fixture struct {
	store   *cjnode.MemoryStore
	nodes   *cjnode.NodeService
	content *cjnode.ContentService
}

func newFixture() *fixture {
	store := cjnode.NewMemoryStore()
	return &fixture{
		store:   store,
		nodes:   cjnode.NewNodeService(store),
		content: cjnode.NewContentService(store, nil),
	}
}

func newRouter(api *CjNodesApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCjNodesRouter(r.Group("/admin"), api)
	return r
}

func wildcardSet() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }
func readSet() *permissions.Set {
	return permissions.NewSet(cjActionList, cjActionDetail, cjActionPreview, cjActionContents, cjActionContentDetail)
}
func createSet() *permissions.Set { return permissions.NewSet(cjActionCreate) }
func updateSet() *permissions.Set { return permissions.NewSet(cjActionUpdate) }
func deleteSet() *permissions.Set {
	return permissions.NewSet(cjActionDelete, cjActionContentDelete)
}
func runSet() *permissions.Set {
	return permissions.NewSet(cjActionFetchURLs, cjActionFetchContent, cjActionPublish)
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doRequest(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

func dataString(env envelope, key string) string {
	s, _ := env.Data[key].(string)
	return s
}

func dataInt(env envelope, key string) int {
	switch v := env.Data[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return 0
	}
}

func strp(s string) *string { return &s }
func intp(i int) *int       { return &i }

// validNodeBody is a minimal valid create body for a source_type=1 (numbered)
// node.
const validNodeBody = `{"name":"测试节点","mid":1,"source_type":1,"url_page":"http://api.example.com/list-(*).html"}`

// seedNode creates a synthetic node through the real service and returns its id.
func seedNode(t *testing.T, f *fixture) int64 {
	t.Helper()
	n, err := f.nodes.Create(context.Background(), cjnode.NodeWrite{
		Name:       strp("测试节点"),
		Mid:        intp(1),
		SourceType: intp(1),
		URLPage:    strp("http://api.example.com/list-(*).html"),
	})
	if err != nil {
		t.Fatalf("seed node: %v", err)
	}
	return n.ID
}

// TestD10 is the D10 domain entry for the CJ node + staged-content HTTP slice.
// It runs the acceptance slices this package owns: the twelve wired endpoints
// (V27813/V27854/V27938/V27966/V28003/V28123/V28301/V28341/V28393/V28458/
// V28517/V28552), the coarse permission-point matrix, the 权限拒绝不查库
// property, no-token 401, and the strict-integer/whitelist/list-page-boundary
// validation.
func TestD10(t *testing.T) {
	t.Run("V27813_list", testV27813List)
	t.Run("V27854_create", testV27854Create)
	t.Run("V27938_detail", testV27938Detail)
	t.Run("V27966_update", testV27966Update)
	t.Run("V28003_delete", testV28003Delete)
	t.Run("V28123_preview_url_list", testV28123PreviewURLList)
	t.Run("V28301_fetch_urls", testV28301FetchURLs)
	t.Run("V28341_fetch_content", testV28341FetchContent)
	t.Run("V28393_publish", testV28393Publish)
	t.Run("V28458_contents", testV28458Contents)
	t.Run("V28517_content_detail", testV28517ContentDetail)
	t.Run("V28552_delete_contents", testV28552DeleteContents)
	t.Run("permission", func(t *testing.T) {
		t.Run("no_token_401", testNoToken401)
		t.Run("denied_does_not_query_store", testPermissionDeniedNoQuery)
		t.Run("point_matrix", testPermissionMatrix)
	})
	t.Run("validation", testValidation)
}

// testV27813List verifies GET /admin/cj-nodes: newest-first paginated list and
// page/per_page bounds.
func testV27813List(t *testing.T) {
	f := newFixture()
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	for i := 0; i < 3; i++ {
		if _, err := f.nodes.Create(context.Background(), cjnode.NodeWrite{
			Name:       strp("节点" + string(rune('A'+i))),
			Mid:        intp(1),
			SourceType: intp(1),
			URLPage:    strp("http://api.example.com/list-(*).html"),
		}); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	w, env := doRequest(t, r, http.MethodGet, "/admin/cj-nodes", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("list: items = %#v, want 3", env.Data["items"])
	}
	pag, ok := env.Data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("list: pagination missing: %#v", env.Data)
	}
	if got := pag["total"]; got != float64(3) {
		t.Fatalf("list: pagination.total = %v, want 3", got)
	}
	first := items[0].(map[string]any)
	if first["id"] != float64(3) {
		t.Fatalf("list: first item id = %v, want 3 (newest first)", first["id"])
	}

	if w, _ := doRequest(t, r, http.MethodGet, "/admin/cj-nodes?page=0", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("page=0: status = %d, want 422", w.Code)
	}
	if w, _ := doRequest(t, r, http.MethodGet, "/admin/cj-nodes?per_page=101", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("per_page=101: status = %d, want 422", w.Code)
	}
}

// testV27854Create verifies POST /admin/cj-nodes: success persists the row and
// invalid mid/source_type/convert map to 422.
func testV27854Create(t *testing.T) {
	f := newFixture()
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: createSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPost, "/admin/cj-nodes", validNodeBody)
	if w.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "name") != "测试节点" {
		t.Fatalf("create: name = %q", dataString(env, "name"))
	}
	if dataInt(env, "mid") != 1 || dataInt(env, "source_type") != 1 {
		t.Fatalf("create: mid/source_type = %d/%d", dataInt(env, "mid"), dataInt(env, "source_type"))
	}

	// Invalid mid → 422 validation_failed.
	w, env = doRequest(t, r, http.MethodPost, "/admin/cj-nodes", `{"name":"x","mid":5,"source_type":1,"url_page":"http://a.example.com/(*)"}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("invalid mid: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}

	// Invalid source_type → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes", `{"name":"x","mid":1,"source_type":9,"url_page":"http://a.example.com/(*)"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid source_type: status = %d, want 422", w.Code)
	}

	// Invalid conversion function → 422 cj_program_convert_invalid.
	w, env = doRequest(t, r, http.MethodPost, "/admin/cj-nodes",
		`{"name":"x","mid":1,"source_type":1,"url_page":"http://a.example.com/(*)","program_config":{"map":{"name":"title"},"convert":{"name":["eval"]}}}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "cj_program_convert_invalid" {
		t.Fatalf("invalid convert: status=%d error=%q, want 422 cj_program_convert_invalid", w.Code, dataString(env, "error"))
	}

	// Invalid regex rule → 422 cj_regex_invalid (a `[|]` separator present but
	// the left pattern does not compile).
	w, env = doRequest(t, r, http.MethodPost, "/admin/cj-nodes",
		`{"name":"x","mid":1,"source_type":1,"url_page":"http://a.example.com/(*)","title_html_rule":"([|]x"}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "cj_regex_invalid" {
		t.Fatalf("invalid regex: status=%d error=%q, want 422 cj_regex_invalid", w.Code, dataString(env, "error"))
	}
}

// testV27938Detail verifies GET /admin/cj-nodes/:id: detail and 404 on a
// missing row.
func testV27938Detail(t *testing.T) {
	f := newFixture()
	seedNode(t, f)
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodGet, "/admin/cj-nodes/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "name") != "测试节点" {
		t.Fatalf("detail: name = %q", dataString(env, "name"))
	}

	w, env = doRequest(t, r, http.MethodGet, "/admin/cj-nodes/999", "")
	if w.Code != http.StatusNotFound || dataString(env, "error") != "not_found" {
		t.Fatalf("missing row: status=%d error=%q, want 404 not_found", w.Code, dataString(env, "error"))
	}

	// Non-numeric id → 404 (v11 route pinned to \d+).
	w, _ = doRequest(t, r, http.MethodGet, "/admin/cj-nodes/abc", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("non-numeric id: status = %d, want 404", w.Code)
	}
}

// testV27966Update verifies PUT /admin/cj-nodes/:id: partial update and 404 on
// a missing row.
func testV27966Update(t *testing.T) {
	f := newFixture()
	seedNode(t, f)
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: updateSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPut, "/admin/cj-nodes/1", `{"name":"改名"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "name") != "改名" {
		t.Fatalf("update: name = %q, want 改名", dataString(env, "name"))
	}
	if dataString(env, "url_page") != "http://api.example.com/list-(*).html" {
		t.Fatalf("update: url_page = %q, want unchanged", dataString(env, "url_page"))
	}

	w, _ = doRequest(t, r, http.MethodPut, "/admin/cj-nodes/999", `{"name":"x"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing row update: status = %d, want 404", w.Code)
	}
}

// testV28003Delete verifies DELETE /admin/cj-nodes/:id: hard delete (cascades
// content + history), 404 on a missing row.
func testV28003Delete(t *testing.T) {
	f := newFixture()
	seedNode(t, f)
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	w, _ := doRequest(t, r, http.MethodDelete, "/admin/cj-nodes/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if _, err := f.nodes.Detail(context.Background(), 1); err == nil {
		t.Fatal("post-delete Detail: want not found")
	}

	w, _ = doRequest(t, r, http.MethodDelete, "/admin/cj-nodes/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing row delete: status = %d, want 404", w.Code)
	}
}

// testV28123PreviewURLList verifies POST /admin/cj-nodes/preview-url-list:
// offline list-page URL generation and the input validation (whitelist,
// required source_type/url_page, numbered over-limit 422).
func testV28123PreviewURLList(t *testing.T) {
	f := newFixture()
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPost, "/admin/cj-nodes/preview-url-list",
		`{"source_type":1,"url_page":"http://a.example.com/list-(*).html","pagesize_start":1,"pagesize_end":3,"par_num":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("preview: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("preview: items = %#v, want 3", env.Data["items"])
	}
	if items[0] != "http://a.example.com/list-1.html" || items[2] != "http://a.example.com/list-3.html" {
		t.Fatalf("preview: items = %#v", items)
	}

	// Missing source_type → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/preview-url-list", `{"url_page":"http://a.example.com/(*)"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing source_type: status = %d, want 422", w.Code)
	}
	// Missing url_page → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/preview-url-list", `{"source_type":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing url_page: status = %d, want 422", w.Code)
	}
	// Unknown key → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/preview-url-list",
		`{"source_type":1,"url_page":"http://a.example.com/(*)","evil":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown key: status = %d, want 422", w.Code)
	}
	// Numbered over-limit (10001 pages) → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/preview-url-list",
		`{"source_type":1,"url_page":"http://a.example.com/(*)","pagesize_start":1,"pagesize_end":10001}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("numbered over-limit: status = %d, want 422", w.Code)
	}
}

// testV28301FetchURLs verifies POST /admin/cj-nodes/:id/fetch-urls: stage one
// returns the queued list-page count and 404 on a missing node.
func testV28301FetchURLs(t *testing.T) {
	f := newFixture()
	if _, err := f.nodes.Create(context.Background(), cjnode.NodeWrite{
		Name: strp("N"), Mid: intp(1), SourceType: intp(1),
		URLPage: strp("http://a.example.com/list-(*).html"), PagesizeEnd: intp(3),
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: runSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPost, "/admin/cj-nodes/1/fetch-urls", "")
	if w.Code != http.StatusOK {
		t.Fatalf("fetch-urls: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataInt(env, "queued") != 3 {
		t.Fatalf("fetch-urls: queued = %d, want 3", dataInt(env, "queued"))
	}

	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/999/fetch-urls", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing node: status = %d, want 404", w.Code)
	}
}

// testV28341FetchContent verifies POST /admin/cj-nodes/:id/fetch-content:
// stage two selects pending-content rows (optionally capped by limit).
func testV28341FetchContent(t *testing.T) {
	f := newFixture()
	seedNode(t, f)
	for i := 1; i <= 3; i++ {
		f.store.SeedContent(cjnode.ContentRow{
			ID: int64(i), NodeID: 1, Status: cjnode.StatusPendingContent,
			URL: "http://a.example.com/d/" + strconv.Itoa(i), Title: "标题" + strconv.Itoa(i),
		})
	}
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: runSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPost, "/admin/cj-nodes/1/fetch-content", "")
	if w.Code != http.StatusOK {
		t.Fatalf("fetch-content: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataInt(env, "queued") != 3 {
		t.Fatalf("fetch-content: queued = %d, want 3", dataInt(env, "queued"))
	}

	w, env = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/1/fetch-content", `{"limit":2}`)
	if w.Code != http.StatusOK {
		t.Fatalf("fetch-content limit: status = %d, want 200", w.Code)
	}
	if dataInt(env, "queued") != 2 {
		t.Fatalf("fetch-content limit=2: queued = %d, want 2", dataInt(env, "queued"))
	}

	// Invalid limit → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/1/fetch-content", `{"limit":0}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("fetch-content limit=0: status = %d, want 422", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/1/fetch-content", `{"limit":"1.5"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("fetch-content limit=1.5: status = %d, want 422", w.Code)
	}

	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/999/fetch-content", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing node: status = %d, want 404", w.Code)
	}
}

// testV28393Publish verifies POST /admin/cj-nodes/:id/publish: stage three
// publishes only the pending-publish ids that belong to the node, silently
// ignoring missing / wrong-status / other-node ids; {"all":true} publishes all.
func testV28393Publish(t *testing.T) {
	f := newFixture()
	seedNode(t, f)
	// id=1 pending publish (will be published), id=2 pending content (ignored),
	// and 999 does not exist (ignored).
	f.store.SeedContent(cjnode.ContentRow{ID: 1, NodeID: 1, Status: cjnode.StatusPendingPublish, URL: "http://a/u1", Title: "t1"})
	f.store.SeedContent(cjnode.ContentRow{ID: 2, NodeID: 1, Status: cjnode.StatusPendingContent, URL: "http://a/u2", Title: "t2"})
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: runSet()})
	r := newRouter(api)

	// ids includes a non-existent id (999) and a wrong-status id (2): both are
	// silently ignored, only id=1 is dispatched.
	w, env := doRequest(t, r, http.MethodPost, "/admin/cj-nodes/1/publish", `{"ids":[1,999,2]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("publish: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataInt(env, "queued") != 1 {
		t.Fatalf("publish: queued = %d, want 1 (silently ignore missing/wrong-status)", dataInt(env, "queued"))
	}

	// all=true publishes all pending-publish rows. Note StartPublish only
	// dispatches jobs (it does not complete them), so id=1 remains pending-
	// publish after the ids-publish above; with id=3 seeded pending-publish the
	// all publish dispatches both.
	f.store.SeedContent(cjnode.ContentRow{ID: 3, NodeID: 1, Status: cjnode.StatusPendingPublish, URL: "http://a/u3", Title: "t3"})
	w, env = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/1/publish", `{"all":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("publish all: status = %d, want 200", w.Code)
	}
	if dataInt(env, "queued") != 2 {
		t.Fatalf("publish all: queued = %d, want 2", dataInt(env, "queued"))
	}

	// all with ids together → 422; all=false → 422; empty ids → 422.
	for _, body := range []string{
		`{"all":true,"ids":[1]}`,
		`{"all":false}`,
		`{"ids":[]}`,
		`{"ids":"not-a-list"}`,
		`{"ids":[0]}`,
	} {
		w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/1/publish", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("publish body %s: status = %d, want 422", body, w.Code)
		}
	}

	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes/999/publish", `{"ids":[1]}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing node publish: status = %d, want 404", w.Code)
	}
}

// testV28458Contents verifies GET /admin/cj-nodes/:id/contents: paginated
// staged-content list with optional status filter and status-label mapping.
func testV28458Contents(t *testing.T) {
	f := newFixture()
	seedNode(t, f)
	f.store.SeedContent(cjnode.ContentRow{ID: 1, NodeID: 1, Status: cjnode.StatusPendingContent, URL: "http://a/u1", Title: "t1"})
	f.store.SeedContent(cjnode.ContentRow{ID: 2, NodeID: 1, Status: cjnode.StatusPublished, URL: "http://a/u2", Title: "t2"})
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodGet, "/admin/cj-nodes/1/contents", "")
	if w.Code != http.StatusOK {
		t.Fatalf("contents: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("contents: items = %#v, want 2", env.Data["items"])
	}
	// Newest first: id=2 first.
	if items[0].(map[string]any)["id"] != float64(2) {
		t.Fatalf("contents: first item id = %v, want 2", items[0].(map[string]any)["id"])
	}

	// status filter.
	w, env = doRequest(t, r, http.MethodGet, "/admin/cj-nodes/1/contents?status=published", "")
	if w.Code != http.StatusOK {
		t.Fatalf("contents status=published: status = %d, want 200", w.Code)
	}
	items = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["status"] != "published" {
		t.Fatalf("contents status=published: items = %#v", env.Data["items"])
	}

	// Unknown status → 422.
	w, _ = doRequest(t, r, http.MethodGet, "/admin/cj-nodes/1/contents?status=bogus", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("contents status=bogus: status = %d, want 422", w.Code)
	}

	// Missing node → 404.
	w, _ = doRequest(t, r, http.MethodGet, "/admin/cj-nodes/999/contents", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing node contents: status = %d, want 404", w.Code)
	}
}

// testV28517ContentDetail verifies GET /admin/cj-contents/:id: detail with the
// decoded data map and 404 on a missing row.
func testV28517ContentDetail(t *testing.T) {
	f := newFixture()
	seedNode(t, f)
	f.store.SeedContent(cjnode.ContentRow{ID: 1, NodeID: 1, Status: cjnode.StatusPendingPublish, URL: "http://a/u1", Title: "t1", Data: map[string]any{"name": "影片名"}})
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: readSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodGet, "/admin/cj-contents/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("content detail: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataString(env, "status") != "pending_publish" {
		t.Fatalf("content detail: status = %q, want pending_publish", dataString(env, "status"))
	}
	if dataString(env, "title") != "t1" {
		t.Fatalf("content detail: title = %q", dataString(env, "title"))
	}
	data, ok := env.Data["data"].(map[string]any)
	if !ok || data["name"] != "影片名" {
		t.Fatalf("content detail: data = %#v, want decoded map", env.Data["data"])
	}

	w, env = doRequest(t, r, http.MethodGet, "/admin/cj-contents/999", "")
	if w.Code != http.StatusNotFound || dataString(env, "error") != "not_found" {
		t.Fatalf("missing content: status=%d error=%q, want 404 not_found", w.Code, dataString(env, "error"))
	}
}

// testV28552DeleteContents verifies DELETE /admin/cj-contents: delete selected
// ids (only those belonging to the node) or all, cascading cj_history.
func testV28552DeleteContents(t *testing.T) {
	f := newFixture()
	seedNode(t, f)
	f.store.SeedContent(cjnode.ContentRow{ID: 1, NodeID: 1, Status: cjnode.StatusPendingContent, URL: "http://a/u1", Title: "t1"})
	f.store.SeedContent(cjnode.ContentRow{ID: 2, NodeID: 1, Status: cjnode.StatusPendingContent, URL: "http://a/u2", Title: "t2"})
	f.store.SeedHistory("http://a/u1")
	f.store.SeedHistory("http://a/u2")
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: deleteSet()})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodDelete, "/admin/cj-contents", `{"node_id":1,"ids":[1,999]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("delete contents: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if dataInt(env, "deleted") != 1 {
		t.Fatalf("delete contents: deleted = %d, want 1 (999 belongs to no row)", dataInt(env, "deleted"))
	}
	// The freed URL can now be re-collected (history fingerprint removed).
	if _, err := f.content.ShowContent(context.Background(), 1); err == nil {
		t.Fatal("post-delete ShowContent(1): want not found")
	}

	// all=true clears the rest.
	w, env = doRequest(t, r, http.MethodDelete, "/admin/cj-contents", `{"node_id":1,"all":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("delete contents all: status = %d, want 200", w.Code)
	}
	if dataInt(env, "deleted") != 1 {
		t.Fatalf("delete contents all: deleted = %d, want 1", dataInt(env, "deleted"))
	}

	// Invalid node_id / ids → 422.
	for _, body := range []string{
		`{}`,
		`{"node_id":0,"ids":[1]}`,
		`{"node_id":1}`,
		`{"node_id":1,"ids":"x"}`,
		`{"node_id":1,"ids":[0]}`,
	} {
		w, _ = doRequest(t, r, http.MethodDelete, "/admin/cj-contents", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("delete contents body %s: status = %d, want 422", body, w.Code)
		}
	}

	// Missing node → 404.
	w, _ = doRequest(t, r, http.MethodDelete, "/admin/cj-contents", `{"node_id":999,"all":true}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing node delete contents: status = %d, want 404", w.Code)
	}
}

// testNoToken401 verifies that an actor whose Resolve fails (no/invalid token)
// is refused 401 on every route before any service call.
func testNoToken401(t *testing.T) {
	f := newFixture()
	api := NewCjNodesApi(f.nodes, f.content, errorActor{err: errors.New("no token")})
	r := newRouter(api)

	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/cj-nodes", ""},
		{http.MethodPost, "/admin/cj-nodes", validNodeBody},
		{http.MethodGet, "/admin/cj-nodes/1", ""},
		{http.MethodDelete, "/admin/cj-nodes/1", ""},
		{http.MethodPost, "/admin/cj-nodes/1/publish", `{"ids":[1]}`},
		{http.MethodGet, "/admin/cj-contents/1", ""},
		{http.MethodDelete, "/admin/cj-contents", `{"node_id":1,"all":true}`},
	}
	for _, tc := range cases {
		w, env := doRequest(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusUnauthorized || dataString(env, "error") != "unauthorized" {
			t.Fatalf("%s %s: status=%d error=%q, want 401 unauthorized", tc.method, tc.path, w.Code, dataString(env, "error"))
		}
	}
}

// testPermissionDeniedNoQuery proves 权限拒绝不查库: an actor holding only an
// unrelated point is refused 403 on every route and neither service is invoked.
func testPermissionDeniedNoQuery(t *testing.T) {
	f := newFixture()
	countingN := &countingNodes{inner: f.nodes}
	countingC := &countingContent{inner: f.content}
	api := NewCjNodesApi(countingN, countingC, staticActor{id: 1, set: permissions.NewSet(permissions.Action{Path: "/admin/admins", Method: http.MethodGet})})
	r := newRouter(api)

	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/cj-nodes", ""},
		{http.MethodPost, "/admin/cj-nodes", validNodeBody},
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
	}
	for _, tc := range cases {
		w, env := doRequest(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden || dataString(env, "error") != "forbidden" {
			t.Fatalf("%s %s: status=%d error=%q, want 403 forbidden", tc.method, tc.path, w.Code, dataString(env, "error"))
		}
	}
	countingN.mu.Lock()
	nCalls := countingN.calls
	countingN.mu.Unlock()
	countingC.mu.Lock()
	cCalls := countingC.calls
	countingC.mu.Unlock()
	if nCalls != 0 || cCalls != 0 {
		t.Fatalf("denied requests triggered %d node + %d content service calls; want 0 (权限拒绝不查库)", nCalls, cCalls)
	}
}

// testPermissionMatrix pins the coarse point split: read grants list/detail/
// preview/contents/content-detail; create only POST; update only PUT; delete
// only DELETE; run only the three stage starts; wildcard grants everything.
func testPermissionMatrix(t *testing.T) {
	cases := []struct {
		name   string
		set    *permissions.Set
		method string
		path   string
		body   string
		want   int
	}{
		{"read_lists", readSet(), http.MethodGet, "/admin/cj-nodes", "", http.StatusOK},
		{"read_detail", readSet(), http.MethodGet, "/admin/cj-nodes/1", "", http.StatusOK},
		{"read_preview", readSet(), http.MethodPost, "/admin/cj-nodes/preview-url-list", `{"source_type":1,"url_page":"http://a/(*)"}`, http.StatusOK},
		{"read_contents", readSet(), http.MethodGet, "/admin/cj-nodes/1/contents", "", http.StatusOK},
		{"read_content_detail", readSet(), http.MethodGet, "/admin/cj-contents/1", "", http.StatusOK},
		{"read_cannot_create", readSet(), http.MethodPost, "/admin/cj-nodes", validNodeBody, http.StatusForbidden},
		{"read_cannot_run", readSet(), http.MethodPost, "/admin/cj-nodes/1/publish", `{"ids":[1]}`, http.StatusForbidden},

		{"create_posts", createSet(), http.MethodPost, "/admin/cj-nodes", validNodeBody, http.StatusOK},
		{"create_cannot_read", createSet(), http.MethodGet, "/admin/cj-nodes", "", http.StatusForbidden},

		{"update_puts", updateSet(), http.MethodPut, "/admin/cj-nodes/1", `{"name":"y"}`, http.StatusOK},
		{"update_cannot_delete", updateSet(), http.MethodDelete, "/admin/cj-nodes/1", "", http.StatusForbidden},

		{"delete_node", deleteSet(), http.MethodDelete, "/admin/cj-nodes/1", "", http.StatusOK},
		{"delete_contents", deleteSet(), http.MethodDelete, "/admin/cj-contents", `{"node_id":1,"all":true}`, http.StatusOK},
		{"delete_cannot_read", deleteSet(), http.MethodGet, "/admin/cj-nodes", "", http.StatusForbidden},

		{"run_fetch_urls", runSet(), http.MethodPost, "/admin/cj-nodes/1/fetch-urls", "", http.StatusOK},
		{"run_fetch_content", runSet(), http.MethodPost, "/admin/cj-nodes/1/fetch-content", "", http.StatusOK},
		{"run_publish", runSet(), http.MethodPost, "/admin/cj-nodes/1/publish", `{"ids":[1]}`, http.StatusOK},
		{"run_cannot_read", runSet(), http.MethodGet, "/admin/cj-nodes", "", http.StatusForbidden},

		{"wildcard_reads", wildcardSet(), http.MethodGet, "/admin/cj-nodes", "", http.StatusOK},
		{"wildcard_creates", wildcardSet(), http.MethodPost, "/admin/cj-nodes", validNodeBody, http.StatusOK},
		{"wildcard_deletes", wildcardSet(), http.MethodDelete, "/admin/cj-nodes/1", "", http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			seedNode(t, f)
			f.store.SeedContent(cjnode.ContentRow{ID: 1, NodeID: 1, Status: cjnode.StatusPendingPublish, URL: "http://a/u1", Title: "t1"})
			api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: tc.set})
			r := newRouter(api)
			w, _ := doRequest(t, r, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s: status = %d, want %d (body %s)", tc.method, tc.path, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// testValidation verifies the v11 whitelist-key, strict-integer, null and id
// strictness, plus the numbered list-page over-limit on save.
func testValidation(t *testing.T) {
	f := newFixture()
	api := NewCjNodesApi(f.nodes, f.content, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	// Unknown top-level key → 422.
	w, env := doRequest(t, r, http.MethodPost, "/admin/cj-nodes",
		`{"name":"x","mid":1,"source_type":1,"url_page":"http://a.example.com/(*)","evil":true}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("unknown create key: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}

	// Explicit JSON null for a present key → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes",
		`{"name":"x","mid":1,"source_type":1,"url_page":"http://a.example.com/(*)","page_base":null}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create page_base=null: status = %d, want 422", w.Code)
	}

	// Float / negative / leading-zero / exponent strings → 422.
	for _, body := range []string{
		`{"name":"x","mid":1.5,"source_type":1,"url_page":"http://a/(*)"}`,
		`{"name":"x","mid":1,"source_type":-1,"url_page":"http://a/(*)"}`,
		`{"name":"x","mid":1,"source_type":1,"url_page":"http://a/(*)","pagesize_start":"01"}`,
		`{"name":"x","mid":1,"source_type":"1e3","url_page":"http://a/(*)"}`,
	} {
		w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s: status = %d, want 422", body, w.Code)
		}
	}

	// Digit-only string int is accepted (strictUint, v11 ctype_digit form).
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes",
		`{"name":"x","mid":"1","source_type":"1","url_page":"http://a/(*)"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("digit-string ints: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	// Missing required fields on create → 422.
	w, _ = doRequest(t, r, http.MethodPost, "/admin/cj-nodes", `{}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty create: status = %d, want 422", w.Code)
	}

	// Numbered list-page over-limit on SAVE → 422 (the MAX_LIST_PAGES boundary).
	w, env = doRequest(t, r, http.MethodPost, "/admin/cj-nodes",
		`{"name":"x","mid":1,"source_type":1,"url_page":"http://a/(*)","pagesize_start":1,"pagesize_end":10001}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("numbered over-limit save: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}
}
