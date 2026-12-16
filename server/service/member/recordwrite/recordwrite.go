// Package recordwrite implements the D08 「记录写路径」 slice: the generic
// user_record write path — a single INSERT ... ON DUPLICATE KEY UPDATE keyed
// by the uk_user_obj unique index [user_id, mid, type, rid, sid, nid] — for
// the three writable record types (collect 2 / want 3 / play 4), together
// with the two write-time details the pure records slice deliberately left to
// the integration layer:
//
//   - the position/duration progress clamp: for vod play, position > duration
//     (with duration > 0) folds to duration, mirroring v11 UserRecordService::
//     upsert (app/common/service/UserRecordService.php) numeric fault
//     tolerance;
//   - the touch microsecond monotonic counter: the service computes the
//     microsecond base value (v11 touchValue() = round(microtime(true)*1e6))
//     and the Store applies touch = GREATEST(new, touch + 1) inside the same
//     single upsert statement, so two writes landing in the same microsecond
//     still advance touch by at least one and the counter never moves
//     backwards.
//
// Object-key validation and normalization (per-type mid whitelists, the
// sid/nid folding for collect/want/browse, the art-page / manga-chapter
// existence checks) is delegated to the read-only server/service/member/records
// package via records.NormalizeKey — this package owns only the write side.
//
// Out of scope here and owned by other slices: the write rate limit (Valkey
// fixed window, 120/60s per user), the vod download paywall check
// (ContentUnlockService), the browse (1) and download (5) write paths (v11
// recordBrowse / recordDownload, which the generic upsert routes away from),
// the dynamic-stream record and task-progress side effects on a newly-inserted
// favourite (isNewFav), and the v10 access-log write. Tests run against an
// in-memory store with synthetic values only; no database, network or real
// data is involved.
package recordwrite

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
)

// CodeValidationFailed is the 422 machine code for the write-path validation
// failures owned by this slice (a non-writable type, an empty user id) as well
// as the object-key rules it reuses from records. It matches v11
// ErrorCode::ValidationFailed.
const CodeValidationFailed = "validation_failed"

// ErrNotWritable reports a type outside the generic upsert's WRITABLE_TYPES
// (2/3/4). Browse (1) and download (5) route to their own v11 write paths
// (recordBrowse / recordDownload) and are not accepted here.
var ErrNotWritable = errors.New("recordwrite: type not writable by the generic upsert path")

// ErrEmptyUserID reports a zero user_id. The record write path is always a
// signed-in member (v11 Controller-layer UserAuth guarantees it); a zero
// user_id would orphan rows under the uk_user_obj key and is rejected up front.
var ErrEmptyUserID = errors.New("recordwrite: user_id must be positive")

// Code returns the v11 machine code for err. It first defers to records.Code
// so the object-key sentinels this slice reuses keep their mapping, then maps
// this package's own sentinels; an unknown error yields "".
func Code(err error) string {
	if c := records.Code(err); c != "" {
		return c
	}
	switch {
	case errors.Is(err, ErrNotWritable), errors.Is(err, ErrEmptyUserID):
		return CodeValidationFailed
	default:
		return ""
	}
}

// Write is one record write request: the signed-in member plus the object key
// (mid/type/rid/sid/nid) and, for vod play, the play progress. Position and
// Duration are already non-negative (the strict integer decode rejects
// negatives upstream); PositionSet/DurationSet report whether the client
// supplied each field (v11 array_key_exists), which drives the
// progressOmitted preservation rule.
type Write struct {
	UserID uint32
	MID    uint8
	Type   uint8
	RID    uint32
	SID    uint8
	NID    uint16

	Position    uint32
	Duration    uint32
	PositionSet bool
	DurationSet bool
}

// Row is the stored user_record row after a write. Key is the normalized
// object key (mid/type/rid/sid/nid); UserID completes the uk_user_obj unique
// key. Touch is the final (monotonic) microsecond counter; Position/Duration
// are the stored progress; CreatedAt is the write timestamp.
type Row struct {
	UserID    uint32
	Key       records.ObjectKey
	Position  uint32
	Duration  uint32
	Touch     uint64
	CreatedAt time.Time
}

// Service implements the D08 record write path. It is constructed with a
// Store (the atomic upsert boundary) and the read-only records.Service that
// owns object-key normalization.
type Service struct {
	store Store
	keys  *records.Service
	now   func() time.Time
}

// New returns a Service backed by the given store and key normalizer. A nil
// store fails every write (a misconfigured Service never silently succeeds); a
// nil keys service falls back to contract mode with no existence hooks
// (records.New(nil, nil)), which skips the art/manga existence lookups — the
// DB-backed adapter is the integration layer's job.
func New(store Store, keys *records.Service) *Service {
	if store == nil {
		store = nilStore{}
	}
	if keys == nil {
		keys = records.New(nil, nil)
	}
	return &Service{store: store, keys: keys, now: time.Now}
}

// WithClock overrides the service clock (default time.Now), a test hook for
// deterministic touch values. It must be called before any concurrent use.
func (s *Service) WithClock(now func() time.Time) *Service {
	s.now = now
	return s
}

// Upsert writes one record through the atomic INSERT ... ON DUPLICATE KEY
// UPDATE path and returns the stored row. The v11 flow, in order:
//
//  1. reject a zero user_id;
//  2. reject a non-writable type (browse/download route elsewhere);
//  3. normalize and validate the object key via records.NormalizeKey;
//  4. compute the stored position/duration (clamping vod play progress) and
//     the progressOmitted flag;
//  5. hand the row to the store, which applies the touch monotonic bump.
//
// Store errors (including a failed existence lookup inside NormalizeKey)
// propagate verbatim; they are never swallowed or remapped.
func (s *Service) Upsert(ctx context.Context, in Write) (Row, error) {
	if in.UserID == 0 {
		return Row{}, ErrEmptyUserID
	}
	if !records.IsWritableType(in.Type) {
		return Row{}, ErrNotWritable
	}

	key, err := s.keys.NormalizeKey(ctx, records.Write{
		MID: in.MID, Type: in.Type, RID: in.RID, SID: in.SID, NID: in.NID,
	})
	if err != nil {
		return Row{}, err
	}

	position, duration, progressOmitted := progressFor(key, in)

	now := s.now()
	row := Row{
		UserID:    in.UserID,
		Key:       key,
		Position:  position,
		Duration:  duration,
		Touch:     uint64(now.UnixMicro()),
		CreatedAt: now,
	}
	return s.store.Upsert(ctx, row, progressOmitted)
}

// progressFor computes the stored position/duration and the progressOmitted
// flag for a normalized object key. Only vod play carries progress; every
// other type/mid stores 0. For vod play, position > duration (with duration >
// 0) folds to duration — v11 upsert's numeric fault tolerance — and a write
// carrying neither position nor duration leaves the existing row's progress
// untouched (v11 progressOmitted, issue #110: the video page load write does
// not clear the resume position).
func progressFor(key records.ObjectKey, in Write) (position, duration uint32, omitted bool) {
	if key.Type != records.TypePlay || key.MID != records.MIDVod {
		return 0, 0, false
	}
	position = in.Position
	duration = in.Duration
	if duration > 0 && position > duration {
		position = duration
	}
	omitted = !in.PositionSet && !in.DurationSet
	return position, duration, omitted
}
