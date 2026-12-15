// Package records implements the D08 「用户记录类型与对象键」 slice: the
// user_record.type classification (browse/collect/want/play/download) and the
// normalization of the uk_user_obj object key (mid, type, rid, sid, nid),
// mirroring v11 UserRecordService
// (app/common/service/UserRecordService.php) — the type constants and
// WRITABLE_TYPES / READABLE_ONLY_TYPES / CLEAR_ONLY_TYPES whitelists, the
// per-type mid whitelists (ALLOWED_MID_FOR_COLLECT_WANT /
// ALLOWED_MID_FOR_PLAY / DOWNLOAD_RECORD_MIDS), and the sid/nid normalization
// inside upsert() + assertPlayTargetValid() + recordBrowse() + recordDownload().
//
// The uk_user_obj unique key is [user_id, mid, type, rid, sid, nid]. The
// object part — (mid, type, rid, sid, nid) — is what this package normalizes;
// user_id is supplied by the caller and is deliberately not part of the object
// key here. Normalizing the key correctly is what makes the single INSERT ...
// ON DUPLICATE KEY UPDATE atomic: the same logical content object must always
// fold to the same key, otherwise a stray sid/nid would create duplicate rows.
// Concretely:
//
//   - collect (2) / want (3) / browse (1): sid and nid are forced to 0 — v11
//     "收藏/想看不使用子定位字段，统一归零，避免同一内容因客户端误传 sid/nid
//     而在 uk_user_obj 下产生多行".
//   - play (4): mid=1 (vod) keeps sid/nid as given (line/episode); mid=2 (art)
//     forces sid=0 and requires nid>=1 (page number, v11 "文章记录恒存 sid=0");
//     mid=12 (manga) requires sid>=1 and nid>=1 (source line/chapter).
//   - download (5): keeps sid/nid as given.
//
// The slice is self-contained and side-effect free. The two DB-backed
// existence checks — an art page (v11 ArtPublicService::page) and a manga
// chapter (v11 MangaPublicService::chapter) — are expressed through injected
// hooks so a later GORM adapter can plug the art/manga tables without touching
// this package; a nil hook skips that lookup (the DB-backed check belongs to
// the integration layer). Tests run against synthetic hooks only; no database,
// network or real data is involved.
//
// Out of scope here and left to the integrator: the position/duration progress
// clamping (position>duration folds to duration), the touch microsecond
// monotonic counter, the write rate limit (Valkey fixed window), the vod
// download paywall/forbidden check (ContentUnlockService), the dynamic-stream
// and task-progress side effects on new favourites, and the strict JSON integer
// decode (rejecting 1.5 / "1e3" / negative, mirroring v11 ConcernsStrictIntegers
// — that is the decode/validate layer's job). All of those belong to other
// slices; this package owns exactly the record types and the object key.
package records

import (
	"context"
	"errors"
)

// Record types carried by user_record.type. The migration's column comment is
// stale ("1收藏 2播放记录 3评分 4想看"); these constants follow the code,
// v11 UserRecordService: TYPE_BROWSE=1, TYPE_COLLECT=2, TYPE_WANT=3,
// TYPE_PLAY=4, TYPE_DOWNLOAD=5 (a recorded difference).
const (
	// TypeBrowse is the v10 legacy browse record (type=1), written by
	// recordBrowse() and only clearable (never part of the default list
	// aggregation).
	TypeBrowse uint8 = 1
	// TypeCollect is a favourite (收藏, type=2).
	TypeCollect uint8 = 2
	// TypeWant is a watch-later (想看, type=3).
	TypeWant uint8 = 3
	// TypePlay is a play history / resume position (播放历史/续播, type=4),
	// also carrying chapter reading progress for art/manga.
	TypePlay uint8 = 4
	// TypeDownload is a download history (下载历史, type=5), written by
	// recordDownload() and readable/clearable but not part of the generic
	// upsert writable set.
	TypeDownload uint8 = 5
)

// Content module ids carried by user_record.mid (v11 MID_VOD .. MID_MANGA).
const (
	MIDVod     uint8 = 1
	MIDArt     uint8 = 2
	MIDTopic   uint8 = 3
	MIDActor   uint8 = 8
	MIDRole    uint8 = 9
	MIDWebsite uint8 = 11
	MIDManga   uint8 = 12
)

