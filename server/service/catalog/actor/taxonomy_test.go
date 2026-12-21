package actor

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeTaxonomy records the write call for the clear/error-propagation tests.
type fakeTaxonomy struct {
	calls [][3]any // (actorID, tags, classes, i18n) is easier as separate slices
	ids   []int32
	tags  [][]string
	class [][]string
	i18n  [][]I18nRow
	err   error
}

func (f *fakeTaxonomy) WriteActorTaxonomy(_ context.Context, actorID int32, tags, classes []string, i18n []I18nRow) error {
	f.ids = append(f.ids, actorID)
	f.tags = append(f.tags, tags)
	f.class = append(f.class, classes)
	f.i18n = append(f.i18n, i18n)
	return f.err
}

func TestWriteTaxonomyAlwaysCalledClearsEmptyLists(t *testing.T) {
	ft := &fakeTaxonomy{}
	m := NewManager(crudStore(), WithNow(fixedNow), WithTypes(crudTypes()), WithTaxonomy(ft))

	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("x")}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// v11 always calls attachIds (replace semantics): even with no tags/classes
	// in the input, the writer must run so empty lists clear existing rows.
	if len(ft.ids) != 1 {
		t.Fatalf("writer calls = %d, want 1 (always called)", len(ft.ids))
	}
}

func TestWriteTaxonomyErrorPropagates(t *testing.T) {
	ft := &fakeTaxonomy{err: errors.New("boom")}
	m := NewManager(crudStore(), WithNow(fixedNow), WithTypes(crudTypes()), WithTaxonomy(ft))

	_, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("x"), Tags: []string{"a"}})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("Create err = %v, want the taxonomy error propagated (never silent loss)", err)
	}
}

func TestNormalizeI18nValidation(t *testing.T) {
	m := NewManager(crudStore())

	// default language is never stored in actor_i18n.
	if _, err := m.normalizeI18n(map[string]any{"zh-Hans": map[string]any{"name": "x"}}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("default-lang err = %v, want ErrValidationFailed", err)
	}
	// unsupported language.
	if _, err := m.normalizeI18n(map[string]any{"xx": map[string]any{"name": "x"}}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("unsupported-lang err = %v, want ErrValidationFailed", err)
	}
	// unknown field.
	if _, err := m.normalizeI18n(map[string]any{"en": map[string]any{"bogus": "x"}}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("unknown-field err = %v, want ErrValidationFailed", err)
	}
	// non-string value.
	if _, err := m.normalizeI18n(map[string]any{"en": map[string]any{"name": 42}}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("non-string err = %v, want ErrValidationFailed", err)
	}
	// length overrun (name is VARCHAR(255)).
	long := strings.Repeat("x", 256)
	if _, err := m.normalizeI18n(map[string]any{"en": map[string]any{"name": long}}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("length err = %v, want ErrValidationFailed", err)
	}

	// valid row + explicit delete channel (issue #790).
	rows, err := m.normalizeI18n(map[string]any{
		"en": map[string]any{"name": " Actor ", "blurb": "b"},
		"ja": nil,
	})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	var sawDelete bool
	for _, r := range rows {
		if r.Lang == "en" {
			if r.Name != "Actor" { // trimmed
				t.Fatalf("en name = %q, want trimmed \"Actor\"", r.Name)
			}
		}
		if r.Lang == "ja" && r.Delete {
			sawDelete = true
		}
	}
	if !sawDelete {
		t.Fatalf("rows = %+v, want a Delete-marked ja row", rows)
	}
}
