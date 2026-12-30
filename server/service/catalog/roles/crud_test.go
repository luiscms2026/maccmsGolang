package roles

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// crudNow returns a deterministic clock time for created_at/updated_at.
func crudNow() time.Time {
	return time.Date(2026, 12, 16, 21, 40, 0, 0, time.UTC)
}

func timePtr(t time.Time) *time.Time { return &t }

// newCRUDManager builds a Manager over a MemoryStore with synthetic existence
// hooks: vod_id=1 and actor_id=1 exist, everything else does not.
func newCRUDManager(seed ...Role) (*Manager, *MemoryStore) {
	store := NewMemoryStore(seed...)
	svc := New(vodOK(1), actorOK(1))
	m := NewManager(svc, store, WithNow(crudNow))
	return m, store
}

// validInput returns a role input that passes every validation.
func validInput() RoleInput {
	return RoleInput{
		VodID:   setID(1),
		ActorID: setID(1),
		Name:    Some("主角"),
	}
}

func TestCreateMissingVodIDFails(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.VodID = absent()
	_, err := m.Create(ctx(), in)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create() err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeValidationFailed)
	}
}

func TestCreateVodIDMissingRowFails(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.VodID = setID(42) // 42 does not exist
	_, err := m.Create(ctx(), in)
	if !errors.Is(err, ErrVodInvalid) {
		t.Fatalf("Create() err = %v, want ErrVodInvalid", err)
	}
	if Code(err) != CodeRoleVodInvalid {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeRoleVodInvalid)
	}
}

func TestCreateActorIDMissingRowFails(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.ActorID = setID(42) // 42 does not exist
	_, err := m.Create(ctx(), in)
	if !errors.Is(err, ErrActorInvalid) {
		t.Fatalf("Create() err = %v, want ErrActorInvalid", err)
	}
	if Code(err) != CodeRoleActorInvalid {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeRoleActorInvalid)
	}
}

func TestCreateSuccess(t *testing.T) {
	m, _ := newCRUDManager()
	got, err := m.Create(ctx(), validInput())
	if err != nil {
		t.Fatalf("Create() err = %v, want nil", err)
	}
	if got.ID == 0 {
		t.Fatalf("Create() id = 0, want assigned")
	}
	if got.Name != "主角" || got.VodID != 1 || got.ActorID != 1 {
		t.Fatalf("Create() = %+v, want name/vod/actor set", got)
	}
	if got.Status != 0 {
		t.Fatalf("Create() status = %d, want default 0", got.Status)
	}
	if !got.CreatedAt.Equal(crudNow()) || !got.UpdatedAt.Equal(crudNow()) {
		t.Fatalf("Create() timestamps = %v/%v, want %v", got.CreatedAt, got.UpdatedAt, crudNow())
	}
}