// Type whitelists, mirroring v11 UserRecordService.
var (
	// writableTypes is WRITABLE_TYPES: the types the generic upsert path
	// accepts (collect, want, play). Browse and download are routed to their
	// own write paths, so they are deliberately absent.
	writableTypes = [...]uint8{TypeCollect, TypeWant, TypePlay}

	// collectWantMids is ALLOWED_MID_FOR_COLLECT_WANT: every content module
	// that carries a count field. Browse shares this whitelist.
	collectWantMids = [...]uint8{MIDVod, MIDArt, MIDTopic, MIDActor, MIDRole, MIDWebsite, MIDManga}

	// playMids is ALLOWED_MID_FOR_PLAY: video (by second) plus article/manga
	// (by page/chapter).
	playMids = [...]uint8{MIDVod, MIDArt, MIDManga}

	// downloadMids is DOWNLOAD_RECORD_MIDS: v10 Ulog::saveData() whitelist.
	downloadMids = [...]uint8{MIDVod, MIDArt, MIDTopic, MIDActor, MIDManga}
)

// WritableTypes returns the types the generic upsert path accepts, in v11
// WRITABLE_TYPES order (collect, want, play).
func WritableTypes() []uint8 { return append([]uint8(nil), writableTypes[:]...) }

// IsWritableType reports whether t is accepted by the generic upsert path
// (v11 WRITABLE_TYPES: 2, 3, 4).
func IsWritableType(t uint8) bool { return t == TypeCollect || t == TypeWant || t == TypePlay }

// IsReadableOnlyType reports whether t is a read/clear-only type that the
// generic upsert path rejects but list/clear accept explicitly (v11
// READABLE_ONLY_TYPES: 5 download).
func IsReadableOnlyType(t uint8) bool { return t == TypeDownload }

// IsClearOnlyType reports whether t is only clearable, not writable nor part
// of the default list aggregation (v11 CLEAR_ONLY_TYPES: 1 browse).
func IsClearOnlyType(t uint8) bool { return t == TypeBrowse }

// IsKnownType reports whether t is one of the five record types (1–5) that
// list/clear accept as an explicit type filter or clear target.
func IsKnownType(t uint8) bool { return t >= TypeBrowse && t <= TypeDownload }

// CollectWantMids returns the mid whitelist shared by collect/want/browse
// (v11 ALLOWED_MID_FOR_COLLECT_WANT).
func CollectWantMids() []uint8 { return append([]uint8(nil), collectWantMids[:]...) }

// IsCollectWantMid reports whether mid is allowed for collect/want/browse.
func IsCollectWantMid(mid uint8) bool { return midIn(mid, collectWantMids[:]) }

// PlayMids returns the mid whitelist for play history (v11 ALLOWED_MID_FOR_PLAY).
func PlayMids() []uint8 { return append([]uint8(nil), playMids[:]...) }

// IsPlayMid reports whether mid is allowed for play history.
func IsPlayMid(mid uint8) bool { return midIn(mid, playMids[:]) }

// DownloadMids returns the mid whitelist for download history (v11
// DOWNLOAD_RECORD_MIDS).
func DownloadMids() []uint8 { return append([]uint8(nil), downloadMids[:]...) }

// IsDownloadMid reports whether mid is allowed for download history.
func IsDownloadMid(mid uint8) bool { return midIn(mid, downloadMids[:]) }

func midIn(mid uint8, allowed []uint8) bool {
	for _, m := range allowed {
		if m == mid {
			return true
		}
	}
	return false
}

// Machine codes carried by this package's errors. They match v11 ErrorCode
// strings (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1.
const (
	// CodeValidationFailed is the 422 for a bad type, rid, mid, sid or nid.
	CodeValidationFailed = "validation_failed"
	// CodeNotFound is the 404 for a play target (art page / manga chapter)
	// whose row does not exist.
	CodeNotFound = "not_found"
)

