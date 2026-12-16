package driver

import (
	"errors"
	"fmt"
	"strings"
)

// AppEnvTesting is the app_env value under which real AI outbound is forbidden
// (v11 docker/test/compose.yml PHP_APP_ENV=testing). The production transport
// must call AssertNotTestEnvironment as its first step.
const AppEnvTesting = "testing"

// ErrorKind is the outbound network failure category (v11
// app/common/service/http/NetworkErrorKind): the driver classifies a failure
// that happened after the request actually left the process, so the caller
// (the task worker) can decide whether a retry can succeed.
//
// NOTE for the integrator: server/service/ai/task already owns its own
// ErrorKind/NetworkError types (the task state machine's retry classification,
// see task/task.go). They are intentionally distinct — this package classifies
// an outbound call, the task package classifies a task delivery. When the
// production Executor adapts a Driver to task.Executor, it must map
// driver.ErrorKind → task.ErrorKind explicitly (Timeout/ServerError/
// ConnectionFailed are retryable in both; ClientError is not). Do not alias the
// two types into one: their source of truth and future evolution differ.
type ErrorKind string

const (
	// KindTimeout is a connect/read timeout (retryable).
	KindTimeout ErrorKind = "timeout"
	// KindClientError is a 4xx upstream response (not retryable).
	KindClientError ErrorKind = "client_error"
	// KindServerError is a 5xx upstream response (retryable).
	KindServerError ErrorKind = "server_error"
	// KindConnectionFailed is any other connection-layer failure (DNS, refused,
	// TLS) (retryable).
	KindConnectionFailed ErrorKind = "connection_failed"
)

// Retryable reports whether a failure of this kind should be re-delivered (v11
// NetworkErrorKind: only Timeout / ServerError / ConnectionFailed).
func (k ErrorKind) Retryable() bool {
	switch k {
	case KindTimeout, KindServerError, KindConnectionFailed:
		return true
	default:
		return false
	}
}

// NetworkError is a classified outbound network failure (v11 NetworkException).
// Only the masked URL, status code and reason appear in the message — neither
// the AI secret (which never enters the URL; it travels only in the
// Authorization header) nor any userinfo/query credential embedded in a
// configured endpoint is echoed into an error (v11 CredentialMask).
type NetworkError struct {
	Kind       ErrorKind
	URL        string
	StatusCode int
	Reason     string
}

func (e *NetworkError) Error() string {
	u := maskURL(e.URL)
	switch e.Kind {
	case KindClientError, KindServerError:
		return fmt.Sprintf("ai driver: %s %s (status %d)", e.Kind, u, e.StatusCode)
	case KindTimeout:
		return fmt.Sprintf("ai driver: timeout %s", u)
	default:
		if e.Reason != "" {
			return fmt.Sprintf("ai driver: connection failed %s: %s", u, e.Reason)
		}
		return fmt.Sprintf("ai driver: connection failed %s", u)
	}
}

// ErrTestEnvironmentBlocked is the AiTestEnvironmentBlockedException sentinel
// (v11 app/common/service/ai/AiTestEnvironmentBlockedException.php). It is a
// deliberate security guard, not a network failure: the request never leaves
// the process. The message never carries a secret.
var ErrTestEnvironmentBlocked = errors.New("ai driver: real AI outbound is forbidden in the test environment (app_env=testing); inject a fake driver instead")

// AssertNotTestEnvironment returns ErrTestEnvironmentBlocked when appEnv is
// AppEnvTesting and nil otherwise (v11 CurlAiTransport::send's first step). The
// production transport must call this before doing anything else so a real,
// paid outbound call can never be made from a test that forgot to replace the
// driver binding.
//
// This slice provides only the callable primitive; there is no production
// transport in this package, so nothing invokes it yet. When the integrator
// wires the production AiClient + CurlAiTransport, that transport MUST call
// AssertNotTestEnvironment(appEnv) as its very first statement (v11
// CurlAiTransport::send / ::stream).
func AssertNotTestEnvironment(appEnv string) error {
	if appEnv == AppEnvTesting {
		return ErrTestEnvironmentBlocked
	}
	return nil
}

