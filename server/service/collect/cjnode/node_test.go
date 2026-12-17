package cjnode

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cj"
)

func intPtr(v int) *int                     { return &v }
func strPtr(v string) *string               { return &v }
func cfgPtr(v []CustomField) *[]CustomField { return &v }

func newSvc(t *testing.T) (*NodeService, *MemoryStore) {
	t.Helper()
	store := NewMemoryStore()
	return NewNodeService(store), store
}

// validWrite returns a minimal valid create payload for a numbered node.
func validWrite() NodeWrite {
	return NodeWrite{
		Name:        strPtr("test node"),
		Mid:         intPtr(1),
		SourceType:  intPtr(1),
		URLPage:     strPtr("http://src.example/list/(*).html"),
		PagesizeEnd: intPtr(3),
	}
}

func TestNodeCreateAndDetail(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	n, err := svc.Create(ctx, validWrite())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if n.ID == 0 {
		t.Fatalf("Create returned zero id")
	}
	if n.Mid != 1 || n.SourceType != 1 || n.SourceCharset != "UTF-8" {
		t.Fatalf("Create defaults wrong: %+v", n)
	}
	if n.PagesizeStart != 1 || n.ParNum != 1 {
		t.Fatalf("Create numeric defaults wrong: %+v", n)
	}
	// Default program_config: name<-title, content<-content.
	if n.ProgramConfig.Map["name"] != "title" || n.ProgramConfig.Map["content"] != "content" {
		t.Fatalf("default program_config wrong: %+v", n.ProgramConfig)
	}

	got, err := svc.Detail(ctx, n.ID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if !reflect.DeepEqual(got, n) {
		t.Fatalf("Detail = %+v, want %+v", got, n)
	}

	_, err = svc.Detail(ctx, 9999)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(missing) err = %v, want ErrNotFound", err)
	}
}

func TestNodeMidValidation(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	for _, ok := range AllowedMids {
		w := validWrite()
		w.Mid = intPtr(ok)
		if _, err := svc.Create(ctx, w); err != nil {
			t.Fatalf("Create(mid=%d) err = %v, want nil", ok, err)
		}
	}
	for _, bad := range []int{0, 3, 8, 9, 11, 13, -1} {
		w := validWrite()
		w.Mid = intPtr(bad)
		_, err := svc.Create(ctx, w)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("Create(mid=%d) err = %v, want ErrValidation", bad, err)
		}
		if Code(err) != CodeValidation {
			t.Fatalf("Create(mid=%d) code = %q, want %q", bad, Code(err), CodeValidation)
		}
	}
}

func TestNodeSourceTypeValidation(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	for _, ok := range []int{1, 2, 3} {
		w := validWrite()
		w.SourceType = intPtr(ok)
		if _, err := svc.Create(ctx, w); err != nil {
			t.Fatalf("Create(source_type=%d) err = %v, want nil", ok, err)
		}
	}
	// RSS (4) and others are rejected.
	for _, bad := range []int{0, 4, 5, -1} {
		w := validWrite()
		w.SourceType = intPtr(bad)
		_, err := svc.Create(ctx, w)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("Create(source_type=%d) err = %v, want ErrValidation", bad, err)
		}
	}
}

// TestNodeListPagesOverLimitSaveRejected pins G06 at the save call point: a
// numbered node whose range exceeds MaxListPages is rejected with
// ErrListPagesOverLimit (mapped to validation_failed / 422) and never lands.
func TestNodeListPagesOverLimitSaveRejected(t *testing.T) {
	svc, store := newSvc(t)
	ctx := context.Background()

	w := validWrite()
	w.PagesizeStart = intPtr(1)
	w.PagesizeEnd = intPtr(cj.MaxListPages + 1)
	w.ParNum = intPtr(1)
	_, err := svc.Create(ctx, w)
	if !errors.Is(err, ErrListPagesOverLimit) {
		t.Fatalf("Create(over limit) err = %v, want ErrListPagesOverLimit", err)
	}
	if Code(err) != CodeValidation {
		t.Fatalf("Create(over limit) code = %q, want %q (422)", Code(err), CodeValidation)
	}

	got, total, _ := store.ListNode(ctx, 1, 20)
	if total != 0 || len(got) != 0 {
		t.Fatalf("over-limit create persisted %d row(s), want 0", total)
	}
}

