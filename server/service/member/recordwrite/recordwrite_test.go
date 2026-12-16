package recordwrite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
)

func ctx() context.Context { return context.Background() }

// fixedNow is a deterministic wall clock so two consecutive upserts land in
// the same microsecond, forcing the GREATEST(new, touch+1) bump — the exact
// condition the monotonic counter exists for.
var fixedNow = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// newService returns a Service backed by a MemoryStore and a fixed clock. The
// key normalizer uses nil existence hooks (contract mode); tests that need an
// existence lookup build their own records.Service.
func newService() (*MemoryStore, *Service) {
	store := NewMemoryStore()
	svc := New(store, records.New(nil, nil))
	svc.WithClock(func() time.Time { return fixedNow })
	return store, svc
}

func neverFoundPage() records.PageExists {
	return func(_ context.Context, _, _ uint32) (bool, error) { return false, nil }
}

// playWrite builds a vod play write with the given sid/nid and progress.
func playWrite(userID uint32, sid uint8, nid uint16, position, duration uint32) Write {
	return Write{
		UserID: userID, MID: records.MIDVod, Type: records.TypePlay, RID: 1,
		SID: sid, NID: nid,
		Position: position, Duration: duration,
		PositionSet: true, DurationSet: true,
	}
}

// --- G05: same object key twice -> one row, touch monotonic ---

func TestUpsertSameKeySingleRowTouchMonotonic(t *testing.T) {
	store, svc := newService()
	in := playWrite(7, 1, 3, 10, 100)

	r1, err := svc.Upsert(ctx(), in)
	if err != nil {
		t.Fatalf("Upsert(first) err = %v, want nil", err)
	}
	r2, err := svc.Upsert(ctx(), in)
	if err != nil {
		t.Fatalf("Upsert(second) err = %v, want nil", err)
	}

	if n := store.Count(7); n != 1 {
		t.Fatalf("rows after two same-key upserts = %d, want 1", n)
	}
	if r2.Touch <= r1.Touch {
		t.Fatalf("touch not monotonic: first=%d second=%d", r1.Touch, r2.Touch)
	}
	// Same microsecond (fixed clock) must still bump by exactly one — the
	// GREATEST(new, touch+1) guarantee, not a wall-clock coincidence.
	if r2.Touch != r1.Touch+1 {
		t.Fatalf("touch = %d, want %d (same microsecond bumps by 1)", r2.Touch, r1.Touch+1)
	}
}

// --- position/duration clamp ---

func TestUpsertPositionExceedsDurationClampedToDuration(t *testing.T) {
	store, svc := newService()
	got, err := svc.Upsert(ctx(), playWrite(7, 1, 1, 120, 60))
	if err != nil {
		t.Fatalf("Upsert() err = %v, want nil", err)
	}
	if got.Position != 60 || got.Duration != 60 {
		t.Fatalf("position=%d duration=%d, want position clamped to duration=60", got.Position, got.Duration)
	}
	// The clamp is on the stored value, not just the returned shape.
	stored, ok := store.Get(7, got.Key)
	if !ok {
		t.Fatal("stored row missing")
	}
	if stored.Position != 60 {
		t.Fatalf("stored position = %d, want 60", stored.Position)
	}
}

func TestUpsertPositionWithinDurationKept(t *testing.T) {
	_, svc := newService()
	got, err := svc.Upsert(ctx(), playWrite(7, 1, 1, 30, 60))
	if err != nil {
		t.Fatalf("Upsert() err = %v, want nil", err)
	}
	if got.Position != 30 || got.Duration != 60 {
		t.Fatalf("position=%d duration=%d, want 30/60 kept", got.Position, got.Duration)
	}
}

