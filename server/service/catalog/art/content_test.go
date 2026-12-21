package art

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/relations"
)

// ——— synthetic taxonomy hooks ———

// nameTable is a synthetic name↔id table for tags and classes.
type nameTable struct {
	byID   map[int32]string
	byName map[string]int32
	next   int32
}

func newNameTable(seed ...string) *nameTable {
	t := &nameTable{byID: map[int32]string{}, byName: map[string]int32{}, next: 100}
	for _, s := range seed {
		t.resolve(s)
	}
	return t
}

func (t *nameTable) resolve(name string) int32 {
	if id, ok := t.byName[name]; ok {
		return id
	}
	t.next++
	t.byID[t.next] = name
	t.byName[name] = t.next
	return t.next
}

func (t *nameTable) names(ids []int32) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, t.byID[id])
	}
	return out
}

// tagHooks builds a TagResolver + TagNames pair over a shared nameTable and a
// MemoryStore (the read hook reads the stored tag ids back through the name
// table).
func tagHooks(t *nameTable, m *MemoryStore) (TagResolver, TagNames) {
	resolve := func(_ context.Context, names []string) ([]int32, error) {
		ids := make([]int32, 0, len(names))
		for _, n := range names {
			ids = append(ids, t.resolve(n))
		}
		return ids, nil
	}
	read := func(_ context.Context, mid int8, rid int32) ([]string, error) {
		l := m.links[rid]
		if l == nil {
			return nil, nil
		}
		return t.names(l.tagIDs), nil
	}
	return resolve, read
}

// classHooks builds a ClassResolver + ClassNames pair over a shared nameTable.
func classHooks(t *nameTable, m *MemoryStore) (ClassResolver, ClassNames) {
	resolve := func(_ context.Context, mid int8, names []string) ([]int32, error) {
		ids := make([]int32, 0, len(names))
		for _, n := range names {
			ids = append(ids, t.resolve(n))
		}
		return ids, nil
	}
	read := func(_ context.Context, mid int8, rid int32) ([]string, error) {
		l := m.links[rid]
		if l == nil {
			return nil, nil
		}
		return t.names(l.classIDs), nil
	}
	return resolve, read
}

func contentService(t *testing.T, seed ...Art) (*Service, *MemoryStore) {
	m := NewMemoryStore(seed...)
	seedTypes(m)
	tags := newNameTable()
	classes := newNameTable()
	tagResolve, tagRead := tagHooks(tags, m)
	classResolve, classRead := classHooks(classes, m)
	s := NewService(m,
		WithTypeLookup(m.LookupType),
		WithTagResolver(tagResolve),
		WithClassResolver(classResolve),
		WithTagNames(tagRead),
		WithClassNames(classRead),
		WithNow(fixedTime),
	)
	return s, m
}

func fixedTime() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }

