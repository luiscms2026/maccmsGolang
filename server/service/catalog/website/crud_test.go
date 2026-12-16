package website

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func jraw(s string) json.RawMessage { return json.RawMessage(s) }

func crudNow() time.Time { return time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC) }

// crudStore returns a repository seeded with three websites (id=2 recycled)
// and the `type` rows the type_id validation reads. Type ids 1 and 2 belong to
// mid=11; type id 3 belongs to mid=1 (wrong module); id 99 does not exist.
func crudStore() *MemRepo {
	recycled := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC)
	older := time.Date(2026, 1, 20, 0, 0, 0, 0, time.UTC)
	repo := NewMemRepo(
		Website{ID: 1, TypeID: 1, TypeID1: 0, Name: "alpha", En: "alpha", Status: StatusApproved, Sort: 1, Level: 1, UpdatedAt: updated},
		Website{ID: 2, TypeID: 2, TypeID1: 1, Name: "beta", En: "beta", Status: StatusApproved, Sort: 2, Level: 2, UpdatedAt: updated, RecycledAt: &recycled},
		Website{ID: 3, TypeID: 1, TypeID1: 0, Name: "gamma", En: "gamma", Status: StatusPending, Sort: 3, Level: 3, UpdatedAt: older},
	)
	repo.SeedType(
		TypeRef{ID: 1, Mid: 11, Pid: 0},
		TypeRef{ID: 2, Mid: 11, Pid: 1},
		TypeRef{ID: 3, Mid: 1, Pid: 0},
	)
	return repo
}

func TestAssertNoUnknownKeys(t *testing.T) {
	if err := assertNoUnknownKeys(Input{"name": jraw(`"x"`), "type_id": jraw(`1`), "status": jraw(`1`)}); err != nil {
		t.Fatalf("known keys rejected: %v", err)
	}
	for _, key := range []string{"hits", "hits_day", "referer", "score", "up", "down", "score_all", "score_num"} {
		err := assertNoUnknownKeys(Input{key: jraw(`7`)})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("assertNoUnknownKeys(%q) err = %v, want ErrValidationFailed", key, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code(%q) = %q, want validation_failed", key, Code(err))
		}
	}
}

func TestCreateRejectsUnknownCounterField(t *testing.T) {
	m := NewManager(NewMemRepo(), crudNow)
	_, err := m.Create(context.Background(), Input{"name": jraw(`"x"`), "type_id": jraw(`1`), "hits": jraw(`7`)})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(hits) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateRequiresTypeID(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 1, Mid: 11, Pid: 0})
	m := NewManager(repo, crudNow)
	ctx := context.Background()

	for _, in := range []Input{
		{},                        // absent
		{"type_id": jraw(`null`)}, // explicit null
		{"type_id": jraw(`0`)},    // non-positive
		{"type_id": jraw(`-1`)},   // negative
		{"type_id": jraw(`1.5`)},  // fraction
		{"type_id": jraw(`"1"`)},  // string
	} {
		if _, err := m.Create(ctx, in); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Create(%v) err = %v, want ErrValidationFailed", in, err)
		}
	}
}

func TestCreateRejectsInvalidType(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(
		TypeRef{ID: 1, Mid: 11, Pid: 0},
		TypeRef{ID: 3, Mid: 1, Pid: 0}, // wrong module (vod)
	)
	m := NewManager(repo, crudNow)
	ctx := context.Background()

	for _, typeID := range []string{"99", "3"} {
		_, err := m.Create(ctx, Input{"name": jraw(`"x"`), "type_id": jraw(typeID)})
		if !errors.Is(err, ErrWebsiteTypeInvalid) {
			t.Fatalf("Create(type_id=%s) err = %v, want ErrWebsiteTypeInvalid", typeID, err)
		}
		if Code(err) != CodeWebsiteTypeInvalid {
			t.Fatalf("Code(type_id=%s) = %q, want website_type_invalid", typeID, Code(err))
		}
	}
}

