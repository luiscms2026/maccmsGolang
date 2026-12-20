package heartbeatping

import (
	"context"
	"io"
	"net"
	"net/http"
	"time"
)

// HTTPTransport is the production Transport: one net/http GET with the v11
// heartbeat timeouts (3 s connect / 5 s total), redirect-following disabled
// (3xx returned as-is, http.ErrUseLastResponse), and the maxBytes body cap.
// The URL it receives has already passed the SSRF check (unless allowPrivate
// was set); it does not re-validate.
//
// Known simplification vs v11: the v11 CurlHttpTransport pins the connection to
// the IP SafeHttpClient::validate resolved (CURLOPT_RESOLVE), closing the
// DNS-rebinding window between validation and dial. This transport dials the
// hostname again; the heartbeat target is an operator-configured URL (not
// attacker-controlled), and the static SSRF blacklist is still enforced before
// any request, so the residual TOCTOU is accepted for this slice.
type HTTPTransport struct {
	client *http.Client
}

// NewHTTPTransport returns a production transport with the heartbeat timeouts
// and no redirect following.
func NewHTTPTransport() *HTTPTransport {
	return newHTTPTransport(connectTimeout, totalTimeout)
}

// newHTTPTransport builds a transport over the given timeouts (unexported seam
// so the timeout tests exercise the real net/http timeout mechanism with short
// durations instead of waiting the production 5 s).
func newHTTPTransport(connect, total time.Duration) *HTTPTransport {
	dialer := &net.Dialer{Timeout: connect}
	return &HTTPTransport{
		client: &http.Client{
			Timeout: total,
			Transport: &http.Transport{
				DialContext:           dialer.DialContext,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          10,
				IdleConnTimeout:       30 * total,
				TLSHandshakeTimeout:   connect,
				ExpectContinueTimeout: 1,
			},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Get implements Transport: one GET, discarding the body up to maxBytes and
// reporting whether the body exceeded the cap.
func (t *HTTPTransport) Get(ctx context.Context, urlStr string, maxBytes int) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, err
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// Read at most maxBytes+1 bytes; if the body has more, Truncated reports
	// it without downloading the rest (v11 ResponseTooLargeException).
	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, int64(maxBytes)+1))
	if err != nil {
		return nil, err
	}
	return &Response{Status: resp.StatusCode, Truncated: n > int64(maxBytes)}, nil
}
