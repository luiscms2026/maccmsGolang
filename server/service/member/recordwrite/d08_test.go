package recordwrite

import (
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
)

// TestD08 is the D08 domain acceptance entry for the record write slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the 08-member.md §G.5 「记录 upsert 唯一键」 assertions — same
// object key written twice yields exactly one row with a monotonically
// increasing touch, and position > duration is stored as duration — together
// with the two mechanisms that make them hold: records.NormalizeKey reuse and
// the injected Store contract (including its failure path). Each subtest runs
// a real assertion so an empty or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("G05/same_object_key_twice_single_row_touch_monotonic", testD08SameKeySingleRowTouchMonotonic)
	t.Run("G05/position_exceeds_duration_clamped_to_duration", testD08PositionClampedToDuration)
	t.Run("G05/reuses_records_normalize_key_folds_and_404", testD08ReusesNormalizeKey)
	t.Run("G05/store_contract_failure_propagates", testD08StoreFailurePropagates)
}

// testD08SameKeySingleRowTouchMonotonic is the core uk_user_obj assertion: two
// consecutive writes of the same (user_id, mid, type, rid, sid, nid) fold into
// a single row, and touch strictly increases even when both writes land in the
// same wall-clock microsecond (the GREATEST(new, touch+1) guarantee).
func testD08SameKeySingleRowTouchMonotonic(t *testing.T) {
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
	if r2.Touch != r1.Touch+1 {
		t.Fatalf("touch = %d, want %d (same microsecond bumps by exactly 1)", r2.Touch, r1.Touch+1)
	}
}

// testD08PositionClampedToDuration is the §G.5 progress assertion: a vod play
// write with position > duration (duration > 0) is stored with position folded
// to duration — checked on the stored row, not just the returned shape.
func testD08PositionClampedToDuration(t *testing.T) {
	store, svc := newService()
	got, err := svc.Upsert(ctx(), playWrite(7, 1, 1, 120, 60))
	if err != nil {
		t.Fatalf("Upsert() err = %v, want nil", err)
	}
	if got.Position != 60 || got.Duration != 60 {
		t.Fatalf("position=%d duration=%d, want position clamped to duration=60", got.Position, got.Duration)
	}
	stored, ok := store.Get(7, got.Key)
	if !ok {
		t.Fatal("stored row missing")
	}
	if stored.Position != 60 {
		t.Fatalf("stored position = %d, want 60", stored.Position)
	}
}

// testD08ReusesNormalizeKey proves the write path composes with the read-only
// records slice: a stray sid/nid on a collect write folds to the same object
// key (one row under uk_user_obj), and a wired art/manga existence hook maps a
// missing page to the v11 not_found code — exactly the records.NormalizeKey
// contract this slice is required to reuse rather than re-implement.
func testD08ReusesNormalizeKey(t *testing.T) {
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
		t.Fatalf("rows after two same-object collects = %d, want 1 (NormalizeKey folding)", n)
	}

	notFound := New(NewMemoryStore(), records.New(neverFoundPage(), nil))
	notFound.WithClock(func() time.Time { return fixedNow })
	_, err := notFound.Upsert(ctx(), Write{UserID: 7, MID: records.MIDArt, Type: records.TypePlay, RID: 10, NID: 3})
	if !errors.Is(err, records.ErrPageNotFound) {
		t.Fatalf("Upsert(missing art page) err = %v, want records.ErrPageNotFound", err)
	}
	if Code(err) != records.CodeNotFound {
		t.Fatalf("Code() = %q, want %q", Code(err), records.CodeNotFound)
	}
}

// testD08StoreFailurePropagates is the dependency-failure counter-example
// (AGENTS.md requires at least one per card): a store that fails its atomic
// upsert must surface the error verbatim and must not be misreported as a
// recordwrite validation/not-found code.
func testD08StoreFailurePropagates(t *testing.T) {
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