// Sentinel errors. Each distinct rule gets its own sentinel so tests can
// assert exactly which rule fired; Code maps them back to the v11 machine
// code. They are returned directly (unwrapped) so callers can use errors.Is.
var (
	// ErrType reports a type outside the known 1–5 range.
	ErrType = errors.New("records: invalid type")
	// ErrRID reports a non-positive rid.
	ErrRID = errors.New("records: rid must be positive")
	// ErrMID reports a mid not allowed for the record type.
	ErrMID = errors.New("records: mid not allowed for type")
	// ErrSID reports an invalid sid for the type/mid (e.g. manga play sid < 1).
	ErrSID = errors.New("records: invalid sid")
	// ErrNID reports an invalid nid for the type/mid (e.g. art/manga play nid < 1).
	ErrNID = errors.New("records: invalid nid")
	// ErrPageNotFound reports an art page that does not exist.
	ErrPageNotFound = errors.New("records: art page not found")
	// ErrChapterNotFound reports a manga chapter that does not exist.
	ErrChapterNotFound = errors.New("records: manga chapter not found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrPageNotFound), errors.Is(err, ErrChapterNotFound):
		return CodeNotFound
	case errors.Is(err, ErrType), errors.Is(err, ErrRID), errors.Is(err, ErrMID),
		errors.Is(err, ErrSID), errors.Is(err, ErrNID):
		return CodeValidationFailed
	default:
		return ""
	}
}

// ObjectKey is the normalized object part of the uk_user_obj unique key:
// (mid, type, rid, sid, nid). user_id completes the six-column key but is the
// caller's concern and is not stored here. All fields are unsigned to match
// the unsigned user_record columns (mid/sid/type tinyint, nid smallint,
// rid int).
type ObjectKey struct {
	MID  uint8
	Type uint8
	RID  uint32
	SID  uint8
	NID  uint16
}

// Write is the object part of a record write request. It mirrors the
// mid/type/rid/sid/nid subset of the v11 upsert data array after the strict
// integer decode (position/duration are progress, handled by another slice).
// For collect/want/browse, SID/NID are ignored and normalized away, and for
// art play SID is discarded (NID is the page number and is kept) — the caller
// may pass whatever the client sent, including stray values, and NormalizeKey
// folds them to the canonical object key.
type Write struct {
	MID  uint8
	Type uint8
	RID  uint32
	SID  uint8
	NID  uint16
}

// PageExists reports whether the art module has page nid of content rid (v11
// ArtPublicService::page returning non-null). A nil hook skips the lookup.
type PageExists func(ctx context.Context, rid uint32, nid uint32) (bool, error)

// ChapterExists reports whether the manga module has chapter sid/nid of
// content rid (v11 MangaPublicService::chapter returning non-null). A nil hook
// skips the lookup.
type ChapterExists func(ctx context.Context, rid uint32, sid uint32, nid uint32) (bool, error)

// Service implements the D08 record type / object key slice.
type Service struct {
	pageExists    PageExists
	chapterExists ChapterExists
}

// New returns a Service backed by the given existence hooks. Either hook may be
// nil to skip its lookup until the DB adapter is wired (pure/contract mode).
func New(pageExists PageExists, chapterExists ChapterExists) *Service {
	return &Service{pageExists: pageExists, chapterExists: chapterExists}
}

// NormalizeKey validates a record write against the per-type mid/sid/nid rules
// and returns the normalized object key. It covers all five record types:
// browse (1), collect (2), want (3), play (4) and download (5). On failure it
// returns the offending sentinel error and no key.
//
// Validation order is: type known → rid >= 1 → mid allowed for type → sid/nid
// rules → existence lookups. Among the pure validation checks the order is not
// externally observable (all map to validation_failed 422); it is a clean
// internal convention.
func (s *Service) NormalizeKey(ctx context.Context, w Write) (ObjectKey, error) {
	switch w.Type {
	case TypeBrowse:
		return s.normalizeBrowse(w)
	case TypeCollect, TypeWant:
		return s.normalizeCollectWant(w)
	case TypePlay:
		return s.normalizePlay(ctx, w)
	case TypeDownload:
		return s.normalizeDownload(w)
	default:
		return ObjectKey{}, ErrType
	}
}

