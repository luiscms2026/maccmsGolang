package upload

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// presignTypes are the types allowed through presigned direct upload (v11
// PresignService::TYPES): image/video_cover are excluded because recode requires
// the server to see the full bytes, which direct upload never provides.
var presignTypes = map[string]bool{TypeSubtitle: true, TypeAttachment: true, TypeMedia: true}

// expiresSeconds is the fixed presigned-URL lifetime (v11 PresignService: 5
// minutes, a hard ceiling, deliberately not configurable).
const expiresSeconds = 300

// Presigner produces the presigned PUT URL for a validated upload (v11
// createPresignedRequest against the S3 PutObject command). The production
// adapter signs with the S3 client; tests inject a fake. The service performs
// all validation and only then delegates signing.
type Presigner interface {
	Presign(ctx context.Context, key, contentType string, expires time.Duration) (*PresignResult, error)
}

// PresignResult is the presigned direct-upload contract returned to the client
// (v11 PresignService::presign return shape).
type PresignResult struct {
	URL       string
	Method    string
	Key       string
	Headers   map[string]string
	ExpiresIn int
}

// PresignService implements POST /admin/uploads/presign (v11
// PresignService::presign): gated behind config.upload.presign_enabled (default
// off), it validates the client-declared type/filename/content_type/size and
// issues a fixed 5-minute presigned PUT. It never registers an annex row — the
// server never sees the bytes, so no hash can be computed and no ledger row
// written (documented v11 boundary).
type PresignService struct {
	signer Presigner
	config configProvider
	now    func() time.Time
	rand   func(n int) ([]byte, error)
}

// NewPresignService returns a PresignService. signer may be nil; a nil signer
// makes a validated request fail closed with ErrPresignerUnavailable rather than
// silently "succeeding" without a usable URL (缺依赖绝不返回假成功).
func NewPresignService(signer Presigner, opts ...Option) *PresignService {
	var o options
	o.apply(opts...)
	if o.config == nil {
		o.config = DefaultConfig
	}
	return &PresignService{
		signer: signer,
		config: o.config,
		now:    time.Now,
		rand:   cryptoRand,
	}
}

// PresignInput is the client-declared presign request (v11
// AdminUploadPresignValidate fields).
type PresignInput struct {
	Type        string
	Filename    string
	ContentType string
	Size        int64
}

// Presign validates the request and issues a presigned URL, or returns an error
// and never calls the signer.
func (s *PresignService) Presign(ctx context.Context, in PresignInput) (*PresignResult, error) {
	cfg := s.config()

	if !cfg.PresignEnabled {
		return nil, ErrPresignDisabled
	}
	if !presignTypes[in.Type] {
		return nil, ErrTypeInvalid
	}

	allowedExts := cfg.extsFor(in.Type)
	ext := extFromFilename(in.Filename)
	if ext == "" || !containsString(allowedExts, ext) {
		return nil, ErrExtForbidden
	}

	maxSize := cfg.maxSizeFor(in.Type)
	if cfg.PresignMaxSize < maxSize {
		maxSize = cfg.PresignMaxSize
	}
	if in.Size <= 0 || in.Size > maxSize {
		return nil, ErrTooLarge
	}

	// The client-declared content type gets the same dangerous/active check as
	// the server-side sniff (v11 PresignService, issue #1092); the signed
	// Content-Type is fixed by extension, never the client's declaration.
	declared := normalizeMIME(in.ContentType)
	if hasDangerousMIME(declared) {
		return nil, ErrMimeMismatch
	}
	if isActiveContent(declared, ext) {
		return nil, ErrMimeMismatch
	}
	signedType := contentTypeForExtension(ext)

	key, err := s.presignKey(ext)
	if err != nil {
		return nil, ErrPresignerUnavailable
	}

	if s.signer == nil {
		return nil, ErrPresignerUnavailable
	}
	result, err := s.signer.Presign(ctx, key, signedType, expiresSeconds*time.Second)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, ErrPresignerUnavailable
	}
	return result, nil
}

// presignKey builds the uploads/presign/<Ymd>/<32-hex>.<ext> object key (v11
// PresignService: date + random_bytes(16) hex + extension).
func (s *PresignService) presignKey(ext string) (string, error) {
	raw, err := s.rand(16)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("uploads/presign/%s/%s.%s", s.now().Format("20060102"), hex.EncodeToString(raw), ext), nil
}

// cryptoRand reads n cryptographically-random bytes (v11 random_bytes).
func cryptoRand(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}
