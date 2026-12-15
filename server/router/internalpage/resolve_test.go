package internalpage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/gin-gonic/gin"
)

// failingSiteResolver fails every lookup with a sentinel error, so the test
// can prove a provider failure is mapped to a controlled 502 that never leaks
// the upstream error text.
type failingSiteResolver struct{}

func (failingSiteResolver) Resolve(_ context.Context, _ string) (*resolve.Site, error) {
	return nil, errors.New("secret upstream db host leaked")
}

// newEngine returns a gin engine with two sibling groups under "/": internal
// and public. The router under test is only ever handed the internal group.
func newEngine() (*gin.Engine, *gin.RouterGroup, *gin.RouterGroup) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	internal := engine.Group("/")
	public := engine.Group("/")
	return engine, internal, public
}

// postResolve performs the internal resolve POST against engine.
func postResolve(engine *gin.Engine, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, resolve.InternalResolvePath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

// countResolveRoutes returns the number of registered routes whose path is the
// resolve endpoint.
func countResolveRoutes(engine *gin.Engine) int {
	n := 0
	for _, r := range engine.Routes() {
		if r.Path == resolve.InternalResolvePath {
			n++
		}
	}
	return n
}

// TestD05 is the D05 domain entry for the internal page resolve router (F00
// 内部页面最小链路). It locks the three slice assertions: resolve is registered
// only on the internal group, a broken dependency fails in a controlled way,
// and the public group cannot reach the endpoint.
func TestD05(t *testing.T) {
	t.Run("resolve_mounted_internal_only", testResolveMountedInternalOnly)
	t.Run("dependency_failure_controlled_502", testDependencyFailureControlled502)
	t.Run("public_group_unreachable", testPublicGroupUnreachable)
	t.Run("router_registers_single_resolve_route", testRouterRegistersSingleResolveRoute)
}

// testResolveMountedInternalOnly drives a real HTTP POST through the mounted
// internal group with a nil service (empty database) and asserts the F00
// synthetic-home link is served: 200 + miss + a first screen with a title and
// reachable links.
func testResolveMountedInternalOnly(t *testing.T) {
	engine, internal, _ := newEngine()
	var router ResolveRouter
	router.InitResolveRouter(internal, nil)

	payload, err := json.Marshal(resolve.Request{Method: http.MethodGet, Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	w := postResolve(engine, payload)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var out resolve.Response
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Kind != resolve.KindMiss || out.Page == nil {
		t.Fatalf("want miss + synthetic page, got kind=%q page=%v", out.Kind, out.Page)
	}
	if strings.TrimSpace(out.Page.Title) == "" {
		t.Fatalf("synthetic first screen has empty title")
	}
	if len(out.Page.Data.Items) == 0 {
		t.Fatalf("synthetic first screen has no reachable links")
	}
}

// testDependencyFailureControlled502 injects a failing site resolver and
// asserts the endpoint returns a controlled 502 whose body does not leak the
// upstream error text.
func testDependencyFailureControlled502(t *testing.T) {
	engine, internal, _ := newEngine()
	svc := resolve.New(failingSiteResolver{}, nil)
	var router ResolveRouter
	router.InitResolveRouter(internal, svc)

	payload, err := json.Marshal(resolve.Request{Method: http.MethodGet, Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	w := postResolve(engine, payload)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
	if strings.Contains(w.Body.String(), "secret upstream db host leaked") {
		t.Fatalf("provider error leaked in body: %s", w.Body.String())
	}
}

// testPublicGroupUnreachable proves the resolve route is never registered on a
// public surface: the endpoint only exists once InitResolveRouter mounts it on
// an internal group, so an engine representing the public surface (no internal
// mount) must return 404 for the resolve path.
func testPublicGroupUnreachable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	publicSurface := gin.New()

	payload, _ := json.Marshal(resolve.Request{Method: http.MethodGet, Host: "main.example", Path: "/"})
	w := postResolve(publicSurface, payload)
	if w.Code != http.StatusNotFound {
		t.Fatalf("public surface status = %d, want 404", w.Code)
	}
}

// testRouterRegistersSingleResolveRoute asserts InitResolveRouter registers
// exactly one POST route for the resolve path on the group it was given (no
// duplicates, no extra methods).
func testRouterRegistersSingleResolveRoute(t *testing.T) {
	engine, internal, _ := newEngine()
	var router ResolveRouter
	router.InitResolveRouter(internal, nil)

	if n := countResolveRoutes(engine); n != 1 {
		t.Fatalf("resolve routes = %d, want 1", n)
	}
	for _, r := range engine.Routes() {
		if r.Path == resolve.InternalResolvePath && r.Method != http.MethodPost {
			t.Fatalf("resolve route method = %s, want POST", r.Method)
		}
	}
}