// normalizeBrowse mirrors v11 recordBrowse(): mid must be in the
// collect/want/browse whitelist, and sid/nid are forced to 0 (browse never
// uses sub-location fields).
func (s *Service) normalizeBrowse(w Write) (ObjectKey, error) {
	if w.RID < 1 {
		return ObjectKey{}, ErrRID
	}
	if !IsCollectWantMid(w.MID) {
		return ObjectKey{}, ErrMID
	}
	return ObjectKey{MID: w.MID, Type: TypeBrowse, RID: w.RID}, nil
}

// normalizeCollectWant mirrors the non-play branch of v11 upsert(): mid must be
// in the collect/want whitelist, and sid/nid are forced to 0 so a stray
// sid/nid cannot produce duplicate rows under uk_user_obj.
func (s *Service) normalizeCollectWant(w Write) (ObjectKey, error) {
	if w.RID < 1 {
		return ObjectKey{}, ErrRID
	}
	if !IsCollectWantMid(w.MID) {
		return ObjectKey{}, ErrMID
	}
	return ObjectKey{MID: w.MID, Type: w.Type, RID: w.RID}, nil
}

// normalizePlay mirrors v11 assertPlayTargetValid() plus the upsert() sid/nid
// assignment:
//
//   - mid=1 (vod): sid/nid kept as given, no existence check (v10 Ulog
//     saveProgress tolerance — deleted content may leave residual progress rows).
//   - mid=2 (art): sid forced to 0, nid must be >= 1 (page number); the page
//     existence is checked via the injected PageExists hook.
//   - mid=12 (manga): sid and nid must be >= 1 (source line / chapter); the
//     chapter existence is checked via the injected ChapterExists hook.
func (s *Service) normalizePlay(ctx context.Context, w Write) (ObjectKey, error) {
	if w.RID < 1 {
		return ObjectKey{}, ErrRID
	}
	switch w.MID {
	case MIDVod:
		return ObjectKey{MID: MIDVod, Type: TypePlay, RID: w.RID, SID: w.SID, NID: w.NID}, nil
	case MIDArt:
		if w.NID < 1 {
			return ObjectKey{}, ErrNID
		}
		if err := s.checkArtPage(ctx, w.RID, uint32(w.NID)); err != nil {
			return ObjectKey{}, err
		}
		return ObjectKey{MID: MIDArt, Type: TypePlay, RID: w.RID, NID: w.NID}, nil
	case MIDManga:
		if w.SID < 1 {
			return ObjectKey{}, ErrSID
		}
		if w.NID < 1 {
			return ObjectKey{}, ErrNID
		}
		if err := s.checkMangaChapter(ctx, w.RID, uint32(w.SID), uint32(w.NID)); err != nil {
			return ObjectKey{}, err
		}
		return ObjectKey{MID: MIDManga, Type: TypePlay, RID: w.RID, SID: w.SID, NID: w.NID}, nil
	default:
		return ObjectKey{}, ErrMID
	}
}

// normalizeDownload mirrors v11 recordDownload(): mid must be in the download
// whitelist, and sid/nid are kept as given. The vod paywall/forbidden check
// (ContentUnlockService) is the trade domain's concern, not this slice.
func (s *Service) normalizeDownload(w Write) (ObjectKey, error) {
	if w.RID < 1 {
		return ObjectKey{}, ErrRID
	}
	if !IsDownloadMid(w.MID) {
		return ObjectKey{}, ErrMID
	}
	return ObjectKey{MID: w.MID, Type: TypeDownload, RID: w.RID, SID: w.SID, NID: w.NID}, nil
}

func (s *Service) checkArtPage(ctx context.Context, rid, nid uint32) error {
	if s.pageExists == nil {
		return nil
	}
	found, err := s.pageExists(ctx, rid, nid)
	if err != nil {
		return err
	}
	if !found {
		return ErrPageNotFound
	}
	return nil
}

func (s *Service) checkMangaChapter(ctx context.Context, rid, sid, nid uint32) error {
	if s.chapterExists == nil {
		return nil
	}
	found, err := s.chapterExists(ctx, rid, sid, nid)
	if err != nil {
		return err
	}
	if !found {
		return ErrChapterNotFound
	}
	return nil
}
