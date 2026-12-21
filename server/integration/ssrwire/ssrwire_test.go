// Package ssrwire is the F00 cross-process integration slice. It composes the
// two real processes that make up the frontend internal page loop — the server
// internal-page listener (server/router/internalpage: resolve + cache) and the
// real SSR renderer (ssr/cmd/ssr, built from source as a subprocess) — and
// verifies them over real loopback HTTP:
//
//   - resolve: an empty-database SSR request renders the synthetic home with a
//     readable, navigable first screen (no JavaScript, no DB credentials);
//   - cache: the internal cache write endpoint replays the generated body and
//     never writes a private page into the shared cache;
//   - dependency failure: when the internal API is unreachable the SSR returns
//     a controlled 502 and never falls back to the admin backend;
//   - legal states: the service identity is enforced before JSON decode
//     (401), a bare detail path redirects (301), and a detail route with no
//     business data rejects (404).
//
// The two modules are intentionally kept apart: this package never imports any
// github.com/luiscms2026/maccmsGolang/ssr/internal/... package. The SSR is a
// real process, so the only contract between the two is the JSON wire encoding
// and the loopback HTTP endpoints, exactly as in production.
package ssrwire

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/pagecache"
	"github.com/flipped-aurora/gin-vue-admin/server/router/internalpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/gin-gonic/gin"
)

// serviceToken builds a synthetic 64-hex-char service identity (32 bytes) for
// isolated tests only. It is never a real secret and is never written out.
func serviceToken(s string) string {
	if len(s) != 2 {
		panic("serviceToken seed must be exactly two hex chars")
	}
	return strings.Repeat(s, 32)
}

// ssrModuleDir locates the ssr module (the directory holding ssr/go.mod) by
// walking up from this test file. This keeps the cross-process test robust
// whether the repo is checked out as <root>/server + <root>/ssr or the server
// module is copied next to a sibling ssr/ directory inside the test container.
func ssrModuleDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(file)
	for {
		candidate := filepath.Join(dir, "ssr")
		if _, err := os.Stat(filepath.Join(candidate, "go.mod")); err == nil {
			abs, err := filepath.Abs(candidate)
			if err != nil {
				t.Fatalf("resolve ssr module dir: %v", err)
			}
			return abs
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Fatal("ssr module not found: no ssr/go.mod alongside this tree")
	return ""
}

// buildSSRBinary compiles the real SSR renderer (ssr/cmd/ssr) from source into
// a temporary binary. The ssr module has no external dependencies, so the
// build needs no module download.
func buildSSRBinary(t *testing.T, ssrDir string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "ssr")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/ssr")
	cmd.Dir = ssrDir
	cmd.Env = append(os.Environ(),
		"GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("building ssr binary: %v\n%s", err, out)
	}
	return bin
}

// stubStateChecker is a synthetic authoritative-state re-check for the
// cachewrite service: a fixed version and online, so a well-formed cacheable
// licence is actually persisted and the store can be observed.
type stubStateChecker struct{ state cachewrite.State }

func (s stubStateChecker) Check(context.Context, cachewrite.License) (cachewrite.State, error) {
	return s.state, nil
}

// testServer is the real server internal-page listener (resolve + cache) plus
// the in-memory cache store it writes through.
type testServer struct {
	srv   *httptest.Server
	store *cachewrite.MemoryStore
}

// startServer builds and serves the real internalpage engine on a loopback
// address. resolve.New(nil, nil) models an empty database: the home route
// becomes the synthetic home and every other route is a reject/redirect with
// no business data.
func startServer(t *testing.T, tok string) *testServer {
	return startServerWithNav(t, tok, nil)
}

