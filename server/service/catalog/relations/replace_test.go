package relations

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// okExists returns an Exists hook that reports the given (mid,id) pairs as
// existing; everything else is missing.
func okExists(pairs map[Mid][]uint32) Exists {
	return func(_ context.Context, mid Mid, id uint32) (bool, error) {
		for _, v := range pairs[mid] {
			if v == id {
				return true, nil
			}
		}
		return false, nil
	}
}

// newService builds a Service over a fresh MemoryStore with all three target
// mids allowed and the given Exists hook (nil skips existence checks).
func newService(exists Exists) (*Service, *MemoryStore) {
	st := NewMemoryStore()
	return New(st, []Mid{MidVod, MidArt, MidManga}, exists), st
}

func TestReplaceWritesNormalizedOrder(t *testing.T) {
	svc, st := newService(nil)
	items := []Input{
		idInput(MidVod, 5),
		nameInput(MidArt, "b"),
		idInput(MidVod, 5), // duplicate: dropped
		idInput(MidVod, 7),
	}
	if err := svc.Replace(context.Background(), MidVod, 1, items); err != nil {
		t.Fatalf("Replace() err = %v, want nil", err)
	}
	got, err := st.Read(context.Background(), MidVod, 1)
	if err != nil {
		t.Fatalf("Read() err = %v, want nil", err)
	}
	want := []Item{
		{DstMid: MidVod, DstID: 5},
		{DstMid: MidArt, DstName: "b"},
		{DstMid: MidVod, DstID: 7},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Read() = %v, want %v", got, want)
	}
}

func TestReplaceIdempotentResubmitDoesNotAccumulate(t *testing.T) {
	svc, st := newService(nil)
	items := []Input{idInput(MidVod, 5), idInput(MidArt, 9)}
	if err := svc.Replace(context.Background(), MidVod, 1, items); err != nil {
		t.Fatalf("first Replace() err = %v, want nil", err)
	}
	if err := svc.Replace(context.Background(), MidVod, 1, items); err != nil {
		t.Fatalf("second Replace() err = %v, want nil", err)
	}
	got, err := st.Read(context.Background(), MidVod, 1)
	if err != nil {
		t.Fatalf("Read() err = %v, want nil", err)
	}
	want := []Item{
		{DstMid: MidVod, DstID: 5},
		{DstMid: MidArt, DstID: 9},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Read() = %v, want %v (resubmit must not accumulate)", got, want)
	}
}

func TestReplaceCleansOldRelations(t *testing.T) {
	svc, st := newService(nil)
	// Seed three relations, then replace with a single different one.
	if err := svc.Replace(context.Background(), MidArt, 2, []Input{
		idInput(MidVod, 1), idInput(MidVod, 2), nameInput(MidManga, "old"),
	}); err != nil {
		t.Fatalf("seed Replace() err = %v, want nil", err)
	}
	if err := svc.Replace(context.Background(), MidArt, 2, []Input{idInput(MidVod, 99)}); err != nil {
		t.Fatalf("Replace() err = %v, want nil", err)
	}
	got, err := st.Read(context.Background(), MidArt, 2)
	if err != nil {
		t.Fatalf("Read() err = %v, want nil", err)
	}
	want := []Item{{DstMid: MidVod, DstID: 99}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Read() = %v, want %v (old relations must be cleaned)", got, want)
	}
}

func TestReplaceEmptyClearsSource(t *testing.T) {
	svc, st := newService(nil)
	if err := svc.Replace(context.Background(), MidVod, 1, []Input{idInput(MidVod, 5)}); err != nil {
		t.Fatalf("seed Replace() err = %v, want nil", err)
	}
	if err := svc.Replace(context.Background(), MidVod, 1, nil); err != nil {
		t.Fatalf("Replace(nil) err = %v, want nil", err)
	}
	got, err := st.Read(context.Background(), MidVod, 1)
	if err != nil {
		t.Fatalf("Read() err = %v, want nil", err)
	}
	if len(got) != 0 {
		t.Fatalf("Read() = %v, want empty (empty replace clears relations)", got)
	}
}

