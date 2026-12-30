package website

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func webFixedNow() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }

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

type recordingInvalidator struct{ bumps, syncs int }

func (r *recordingInvalidator) BumpDomain(context.Context, string) error { r.bumps++; return nil }
func (r *recordingInvalidator) InvalidateContent(context.Context, string, int32, *int32) error {
	return nil
}
func (r *recordingInvalidator) SyncMeili(context.Context, int, []int32) { r.syncs++ }

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func webService(t *testing.T) (*Manager, *MemRepo, *nameTable, *nameTable) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 1, Mid: MID, Pid: 0})
	tags := newNameTable()
	classes := newNameTable()
	mgr := NewManagerWith(repo, webFixedNow,
		WithTagResolver(func(_ context.Context, names []string) ([]int32, error) {
			ids := make([]int32, 0, len(names))
			for _, n := range names {
				ids = append(ids, tags.resolve(n))
			}
			return ids, nil
		}),
		WithClassResolver(func(_ context.Context, mid int8, names []string) ([]int32, error) {
			ids := make([]int32, 0, len(names))
			for _, n := range names {
				ids = append(ids, classes.resolve(n))
			}
			return ids, nil
		}),
		WithTagNames(func(_ context.Context, mid int8, rid int32) ([]string, error) {
			return tags.names(repo.TagIDs(rid)), nil
		}),
		WithClassNames(func(_ context.Context, mid int8, rid int32) ([]string, error) {
			return classes.names(repo.ClassIDs(rid)), nil
		}),
	)
	return mgr, repo, tags, classes
}

func TestCreateWithTagsClassesI18nAndInvalidation(t *testing.T) {
	mgr, _, _, _ := webService(t)
	rec := &recordingInvalidator{}
	mgr.invalidator = rec

	d, err := mgr.Create(context.Background(), Input{
		"type_id": mustJSON(t, 1),
		"name":    mustJSON(t, "站点"),
		"tags":    mustJSON(t, []string{"a", "b"}),
		"classes": mustJSON(t, []string{"c"}),
		"i18n":    mustJSON(t, map[string]any{"en": map[string]any{"name": "Site", "content": "body"}}),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(d.Tags) != 2 || d.Tags[0] != "a" {
		t.Fatalf("tags = %v", d.Tags)
	}
	if len(d.Classes) != 1 || d.Classes[0] != "c" {
		t.Fatalf("classes = %v", d.Classes)
	}
	if d.I18n["en"].Name != "Site" {
		t.Fatalf("i18n = %+v", d.I18n)
	}
	if rec.bumps == 0 || rec.syncs == 0 {
		t.Fatalf("invalidation not fired: bumps=%d syncs=%d", rec.bumps, rec.syncs)
	}
}

func TestUpdateAbsentTagsClassesClear(t *testing.T) {
	mgr, _, _, _ := webService(t)
	a, err := mgr.Create(context.Background(), Input{
		"type_id": mustJSON(t, 1),
		"name":    mustJSON(t, "x"),
		"tags":    mustJSON(t, []string{"a"}),
		"classes": mustJSON(t, []string{"c"}),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	d, err := mgr.Update(context.Background(), a.ID, Input{"name": mustJSON(t, "y")})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(d.Tags) != 0 || len(d.Classes) != 0 {
		t.Fatalf("tags/classes after absent update = %v / %v, want empty", d.Tags, d.Classes)
	}
}

func TestEnPinyinAndPurify(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 1, Mid: MID, Pid: 0})
	var purified []string
	mgr := NewManagerWith(repo, webFixedNow,
		WithPinyin(func(name string, maxLen int) string { return "zhan-dian" }),
		WithPurify(func(in string) string { purified = append(purified, in); return "<p>clean</p>" }),
	)
	d, err := mgr.Create(context.Background(), Input{
		"type_id": mustJSON(t, 1),
		"name":    mustJSON(t, "站点"),
		"content": mustJSON(t, "<script>x</script>"),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if d.En != "zhan-dian" {
		t.Fatalf("en = %q, want zhan-dian", d.En)
	}
	if d.Content != "<p>clean</p>" {
		t.Fatalf("content = %q, want sanitized", d.Content)
	}
	if len(purified) != 1 {
		t.Fatalf("purify calls = %d, want 1", len(purified))
	}
}
