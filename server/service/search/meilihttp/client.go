package meilihttp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/gateway"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

// Defaults mirroring the v11 config.meili factory values (ConfigService.php):
// scheme http, host 127.0.0.1, port 7700, timeout 8s, ssl_verify true.
const (
	DefaultScheme  = "http"
	DefaultHost    = "127.0.0.1"
	DefaultPort    = 7700
	DefaultTimeout = 8 * time.Second
)

// maxErrorBody is the maximum number of response-body bytes included in a
// non-2xx error message, so diagnostics never balloon or leak a full payload.
const maxErrorBody = 512

// Config holds the transport-level Meilisearch settings resolved from the
// config.meili scope, mirroring v11 MeiliClient::baseUrlOf / apiKeyOf /
// tlsCurlOptions. The integrator resolves these from the Valkey-backed
// ConfigService; the master-key precedence (.env MEILI_MASTER_KEY first, then
// meili.api_key) is applied before constructing this value. Zero fields fall
// back to the factory defaults above.
type Config struct {
	// Scheme is "http" or "https" (anything other than "https" is treated as
	// http, v11 baseUrlOf). Empty → DefaultScheme.
	Scheme string
	// Host is the Meili host (v11 meili.host). Empty → DefaultHost.
	Host string
	// Port is the Meili port (v11 meili.port). <= 0 → DefaultPort.
	Port int
	// Timeout is the per-request timeout (v11 meili.timeout, in seconds).
	// <= 0 → DefaultTimeout.
	Timeout time.Duration
	// APIKey is the Meili master key (v11 apiKeyOf: env MEILI_MASTER_KEY
	// first, then meili.api_key). Empty → no Authorization header.
	APIKey string
	// SSLVerify mirrors meili.ssl_verify. When false and Scheme is https the
	// TLS certificate is not verified (v11 tlsCurlOptions, self-signed
	// intranet instances). Ignored for http.
	SSLVerify bool
}

// Client is the production Meili HTTP adapter satisfying both gateway.Client
// (read/search) and meilisync.Client (write/add-delete). It performs a single
// request and returns a non-nil error on any transport or protocol failure; it
// never retries and never decides how a failure degrades.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// Compile-time interface conformance: one adapter serves both the read-side
// gateway and the write-side sync boundaries.
var (
	_ gateway.Client   = (*Client)(nil)
	_ meilisync.Client = (*Client)(nil)
)

// New returns a Client from cfg. A zero Config targets http://127.0.0.1:7700
// with the default 8s timeout and no API key.
func New(cfg Config) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	// v11 CURLOPT_CONNECTTIMEOUT is the same value as the total timeout.
	transport.DialContext = (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext
	if cfg.Scheme == "https" && !cfg.SSLVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // v11 ssl_verify=0 for self-signed intranet
	}

	return &Client{
		baseURL: baseURLOf(cfg),
		apiKey:  cfg.APIKey,
		http:    &http.Client{Timeout: timeout, Transport: transport},
	}
}

// baseURLOf builds the Meili base URL, mirroring v11 MeiliClient::baseUrlOf
// with the ConfigService factory defaults applied.
func baseURLOf(cfg Config) string {
	scheme := cfg.Scheme
	if scheme != "https" {
		scheme = DefaultScheme
	}
	host := cfg.Host
	if host == "" {
		host = DefaultHost
	}
	port := cfg.Port
	if port <= 0 {
		port = DefaultPort
	}
	return fmt.Sprintf("%s://%s:%d", scheme, host, port)
}

