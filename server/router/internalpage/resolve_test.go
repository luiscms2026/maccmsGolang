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

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/pagecache"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/gin-gonic/gin"
)

type failingSiteResolver struct{}

func (failingSiteResolver) Resolve(context.Context, string) (*resolve.Site, error) {
	return nil, errors.New("private upstream detail")
}

func TestD05(t *testing.T) {
	token := strings.Repeat("ab", 32)
	cache := cachewrite.New(cachewrite.Config{})
	for _, invalid := range []string{"", "short", strings.Repeat("!", 64)} {
		if _, err := New(invalid, nil, cache); err == nil {
			t.Fatal("accepted invalid service config")
		}
	}
	newEngine := func(s *resolve.Service) *gin.Engine {
		e, err := New(token, s, cache)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	internal := newEngine(nil)
	public := gin.New()
	public.GET("/health", func(c *gin.Context) { c.Status(200) })
	public.POST("/admin/example", func(c *gin.Context) { c.Status(403) })
	post := func(e *gin.Engine, path string, body string, headers ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		for _, h := range headers {
			r.Header.Add("Authorization", h)
		}
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		return w
	}
	auth := "Bearer " + token
	t.Run("public_group_unreachable", func(t *testing.T) {
		for _, path := range []string{resolve.InternalResolvePath, pagecache.InternalCachePath} {
			if post(public, path, "{}", auth).Code != 404 {
				t.Fatal(path)
			}
			for _, values := range [][]string{nil, {"Bearer admin"}, {auth, auth}} {
				w := post(internal, path, "{", values...)
				if w.Code != 401 || strings.Contains(w.Body.String(), token) {
					t.Fatalf("%s: expected rejection before JSON decode, got %d", path, w.Code)
				}
			}
			if post(internal, path, "{", auth).Code != 400 {
				t.Fatal("authorized request did not reach decoder")
			}
		}
	})
	payload := `{"method":"GET","host":"main.example","path":"/"}`
	t.Run("resolve_mounted_internal_only", func(t *testing.T) {
		w := post(internal, resolve.InternalResolvePath, payload, auth)
		var out resolve.Response
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Kind != resolve.KindMiss || out.Page == nil || strings.TrimSpace(out.Page.Title) == "" || len(out.Page.Data.Items) == 0 {
			t.Fatal("missing synthetic home")
		}
		w = post(internal, pagecache.InternalCachePath, `{"body":"b2s=","status":200,"cacheable":false}`, auth)
		if w.Code != 200 || w.Body.String() != "ok" {
			t.Fatal("discarded write changed generated response")
		}
	})
	t.Run("dependency_failure_controlled_502", func(t *testing.T) {
		w := post(newEngine(resolve.New(failingSiteResolver{}, nil)), resolve.InternalResolvePath, payload, auth)
		if w.Code != 502 || bytes.Contains(w.Body.Bytes(), []byte("private upstream detail")) {
			t.Fatal("unexpected error response")
		}
	})
	t.Run("router_registers_single_resolve_route", func(t *testing.T) {
		if len(internal.Routes()) != 2 {
			t.Fatal(internal.Routes())
		}
		for _, r := range internal.Routes() {
			if r.Method != http.MethodPost {
				t.Fatal(r.Method)
			}
		}
	})
}
