package driver

// This file owns the one place the AI secret is turned into a request header
// for the OpenAI-compatible driver (v11 AiClient::headers default branch). The
// invariant is absolute: the secret appears only in the Authorization header as
// "Bearer <secret>", and never in a request body, an exception message or a log
// line. The anthropic/gemini header conventions (x-api-key / x-goog-api-key)
// belong to the production client and are out of scope for this package.
const (
	// AuthorizationHeader is the header name carrying the bearer secret.
	AuthorizationHeader = "Authorization"
	// ContentTypeHeader is the header name carrying the body media type.
	ContentTypeHeader = "Content-Type"
	// ContentTypeJSON is the OpenAI-compatible JSON body media type.
	ContentTypeJSON = "application/json"
)

// AuthorizationBearer returns the Authorization header value for the
// OpenAI-compatible driver (v11 AiClient::headers default branch): the secret
// appears only here, as "Bearer <secret>".
func AuthorizationBearer(secret string) string {
	return "Bearer " + secret
}

// Headers builds the outbound request headers for the OpenAI-compatible driver
// (v11 AiClient::headers default branch). The secret is placed only in the
// Authorization header; nothing else — body, errors, logs — may carry it.
func Headers(secret string) map[string]string {
	return map[string]string{
		AuthorizationHeader: AuthorizationBearer(secret),
		ContentTypeHeader:   ContentTypeJSON,
	}
}
