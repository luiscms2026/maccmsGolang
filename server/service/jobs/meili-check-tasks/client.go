package meilichecktasks

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilihttp"
)

// HTTPTaskLister is the production Meili transport for
// GET /tasks?indexUids={uid}&limit={limit} (v11 MeiliClient::listTasks). It
// performs exactly one request and reports success or failure; it never retries
// and never decides how a failure degrades (the monitor treats a failure
// fail-closed).
type HTTPTaskLister struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// NewHTTPTaskLister returns an HTTPTaskLister from cfg, mirroring meilihttp.New's
// transport: the connect timeout equals the total timeout (v11
// CURLOPT_CONNECTTIMEOUT == CURLOPT_TIMEOUT) and, for an https scheme with
// ssl_verify disabled, the TLS certificate is not verified (v11 tlsCurlOptions,
// self-signed intranet instances). Zero fields fall back to the meilihttp
// defaults.
func NewHTTPTaskLister(cfg meilihttp.Config) *HTTPTaskLister {
	return &HTTPTaskLister{
		baseURL: baseURL(cfg),
		apiKey:  cfg.APIKey,
		http:    buildClient(cfg),
	}
}

// tasksWire is the decoded GET /tasks response: {results: [...]}. The rest of
// the Meili envelope (total, limit, ...) is ignored.
type tasksWire struct {
	Results []taskWire `json:"results"`
}

// taskWire is one Meili task entry limited to the fields the monitor needs.
type taskWire struct {
	UID    int64           `json:"uid"`
	Status string          `json:"status"`
	Type   string          `json:"type"`
	Error  json.RawMessage `json:"error"`
}

// ListTasks implements TaskLister by issuing GET /tasks?indexUids={uid}&limit={limit}
// and decoding the results array (v11 MeiliClient::listTasks). A transport
// error, non-2xx status, or undecodable body returns a non-nil error. The API
// key is only ever placed in the Authorization header and never in any error.
func (l *HTTPTaskLister) ListTasks(ctx context.Context, uid string, limit int) ([]Task, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		l.baseURL+"/tasks?indexUids="+url.QueryEscape(uid)+"&limit="+strconv.Itoa(limit), nil)
	if err != nil {
		return nil, fmt.Errorf("Meilisearch 请求构造失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if l.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+l.apiKey)
	}

	resp, err := l.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("Meilisearch 请求超时: %w", err)
		}
		return nil, fmt.Errorf("Meilisearch 不可达: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Meilisearch 响应读取失败: %w", err)
	}

	// v11 checks the HTTP status before attempting JSON decode, so a non-2xx
	// status is reported by status code alone (the body is not echoed).
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Meilisearch 返回异常状态码 %d", resp.StatusCode)
	}

	var wire tasksWire
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, fmt.Errorf("Meilisearch 返回内容无法解析: %w", err)
	}

	tasks := make([]Task, 0, len(wire.Results))
	for _, w := range wire.Results {
		tasks = append(tasks, Task{UID: w.UID, Status: w.Status, Type: w.Type, Error: w.Error})
	}
	return tasks, nil
}

// buildClient builds the HTTP client from cfg, mirroring meilihttp.New's
// transport (see NewHTTPTaskLister).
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
// replicates meilihttp's unexported baseURLOf so the task lister and the
// gateway/sync adapters resolve the same address from the same config.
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
