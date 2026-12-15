// Package annex implements the D16 附件台账 slice: the annex ledger
// (disk/path/size/mime/ext), immutable-object read/write against the isolated
// RustFS bucket, URL resolution for callers such as adminloginbg, and the
// reference-guarded delete/prune rules. It mirrors v11
// app/common/service/upload/AnnexService.php (storeOrReuse/delete/batchDelete/
// prune) and the content-addressed immutable storage key of UploadService.php.
//
// The package is self-contained and side-effect free. Persistence (the `annex`
// table) and object storage (the isolated RustFS bucket) are expressed through
// two small injected interfaces — Store and ObjectStore — so the later
// GORM/S3 adapters wire the real table and bucket without this package
// changing. Tests run against in-memory implementations with synthetic data
// only; no database, network, bucket or real data is involved.
//
// Semantics mirrored from v11:
//
//   - immutable object first: bytes are written to a content-addressed key
//     (uploads/<Ymd>/<sha256>.<ext>), read back and checksum-verified, and only
//     then is the ledger row created or switched to reference that object. A
//     write or validation failure leaves any previous row (and its object)
//     untouched, so the old version stays readable.
//   - delete: a row with a real reference (mid set and not LegacyUpload=37) is
//     refused without force; force deletes the object first, then the row
//     (v11 deleteRow ordering, so a crash leaves an observable "object still
//     present, ledger gone" soft state rather than a dead link).
//   - prune: only unreferenced (mid==0) rows older than the threshold are
//     removed; any referenced object (including LegacyUpload) is never touched,
//     and the configured watermark image (config scope "watermark", name
//     "image_annex_id") is exempted even when its row is unreferenced.
//   - ResolveURL: a missing row reports found=false (never an error), matching
//     v11 AnnexService::find returning null for the adminloginbg skip path.
package annex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Reference-source modules written into annex.mid (v11 AnnexMid). MidNone (0)
// is the SQL NULL "unreferenced" value. LegacyUpload is excluded from "real
// reference" for delete guarding but is still non-zero, so prune keeps it.
const (
	MidNone               int32 = 0  // 未被引用（SQL NULL）
	MidVod                int32 = 1  // 影片
	MidArt                int32 = 2  // 文章
	MidTopic              int32 = 3  // 专题
	MidActor              int32 = 8  // 演员
	MidRole               int32 = 9  // 角色
	MidWebsite            int32 = 11 // 网站
	MidManga              int32 = 12 // 漫画
	MidAdminLoginBg       int32 = 30 // 后台登录背景（插件）
	MidUserPortrait       int32 = 31 // 会员头像
	MidSiteLogo           int32 = 32 // 站点 Logo
	MidSiteWapLogo        int32 = 33 // 站点 Wap Logo
	MidSiteBanner         int32 = 34 // 站点 Banner
	MidSiteAppLaunchImage int32 = 35 // 站点启动图
	MidThemeDisplay       int32 = 36 // 主题呈现图片
	MidLegacyUpload       int32 = 37 // v10 本地 upload/ 迁移的历史文件
)

// DefaultDisk is the object-storage disk used for new uploads (v11 always
// writes new objects to the `s3` disk).
const DefaultDisk = "s3"

// Record is one `annex` ledger row. Disk/Path/Size/MIME/Ext are the core
// ledger fields of the base table; Hash is the content sha256 that doubles as
// the immutable-key material and the write validation checksum; MID/RID are the
// reference-source columns (MID==MidNone means unreferenced).
type Record struct {
	ID           int64
	Disk         string
	Path         string
	Hash         string
	Size         int64
	MIME         string
	Ext          string
	OriginalName string
	MID          int32
	RID          int64
	CreatedAt    time.Time
}

// HasRealReference reports whether the row is referenced by a real domain:
// mid set and not LegacyUpload (37). LegacyUpload is referenced but its source
// cannot be reverse-resolved, so v11 treats it as deletable without force while
// prune still keeps it (mid != 0).
func (r *Record) HasRealReference() bool {
	return r.MID != MidNone && r.MID != MidLegacyUpload
}