func TestUpsertZeroDurationNoClamp(t *testing.T) {
	// duration == 0 means "no total known": v11 only clamps when duration > 0,
	// so a position with no duration is stored verbatim.
	_, svc := newService()
	got, err := svc.Upsert(ctx(), playWrite(7, 1, 1, 120, 0))
	if err != nil {
		t.Fatalf("Upsert() err = %v, want nil", err)
	}
	if got.Position != 120 || got.Duration != 0 {
		t.Fatalf("position=%d duration=%d, want 120/0 (no clamp without duration)", got.Position, got.Duration)
	}
}

func TestUpsertCollectStoresZeroProgress(t *testing.T) {
	// collect/want never carry progress: a client sending stray position/
	// duration must not leak it into the row.
	store, svc := newService()
	in := Write{
		UserID: 7, MID: records.MIDVod, Type: records.TypeCollect, RID: 42,
		Position: 100, Duration: 200, PositionSet: true, DurationSet: true,
	}
	got, err := svc.Upsert(ctx(), in)
	if err != nil {
		t.Fatalf("Upsert() err = %v, want nil", err)
	}
	if got.Position != 0 || got.Duration != 0 {
		t.Fatalf("collect position=%d duration=%d, want 0/0", got.Position, got.Duration)
	}
	stored, _ := store.Get(7, got.Key)
	if stored.Position != 0 || stored.Duration != 0 {
		t.Fatalf("stored collect progress = %d/%d, want 0/0", stored.Position, stored.Duration)
	}
}

// --- progressOmitted (v11 issue #110): a vod play write without position and
// duration must not clear an existing resume position ---

func TestUpsertProgressOmittedPreservesExisting(t *testing.T) {
	store, svc := newService()

	if _, err := svc.Upsert(ctx(), playWrite(7, 1, 1, 30, 60)); err != nil {
		t.Fatalf("first Upsert() err = %v, want nil", err)
	}

	// Second write carries neither position nor duration (the video page-load
	// write), so the stored progress must survive.
	omit := Write{
		UserID: 7, MID: records.MIDVod, Type: records.TypePlay, RID: 1,
		SID: 1, NID: 1, PositionSet: false, DurationSet: false,
	}
	got, err := svc.Upsert(ctx(), omit)
	if err != nil {
		t.Fatalf("second Upsert() err = %v, want nil", err)
	}
	if got.Position != 30 || got.Duration != 60 {
		t.Fatalf("position=%d duration=%d after omitted progress, want 30/60 preserved", got.Position, got.Duration)
	}
	stored, ok := store.Get(7, got.Key)
	if !ok || stored.Position != 30 || stored.Duration != 60 {
		t.Fatalf("stored progress after omit = %+v, want 30/60", stored)
	}
}

// --- non-writable type and empty user id ---