// startServerWithNav is startServer with an optional channel-nav renderer wired
// into the resolve service (nil = no channel nav).
func startServerWithNav(t *testing.T, tok string, nav resolve.ChannelNavRenderer) *testServer {
	t.Helper()
	store := cachewrite.NewMemoryStore()
	cacheSvc := cachewrite.New(cachewrite.Config{
		Policy: cachepolicy.New(cachepolicy.Config{Enabled: true}),
		Store:  store,
		State:  stubStateChecker{state: cachewrite.State{Version: 1, Online: true}},
	})
	svc := resolve.New(nil, nil)
	if nav != nil {
		svc = svc.WithChannelNav(nav)
	}
	engine, err := internalpage.New(tok, svc, cacheSvc)
	if err != nil {
		t.Fatalf("internalpage.New: %v", err)
	}
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return &testServer{srv: srv, store: store}
}

// syncBuffer is a mutex-guarded string buffer so the stderr scanner goroutine
// and the test goroutine can share diagnostics without a data race.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// ssrProcess is a running SSR binary plus the channel closed once its stderr
// is fully drained (the process has exited).
type ssrProcess struct {
	cmd     *exec.Cmd
	addr    string
	logDone chan struct{}
	diag    *syncBuffer
}

// startSSRProcess launches the real SSR binary pointed at apiBase, binding an
// ephemeral loopback port, and waits for its "ssr starting" log line. The
// service identity is injected as an environment variable, exactly as the SSR
// command consumes it.
func startSSRProcess(t *testing.T, bin, apiBase, tok string) *ssrProcess {
	t.Helper()
	cmd := exec.Command(bin,
		"-addr", "127.0.0.1:0",
		"-api-base", apiBase,
		"-api-timeout", "5s",
		"-shutdown-timeout", "5s",
	)
	cmd.Env = append(os.Environ(), "SSR_INTERNAL_SERVICE_TOKEN="+tok)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatalf("stderr pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start ssr: %v", err)
	}

	diag := &syncBuffer{}
	addrCh := make(chan string, 1)
	logDone := make(chan struct{})
	go func() {
		defer close(logDone)
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			_, _ = diag.Write([]byte(line + "\n"))
			if a, ok := parseSSRAddr(line); ok {
				select {
				case addrCh <- a:
				default:
				}
			}
		}
	}()

	proc := &ssrProcess{cmd: cmd, logDone: logDone, diag: diag}
	select {
	case proc.addr = <-addrCh:
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("ssr did not log startup; stderr:\n%s", diag.String())
	}

	t.Cleanup(func() {
		if proc.cmd.Process != nil {
			_ = proc.cmd.Process.Signal(os.Interrupt)
		}
		select {
		case <-proc.logDone:
		case <-time.After(5 * time.Second):
			_ = proc.cmd.Process.Kill()
			<-proc.logDone
		}
		_ = proc.cmd.Wait()
	})
	return proc
}

