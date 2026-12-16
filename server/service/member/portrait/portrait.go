// Package portrait implements the D08 「会员头像」 slice: POST /api/user/portrait
// (upload) and DELETE /api/user/portrait (remove), mirroring v11
// UserPortraitService (app/common/service/UserPortraitService.php, domain
// 08-member.md §A.4). It owns exactly the rules named in the task — the
// portrait_status switch gate, the extension/size/MIME file validation, the
// immutable-object write-then-switch-reference ordering, and the idempotent
// remove — and nothing else.
//
// The slice is self-contained and side-effect free: the `user` table
// (portrait / portrait_thumb columns), the annex ledger (the current portrait
// row keyed by mid=UserPortrait, rid=user.id) and the object bucket are all
// expressed through one small injected Store interface, so the later GORM /
// RustFS adapters wire the real table and bucket without this package
// changing. Tests run against an in-memory store with synthetic bytes only;
// no database, network, bucket or real data is involved.
//
// v11 facts reproduced here (UserPortraitService.php + AnnexService.php,
// read-only reference):
//
//   - The switch gate is checked first, before any file validation or write:
//     config.user.portrait_status !== true raises portrait_disabled (HTTP
//     403). remove() does NOT check the switch — deleting a portrait is always
//     allowed and idempotent (the v11 remove() body has no switch read).
//   - File validation order: claimed extension whitelist (upload.image_exts,
//     upload_ext_forbidden 422), then declared size (upload.image_max_size,
//     upload_too_large 422), then real-MIME sniff via the file magic bytes
//     (finfo in v11) mapped onto the same four supported formats
//     jpg/png/gif/webp, with the canonical extension still required to be in
//     the whitelist (upload_mime_mismatch 422). A missing file field is the
//     HTTP layer's validation_failed (422), reproduced here as a nil file.
//   - Write-then-switch: the validated (recoded) bytes are stored through
//     StoreOrReuse — content-addressed by the sha256 hash, so a second upload
//     of identical bytes reuses the existing annex row (v11 AnnexService
//     ::storeOrReuse) — and only then is the reference switched: the current
//     annex row is released (mid/rid -> NULL, only on an exact (mid, rid)
//     match, never deleting the object bytes) and user.portrait /
//     portrait_thumb updated to the new absolute URL. A store failure before
//     the switch leaves the previous row and columns untouched, so the old
//     version stays readable.
//   - The old reference is released only when the new annex row differs from
//     the old one (v11 `oldAnnex.id !== annex.id` guard), which is exactly the
//     content-dedup case: re-uploading identical bytes reuses the same row and
//     therefore does not release anything.
//   - Remove clears user.portrait / portrait_thumb and releases the current
//     annex reference without deleting the object bytes (v11 orphan cleanup
//     happens only in annex:prune, never in a request). With no portrait it
//     still succeeds (idempotent).
//
// Out of scope for this slice (separate owners): the GD image decode + resize
// to config.user.portrait_size (ImageRecoder::recodeToSize — no image library
// is pulled into this pure slice; the injected Recoder port is wired to the
// real recoder before the object write), the finfo sniffing implementation
// (http.DetectContentType is the default MimeDetector), the HTTP multipart
// handling and status mapping, the GORM/Valkey adapters and the router/menu
// wiring.
package portrait

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings (reference/raw/errors.tsv) so the HTTP adapter can map them 1:1
// (portrait_disabled -> 403; the rest -> 422).
const (
	CodePortraitDisabled   = "portrait_disabled"
	CodeUploadExtForbidden = "upload_ext_forbidden"
	CodeUploadTooLarge     = "upload_too_large"
	CodeUploadMimeMismatch = "upload_mime_mismatch"
	CodeValidationFailed   = "validation_failed"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes. Object-write and
// store failures are wrapped fmt.Errorf errors (not sentinels) so the HTTP
// adapter maps them to internal_error:500, exactly like the annex slice.
var (
	ErrPortraitDisabled   = errors.New("member/portrait: portrait_disabled")
	ErrUploadExtForbidden = errors.New("member/portrait: upload_ext_forbidden")
	ErrUploadTooLarge     = errors.New("member/portrait: upload_too_large")
	ErrUploadMimeMismatch = errors.New("member/portrait: upload_mime_mismatch")
	ErrValidationFailed   = errors.New("member/portrait: validation_failed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrPortraitDisabled):
		return CodePortraitDisabled
	case errors.Is(err, ErrUploadExtForbidden):
		return CodeUploadExtForbidden
	case errors.Is(err, ErrUploadTooLarge):
		return CodeUploadTooLarge
	case errors.Is(err, ErrUploadMimeMismatch):
		return CodeUploadMimeMismatch
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// Config is the resolved `user` + `upload` scope for one request, read fresh
// per call. The zero value is the fail-closed fallback (switch off, empty
// whitelist, zero max size): a nil ConfigProvider therefore rejects every
// upload, matching this codebase's nil-dependency stance. The production
// provider reads the config table where user.portrait_status defaults to true
// and upload.image_exts / image_max_size / image_quality carry their v11
// defaults.
type Config struct {
	// PortraitStatus is user.portrait_status: when false the upload is refused
	// with portrait_disabled before any validation or write.
	PortraitStatus bool
	// PortraitSize is user.portrait_size (v11 default "100x100"): the
	// target width x height the recoder stretches to, parsed by
	// ParsePortraitSize.
	PortraitSize string
	// ImageExts is upload.image_exts: the allowed extension whitelist,
	// lowercase and without the leading dot (v11 default
	// [jpg jpeg png gif webp]).
	ImageExts []string
	// ImageMaxSize is upload.image_max_size in bytes (v11 default 5*1024*1024).
	ImageMaxSize int64
	// ImageQuality is upload.image_quality, passed through to the recoder.
	ImageQuality int
}

// ConfigProvider returns the resolved Config for one request, mirroring
// ConfigService::get('user') + get('upload') read fresh per call. A nil
// provider yields the zero Config (switch off).
type ConfigProvider func() Config

// User is the minimal member identity the portrait slice reads. A GORM adapter
// maps `user` table rows onto it.
type User struct {
	ID uint32
}

// File is the submitted upload payload, mirroring v11 UploadedFile: the
// original filename (for the claimed-extension check), the declared size (the
// multipart part size, used for the too-large gate) and the full raw bytes
// (read exactly once).
type File struct {
	Name string
	Size int64
	Data []byte
}

// MimeDetector sniffs the real MIME type from the leading magic bytes,
// standing in for v11's finfo(FILEINFO_MIME_TYPE). A nil detector falls back to
// net/http's content sniffing.
type MimeDetector func(data []byte) string

// Encoded is the recoder output: the re-encoded bytes plus the canonical MIME
// and extension the bytes were encoded to (v11 ImageRecoder::recodeToSize
// return shape {bytes, ext, mime}).
type Encoded struct {
	Bytes []byte
	Mime  string
	Ext   string
}

// Recoder mirrors v11 ImageRecoder::recodeToSize (decode -> stretch to width x
// height -> re-encode), the only safe way to strip non-pixel payloads from an
// upload. ok=false means the decode failed (content corrupt, or finfo and the
// decoder disagree) and the upload must be refused with upload_mime_mismatch.
// A nil recoder rejects everything (fail-closed), so a misconfigured service
// never stores unsanitized bytes.
type Recoder interface {
	RecodeToSize(bytes []byte, mime string, quality int, width, height int) (Encoded, bool)
}

// Deps bundles the injectable pure-computation dependencies. Any nil
// dependency falls back to a fail-closed default (a nil MimeDetector uses
// net/http sniffing, a nil Recoder rejects every upload).
type Deps struct {
	Mime    MimeDetector
	Recoder Recoder
}

// Service implements the D08 portrait slice: Upload (v11 upload()) and Delete
// (v11 remove()).
type Service struct {
	store   Store
	config  ConfigProvider
	mime    MimeDetector
	recoder Recoder
	now     func() time.Time
	diskURL func(disk string) string
}

// Option configures a Service.
type Option func(*Service)

// WithNow injects the clock used for storage keys (default: time.Now).
func WithNow(fn func() time.Time) Option {
	return func(s *Service) { s.now = fn }
}

// WithDiskURL injects the disk public-prefix resolver used to build the
// absolute portrait URL (default: every disk has no public prefix, so URLs
// resolve to "" — production wiring must provide the s3 disk prefix, exactly
// like the annex slice's WithDiskBaseURL).
func WithDiskURL(fn func(disk string) string) Option {
	return func(s *Service) { s.diskURL = fn }
}

// New returns a Service backed by the given store. A nil store fails every
// write, a nil config provider yields the fail-closed zero Config (switch off),
// and nil Deps fall back to fail-closed defaults.
func New(store Store, config ConfigProvider, deps Deps, opts ...Option) *Service {
	if store == nil {
		store = nilStore{}
	}
	if config == nil {
		config = func() Config { return Config{} }
	}
	if deps.Mime == nil {
		deps.Mime = http.DetectContentType
	}
	if deps.Recoder == nil {
		deps.Recoder = rejectRecoder{}
	}
	s := &Service{
		store:   store,
		config:  config,
		mime:    deps.Mime,
		recoder: deps.Recoder,
		now:     time.Now,
		diskURL: func(string) string { return "" },
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Out is the result of a successful upload/remove, mirroring v11's
// {portrait, portrait_thumb} envelope. Both fields are the same absolute URL on
// upload (v11 writes the same value to both columns) and empty on remove.
type Out struct {
	Portrait      string
	PortraitThumb string
}

// Upload mirrors v11 UserPortraitService::upload in order: switch gate, file
// presence, claimed-extension whitelist, declared-size gate, real-MIME sniff
// plus canonical-extension whitelist, recode to the configured size, then the
// content-addressed store (which writes the object and reuses an existing row
// on a hash hit) and only then the reference switch: release the previous
// annex row and update user.portrait / portrait_thumb.
func (s *Service) Upload(ctx context.Context, user User, file *File) (Out, error) {
	cfg := s.config()

	// 1. Switch gate first — before any validation or write.
	if !cfg.PortraitStatus {
		return Out{}, ErrPortraitDisabled
	}

	// 2. Missing file field -> validation_failed (422).
	if file == nil {
		return Out{}, ErrValidationFailed
	}

	// 3. Claimed-extension whitelist (from the original filename).
	claimedExt := fileExt(file.Name)
	if claimedExt == "" || !hasExt(cfg.ImageExts, claimedExt) {
		return Out{}, ErrUploadExtForbidden
	}

	// 4. Declared-size gate (empty or over the cap).
	if file.Size <= 0 || file.Size > cfg.ImageMaxSize {
		return Out{}, ErrUploadTooLarge
	}

	// 5. Real-MIME sniff + canonical-extension whitelist.
	realMime := s.mime(file.Data)
	targetExt, ok := extForMime(realMime)
	if !ok {
		return Out{}, ErrUploadMimeMismatch
	}
	if !hasExt(cfg.ImageExts, targetExt) {
		return Out{}, ErrUploadMimeMismatch
	}

	// 6. Recode to the configured portrait size (the GD heavy lift, injected).
	width, height := ParsePortraitSize(cfg.PortraitSize)
	recoded, ok := s.recoder.RecodeToSize(file.Data, realMime, cfg.ImageQuality, width, height)
	if !ok {
		return Out{}, ErrUploadMimeMismatch
	}

	hash := hashHex(recoded.Bytes)
	key := storageKey(s.now(), hash, recoded.Ext)

	// 7. Capture the current annex row BEFORE the store, so a hash dedup hit
	//    (same row id returned) correctly skips the release — v11 finds
	//    currentAnnex before storeOrReuse.
	old, err := s.store.CurrentAnnex(ctx, annex.MidUserPortrait, int64(user.ID))
	if err != nil {
		return Out{}, err
	}

	rec, err := s.store.StoreOrReuse(ctx, AnnexMeta{
		Disk:         annex.DefaultDisk,
		Path:         key,
		Hash:         hash,
		Mime:         recoded.Mime,
		Ext:          recoded.Ext,
		OriginalName: "portrait." + recoded.Ext,
		Mid:          annex.MidUserPortrait,
		Rid:          int64(user.ID),
	}, recoded.Bytes)
	if err != nil {
		return Out{}, err
	}

	// 8. Switch the reference: release the old row (only when it differs from
	//    the new one) and write the user columns.
	if old != nil && old.ID != rec.ID {
		if _, err := s.store.ReleaseReference(ctx, old.ID, annex.MidUserPortrait, int64(user.ID)); err != nil {
			return Out{}, err
		}
	}

	url := annex.PublicURL(s.diskURL(rec.Disk), rec.Path)
	if err := s.store.UpdatePortrait(ctx, user.ID, url, url); err != nil {
		return Out{}, err
	}
	return Out{Portrait: url, PortraitThumb: url}, nil
}

// Delete mirrors v11 UserPortraitService::remove: release the current annex
// reference (without deleting object bytes) and clear user.portrait /
// portrait_thumb. With no portrait it still succeeds (idempotent). It does not
// read the portrait_status switch, matching v11 remove().
func (s *Service) Delete(ctx context.Context, user User) (Out, error) {
	old, err := s.store.CurrentAnnex(ctx, annex.MidUserPortrait, int64(user.ID))
	if err != nil {
		return Out{}, err
	}
	if old != nil {
		if _, err := s.store.ReleaseReference(ctx, old.ID, annex.MidUserPortrait, int64(user.ID)); err != nil {
			return Out{}, err
		}
	}
	if err := s.store.UpdatePortrait(ctx, user.ID, "", ""); err != nil {
		return Out{}, err
	}
	return Out{}, nil
}

// mimeToExt mirrors v11 ImageRecoder::MIME_TO_EXT — the four formats the recode
// pipeline supports and the canonical extension each maps to.
var mimeToExt = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/gif":  "gif",
	"image/webp": "webp",
}

// extForMime returns the canonical extension for a recodable MIME and whether
// the MIME is supported (v11 ImageRecoder::supportsMime + MIME_TO_EXT).
func extForMime(mime string) (string, bool) {
	ext, ok := mimeToExt[mime]
	return ext, ok
}

// fileExt returns the lowercase claimed extension of a filename without the
// leading dot (v11 getOriginalExtension, lowercased). It returns "" for a
// dotless name.
func fileExt(name string) string {
	return strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
}

// hasExt reports whether ext is in the whitelist (exact match, already
// lowercase).
func hasExt(allowed []string, ext string) bool {
	for _, e := range allowed {
		if e == ext {
			return true
		}
	}
	return false
}

// hashHex returns the lowercase hex sha256 of b, mirroring v11 hash('sha256',
// $bytes).
func hashHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// storageKey builds the content-addressed immutable object key
// uploads/portrait/<Ymd>/<sha256>.<ext> (v11 UserPortraitService::upload path
// sprintf).
func storageKey(now time.Time, hash, ext string) string {
	return fmt.Sprintf("uploads/portrait/%s/%s.%s", now.Format("20060102"), hash, ext)
}

// portrait-size parsing bounds mirroring v11 UserPortraitService constants.
const (
	fallbackDimension = 100
	minDimension      = 1
	maxDimension      = 2000
)

// ParsePortraitSize mirrors v11 UserPortraitService::parsePortraitSize: the
// v10 `explode('x', strtolower($config['portrait_size']))` semantics — a
// missing `x` makes width and height equal, a malformed / empty / out-of-range
// value falls back to 100x100, and both dimensions are clamped into [1, 2000]
// so a bogus admin config (0x0, an astronomical number) can never make the GD
// resize blow up. It is a pure function exported for direct unit testing,
// matching the v11 public static method.
func ParsePortraitSize(raw string) (int, int) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	width, height, ok := parsePortraitSpec(raw)
	if !ok {
		width, height = fallbackDimension, fallbackDimension
	}
	return clampDimension(width), clampDimension(height)
}

func parsePortraitSpec(raw string) (width, height int, ok bool) {
	if i := strings.IndexByte(raw, 'x'); i >= 0 {
		w, h := raw[:i], raw[i+1:]
		if !digits1to5(w) || !digits1to5(h) {
			return 0, 0, false
		}
		return atoiDigits(w), atoiDigits(h), true
	}
	if !digits1to5(raw) {
		return 0, 0, false
	}
	n := atoiDigits(raw)
	return n, n, true
}

// digits1to5 reports whether s is 1 to 5 ASCII digits, mirroring the v11 regex
// `^\d{1,5}$` (which rejects a leading minus, so a negative input is treated
// as a malformed spec and falls back to the default).
func digits1to5(s string) bool {
	if len(s) == 0 || len(s) > 5 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func atoiDigits(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = n*10 + int(s[i]-'0')
	}
	return n
}

// clampDimension mirrors v11's max(MIN, min(MAX, value===0 ? FALLBACK : value)):
// 0 falls back to the default, then the result is clamped into [1, 2000].
func clampDimension(v int) int {
	if v == 0 {
		v = fallbackDimension
	}
	if v < minDimension {
		v = minDimension
	}
	if v > maxDimension {
		v = maxDimension
	}
	return v
}

// rejectRecoder is the nil-recoder fallback: rejects every upload (fail-closed),
// so a misconfigured service never stores bytes that were not re-encoded.
type rejectRecoder struct{}

func (rejectRecoder) RecodeToSize([]byte, string, int, int, int) (Encoded, bool) {
	return Encoded{}, false
}

// nilStore is the nil-store fallback: every operation fails.
type nilStore struct{}

func (nilStore) CurrentAnnex(_ context.Context, _ int32, _ int64) (*AnnexRecord, error) {
	return nil, errors.New("member/portrait: store not configured")
}
func (nilStore) StoreOrReuse(_ context.Context, _ AnnexMeta, _ []byte) (*AnnexRecord, error) {
	return nil, errors.New("member/portrait: store not configured")
}
func (nilStore) ReleaseReference(_ context.Context, _ int64, _ int32, _ int64) (bool, error) {
	return false, errors.New("member/portrait: store not configured")
}
func (nilStore) UpdatePortrait(_ context.Context, _ uint32, _, _ string) error {
	return errors.New("member/portrait: store not configured")
}