func TestCreateNameRequired(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.Name = Absent[string]()
	if _, err := m.Create(ctx(), in); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create() missing name err = %v, want ErrValidationFailed", err)
	}
	in.Name = Some("   ") // all-whitespace name is rejected (not trimmed, but trim(name)=="")
	if _, err := m.Create(ctx(), in); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create() whitespace name err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateNullStringFieldFails(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.Color = Null[string]()
	if _, err := m.Create(ctx(), in); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create() null color err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateColorTooLongFails(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.Color = Some("1234567") // 7 > 6
	if _, err := m.Create(ctx(), in); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create() long color err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateSortOutOfRangeFails(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.Sort = Some(uint32(65536)) // > 65535
	if _, err := m.Create(ctx(), in); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create() sort out of range err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateStatusOutOfRangeFails(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.Status = Some(uint32(2)) // > 1
	if _, err := m.Create(ctx(), in); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create() status out of range err = %v, want ErrValidationFailed", err)
	}
}

func TestCreatePicSchemeValidation(t *testing.T) {
	cases := []struct {
		pic string
		ok  bool
	}{
		{"", true},
		{"/uploads/x.jpg", true},       // relative path
		{"//cdn/x.jpg", true},          // protocol-relative (no scheme header)
		{"https://x/y.jpg", true},      // http(s)
		{"mac:abc123", true},           // v10 placeholder
		{"javascript:alert(1)", false}, // dangerous scheme
		{"data:text/html,x", false},    // dangerous scheme
	}
	for _, c := range cases {
		m, _ := newCRUDManager()
		in := validInput()
		in.Pic = Some(c.pic)
		_, err := m.Create(ctx(), in)
		if c.ok && err != nil {
			t.Errorf("Create() pic=%q err = %v, want nil", c.pic, err)
		}
		if !c.ok && !errors.Is(err, ErrValidationFailed) {
			t.Errorf("Create() pic=%q err = %v, want ErrValidationFailed", c.pic, err)
		}
	}
}

func TestCreateJumpURLValidation(t *testing.T) {
	cases := []struct {
		u  string
		ok bool
	}{
		{"", true},
		{"https://example.com/x", true},
		{"/relative/path", true},
		{"//host/path", false},         // second char '/'
		{"/\\x", false},                // second char backslash
		{"javascript:alert(1)", false}, // no scheme header, not a path
		{"ftp://x", false},             // scheme not http(s)
	}
	for _, c := range cases {
		m, _ := newCRUDManager()
		in := validInput()
		in.JumpURL = Some(c.u)
		_, err := m.Create(ctx(), in)
		if c.ok && err != nil {
			t.Errorf("Create() jump_url=%q err = %v, want nil", c.u, err)
		}
		if !c.ok && !errors.Is(err, ErrValidationFailed) {
			t.Errorf("Create() jump_url=%q err = %v, want ErrValidationFailed", c.u, err)
		}
	}
}

func TestDefaultContentHooks(t *testing.T) {
	manager, _ := newCRUDManager()
	input := validInput()
	input.Name = Some("张三")
	input.Content = Some("<p>test</p><script>bad</script>")
	role, err := manager.Create(ctx(), input)
	if err != nil || role.En != "zhangsan" || role.Content != "<p>test</p>" {
		t.Fatalf("role=%+v err=%v", role, err)
	}
}

func TestCreateEnFallbackPinyin(t *testing.T) {
	store := NewMemoryStore()
	svc := New(vodOK(1), actorOK(1))
	m := NewManager(svc, store,
		WithNow(crudNow),
		WithPinyin(func(name string, maxLen int) string { return "zhujue" }),
	)
	got, err := m.Create(ctx(), validInput())
	if err != nil {
		t.Fatalf("Create() err = %v, want nil", err)
	}
	if got.En != "zhujue" {
		t.Fatalf("Create() en = %q, want pinyin fallback %q", got.En, "zhujue")
	}
}

func TestCreateLetterDerivation(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.En = Some("abc")
	got, err := m.Create(ctx(), in)
	if err != nil {
		t.Fatalf("Create() err = %v, want nil", err)
	}
	if got.Letter != "A" {
		t.Fatalf("Create() letter = %q, want %q", got.Letter, "A")
	}
}

func TestCreateContentSanitized(t *testing.T) {
	store := NewMemoryStore()
	svc := New(vodOK(1), actorOK(1))
	m := NewManager(svc, store,
		WithNow(crudNow),
		WithPurify(func(s string) string { return strings.ReplaceAll(s, "<script>", "") }),
	)
	in := validInput()
	in.Content = Some("<p>x</p><script>evil</script>")
	got, err := m.Create(ctx(), in)
	if err != nil {
		t.Fatalf("Create() err = %v, want nil", err)
	}
	if strings.Contains(got.Content, "<script>") {
		t.Fatalf("Create() content = %q, want script removed", got.Content)
	}
}

func TestCreateContentTooLongFails(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.Content = Some(strings.Repeat("a", ContentMaxBytes+1))
	if _, err := m.Create(ctx(), in); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create() overlong content err = %v, want ErrValidationFailed", err)
	}
}

func TestDetailFoundAndNotFound(t *testing.T) {
	m, _ := newCRUDManager()
	created, err := m.Create(ctx(), validInput())
	if err != nil {
		t.Fatalf("Create() err = %v", err)
	}
	got, err := m.Detail(ctx(), created.ID)
	if err != nil {
		t.Fatalf("Detail() err = %v, want nil", err)
	}
	if got.ID != created.ID || got.Name != "主角" {
		t.Fatalf("Detail() = %+v, want %+v", got, created)
	}
	if _, err := m.Detail(ctx(), 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(999) err = %v, want ErrNotFound", err)
	}
	if Code(ErrNotFound) != CodeNotFound {
		t.Fatalf("Code(ErrNotFound) = %q, want %q", Code(ErrNotFound), CodeNotFound)
	}
}

func TestUpdateIdempotentAndKeepsAbsentFields(t *testing.T) {
	m, _ := newCRUDManager()
	created, err := m.Create(ctx(), validInput())
	if err != nil {
		t.Fatalf("Create() err = %v", err)
	}

	// Partial update: change only the name, leave everything else absent.
	in := RoleInput{
		VodID: absent(), ActorID: absent(),
		Name: Some("新名字"),
	}
	got, err := m.Update(ctx(), created.ID, in)
	if err != nil {
		t.Fatalf("Update() err = %v, want nil", err)
	}
	if got.Name != "新名字" {
		t.Fatalf("Update() name = %q, want %q", got.Name, "新名字")
	}
	if got.VodID != 1 || got.ActorID != 1 {
		t.Fatalf("Update() links = %d/%d, want kept 1/1", got.VodID, got.ActorID)
	}
	if got.Status != 0 {
		t.Fatalf("Update() status = %d, want kept 0", got.Status)
	}

	// Replay the identical update: idempotent, no error, same result, and no
	// extra row is created (the fixed clock keeps updated_at deterministic).
	got2, err := m.Update(ctx(), created.ID, in)
	if err != nil {
		t.Fatalf("Update() replay err = %v, want nil", err)
	}
	if got2.Name != "新名字" {
		t.Fatalf("Update() replay name = %q, want %q", got2.Name, "新名字")
	}
	all, err := m.List(ctx(), ListQuery{})
	if err != nil {
		t.Fatalf("List after replay: %v", err)
	}
	if all.Total != 1 {
		t.Fatalf("List after replay total = %d, want 1 (no new row)", all.Total)
	}
}

func TestUpdateNotFound(t *testing.T) {
	m, _ := newCRUDManager()
	if _, err := m.Update(ctx(), 999, validInput()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(999) err = %v, want ErrNotFound", err)
	}
}

func TestUpdateRecycledRowNotFound(t *testing.T) {
	recycledAt := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	m, _ := newCRUDManager(Role{
		ID: 1, Name: "已回收", VodID: 1, Status: 1,
		UpdatedAt:  crudNow(),
		RecycledAt: timePtr(recycledAt),
	})
	in := RoleInput{VodID: absent(), ActorID: absent(), Name: Some("改")}
	if _, err := m.Update(ctx(), 1, in); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(recycled) err = %v, want ErrNotFound", err)
	}
}