func TestCreateRejectsInvalidURLScheme(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 1, Mid: 11, Pid: 0})
	m := NewManager(repo, crudNow)
	ctx := context.Background()

	// jump_url: javascript:, data:, protocol-relative //, backslash-relative.
	for _, in := range []Input{
		{"name": jraw(`"x"`), "type_id": jraw(`1`), "jump_url": jraw(`"javascript:alert(1)"`)},
		{"name": jraw(`"x"`), "type_id": jraw(`1`), "jump_url": jraw(`"data:text/html,x"`)},
		{"name": jraw(`"x"`), "type_id": jraw(`1`), "jump_url": jraw(`"//evil.example"`)},
		{"name": jraw(`"x"`), "type_id": jraw(`1`), "jump_url": jraw(`"/\\x"`)},
		// pic/logo: javascript: / data: are not in ImageURLSchemes.
		{"name": jraw(`"x"`), "type_id": jraw(`1`), "pic": jraw(`"javascript:alert(1)"`)},
		{"name": jraw(`"x"`), "type_id": jraw(`1`), "logo": jraw(`"data:image/png;base64,AAAA"`)},
		// pic_screenshot item: javascript: is not in GenericURLSchemes.
		{"name": jraw(`"x"`), "type_id": jraw(`1`), "pic_screenshot": jraw(`["javascript:alert(1)"]`)},
	} {
		if _, err := m.Create(ctx, in); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Create(%v) err = %v, want ErrValidationFailed", in, err)
		}
	}
}

func TestCreateAcceptsGuardedURLs(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 1, Mid: 11, Pid: 0})
	m := NewManager(repo, crudNow)
	ctx := context.Background()

	got, err := m.Create(ctx, Input{
		"name":           jraw(`"  我的导航  "`),
		"type_id":        jraw(`1`),
		"jump_url":       jraw(`"https://example.com/path"`),
		"pic":            jraw(`"mac://stored/image.jpg"`),
		"logo":           jraw(`"https://img.example.com/logo.png"`),
		"pic_screenshot": jraw(`["https://a.example/1.png",""]`),
		"status":         jraw(`1`),
	})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if got.Name != "我的导航" {
		t.Fatalf("Name = %q, want trimmed %q", got.Name, "我的导航")
	}
	if got.TypeID != 1 || got.TypeID1 != 0 {
		t.Fatalf("type = (%d,%d), want (1,0)", got.TypeID, got.TypeID1)
	}
	if got.Status != StatusApproved {
		t.Fatalf("status = %d, want approved", got.Status)
	}
	if len(got.PicScreenshot) != 2 || got.PicScreenshot[0] != "https://a.example/1.png" {
		t.Fatalf("PicScreenshot = %v", got.PicScreenshot)
	}
}

func TestCreateBackfillsTypeID1(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 2, Mid: 11, Pid: 1})
	m := NewManager(repo, crudNow)

	got, err := m.Create(context.Background(), Input{"name": jraw(`"x"`), "type_id": jraw(`2`)})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if got.TypeID != 2 || got.TypeID1 != 1 {
		t.Fatalf("type = (%d,%d), want (2,1)", got.TypeID, got.TypeID1)
	}
}

func TestCreateRequiresName(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 1, Mid: 11, Pid: 0})
	m := NewManager(repo, crudNow)

	for _, in := range []Input{
		{"type_id": jraw(`1`)},                        // name absent
		{"type_id": jraw(`1`), "name": jraw(`"   "`)}, // blank after trim
	} {
		if _, err := m.Create(context.Background(), in); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Create(%v) err = %v, want ErrValidationFailed", in, err)
		}
	}
}

func TestNameGuard(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 1, Mid: 11, Pid: 0})
	m := NewManager(repo, crudNow)
	ctx := context.Background()

	// Over-long name (> 60 runes).
	long := strings.Repeat("a", 61)
	if _, err := m.Create(ctx, Input{"type_id": jraw(`1`), "name": jraw(`"` + long + `"`)}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(over-long name) err = %v, want ErrValidationFailed", err)
	}
	// Disallowed control character (tab) in name.
	if _, err := m.Create(ctx, Input{"type_id": jraw(`1`), "name": jraw(`"a\tb"`)}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(control char name) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateStatusDefaultsPending(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 1, Mid: 11, Pid: 0})
	m := NewManager(repo, crudNow)

	got, err := m.Create(context.Background(), Input{"name": jraw(`"x"`), "type_id": jraw(`1`)})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if got.Status != StatusPending {
		t.Fatalf("default status = %d, want pending(0)", got.Status)
	}
}

func TestCreateStatusOutOfRange(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(TypeRef{ID: 1, Mid: 11, Pid: 0})
	m := NewManager(repo, crudNow)
	if _, err := m.Create(context.Background(), Input{"name": jraw(`"x"`), "type_id": jraw(`1`), "status": jraw(`2`)}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(status=2) err = %v, want ErrValidationFailed", err)
	}
}

func TestListExcludesRecycledByDefault(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	got, err := m.List(context.Background(), Filter{}, 1, 20, "")
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	for _, it := range got.Items {
		if it.RecycledAt != nil {
			t.Fatalf("List must not contain recycled website %d", it.ID)
		}
	}
	// Seed: 3 websites, id=2 recycled → 2 visible rows.
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("List = total %d items %d, want 2/2", got.Total, len(got.Items))
	}
}

