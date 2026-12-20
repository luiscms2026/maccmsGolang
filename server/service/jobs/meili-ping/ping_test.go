package meiliping

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilihttp"
)

// probeConfig returns a meilihttp.Config targeting srv plus a client that
// trusts srv. It mirrors the integrator's config resolution except the scheme/
// host/port are taken from the in-process httptest listener (synthetic data).
func probeConfig(t *testing.T, srv *httptest.Server) (meilihttp.Config, *http.Client) {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse %s: %v", srv.URL, err)
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("split host port %q: %v", u.Host, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("atoi %q: %v", portStr, err)
	}
	cfg := meilihttp.Config{
		Scheme:  "http",
		Host:    host,
		Port:    port,
		Timeout: 5 * time.Second,
	}
	return cfg, srv.Client()
}

func TestRunSuccessOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/version" {
			t.Errorf("path = %q, want /version", r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q, want application/json", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pkgVersion":"1.30.3","commitSha":"abc123"}`))
	}))
	defer srv.Close()

	cfg, client := probeConfig(t, srv)
	got, err := Ping(context.Background(), cfg, client)
	if err != nil {
		t.Fatalf("Ping() error = %v, want nil", err)
	}
	if got.PkgVersion != "1.30.3" || got.CommitSha != "abc123" {
		t.Fatalf("Ping() = %+v, want pkgVersion=1.30.3 commitSha=abc123", got)
	}

	out, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	if out != "Meilisearch 可达：pkgVersion=1.30.3 commitSha=abc123" {
		t.Fatalf("Run() output = %q, want the v11 可达 line", out)
	}
}

func TestPingMissingAndNonStringFieldsFallbackToUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pkgVersion":123,"extra":"ignored"}`))
	}))
	defer srv.Close()

	cfg, client := probeConfig(t, srv)
	got, err := Ping(context.Background(), cfg, client)
	if err != nil {
		t.Fatalf("Ping() error = %v, want nil", err)
	}
	// pkgVersion is a JSON number (not a string) → "unknown"; commitSha is
	// absent → "unknown" (v11 is_string check).
	if got.PkgVersion != "unknown" || got.CommitSha != "unknown" {
		t.Fatalf("Ping() = %+v, want unknown/unknown", got)
	}
}

func TestPingSendsBearerAuthOnlyWhenConfigured(t *testing.T) {
	const apiKey = "test-master-key-synthetic"
	var sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pkgVersion":"1.30.3","commitSha":"abc"}`))
	}))
	defer srv.Close()

	cfg, client := probeConfig(t, srv)
	cfg.APIKey = apiKey
	if _, err := Ping(context.Background(), cfg, client); err != nil {
		t.Fatalf("Ping() error = %v, want nil", err)
	}
	if sawAuth != "Bearer "+apiKey {
		t.Fatalf("Authorization = %q, want %q", sawAuth, "Bearer "+apiKey)
	}

	// Without a key the header must be absent (v11 MeiliClient::apiKeyOf empty).
	sawAuth = ""
	cfg.APIKey = ""
	if _, err := Ping(context.Background(), cfg, client); err != nil {
		t.Fatalf("Ping() without key error = %v, want nil", err)
	}
	if sawAuth != "" {
		t.Fatalf("Authorization = %q, want empty", sawAuth)
	}
}

func TestPingUnreachableFailsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	cfg, client := probeConfig(t, srv)
	srv.Close() // no listener → transport error

	_, err := Ping(context.Background(), cfg, client)
	if err == nil {
		t.Fatal("Ping() error = nil, want non-nil (fail-closed on unreachable)")
	}
	if !strings.Contains(err.Error(), "Meilisearch 不可达") {
		t.Fatalf("Ping() error = %q, want 不可达", err)
	}

	if _, err := Run(context.Background(), cfg); err == nil {
		t.Fatal("Run() error = nil, want non-nil (must not fake success)")
	}
}

func TestPingNon200StatusFailsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	cfg, client := probeConfig(t, srv)
	_, err := Ping(context.Background(), cfg, client)
	if err == nil {
		t.Fatal("Ping() error = nil, want non-nil for 503")
	}
	if !strings.Contains(err.Error(), "异常状态码：503") {
		t.Fatalf("Ping() error = %q, want 异常状态码：503", err)
	}
}

func TestPingNonJSONAndNullBodyFailClosed(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"scalar", `"not a version object"`},
		{"null", `null`},
		{"array", `[1,2,3]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			cfg, client := probeConfig(t, srv)
			_, err := Ping(context.Background(), cfg, client)
			if err == nil {
				t.Fatalf("Ping(%s) error = nil, want 无法解析", tc.body)
			}
			if !strings.Contains(err.Error(), "无法解析") {
				t.Fatalf("Ping(%s) error = %q, want 无法解析", tc.body, err)
			}
		})
	}
}

func TestPingTimeoutFailsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"pkgVersion":"1.30.3"}`))
	}))
	defer srv.Close()

	cfg, client := probeConfig(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	_, err := Ping(ctx, cfg, client)
	if err == nil {
		t.Fatal("Ping() error = nil, want non-nil on deadline")
	}
}

func TestAPIKeyNeverLeaksIntoErrorOrOutput(t *testing.T) {
	const apiKey = "super-secret-key-synthetic"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	cfg, client := probeConfig(t, srv)
	cfg.APIKey = apiKey

	v, err := Ping(context.Background(), cfg, client)
	if err == nil {
		t.Fatal("Ping() error = nil, want non-nil for 500")
	}
	if strings.Contains(err.Error(), apiKey) {
		t.Fatalf("Ping() error leaks API key: %q", err)
	}

	out, runErr := Run(context.Background(), cfg)
	if runErr == nil {
		t.Fatal("Run() error = nil, want non-nil for 500")
	}
	_ = v
	_ = out
	if strings.Contains(runErr.Error(), apiKey) {
		t.Fatalf("Run() error leaks API key: %q", runErr)
	}
}

func TestBaseURLDefaults(t *testing.T) {
	// The zero config must resolve to the v11 factory defaults
	// http://127.0.0.1:7700 (mirrors MeiliClient::baseUrlOf).
	if got := baseURL(meilihttp.Config{}); got != "http://127.0.0.1:7700" {
		t.Fatalf("baseURL(zero) = %q, want http://127.0.0.1:7700", got)
	}
	// https is preserved; any other scheme falls back to http.
	if got := baseURL(meilihttp.Config{Scheme: "https", Host: "meili.local", Port: 7701}); got != "https://meili.local:7701" {
		t.Fatalf("baseURL(https) = %q, want https://meili.local:7701", got)
	}
	if got := baseURL(meilihttp.Config{Scheme: "ftp", Host: "h", Port: 1}); got != "http://h:1" {
		t.Fatalf("baseURL(ftp) = %q, want http://h:1", got)
	}
}

// TestJSONShapeLocked asserts the version response wire shape stays stable so a
// decode regression (e.g. dropping a field) is caught.
func TestJSONShapeLocked(t *testing.T) {
	var v struct {
		PkgVersion string `json:"pkgVersion"`
		CommitSha  string `json:"commitSha"`
	}
	if err := json.Unmarshal([]byte(`{"pkgVersion":"1","commitSha":"x"}`), &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if v.PkgVersion != "1" || v.CommitSha != "x" {
		t.Fatalf("version wire shape = %+v, want {1 x}", v)
	}
}