func TestReplaceInvalidTargetWritesNothing(t *testing.T) {
	// Missing dst_id (existence hook rejects) must leave the store untouched.
	svc, st := newService(okExists(map[Mid][]uint32{MidVod: {5}}))
	if err := svc.Replace(context.Background(), MidVod, 1, []Input{idInput(MidVod, 5)}); err != nil {
		t.Fatalf("seed Replace() err = %v, want nil", err)
	}
	before, err := st.Read(context.Background(), MidVod, 1)
	if err != nil {
		t.Fatalf("Read() err = %v, want nil", err)
	}

	err = svc.Replace(context.Background(), MidVod, 1, []Input{idInput(MidVod, 999)})
	if !errors.Is(err, ErrDstIDMissing) {
		t.Fatalf("Replace() err = %v, want ErrDstIDMissing", err)
	}
	after, rerr := st.Read(context.Background(), MidVod, 1)
	if rerr != nil {
		t.Fatalf("Read() err = %v, want nil", rerr)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("store changed on invalid target: before=%v after=%v", before, after)
	}
}

func TestReplaceValidationErrorsNoWrite(t *testing.T) {
	svc, st := newService(nil)

	cases := []struct {
		name  string
		items []Input
		want  error
	}{
		{"non-positive dst_id", []Input{idInput(MidVod, 0)}, ErrDstID},
		{"name with comma", []Input{nameInput(MidVod, "a,b")}, ErrDstName},
		{"overlong name", []Input{nameInput(MidVod, strings.Repeat("界", 256))}, ErrDstName},
		{"empty name after trim", []Input{nameInput(MidVod, "   ")}, ErrDstName},
		{"not allowed dst_mid", []Input{idInput(Mid(9), 5)}, ErrDstMid},
		{"both forms set", []Input{{DstMid: MidVod, DstID: u32p(5), DstName: sp("x")}}, ErrForm},
		{"too many items", tooManyInputs(), ErrTooMany},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := svc.Replace(context.Background(), MidVod, 1, tc.items); !errors.Is(err, tc.want) {
				t.Fatalf("Replace() err = %v, want %v", err, tc.want)
			}
			got, rerr := st.Read(context.Background(), MidVod, 1)
			if rerr != nil {
				t.Fatalf("Read() err = %v, want nil", rerr)
			}
			if len(got) != 0 {
				t.Fatalf("Read() = %v, want empty (no write on validation error)", got)
			}
		})
	}
}

func TestReplaceExistenceHookErrorPropagatesNoWrite(t *testing.T) {
	svc, st := newService(nil)
	if err := svc.Replace(context.Background(), MidVod, 1, []Input{idInput(MidVod, 5)}); err != nil {
		t.Fatalf("seed Replace() err = %v, want nil", err)
	}
	sentinel := errors.New("db down")
	svc.exists = func(_ context.Context, _ Mid, _ uint32) (bool, error) {
		return false, sentinel
	}
	err := svc.Replace(context.Background(), MidVod, 1, []Input{idInput(MidVod, 6)})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Replace() err = %v, want sentinel", err)
	}
	got, rerr := st.Read(context.Background(), MidVod, 1)
	if rerr != nil {
		t.Fatalf("Read() err = %v, want nil", rerr)
	}
	want := []Item{{DstMid: MidVod, DstID: 5}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Read() = %v, want %v (no write on hook error)", got, want)
	}
}

func TestReplaceSourceIsolation(t *testing.T) {
	svc, st := newService(nil)
	if err := svc.Replace(context.Background(), MidVod, 1, []Input{idInput(MidVod, 5)}); err != nil {
		t.Fatalf("Replace(vod/1) err = %v, want nil", err)
	}
	if err := svc.Replace(context.Background(), MidVod, 2, []Input{idInput(MidArt, 9)}); err != nil {
		t.Fatalf("Replace(vod/2) err = %v, want nil", err)
	}
	got1, err := st.Read(context.Background(), MidVod, 1)
	if err != nil {
		t.Fatalf("Read(vod/1) err = %v, want nil", err)
	}
	got2, err := st.Read(context.Background(), MidVod, 2)
	if err != nil {
		t.Fatalf("Read(vod/2) err = %v, want nil", err)
	}
	if !reflect.DeepEqual(got1, []Item{{DstMid: MidVod, DstID: 5}}) {
		t.Fatalf("Read(vod/1) = %v, want only its own rows", got1)
	}
	if !reflect.DeepEqual(got2, []Item{{DstMid: MidArt, DstID: 9}}) {
		t.Fatalf("Read(vod/2) = %v, want only its own rows", got2)
	}
}

func u32p(v uint32) *uint32 { return &v }
func sp(v string) *string   { return &v }

func tooManyInputs() []Input {
	raw := make([]Input, MaxRelations+1)
	for i := range raw {
		raw[i] = idInput(MidVod, uint32(i+1))
	}
	return raw
}
