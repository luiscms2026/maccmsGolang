package manga

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// ip returns a pointer to n, the "explicit value provided" marker.
func ip(n int) *int { return &n }

func TestAllocate(t *testing.T) {
	t.Run("explicit values pass through", func(t *testing.T) {
		got, err := Allocate([]*int{ip(3), ip(1), ip(2)}, 255)
		if err != nil {
			t.Fatalf("Allocate: %v", err)
		}
		want := []int{3, 1, 2}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Allocate() = %v, want %v", got, want)
		}
	})

	t.Run("all missing resolves to 1..n", func(t *testing.T) {
		got, err := Allocate([]*int{nil, nil, nil}, 255)
		if err != nil {
			t.Fatalf("Allocate: %v", err)
		}
		if !reflect.DeepEqual(got, []int{1, 2, 3}) {
			t.Fatalf("Allocate() = %v, want [1 2 3]", got)
		}
	})

	t.Run("missing fills after max explicit skipping taken", func(t *testing.T) {
		got, err := Allocate([]*int{ip(3), nil, ip(1)}, 255)
		if err != nil {
			t.Fatalf("Allocate: %v", err)
		}
		if !reflect.DeepEqual(got, []int{3, 4, 1}) {
			t.Fatalf("Allocate() = %v, want [3 4 1]", got)
		}
	})

	t.Run("duplicate explicit rejected", func(t *testing.T) {
		_, err := Allocate([]*int{ip(2), ip(2)}, 255)
		if !errors.Is(err, ErrDuplicateSequence) {
			t.Fatalf("Allocate() err = %v, want ErrDuplicateSequence", err)
		}
	})

	t.Run("overflow rejected", func(t *testing.T) {
		_, err := Allocate([]*int{ip(3), nil, nil}, 4)
		if !errors.Is(err, ErrSequenceOverflow) {
			t.Fatalf("Allocate() err = %v, want ErrSequenceOverflow", err)
		}
	})
}

func TestNormalize(t *testing.T) {
	t.Run("two sources all missing allocate sid and nid", func(t *testing.T) {
		rows, err := Normalize([]Source{
			{Name: "a", Chapters: []Chapter{{Name: "1"}, {Name: "2"}}},
			{Name: "b", Chapters: []Chapter{{Name: "1"}}},
		})
		if err != nil {
			t.Fatalf("Normalize: %v", err)
		}
		want := []ChapterRow{
			{SID: 1, NID: 1, Name: "1"},
			{SID: 1, NID: 2, Name: "2"},
			{SID: 2, NID: 1, Name: "1"},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Fatalf("Normalize() = %+v, want %+v", rows, want)
		}
	})

	t.Run("explicit sid and nid preserved", func(t *testing.T) {
		rows, err := Normalize([]Source{
			{SID: ip(9), Name: "a", Chapters: []Chapter{{NID: ip(7), Name: "x"}}},
		})
		if err != nil {
			t.Fatalf("Normalize: %v", err)
		}
		if rows[0].SID != 9 || rows[0].NID != 7 {
			t.Fatalf("Normalize() = %+v, want sid 9 nid 7", rows[0])
		}
	})

	t.Run("same nid across sources coexists", func(t *testing.T) {
		rows, err := Normalize([]Source{
			{Name: "a", Chapters: []Chapter{{NID: ip(1), Name: "a1"}}},
			{Name: "b", Chapters: []Chapter{{NID: ip(1), Name: "b1"}}},
		})
		if err != nil {
			t.Fatalf("Normalize: %v", err)
		}
		if len(rows) != 2 || rows[0].SID == rows[1].SID || rows[0].NID != 1 || rows[1].NID != 1 {
			t.Fatalf("Normalize() = %+v, want two rows with distinct sid and same nid 1", rows)
		}
	})

	t.Run("duplicate sid rejected", func(t *testing.T) {
		_, err := Normalize([]Source{
			{SID: ip(1), Name: "a", Chapters: []Chapter{{Name: "a1"}}},
			{SID: ip(1), Name: "b", Chapters: []Chapter{{Name: "b1"}}},
		})
		if !errors.Is(err, ErrDuplicateSequence) {
			t.Fatalf("Normalize() err = %v, want ErrDuplicateSequence", err)
		}
	})

	t.Run("duplicate nid within source rejected", func(t *testing.T) {
		_, err := Normalize([]Source{
			{Name: "a", Chapters: []Chapter{
				{NID: ip(2), Name: "a1"},
				{NID: ip(2), Name: "a2"},
			}},
		})
		if !errors.Is(err, ErrDuplicateSequence) {
			t.Fatalf("Normalize() err = %v, want ErrDuplicateSequence", err)
		}
	})

	t.Run("sid out of range rejected", func(t *testing.T) {
		for _, v := range []int{0, 256} {
			_, err := Normalize([]Source{{SID: ip(v), Name: "a", Chapters: []Chapter{{Name: "a1"}}}})
			if !errors.Is(err, ErrSequenceOutOfRange) {
				t.Fatalf("Normalize(sid=%d) err = %v, want ErrSequenceOutOfRange", v, err)
			}
		}
	})

	t.Run("nid out of range rejected", func(t *testing.T) {
		for _, v := range []int{0, 65536} {
			_, err := Normalize([]Source{{Name: "a", Chapters: []Chapter{{NID: ip(v), Name: "a1"}}}})
			if !errors.Is(err, ErrSequenceOutOfRange) {
				t.Fatalf("Normalize(nid=%d) err = %v, want ErrSequenceOutOfRange", v, err)
			}
		}
	})
}

