package meiliping

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilihttp"
)

// Version is the `GET /version` projection the command echoes (v11
// MeiliPing::ping). Fields that are absent or not JSON strings are reported as
// the v11 "unknown" fallback.
type Version struct {
	PkgVersion string
	CommitSha  string
}

// Run probes `GET /version` against the Meili instance described by cfg and
// returns the v11 command output. A nil error means exit 0 (reachable); any
// non-nil error means the probe failed and must surface as a non-zero exit code
// (fail-closed) — it is never converted into a fake success.
func Run(ctx context.Context, cfg meilihttp.Config) (string, error) {
	v, err := Ping(ctx, cfg, nil)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Meilisearch 可达：pkgVersion=%s commitSha=%s", v.PkgVersion, v.CommitSha), nil
}

// Ping performs the actual `GET /version` probe. client is the HTTP client; a
// nil client is built from cfg (timeout, connect-timeout and TLS options
// mirroring meilihttp.New). It returns the parsed version on success and a
// non-nil error on any failure — unreachable host, transport error, timeout,
// non-2xx status, or an undecodable/non-object body. The API key is only ever
// placed in the Authorization header and never in any returned error or output.
func Ping(ctx context.Context, cfg meilihttp.Config, client *http.Client) (Version, error) {
	if client == nil {
		client = buildClient(cfg)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL(cfg)+"/version", nil)
	if err != nil {
		return Version{}, fmt.Errorf("Meilisearch 不可达：无法初始化 HTTP 请求: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Version{}, fmt.Errorf("Meilisearch 请求超时: %w", err)
		}
		return Version{}, fmt.Errorf("Meilisearch 不可达: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return Version{}, fmt.Errorf("Meilisearch 响应读取失败: %w", err)
	}

	// v11 MeiliPing checks the HTTP status before attempting JSON decode, so a
	// non-2xx status is reported by status code alone (the body is not echoed).
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Version{}, fmt.Errorf("Meilisearch 返回异常状态码：%d", resp.StatusCode)
	}

	// v11 json_decode($body, true) must yield an array (JSON object). A top-level
	// `null` decodes to a nil map without error and must be rejected; a scalar or
	// array body fails to decode into the map and is rejected by the unmarshal
	// error.
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil || data == nil {
		return Version{}, errors.New("Meilisearch 返回内容无法解析")
	}

	return Version{
		PkgVersion: stringField(data, "pkgVersion"),
		CommitSha:  stringField(data, "commitSha"),
	}, nil
}

// buildClient builds the HTTP client from cfg, mirroring meilihttp.New's
// transport: the connect timeout equals the total timeout (v11
// CURLOPT_CONNECTTIMEOUT == CURLOPT_TIMEOUT) and, for an https scheme with
// ssl_verify disabled, the TLS certificate is not verified (v11
// tlsCurlOptions, self-signed intranet instances).
func buildClient(cfg meilihttp.Config) *http.Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = meilihttp.DefaultTimeout
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext
	if cfg.Scheme == "https" && !cfg.SSLVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // v11 ssl_verify=0 for self-signed intranet
	}

	return &http.Client{Timeout: timeout, Transport: transport}
}

// baseURL builds the Meili base URL, mirroring v11 MeiliClient::baseUrlOf with
// the factory defaults applied (scheme http, host 127.0.0.1, port 7700). It
// replicates meilihttp's unexported baseURLOf so the probe and the gateway/sync
// adapters resolve the same address from the same config.
func baseURL(cfg meilihttp.Config) string {
	scheme := cfg.Scheme
	if scheme != "https" {
		scheme = meilihttp.DefaultScheme
	}
	host := cfg.Host
	if host == "" {
		host = meilihttp.DefaultHost
	}
	port := cfg.Port
	if port <= 0 {
		port = meilihttp.DefaultPort
	}
	return fmt.Sprintf("%s://%s:%d", scheme, host, port)
}

// stringField returns the string value of key, or the v11 "unknown" fallback
// when the value is absent or not a JSON string (v11 is_string check; an empty
// string is still a string and is echoed verbatim).
func stringField(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return "unknown"
}
