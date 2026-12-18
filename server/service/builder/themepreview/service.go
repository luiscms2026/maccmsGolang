package themepreview

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"

	"go.uber.org/zap"
)

// Error is a v11 machine-code error, mirroring the storage.Error / themedesign
// pattern. Code(err) is the assertion hook for tests and HTTP adapters.
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" when err is not one of this
// package's known errors (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures carrying the v11 ErrorCode machine strings
// (app/common/enum/ErrorCode.php).
var (
	// ErrValidation mirrors `validation_failed` (422): PreviewLink on an invalid
	// dir name or a path/query outside the v11 whitelist.
	ErrValidation = &Error{Code: "validation_failed"}
	// ErrTemplateInvalid mirrors `template_invalid` (422): PreviewLink on a dir
	// that does not exist.
	ErrTemplateInvalid = &Error{Code: "template_invalid"}
	// ErrInvalid mirrors `not_found` (404): ServeAsset rejects a request for any
	// reason — invalid/expired/dir-mismatched token, unsafe relpath, disallowed
	// prefix, or a miss at both the overlay and the object store. Every branch
	// collapses to this one code so the response never leaks existence.
	ErrInvalid = &Error{Code: "not_found"}

	// ErrSecretNotWired is returned by PreviewLink when no SecretStore has been
	// injected (secret provisioning is the integrator's config wiring).
	ErrSecretNotWired = errors.New("themepreview: secret store not wired")

	// ErrDirListerNotWired is returned by PreviewLink when no DirLister has been
	// injected (the theme-dir existence check is the integrator's wiring).
	ErrDirListerNotWired = errors.New("themepreview: dir lister not wired")

	// ErrNotFound is returned by the Overlay and ObjectSource ports when the
	// asset does not exist at that level (mirrors a v11 file/S3 miss). It is the
	// sentinel ServeAsset uses to fall through to the next level.
	ErrNotFound = errors.New("themepreview: asset not found")
)

// PreviewLink is the PreviewLink result (v11 {theme, token, expires_at, url}).
type PreviewLink struct {
	Theme     string
	Token     string
	ExpiresAt int64
	URL       string
}

// Asset is a located preview asset: its bytes and the v11 Content-Type. The
// HTTP adapter must serve it with Cache-Control: no-store (the preview-asset
// never-cache semantic).
type Asset struct {
	Content     []byte
	ContentType string
}

// SecretStore reads and writes the preview-token signing secret (v11
// ConfigService on config.template.design_preview_secret — a protected secret
// independent of the ad-click / admin-audit keys). This package owns the
// "generate on empty during issue" rule (v11 ThemePreviewService::secretForIssue);
// the store is the read/write primitive.
type SecretStore interface {
	// Get returns the stored secret, or "" when empty.
	Get(ctx context.Context) (string, error)
	// Put persists secret.
	Put(ctx context.Context, secret string) error
}

// DirLister reports whether a theme dir exists (v11 TemplateListService::exists).
type DirLister interface {
	Exists(ctx context.Context, dir string) (bool, error)
}

// Overlay reads a preview asset from the local materialized pack root (v11
// DynamicTemplatePackCache::materialize + PageBuilderPackOverlay: the
// root/.pb-preview-overlay/relpath file first, then root/relpath). It returns
// (nil, ErrNotFound) when neither exists locally.
type Overlay interface {
	ReadAsset(ctx context.Context, dir, relpath string) ([]byte, error)
}

// ObjectSource reads a published pack asset from object storage (v11
// TemplatePackageKeys::fileKey(dir, currentVersion, relpath) via the
// DynamicTemplatePackRegistry). It returns (nil, ErrNotFound) when the dir has
// no current version or the key is absent.
type ObjectSource interface {
	ReadAsset(ctx context.Context, dir, relpath string) ([]byte, error)
}

// Service implements PreviewLink, Verify and ServeAsset.
type Service struct {
	secret  SecretStore
	dirs    DirLister
	overlay Overlay
	objects ObjectSource
	now     func() time.Time
	ttl     int64
	rand    io.Reader
	log     *zap.Logger
}

// Option configures a Service.
type Option func(*Service)

// WithDirLister injects the theme-dir existence check (required for PreviewLink).
func WithDirLister(l DirLister) Option { return func(s *Service) { s.dirs = l } }

// WithOverlay injects the local materialized-overlay read (ServeAsset level 1).
func WithOverlay(o Overlay) Option { return func(s *Service) { s.overlay = o } }

// WithObjectSource injects the object-storage fallback read (ServeAsset level 2).
func WithObjectSource(o ObjectSource) Option { return func(s *Service) { s.objects = o } }

// WithClock injects the time source (default: time.Now).
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithTTL overrides the token TTL in seconds (clamped to [MinTTL, MaxTTL]).
func WithTTL(ttl int64) Option { return func(s *Service) { s.ttl = ttl } }

// WithRand injects the secret-generation entropy source (default: crypto/rand).
func WithRand(r io.Reader) Option { return func(s *Service) { s.rand = r } }

