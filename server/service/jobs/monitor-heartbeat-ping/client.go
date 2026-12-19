package heartbeatping

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

// Outbound tuning (v11 MonitorHeartbeatPinger::CONNECT_TIMEOUT / TOTAL_TIMEOUT
// / MAX_BYTES): connect 3 s, total 5 s, response body cap 64 KiB. The
// heartbeat only inspects the status code; the cap prevents a mis-configured
// URL from making the worker download an arbitrary large file.
const (
	connectTimeout = 3 * time.Second
	totalTimeout   = 5 * time.Second
	maxBodyBytes   = 64 * 1024
)

// FailureKind classifies an outbound heartbeat failure, mirroring the v11
// reason strings MonitorHeartbeatPinger::ping logs (NetworkErrorKind::value +
// the optional status code, plus the two non-network exceptions).
type FailureKind string

const (
	// KindBlocked = v11 BlockedUrlException (SSRF interception; request never sent).
	KindBlocked FailureKind = "blocked"
	// KindTimeout = v11 NetworkErrorKind::Timeout.
	KindTimeout FailureKind = "timeout"
	// KindConnectionFailed = v11 NetworkErrorKind::ConnectionFailed (DNS,
	// connection refused, TLS handshake, …).
	KindConnectionFailed FailureKind = "connection_failed"
	// KindClientError = v11 NetworkErrorKind::ClientError (4xx).
	KindClientError FailureKind = "client_error"
	// KindServerError = v11 NetworkErrorKind::ServerError (5xx).
	KindServerError FailureKind = "server_error"
	// KindTooLarge = v11 ResponseTooLargeException.
	KindTooLarge FailureKind = "response_too_large"
)

// Failure is a typed outbound failure. Reason renders the v11 log suffix: the
// kind plus, for 4xx/5xx, the status code (e.g. "server_error 500").
type Failure struct {
	Kind       FailureKind
	StatusCode int
	cause      error
}

func (f *Failure) Error() string { return f.Reason() }

// Unwrap exposes the underlying transport/guard error for errors.Is/As.
func (f *Failure) Unwrap() error { return f.cause }

// Reason renders the v11 reason string (kind, or "kind status").
func (f *Failure) Reason() string {
	switch f.Kind {
	case KindClientError, KindServerError:
		return fmt.Sprintf("%s %d", f.Kind, f.StatusCode)
	default:
		return string(f.Kind)
	}
}

// Response is one GET reply. The body is deliberately not kept — the heartbeat
// only inspects the status code (v11 caps the body at 64 KiB and discards it).
type Response struct {
	Status int
	// Truncated reports that the body exceeded the cap (the transport aborted
	// the read at maxBytes).
	Truncated bool
}

// Transport performs one HTTP GET for an already SSRF-validated URL. It must
// NOT follow redirects (a 3xx is returned as-is, v11 follow=false) and must
// enforce maxBytes by setting Truncated and stopping the read once the body
// exceeds it. The production HTTPTransport (transport.go) enforces the 3 s
// connect / 5 s total timeouts; injected fakes return synthetic replies.
type Transport interface {
	Get(ctx context.Context, url string, maxBytes int) (*Response, error)
}

// Client is the outbound boundary the Pinger depends on. SafeClient implements
// it; tests inject a fake.
type Client interface {
	Get(ctx context.Context, url string, allowPrivate bool) (*Response, error)
}

// SafeClient is this package's slice of v11 SafeHttpClient for the heartbeat
// use case: SSRF interception (unless allowPrivate) plus a single GET with no
// redirect following and the 64 KiB body cap. 4xx/5xx, blocked targets, network
// failures and over-size bodies are returned as *Failure — never silently as a
// success.
type SafeClient struct {
	transport Transport
	resolver  Resolver
}

// NewSafeClient returns a SafeClient over the given transport and resolver.
func NewSafeClient(transport Transport, resolver Resolver) *SafeClient {
	return &SafeClient{transport: transport, resolver: resolver}
}

// Get issues one GET for the heartbeat URL. When allowPrivate is false it
// first runs the SSRF check. 2xx/3xx are returned as a successful Response
// (3xx is not followed, v11 follow=false); every failure is a *Failure.
func (c *SafeClient) Get(ctx context.Context, urlStr string, allowPrivate bool) (*Response, error) {
	if c == nil || c.transport == nil {
		return nil, &Failure{Kind: KindConnectionFailed, cause: errors.New("heartbeatping: transport not wired")}
	}
	if err := validateSSRF(ctx, c.resolver, urlStr, allowPrivate); err != nil {
		if errors.Is(err, errUnresolved) {
			return nil, &Failure{Kind: KindConnectionFailed, cause: err}
		}
		return nil, &Failure{Kind: KindBlocked, cause: err}
	}

	resp, err := c.transport.Get(ctx, urlStr, maxBodyBytes)
	if err != nil {
		return nil, classifyNetworkFailure(err)
	}
	if resp == nil {
		return nil, &Failure{Kind: KindConnectionFailed, cause: errors.New("heartbeatping: empty response")}
	}
	if resp.Truncated {
		return nil, &Failure{Kind: KindTooLarge}
	}
	switch {
	case resp.Status >= 500:
		return nil, &Failure{Kind: KindServerError, StatusCode: resp.Status}
	case resp.Status >= 400:
		return nil, &Failure{Kind: KindClientError, StatusCode: resp.Status}
	}
	return resp, nil
}

// classifyNetworkFailure maps a transport error onto KindTimeout (deadline
// exceeded / net timeout) or KindConnectionFailed (everything else).
func classifyNetworkFailure(err error) *Failure {
	if errors.Is(err, context.DeadlineExceeded) {
		return &Failure{Kind: KindTimeout, cause: err}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &Failure{Kind: KindTimeout, cause: err}
	}
	return &Failure{Kind: KindConnectionFailed, cause: err}
}
