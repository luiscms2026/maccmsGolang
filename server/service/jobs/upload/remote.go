package upload

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// maxImageBytes is the hard response cap for remote image fetches (v11
// SafeHttpClient::MAX_IMAGE_BYTES, 10 MB). The configured image_max_size can
// only lower it, never raise it.
const maxImageBytes = 10 * 1024 * 1024

// RemoteGetter is the outbound boundary RemoteUploadService depends on: it
// issues a GET for an already SSRF-validated URL and enforces maxBytes. The
// production implementation is the source package's SafeHTTPClient (wrapped by
// NewRemoteGetter to expose this package's sentinels); tests inject a fake
// returning synthetic responses.
type RemoteGetter interface {
	Get(ctx context.Context, url string, maxBytes int) (*source.Response, error)
}

// RemoteUploadService implements POST /admin/uploads/fetch-remote (v11
// RemoteUploadService::fetch): SSRF-guarded download of a pasted remote image
// URL, then the same recode + annex landing path as a server-side upload. It
// composes SafeHTTPClient (SSRF) with UploadService.StoreRemoteImage (landing)
// rather than re-implementing either, exactly as v11 does.
type RemoteUploadService struct {
	http   RemoteGetter
	upload *UploadService
	config configProvider
}

// NewRemoteUploadService returns a RemoteUploadService over the given getter
// and upload service.
func NewRemoteUploadService(getter RemoteGetter, upload *UploadService, opts ...Option) *RemoteUploadService {
	var o options
	o.apply(opts...)
	if o.config == nil {
		o.config = DefaultConfig
	}
	return &RemoteUploadService{http: getter, upload: upload, config: o.config}
}

// Fetch downloads url through the SSRF-guarded getter and stores it as a remote
// image. Blocked URLs never reach the transport and write no object/ledger;
// over-size responses abort as upload_too_large; network failures are
// upload_remote_fetch_failed.
func (s *RemoteUploadService) Fetch(ctx context.Context, url string, mid int32, rid int64) (*annex.Record, error) {
	cfg := s.config()
	maxBytes := cfg.ImageMaxSize
	if maxImageBytes < maxBytes {
		maxBytes = maxImageBytes
	}

	resp, err := s.http.Get(ctx, url, int(maxBytes))
	if err != nil {
		return nil, err
	}

	return s.upload.StoreRemoteImage(ctx, []byte(resp.Body), url, mid, rid)
}

// safeHTTPClient adapts *source.SafeHTTPClient to RemoteGetter, classifying the
// source package's unexported SSRF-guard sentinels into this package's errors.
// The source package does not export its sentinels (and this task may not
// modify it), so the three fixed error strings are matched exactly; a test
// against a real source.SafeHTTPClient locks that coupling in.
type safeHTTPClient struct {
	inner *source.SafeHTTPClient
}

// NewRemoteGetter wraps a source.SafeHTTPClient as a RemoteGetter.
func NewRemoteGetter(client *source.SafeHTTPClient) RemoteGetter {
	return &safeHTTPClient{inner: client}
}

func (c *safeHTTPClient) Get(ctx context.Context, url string, maxBytes int) (*source.Response, error) {
	resp, err := c.inner.Get(ctx, url, maxBytes)
	if err != nil {
		return nil, classifySourceErr(err)
	}
	return resp, nil
}

// classifySourceErr maps the source.SafeHTTPClient failure kinds onto this
// package's sentinels: SSRF block → upload_remote_blocked, over-size →
// upload_too_large, anything else (DNS, transport, 4xx/5xx, redirect limit) →
// upload_remote_fetch_failed.
func classifySourceErr(err error) error {
	switch err.Error() {
	case "source: url blocked by SSRF guard":
		return ErrRemoteBlocked
	case "source: response too large":
		return ErrTooLarge
	default:
		return ErrRemoteFetchFailed
	}
}
