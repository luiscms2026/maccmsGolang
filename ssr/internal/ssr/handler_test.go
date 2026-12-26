package ssr_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/pageapi"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/ssr"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return s
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// TestRenderSyntheticTitle drives a fake internal page API that returns a "miss"
// with a synthetic title, and asserts the SSR renders it server-side with
// html/template escaping, a canonical link and no-JS pagination.
func TestRenderSyntheticTitle(t *testing.T) {
	model := page.Model{
		Template:    "page.html",
		Title:       `合成 <影片> "标题" & 详情`,
		Description: "合成描述",
		Canonical:   "https://example.test/vod/42.html",
		Robots:      "index,follow",
		Data: page.Data{
			Items: []page.Item{
				{Title: "第一集 <b>危险</b>", URL: "/play/42-1.html"},
				{Title: "第二集", URL: "/play/42-2.html"},
			},
			Prev: "/vod/page/1.html",
			Next: "/vod/page/3.html",
		},
	}

	api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/pages/resolve" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(mustJSON(t, pageapi.ResolveResponse{Kind: "miss", Page: &model}))
	}))

	client := pageapi.New(api.URL, 2*time.Second)
	h := ssr.NewHandler(client, discardLogger(), 2*time.Second)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://example.test/vod/42.html", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", got)
	}
	body := rec.Body.String()

	// Synthetic title present, and < > & escaped by html/template.
	if !strings.Contains(body, "合成 &lt;影片&gt;") {
		t.Errorf("title not escaped as expected:\n%s", body)
	}
	if !strings.Contains(body, "&amp; 详情") {
		t.Errorf("ampersand not escaped:\n%s", body)
	}
	// Canonical link rendered verbatim (no special chars to escape).
	if !strings.Contains(body, `<link rel="canonical" href="https://example.test/vod/42.html">`) {
		t.Errorf("canonical link missing:\n%s", body)
	}
	// Item content is first-screen and its embedded markup is escaped, not executed.
	if strings.Contains(body, "<b>危险</b>") {
		t.Errorf("item HTML was not escaped (injection risk):\n%s", body)
	}
	if !strings.Contains(body, "第一集") || !strings.Contains(body, "第二集") {
		t.Errorf("item titles missing:\n%s", body)
	}
	// Pagination links exist and do not depend on JS.
	if !strings.Contains(body, `rel="prev" href="/vod/page/1.html"`) {
		t.Errorf("prev link missing:\n%s", body)
	}
	if !strings.Contains(body, `rel="next" href="/vod/page/3.html"`) {
		t.Errorf("next link missing:\n%s", body)
	}
}

func TestFragmentCacheContext(t *testing.T) {
	for _, tc := range []struct {
		path, hx   string
		htmx, ajax bool
	}{
		{"/actor", "TrUe", true, false},
		{"/en/index.php/actor/ajax_show/id/1", "false", false, true},
		{"/vod/ajax_detail/id/2.html", "", false, true},
		{"/actor?ajax=1&ajax_template=true", "1", false, false},
	} {
		api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req pageapi.ResolveRequest
			if r.URL.Path != "/internal/v1/pages/resolve" || json.NewDecoder(r.Body).Decode(&req) != nil || req.HtmxRequest != tc.htmx || req.AjaxTemplate != tc.ajax {
				t.Errorf("%s: unexpected Page API call %s %+v", tc.path, r.URL.Path, req)
			}
			_, _ = w.Write([]byte(`{"kind":"miss","page":{"template":"page.html","title":"fresh","no_store":true},"license":{"version":1}}`))
		}))
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("HX-Request", tc.hx)
		out := httptest.NewRecorder()
		ssr.NewHandler(pageapi.New(api.URL, time.Second), discardLogger(), time.Second).ServeHTTP(out, req)
		if out.Code != 200 || !strings.Contains(out.Body.String(), "fresh") || !strings.Contains(out.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%s: %d %s", tc.path, out.Code, out.Body)
		}
	}
}

// TestBrokenAPIYieldsControlledError points the SSR at an API that is down and
// asserts a 502 with a generic message, a trace id and no leaked internals.
func TestBrokenAPIYieldsControlledError(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	downURL := down.URL
	down.Close() // connection refused from here on

	client := pageapi.New(downURL, 500*time.Millisecond)
	h := ssr.NewHandler(client, discardLogger(), 500*time.Millisecond)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://example.test/vod/42.html", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "页面暂时无法加载") {
		t.Errorf("generic message missing:\n%s", body)
	}
	for _, leak := range []string{"connect", "refused", "goroutine", "stack", "page api"} {
		if strings.Contains(body, leak) {
			t.Errorf("body leaks internal detail %q:\n%s", leak, body)
		}
	}
	if rec.Header().Get("X-Trace-Id") == "" {
		t.Error("expected X-Trace-Id header on controlled error")
	}
}

// TestAPIErrorStatusYieldsControlledError verifies a non-200 upstream response
// never leaks its raw body.
func TestAPIErrorStatusYieldsControlledError(t *testing.T) {
	api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("secret upstream stack trace"))
	}))

	client := pageapi.New(api.URL, 2*time.Second)
	h := ssr.NewHandler(client, discardLogger(), 2*time.Second)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://example.test/vod/42.html", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	body := rec.Body.String()
	if strings.Contains(body, "secret upstream stack trace") {
		t.Errorf("raw upstream body leaked:\n%s", body)
	}
	if !strings.Contains(body, "页面暂时无法加载") {
		t.Errorf("generic message missing:\n%s", body)
	}
}

