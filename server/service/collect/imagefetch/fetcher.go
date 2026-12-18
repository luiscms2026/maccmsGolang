package imagefetch

import (
	"bytes"
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// maxImageBytes is the hard response cap for remote cover downloads (v11
// SafeHttpClient::MAX_IMAGE_BYTES, 10 MB).
const maxImageBytes = 10 * 1024 * 1024

// Getter issues a GET for an already SSRF-validated URL and enforces maxBytes.
// source.SafeHTTPClient is the production implementation, wrapped by
// SafeHTTPGetter to expose this package's sentinels; tests inject a fake
// returning synthetic responses.
type Getter interface {
	Get(ctx context.Context, url string, maxBytes int) (*source.Response, error)
}

// SafeHTTPGetter adapts *source.SafeHTTPClient to Getter, classifying the
// source package's unexported SSRF-guard sentinels into this package's errors.
type SafeHTTPGetter struct {
	inner *source.SafeHTTPClient
}

// NewSafeHTTPGetter wraps a source.SafeHTTPClient as a Getter.
func NewSafeHTTPGetter(client *source.SafeHTTPClient) Getter {
	return &SafeHTTPGetter{inner: client}
}

func (g *SafeHTTPGetter) Get(ctx context.Context, url string, maxBytes int) (*source.Response, error) {
	resp, err := g.inner.Get(ctx, url, maxBytes)
	if err != nil {
		return nil, classifySourceErr(err)
	}
	return resp, nil
}

// classifySourceErr maps the source.SafeHTTPClient failure kinds onto this
// package's sentinels. The source package does not export its sentinels (and
// this task may not modify it), so the three fixed error strings are matched
// exactly; TestClassifySourceErrRealClient locks that coupling against a real
// SafeHTTPClient.
func classifySourceErr(err error) error {
	switch err.Error() {
	case "source: url blocked by SSRF guard":
		return ErrBlocked
	case "source: response too large":
		return ErrTooLarge
	default:
		return ErrNetwork
	}
}

// RemoteImageFetcher downloads a remote cover image and lands it in the object
// store (v11 RemoteImageFetcher): SSRF-guarded GET → real-type detection by
// magic bytes → content-addressed immutable object write. It returns the
// object's storage key. It never touches the database: the conditional pic
// write-back is ImageJob's job, mirroring v11's separation between the 8A
// download+upload step and the 8B queue worker.
type RemoteImageFetcher struct {
	http  Getter
	annex *annex.Service
}

// NewRemoteImageFetcher returns a RemoteImageFetcher over the given getter and
// annex service.
func NewRemoteImageFetcher(http Getter, annexSvc *annex.Service) *RemoteImageFetcher {
	return &RemoteImageFetcher{http: http, annex: annexSvc}
}

// Fetch downloads url, validates the real image type, and writes the bytes as a
// content-addressed immutable object (先写对象再切引用 via annex.Service.Create,
// which writes the object, reads it back and checksum-verifies it, then creates
// the ledger reference). It returns the object key. A blocked / over-size /
// non-image / network failure returns the corresponding sentinel; an object
// store write failure propagates unchanged.
func (f *RemoteImageFetcher) Fetch(ctx context.Context, url string, mid int, rid int64) (string, error) {
	resp, err := f.http.Get(ctx, url, maxImageBytes)
	if err != nil {
		return "", err
	}

	ext, err := detectImageExt([]byte(resp.Body))
	if err != nil {
		return "", ErrInvalidImage
	}

	rec, err := f.annex.Create(ctx, annex.NewInput{
		MIME: mimeForExt(ext),
		Ext:  ext,
		MID:  int32(mid),
		RID:  rid,
	}, []byte(resp.Body))
	if err != nil {
		return "", err
	}
	return rec.Path, nil
}

// mimeForExt returns the canonical MIME for a detected image extension,
// mirroring v11 RemoteImageFetcher::mimeForExtension.
func mimeForExt(ext string) string {
	switch ext {
	case "jpg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}

// pngMagic is the 8-byte PNG signature.
var pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}

// detectImageExt reports the canonical extension for a supported image payload
// (jpg/png/gif/webp) by magic bytes, mirroring v11 getimagesizefromstring()'s
// IMAGETYPE_* detection: the file content is authoritative, never the
// Content-Type or the URL suffix. It returns ErrInvalidImage for anything else.
func detectImageExt(data []byte) (string, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "jpg", nil
	case bytes.HasPrefix(data, pngMagic):
		return "png", nil
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "gif", nil
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "webp", nil
	default:
		return "", ErrInvalidImage
	}
}