func TestListExcludesRecycled(t *testing.T) {
	recycledAt := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	m, _ := newCRUDManager(
		Role{ID: 1, Name: "可见", VodID: 1, Status: 1, UpdatedAt: time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)},
		Role{ID: 2, Name: "已回收", VodID: 1, Status: 1, UpdatedAt: time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC), RecycledAt: timePtr(recycledAt)},
		Role{ID: 3, Name: "可见2", VodID: 2, Status: 0, UpdatedAt: time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)},
	)

	page, err := m.List(ctx(), ListQuery{Recycle: false})
	if err != nil {
		t.Fatalf("List(false): %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("List(false) total = %d, want 2 (no recycled)", page.Total)
	}
	for _, r := range page.Items {
		if r.Recycled() {
			t.Fatalf("List(false) must not contain recycled role %d", r.ID)
		}
	}
	// default order: updated_at DESC, id DESC -> 3, 1.
	if page.Items[0].ID != 3 || page.Items[1].ID != 1 {
		t.Fatalf("List(false) order = [%d %d], want [3 1]", page.Items[0].ID, page.Items[1].ID)
	}

	recycled, err := m.List(ctx(), ListQuery{Recycle: true})
	if err != nil {
		t.Fatalf("List(true): %v", err)
	}
	if recycled.Total != 1 || recycled.Items[0].ID != 2 {
		t.Fatalf("List(true) = %+v, want exactly role 2", recycled)
	}
}

