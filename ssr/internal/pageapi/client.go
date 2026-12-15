// Package pageapi is a minimal client for the frontend internal page API.
//
// The only network dependency of the SSR process is this API; the client never
// connects to business storage, the admin backend, Valkey or any PHP service.
package pageapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	baseURL string
	http    *http.Client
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

// ResolveRequest is the input to the internal page resolve endpoint.
type ResolveRequest struct {
	Method  string              `json:"method"`
	Host    string              `json:"host"`
	Path    string              `json:"path"`
	Query   map[string][]string `json:"query,omitempty"`
	Variant string              `json:"variant,omitempty"`
}

// ResolveResponse is the result of the internal page resolve endpoint.
type ResolveResponse struct {
	Kind        string      `json:"kind"`
	Status      int         `json:"status,omitempty"`
	Location    string      `json:"location,omitempty"`
	ContentType string      `json:"content_type,omitempty"`
	Body        []byte      `json:"body,omitempty"`
	Page        *page.Model `json:"page,omitempty"`
}

// Resolve asks the internal API to resolve a page. On non-2xx or transport
// errors it returns an error and never surfaces the raw upstream body, so the
// caller can render a controlled failure without leaking upstream internals.
func (c *Client) Resolve(ctx context.Context, req ResolveRequest) (*ResolveResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+resolvePath, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// Discard (do not surface) the raw upstream body to keep failures controlled.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("page api: status %d", resp.StatusCode)
	}

	var out ResolveResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&out); err != nil {
		return nil, fmt.Errorf("page api: decode: %w", err)
	}
	return &out, nil
}