// Search performs POST /indexes/{uid}/search and decodes the
// {hits, estimatedTotalHits} response, mirroring v11 MeiliClient::search. Hits
// are returned verbatim in Meili relevance order; the gateway's mapResponse
// filters hits missing mid/rid and applies the total fallback. Any transport or
// protocol failure returns a non-nil error (the gateway folds it into the MySQL
// fallback).
func (c *Client) Search(ctx context.Context, uid string, params gateway.SearchParams) (gateway.SearchResponse, error) {
	var resp searchResponseWire
	err := c.do(ctx, http.MethodPost, "/indexes/"+uid+"/search", searchRequest{
		Q:                    params.Q,
		Filter:               params.Filter,
		Limit:                params.Limit,
		Offset:               params.Offset,
		AttributesToRetrieve: params.AttributesToRetrieve,
	}, &resp)
	if err != nil {
		return gateway.SearchResponse{}, err
	}

	hits := make([]gateway.RawHit, 0, len(resp.Hits))
	for _, h := range resp.Hits {
		hits = append(hits, gateway.RawHit{Mid: h.Mid, Rid: h.Rid})
	}
	return gateway.SearchResponse{Hits: hits, EstimatedTotalHits: resp.EstimatedTotalHits}, nil
}

// AddOrUpdateDocuments performs POST /indexes/{uid}/documents?primaryKey=id,
// mirroring v11 MeiliClient::addOrUpdateDocuments. A nil or empty docs slice is
// a no-op (no HTTP request is made).
func (c *Client) AddOrUpdateDocuments(ctx context.Context, uid string, docs []map[string]any) error {
	if len(docs) == 0 {
		return nil
	}
	return c.do(ctx, http.MethodPost, "/indexes/"+uid+"/documents?primaryKey=id", docs, &json.RawMessage{})
}

// DeleteDocuments performs POST /indexes/{uid}/documents/delete-batch, mirroring
// v11 MeiliClient::deleteDocuments. A nil or empty ids slice is a no-op.
func (c *Client) DeleteDocuments(ctx context.Context, uid string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return c.do(ctx, http.MethodPost, "/indexes/"+uid+"/documents/delete-batch", ids, &json.RawMessage{})
}

// searchRequest is the Meili /search request body wire shape (v11
// MeiliSearchGateway::search's $params). gateway.SearchParams carries no json
// tags, so the adapter owns the exact key names the Meili API expects.
type searchRequest struct {
	Q                    string   `json:"q"`
	Filter               string   `json:"filter"`
	Limit                int      `json:"limit"`
	Offset               int      `json:"offset"`
	AttributesToRetrieve []string `json:"attributesToRetrieve"`
}

// searchResponseWire is the decoded Meili /search response the adapter reads.
// Only the two fields the gateway consumes are decoded; the rest of the Meili
// envelope (processingTimeMs, query, ...) is ignored.
type searchResponseWire struct {
	Hits               []rawHitWire `json:"hits"`
	EstimatedTotalHits *int         `json:"estimatedTotalHits"`
}

// rawHitWire is one Meili hit limited to the two fields the gateway needs.
type rawHitWire struct {
	Mid int `json:"mid"`
	Rid int `json:"rid"`
}

// do performs one JSON request against the configured Meili base URL and decodes
// the response body into out. It mirrors v11 MeiliClient::request: Accept is
// always set, Content-Type is set only when there is a body, and the
// Authorization bearer header is set only when a key is configured. A transport
// error (unreachable/timeout), a non-2xx status, or an undecodable body all
// return a non-nil error.
func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var bodyBytes []byte
	if body != nil {
		b, err := marshalBody(body)
		if err != nil {
			return fmt.Errorf("Meilisearch 请求体编码失败: %w", err)
		}
		bodyBytes = b
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("Meilisearch 请求构造失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if bodyBytes != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("Meilisearch 请求超时: %w", err)
		}
		return fmt.Errorf("Meilisearch 不可达: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("Meilisearch 响应读取失败: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Meilisearch 返回异常状态码 %d: %s", resp.StatusCode, truncateBody(data))
	}

	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("Meilisearch 返回内容无法解析: %w", err)
	}
	return nil
}

// marshalBody encodes a request body like v11 json_encode with
// JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES: no HTML escaping, so <, >, &
// and non-ASCII bytes pass through verbatim.
func marshalBody(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if n := len(b); n > 0 && b[n-1] == '\n' {
		b = b[:n-1]
	}
	return b, nil
}

// truncateBody caps a response body for inclusion in an error message.
func truncateBody(data []byte) string {
	if len(data) > maxErrorBody {
		return string(data[:maxErrorBody]) + "..."
	}
	return string(data)
}