func TestNodeListPagesAtLimitPersists(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	w := validWrite()
	w.PagesizeStart = intPtr(1)
	w.PagesizeEnd = intPtr(cj.MaxListPages)
	w.ParNum = intPtr(1)
	n, err := svc.Create(ctx, w)
	if err != nil {
		t.Fatalf("Create(at limit) err = %v, want nil", err)
	}
	if n.PagesizeEnd != cj.MaxListPages {
		t.Fatalf("PagesizeEnd = %d, want %d", n.PagesizeEnd, cj.MaxListPages)
	}
}

// TestNodeUpdateRechecksOnlyWhenRangeTouched pins v11's "只在本次提交触及区间/
// 步长/类型时校验上限" rule: a migrated over-limit node renamed without
// touching the range keys does not 422, but touching par_num re-checks.
func TestNodeUpdateRechecksOnlyWhenRangeTouched(t *testing.T) {
	svc, store := newSvc(t)
	ctx := context.Background()

	// A migrated over-limit node seeded directly (bypasses Create).
	store.SeedNode(Node{
		ID:            7,
		Name:          "legacy",
		Mid:           1,
		SourceCharset: "UTF-8",
		SourceType:    1,
		URLPage:       "http://src.example/(*)",
		PagesizeStart: 1,
		PagesizeEnd:   cj.MaxListPages + 1,
		ParNum:        1,
	})

	// Rename only (url_page is not in the re-check key set): allowed.
	n, err := svc.Update(ctx, 7, NodeWrite{URLPage: strPtr("http://src.example/renamed/(*)")})
	if err != nil {
		t.Fatalf("Update(url_page only) err = %v, want nil", err)
	}
	if n.URLPage != "http://src.example/renamed/(*)" || n.PagesizeEnd != cj.MaxListPages+1 {
		t.Fatalf("Update(url_page only) = %+v, want url_page renamed and range untouched", n)
	}

	// Touch par_num (even to the same value): re-checked and rejected.
	if _, err := svc.Update(ctx, 7, NodeWrite{ParNum: intPtr(1)}); !errors.Is(err, ErrListPagesOverLimit) {
		t.Fatalf("Update(par_num) err = %v, want ErrListPagesOverLimit", err)
	}

	// Rejected update left the row unchanged.
	got, err := svc.Detail(ctx, 7)
	if err != nil {
		t.Fatalf("Detail after rejected update: %v", err)
	}
	if got.PagesizeEnd != cj.MaxListPages+1 || got.ParNum != 1 {
		t.Fatalf("rejected update mutated row: %+v", got)
	}

	// Touch pagesize_end down to within limit: re-checked and applied.
	n, err = svc.Update(ctx, 7, NodeWrite{PagesizeEnd: intPtr(cj.MaxListPages)})
	if err != nil {
		t.Fatalf("Update(pagesize_end within limit) err = %v, want nil", err)
	}
	if n.PagesizeEnd != cj.MaxListPages {
		t.Fatalf("Update(pagesize_end) = %+v, want pagesize_end=%d", n, cj.MaxListPages)
	}
}