func TestSaveChaptersAllowsDistinctSIDSameNID(t *testing.T) {
	svc := New(NewMemoryStore())
	ctx := context.Background()

	rows, err := svc.SaveChapters(ctx, 1, []Source{
		{Name: "a", Chapters: []Chapter{{NID: ip(1), Name: "a1"}}},
		{Name: "b", Chapters: []Chapter{{NID: ip(1), Name: "b1"}}},
	})
	if err != nil {
		t.Fatalf("SaveChapters: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows (two sources same nid), got %d", len(rows))
	}
}

func TestSaveChaptersRejectsDuplicateChapter(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)
	ctx := context.Background()

	if _, err := svc.SaveChapters(ctx, 1, []Source{
		{Name: "a", Chapters: []Chapter{{NID: ip(1), Name: "a1"}}},
	}); err != nil {
		t.Fatalf("first SaveChapters: %v", err)
	}

	// Same manga, line and episode number must be rejected by the unique key.
	_, err := svc.SaveChapters(ctx, 1, []Source{
		{Name: "a", Chapters: []Chapter{{NID: ip(1), Name: "a1-dup"}}},
	})
	if !errors.Is(err, ErrDuplicateChapter) {
		t.Fatalf("duplicate SaveChapters err = %v, want ErrDuplicateChapter", err)
	}

	// A different manga (or sid) with the same nid must coexist.
	if _, err := svc.SaveChapters(ctx, 2, []Source{
		{Name: "a", Chapters: []Chapter{{NID: ip(1), Name: "m2"}}},
	}); err != nil {
		t.Fatalf("different manga must coexist: %v", err)
	}
}

func TestSaveChaptersInsertIsAtomic(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)
	ctx := context.Background()

	if _, err := svc.SaveChapters(ctx, 1, []Source{
		{Name: "a", Chapters: []Chapter{{NID: ip(1), Name: "a1"}}},
	}); err != nil {
		t.Fatalf("seed SaveChapters: %v", err)
	}

	// Batch contains one new row and one duplicate; the whole batch must fail
	// and leave the store unchanged (no partial insert of the new row).
	_, err := svc.SaveChapters(ctx, 1, []Source{
		{Name: "a", Chapters: []Chapter{
			{NID: ip(2), Name: "a2"},
			{NID: ip(1), Name: "a1-dup"},
		}},
	})
	if !errors.Is(err, ErrDuplicateChapter) {
		t.Fatalf("atomic SaveChapters err = %v, want ErrDuplicateChapter", err)
	}

	// a2 (sid 1, nid 2) must not have been partially committed.
	_, err = svc.SaveChapters(ctx, 1, []Source{
		{Name: "a", Chapters: []Chapter{{NID: ip(2), Name: "a2"}}},
	})
	if err != nil {
		t.Fatalf("a2 must be insertable after the atomic failure, got %v", err)
	}
}

// failingStore returns a fixed error, simulating a storage failure (e.g. DB
// unreachable) for the error-propagation test.
type failingStore struct {
	err error
}

func (f failingStore) Insert(context.Context, int32, []ChapterRow) error { return f.err }

func TestStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(failingStore{err: boom})
	ctx := context.Background()

	_, err := svc.SaveChapters(ctx, 1, []Source{
		{Name: "a", Chapters: []Chapter{{Name: "a1"}}},
	})
	if !errors.Is(err, boom) {
		t.Fatalf("SaveChapters error = %v, want %v", err, boom)
	}
}