// TestRedirect verifies a "redirect" resolve result is passed through.
func TestRedirect(t *testing.T) {
	api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(mustJSON(t, pageapi.ResolveResponse{
			Kind:     "redirect",
			Status:   http.StatusMovedPermanently,
			Location: "https://example.test/vod/42.html",
		}))
	}))

	client := pageapi.New(api.URL, 2*time.Second)
	h := ssr.NewHandler(client, discardLogger(), 2*time.Second)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://example.test/vod/42", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMovedPermanently)
	}
	if got := rec.Header().Get("Location"); got != "https://example.test/vod/42.html" {
		t.Errorf("Location = %q", got)
	}
}

// TestHitReplay verifies an already-rendered "hit" is replayed byte-for-byte.
func TestHitReplay(t *testing.T) {
	wantBody := []byte("<!DOCTYPE html><html><body>cached</body></html>")
	api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(mustJSON(t, pageapi.ResolveResponse{
			Kind:        "hit",
			Status:      http.StatusOK,
			ContentType: "text/html; charset=utf-8",
			Body:        wantBody,
		}))
	}))

	client := pageapi.New(api.URL, 2*time.Second)
	h := ssr.NewHandler(client, discardLogger(), 2*time.Second)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://example.test/vod/42.html", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Body.String() != string(wantBody) {
		t.Errorf("body not replayed exactly:\n%s", rec.Body.String())
	}
}

// TestReplayInvalidUpstreamStatusFallsBack asserts an out-of-range upstream
// status on a "hit" does not panic and falls back to 200.
func TestReplayInvalidUpstreamStatusFallsBack(t *testing.T) {
	cases := []struct {
		name   string
		status int
	}{
		{"zero", 0},
		{"negative", -1},
		{"too-low", 99},
		{"interim-100", 100},
		{"interim-199", 199},
		{"invalid-600", 600},
		{"invalid-999", 999},
		{"too-high", 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(mustJSON(t, pageapi.ResolveResponse{
					Kind:        "hit",
					Status:      tc.status,
					ContentType: "text/html",
					Body:        []byte("x"),
				}))
			}))

			client := pageapi.New(api.URL, 2*time.Second)
			h := ssr.NewHandler(client, discardLogger(), 2*time.Second)

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "https://example.test/", nil)
			h.ServeHTTP(rec, req) // must not panic

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
		})
	}
}

// TestRejectInvalidUpstreamStatusFallsBack asserts an out-of-range upstream
// status on a "reject" does not panic and falls back to 404.
func TestRejectInvalidUpstreamStatusFallsBack(t *testing.T) {
	cases := []struct {
		name   string
		status int
	}{
		{"zero", 0},
		{"too-low", 99},
		{"interim-100", 100},
		{"interim-199", 199},
		{"non-error-200", 200},
		{"invalid-600", 600},
		{"invalid-999", 999},
		{"too-high", 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(mustJSON(t, pageapi.ResolveResponse{
					Kind:   "reject",
					Status: tc.status,
				}))
			}))

			client := pageapi.New(api.URL, 2*time.Second)
			h := ssr.NewHandler(client, discardLogger(), 2*time.Second)

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "https://example.test/", nil)
			h.ServeHTTP(rec, req) // must not panic

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
			}
		})
	}
}

// TestNonPositiveTimeoutStillRenders asserts a handler constructed with a
// non-positive timeout falls back to the default instead of cancelling every
// request immediately.
func TestNonPositiveTimeoutStillRenders(t *testing.T) {
	api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(mustJSON(t, pageapi.ResolveResponse{
			Kind: "miss",
			Page: &page.Model{Template: "page.html", Title: "ok"},
		}))
	}))

	client := pageapi.New(api.URL, 2*time.Second)
	h := ssr.NewHandler(client, discardLogger(), 0) // non-positive timeout

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://example.test/", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
}

// TestRejectValidStatusPassesThrough verifies a legal 4xx reject status is kept.
func TestRejectValidStatusPassesThrough(t *testing.T) {
	api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(mustJSON(t, pageapi.ResolveResponse{
			Kind:   "reject",
			Status: http.StatusForbidden,
		}))
	}))

	client := pageapi.New(api.URL, 2*time.Second)
	h := ssr.NewHandler(client, discardLogger(), 2*time.Second)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://example.test/", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

// TestNonPositiveClientTimeoutStillRenders verifies a non-positive client
// timeout falls back to the default instead of failing requests immediately.
func TestNonPositiveClientTimeoutStillRenders(t *testing.T) {
	api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(mustJSON(t, pageapi.ResolveResponse{
			Kind: "miss",
			Page: &page.Model{Template: "page.html", Title: "ok"},
		}))
	}))

	for _, timeout := range []time.Duration{0, -time.Second} {
		client := pageapi.New(api.URL, timeout)
		h := ssr.NewHandler(client, discardLogger(), timeout)

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "https://example.test/", nil)
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("timeout=%s: status = %d, want %d; body=%s", timeout, rec.Code, http.StatusOK, rec.Body.String())
		}
	}
}