func TestUpsertNonWritableTypeRejected(t *testing.T) {
	_, svc := newService()
	for _, typ := range []uint8{records.TypeBrowse, records.TypeDownload} {
		_, err := svc.Upsert(ctx(), Write{UserID: 7, MID: records.MIDVod, Type: typ, RID: 1})
		if !errors.Is(err, ErrNotWritable) {
			t.Fatalf("Upsert(type=%d) err = %v, want ErrNotWritable", typ, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code(type=%d) = %q, want %q", typ, Code(err), CodeValidationFailed)
		}
	}
}

func TestUpsertEmptyUserIDRejected(t *testing.T) {
	store, svc := newService()
	_, err := svc.Upsert(ctx(), Write{UserID: 0, MID: records.MIDVod, Type: records.TypeCollect, RID: 1})
	if !errors.Is(err, ErrEmptyUserID) {
		t.Fatalf("Upsert(user_id=0) err = %v, want ErrEmptyUserID", err)
	}
	if n := store.Count(0); n != 0 {
		t.Fatalf("rows for user_id=0 = %d, want 0 (no orphan write)", n)
	}
}

// --- reusing records.NormalizeKey for validation and key folding ---

func TestUpsertReusesNormalizeKeyValidation(t *testing.T) {
	_, svc := newService()
	if _, err := svc.Upsert(ctx(), Write{UserID: 7, MID: records.MIDVod, Type: records.TypeCollect, RID: 0}); !errors.Is(err, records.ErrRID) {
		t.Fatalf("Upsert(rid=0) err = %v, want records.ErrRID", err)
	}
	if _, err := svc.Upsert(ctx(), Write{UserID: 7, MID: 0, Type: records.TypePlay, RID: 1}); !errors.Is(err, records.ErrMID) {
		t.Fatalf("Upsert(mid=0 play) err = %v, want records.ErrMID", err)
	}
}

func TestUpsertArtPlayMissingPageNotFound(t *testing.T) {
	// With a wired (not-found) existence hook, an art play write for a missing
	// page maps to the v11 not_found code via records.NormalizeKey.
	store := NewMemoryStore()
	svc := New(store, records.New(neverFoundPage(), nil))
	svc.WithClock(func() time.Time { return fixedNow })

	_, err := svc.Upsert(ctx(), Write{UserID: 7, MID: records.MIDArt, Type: records.TypePlay, RID: 10, NID: 3})
	if !errors.Is(err, records.ErrPageNotFound) {
		t.Fatalf("Upsert(missing art page) err = %v, want records.ErrPageNotFound", err)
	}
	if Code(err) != records.CodeNotFound {
		t.Fatalf("Code() = %q, want %q", Code(err), records.CodeNotFound)
	}
}

func TestUpsertCollectStraySidNidFoldsToOneRow(t *testing.T) {
	// Two collect writes differing only in stray sid/nid normalize to the same
	// object key, so the uk_user_obj upsert folds them into one row.
	store, svc := newService()
	a := Write{UserID: 7, MID: records.MIDVod, Type: records.TypeCollect, RID: 42, SID: 0, NID: 0}
	b := Write{UserID: 7, MID: records.MIDVod, Type: records.TypeCollect, RID: 42, SID: 9, NID: 9}
	if _, err := svc.Upsert(ctx(), a); err != nil {
		t.Fatalf("Upsert(a) err = %v", err)
	}
	if _, err := svc.Upsert(ctx(), b); err != nil {
		t.Fatalf("Upsert(b) err = %v", err)
	}
	if n := store.Count(7); n != 1 {
		t.Fatalf("rows after two same-object collects = %d, want 1", n)
	}
}

func TestUpsertDistinctPlaySidKeepsTwoRows(t *testing.T) {
	// For vod play, sid is part of the object key: two lines of the same rid
	// stay two distinct rows under uk_user_obj.
	store, svc := newService()
	if _, err := svc.Upsert(ctx(), playWrite(7, 1, 3, 10, 100)); err != nil {
		t.Fatalf("Upsert(sid=1) err = %v", err)
	}
	if _, err := svc.Upsert(ctx(), playWrite(7, 2, 3, 10, 100)); err != nil {
		t.Fatalf("Upsert(sid=2) err = %v", err)
	}
	if n := store.Count(7); n != 2 {
		t.Fatalf("rows after two distinct-sid plays = %d, want 2", n)
	}
}

// --- store failure propagation (fault injection) ---

func TestUpsertStoreErrorPropagates(t *testing.T) {
	sentinel := errors.New("db down")
	store, svc := newService()
	store.FailUpsert(sentinel)

	_, err := svc.Upsert(ctx(), playWrite(7, 1, 1, 10, 100))
	if !errors.Is(err, sentinel) {
		t.Fatalf("Upsert() err = %v, want sentinel", err)
	}
	if Code(err) != "" {
		t.Fatalf("Code(store error) = %q, want \"\" (not a recordwrite sentinel)", Code(err))
	}
}

// --- Code mapping ---

func TestCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrNotWritable, CodeValidationFailed},
		{ErrEmptyUserID, CodeValidationFailed},
		{records.ErrRID, records.CodeValidationFailed},
		{records.ErrMID, records.CodeValidationFailed},
		{records.ErrPageNotFound, records.CodeNotFound},
		{records.ErrChapterNotFound, records.CodeNotFound},
		{errors.New("other"), ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
