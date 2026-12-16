package options

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func newSvc() (*Service, *MemoryStore) {
	store := NewMemoryStore()
	return New(store), store
}

func TestIsKnownKey(t *testing.T) {
	for _, key := range []string{"vod_area", "vod_lang", "vod_year", "vod_class", "vod_state", "vod_version", "art_class", "actor_area", "vod_weekday"} {
		if !IsKnownKey(key) {
			t.Fatalf("IsKnownKey(%q) = false, want true", key)
		}
	}
	for _, key := range []string{"", "nope", "vod_yearx", "VOD_YEAR"} {
		if IsKnownKey(key) {
			t.Fatalf("IsKnownKey(%q) = true, want false", key)
		}
	}
}

func TestGetUnknownKey(t *testing.T) {
	svc, _ := newSvc()
	_, err := svc.Get(context.Background(), "nope")
	if !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("expected ErrUnknownKey, got %v", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("expected code %q, got %q", CodeNotFound, Code(err))
	}
}

func TestGetFallsBackToDefaults(t *testing.T) {
	svc, _ := newSvc()
	got, err := svc.Get(context.Background(), "vod_year")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	want := defaults["vod_year"]
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected defaults %v, got %v", want, got)
	}
	// The returned slice must be a copy, not the backing defaults slice.
	got[0] = "mutated"
	if defaults["vod_year"][0] == "mutated" {
		t.Fatalf("Get returned the backing defaults slice; it must be a copy")
	}
}

func TestUpdateAndGetRoundTrip(t *testing.T) {
	svc, _ := newSvc()

	in := []string{" 2025 ", "2024", " 2023"}
	got, err := svc.Update(context.Background(), "vod_year", in)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	want := []string{"2025", "2024", "2023"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Update returned %v, want trimmed %v", got, want)
	}

	stored, err := svc.Get(context.Background(), "vod_year")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !reflect.DeepEqual(stored, want) {
		t.Fatalf("stored %v, want %v", stored, want)
	}
}

func TestUpdateUnknownKey(t *testing.T) {
	svc, store := newSvc()

	_, err := svc.Update(context.Background(), "nope", []string{"x"})
	if !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("expected ErrUnknownKey, got %v", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("expected code %q, got %q", CodeNotFound, Code(err))
	}
	// Unknown key must not touch the store.
	if v, _ := store.Load(context.Background(), "nope"); v != nil {
		t.Fatalf("store must not contain an entry for the unknown key, got %v", v)
	}
}

func TestUpdateRejectsDuplicateElements(t *testing.T) {
	svc, store := newSvc()

	if _, err := svc.Update(context.Background(), "vod_year", []string{"2024"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	_, err := svc.Update(context.Background(), "vod_year", []string{"2025", " 2025 "})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for duplicate, got %v", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("expected code %q, got %q", CodeValidationFailed, Code(err))
	}
	// The failed write must leave the previous value unchanged.
	stored, _ := store.Load(context.Background(), "vod_year")
	if !reflect.DeepEqual(stored, []string{"2024"}) {
		t.Fatalf("failed duplicate write must preserve previous value, got %v", stored)
	}
}

func TestUpdateRejectsTooManyItems(t *testing.T) {
	svc, _ := newSvc()

	values := make([]string, MaxItems+1)
	for i := range values {
		values[i] = "v"
	}
	_, err := svc.Update(context.Background(), "vod_area", values)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for %d items, got %v", len(values), err)
	}

	// Exactly MaxItems unique items must be accepted.
	ok := make([]string, MaxItems)
	for i := range ok {
		ok[i] = "v" + strconv.Itoa(i)
	}
	if _, err := svc.Update(context.Background(), "vod_area", ok); err != nil {
		t.Fatalf("expected %d items to be accepted, got %v", len(ok), err)
	}
}

func TestUpdateRejectsTooLongElement(t *testing.T) {
	svc, _ := newSvc()

	// 61 ASCII characters exceeds the 60 rune cap.
	if _, err := svc.Update(context.Background(), "vod_year", []string{strings.Repeat("a", 61)}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for 61-char element, got %v", err)
	}
	// 61 multi-byte runes also exceed the cap (length is rune count, not bytes).
	if _, err := svc.Update(context.Background(), "vod_year", []string{strings.Repeat("汉", 61)}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for 61-rune multibyte element, got %v", err)
	}
	// Exactly 60 runes is allowed.
	if _, err := svc.Update(context.Background(), "vod_year", []string{strings.Repeat("a", 60)}); err != nil {
		t.Fatalf("expected 60-char element to be accepted, got %v", err)
	}
	if _, err := svc.Update(context.Background(), "vod_year", []string{strings.Repeat("汉", 60)}); err != nil {
		t.Fatalf("expected 60-rune multibyte element to be accepted, got %v", err)
	}
}

func TestUpdateRejectsEmptyAfterTrim(t *testing.T) {
	svc, _ := newSvc()

	for _, v := range []string{"", "   ", "\t", "\n"} {
		if _, err := svc.Update(context.Background(), "vod_year", []string{v}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("expected ErrValidationFailed for empty-after-trim %q, got %v", v, err)
		}
	}
}