// WithLogger overrides the warning logger (default zap.NewNop).
func WithLogger(log *zap.Logger) Option { return func(s *Service) { s.log = log } }

// New returns a Service backed by secret. dirs, overlay and objects are optional
// and may be nil: a nil dirs makes PreviewLink return ErrDirListerNotWired; a
// nil overlay/objects makes the corresponding asset level report "not found".
// A nil secret makes PreviewLink return ErrSecretNotWired and Verify return
// false (fail-closed).
func New(secret SecretStore, opts ...Option) *Service {
	s := &Service{
		secret: secret,
		now:    time.Now,
		ttl:    DefaultTTL,
		rand:   rand.Reader,
		log:    zap.NewNop(),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// PreviewLink issues a preview token and the preview URL for dir/path (v11
// ThemeDesignService::previewLink, GET /admin/theme-design/{dir}/preview). The
// dir must be an existing theme (template_invalid otherwise) and the path must
// pass the v11 whitelist (validation_failed otherwise); both checks happen
// before any secret generation, so a failed call never writes the secret.
func (s *Service) PreviewLink(ctx context.Context, dir, path string) (*PreviewLink, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	p := normalizeThemePreviewPath(path)
	if !validPreviewPath(p) {
		return nil, ErrValidation
	}

	sec, err := s.secretForIssue(ctx)
	if err != nil {
		return nil, err
	}
	token, exp, ok := issueToken(dir, sec, s.now().Unix(), s.ttl)
	if !ok {
		return nil, ErrValidation
	}

	sep := "?"
	if strings.Contains(p, "?") {
		sep = "&"
	}
	u := p + sep + "td_preview=1&td_theme=" + url.QueryEscape(dir) + "&td_pt=" + url.QueryEscape(token)
	return &PreviewLink{Theme: dir, Token: token, ExpiresAt: exp, URL: u}, nil
}

// Verify reports whether token is a valid, unexpired preview token bound to dir
// (v11 ThemePreviewService::verify). It reads the secret read-only — an empty or
// unreadable secret is simply "invalid", never a write — and collapses every
// failure to false so callers map it to one uniform 404 without leaking the
// existence of dir.
func (s *Service) Verify(ctx context.Context, token, dir string) bool {
	sec, err := s.secretForVerify(ctx)
	if err != nil {
		s.log.Warn("themepreview: secret read failed, rejecting preview token",
			zap.String("dir", dir), zap.Error(err))
		return false
	}
	return verifyToken(token, dir, sec, s.now().Unix())
}

// ServeAsset resolves one GET /td-pkg-asset/{dir}/{relpath} preview asset (v11
// ThemePackAsset::serve). It verifies the token first — before any storage
// access — so an invalid, expired or dir-mismatched token is indistinguishable
// from a missing asset (uniform not_found, no existence leak). The relpath must
// be a safe relative path starting with page-builder-components/ or asset/; the
// local overlay is tried first and the object-storage fallback second. A miss at
// both levels is not_found. On success the returned Asset carries the v11
// Content-Type; the HTTP adapter sets Cache-Control: no-store.
func (s *Service) ServeAsset(ctx context.Context, dir, relpath, token string) (*Asset, error) {
	if !s.Verify(ctx, token, dir) {
		return nil, ErrInvalid
	}
	// The token's theme was matched against cleanTheme(dir), so a dir that only
	// differs by non-[A-Za-z0-9_-] bytes can still pass Verify; reject it here
	// (v11 TemplateListService::isValidName) so an invalid dir can never reach
	// the object-key layout.
	if !isValidName(dir) {
		return nil, ErrInvalid
	}

	relpath = strings.ReplaceAll(relpath, "\\", "/")
	if !isSafeRelpath(relpath) || !isAllowedRelpath(relpath) {
		return nil, ErrInvalid
	}

	if s.overlay != nil {
		content, err := s.overlay.ReadAsset(ctx, dir, relpath)
		if err == nil {
			return &Asset{Content: content, ContentType: guessMime(relpath)}, nil
		}
		if !errors.Is(err, ErrNotFound) {
			s.log.Warn("themepreview: overlay read failed",
				zap.String("dir", dir), zap.String("relpath", relpath), zap.Error(err))
		}
	}
	if s.objects != nil {
		content, err := s.objects.ReadAsset(ctx, dir, relpath)
		if err == nil {
			return &Asset{Content: content, ContentType: guessMime(relpath)}, nil
		}
		if !errors.Is(err, ErrNotFound) {
			s.log.Warn("themepreview: object read failed",
				zap.String("dir", dir), zap.String("relpath", relpath), zap.Error(err))
		}
	}
	return nil, ErrInvalid
}

// --- internal helpers ---

func (s *Service) assertDirExists(ctx context.Context, dir string) error {
	if !isValidName(dir) {
		return ErrValidation
	}
	if s.dirs == nil {
		return ErrDirListerNotWired
	}
	exists, err := s.dirs.Exists(ctx, dir)
	if err != nil {
		return err
	}
	if !exists {
		return ErrTemplateInvalid
	}
	return nil
}

// secretForIssue mirrors v11 ThemePreviewService::secretForIssue: read, and when
// empty generate a fresh 64-hex secret and persist it.
func (s *Service) secretForIssue(ctx context.Context) (string, error) {
	if s.secret == nil {
		return "", ErrSecretNotWired
	}
	sec, err := s.secret.Get(ctx)
	if err != nil {
		return "", err
	}
	if sec != "" {
		return sec, nil
	}
	var b [32]byte
	if _, err := io.ReadFull(s.rand, b[:]); err != nil {
		return "", err
	}
	sec = hex.EncodeToString(b[:])
	if err := s.secret.Put(ctx, sec); err != nil {
		return "", err
	}
	return sec, nil
}

// secretForVerify mirrors v11 ThemePreviewService::verify: read only, no
// generation, no write. An empty secret stays "" and makes verify fail closed.
func (s *Service) secretForVerify(ctx context.Context) (string, error) {
	if s.secret == nil {
		return "", nil
	}
	return s.secret.Get(ctx)
}

// --- v11 pure ported helpers (ThemeDesignService::previewLink + ThemePackAsset) ---

// previewPathRe mirrors previewLink's pathOnly whitelist
// ^/(?!/)[A-Za-z0-9_\-./%~]{0,199}\z: a leading "/" followed by up to 199 chars
// from [A-Za-z0-9_.\-/~%]. The (?!/) lookahead (the next char is not "/") is the
// explicit double-slash rejection in validPreviewPath.
var previewPathRe = regexp.MustCompile(`^/[A-Za-z0-9_./~%-]{0,199}$`)

// previewQueryRe mirrors the query whitelist ^[A-Za-z0-9_\-.%~=&+]{1,200}\z.
var previewQueryRe = regexp.MustCompile(`^[A-Za-z0-9_.~%=&+-]{1,200}$`)

// previewQueryTDRe rejects a query carrying its own td_* preview parameter
// (^|& followed by "td_"), v11 PR #1026.
var previewQueryTDRe = regexp.MustCompile(`(^|&)td_`)

// templateNameRe mirrors TemplateListService::NAME_PATTERN
// (^[A-Za-z0-9_-]{1,60}\z).
var templateNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`)

func isValidName(dir string) bool { return templateNameRe.MatchString(dir) }

// normalizeThemePreviewPath mirrors v11 ThemeDesignService::normalizeThemePreviewPath:
// empty / "index/index" (with or without a leading slash, and with any number of
// trailing slashes) map to "/"; a missing leading slash is added.
func normalizeThemePreviewPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "index/index" || p == "/index/index" {
		return "/"
	}
	if p[0] != '/' {
		p = "/" + p
	}
	if p == "/index/index" || strings.TrimRight(p, "/") == "/index/index" {
		return "/"
	}
	return p
}

// validPreviewPath mirrors previewLink's whitelist: the path part must match the
// path class (and not begin with "//"), and an optional query must match the
// query class without carrying its own td_* parameter.
func validPreviewPath(p string) bool {
	parts := strings.SplitN(p, "?", 2)
	pathOnly := parts[0]
	if strings.HasPrefix(pathOnly, "//") || !previewPathRe.MatchString(pathOnly) {
		return false
	}
	if len(parts) == 2 {
		query := parts[1]
		if !previewQueryRe.MatchString(query) || previewQueryTDRe.MatchString(query) {
			return false
		}
	}
	return true
}

// isSafeRelpath mirrors v11 TemplateFilePathGuard::isSafeRelpath: non-empty, no
// NUL byte, no backslash, no leading/trailing '/', and no empty/./.. segment.
func isSafeRelpath(relpath string) bool {
	if relpath == "" {
		return false
	}
	if strings.IndexByte(relpath, 0) >= 0 {
		return false
	}
	if strings.ContainsRune(relpath, '\\') {
		return false
	}
	if strings.HasPrefix(relpath, "/") || strings.HasSuffix(relpath, "/") {
		return false
	}
	for _, seg := range strings.Split(relpath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// isAllowedRelpath mirrors v11 ThemePackAsset::isAllowedRelpath: only the
// page-builder-components/ and asset/ prefixes are servable.
func isAllowedRelpath(relpath string) bool {
	return strings.HasPrefix(relpath, "page-builder-components/") || strings.HasPrefix(relpath, "asset/")
}

// guessMime mirrors v11 ThemePackAsset::guessMime.
func guessMime(relpath string) string {
	switch {
	case strings.HasSuffix(relpath, ".css"):
		return "text/css; charset=utf-8"
	case strings.HasSuffix(relpath, ".js"):
		return "application/javascript; charset=utf-8"
	case strings.HasSuffix(relpath, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(relpath, ".png"):
		return "image/png"
	case strings.HasSuffix(relpath, ".woff2"):
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}