// Machine codes carried by this package's errors, matching the v11 error
// strings so the HTTP adapter can map them 1:1 (annex_not_found → 404,
// annex_in_use → 422). The object-mismatch code has no v11 HTTP mapping; it is
// an internal integrity failure surfaced by the storage adapter.
const (
	CodeNotFound = "annex_not_found"
	CodeInUse    = "annex_in_use"
	// CodeObjectMismatch is the integrity failure raised when the object read
	// back from the bucket does not match the bytes/hash that were written.
	CodeObjectMismatch = "annex_object_mismatch"
)

// Sentinel errors. They are returned directly (unwrapped where possible) so
// callers can use errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrNotFound       = errors.New("annex: annex_not_found")
	ErrInUse          = errors.New("annex: annex_in_use")
	ErrObjectMismatch = errors.New("annex: annex_object_mismatch")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrInUse):
		return CodeInUse
	case errors.Is(err, ErrObjectMismatch):
		return CodeObjectMismatch
	default:
		return ""
	}
}

// hashHex returns the lowercase hex sha256 of b, mirroring v11 hash('sha256',
// $bytes).
func hashHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// storageKey builds the content-addressed immutable object key
// `uploads/<Ymd>/<sha256>.<ext>` (v11 UploadService::buildStorageKey, 取舍 4:
// the key depends only on the date + content hash + whitelisted extension).
func storageKey(now time.Time, hash, ext string) string {
	return fmt.Sprintf("uploads/%s/%s.%s", now.Format("20060102"), hash, ext)
}

// PublicURL builds the public object URL for a ledger path on the given disk's
// public prefix, mirroring v11 LegacyUploadUrl::forKey / Aws::url: the prefix
// is right-trimmed of "/", the path is split into segments (each
// rawurlencode'd), and empty/./../, backslash and control-character segments
// make the path unsafe (returns ""). It returns "" when the disk has no public
// prefix configured.
func PublicURL(baseURL, path string) string {
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		return ""
	}
	segs, ok := safeSegments(path)
	if !ok {
		return ""
	}
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return base + "/" + strings.Join(segs, "/")
}

// safeSegments splits an object key into path segments, rejecting empty, ".",
// "..", backslash and control characters (v11 LegacyUploadUrl::safeSegments).
func safeSegments(key string) ([]string, bool) {
	for i := 0; i < len(key); i++ {
		if key[i] < 0x20 || key[i] == 0x7f || key[i] == '\\' {
			return nil, false
		}
	}
	parts := strings.Split(key, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return nil, false
		}
	}
	return parts, true
}

// Store is the persistence boundary for the `annex` table. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// FindByID returns the row for id, or nil when it does not exist.
	FindByID(ctx context.Context, id int64) (*Record, error)
	// Create inserts a brand-new row and returns it with its assigned ID.
	Create(ctx context.Context, rec *Record) (*Record, error)
	// UpdateObject switches the row's object reference to the new immutable
	// object (path/hash/size/mime/ext). It returns ErrNotFound when the row is
	// missing.
	UpdateObject(ctx context.Context, id int64, path, hash string, size int64, mime, ext string) (*Record, error)
	// Delete removes the row by id.
	Delete(ctx context.Context, id int64) error
	// ListUnreferenced returns rows with MID==MidNone whose CreatedAt is
	// strictly before `before`, ordered by id ascending. It mirrors v11 prune's
	// `whereNull('mid')->where('created_at', '<', threshold)`.
	ListUnreferenced(ctx context.Context, before time.Time) ([]Record, error)
}

// ObjectStore is the isolated RustFS bucket boundary. All object bytes are read
// and written through this interface only — never a node-local filesystem, so
// the "all reads/writes go through the isolated bucket" invariant holds by
// construction. A production S3/RustFS adapter implements it; MemoryObjectStore
// backs tests.
type ObjectStore interface {
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
}