func TestUpdateRejectsDisallowedFormatChar(t *testing.T) {
	svc, _ := newSvc()

	// U+202E (right-to-left override) is a Cf format char and must be rejected.
	if _, err := svc.Update(context.Background(), "vod_year", []string{"2024\u202E"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for U+202E, got %v", err)
	}

	// The three explicitly allowed format chars must pass.
	for _, r := range []string{"\u200C", "\u200D", "\u00AD"} {
		if _, err := svc.Update(context.Background(), "vod_year", []string{"20" + r + "24"}); err != nil {
			t.Fatalf("expected allowed format char %U to pass, got %v", []rune(r)[0], err)
		}
	}
}

func TestUpdateRejectsNil(t *testing.T) {
	svc, _ := newSvc()
	if _, err := svc.Update(context.Background(), "vod_year", nil); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for nil array, got %v", err)
	}
}

func TestUpdateAcceptsEmptyArray(t *testing.T) {
	svc, _ := newSvc()

	got, err := svc.Update(context.Background(), "vod_year", []string{})
	if err != nil {
		t.Fatalf("Update empty array: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty result, got %v", got)
	}

	stored, _ := svc.Get(context.Background(), "vod_year")
	if len(stored) != 0 {
		t.Fatalf("expected empty stored value, got %v", stored)
	}
}

func TestUpdateIdempotentReplay(t *testing.T) {
	svc, store := newSvc()

	body := []string{"2025", "2024"}
	if _, err := svc.Update(context.Background(), "vod_year", body); err != nil {
		t.Fatalf("first update: %v", err)
	}
	if _, err := svc.Update(context.Background(), "vod_year", body); err != nil {
		t.Fatalf("replay update: %v", err)
	}
	stored, _ := store.Load(context.Background(), "vod_year")
	if !reflect.DeepEqual(stored, []string{"2025", "2024"}) {
		t.Fatalf("replay must yield the same stored value, got %v", stored)
	}
}

func TestUpdateCrossKeyIsolation(t *testing.T) {
	svc, store := newSvc()

	if _, err := svc.Update(context.Background(), "vod_year", []string{"2025"}); err != nil {
		t.Fatalf("vod_year update: %v", err)
	}
	if _, err := svc.Update(context.Background(), "vod_area", []string{"大陆"}); err != nil {
		t.Fatalf("vod_area update: %v", err)
	}

	year, _ := store.Load(context.Background(), "vod_year")
	area, _ := store.Load(context.Background(), "vod_area")
	if !reflect.DeepEqual(year, []string{"2025"}) {
		t.Fatalf("vod_year must be isolated, got %v", year)
	}
	if !reflect.DeepEqual(area, []string{"大陆"}) {
		t.Fatalf("vod_area must be isolated, got %v", area)
	}
}

// errSaveBoom is a synthetic persistence failure used to prove the service
// never mutates the store before a failed Save.
var errSaveBoom = errors.New("save boom")

type failSaveStore struct {
	Store
	saveCalls int
}

func (f *failSaveStore) Save(_ context.Context, _ string, _ []string) error {
	f.saveCalls++
	return errSaveBoom
}

// TestUpdateSaveFailureKeepsOriginal proves that when the store rejects a Save
// the original value is left untouched.
func TestUpdateSaveFailureKeepsOriginal(t *testing.T) {
	base := NewMemoryStore()
	seedSvc := New(base)
	if _, err := seedSvc.Update(context.Background(), "vod_year", []string{"2024"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before, _ := seedSvc.Get(context.Background(), "vod_year")

	failing := &failSaveStore{Store: base}
	failSvc := New(failing)
	if _, err := failSvc.Update(context.Background(), "vod_year", []string{"2025"}); !errors.Is(err, errSaveBoom) {
		t.Fatalf("expected save error, got %v", err)
	}
	if failing.saveCalls == 0 {
		t.Fatalf("expected Save to be attempted")
	}

	after, _ := seedSvc.Get(context.Background(), "vod_year")
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed save must leave original value: before=%v after=%v", before, after)
	}
}

type failLoadStore struct{}

func (f *failLoadStore) Load(_ context.Context, _ string) ([]string, error) {
	return nil, errSaveBoom
}

func (f *failLoadStore) Save(_ context.Context, _ string, _ []string) error {
	return nil
}

// TestGetLoadFailurePropagates proves a failed Load propagates out of Get
// instead of being masked by the defaults fallback.
func TestGetLoadFailurePropagates(t *testing.T) {
	svc := New(&failLoadStore{})
	if _, err := svc.Get(context.Background(), "vod_year"); !errors.Is(err, errSaveBoom) {
		t.Fatalf("expected load error, got %v", err)
	}
}

// TestGetReturnsCopyNotBackingStore proves the returned slice never aliases the
// store's backing slice.
func TestGetReturnsCopyNotBackingStore(t *testing.T) {
	svc, _ := newSvc()
	if _, err := svc.Update(context.Background(), "vod_year", []string{"2025", "2024"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	got, _ := svc.Get(context.Background(), "vod_year")
	got[0] = "mutated"

	again, _ := svc.Get(context.Background(), "vod_year")
	if again[0] != "2025" {
		t.Fatalf("Get must return a copy; store was mutated to %v", again)
	}
}

func TestCodeUnknownError(t *testing.T) {
	if c := Code(errors.New("something else")); c != "" {
		t.Fatalf("expected empty code for unknown error, got %q", c)
	}
}