func TestListRecycleOnly(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	got, err := m.List(context.Background(), Filter{Recycle: true}, 1, 20, "")
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != 2 {
		t.Fatalf("List(Recycle) = %+v, want only website 2", got.Items)
	}
}

func TestListAuditStatusFilter(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	audit := StatusApproved
	got, err := m.List(context.Background(), Filter{Audit: &audit}, 1, 20, "")
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	// Visible (non-recycled) approved rows: only id=1 (id=3 is pending).
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != 1 {
		t.Fatalf("List(audit=approved) = %+v, want only website 1", got.Items)
	}
}

func TestListTypeIDFilter(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	// type_id=2 (and its parent type_id_1=1) → id=2 (recycled) excluded by
	// default, so visible matches via type_id_1=1 with type_id=2: none. Use a
	// filter that matches visible rows: type_id=1 matches id=1 and id=3.
	one := int32(1)
	got, err := m.List(context.Background(), Filter{TypeID: &one}, 1, 20, "")
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("List(type_id=1) = total %d items %d, want 2/2", got.Total, len(got.Items))
	}
}

func TestListOrderByColumn(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	got, err := m.List(context.Background(), Filter{}, 1, 20, "id")
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	// id DESC: id=3 then id=1 (id=2 recycled excluded).
	if len(got.Items) != 2 || got.Items[0].ID != 3 || got.Items[1].ID != 1 {
		t.Fatalf("List(order=id) = %+v, want [3 1]", got.Items)
	}
}

func TestListInvalidOrder(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	if _, err := m.List(context.Background(), Filter{}, 1, 20, "bogus"); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("List(order=bogus) err = %v, want ErrValidationFailed", err)
	}
}

func TestDetailNotFound(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	if _, err := m.Detail(context.Background(), 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(99) err = %v, want ErrNotFound", err)
	}
}

