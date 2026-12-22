package manga

import (
	"context"
	"testing"
	"time"
)

func mangaFixedNow() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }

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

func mangaService(t *testing.T) (*MangaService, *MangaMemoryStore, *nameTable, *nameTable) {
	store := NewMangaMemoryStore()
	tags := newNameTable()
	classes := newNameTable()
	svc := NewMangaServiceWith(store, func(_ context.Context, id int32) (int8, int32, bool, error) {
		return MID, 0, true, nil
	},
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
			return tags.names(store.tags[rid]), nil
		}),
		WithClassNames(func(_ context.Context, mid int8, rid int32) ([]string, error) {
			return classes.names(store.classes[rid]), nil
		}),
	)
	return svc, store, tags, classes
}

func TestCreateWithTagsClassesI18nAndInvalidation(t *testing.T) {
	svc, _, _, _ := mangaService(t)
	rec := &recordingInvalidator{}
	svc.invalidator = rec

	d, err := svc.Create(context.Background(), MangaInput{
		TypeID:  i32(1),
		Name:    str("漫画名"),
		Tags:    []string{"a", "b"},
		Classes: []string{"c"},
		I18n:    map[string]*I18nInput{"en": {Name: "Manga", Content: "body"}},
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
	if d.I18n["en"].Name != "Manga" {
		t.Fatalf("i18n = %+v", d.I18n)
	}
	if rec.bumps == 0 || rec.syncs == 0 {
		t.Fatalf("invalidation not fired: bumps=%d syncs=%d", rec.bumps, rec.syncs)
	}
}

func TestUpdateAbsentTagsClassesClear(t *testing.T) {
	svc, _, _, _ := mangaService(t)
	a, _ := svc.Create(context.Background(), MangaInput{
		TypeID: i32(1), Name: str("x"), Tags: []string{"a"}, Classes: []string{"c"},
	})
	d, err := svc.Update(context.Background(), a.ID, MangaInput{Name: str("y")})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(d.Tags) != 0 || len(d.Classes) != 0 {
		t.Fatalf("tags/classes after absent update = %v / %v, want empty", d.Tags, d.Classes)
	}
}

func TestEnPinyinAndPurify(t *testing.T) {
	store := NewMangaMemoryStore()
	var purified []string
	svc := NewMangaServiceWith(store, func(_ context.Context, id int32) (int8, int32, bool, error) {
		return MID, 0, true, nil
	},
		WithPinyin(func(name string, maxLen int) string { return "man-hua" }),
		WithPurify(func(in string) string { purified = append(purified, in); return "<p>clean</p>" }),
	)
	d, err := svc.Create(context.Background(), MangaInput{
		TypeID: i32(1), Name: str("漫画"), Content: str("<script>x</script>"),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if d.En != "man-hua" {
		t.Fatalf("en = %q, want man-hua", d.En)
	}
	if d.Content != "<p>clean</p>" {
		t.Fatalf("content = %q, want sanitized", d.Content)
	}
	if len(purified) != 1 {
		t.Fatalf("purify calls = %d, want 1", len(purified))
	}
}

func TestPicSchemeAndFormatCharGuard(t *testing.T) {
	svc, _, _, _ := mangaService(t)
	if _, err := svc.Create(context.Background(), MangaInput{
		TypeID: i32(1), Name: str("x"), Pic: str("javascript:alert(1)"),
	}); err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("Create(pic=javascript:) err = %v, want validation_failed", err)
	}
	if _, err := svc.Create(context.Background(), MangaInput{
		TypeID: i32(1), Name: str("x\x00y"),
	}); err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("Create(name with NUL) err = %v, want validation_failed", err)
	}
}

func TestCreateChapters(t *testing.T) {
	svc, _, _, _ := mangaService(t)
	d, err := svc.Create(context.Background(), MangaInput{
		TypeID: i32(1), Name: str("漫画"),
		Chapters: []Source{
			{SID: i(1), Name: "src", Chapters: []Chapter{{NID: i(1), Name: "第1话", URL: "http://x", Pages: []string{"p1", "p2"}}}},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(d.Chapters) != 1 || d.Chapters[0].NID != 1 || len(d.Chapters[0].Pages) != 2 {
		t.Fatalf("chapters = %+v", d.Chapters)
	}
}
