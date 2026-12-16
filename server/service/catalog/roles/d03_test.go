package roles

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestD03 is the role-CRUD acceptance umbrella for the four v11 contract items
// this slice owns (reference/raw/trace.tsv): V19650 (create), V19576 (list),
// V19775 (detail) and V19806 (update). It is the domain entry that lets
// `go test -run '^TestD03$'` drive real assertions instead of an empty run.
//
// Scope note: these sub-tests exercise the service layer over synthetic
// existence hooks and an in-memory store. The HTTP envelope (422/404 mapping),
// `role.*` permission points, GORM adapter and cache/Meili/page-cache
// invalidation are integration-layer concerns and remain unwired here.
func TestD03(t *testing.T) {
	t.Run("V19650", testD03Create)
	t.Run("V19576", testD03List)
	t.Run("V19775", testD03Detail)
	t.Run("V19806", testD03Update)
}

// testD03Create covers V19650 (POST /admin/roles, role.create): the three
// acceptance error branches — missing vod_id → validation_failed, unknown
// vod_id → role_vod_invalid, unknown actor_id → role_actor_invalid — plus one
// positive create.
func testD03Create(t *testing.T) {
	t.Run("missing_vod_id_validation_failed", func(t *testing.T) {
		m, _ := newCRUDManager()
		in := validInput()
		in.VodID = absent()
		_, err := m.Create(context.Background(), in)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Create() err = %v, want ErrValidationFailed", err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeValidationFailed)
		}
	})

	t.Run("vod_id_not_found_role_vod_invalid", func(t *testing.T) {
		m, _ := newCRUDManager()
		in := validInput()
		in.VodID = setID(42) // synthetic hook: only vod_id=1 exists
		_, err := m.Create(context.Background(), in)
		if !errors.Is(err, ErrVodInvalid) {
			t.Fatalf("Create() err = %v, want ErrVodInvalid", err)
		}
		if Code(err) != CodeRoleVodInvalid {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeRoleVodInvalid)
		}
	})

	t.Run("actor_id_not_found_role_actor_invalid", func(t *testing.T) {
		m, _ := newCRUDManager()
		in := validInput()
		in.ActorID = setID(42) // synthetic hook: only actor_id=1 exists
		_, err := m.Create(context.Background(), in)
		if !errors.Is(err, ErrActorInvalid) {
			t.Fatalf("Create() err = %v, want ErrActorInvalid", err)
		}
		if Code(err) != CodeRoleActorInvalid {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeRoleActorInvalid)
		}
	})

	t.Run("create_success", func(t *testing.T) {
		m, _ := newCRUDManager()
		got, err := m.Create(context.Background(), validInput())
		if err != nil {
			t.Fatalf("Create() err = %v, want nil", err)
		}
		if got.ID == 0 {
			t.Fatalf("Create() id = 0, want assigned")
		}
		if got.Name != "主角" || got.VodID != 1 || got.ActorID != 1 {
			t.Fatalf("Create() = %+v, want name/vod_id/actor_id set", got)
		}
		if !got.CreatedAt.Equal(crudNow()) || !got.UpdatedAt.Equal(crudNow()) {
			t.Fatalf("Create() timestamps = %v/%v, want %v", got.CreatedAt, got.UpdatedAt, crudNow())
		}
	})
}

// testD03List covers V19576 (GET /admin/roles, role.read): the visible list
// must not contain recycled rows, and the recycle view must contain exactly
// them.
func testD03List(t *testing.T) {
	recycledAt := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	m, _ := newCRUDManager(
		Role{ID: 1, Name: "可见", VodID: 1, Status: 1, UpdatedAt: time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)},
		Role{ID: 2, Name: "已回收", VodID: 1, Status: 1, UpdatedAt: time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC), RecycledAt: timePtr(recycledAt)},
		Role{ID: 3, Name: "可见2", VodID: 2, Status: 0, UpdatedAt: time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)},
	)

	page, err := m.List(context.Background(), ListQuery{Recycle: false})
	if err != nil {
		t.Fatalf("List(false): %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("List(false) total = %d, want 2 (no recycled row)", page.Total)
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

	recycled, err := m.List(context.Background(), ListQuery{Recycle: true})
	if err != nil {
		t.Fatalf("List(true): %v", err)
	}
	if recycled.Total != 1 || recycled.Items[0].ID != 2 {
		t.Fatalf("List(true) = %+v, want exactly role 2", recycled)
	}
}

// testD03Detail covers V19775 (GET /admin/roles/{id}, role.read): a created row
// is returned by id, an unknown id is not_found.
func testD03Detail(t *testing.T) {
	m, _ := newCRUDManager()
	created, err := m.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() err = %v", err)
	}
	got, err := m.Detail(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("Detail() err = %v, want nil", err)
	}
	if got.ID != created.ID || got.Name != "主角" {
		t.Fatalf("Detail() = %+v, want id=%d name=主角", got, created.ID)
	}
	if _, err := m.Detail(context.Background(), 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(999) err = %v, want ErrNotFound", err)
	}
	if Code(ErrNotFound) != CodeNotFound {
		t.Fatalf("Code(ErrNotFound) = %q, want %q", Code(ErrNotFound), CodeNotFound)
	}
}

// testD03Update covers V19806 (PUT /admin/roles/{id}, role.update): a partial
// update keeps absent fields and is replay-idempotent; a missing id and a
// recycled id are not_found.
func testD03Update(t *testing.T) {
	m, _ := newCRUDManager()
	created, err := m.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() err = %v", err)
	}

	in := RoleInput{VodID: absent(), ActorID: absent(), Name: Some("新名字")}
	got, err := m.Update(context.Background(), created.ID, in)
	if err != nil {
		t.Fatalf("Update() err = %v, want nil", err)
	}
	if got.Name != "新名字" {
		t.Fatalf("Update() name = %q, want %q", got.Name, "新名字")
	}
	if got.VodID != 1 || got.ActorID != 1 || got.Status != 0 {
		t.Fatalf("Update() kept fields = vod:%d actor:%d status:%d, want 1/1/0", got.VodID, got.ActorID, got.Status)
	}

	// Replay identical update: idempotent, no error, no extra row.
	if _, err := m.Update(context.Background(), created.ID, in); err != nil {
		t.Fatalf("Update() replay err = %v, want nil", err)
	}
	all, err := m.List(context.Background(), ListQuery{})
	if err != nil {
		t.Fatalf("List after replay: %v", err)
	}
	if all.Total != 1 {
		t.Fatalf("List after replay total = %d, want 1", all.Total)
	}

	if _, err := m.Update(context.Background(), 999, in); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(999) err = %v, want ErrNotFound", err)
	}

	recycledAt := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	rm, _ := newCRUDManager(Role{
		ID: 10, Name: "已回收", VodID: 1, Status: 1,
		UpdatedAt:  crudNow(),
		RecycledAt: timePtr(recycledAt),
	})
	if _, err := rm.Update(context.Background(), 10, in); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(recycled) err = %v, want ErrNotFound", err)
	}
}
