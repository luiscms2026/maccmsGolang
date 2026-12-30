package topic

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func topicFixedNow() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }

// nameTable is a synthetic name↔id table for tags.
type nameTable struct {
	byName map[string]int32
	next   int32
}

func newNameTable() *nameTable { return &nameTable{byName: map[string]int32{}, next: 100} }

func (t *nameTable) resolve(name string) int32 {
	if id, ok := t.byName[name]; ok {
		return id
	}
	t.next++
	t.byName[name] = t.next
	return t.next
}

func (t *nameTable) names(ids []int32) []string {
	rev := map[int32]string{}
	for n, id := range t.byName {
		rev[id] = n
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, rev[id])
	}
	return out
}

// recordingInvalidator records invalidation calls.
type recordingInvalidator struct {
	bumps int
	syncs int
}

func (r *recordingInvalidator) BumpDomain(context.Context, string) error { r.bumps++; return nil }
func (r *recordingInvalidator) InvalidateContent(context.Context, string, int32, *int32) error {
	return nil
}
func (r *recordingInvalidator) SyncMeili(context.Context, int, []int32) { r.syncs++ }

func topicService(t *testing.T) (*Manager, *MemoryStore, *nameTable) {
	m := NewMemoryStore()
	tags := newNameTable()
	mgr := NewManagerWith(m, topicFixedNow,
		WithTagResolver(func(_ context.Context, names []string) ([]int32, error) {
			ids := make([]int32, 0, len(names))
			for _, n := range names {
				ids = append(ids, tags.resolve(n))
			}
			return ids, nil
		}),
		WithTagNames(func(_ context.Context, mid int8, rid int32) ([]string, error) {
			return tags.names(m.TagIDs(rid)), nil
		}),
	)
	return mgr, m, tags
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestCreateWithTagsI18nAndInvalidation(t *testing.T) {
	mgr, _, _ := topicService(t)
	rec := &recordingInvalidator{}
	mgr.invalidator = rec

	in := Input{
		"name": mustJSON(t, "专题名"),
		"tags": mustJSON(t, []string{"a", "b"}),
		"i18n": mustJSON(t, map[string]any{"en": map[string]any{"name": "Topic", "content": "body"}}),
	}
	d, err := mgr.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(d.Tags) != 2 || d.Tags[0] != "a" || d.Tags[1] != "b" {
		t.Fatalf("tags = %v, want [a b]", d.Tags)
	}
	if d.I18n["en"].Name != "Topic" {
		t.Fatalf("i18n = %+v", d.I18n)
	}
	if rec.bumps == 0 || rec.syncs == 0 {
		t.Fatalf("invalidation not fired: bumps=%d syncs=%d", rec.bumps, rec.syncs)
	}
}

func TestUpdateAbsentTagsClearsThem(t *testing.T) {
	mgr, _, _ := topicService(t)
	a, err := mgr.Create(context.Background(), Input{
		"name": mustJSON(t, "x"),
		"tags": mustJSON(t, []string{"a", "b"}),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(a.Tags) != 2 {
		t.Fatalf("tags = %v, want 2", a.Tags)
	}
	// Update without tags → cleared.
	d, err := mgr.Update(context.Background(), a.ID, Input{"name": mustJSON(t, "y")})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(d.Tags) != 0 {
		t.Fatalf("tags after absent update = %v, want empty", d.Tags)
	}
}

func TestI18nNullDeletesAndAbsentKeeps(t *testing.T) {
	mgr, _, _ := topicService(t)
	a, _ := mgr.Create(context.Background(), Input{
		"name": mustJSON(t, "x"),
		"i18n": mustJSON(t, map[string]any{"en": map[string]any{"name": "EN"}, "ja": map[string]any{"name": "JA"}}),
	})
	// Update: ja deleted (null), en kept, fr added.
	if _, err := mgr.Update(context.Background(), a.ID, Input{
		"name": mustJSON(t, "x"),
		"i18n": mustJSON(t, map[string]any{"ja": nil, "fr": map[string]any{"name": "FR"}}),
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	d, _ := mgr.Detail(context.Background(), a.ID)
	if _, ok := d.I18n["en"]; !ok {
		t.Fatalf("i18n en missing: %v", d.I18n)
	}
	if _, ok := d.I18n["ja"]; ok {
		t.Fatalf("i18n ja still present: %v", d.I18n)
	}
	if d.I18n["fr"].Name != "FR" {
		t.Fatalf("i18n fr = %+v", d.I18n["fr"])
	}
}

func TestEnPinyinAndLetterDerivation(t *testing.T) {
	m := NewMemoryStore()
	mgr := NewManagerWith(m, topicFixedNow, WithPinyin(func(name string, maxLen int) string { return "zhuan-ti" }))

	d, err := mgr.Create(context.Background(), Input{"name": mustJSON(t, "专题")})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if d.En != "zhuan-ti" {
		t.Fatalf("en = %q, want zhuan-ti", d.En)
	}
	if d.Letter != "Z" {
		t.Fatalf("letter = %q, want Z", d.Letter)
	}
}

func TestPicSchemeGuardAndFormatCharGuard(t *testing.T) {
	mgr, _, _ := topicService(t)
	if _, err := mgr.Create(context.Background(), Input{
		"name": mustJSON(t, "x"),
		"pic":  mustJSON(t, "javascript:alert(1)"),
	}); err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("Create(pic=javascript:) err = %v, want validation_failed", err)
	}
	if _, err := mgr.Create(context.Background(), Input{
		"name": mustJSON(t, "x\x00y"),
	}); err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("Create(name with NUL) err = %v, want validation_failed", err)
	}
}