func TestListVodIDOrderAndFilter(t *testing.T) {
	vodID := uint32(1)
	m, _ := newCRUDManager(
		Role{ID: 1, VodID: 1, Name: "b", Sort: 20, UpdatedAt: time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)},
		Role{ID: 2, VodID: 1, Name: "a", Sort: 10, UpdatedAt: time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)},
		Role{ID: 3, VodID: 2, Name: "c", Sort: 1, UpdatedAt: time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)},
	)
	page, err := m.List(ctx(), ListQuery{VodID: &vodID})
	if err != nil {
		t.Fatalf("List(vod_id): %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("List(vod_id) total = %d, want 2", page.Total)
	}
	// vod_id order: sort ASC, id ASC -> 2 (sort 10), 1 (sort 20).
	if page.Items[0].ID != 2 || page.Items[1].ID != 1 {
		t.Fatalf("List(vod_id) order = [%d %d], want [2 1]", page.Items[0].ID, page.Items[1].ID)
	}
}

func TestListPagination(t *testing.T) {
	var seed []Role
	for i := 1; i <= 5; i++ {
		seed = append(seed, Role{
			ID: uint32(i), Name: "r", Status: 1,
			UpdatedAt: time.Date(2026, 12, 16, i, 0, 0, 0, time.UTC),
		})
	}
	m, _ := newCRUDManager(seed...)
	page, err := m.List(ctx(), ListQuery{Page: 2, PerPage: 2})
	if err != nil {
		t.Fatalf("List(page 2): %v", err)
	}
	if page.Total != 5 {
		t.Fatalf("List total = %d, want 5", page.Total)
	}
	if len(page.Items) != 2 {
		t.Fatalf("List page 2 len = %d, want 2", len(page.Items))
	}
	// order updated_at DESC id DESC: ids 5,4 on page 1; 3,2 on page 2.
	if page.Items[0].ID != 3 || page.Items[1].ID != 2 {
		t.Fatalf("List page 2 = [%d %d], want [3 2]", page.Items[0].ID, page.Items[1].ID)
	}
}

func TestMadeAtNullAndValue(t *testing.T) {
	m, _ := newCRUDManager()
	in := validInput()
	in.MadeAt = Some(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	got, err := m.Create(ctx(), in)
	if err != nil {
		t.Fatalf("Create() err = %v", err)
	}
	if got.MadeAt == nil || !got.MadeAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("Create() made_at = %v, want set", got.MadeAt)
	}
	// Explicit null resets made_at.
	in2 := RoleInput{VodID: absent(), ActorID: absent(), MadeAt: Null[time.Time]()}
	got2, err := m.Update(ctx(), got.ID, in2)
	if err != nil {
		t.Fatalf("Update() err = %v", err)
	}
	if got2.MadeAt != nil {
		t.Fatalf("Update() made_at = %v, want nil", got2.MadeAt)
	}
}

// failingRoleStore returns a fixed error from every method.
type failingRoleStore struct{ err error }

func (f failingRoleStore) Find(context.Context, uint32) (*Role, error) {
	return nil, f.err
}
func (f failingRoleStore) List(context.Context, ListQuery) ([]Role, error) {
	return nil, f.err
}
func (f failingRoleStore) Insert(context.Context, Role) (uint32, error) {
	return 0, f.err
}
func (f failingRoleStore) Update(context.Context, uint32, Role) error { return f.err }

func TestStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store down")
	m := NewManager(New(vodOK(1), actorOK(1)), failingRoleStore{err: boom}, WithNow(crudNow))

	if _, err := m.List(ctx(), ListQuery{}); !errors.Is(err, boom) {
		t.Fatalf("List err = %v, want %v", err, boom)
	}
	if _, err := m.Detail(ctx(), 1); !errors.Is(err, boom) {
		t.Fatalf("Detail err = %v, want %v", err, boom)
	}
	if _, err := m.Create(ctx(), validInput()); !errors.Is(err, boom) {
		t.Fatalf("Create err = %v, want %v", err, boom)
	}
	if _, err := m.Update(ctx(), 1, validInput()); !errors.Is(err, boom) {
		t.Fatalf("Update err = %v, want %v", err, boom)
	}
}