func TestCodeMapping(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{ErrValidationFailed, CodeValidationFailed},
		{ErrWebsiteTypeInvalid, CodeWebsiteTypeInvalid},
		{ErrNotInRecycle, CodeWebsiteNotInRecycle},
		{ErrNotFound, CodeNotFound},
		{errors.New("random"), ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.code {
			t.Fatalf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
	}
}

func TestDetailFound(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	got, err := m.Detail(context.Background(), 1)
	if err != nil {
		t.Fatalf("Detail err = %v", err)
	}
	if got.ID != 1 || got.Name != "alpha" || got.Status != StatusApproved {
		t.Fatalf("Detail = %+v", got)
	}
}

func TestUpdateMergesAbsentFields(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	got, err := m.Update(context.Background(), 1, Input{"name": jraw(`"renamed"`)})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if got.Name != "renamed" {
		t.Fatalf("name = %q", got.Name)
	}
	// Absent fields keep the current values (type_id, en, sort, level, status).
	if got.TypeID != 1 || got.TypeID1 != 0 || got.En != "alpha" || got.Sort != 1 || got.Level != 1 || got.Status != StatusApproved {
		t.Fatalf("absent fields overwritten: %+v", got)
	}
}

func TestUpdateIdempotent(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	ctx := context.Background()
	payload := Input{"name": jraw(`"renamed"`), "status": jraw(`1`), "jump_url": jraw(`"https://example.com"`)}

	first, err := m.Update(ctx, 1, payload)
	if err != nil {
		t.Fatalf("first Update err = %v", err)
	}
	second, err := m.Update(ctx, 1, payload)
	if err != nil {
		t.Fatalf("second Update err = %v", err)
	}

	if first.Name != second.Name || first.Status != second.Status || first.JumpURL != second.JumpURL {
		t.Fatalf("re-applied update diverged: first=%+v second=%+v", first, second)
	}
	if first.TypeID != second.TypeID || first.TypeID1 != second.TypeID1 {
		t.Fatalf("type_id diverged on re-apply: first=(%d,%d) second=(%d,%d)",
			first.TypeID, first.TypeID1, second.TypeID, second.TypeID1)
	}
	if first.En != second.En || first.Sort != second.Sort || first.Level != second.Level {
		t.Fatalf("absent fields diverged on re-apply: first=%+v second=%+v", first, second)
	}
}

func TestUpdateNotFound(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	if _, err := m.Update(context.Background(), 99, Input{"name": jraw(`"x"`)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(99) err = %v, want ErrNotFound", err)
	}
}

func TestUpdateRecycledRowNotFound(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	if _, err := m.Update(context.Background(), 2, Input{"name": jraw(`"x"`)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(recycled 2) err = %v, want ErrNotFound", err)
	}
}

func TestUpdateRejectsInvalidType(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	_, err := m.Update(context.Background(), 1, Input{"type_id": jraw(`99`)})
	if !errors.Is(err, ErrWebsiteTypeInvalid) {
		t.Fatalf("Update(type_id=99) err = %v, want ErrWebsiteTypeInvalid", err)
	}
}

// TestD03 is the website-slice acceptance umbrella. It wires the four v11
// admin endpoints this slice backs (reference/raw/trace.tsv): V20392 (list),
// V20489 (create), V20617 (detail), V20648 (update). The HTTP routing,
// bearerAuth and shared envelope that turn these into the full
// 200/401/403/404/422 contract are the integrator's job; here the
// service-level success and failure branches are exercised so
// `-run '^TestD03$'` is never an empty run.
func TestD03(t *testing.T) {
	t.Run("V20392", func(t *testing.T) {
		t.Run("list_excludes_recycled_rows", testWebsiteListV20392)
	})
	t.Run("V20489", func(t *testing.T) {
		t.Run("create_invalid_type_and_url_scheme_422", testWebsiteCreateV20489)
	})
	t.Run("V20617", func(t *testing.T) {
		t.Run("detail_found_and_missing", testWebsiteDetailV20617)
	})
	t.Run("V20648", func(t *testing.T) {
		t.Run("update_idempotent", testWebsiteUpdateV20648)
	})
}

func testWebsiteListV20392(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	got, err := m.List(context.Background(), Filter{}, 1, 20, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, it := range got.Items {
		if it.RecycledAt != nil {
			t.Fatalf("List must not contain recycled website %d", it.ID)
		}
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("List = total %d items %d, want 2/2", got.Total, len(got.Items))
	}
}

func testWebsiteCreateV20489(t *testing.T) {
	repo := NewMemRepo()
	repo.SeedType(
		TypeRef{ID: 1, Mid: 11, Pid: 0},
		TypeRef{ID: 3, Mid: 1, Pid: 0},
	)
	m := NewManager(repo, crudNow)
	ctx := context.Background()

	// Negative: non-existent type_id → website_type_invalid (422).
	_, err := m.Create(ctx, Input{"name": jraw(`"x"`), "type_id": jraw(`99`)})
	if !errors.Is(err, ErrWebsiteTypeInvalid) {
		t.Fatalf("Create(nonexistent type_id) err = %v, want ErrWebsiteTypeInvalid", err)
	}
	if Code(err) != CodeWebsiteTypeInvalid {
		t.Fatalf("Code() = %q, want website_type_invalid", Code(err))
	}
	// Negative: wrong-mid type_id → website_type_invalid.
	if _, err := m.Create(ctx, Input{"name": jraw(`"x"`), "type_id": jraw(`3`)}); !errors.Is(err, ErrWebsiteTypeInvalid) {
		t.Fatalf("Create(wrong mid) err = %v, want ErrWebsiteTypeInvalid", err)
	}
	// Negative: javascript: jump_url → validation_failed (422).
	_, err = m.Create(ctx, Input{"name": jraw(`"x"`), "type_id": jraw(`1`), "jump_url": jraw(`"javascript:alert(1)"`)})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(javascript url) err = %v, want ErrValidationFailed", err)
	}

	// Positive: a valid create persists.
	got, err := m.Create(ctx, Input{"name": jraw(`"  导航 "`), "type_id": jraw(`1`), "jump_url": jraw(`"https://example.com"`)})
	if err != nil {
		t.Fatalf("Create(valid) err = %v", err)
	}
	if got.Name != "导航" || got.TypeID != 1 {
		t.Fatalf("Create(valid) = name %q type %d", got.Name, got.TypeID)
	}
}

func testWebsiteDetailV20617(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	ctx := context.Background()

	got, err := m.Detail(ctx, 1)
	if err != nil {
		t.Fatalf("Detail(1) err = %v", err)
	}
	if got.ID != 1 || got.Name != "alpha" {
		t.Fatalf("Detail(1) = %+v", got)
	}

	// Negative: missing id → not_found.
	if _, err := m.Detail(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(99) err = %v, want ErrNotFound", err)
	}
}

func testWebsiteUpdateV20648(t *testing.T) {
	m := NewManager(crudStore(), crudNow)
	ctx := context.Background()

	first, err := m.Update(ctx, 1, Input{"name": jraw(`"renamed"`)})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	second, err := m.Update(ctx, 1, Input{"name": jraw(`"renamed"`)})
	if err != nil {
		t.Fatalf("second Update err = %v", err)
	}
	if first.Name != second.Name || first.TypeID != second.TypeID {
		t.Fatalf("re-applied update diverged: first=%+v second=%+v", first, second)
	}
}
