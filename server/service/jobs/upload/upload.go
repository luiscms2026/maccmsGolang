package upload

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// Upload types supported by POST /admin/uploads (v11 UploadService::TYPES).
const (
	TypeImage      = "image"
	TypeVideoCover = "video_cover"
	TypeSubtitle   = "subtitle"
	TypeAttachment = "attachment"
	TypeMedia      = "media"
)

// imageTypes are the types forced through recode (v11 IMAGE_TYPES).
var imageTypes = map[string]bool{TypeImage: true, TypeVideoCover: true}

// annexWriter is the annex ledger + object write boundary. *annex.Service
// satisfies it (write immutable object → verify → create ledger row); tests use
// the annex package's in-memory stores or a fake.
type annexWriter interface {
	Create(ctx context.Context, in annex.NewInput, data []byte) (*annex.Record, error)
}

// configProvider reads the upload-scope config on each call, mirroring v11's
// per-call ConfigService::get('upload').
type configProvider func() Config

// UploadService implements the server-side upload landing path (v11
// UploadService::store / storeRemoteImage): extension whitelist + size cap +
// real MIME sniff + (image) recode + annex ledger write. It is the single
// landing path both the multipart endpoint and RemoteUploadService share, so
// validation is implemented once (v11 RemoteUploadService's "组合而非重写").
type UploadService struct {
	annex  annexWriter
	recode imageRecoder
	config configProvider
}

// Option configures a service with a config provider (shared by the three
// services).
type Option func(*options)

type options struct {
	config configProvider
}

func (o *options) apply(opts ...Option) {
	for _, opt := range opts {
		opt(o)
	}
}

// WithConfig injects the upload-config provider (default: DefaultConfig).
func WithConfig(fn configProvider) Option {
	return func(o *options) { o.config = fn }
}

// NewUploadService returns an UploadService writing the annex ledger through
// the given writer.
func NewUploadService(annex annexWriter, opts ...Option) *UploadService {
	var o options
	o.apply(opts...)
	if o.config == nil {
		o.config = DefaultConfig
	}
	return &UploadService{annex: annex, config: o.config}
}

// StoreInput is the metadata for Store: the upload type, the claimed filename
// (whose extension is the claimed extension and whose basename is the display
// name) and the optional reference source.
type StoreInput struct {
	Type     string
	Filename string
	MID      int32
	RID      int64
}

// Store implements the multipart upload path (v11 UploadService::store). The
// claimed extension must be in the type whitelist, the size within the cap, the
// content's real MIME sniffed, and images recoded before the annex ledger is
// written. A validation failure returns an error and writes nothing.
func (s *UploadService) Store(ctx context.Context, in StoreInput, data []byte) (*annex.Record, error) {
	if !isKnownType(in.Type) {
		return nil, ErrTypeInvalid
	}
	cfg := s.config()

	claimedExt := extFromFilename(in.Filename)
	if claimedExt == "" || !containsString(cfg.extsFor(in.Type), claimedExt) {
		return nil, ErrExtForbidden
	}
	if len(data) <= 0 || int64(len(data)) > cfg.maxSizeFor(in.Type) {
		return nil, ErrTooLarge
	}

	realMime := detectMime(data)
	originalName := sanitizeOriginalName(in.Filename)

	if imageTypes[in.Type] {
		return s.storeImage(ctx, data, realMime, cfg.extsFor(in.Type), cfg.ImageQuality, originalName, in.MID, in.RID)
	}
	return s.storeOpaque(ctx, data, realMime, claimedExt, originalName, in.MID, in.RID)
}

// StoreRemoteImage implements the remote-fetch landing path (v11
// UploadService::storeRemoteImage): like storeImage but without the
// claimed-extension pre-check — the extension whitelist is judged against the
// format finfo actually detected, because dynamic remote URLs rarely carry a
// meaningful extension. The content must already be SSRF-fetched by the caller.
func (s *UploadService) StoreRemoteImage(ctx context.Context, data []byte, sourceURL string, mid int32, rid int64) (*annex.Record, error) {
	if len(data) == 0 {
		return nil, ErrMimeMismatch
	}
	cfg := s.config()
	realMime := detectMime(data)
	originalName := sanitizeOriginalName(basenameOfURLPath(sourceURL))
	return s.storeImage(ctx, data, realMime, cfg.ImageExts, cfg.ImageQuality, originalName, mid, rid)
}

// storeImage recodes the image and writes it (v11 storeImage): the real MIME
// must be a recodable format and its target extension must be in the whitelist;
// a decode/recode failure is upload_image_recode_failed.
func (s *UploadService) storeImage(ctx context.Context, data []byte, realMime string, allowedExts []string, quality int, originalName string, mid int32, rid int64) (*annex.Record, error) {
	if !supportsMime(realMime) {
		return nil, ErrMimeMismatch
	}
	targetExt := mimeToExt[realMime]
	if !containsString(allowedExts, targetExt) {
		return nil, ErrMimeMismatch
	}

	recoded, err := s.recode.recode(data, realMime, quality)
	if err != nil {
		return nil, ErrImageRecodeFailed
	}

	return s.annex.Create(ctx, annex.NewInput{
		MIME:         recoded.mime,
		Ext:          recoded.ext,
		OriginalName: originalName,
		MID:          mid,
		RID:          rid,
	}, recoded.bytes)
}

// storeOpaque validates a non-image upload (v11 storeOpaqueFile): dangerous
// MIME blacklist, active-content check and the head/tail script scan, then
// writes the original bytes. A failure returns an error and writes nothing.
func (s *UploadService) storeOpaque(ctx context.Context, data []byte, realMime, ext, originalName string, mid int32, rid int64) (*annex.Record, error) {
	if hasDangerousMIME(realMime) {
		return nil, ErrMimeMismatch
	}
	if isActiveContent(realMime, ext) {
		return nil, ErrMimeMismatch
	}
	if hasScriptSignature(data) {
		return nil, ErrMimeMismatch
	}

	return s.annex.Create(ctx, annex.NewInput{
		MIME:         realMime,
		Ext:          ext,
		OriginalName: originalName,
		MID:          mid,
		RID:          rid,
	}, data)
}

// isKnownType reports whether t is one of the five upload types.
func isKnownType(t string) bool {
	switch t {
	case TypeImage, TypeVideoCover, TypeSubtitle, TypeAttachment, TypeMedia:
		return true
	default:
		return false
	}
}

// containsString reports whether s is in the list (v11 in_array).
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
