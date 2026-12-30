// Package pageapi is a minimal client for the frontend internal page API.
//
// The only network dependency of the SSR process is this API; the client never
// connects to business storage, the admin backend, Valkey or any PHP service.
package pageapi

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

// resolvePath is the internal resolve endpoint defined by the SSR contract.
const resolvePath = "/internal/v1/pages/resolve"

// maxResponseBytes bounds how much of a resolve response we are willing to read.
const maxResponseBytes = 1 << 20 // 1 MiB

// DefaultTimeout is applied when a non-positive timeout is supplied to New.
// It is shared so callers (e.g. the SSR handler) normalize the same way.
const DefaultTimeout = 3 * time.Second

// Client talks to the frontend internal page API over HTTP.
type Client struct {
	baseURL      string
	serviceToken string
	http         *http.Client
}

// New returns a Client for baseURL (scheme + host, optional trailing slash).
func New(baseURL string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http: &http.Client{
			Timeout: timeout,
			// The resolve endpoint is a plain JSON POST; an HTTP redirect is an
			// unexpected response and must not be followed. Following it would
			// resend the internal request to an arbitrary location and bypass the
			// non-2xx handling below, so surface the 3xx as an ordinary error.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// NewAuthenticated binds the SSR identity only to the configured origin.
func NewAuthenticated(baseURL string, timeout time.Duration, token string) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, fmt.Errorf("page api: require HTTPS or loopback HTTP")
	}
	if key, err := hex.DecodeString(token); err != nil || len(key) != 32 {
		return nil, fmt.Errorf("page api: invalid service configuration")
	}
	c := New(baseURL, timeout)
	c.serviceToken = token
	return c, nil
}

// ResolveRequest is the input to the internal page resolve endpoint.
type ResolveRequest struct {
	ClientIP        string              `json:"client_ip,omitempty"`
	ContentGrant    string              `json:"content_grant,omitempty"`
	MidnightConsent bool                `json:"midnight_consent,omitempty"`
	IfNoneMatch     string              `json:"if_none_match,omitempty"`
	PublishEntered  bool                `json:"publish_entered,omitempty"`
	Method          string              `json:"method"`
	Host            string              `json:"host"`
	Path            string              `json:"path"`
	Query           map[string][]string `json:"query,omitempty"`
	Variant         string              `json:"variant,omitempty"`
	HtmxRequest     bool                `json:"htmx_request,omitempty"`
	AjaxTemplate    bool                `json:"ajax_template,omitempty"`
	// MemberToken is the browser member bearer token (forwarded by the SSR from
	// the request's Authorization header). Empty means guest.
	MemberToken string `json:"member_token,omitempty"`
	// VerifyToken is the content-list verification token from the X-Verify-Token
	// header. Empty means absent.
	VerifyToken string `json:"verify_token,omitempty"`
	// VerifyCookie is the content-list verification cookie (mac_verify_<type>).
	VerifyCookie string `json:"verify_cookie,omitempty"`
}

// ResolveResponse is the result of the internal page resolve endpoint.
type ResolveResponse struct {
	RetryAfter     int             `json:"retry_after,omitempty"`
	Logout         bool            `json:"logout,omitempty"`
	PasswordAction string          `json:"password_action,omitempty"`
	ETag           string          `json:"etag,omitempty"`
	CacheControl   string          `json:"cache_control,omitempty"`
	ServiceWorker  bool            `json:"service_worker,omitempty"`
	PublishEnter   bool            `json:"publish_enter,omitempty"`
	SwitchLang     string          `json:"switch_lang,omitempty"`
	Kind           string          `json:"kind"`
	Status         int             `json:"status,omitempty"`
	Location       string          `json:"location,omitempty"`
	ContentType    string          `json:"content_type,omitempty"`
	Body           []byte          `json:"body,omitempty"`
	Page           *page.Model     `json:"page,omitempty"`
	License        json.RawMessage `json:"license,omitempty"`
}

// Resolve asks the internal API to resolve a page. On non-2xx or transport
// errors it returns an error and never surfaces the raw upstream body, so the
// caller can render a controlled failure without leaking upstream internals.
func (c *Client) Resolve(ctx context.Context, req ResolveRequest) (*ResolveResponse, error) {
	var out ResolveResponse
	if err := c.post(ctx, resolvePath, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Cache echoes a server-issued licence, never a key derived by the renderer.
func (c *Client) Cache(ctx context.Context, license json.RawMessage, body []byte) error {
	if len(license) == 0 || bytes.Equal(license, []byte("null")) {
		return nil
	}
	return c.post(ctx, "/internal/v1/pages/cache", map[string]any{"license": license, "body": body, "content_type": "text/html; charset=utf-8", "status": 200, "cacheable": true}, nil)
}

func (c *Client) post(ctx context.Context, path string, req any, out any) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if c.serviceToken != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.serviceToken)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// Discard (do not surface) the raw upstream body to keep failures controlled.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("page api: status %d", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(out); err != nil {
		return fmt.Errorf("page api: decode: %w", err)
	}
	return nil
}
