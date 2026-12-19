package imagefetch

import "errors"

// Failure reasons, mirroring v11 ImageSyncFailureReason: the
// image_sync_failure.reason column only ever holds one of these fixed words —
// never the raw error message, which can carry the remote URL and its query
// string and would leak credentials if echoed back by a list/detail API.
const (
	ReasonBlocked      = "blocked"
	ReasonNetwork      = "network"
	ReasonTooLarge     = "too_large"
	ReasonInvalidImage = "invalid_image"
	ReasonUnknown      = "unknown"
)

// Sentinel errors returned by RemoteImageFetcher.Fetch. They map 1:1 onto the
// v11 exception types ImageSyncFailureReason::classify() distinguishes:
// BlockedUrlException → ErrBlocked, NetworkException → ErrNetwork,
// ResponseTooLargeException → ErrTooLarge, InvalidImageException →
// ErrInvalidImage. Anything else is classified as ReasonUnknown (best-effort
// background download never aborts the run on an unexpected error).
var (
	ErrBlocked      = errors.New("collect/imagefetch: blocked")
	ErrNetwork      = errors.New("collect/imagefetch: network")
	ErrTooLarge     = errors.New("collect/imagefetch: too_large")
	ErrInvalidImage = errors.New("collect/imagefetch: invalid_image")
)

// classifyReason mirrors ImageSyncFailureReason::classify(): map a fetch error
// onto the fixed reason word stored in image_sync_failure.reason.
func classifyReason(err error) string {
	switch {
	case errors.Is(err, ErrBlocked):
		return ReasonBlocked
	case errors.Is(err, ErrNetwork):
		return ReasonNetwork
	case errors.Is(err, ErrTooLarge):
		return ReasonTooLarge
	case errors.Is(err, ErrInvalidImage):
		return ReasonInvalidImage
	default:
		return ReasonUnknown
	}
}