func TestNodePartialUpdateSemantics(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	n, err := svc.Create(ctx, validWrite())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Update only name; every other field keeps its stored value.
	n2, err := svc.Update(ctx, n.ID, NodeWrite{Name: strPtr("renamed")})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if n2.Name != "renamed" {
		t.Fatalf("Name = %q, want renamed", n2.Name)
	}
	if n2.URLPage != "http://src.example/list/(*).html" || n2.SourceType != 1 {
		t.Fatalf("partial update clobbered other fields: %+v", n2)
	}

	// Update a missing node is 404.
	if _, err := svc.Update(ctx, 9999, NodeWrite{Name: strPtr("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(missing) err = %v, want ErrNotFound", err)
	}
}

func TestNodeConvertWhitelist(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	// Valid: only whitelisted conversion functions.
	w := validWrite()
	w.ProgramConfig = &ProgramConfig{
		Map:     map[string]any{"name": "title", "content": "content"},
		Convert: map[string][]string{"content": {"trim", "strip_tags", "html_entity_decode", "date"}},
	}
	if _, err := svc.Create(ctx, w); err != nil {
		t.Fatalf("Create(valid convert) err = %v, want nil", err)
	}

	// Invalid: a v10 arbitrary function is rejected with cj_program_convert_invalid.
	w = validWrite()
	w.ProgramConfig = &ProgramConfig{
		Map:     map[string]any{"name": "title"},
		Convert: map[string][]string{"content": {"system"}},
	}
	_, err := svc.Create(ctx, w)
	if !errors.Is(err, ErrProgramConvertInvalid) {
		t.Fatalf("Create(bad convert) err = %v, want ErrProgramConvertInvalid", err)
	}
	if Code(err) != CodeProgramConvertInvalid {
		t.Fatalf("Create(bad convert) code = %q, want %q", Code(err), CodeProgramConvertInvalid)
	}
}

func TestNodeProgramConfigValidation(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	// map non-empty must contain name.
	w := validWrite()
	w.ProgramConfig = &ProgramConfig{Map: map[string]any{"content": "content"}}
	if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
		t.Fatalf("Create(map without name) err = %v, want ErrValidation", err)
	}

	// unknown map target -> cj_program_convert_invalid.
	w = validWrite()
	w.ProgramConfig = &ProgramConfig{Map: map[string]any{"name": "title", "nope": "x"}}
	if _, err := svc.Create(ctx, w); !errors.Is(err, ErrProgramConvertInvalid) {
		t.Fatalf("Create(unknown map target) err = %v, want ErrProgramConvertInvalid", err)
	}

	// unknown convert target -> cj_program_convert_invalid.
	w = validWrite()
	w.ProgramConfig = &ProgramConfig{Map: map[string]any{"name": "title"}, Convert: map[string][]string{"nope": {"trim"}}}
	if _, err := svc.Create(ctx, w); !errors.Is(err, ErrProgramConvertInvalid) {
		t.Fatalf("Create(unknown convert target) err = %v, want ErrProgramConvertInvalid", err)
	}

	// empty map source -> validation_failed.
	w = validWrite()
	w.ProgramConfig = &ProgramConfig{Map: map[string]any{"name": ""}}
	if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
		t.Fatalf("Create(empty source) err = %v, want ErrValidation", err)
	}

	// play_url list form is accepted.
	w = validWrite()
	w.ProgramConfig = &ProgramConfig{Map: map[string]any{
		"name":     "title",
		"play_url": []string{"src1", "src2"},
	}}
	if _, err := svc.Create(ctx, w); err != nil {
		t.Fatalf("Create(play_url list) err = %v, want nil", err)
	}
}

func TestNodeDeleteCascadesContentAndHistory(t *testing.T) {
	svc, store := newSvc(t)
	ctx := context.Background()

	n, err := svc.Create(ctx, validWrite())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Stage one content row + its fingerprint.
	inserted, err := store.InsertURLIfNew(ctx, n.ID, "http://src.example/1.html", "one")
	if err != nil || !inserted {
		t.Fatalf("InsertURLIfNew = (%v, %v), want (true, nil)", inserted, err)
	}

	if err := svc.Delete(ctx, n.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.Detail(ctx, n.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail after delete err = %v, want ErrNotFound", err)
	}
	if _, err := store.FindContent(ctx, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("content survived node delete: %v", err)
	}
	// The fingerprint was cascaded too: the URL can now be re-collected.
	inserted, err = store.InsertURLIfNew(ctx, n.ID, "http://src.example/1.html", "one again")
	if err != nil || !inserted {
		t.Fatalf("re-insert after delete = (%v, %v), want (true, nil)", inserted, err)
	}
}

func TestNodePreviewListPageURLs(t *testing.T) {
	svc, _ := newSvc(t)

	got, err := svc.PreviewListPageUrls(cj.ListPageConfig{
		SourceType: cj.SourceTypeNumbered, URLPage: "http://src.example/(*)",
		PagesizeStart: 1, PagesizeEnd: 3, ParNum: 1,
	})
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	want := []string{"http://src.example/1", "http://src.example/2", "http://src.example/3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Preview = %q, want %q", got, want)
	}

	// Over-limit preview is rejected.
	if _, err := svc.PreviewListPageUrls(cj.ListPageConfig{
		SourceType: cj.SourceTypeNumbered, URLPage: "http://src.example/(*)",
		PagesizeStart: 1, PagesizeEnd: cj.MaxListPages + 1, ParNum: 1,
	}); !errors.Is(err, ErrListPagesOverLimit) {
		t.Fatalf("Preview(over limit) err = %v, want ErrListPagesOverLimit", err)
	}

	// RSS source_type is rejected.
	if _, err := svc.PreviewListPageUrls(cj.ListPageConfig{SourceType: cj.SourceType(4), URLPage: "http://x"}); !errors.Is(err, ErrValidation) {
		t.Fatalf("Preview(source_type=4) err = %v, want ErrValidation", err)
	}
}

func TestCodeMapping(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrNotFound, CodeNotFound},
		{ErrValidation, CodeValidation},
		{ErrProgramConvertInvalid, CodeProgramConvertInvalid},
		{ErrRegexInvalid, CodeRegexInvalid},
		{ErrListPagesOverLimit, CodeValidation},
		{errors.New("other"), ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Fatalf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