func TestCreateWithTagsClassesI18nRelations(t *testing.T) {
	s, _ := contentService(t)

	a, err := s.Create(context.Background(), Input{
		TypeID:  i32Ptr(1),
		Name:    strPtr("标题"),
		Pages:   []PageInput{{Title: "t", Content: "正文"}},
		Tags:    []string{"剧情", "悬疑"},
		Classes: []string{"长篇"},
		I18n: map[string]*I18nInput{
			"en": {Name: "Title", Content: "Body"},
		},
		Relations: []relations.Input{
			{DstMid: relations.MidVod, DstID: uint32Ptr(7)},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	d, err := s.Detail(context.Background(), a.ID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if len(d.Tags) != 2 || d.Tags[0] != "剧情" || d.Tags[1] != "悬疑" {
		t.Fatalf("Detail tags = %v, want [剧情 悬疑]", d.Tags)
	}
	if len(d.Classes) != 1 || d.Classes[0] != "长篇" {
		t.Fatalf("Detail classes = %v, want [长篇]", d.Classes)
	}
	if d.I18n["en"].Name != "Title" || d.I18n["en"].Content != "Body" {
		t.Fatalf("Detail i18n = %+v", d.I18n)
	}
	if len(d.Relations) != 1 || d.Relations[0].DstID != 7 {
		t.Fatalf("Detail relations = %+v", d.Relations)
	}
}

func TestUpdateAbsentTagsClearsThem(t *testing.T) {
	s, _ := contentService(t)
	a := mustCreate(t, s, Input{
		TypeID: i32Ptr(1), Name: strPtr("x"),
		Pages: []PageInput{{Title: "t", Content: "c"}},
		Tags:  []string{"a", "b"},
	})

	// Update without tags → cleared (full-replace semantics).
	upd := Input{Name: strPtr("y"), Pages: []PageInput{{Title: "t2", Content: "c2"}}}
	if _, err := s.Update(context.Background(), a.ID, upd); err != nil {
		t.Fatalf("Update: %v", err)
	}
	d, _ := s.Detail(context.Background(), a.ID)
	if len(d.Tags) != 0 {
		t.Fatalf("tags after absent update = %v, want empty", d.Tags)
	}
}

func TestI18nNullDeletesLangAndAbsentKeeps(t *testing.T) {
	s, _ := contentService(t)
	a := mustCreate(t, s, Input{
		TypeID: i32Ptr(1), Name: strPtr("x"),
		Pages: []PageInput{{Title: "t", Content: "c"}},
		I18n: map[string]*I18nInput{
			"en": {Name: "EN"},
			"ja": {Name: "JA"},
		},
	})

	// Update: null deletes ja, en is kept (absent), fr is added.
	if _, err := s.Update(context.Background(), a.ID, Input{
		Name:  strPtr("x"),
		Pages: []PageInput{{Title: "t", Content: "c"}},
		I18n: map[string]*I18nInput{
			"ja": nil,
			"fr": {Name: "FR"},
		},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	d, _ := s.Detail(context.Background(), a.ID)
	if _, ok := d.I18n["en"]; !ok {
		t.Fatalf("i18n en missing (must be kept), got %v", d.I18n)
	}
	if _, ok := d.I18n["ja"]; ok {
		t.Fatalf("i18n ja still present (must be deleted), got %v", d.I18n)
	}
	if d.I18n["fr"].Name != "FR" {
		t.Fatalf("i18n fr = %+v, want FR", d.I18n["fr"])
	}
}

func TestPurifyHookSanitizesContent(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	var purified []string
	s := NewService(m,
		WithTypeLookup(m.LookupType),
		WithPurify(func(in string) string {
			purified = append(purified, in)
			return "<p>sanitized</p>"
		}),
	)

	a, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(1),
		Name:   strPtr("x"),
		Pages:  []PageInput{{Title: "t", Content: "<script>alert(1)</script>"}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(purified) != 1 || purified[0] != "<script>alert(1)</script>" {
		t.Fatalf("purify not called with raw content: %v", purified)
	}
	if a.Pages()[0].Content != "<p>sanitized</p>" {
		t.Fatalf("content = %q, want sanitized", a.Pages()[0].Content)
	}
}

func TestPicSchemeGuardRejectsJavascript(t *testing.T) {
	s, _ := contentService(t)
	_, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(1), Name: strPtr("x"),
		Pages: []PageInput{{Title: "t", Content: "c"}},
		Pic:   strPtr("javascript:alert(1)"),
	})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(pic=javascript:) err = %v, want ErrValidationFailed", err)
	}
}

func TestFormatCharGuardRejectsControlChars(t *testing.T) {
	s, _ := contentService(t)
	_, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(1), Name: strPtr("x\x00y"),
		Pages: []PageInput{{Title: "t", Content: "c"}},
	})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(name with NUL) err = %v, want ErrValidationFailed", err)
	}
}

func TestContentTooLarge(t *testing.T) {
	s, _ := contentService(t)
	big := make([]byte, MaxPageContentBytes+1)
	for i := range big {
		big[i] = 'a'
	}
	_, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(1), Name: strPtr("x"),
		Pages: []PageInput{{Title: "t", Content: string(big)}},
	})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(content too large) err = %v, want ErrValidationFailed", err)
	}
}

func uint32Ptr(v uint32) *uint32 { return &v }