// BlockedURLError is the SSRF boundary's rejection (v11 BlockedUrlException):
// the protocol is not in the http/https allowlist, or the target host is a
// literal IP (or a DNS-resolved candidate) in the private/loopback/link-local/
// reserved address space. The request is never sent. The URL in the message is
// credential-masked (v11 CredentialMask).
type BlockedURLError struct {
	URL    string
	Reason string
}

func (e *BlockedURLError) Error() string {
	return fmt.Sprintf("ai driver: blocked url %q: %s", maskURL(e.URL), e.Reason)
}

// CapabilityUnsupportedError is the driver's backstop when a caller asks for a
// capability the selected driver does not have (v11
// AiCapabilityUnsupportedException): streaming or tools. Callers should first
// downgrade via SupportsStreaming/SupportsTools; this error is thrown before
// any outbound when they did not.
type CapabilityUnsupportedError struct {
	Driver     string
	Capability string
}

func (e *CapabilityUnsupportedError) Error() string {
	return fmt.Sprintf("ai driver %q does not support %q", e.Driver, e.Capability)
}

// ResponseInvalidError is the driver's signal that the upstream returned a
// usable HTTP response whose body is not a valid completion result (v11
// AiResponseInvalidException): not JSON, or missing the expected field. The
// message carries only the reason, never the secret.
type ResponseInvalidError struct {
	Reason string
}

func (e *ResponseInvalidError) Error() string {
	return fmt.Sprintf("ai driver: invalid response: %s", e.Reason)
}

// maskURL masks credentials that may be embedded in a configured endpoint URL
// before that URL is echoed into an error message or a log line (v11
// CredentialMask): the userinfo segment (scheme://user:pass@) becomes
// "scheme://***@", and any query parameter whose name (case-insensitive)
// contains key/secret/token/pass/pwd/sign/auth gets its value replaced by
// "***". The AI secret itself never enters a URL — it travels only in the
// Authorization header (see headers.go) — but a misconfigured endpoint could
// still carry userinfo or app keys in its query string.
func maskURL(raw string) string {
	return maskQuerySecrets(maskUserinfo(raw))
}

// maskUserinfo ports v11 CredentialMask::USERINFO: `scheme://user:pass@` →
// `scheme://***@`. The userinfo segment is the run of characters between
// "://" and the next "@" that does not cross a '/', '?', '#' or whitespace.
func maskUserinfo(s string) string {
	i := strings.Index(s, "://")
	if i < 0 {
		return s
	}
	start := i + 3
	rest := s[start:]
	for j := 0; j < len(rest); j++ {
		switch rest[j] {
		case '/', '?', '#', ' ', '\t', '\n', '\r':
			return s // authority ended before any '@' — no userinfo
		case '@':
			return s[:start] + "***@" + s[start+j+1:]
		}
	}
	return s
}

// secretParamNameParts is the v11 CredentialMask::SECRET_PARAM substring list.
var secretParamNameParts = []string{"key", "secret", "token", "pass", "pwd", "sign", "auth"}

// maskQuerySecrets ports v11 CredentialMask::SECRET_PARAM: for every query
// parameter whose name contains one of the secret substrings (case-insensitive),
// replace its value with "***". The fragment (#...) is left untouched.
func maskQuerySecrets(s string) string {
	q := strings.Index(s, "?")
	if q < 0 {
		return s
	}
	head := s[:q+1]
	query := s[q+1:]
	frag := ""
	if f := strings.Index(query, "#"); f >= 0 {
		frag = query[f:]
		query = query[:f]
	}
	parts := strings.Split(query, "&")
	for i, part := range parts {
		eq := strings.Index(part, "=")
		if eq < 0 {
			continue
		}
		if isSecretParamName(part[:eq]) {
			parts[i] = part[:eq] + "=***"
		}
	}
	return head + strings.Join(parts, "&") + frag
}

func isSecretParamName(name string) bool {
	lower := strings.ToLower(name)
	for _, sub := range secretParamNameParts {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}
