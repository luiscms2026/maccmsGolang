package sms

import (
	"context"
	"fmt"
)

// This file defines the outbound and error boundaries shared by the three
// providers and the service, porting v11 SmsDriverInterface / SmsConfig /
// SmsMessage and the http NetworkErrorKind / BlockedUrlException classification
// (app/common/service/http/*).

// HTTPClient is the outbound boundary every SMS driver sends through. It is the
// slice-local stand-in for v11 SafeHttpClient: a production adapter wraps the
// real SSRF-guarded client (scheme whitelist, per-hop IP blacklist, size caps),
// and tests inject a fake that returns synthetic responses — so this slice
// performs zero real outbound requests. The client classifies transport and
// HTTP-status failures as *NetworkError and SSRF intercepts as *BlockedURLError
// before returning; a 2xx body is returned for the driver to parse.
type HTTPClient interface {
	// Get issues a GET for an already-validated URL. headers keys are the raw
	// header names (e.g. "Authorization"); nil means no extra headers.
	Get(ctx context.Context, url string, headers map[string]string) (*HTTPResponse, error)
	// Post issues a POST with a JSON (or other) body. The SafeHttpClient POST
	// contract does not follow redirects; 3xx is returned as-is.
	Post(ctx context.Context, url, body string, headers map[string]string) (*HTTPResponse, error)
}

// HTTPResponse is a transport reply (redirects already followed for GET).
type HTTPResponse struct {
	Status int
	Body   string
}

// NetworkErrorKind classifies a network failure (v11 NetworkErrorKind):
// ClientError (4xx / provider business error) is not retryable; Timeout /
// ServerError / ConnectionFailed are retryable by the caller.
type NetworkErrorKind int8

// The four network failure kinds.
const (
	KindTimeout NetworkErrorKind = iota
	KindClientError
	KindServerError
	KindConnectionFailed
)

// String returns the v11 machine name of the kind (used in TestConnection
// reason and diagnostics).
func (k NetworkErrorKind) String() string {
	switch k {
	case KindTimeout:
		return "timeout"
	case KindClientError:
		return "client_error"
	case KindServerError:
		return "server_error"
	case KindConnectionFailed:
		return "connection_failed"
	default:
		return "connection_failed"
	}
}

// NetworkError is a transport-level or provider-business failure, mirroring v11
// NetworkException. The provider drivers raise KindClientError for a non-OK
// business response; the HTTP client raises the transport kinds.
type NetworkError struct {
	Kind       NetworkErrorKind
	Message    string
	StatusCode int
}

func (e *NetworkError) Error() string {
	return fmt.Sprintf("notify/sms: network error: %s", e.Message)
}

// BlockedURLError is an SSRF intercept (v11 BlockedUrlException): the target
// scheme or IP failed the guard, so the request was never issued.
type BlockedURLError struct {
	URL string
}

func (e *BlockedURLError) Error() string {
	return "notify/sms: url blocked by SSRF guard: " + e.URL
}

// SmsConfig is the credential set for one send, porting v11 SmsConfig. The two
// modern drivers share one public/private credential pair; AppID is only used
// by the Tencent drivers and AppKey only by tencent_v5. Every send carries the
// full set — nothing is cached on a long-lived driver.
type SmsConfig struct {
	AccessKeyID     string
	AccessKeySecret string
	SignName        string
	AppID           string
	AppKey          string
}

// Message is one outbound SMS: recipient phone, provider template code and
// template variables. The template body itself lives in the provider console,
// not here (v11 SmsMessage).
type Message struct {
	To           string
	TemplateCode string
	Params       map[string]string
}

// Driver sends one SMS through a provider (v11 SmsDriverInterface). A nil
// error means the provider accepted the send; a non-nil error is either a
// *NetworkError (provider business error or transport failure) or a
// *BlockedURLError (SSRF intercept).
type Driver interface {
	Send(ctx context.Context, cfg SmsConfig, msg Message) error
}