// parseSSRAddr extracts the bound address from an "ssr starting" log line.
// slog TextHandler may or may not quote the value, so both are handled.
func parseSSRAddr(line string) (string, bool) {
	if !strings.Contains(line, `msg="ssr starting"`) {
		return "", false
	}
	const marker = "addr="
	i := strings.Index(line, marker)
	if i < 0 {
		return "", false
	}
	rest := line[i+len(marker):]
	if strings.HasPrefix(rest, `"`) {
		rest = rest[1:]
		if j := strings.IndexByte(rest, '"'); j >= 0 {
			return rest[:j], true
		}
		return "", false
	}
	if j := strings.IndexAny(rest, " \t"); j >= 0 {
		rest = rest[:j]
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}

// get performs an HTTP GET. When followRedirect is false the client returns
// the 3xx response instead of following it, so redirect verdicts are observed.
func get(t *testing.T, url string, followRedirect bool) (*http.Response, string) {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	if !followRedirect {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, string(b)
}

// postCache drives the real internal cache endpoint over loopback HTTP with
// the given service identity, returning the raw response.
func postCache(t *testing.T, baseURL, tok string, req pagecache.Request) (*http.Response, string) {
	t.Helper()
	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal cache request: %v", err)
	}
	httpReq, err := http.NewRequest(http.MethodPost, baseURL+pagecache.InternalCachePath, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("new cache request: %v", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+tok)
	httpReq.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		t.Fatalf("POST cache: %v", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read cache body: %v", err)
	}
	return resp, string(b)
}

// cacheRequest is a canonical cacheable guest render of a public page.
func cacheRequest() pagecache.Request {
	return pagecache.Request{
		License: pagecache.License{
			Domain:       "example.com",
			Lang:         "zh-Hans",
			Route:        "/vod/42",
			Query:        map[string]any{"page": "2"},
			AllowedKeys:  []string{"page"},
			TemplatePack: "default",
			Req:          pagecache.RequestContext{},
			PageType:     "detail",
			Version:      1,
			ExpiresAt:    time.Now().Add(time.Hour),
		},
		Body:        []byte("<html>rendered</html>"),
		ContentType: "text/html; charset=utf-8",
		Status:      200,
		Cacheable:   true,
	}
}

// TestD05 is the D05/F00 domain entry for the cross-process internal page loop.
func TestD05(t *testing.T) {
	gin.SetMode(gin.ReleaseMode) // keep gin debug route noise out of the evidence
	ssrDir := ssrModuleDir(t)
	bin := buildSSRBinary(t, ssrDir)
	tok := serviceToken("ab")

	t.Run("resolve_synthetic_home_cross_process", func(t *testing.T) {
		srv := startServer(t, tok)
		proc := startSSRProcess(t, bin, srv.srv.URL, tok)

		resp, body := get(t, "http://"+proc.addr+"/", true)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("home status = %d, want 200; body:\n%s", resp.StatusCode, body)
		}
		// Readable first screen: the synthetic title and its navigable links
		// must be present in the server-rendered HTML without JavaScript.
		for _, want := range []string{"合成首页", `href="/vod/1.html"`, "影片", `href="/type/1.html"`, `href="/art/1.html"`} {
			if !strings.Contains(body, want) {
				t.Fatalf("synthetic home missing %q; body:\n%s", want, body)
			}
		}
	})

	t.Run("channel_nav_cross_process", func(t *testing.T) {
		srv := startServerWithNav(t, tok, resolve.DefaultChannelNavRenderer{Pages: resolve.HomePageTree{}})
		proc := startSSRProcess(t, bin, srv.srv.URL, tok)

		resp, body := get(t, "http://"+proc.addr+"/", true)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("home status = %d, want 200; body:\n%s", resp.StatusCode, body)
		}
		// The server-rendered channel nav reaches the SSR first screen: the nav
		// wrapper and its fixed desktop icon <img> links (and the served .svg
		// assets) are present without JavaScript.
		for _, want := range []string{
			`<div class="channel-nav">`,
			`data-channel-nav`,
			`page-builder-components/channel_strip/icons/channel-hot.svg`,
			`data-lang="string_rank"`,
			`data-lang="string_gbook"`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("channel nav missing %q; body:\n%s", want, body)
			}
		}
		// The SSR serves the five desktop icon .svg assets.
		iconResp, _ := get(t, "http://"+proc.addr+"/page-builder-components/channel_strip/icons/channel-hot.svg", true)
		if iconResp.StatusCode != http.StatusOK || iconResp.Header.Get("Content-Type") != "image/svg+xml" {
			t.Fatalf("channel-hot.svg = %d %q, want 200 image/svg+xml", iconResp.StatusCode, iconResp.Header.Get("Content-Type"))
		}
	})

	t.Run("resolve_redirect_and_reject", func(t *testing.T) {
		srv := startServer(t, tok)
		proc := startSSRProcess(t, bin, srv.srv.URL, tok)

		// Bare detail path: the route gate redirects to the canonical .html
		// form before any content is read.
		resp, _ := get(t, "http://"+proc.addr+"/vod/42", false)
		if resp.StatusCode != http.StatusMovedPermanently {
			t.Fatalf("bare detail status = %d, want 301", resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "/vod/42.html" {
			t.Fatalf("redirect location = %q, want /vod/42.html", loc)
		}

		// Canonical detail with no business data: a controlled 404 reject.
		resp, body := get(t, "http://"+proc.addr+"/vod/42.html", true)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("detail status = %d, want 404; body:\n%s", resp.StatusCode, body)
		}
		if !strings.Contains(body, "请求被拒绝") {
			t.Fatalf("reject body missing controlled message; body:\n%s", body)
		}
	})

	t.Run("dependency_failure_controlled_502", func(t *testing.T) {
		// Reserve then close a loopback port so the SSR's internal API is
		// unreachable, exactly like a crashed/stopped server dependency.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("reserve port: %v", err)
		}
		deadURL := "http://" + ln.Addr().String()
		_ = ln.Close()

		proc := startSSRProcess(t, bin, deadURL, tok)
		resp, body := get(t, "http://"+proc.addr+"/", true)
		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("dependency-failure status = %d, want 502; body:\n%s", resp.StatusCode, body)
		}
		if !strings.Contains(body, "页面暂时无法加载") {
			t.Fatalf("controlled 502 missing generic message; body:\n%s", body)
		}
		// The controlled failure must never leak an admin/backend fallback or
		// fabricate a home page.
		if strings.Contains(body, "/admin") || strings.Contains(body, "合成首页") {
			t.Fatalf("controlled 502 leaked admin fallback or fabricated content; body:\n%s", body)
		}
	})

	t.Run("service_auth_enforced", func(t *testing.T) {
		srv := startServer(t, tok)

		// A request carrying no service identity is rejected before JSON decode.
		noAuth, err := http.NewRequest(http.MethodPost, srv.srv.URL+resolve.InternalResolvePath,
			strings.NewReader(`{"method":"GET","host":"main.example","path":"/"}`))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(noAuth)
		if err != nil {
			t.Fatalf("no-auth request: %v", err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || strings.Contains(string(b), tok) {
			t.Fatalf("no-auth resolve status = %d (body %s), want 401 without the token", resp.StatusCode, b)
		}

		// The real SSR started with a wrong (valid-format, different) service
		// identity gets 401 from the server and must turn it into a controlled
		// 502, never a rendered page.
		proc := startSSRProcess(t, bin, srv.srv.URL, serviceToken("cd"))
		resp, body := get(t, "http://"+proc.addr+"/", true)
		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("wrong-token status = %d, want 502; body:\n%s", resp.StatusCode, body)
		}
		if strings.Contains(body, "合成首页") {
			t.Fatalf("wrong-token request rendered a page; body:\n%s", body)
		}
	})

	t.Run("cache_endpoint_cross_process", func(t *testing.T) {
		srv := startServer(t, tok)

		// A cacheable 200 render of a public page is written under the
		// server-derived key and the generated response is replayed verbatim.
		req := cacheRequest()
		resp, body := postCache(t, srv.srv.URL, tok, req)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("cache status = %d, want 200", resp.StatusCode)
		}
		if body != "<html>rendered</html>" {
			t.Fatalf("cache body = %q, want the generated response verbatim", body)
		}
		if srv.store.Len() != 1 {
			t.Fatalf("store holds %d keys after a public cacheable write, want 1", srv.store.Len())
		}

		// A private render (cacheable=false) is replayed but never written to
		// the shared cache (私有页面不得写).
		private := cacheRequest()
		private.Cacheable = false
		resp, body = postCache(t, srv.srv.URL, tok, private)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("private cache status = %d, want 200", resp.StatusCode)
		}
		if body != "<html>rendered</html>" {
			t.Fatalf("private cache body = %q, want the generated response verbatim", body)
		}
		if srv.store.Len() != 1 {
			t.Fatalf("store holds %d keys after a private write, want 1 (private never written)", srv.store.Len())
		}
	})
}
